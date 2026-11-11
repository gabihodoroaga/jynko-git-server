package store

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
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

type repoCacheEntry struct {
	mu              sync.Mutex
	repoID          string
	localGeneration int64
	activeRefs      int32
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
		leaseTTL = 30 * time.Second
	}
	return &SyncManager{
		meta:                meta,
		obj:                 obj,
		tmpReposDir:         tmpReposDir,
		maxCacheBytes:       maxCacheMB * 1024 * 1024,
		compactionThreshold: compactionThreshold,
		leaseTTL:            leaseTTL,
		entries:             make(map[string]*repoCacheEntry),
	}, nil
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
			repoID:     repoID,
			lastUsedAt: time.Now().UTC(),
		}
		s.entries[repoID] = e
	}
	return e
}

// HydrateRepo ensures `<tmpReposDir>/<repoID>.git` is up to date with Firestore's `generation`, `packs[]`, and `refs`.
// Callers MUST invoke the returned `release()` function when done reading the repository.
func (s *SyncManager) HydrateRepo(ctx context.Context, repoID string) (string, *Repository, func(), error) {
	repo, err := s.meta.GetRepository(ctx, repoID)
	if err != nil {
		return "", nil, nil, err
	}

	entry := s.getEntry(repoID)
	atomic.AddInt32(&entry.activeRefs, 1)
	released := int32(0)
	release := func() {
		if atomic.CompareAndSwapInt32(&released, 0, 1) {
			s.entriesMu.Lock()
			entry.lastUsedAt = time.Now().UTC()
			s.entriesMu.Unlock()
			atomic.AddInt32(&entry.activeRefs, -1)
		}
	}

	entry.mu.Lock()
	defer entry.mu.Unlock()

	repoDir := s.RepoDir(repoID)
	headPath := filepath.Join(repoDir, "HEAD")

	// Fast path: if local generation matches Firestore generation and bare repo exists on disk, 0 GCS calls!
	if _, err := os.Stat(headPath); err == nil && entry.localGeneration == repo.Generation && repo.Generation > 0 {
		s.entriesMu.Lock()
		entry.lastUsedAt = time.Now().UTC()
		s.entriesMu.Unlock()
		return repoDir, repo, release, nil
	}

	// Enforce LRU cache budget before downloading new packs.
	s.evictLRUIfNeeded(repoID)

	if err := initBareRepo(ctx, repoDir, repo.DefaultBranch); err != nil {
		release()
		return "", nil, nil, err
	}

	if err := s.syncPacksFromGCS(ctx, repoID, repoDir, repo.Packs); err != nil {
		release()
		return "", nil, nil, err
	}

	refs, err := s.meta.GetRefs(ctx, repoID)
	if err != nil {
		release()
		return "", nil, nil, fmt.Errorf("get refs for %s: %w", repoID, err)
	}

	if err := writePackedRefs(repoDir, refs, repo.DefaultBranch); err != nil {
		release()
		return "", nil, nil, err
	}

	sizeBytes := measureDirSize(repoDir)
	s.entriesMu.Lock()
	entry.localGeneration = repo.Generation
	entry.sizeBytes = sizeBytes
	entry.lastUsedAt = time.Now().UTC()
	s.entriesMu.Unlock()

	s.evictLRUIfNeeded(repoID)

	return repoDir, repo, release, nil
}

// InvalidateCache removes `<tmpReposDir>/<repoID>.git` and resets its cached generation to 0
// so subsequent reads/writes re-hydrate canonical state from Firestore and GCS.
func (s *SyncManager) InvalidateCache(repoID string) {
	entry := s.getEntry(repoID)
	entry.mu.Lock()
	defer entry.mu.Unlock()
	s.invalidateEntryLocked(entry)
}

func (s *SyncManager) invalidateEntryLocked(entry *repoCacheEntry) {
	repoDir := s.RepoDir(entry.repoID)
	_ = os.RemoveAll(repoDir)
	s.entriesMu.Lock()
	entry.localGeneration = 0
	entry.sizeBytes = 0
	entry.lastUsedAt = time.Now().UTC()
	s.entriesMu.Unlock()
}

// HydrateForWrite acquires a Firestore distributed write lease and hydrates `/tmp` for a write operation.
// Callers that commit via FlushHydratedRepo should call `releaseRef()` when completely done reading `repoDir`;
// callers that abort before FlushHydratedRepo MUST call `abort()`.
func (s *SyncManager) HydrateForWrite(ctx context.Context, repoID, holder string) (string, *Repository, int64, func(), func(), error) {
	if holder == "" {
		holder = fmt.Sprintf("writer-%d", time.Now().UnixNano())
	}
	leaseGen, err := s.meta.AcquireWriteLease(ctx, repoID, holder, s.leaseTTL)
	if err != nil {
		return "", nil, 0, nil, nil, err
	}

	repoDir, repo, release, err := s.HydrateRepo(ctx, repoID)
	if err != nil {
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		_ = s.meta.ReleaseWriteLease(cleanupCtx, repoID, holder)
		cancel()
		return "", nil, 0, nil, nil, err
	}

	aborted := int32(0)
	abort := func() {
		release()
		if atomic.CompareAndSwapInt32(&aborted, 0, 1) {
			cleanupCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			_ = s.meta.ReleaseWriteLease(cleanupCtx, repoID, holder)
			cancel()
		}
	}
	return repoDir, repo, leaseGen, release, abort, nil
}

// FlushHydratedRepo packs newly written objects in `/tmp` (incrementally or with full compaction if >= threshold),
// uploads new `.pack`/`.idx` files to GCS, commits the updated `refs` and `packs` in a Firestore transaction,
// and releases the active session. On any failure, uncommitted `/tmp` state and orphan GCS packs are cleaned up.
func (s *SyncManager) FlushHydratedRepo(ctx context.Context, repoID, holder, updatedByEmail string, leaseGen int64, releaseFn func()) (*Repository, error) {
	if releaseFn != nil {
		defer releaseFn()
	}

	entry := s.getEntry(repoID)
	entry.mu.Lock()
	defer entry.mu.Unlock()

	var uploadedPacks []string
	failFlush := func(flushErr error) (*Repository, error) {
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
	compacted := false
	hasLoose, err := hasLooseObjects(repoDir)
	if err != nil {
		return failFlush(err)
	}

	if len(repo.Packs)+1 >= s.compactionThreshold && (hasLoose || len(repo.Packs) >= s.compactionThreshold) {
		if err := repackAll(ctx, repoDir); err != nil {
			return failFlush(err)
		}
		compacted = true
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

	defaultBranch := repo.DefaultBranch
	if len(currentRefs) > 0 {
		if _, hasDefault := currentRefs[defaultBranch]; !hasDefault {
			// If defaultBranch doesn't exist yet, pick the first available branch or main/master.
			if _, ok := currentRefs["refs/heads/main"]; ok {
				defaultBranch = "refs/heads/main"
			} else if _, ok := currentRefs["refs/heads/master"]; ok {
				defaultBranch = "refs/heads/master"
			} else {
				for refName := range currentRefs {
					if len(refName) > len("refs/heads/") && refName[:len("refs/heads/")] == "refs/heads/" {
						defaultBranch = refName
						break
					}
				}
			}
		}
	}

	// Commit atomic transaction in Firestore.
	updatedRepo, err := s.meta.CommitRepoFlush(ctx, repoID, holder, leaseGen, currentPacks, currentRefs, defaultBranch, updatedByEmail)
	if err != nil {
		return failFlush(err)
	}

	// Rewrite packed-refs cleanly so local repo is canonical.
	_ = writePackedRefs(repoDir, currentRefs, updatedRepo.DefaultBranch)

	// If compaction consolidated old packs, delete superseded packs from GCS after Firestore commit succeeded.
	if compacted {
		currentSet := make(map[string]bool, len(currentPacks))
		for _, p := range currentPacks {
			currentSet[p] = true
		}
		for oldPack := range oldPacksSet {
			if !currentSet[oldPack] {
				_ = s.obj.DeleteObject(ctx, packObjectKey(repoID, oldPack, ".pack"))
				_ = s.obj.DeleteObject(ctx, packObjectKey(repoID, oldPack, ".idx"))
			}
		}
	}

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

// WithWriteLockAndFlush acquires the write lease, hydrates the repo into `/tmp`, runs `mutateFn`,
// and flushes any new objects and ref updates to GCS and Firestore.
func (s *SyncManager) WithWriteLockAndFlush(ctx context.Context, repoID, updatedByEmail string, mutateFn func(repoDir string, repo *Repository) error) (*Repository, error) {
	holder := fmt.Sprintf("tx-%d", time.Now().UnixNano())
	repoDir, repo, leaseGen, releaseRef, abort, err := s.HydrateForWrite(ctx, repoID, holder)
	if err != nil {
		return nil, err
	}

	if err := mutateFn(repoDir, repo); err != nil {
		s.InvalidateCache(repoID)
		abort()
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		s.InvalidateCache(repoID)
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
		if id != excludeRepoID && atomic.LoadInt32(&e.activeRefs) == 0 && e.localGeneration > 0 {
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
		if !cand.mu.TryLock() {
			continue
		}
		if atomic.LoadInt32(&cand.activeRefs) == 0 {
			_ = os.RemoveAll(s.RepoDir(cand.repoID))
			s.entriesMu.Lock()
			totalBytes -= cand.sizeBytes
			cand.sizeBytes = 0
			cand.localGeneration = 0
			s.entriesMu.Unlock()
		}
		cand.mu.Unlock()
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
