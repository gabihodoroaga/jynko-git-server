package store

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gabrielhodoroaga/git-cloud-server/internal/gitserver"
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
		data, err := gitserver.ReadBlob(ctx, hydratedDir, "refs/heads/main", name)
		if err != nil {
			t.Fatalf("ReadBlob(%s) on cold-hydrated repo failed: %v", name, err)
		}
		if strings.TrimSpace(string(data)) != fmt.Sprintf("commit %d", i) {
			t.Fatalf("unexpected content for %s: %q", name, string(data))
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
