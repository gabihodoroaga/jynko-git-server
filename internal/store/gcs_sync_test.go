package store

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestSyncManagerHydrateFlushAndCompaction(t *testing.T) {
	ctx := context.Background()
	rootDir := t.TempDir()
	gcsMockDir := filepath.Join(rootDir, "gcs-bucket")
	instance1Tmp := filepath.Join(rootDir, "instance1-tmp")
	instance2Tmp := filepath.Join(rootDir, "instance2-tmp")
	workDir := filepath.Join(rootDir, "client-work")

	meta := NewMemoryStore()
	objStore, err := NewLocalObjectStorage(gcsMockDir)
	if err != nil {
		t.Fatalf("NewLocalObjectStorage failed: %v", err)
	}

	// Set compactionThreshold = 3 so we can verify incremental packs on pushes 1 & 2 and compaction on push 3.
	sync1, err := NewSyncManager(meta, objStore, instance1Tmp, 500, 3, 30*time.Second)
	if err != nil {
		t.Fatalf("NewSyncManager 1 failed: %v", err)
	}

	repo := &Repository{
		Owner:         "alice",
		OwnerEmail:    "alice@company.com",
		Name:          "payments",
		Description:   "Payments service",
		Visibility:    VisibilityPrivate,
		DefaultBranch: "refs/heads/main",
	}
	if err := meta.CreateRepository(ctx, repo); err != nil {
		t.Fatalf("CreateRepository failed: %v", err)
	}

	// Push 1: Initial commit
	updatedRepo, err := sync1.WithWriteLockAndFlush(ctx, repo.ID, "alice@company.com", func(repoDir string, _ *Repository) error {
		runGitCmd(t, rootDir, "git", "clone", repoDir, workDir)
		runGitCmd(t, workDir, "git", "config", "user.name", "Alice")
		runGitCmd(t, workDir, "git", "config", "user.email", "alice@company.com")
		runGitCmd(t, workDir, "git", "checkout", "-b", "main")
		if err := os.WriteFile(filepath.Join(workDir, "file1.txt"), []byte("commit 1\n"), 0o644); err != nil {
			return err
		}
		runGitCmd(t, workDir, "git", "add", ".")
		runGitCmd(t, workDir, "git", "commit", "-m", "Commit 1")
		runGitCmd(t, workDir, "git", "push", "origin", "main")
		return nil
	})
	if err != nil {
		t.Fatalf("Push 1 failed: %v", err)
	}
	if updatedRepo.Generation != 1 || len(updatedRepo.Packs) != 1 {
		t.Fatalf("after Push 1 expected generation=1 and 1 pack, got gen=%d packs=%v", updatedRepo.Generation, updatedRepo.Packs)
	}

	// Push 2: Incremental push (should create a 2nd packfile without compacting the 1st)
	updatedRepo, err = sync1.WithWriteLockAndFlush(ctx, repo.ID, "alice@company.com", func(_ string, _ *Repository) error {
		if err := os.WriteFile(filepath.Join(workDir, "file2.txt"), []byte("commit 2\n"), 0o644); err != nil {
			return err
		}
		runGitCmd(t, workDir, "git", "add", ".")
		runGitCmd(t, workDir, "git", "commit", "-m", "Commit 2")
		runGitCmd(t, workDir, "git", "push", "origin", "main")
		return nil
	})
	if err != nil {
		t.Fatalf("Push 2 failed: %v", err)
	}
	if updatedRepo.Generation != 2 || len(updatedRepo.Packs) != 2 {
		t.Fatalf("after Push 2 expected generation=2 and 2 packs, got gen=%d packs=%v", updatedRepo.Generation, updatedRepo.Packs)
	}

	// Push 3: Hits compactionThreshold (3) -> should consolidate all packs into 1 packfile and delete old packs from GCS!
	updatedRepo, err = sync1.WithWriteLockAndFlush(ctx, repo.ID, "alice@company.com", func(_ string, _ *Repository) error {
		if err := os.WriteFile(filepath.Join(workDir, "file3.txt"), []byte("commit 3\n"), 0o644); err != nil {
			return err
		}
		runGitCmd(t, workDir, "git", "add", ".")
		runGitCmd(t, workDir, "git", "commit", "-m", "Commit 3")
		runGitCmd(t, workDir, "git", "push", "origin", "main")
		return nil
	})
	if err != nil {
		t.Fatalf("Push 3 (compaction) failed: %v", err)
	}
	if updatedRepo.Generation != 3 || len(updatedRepo.Packs) != 1 {
		t.Fatalf("after Push 3 compaction expected generation=3 and 1 consolidated pack, got gen=%d packs=%v", updatedRepo.Generation, updatedRepo.Packs)
	}

	// Simulate a brand-new Cloud Run container (instance 2) with an empty `/tmp` hydrating from GCS + Firestore!
	sync2, err := NewSyncManager(meta, objStore, instance2Tmp, 500, 3, 30*time.Second)
	if err != nil {
		t.Fatalf("NewSyncManager 2 failed: %v", err)
	}

	hydratedDir, hydratedRepo, release, err := sync2.HydrateRepo(ctx, repo.ID)
	if err != nil {
		t.Fatalf("HydrateRepo on cold instance 2 failed: %v", err)
	}
	defer release()

	if hydratedRepo.Generation != 3 {
		t.Fatalf("expected hydrated generation 3, got %d", hydratedRepo.Generation)
	}

	// Verify all 3 files and commit history exist in the cold-hydrated bare repo on instance 2!
	for i := 1; i <= 3; i++ {
		name := fmt.Sprintf("file%d.txt", i)
		data, err := runStoreGit(ctx, hydratedDir, "show", "refs/heads/main:"+name)
		if err != nil {
			t.Fatalf("git show(%s) on cold-hydrated repo failed: %v", name, err)
		}
		if strings.TrimSpace(data) != fmt.Sprintf("commit %d", i) {
			t.Fatalf("unexpected content for %s: %q", name, data)
		}
	}

	// Verify distributed write lease contention.
	_, err = meta.AcquireWriteLease(ctx, repo.ID, "writer-A", 30*time.Second)
	if err != nil {
		t.Fatalf("AcquireWriteLease writer-A failed: %v", err)
	}
	_, err = meta.AcquireWriteLease(ctx, repo.ID, "writer-B", 30*time.Second)
	if !errors.Is(err, ErrLeaseLocked) {
		t.Fatalf("expected ErrLeaseLocked for concurrent writer-B, got %v", err)
	}
	_ = meta.ReleaseWriteLease(ctx, repo.ID, "writer-A")
}

func runGitCmd(t *testing.T, dir, name string, args ...string) {
	t.Helper()
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%s %v failed: %v\n%s", name, args, err, string(out))
	}
}

func TestFlushFailureCleansOrphanPacksReleasesLeaseAndInvalidatesCache(t *testing.T) {
	ctx := context.Background()
	rootDir := t.TempDir()
	gcsMockDir := filepath.Join(rootDir, "gcs-bucket")
	tmpDir := filepath.Join(rootDir, "tmp-repos")
	workDir := filepath.Join(rootDir, "work")

	meta := NewMemoryStore()
	objStore, err := NewLocalObjectStorage(gcsMockDir)
	if err != nil {
		t.Fatalf("NewLocalObjectStorage: %v", err)
	}
	syncMgr, err := NewSyncManager(meta, objStore, tmpDir, 500, 10, 30*time.Second)
	if err != nil {
		t.Fatalf("NewSyncManager: %v", err)
	}

	repo := &Repository{
		Owner:         "alice",
		OwnerEmail:    "alice@company.com",
		Name:          "atomic-test",
		Visibility:    VisibilityPrivate,
		DefaultBranch: "refs/heads/main",
	}
	if err := meta.CreateRepository(ctx, repo); err != nil {
		t.Fatalf("CreateRepository: %v", err)
	}

	// Commit 1 succeeds
	_, err = syncMgr.WithWriteLockAndFlush(ctx, repo.ID, "alice@company.com", func(repoDir string, _ *Repository) error {
		runGitCmd(t, rootDir, "git", "clone", repoDir, workDir)
		runGitCmd(t, workDir, "git", "config", "user.name", "Alice")
		runGitCmd(t, workDir, "git", "config", "user.email", "alice@company.com")
		runGitCmd(t, workDir, "git", "checkout", "-b", "main")
		if err := os.WriteFile(filepath.Join(workDir, "ok.txt"), []byte("durable\n"), 0o644); err != nil {
			return err
		}
		runGitCmd(t, workDir, "git", "add", ".")
		runGitCmd(t, workDir, "git", "commit", "-m", "Commit 1")
		runGitCmd(t, workDir, "git", "push", "origin", "main")
		return nil
	})
	if err != nil {
		t.Fatalf("Commit 1 failed: %v", err)
	}

	// 1. Simulate mutateFn failing AFTER pushing uncommitted objects into /tmp repoDir
	_, err = syncMgr.WithWriteLockAndFlush(ctx, repo.ID, "alice@company.com", func(_ string, _ *Repository) error {
		if err := os.WriteFile(filepath.Join(workDir, "aborted.txt"), []byte("should-not-persist\n"), 0o644); err != nil {
			return err
		}
		runGitCmd(t, workDir, "git", "add", ".")
		runGitCmd(t, workDir, "git", "commit", "-m", "Aborted commit")
		runGitCmd(t, workDir, "git", "push", "origin", "main")
		return errors.New("simulated mid-merge failure")
	})
	if err == nil {
		t.Fatalf("expected error from failing mutateFn")
	}

	// HydrateRepo must NOT serve aborted.txt!
	hydratedDir, _, release, err := syncMgr.HydrateRepo(ctx, repo.ID)
	if err != nil {
		t.Fatalf("HydrateRepo after aborted mutateFn: %v", err)
	}
	if _, showErr := runStoreGit(ctx, hydratedDir, "show", "refs/heads/main:aborted.txt"); showErr == nil {
		release()
		t.Fatalf("expected aborted.txt NOT to exist after aborted mutateFn")
	}
	release()

	// 2. Simulate CommitRepoFlush failing (e.g. stale expectedGen) AFTER uploading new pack to GCS
	_, _, _, releaseRef, _, err := syncMgr.HydrateForWrite(ctx, repo.ID, "holder-stale")
	if err != nil {
		t.Fatalf("HydrateForWrite: %v", err)
	}
	// Push aborted.txt commit into local /tmp bare repo
	runGitCmd(t, workDir, "git", "push", "-f", "origin", "main")

	// Pass wrong expectedGen (999) so CommitRepoFlush fails AFTER uploadPackPair uploads the 2nd pack!
	_, err = syncMgr.FlushHydratedRepo(ctx, repo.ID, "holder-stale", "alice@company.com", 999, releaseRef)
	if !errors.Is(err, ErrCASConflict) {
		t.Fatalf("expected ErrCASConflict, got %v", err)
	}

	// Verify only 1 pack pair (2 files: .pack + .idx) exists in GCS — orphan uploaded pack was cleaned up!
	gcsPackDir := filepath.Join(gcsMockDir, "repos", repo.ID, "packs")
	entries, err := os.ReadDir(gcsPackDir)
	if err != nil {
		t.Fatalf("ReadDir gcsPackDir: %v", err)
	}
	if len(entries) != 2 {
		var names []string
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Fatalf("expected exactly 2 files (1 pack + 1 idx) in GCS after rollback, got %d: %v", len(entries), names)
	}

	// Verify lease was released (a new writer can immediately acquire the lease)
	if _, err := meta.AcquireWriteLease(ctx, repo.ID, "next-writer", 30*time.Second); err != nil {
		t.Fatalf("expected write lease to be released on CommitRepoFlush failure, got: %v", err)
	}
	_ = meta.ReleaseWriteLease(ctx, repo.ID, "next-writer")
}

func TestSyncManagerMaxCacheBytesAndLRUEviction(t *testing.T) {
	ctx := context.Background()
	rootDir := t.TempDir()
	gcsMockDir := filepath.Join(rootDir, "gcs-bucket")
	tmpDir := filepath.Join(rootDir, "tmp-repos")

	meta := NewMemoryStore()
	objStore, err := NewLocalObjectStorage(gcsMockDir)
	if err != nil {
		t.Fatalf("NewLocalObjectStorage: %v", err)
	}

	// Verify 750 MB converts to exactly 750 * 1024 * 1024 bytes (786,432,000 bytes), not 750 TiB.
	defaultSync, err := NewSyncManager(meta, objStore, filepath.Join(rootDir, "default-tmp"), 750, 10, 30*time.Second)
	if err != nil {
		t.Fatalf("NewSyncManager(750): %v", err)
	}
	const expected750MiB = int64(750) * 1024 * 1024
	if defaultSync.MaxCacheBytes() != expected750MiB {
		t.Fatalf("MaxCacheBytes() = %d, want %d", defaultSync.MaxCacheBytes(), expected750MiB)
	}

	// Configure a 1 MiB budget so two ~650 KiB incompressible repos exceed the cache limit and trigger LRU eviction.
	syncMgr, err := NewSyncManager(meta, objStore, tmpDir, 1, 10, 30*time.Second)
	if err != nil {
		t.Fatalf("NewSyncManager(1): %v", err)
	}

	pushRandomRepo := func(name string) *Repository {
		repo := &Repository{
			Owner:         "alice",
			Name:          name,
			OwnerEmail:    "alice@company.com",
			Visibility:    VisibilityPrivate,
			DefaultBranch: "refs/heads/main",
		}
		if err := meta.CreateRepository(ctx, repo); err != nil {
			t.Fatalf("CreateRepository(%s): %v", name, err)
		}

		blob := make([]byte, 680*1024)
		if _, err := rand.Read(blob); err != nil {
			t.Fatalf("rand.Read: %v", err)
		}

		workDir := filepath.Join(rootDir, "work-"+name)
		_, err := syncMgr.WithWriteLockAndFlush(ctx, repo.ID, "alice@company.com", func(repoDir string, _ *Repository) error {
			runGitCmd(t, rootDir, "git", "init", workDir)
			runGitCmd(t, workDir, "git", "config", "user.name", "Alice")
			runGitCmd(t, workDir, "git", "config", "user.email", "alice@company.com")
			runGitCmd(t, workDir, "git", "checkout", "-b", "main")
			if err := os.WriteFile(filepath.Join(workDir, "payload.bin"), blob, 0o644); err != nil {
				return err
			}
			runGitCmd(t, workDir, "git", "add", ".")
			runGitCmd(t, workDir, "git", "commit", "-m", "Add random payload")
			runGitCmd(t, workDir, "git", "remote", "add", "origin", repoDir)
			runGitCmd(t, workDir, "git", "push", "-u", "origin", "main")
			return nil
		})
		if err != nil {
			t.Fatalf("WithWriteLockAndFlush(%s): %v", name, err)
		}
		return repo
	}

	repoA := pushRandomRepo("repo-a")
	if _, err := os.Stat(syncMgr.RepoDir(repoA.ID)); err != nil {
		t.Fatalf("expected repoA to exist in /tmp cache after push: %v", err)
	}

	// Ensure lastUsedAt ordering is strictly repoA < repoB, then push repoB (~1.36 MiB total > 1 MiB budget).
	time.Sleep(10 * time.Millisecond)
	repoB := pushRandomRepo("repo-b")

	// Inactive older repoA MUST be evicted from /tmp, while active/new repoB remains cached!
	if _, err := os.Stat(syncMgr.RepoDir(repoA.ID)); !os.IsNotExist(err) {
		t.Fatalf("expected LRU-evicted repoA directory to be removed from /tmp, got err=%v", err)
	}
	if _, err := os.Stat(syncMgr.RepoDir(repoB.ID)); err != nil {
		t.Fatalf("expected repoB to remain in /tmp cache: %v", err)
	}

	// Hold an active reader ref on repoB, then re-hydrate repoA -> repoB has activeRefs > 0 so it MUST NOT be evicted!
	_, _, releaseB, err := syncMgr.HydrateRepo(ctx, repoB.ID)
	if err != nil {
		t.Fatalf("HydrateRepo(repoB): %v", err)
	}
	hydratedADir, _, releaseA, err := syncMgr.HydrateRepo(ctx, repoA.ID)
	if err != nil {
		releaseB()
		t.Fatalf("re-hydrating evicted repoA from GCS failed: %v", err)
	}
	if _, err := os.Stat(syncMgr.RepoDir(repoB.ID)); err != nil {
		releaseA()
		releaseB()
		t.Fatalf("expected pinned repoB (activeRefs=1) NOT to be evicted while in use: %v", err)
	}
	if _, err := runStoreGit(ctx, hydratedADir, "rev-parse", "refs/heads/main"); err != nil {
		releaseA()
		releaseB()
		t.Fatalf("expected re-hydrated repoA to resolve refs/heads/main: %v", err)
	}
	releaseB()
	releaseA()
}

func TestValidateOwnerAndRepoAndCreateRepository(t *testing.T) {
	ctx := context.Background()
	meta := NewMemoryStore()

	validCases := [][2]string{
		{"alice", "cloud-app"},
		{"org_1", "my.service-v2"},
		{"acme", ".github"},
	}
	for _, tc := range validCases {
		if err := ValidateOwnerAndRepo(tc[0], tc[1]); err != nil {
			t.Fatalf("expected (%q, %q) to be valid, got: %v", tc[0], tc[1], err)
		}
	}

	invalidCases := [][2]string{
		{"", "repo"},
		{"alice", ""},
		{"alice", "."},
		{"alice", ".."},
		{"..", "repo"},
		{"alice", "-upload-pack"},
		{"-alice", "repo"},
		{"a__b", "c"},
		{"a", "b__c"},
		{"alice", "foo.git"},
		{"alice", "pwn$(id)"},
		{"alice", "pwn`id`"},
		{"alice", `pwn"quote`},
		{"alice", "pwn'quote"},
		{"alice", "sub/dir"},
		{"alice", "space name"},
	}
	for _, tc := range invalidCases {
		if err := ValidateOwnerAndRepo(tc[0], tc[1]); !errors.Is(err, ErrInvalidIdentifier) {
			t.Fatalf("expected ErrInvalidIdentifier for (%q, %q), got: %v", tc[0], tc[1], err)
		}
		err := meta.CreateRepository(ctx, &Repository{
			Owner:      tc[0],
			Name:       tc[1] + ".extra",
			OwnerEmail: "alice@company.com",
		})
		if tc[0] != "alice" && !errors.Is(err, ErrInvalidIdentifier) {
			t.Fatalf("expected CreateRepository to reject invalid owner %q, got: %v", tc[0], err)
		}
	}

	// Reject mismatched explicit repo.ID smuggling
	err := meta.CreateRepository(ctx, &Repository{
		ID:         "alice__$(touch /tmp/pwn)",
		Owner:      "alice",
		Name:       "clean-repo",
		OwnerEmail: "alice@company.com",
	})
	if !errors.Is(err, ErrInvalidIdentifier) {
		t.Fatalf("expected mismatched repo.ID to fail with ErrInvalidIdentifier, got: %v", err)
	}
}

func TestConcurrentReadersWritersAndCompactionRace(t *testing.T) {
	ctx := context.Background()
	rootDir := t.TempDir()
	gcsMockDir := filepath.Join(rootDir, "gcs-bucket")
	tmpDir := filepath.Join(rootDir, "tmp-repos")
	workDir := filepath.Join(rootDir, "writer-work")

	meta := NewMemoryStore()
	objStore, err := NewLocalObjectStorage(gcsMockDir)
	if err != nil {
		t.Fatalf("NewLocalObjectStorage: %v", err)
	}
	// compactionThreshold=2 forces frequent `git repack -a -d` pack deletions during writes.
	syncMgr, err := NewSyncManager(meta, objStore, tmpDir, 500, 2, 30*time.Second)
	if err != nil {
		t.Fatalf("NewSyncManager: %v", err)
	}

	repo := &Repository{
		Owner:         "alice",
		OwnerEmail:    "alice@company.com",
		Name:          "concurrent-race",
		Visibility:    VisibilityPrivate,
		DefaultBranch: "refs/heads/main",
	}
	if err := meta.CreateRepository(ctx, repo); err != nil {
		t.Fatalf("CreateRepository: %v", err)
	}

	// Verify newly created empty repo (generation=0) hydrates cleanly across repeated reads.
	for i := 0; i < 2; i++ {
		_, _, relEmpty, err := syncMgr.HydrateRepo(ctx, repo.ID)
		if err != nil {
			t.Fatalf("HydrateRepo empty repo iter %d: %v", i, err)
		}
		relEmpty()
	}

	// Seed initial commit on main.
	_, err = syncMgr.WithWriteLockAndFlush(ctx, repo.ID, "alice@company.com", func(repoDir string, _ *Repository) error {
		runGitCmd(t, rootDir, "git", "clone", repoDir, workDir)
		runGitCmd(t, workDir, "git", "config", "user.name", "Alice")
		runGitCmd(t, workDir, "git", "config", "user.email", "alice@company.com")
		runGitCmd(t, workDir, "git", "checkout", "-b", "main")
		if err := os.WriteFile(filepath.Join(workDir, "status.txt"), []byte("step-0\n"), 0o644); err != nil {
			return err
		}
		runGitCmd(t, workDir, "git", "add", ".")
		runGitCmd(t, workDir, "git", "commit", "-m", "Seed commit")
		runGitCmd(t, workDir, "git", "push", "origin", "main")
		return nil
	})
	if err != nil {
		t.Fatalf("seed push failed: %v", err)
	}

	var stopReaders atomic.Bool
	errCh := make(chan error, 32)
	var readersWG sync.WaitGroup

	// Launch 6 concurrent readers hammering HydrateRepo + git show + git ls-tree + git log.
	for r := 0; r < 6; r++ {
		readersWG.Add(1)
		go func(readerID int) {
			defer readersWG.Done()
			for !stopReaders.Load() {
				rDir, _, release, hErr := syncMgr.HydrateRepo(ctx, repo.ID)
				if hErr != nil {
					errCh <- fmt.Errorf("reader %d HydrateRepo: %w", readerID, hErr)
					return
				}
				out, showErr := runStoreGit(ctx, rDir, "show", "refs/heads/main:status.txt")
				if showErr != nil {
					release()
					errCh <- fmt.Errorf("reader %d git show failed: %w", readerID, showErr)
					return
				}
				if strings.Contains(out, "ABORTED") || !strings.HasPrefix(strings.TrimSpace(out), "step-") {
					release()
					errCh <- fmt.Errorf("reader %d observed uncommitted/corrupt content: %q", readerID, out)
					return
				}
				if _, treeErr := runStoreGit(ctx, rDir, "ls-tree", "refs/heads/main"); treeErr != nil {
					release()
					errCh <- fmt.Errorf("reader %d git ls-tree failed: %w", readerID, treeErr)
					return
				}
				release()
			}
		}(r)
	}

	// Interleave 6 committed pushes (triggering repack -ad), aborted pushes, and explicit cache invalidations.
	for step := 1; step <= 6; step++ {
		// Every even step, first simulate an aborted write that pushes uncommitted data to /tmp and then fails!
		if step%2 == 0 {
			_, abortErr := syncMgr.WithWriteLockAndFlush(ctx, repo.ID, "alice@company.com", func(_ string, _ *Repository) error {
				if err := os.WriteFile(filepath.Join(workDir, "status.txt"), []byte("ABORTED-DATA\n"), 0o644); err != nil {
					return err
				}
				runGitCmd(t, workDir, "git", "add", ".")
				runGitCmd(t, workDir, "git", "commit", "-m", "Aborted push")
				runGitCmd(t, workDir, "git", "push", "origin", "main")
				return errors.New("simulated pre-commit failure")
			})
			if abortErr == nil {
				stopReaders.Store(true)
				readersWG.Wait()
				t.Fatalf("expected simulated abort error on step %d", step)
			}
			// Reset client workDir back by 1 commit so next committed push advances cleanly.
			runGitCmd(t, workDir, "git", "reset", "--hard", "HEAD~1")
		}

		_, pushErr := syncMgr.WithWriteLockAndFlush(ctx, repo.ID, "alice@company.com", func(_ string, _ *Repository) error {
			content := fmt.Sprintf("step-%d\n", step)
			if err := os.WriteFile(filepath.Join(workDir, "status.txt"), []byte(content), 0o644); err != nil {
				return err
			}
			runGitCmd(t, workDir, "git", "add", ".")
			runGitCmd(t, workDir, "git", "commit", "-m", fmt.Sprintf("Commit step %d", step))
			runGitCmd(t, workDir, "git", "push", "origin", "main")
			return nil
		})
		if pushErr != nil {
			stopReaders.Store(true)
			readersWG.Wait()
			t.Fatalf("push step %d failed: %v", step, pushErr)
		}

		if step == 3 {
			syncMgr.InvalidateCache(repo.ID)
		}
	}

	stopReaders.Store(true)
	readersWG.Wait()
	close(errCh)

	for rErr := range errCh {
		if rErr != nil {
			t.Fatalf("concurrent reader race failure: %v", rErr)
		}
	}
}

func TestUpdateAndMutateRepositoryPreservePushAndLeaseState(t *testing.T) {
	ctx := context.Background()
	rootDir := t.TempDir()
	gcsMockDir := filepath.Join(rootDir, "gcs-bucket")
	tmpDir := filepath.Join(rootDir, "tmp-repos")
	workDir := filepath.Join(rootDir, "work")

	meta := NewMemoryStore()
	objStore, err := NewLocalObjectStorage(gcsMockDir)
	if err != nil {
		t.Fatalf("NewLocalObjectStorage: %v", err)
	}
	syncMgr, err := NewSyncManager(meta, objStore, tmpDir, 500, 10, 30*time.Second)
	if err != nil {
		t.Fatalf("NewSyncManager: %v", err)
	}

	repo := &Repository{
		Owner:         "alice",
		OwnerEmail:    "alice@company.com",
		Name:          "h3-transactional",
		Description:   "Initial description",
		Visibility:    VisibilityPrivate,
		DefaultBranch: "refs/heads/main",
	}
	if err := meta.CreateRepository(ctx, repo); err != nil {
		t.Fatalf("CreateRepository: %v", err)
	}

	// Capture a stale snapshot at Generation=0 BEFORE any push or write lease.
	staleSnap, err := meta.GetRepository(ctx, repo.ID)
	if err != nil {
		t.Fatalf("GetRepository staleSnap: %v", err)
	}

	// Perform a real push so Generation=1 and Packs has 1 packfile.
	flushed, err := syncMgr.WithWriteLockAndFlush(ctx, repo.ID, "alice@company.com", func(repoDir string, _ *Repository) error {
		runGitCmd(t, rootDir, "git", "clone", repoDir, workDir)
		runGitCmd(t, workDir, "git", "config", "user.name", "Alice")
		runGitCmd(t, workDir, "git", "config", "user.email", "alice@company.com")
		runGitCmd(t, workDir, "git", "checkout", "-b", "main")
		if err := os.WriteFile(filepath.Join(workDir, "readme.txt"), []byte("gen1\n"), 0o644); err != nil {
			return err
		}
		runGitCmd(t, workDir, "git", "add", ".")
		runGitCmd(t, workDir, "git", "commit", "-m", "Push 1")
		runGitCmd(t, workDir, "git", "push", "origin", "main")
		return nil
	})
	if err != nil {
		t.Fatalf("WithWriteLockAndFlush: %v", err)
	}
	if flushed.Generation != 1 || len(flushed.Packs) != 1 {
		t.Fatalf("expected gen=1 and 1 pack, got gen=%d packs=%v", flushed.Generation, flushed.Packs)
	}

	// Acquire an active write lease ("push-in-flight") while staleSnap calls UpdateRepository!
	if _, err := meta.AcquireWriteLease(ctx, repo.ID, "push-in-flight", 30*time.Second); err != nil {
		t.Fatalf("AcquireWriteLease: %v", err)
	}

	staleSnap.Description = "Updated from stale snapshot"
	staleSnap.Visibility = VisibilityInternal
	if err := meta.UpdateRepository(ctx, staleSnap); err != nil {
		t.Fatalf("UpdateRepository(staleSnap): %v", err)
	}

	// Verify neither Generation, Packs, nor active LockHolder was clobbered!
	afterUpdate, err := meta.GetRepository(ctx, repo.ID)
	if err != nil {
		t.Fatalf("GetRepository afterUpdate: %v", err)
	}
	if afterUpdate.Generation != 1 || len(afterUpdate.Packs) != 1 || afterUpdate.Packs[0] != flushed.Packs[0] {
		t.Fatalf("UpdateRepository clobbered push state: got gen=%d packs=%v, want gen=1 packs=%v", afterUpdate.Generation, afterUpdate.Packs, flushed.Packs)
	}
	if afterUpdate.LockHolder != "push-in-flight" {
		t.Fatalf("UpdateRepository clobbered active LockHolder: got %q, want %q", afterUpdate.LockHolder, "push-in-flight")
	}
	if afterUpdate.Description != "Updated from stale snapshot" || afterUpdate.Visibility != VisibilityInternal {
		t.Fatalf("expected mutable fields to update, got desc=%q vis=%q", afterUpdate.Description, afterUpdate.Visibility)
	}

	// Verify MutateRepository also blocks accidental clobbering of protected fields inside callback.
	mutated, err := meta.MutateRepository(ctx, repo.ID, func(cur *Repository) error {
		cur.Generation = 999
		cur.Packs = nil
		cur.LockHolder = "hijacked"
		cur.Owner = "mallory"
		cur.CSRLastSyncStatus = "success"
		return nil
	})
	if err != nil {
		t.Fatalf("MutateRepository: %v", err)
	}
	if mutated.Generation != 1 || len(mutated.Packs) != 1 || mutated.LockHolder != "push-in-flight" || mutated.Owner != "alice" {
		t.Fatalf("MutateRepository failed to protect storage/lease/identity fields: %+v", mutated)
	}
	if mutated.CSRLastSyncStatus != "success" {
		t.Fatalf("expected CSRLastSyncStatus=success, got %q", mutated.CSRLastSyncStatus)
	}

	// Verify concurrent writer is still blocked by "push-in-flight" lease until explicitly released.
	if _, err := meta.AcquireWriteLease(ctx, repo.ID, "other-writer", 30*time.Second); !errors.Is(err, ErrLeaseLocked) {
		t.Fatalf("expected ErrLeaseLocked while push-in-flight lease is active, got %v", err)
	}
	_ = meta.ReleaseWriteLease(ctx, repo.ID, "push-in-flight")
}

func TestWriteLeaseHeartbeatRenewalAndDeferredPackDeletion(t *testing.T) {
	ctx := context.Background()
	rootDir := t.TempDir()
	gcsMockDir := filepath.Join(rootDir, "gcs-bucket")
	instance1Tmp := filepath.Join(rootDir, "instance1-tmp")
	peerTmp := filepath.Join(rootDir, "peer-tmp")
	instance3Tmp := filepath.Join(rootDir, "instance3-tmp")
	workDir := filepath.Join(rootDir, "work")

	meta := NewMemoryStore()
	objStore, err := NewLocalObjectStorage(gcsMockDir)
	if err != nil {
		t.Fatalf("NewLocalObjectStorage: %v", err)
	}

	// Short 90ms leaseTTL (renews every ~30ms) + compactionThreshold=3 + 250ms pack deletion grace period.
	sync1, err := NewSyncManager(meta, objStore, instance1Tmp, 500, 3, 90*time.Millisecond)
	if err != nil {
		t.Fatalf("NewSyncManager: %v", err)
	}
	sync1.SetPackDeleteGracePeriod(250 * time.Millisecond)

	repo := &Repository{
		Owner:         "alice",
		OwnerEmail:    "alice@company.com",
		Name:          "long-push-repo",
		Visibility:    VisibilityPrivate,
		DefaultBranch: "refs/heads/main",
	}
	if err := meta.CreateRepository(ctx, repo); err != nil {
		t.Fatalf("CreateRepository: %v", err)
	}

	// 1. Push 1 takes ~270ms (3x the 90ms leaseTTL!): heartbeat must keep lease alive and block rivals.
	push1Repo, err := sync1.WithWriteLockAndFlush(ctx, repo.ID, "alice@company.com", func(repoDir string, _ *Repository) error {
		runGitCmd(t, rootDir, "git", "clone", repoDir, workDir)
		runGitCmd(t, workDir, "git", "config", "user.name", "Alice")
		runGitCmd(t, workDir, "git", "config", "user.email", "alice@company.com")
		runGitCmd(t, workDir, "git", "checkout", "-b", "main")
		if err := os.WriteFile(filepath.Join(workDir, "f1.txt"), []byte("one\n"), 0o644); err != nil {
			return err
		}
		runGitCmd(t, workDir, "git", "add", ".")
		runGitCmd(t, workDir, "git", "commit", "-m", "Commit 1")
		runGitCmd(t, workDir, "git", "push", "origin", "main")

		// Sleep 180ms (2x leaseTTL) and verify rival cannot acquire or renew the lease!
		time.Sleep(180 * time.Millisecond)
		if _, lockErr := meta.AcquireWriteLease(ctx, repo.ID, "rival-writer", time.Second); !errors.Is(lockErr, ErrLeaseLocked) {
			return fmt.Errorf("expected rival AcquireWriteLease to fail with ErrLeaseLocked after 2x leaseTTL, got %v", lockErr)
		}
		if renewErr := meta.RenewWriteLease(ctx, repo.ID, "rival-writer", time.Second); !errors.Is(renewErr, ErrLeaseLocked) {
			return fmt.Errorf("expected rival RenewWriteLease to fail with ErrLeaseLocked, got %v", renewErr)
		}

		// Sleep another 90ms (3x leaseTTL total) before returning to FlushHydratedRepo.
		time.Sleep(90 * time.Millisecond)
		return nil
	})
	if err != nil {
		t.Fatalf("Push 1 with heartbeat renewal failed: %v", err)
	}
	if push1Repo.Generation != 1 || len(push1Repo.Packs) != 1 {
		t.Fatalf("after Push 1 expected gen=1 and 1 pack, got gen=%d packs=%v", push1Repo.Generation, push1Repo.Packs)
	}

	// Verify heartbeat stopped cleanly after commit: rival can immediately acquire & release lease,
	// and RenewWriteLease on a released lease returns ErrLeaseLocked (never re-acquires).
	if _, err := meta.AcquireWriteLease(ctx, repo.ID, "post-commit-writer", time.Second); err != nil {
		t.Fatalf("expected lease to be free after Push 1 commit, got: %v", err)
	}
	if err := meta.ReleaseWriteLease(ctx, repo.ID, "post-commit-writer"); err != nil {
		t.Fatalf("ReleaseWriteLease: %v", err)
	}
	if err := meta.RenewWriteLease(ctx, repo.ID, "post-commit-writer", time.Second); !errors.Is(err, ErrLeaseLocked) {
		t.Fatalf("expected RenewWriteLease after release to fail with ErrLeaseLocked, got %v", err)
	}

	// 2. Push 2 creates a 2nd incremental pack (Generation 2).
	gen2Repo, err := sync1.WithWriteLockAndFlush(ctx, repo.ID, "alice@company.com", func(_ string, _ *Repository) error {
		if err := os.WriteFile(filepath.Join(workDir, "f2.txt"), []byte("two\n"), 0o644); err != nil {
			return err
		}
		runGitCmd(t, workDir, "git", "add", ".")
		runGitCmd(t, workDir, "git", "commit", "-m", "Commit 2")
		runGitCmd(t, workDir, "git", "push", "origin", "main")
		return nil
	})
	if err != nil {
		t.Fatalf("Push 2 failed: %v", err)
	}
	if gen2Repo.Generation != 2 || len(gen2Repo.Packs) != 2 {
		t.Fatalf("after Push 2 expected gen=2 and 2 packs, got gen=%d packs=%v", gen2Repo.Generation, gen2Repo.Packs)
	}

	// 3. Push 3 triggers compaction (compactionThreshold=3 -> consolidates into 1 pack, retiring the 2 older packs).
	gen3Repo, err := sync1.WithWriteLockAndFlush(ctx, repo.ID, "alice@company.com", func(_ string, _ *Repository) error {
		if err := os.WriteFile(filepath.Join(workDir, "f3.txt"), []byte("three\n"), 0o644); err != nil {
			return err
		}
		runGitCmd(t, workDir, "git", "add", ".")
		runGitCmd(t, workDir, "git", "commit", "-m", "Commit 3")
		runGitCmd(t, workDir, "git", "push", "origin", "main")
		return nil
	})
	if err != nil {
		t.Fatalf("Push 3 (compaction) failed: %v", err)
	}
	if gen3Repo.Generation != 3 || len(gen3Repo.Packs) != 1 {
		t.Fatalf("after Push 3 expected gen=3 and 1 consolidated pack, got gen=%d packs=%v", gen3Repo.Generation, gen3Repo.Packs)
	}
	if len(gen3Repo.RetiredPacks) != 2 {
		t.Fatalf("expected 2 retired packs recorded during grace window, got %v", gen3Repo.RetiredPacks)
	}

	// Verify all 3 pack pairs (6 files: 2 retired + 1 active) STILL exist in GCS during the grace window,
	// so a peer Cloud Run instance mid-download of Generation 2's packs succeeds without 404!
	gcsPackDir := filepath.Join(gcsMockDir, "repos", repo.ID, "packs")
	entriesDuringGrace, err := os.ReadDir(gcsPackDir)
	if err != nil {
		t.Fatalf("ReadDir gcsPackDir during grace: %v", err)
	}
	if len(entriesDuringGrace) != 6 {
		t.Fatalf("expected 6 files (3 pack pairs) in GCS during grace window, got %d", len(entriesDuringGrace))
	}

	peerSync, err := NewSyncManager(meta, objStore, peerTmp, 500, 3, time.Second)
	if err != nil {
		t.Fatalf("NewSyncManager peer: %v", err)
	}
	peerRepoDir := peerSync.RepoDir(repo.ID)
	if err := initBareRepo(ctx, peerRepoDir, gen2Repo.DefaultBranch); err != nil {
		t.Fatalf("initBareRepo peer: %v", err)
	}
	if err := peerSync.syncPacksFromGCS(ctx, repo.ID, peerRepoDir, gen2Repo.Packs); err != nil {
		t.Fatalf("in-flight peer syncPacksFromGCS for pre-compaction Generation 2 failed: %v", err)
	}

	// Verify MutateRepository preserves RetiredPacks during the grace window.
	if _, err := meta.MutateRepository(ctx, repo.ID, func(cur *Repository) error {
		cur.Description = "metadata update during grace window"
		cur.RetiredPacks = nil
		return nil
	}); err != nil {
		t.Fatalf("MutateRepository during grace: %v", err)
	}

	// 4. Wait for the 250ms grace window to expire, then hydrate on cold instance 3 and verify sweep deletes retired packs!
	time.Sleep(280 * time.Millisecond)

	sync3, err := NewSyncManager(meta, objStore, instance3Tmp, 500, 3, time.Second)
	if err != nil {
		t.Fatalf("NewSyncManager 3: %v", err)
	}
	sync3.SetPackDeleteGracePeriod(250 * time.Millisecond)

	hydratedDir, _, release3, err := sync3.HydrateRepo(ctx, repo.ID)
	if err != nil {
		t.Fatalf("HydrateRepo on instance 3 after grace window failed: %v", err)
	}
	if out, err := runStoreGit(ctx, hydratedDir, "show", "refs/heads/main:f3.txt"); err != nil || strings.TrimSpace(out) != "three" {
		release3()
		t.Fatalf("unexpected f3.txt content after sweep: out=%q err=%v", out, err)
	}
	release3()

	entriesAfterSweep, err := os.ReadDir(gcsPackDir)
	if err != nil {
		t.Fatalf("ReadDir gcsPackDir after sweep: %v", err)
	}
	if len(entriesAfterSweep) != 2 {
		var names []string
		for _, e := range entriesAfterSweep {
			names = append(names, e.Name())
		}
		t.Fatalf("expected only 2 files (1 active pack + 1 idx) in GCS after grace window sweep, got %d: %v", len(entriesAfterSweep), names)
	}

	afterSweepRepo, err := meta.GetRepository(ctx, repo.ID)
	if err != nil {
		t.Fatalf("GetRepository after sweep: %v", err)
	}
	if len(afterSweepRepo.RetiredPacks) != 0 {
		t.Fatalf("expected RetiredPacks to be pruned after sweep, got %v", afterSweepRepo.RetiredPacks)
	}
}
