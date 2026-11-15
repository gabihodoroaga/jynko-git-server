package store

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"cloud.google.com/go/storage"
)

// GCSObjectStorage implements ObjectStorage using the official Google Cloud Storage Go SDK (no FUSE).
type GCSObjectStorage struct {
	client *storage.Client
	bucket string
}

// NewGCSObjectStorage initializes a native Google Cloud Storage client for the target bucket.
func NewGCSObjectStorage(ctx context.Context, bucket string) (*GCSObjectStorage, error) {
	client, err := storage.NewClient(ctx)
	if err != nil {
		return nil, fmt.Errorf("create gcs client: %w", err)
	}
	return &GCSObjectStorage{
		client: client,
		bucket: bucket,
	}, nil
}

// Close closes the underlying GCS client.
func (g *GCSObjectStorage) Close() error {
	if g.client != nil {
		return g.client.Close()
	}
	return nil
}

func (g *GCSObjectStorage) UploadObject(ctx context.Context, objectKey string, r io.Reader) error {
	w := g.client.Bucket(g.bucket).Object(objectKey).NewWriter(ctx)
	w.ContentType = "application/octet-stream"
	if _, err := io.Copy(w, r); err != nil {
		_ = w.Close()
		return fmt.Errorf("upload gcs object %s: %w", objectKey, err)
	}
	if err := w.Close(); err != nil {
		return fmt.Errorf("finalize gcs object %s: %w", objectKey, err)
	}
	return nil
}

func (g *GCSObjectStorage) DownloadObject(ctx context.Context, objectKey string) (io.ReadCloser, error) {
	r, err := g.client.Bucket(g.bucket).Object(objectKey).NewReader(ctx)
	if err != nil {
		if errors.Is(err, storage.ErrObjectNotExist) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("download gcs object %s: %w", objectKey, err)
	}
	return r, nil
}

func (g *GCSObjectStorage) DeleteObject(ctx context.Context, objectKey string) error {
	err := g.client.Bucket(g.bucket).Object(objectKey).Delete(ctx)
	if err != nil && !errors.Is(err, storage.ErrObjectNotExist) {
		return fmt.Errorf("delete gcs object %s: %w", objectKey, err)
	}
	return nil
}

// LocalObjectStorage implements ObjectStorage backed by a local directory for local development and unit tests.
type LocalObjectStorage struct {
	rootDir string
}

// NewLocalObjectStorage creates a LocalObjectStorage rooted at rootDir.
func NewLocalObjectStorage(rootDir string) (*LocalObjectStorage, error) {
	if err := os.MkdirAll(rootDir, 0o755); err != nil {
		return nil, err
	}
	return &LocalObjectStorage{rootDir: rootDir}, nil
}

func (l *LocalObjectStorage) UploadObject(_ context.Context, objectKey string, r io.Reader) error {
	dest := filepath.Join(l.rootDir, filepath.FromSlash(objectKey))
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(dest), ".gcs-upload-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()

	if _, err := io.Copy(tmp, r); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, dest)
}

func (l *LocalObjectStorage) DownloadObject(_ context.Context, objectKey string) (io.ReadCloser, error) {
	src := filepath.Join(l.rootDir, filepath.FromSlash(objectKey))
	f, err := os.Open(src)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return f, nil
}

func (l *LocalObjectStorage) DeleteObject(_ context.Context, objectKey string) error {
	src := filepath.Join(l.rootDir, filepath.FromSlash(objectKey))
	err := os.Remove(src)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

const (
	// DefaultWriteLeaseDuration is the default TTL for a distributed repository write lease,
	// renewed automatically in the background while a write session remains active.
	DefaultWriteLeaseDuration = 90 * time.Second

	// DefaultPackDeleteGracePeriod is how long superseded compacted `.pack`/`.idx` objects
	// are retained in GCS before deletion so peer Cloud Run instances mid-hydration never 404.
	DefaultPackDeleteGracePeriod = 5 * time.Minute
)

type writeSession struct {
	holder        string
	handled       atomic.Bool
	stopHeartbeat func()
}

type repoCacheEntry struct {
	rwMu            sync.RWMutex
	repoID          string
	localGeneration int64 // -1 when unhydrated, invalidated, or evicted
	activeRefs      int32
	activeWrite     atomic.Pointer[writeSession]
	lastUsedAt      time.Time
	sizeBytes       int64
}

// AfterFlushHook is invoked after a repository flush commits new refs/packs to Firestore and GCS.
type AfterFlushHook func(ctx context.Context, repo *Repository, repoDir string)

// SyncManager implements Approach A: managing the `/tmp` bare repository cache,
// hydrating `.pack`/`.idx` files from GCS and refs from Firestore, and flushing
// incremental or consolidated packs back to GCS with atomic Firestore CAS transactions.
type SyncManager struct {
	meta                MetadataStore
	obj                 ObjectStorage
	tmpReposDir         string
	maxCacheBytes       int64
	compactionThreshold int
	leaseTTL            time.Duration
	packDeleteGraceNs   atomic.Int64

	entriesMu    sync.Mutex
	entries      map[string]*repoCacheEntry
	onAfterFlush AfterFlushHook
}

// NewSyncManager constructs a new SyncManager.
func NewSyncManager(meta MetadataStore, obj ObjectStorage, tmpReposDir string, maxCacheMB int64, compactionThreshold int, leaseTTL time.Duration) (*SyncManager, error) {
	if err := os.MkdirAll(tmpReposDir, 0o755); err != nil {
		return nil, fmt.Errorf("create tmpReposDir %s: %w", tmpReposDir, err)
	}
	if maxCacheMB <= 0 {
		maxCacheMB = 750
	}
	if compactionThreshold <= 0 {
		compactionThreshold = 10
	}
	if leaseTTL <= 0 {
		leaseTTL = DefaultWriteLeaseDuration
	}
	sm := &SyncManager{
		meta:                meta,
		obj:                 obj,
		tmpReposDir:         tmpReposDir,
		maxCacheBytes:       maxCacheMB * 1024 * 1024,
		compactionThreshold: compactionThreshold,
		leaseTTL:            leaseTTL,
		entries:             make(map[string]*repoCacheEntry),
	}
	sm.packDeleteGraceNs.Store(int64(DefaultPackDeleteGracePeriod))
	return sm, nil
}

// SetPackDeleteGracePeriod configures how long compacted/superseded GCS packs are kept before garbage collection.
func (s *SyncManager) SetPackDeleteGracePeriod(d time.Duration) {
	if d < 0 {
		d = 0
	}
	s.packDeleteGraceNs.Store(int64(d))
}

// PackDeleteGracePeriod returns the configured retention grace window for superseded GCS packs.
func (s *SyncManager) PackDeleteGracePeriod() time.Duration {
	return time.Duration(s.packDeleteGraceNs.Load())
}

// SetAfterFlushHook registers a callback invoked after FlushHydratedRepo succeeds (used for CSR Write-Through Mirroring).
func (s *SyncManager) SetAfterFlushHook(fn AfterFlushHook) {
	s.onAfterFlush = fn
}

// MaxCacheBytes returns the configured `/tmp` repository cache budget in bytes.
func (s *SyncManager) MaxCacheBytes() int64 {
	return s.maxCacheBytes
}

// RepoDir returns the local `/tmp` filesystem path for a bare repository.
func (s *SyncManager) RepoDir(repoID string) string {
	return filepath.Join(s.tmpReposDir, repoID+".git")
}

func (s *SyncManager) getEntry(repoID string) *repoCacheEntry {
	s.entriesMu.Lock()
	defer s.entriesMu.Unlock()

	e, ok := s.entries[repoID]
	if !ok {
		e = &repoCacheEntry{
			repoID:          repoID,
			localGeneration: -1,
			lastUsedAt:      time.Now().UTC(),
		}
		s.entries[repoID] = e
	}
	return e
}

func (s *SyncManager) touchEntry(entry *repoCacheEntry) {
	s.entriesMu.Lock()
	entry.lastUsedAt = time.Now().UTC()
	s.entriesMu.Unlock()
}

// hydrateEntryToRepoLocked ensures `<tmpReposDir>/<repoID>.git` matches `repo` (`Packs`, `Refs`, `DefaultBranch`).
// Caller MUST hold `entry.rwMu.Lock()` exclusively.
func (s *SyncManager) hydrateEntryToRepoLocked(ctx context.Context, entry *repoCacheEntry, repo *Repository) error {
	repoID := entry.repoID
	repoDir := s.RepoDir(repoID)

	// Enforce LRU cache budget before downloading new packs.
	s.evictLRUIfNeeded(repoID)

	if err := initBareRepo(ctx, repoDir, repo.DefaultBranch); err != nil {
		return err
	}

	if err := s.syncPacksFromGCS(ctx, repoID, repoDir, repo.Packs); err != nil {
		return err
	}

	refs, err := s.meta.GetRefs(ctx, repoID)
	if err != nil {
		return fmt.Errorf("get refs for %s: %w", repoID, err)
	}

	if err := writePackedRefs(repoDir, refs, repo.DefaultBranch); err != nil {
		return err
	}

	sizeBytes := measureDirSize(repoDir)
	s.entriesMu.Lock()
	entry.localGeneration = repo.Generation
	entry.sizeBytes = sizeBytes
	entry.lastUsedAt = time.Now().UTC()
	s.entriesMu.Unlock()

	s.evictLRUIfNeeded(repoID)

	if hasExpiredRetiredPacks(repo, s.PackDeleteGracePeriod(), time.Now().UTC()) {
		sweepCtx, sweepCancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
		_, _ = s.sweepRepoRetiredPacks(sweepCtx, repo)
		sweepCancel()
	}
	return nil
}

// HydrateRepo ensures `<tmpReposDir>/<repoID>.git` is up to date with Firestore's `generation`, `packs[]`, and `refs`.
// The returned `release()` closure holds a shared read lock (`entry.rwMu.RLock()`) across the caller's read session
// so concurrent writers, pack compactions, or cache invalidations cannot mutate or delete `repoDir` mid-read.
// Callers MUST invoke `release()` when done reading `repoDir`.
func (s *SyncManager) HydrateRepo(ctx context.Context, repoID string) (string, *Repository, func(), error) {
	repo, err := s.meta.GetRepository(ctx, repoID)
	if err != nil {
		return "", nil, nil, err
	}

	entry := s.getEntry(repoID)
	repoDir := s.RepoDir(repoID)
	headPath := filepath.Join(repoDir, "HEAD")

	atomic.AddInt32(&entry.activeRefs, 1)

	makeReadRelease := func() func() {
		var released atomic.Bool
		return func() {
			if released.CompareAndSwap(false, true) {
				s.touchEntry(entry)
				atomic.AddInt32(&entry.activeRefs, -1)
				entry.rwMu.RUnlock()
			}
		}
	}

	for {
		if err := ctx.Err(); err != nil {
			atomic.AddInt32(&entry.activeRefs, -1)
			return "", nil, nil, err
		}

		// Fast path under shared read lock: 0 GCS calls and full concurrency across readers!
		entry.rwMu.RLock()
		if _, err := os.Stat(headPath); err == nil && entry.localGeneration >= 0 && entry.localGeneration >= repo.Generation {
			s.touchEntry(entry)
			return repoDir, repo, makeReadRelease(), nil
		}
		entry.rwMu.RUnlock()

		// Slow path: acquire exclusive lock so no active reader has open packfiles/refs during sync.
		entry.rwMu.Lock()
		if err := ctx.Err(); err != nil {
			entry.rwMu.Unlock()
			atomic.AddInt32(&entry.activeRefs, -1)
			return "", nil, nil, err
		}

		latestRepo, err := s.meta.GetRepository(ctx, repoID)
		if err != nil {
			entry.rwMu.Unlock()
			atomic.AddInt32(&entry.activeRefs, -1)
			return "", nil, nil, err
		}
		repo = latestRepo

		if _, err := os.Stat(headPath); err == nil && entry.localGeneration >= 0 && entry.localGeneration >= repo.Generation {
			entry.rwMu.Unlock()
			continue
		}

		if err := s.hydrateEntryToRepoLocked(ctx, entry, repo); err != nil {
			entry.rwMu.Unlock()
			atomic.AddInt32(&entry.activeRefs, -1)
			return "", nil, nil, err
		}
		entry.rwMu.Unlock()
	}
}

// InvalidateCache removes `<tmpReposDir>/<repoID>.git` and resets its cached generation to -1
// after waiting for any active readers/writers on `repoID` to finish.
func (s *SyncManager) InvalidateCache(repoID string) {
	entry := s.getEntry(repoID)
	entry.rwMu.Lock()
	defer entry.rwMu.Unlock()
	s.invalidateEntryLocked(entry)
}

// invalidateEntryLocked removes `<tmpReposDir>/<repoID>.git` while caller holds `entry.rwMu.Lock()`.
func (s *SyncManager) invalidateEntryLocked(entry *repoCacheEntry) {
	repoDir := s.RepoDir(entry.repoID)
	_ = os.RemoveAll(repoDir)
	s.entriesMu.Lock()
	entry.localGeneration = -1
	entry.sizeBytes = 0
	entry.lastUsedAt = time.Now().UTC()
	s.entriesMu.Unlock()
}

func leaseRenewalInterval(leaseTTL time.Duration) time.Duration {
	interval := leaseTTL / 3
	if interval < 20*time.Millisecond {
		interval = 20 * time.Millisecond
	}
	return interval
}

func (s *SyncManager) startLeaseHeartbeat(repoID, holder string) func() {
	hbCtx, hbCancel := context.WithCancel(context.Background())
	hbDone := make(chan struct{})
	interval := leaseRenewalInterval(s.leaseTTL)

	go func() {
		defer close(hbDone)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()

		rpcTimeout := s.leaseTTL / 2
		if rpcTimeout < time.Second {
			rpcTimeout = time.Second
		}

		for {
			select {
			case <-hbCtx.Done():
				return
			case <-ticker.C:
				renewCtx, cancel := context.WithTimeout(hbCtx, rpcTimeout)
				err := s.meta.RenewWriteLease(renewCtx, repoID, holder, s.leaseTTL)
				cancel()
				if errors.Is(err, ErrLeaseLocked) || errors.Is(err, ErrNotFound) {
					return
				}
			}
		}
	}()

	var once sync.Once
	return func() {
		once.Do(func() {
			hbCancel()
			<-hbDone
		})
	}
}

// HydrateForWrite acquires a Firestore distributed write lease AND the local exclusive write lock (`entry.rwMu.Lock()`),
// ensuring all in-flight readers drain before `repoDir` is mutated, while automatically renewing the lease in the background.
// Callers that commit via FlushHydratedRepo should call `releaseRef()` when completely done accessing `repoDir`;
// callers may safely `defer abort()`, which invalidates uncommitted `/tmp` state and releases locks if not committed.
func (s *SyncManager) HydrateForWrite(ctx context.Context, repoID, holder string) (string, *Repository, int64, func(), func(), error) {
	if holder == "" {
		holder = fmt.Sprintf("writer-%d", time.Now().UnixNano())
	}
	leaseGen, err := s.meta.AcquireWriteLease(ctx, repoID, holder, s.leaseTTL)
	if err != nil {
		return "", nil, 0, nil, nil, err
	}

	stopHeartbeat := s.startLeaseHeartbeat(repoID, holder)

	releaseLease := func() {
		stopHeartbeat()
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		_ = s.meta.ReleaseWriteLease(cleanupCtx, repoID, holder)
		cancel()
	}

	entry := s.getEntry(repoID)
	atomic.AddInt32(&entry.activeRefs, 1)
	entry.rwMu.Lock()

	if err := ctx.Err(); err != nil {
		atomic.AddInt32(&entry.activeRefs, -1)
		entry.rwMu.Unlock()
		releaseLease()
		return "", nil, 0, nil, nil, err
	}

	repo, err := s.meta.GetRepository(ctx, repoID)
	if err != nil {
		atomic.AddInt32(&entry.activeRefs, -1)
		entry.rwMu.Unlock()
		releaseLease()
		return "", nil, 0, nil, nil, err
	}

	repoDir := s.RepoDir(repoID)
	headPath := filepath.Join(repoDir, "HEAD")
	if _, statErr := os.Stat(headPath); statErr != nil || entry.localGeneration != repo.Generation {
		if err := s.hydrateEntryToRepoLocked(ctx, entry, repo); err != nil {
			atomic.AddInt32(&entry.activeRefs, -1)
			entry.rwMu.Unlock()
			releaseLease()
			return "", nil, 0, nil, nil, err
		}
	} else {
		s.touchEntry(entry)
	}

	ws := &writeSession{
		holder:        holder,
		stopHeartbeat: stopHeartbeat,
	}
	entry.activeWrite.Store(ws)

	var unlocked atomic.Bool
	releaseRef := func() {
		stopHeartbeat()
		if unlocked.CompareAndSwap(false, true) {
			entry.activeWrite.CompareAndSwap(ws, nil)
			s.touchEntry(entry)
			atomic.AddInt32(&entry.activeRefs, -1)
			entry.rwMu.Unlock()
		}
	}

	abort := func() {
		if ws.handled.CompareAndSwap(false, true) {
			stopHeartbeat()
			if unlocked.CompareAndSwap(false, true) {
				entry.activeWrite.CompareAndSwap(ws, nil)
				s.invalidateEntryLocked(entry)
				atomic.AddInt32(&entry.activeRefs, -1)
				entry.rwMu.Unlock()
			} else {
				s.InvalidateCache(repoID)
			}
			releaseLease()
			return
		}
		releaseRef()
	}

	return repoDir, repo, leaseGen, releaseRef, abort, nil
}

// FlushHydratedRepo packs newly written objects in `/tmp` (incrementally or with full compaction if >= threshold),
// uploads new `.pack`/`.idx` files to GCS, commits the updated `refs` and `packs` in a Firestore transaction,
// sweeps any retired GCS packs past their grace window, and optionally releases the active session via `releaseFn`.
// On any failure, uncommitted `/tmp` state and orphan GCS packs are cleaned up.
func (s *SyncManager) FlushHydratedRepo(ctx context.Context, repoID, holder, updatedByEmail string, leaseGen int64, releaseFn func()) (*Repository, error) {
	if releaseFn != nil {
		defer releaseFn()
	}

	entry := s.getEntry(repoID)
	var stopHeartbeat func()
	if ws := entry.activeWrite.Load(); ws != nil && ws.holder == holder {
		// Write session from HydrateForWrite already owns entry.rwMu.Lock().
		ws.handled.Store(true)
		stopHeartbeat = ws.stopHeartbeat
	} else {
		entry.rwMu.Lock()
		defer entry.rwMu.Unlock()
	}

	var uploadedPacks []string
	failFlush := func(flushErr error) (*Repository, error) {
		if stopHeartbeat != nil {
			stopHeartbeat()
		}
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
		defer cancel()

		for _, packBase := range uploadedPacks {
			_ = s.obj.DeleteObject(cleanupCtx, packObjectKey(repoID, packBase, ".pack"))
			_ = s.obj.DeleteObject(cleanupCtx, packObjectKey(repoID, packBase, ".idx"))
		}
		s.invalidateEntryLocked(entry)
		_ = s.meta.ReleaseWriteLease(cleanupCtx, repoID, holder)
		return nil, flushErr
	}

	repo, err := s.meta.GetRepository(ctx, repoID)
	if err != nil {
		return failFlush(err)
	}

	repoDir := s.RepoDir(repoID)
	oldPacksSet := make(map[string]bool, len(repo.Packs))
	for _, p := range repo.Packs {
		oldPacksSet[p] = true
	}

	// Decide between incremental repack (`git repack -d`) and full compaction (`git repack -ad`).
	hasLoose, err := hasLooseObjects(repoDir)
	if err != nil {
		return failFlush(err)
	}

	if len(repo.Packs)+1 >= s.compactionThreshold && (hasLoose || len(repo.Packs) >= s.compactionThreshold) {
		if err := repackAll(ctx, repoDir); err != nil {
			return failFlush(err)
		}
	} else if hasLoose {
		if err := repackIncremental(ctx, repoDir); err != nil {
			return failFlush(err)
		}
	}

	currentPacks, err := listPackBases(repoDir)
	if err != nil {
		return failFlush(err)
	}

	// Upload any newly created `.pack` and `.idx` files to GCS.
	for _, packBase := range currentPacks {
		if oldPacksSet[packBase] {
			continue
		}
		uploadedPacks = append(uploadedPacks, packBase)
		if err := s.uploadPackPair(ctx, repoID, repoDir, packBase); err != nil {
			return failFlush(err)
		}
	}

	// Read current refs from the bare repo.
	currentRefs, err := showRefs(ctx, repoDir)
	if err != nil {
		return failFlush(err)
	}

	defaultBranch := SelectDefaultBranch(repo.DefaultBranch, currentRefs)

	// Stop the lease heartbeat before committing so no background renewal races with the commit transaction.
	if stopHeartbeat != nil {
		stopHeartbeat()
	}

	// Commit atomic transaction in Firestore (which also records any superseded packs into RetiredPacks).
	updatedRepo, err := s.meta.CommitRepoFlush(ctx, repoID, holder, leaseGen, currentPacks, currentRefs, defaultBranch, updatedByEmail)
	if err != nil {
		return failFlush(err)
	}

	// Rewrite packed-refs cleanly so local repo is canonical.
	_ = writePackedRefs(repoDir, currentRefs, updatedRepo.DefaultBranch)

	// Sweep only retired GCS packs whose grace window has elapsed so peer instances mid-download never hit 404.
	sweepCtx, sweepCancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	_, _ = s.sweepRepoRetiredPacks(sweepCtx, updatedRepo)
	sweepCancel()

	sizeBytes := measureDirSize(repoDir)
	s.entriesMu.Lock()
	entry.localGeneration = updatedRepo.Generation
	entry.sizeBytes = sizeBytes
	entry.lastUsedAt = time.Now().UTC()
	s.entriesMu.Unlock()

	s.evictLRUIfNeeded(repoID)

	if s.onAfterFlush != nil {
		s.onAfterFlush(ctx, updatedRepo, repoDir)
	}

	return updatedRepo, nil
}

// SweepRetiredPacks deletes any retired GCS `.pack`/`.idx` objects for `repoID` whose retention grace window
// has elapsed and prunes their entries from `Repository.RetiredPacks`. Returns the number of pack pairs deleted.
func (s *SyncManager) SweepRetiredPacks(ctx context.Context, repoID string) (int, error) {
	repo, err := s.meta.GetRepository(ctx, repoID)
	if err != nil {
		return 0, err
	}
	return s.sweepRepoRetiredPacks(ctx, repo)
}

func hasExpiredRetiredPacks(repo *Repository, grace time.Duration, now time.Time) bool {
	if repo == nil || len(repo.RetiredPacks) == 0 {
		return false
	}
	activeSet := make(map[string]bool, len(repo.Packs))
	for _, p := range repo.Packs {
		activeSet[p] = true
	}
	for packBase, retiredAt := range repo.RetiredPacks {
		if activeSet[packBase] {
			return true
		}
		if grace <= 0 || !now.Before(retiredAt.Add(grace)) {
			return true
		}
	}
	return false
}

func (s *SyncManager) sweepRepoRetiredPacks(ctx context.Context, repo *Repository) (int, error) {
	if repo == nil || len(repo.RetiredPacks) == 0 {
		return 0, nil
	}
	grace := s.PackDeleteGracePeriod()
	now := time.Now().UTC()
	if !hasExpiredRetiredPacks(repo, grace, now) {
		return 0, nil
	}

	activeSet := make(map[string]bool, len(repo.Packs))
	for _, p := range repo.Packs {
		activeSet[p] = true
	}

	packBases := make([]string, 0, len(repo.RetiredPacks))
	for packBase := range repo.RetiredPacks {
		packBases = append(packBases, packBase)
	}
	sort.Strings(packBases)

	var pruned []string
	deletedCount := 0
	var firstErr error

	for _, packBase := range packBases {
		if activeSet[packBase] {
			pruned = append(pruned, packBase)
			continue
		}
		retiredAt := repo.RetiredPacks[packBase]
		if grace > 0 && now.Before(retiredAt.Add(grace)) {
			continue
		}
		errPack := s.obj.DeleteObject(ctx, packObjectKey(repo.ID, packBase, ".pack"))
		errIdx := s.obj.DeleteObject(ctx, packObjectKey(repo.ID, packBase, ".idx"))
		if errPack != nil || errIdx != nil {
			if firstErr == nil {
				if errPack != nil {
					firstErr = errPack
				} else {
					firstErr = errIdx
				}
			}
			continue
		}
		deletedCount++
		pruned = append(pruned, packBase)
	}

	if len(pruned) > 0 {
		if err := s.meta.PruneRetiredPacks(ctx, repo.ID, pruned); err != nil {
			if firstErr == nil {
				firstErr = err
			}
		} else {
			for _, p := range pruned {
				delete(repo.RetiredPacks, p)
			}
			if len(repo.RetiredPacks) == 0 {
				repo.RetiredPacks = nil
			}
		}
	}

	return deletedCount, firstErr
}

// WithWriteLockAndFlush acquires the write lease, hydrates the repo into `/tmp`, runs `mutateFn`,
// and flushes any new objects and ref updates to GCS and Firestore.
func (s *SyncManager) WithWriteLockAndFlush(ctx context.Context, repoID, updatedByEmail string, mutateFn func(repoDir string, repo *Repository) error) (*Repository, error) {
	holder := fmt.Sprintf("tx-%d", time.Now().UnixNano())
	repoDir, repo, leaseGen, releaseRef, abort, err := s.HydrateForWrite(ctx, repoID, holder)
	if err != nil {
		return nil, err
	}
	defer abort()

	if err := mutateFn(repoDir, repo); err != nil {
		abort()
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		abort()
		return nil, err
	}

	flushCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Minute)
	defer cancel()

	return s.FlushHydratedRepo(flushCtx, repoID, holder, updatedByEmail, leaseGen, releaseRef)
}

func packObjectKey(repoID, packBase, ext string) string {
	return fmt.Sprintf("repos/%s/packs/%s%s", repoID, packBase, ext)
}

func (s *SyncManager) uploadPackPair(ctx context.Context, repoID, repoDir, packBase string) error {
	packDir := filepath.Join(repoDir, "objects", "pack")
	for _, ext := range []string{".pack", ".idx"} {
		localPath := filepath.Join(packDir, packBase+ext)
		f, err := os.Open(localPath)
		if err != nil {
			return fmt.Errorf("open local %s: %w", localPath, err)
		}
		err = s.obj.UploadObject(ctx, packObjectKey(repoID, packBase, ext), f)
		_ = f.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

func (s *SyncManager) syncPacksFromGCS(ctx context.Context, repoID, repoDir string, desiredPacks []string) error {
	packDir := filepath.Join(repoDir, "objects", "pack")
	if err := os.MkdirAll(packDir, 0o755); err != nil {
		return err
	}

	desiredSet := make(map[string]bool, len(desiredPacks))
	for _, p := range desiredPacks {
		desiredSet[p] = true
	}

	// Remove stale local pack/idx files not in desiredSet.
	existingEntries, err := os.ReadDir(packDir)
	if err == nil {
		for _, e := range existingEntries {
			name := e.Name()
			base := ""
			if len(name) > 5 && name[len(name)-5:] == ".pack" {
				base = name[:len(name)-5]
			} else if len(name) > 4 && name[len(name)-4:] == ".idx" {
				base = name[:len(name)-4]
			}
			if base != "" && !desiredSet[base] {
				_ = os.Remove(filepath.Join(packDir, name))
			}
		}
	}

	// Download any missing pack/idx files concurrently.
	type dlTask struct {
		packBase string
		ext      string
	}
	var tasks []dlTask
	for _, packBase := range desiredPacks {
		for _, ext := range []string{".pack", ".idx"} {
			localPath := filepath.Join(packDir, packBase+ext)
			if _, err := os.Stat(localPath); os.IsNotExist(err) {
				tasks = append(tasks, dlTask{packBase: packBase, ext: ext})
			}
		}
	}

	if len(tasks) == 0 {
		return nil
	}

	errCh := make(chan error, len(tasks))
	var wg sync.WaitGroup
	for _, t := range tasks {
		wg.Add(1)
		go func(t dlTask) {
			defer wg.Done()
			rc, err := s.obj.DownloadObject(ctx, packObjectKey(repoID, t.packBase, t.ext))
			if err != nil {
				errCh <- fmt.Errorf("download %s%s: %w", t.packBase, t.ext, err)
				return
			}
			defer func() { _ = rc.Close() }()

			destPath := filepath.Join(packDir, t.packBase+t.ext)
			tmpFile, err := os.CreateTemp(packDir, ".dl-*")
			if err != nil {
				errCh <- err
				return
			}
			tmpName := tmpFile.Name()
			if _, err := io.Copy(tmpFile, rc); err != nil {
				_ = tmpFile.Close()
				_ = os.Remove(tmpName)
				errCh <- err
				return
			}
			if err := tmpFile.Chmod(0o444); err != nil {
				_ = tmpFile.Close()
				_ = os.Remove(tmpName)
				errCh <- err
				return
			}
			if err := tmpFile.Close(); err != nil {
				_ = os.Remove(tmpName)
				errCh <- err
				return
			}
			if err := os.Rename(tmpName, destPath); err != nil {
				_ = os.Remove(tmpName)
				errCh <- err
				return
			}
		}(t)
	}
	wg.Wait()
	close(errCh)

	for err := range errCh {
		if err != nil {
			return err
		}
	}
	return nil
}

// evictLRUIfNeeded checks if total cached repository bytes exceed maxCacheBytes and evicts inactive repos in LRU order.
func (s *SyncManager) evictLRUIfNeeded(excludeRepoID string) {
	s.entriesMu.Lock()
	var totalBytes int64
	var candidates []*repoCacheEntry
	for id, e := range s.entries {
		totalBytes += e.sizeBytes
		if id != excludeRepoID && atomic.LoadInt32(&e.activeRefs) == 0 && e.localGeneration >= 0 {
			candidates = append(candidates, e)
		}
	}
	if totalBytes <= s.maxCacheBytes || len(candidates) == 0 {
		s.entriesMu.Unlock()
		return
	}

	sort.Slice(candidates, func(i, j int) bool {
		return candidates[i].lastUsedAt.Before(candidates[j].lastUsedAt)
	})
	s.entriesMu.Unlock()

	for _, cand := range candidates {
		if totalBytes <= s.maxCacheBytes {
			break
		}
		if !cand.rwMu.TryLock() {
			continue
		}
		if atomic.LoadInt32(&cand.activeRefs) == 0 {
			_ = os.RemoveAll(s.RepoDir(cand.repoID))
			s.entriesMu.Lock()
			totalBytes -= cand.sizeBytes
			cand.sizeBytes = 0
			cand.localGeneration = -1
			s.entriesMu.Unlock()
		}
		cand.rwMu.Unlock()
	}
}

func measureDirSize(dir string) int64 {
	var size int64
	_ = filepath.WalkDir(dir, func(_ string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if info, err := d.Info(); err == nil {
			size += info.Size()
		}
		return nil
	})
	return size
}

// SelectDefaultBranch returns `configured` (normalized to `refs/heads/<name>`) when `currentRefs` is empty
// or contains `configured`; otherwise it deterministically selects `main`, `master`, `develop`, `trunk`,
// or the lexicographically first `refs/heads/*` branch present in `currentRefs`.
func SelectDefaultBranch(configured string, currentRefs map[string]string) string {
	defNorm := NormalizeBranchRef(configured)
	if defNorm == "" {
		defNorm = "refs/heads/main"
	}
	if len(currentRefs) == 0 {
		return defNorm
	}
	if _, ok := currentRefs[defNorm]; ok {
		return defNorm
	}
	for _, candidate := range []string{
		"refs/heads/main",
		"refs/heads/master",
		"refs/heads/develop",
		"refs/heads/trunk",
	} {
		if _, ok := currentRefs[candidate]; ok {
			return candidate
		}
	}
	var heads []string
	for refName := range currentRefs {
		if strings.HasPrefix(refName, "refs/heads/") && len(refName) > len("refs/heads/") {
			heads = append(heads, refName)
		}
	}
	sort.Strings(heads)
	if len(heads) > 0 {
		return heads[0]
	}
	return defNorm
}
