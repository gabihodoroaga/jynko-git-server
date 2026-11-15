package csr

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gabihodoroaga/jynko-git-server/internal/auth"
	"github.com/gabihodoroaga/jynko-git-server/internal/gitserver"
	"github.com/gabihodoroaga/jynko-git-server/internal/store"
)

type roundTripFunc func(req *http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestCSRDiscoveryImportAndWriteThroughMirror(t *testing.T) {
	ctx := context.Background()
	rootDir := t.TempDir()
	tmpReposDir := filepath.Join(rootDir, "tmp-repos")
	gcsBucketDir := filepath.Join(rootDir, "gcs-bucket")
	csrBareDir := filepath.Join(rootDir, "csr-upstream.git")
	seedWorkDir := filepath.Join(rootDir, "seed-work")

	// 1. Seed a simulated upstream Cloud Source Repository with commits, branches, and a tag.
	if err := gitserver.InitBareRepo(ctx, csrBareDir, "refs/heads/main"); err != nil {
		t.Fatalf("InitBareRepo csrBareDir failed: %v", err)
	}
	runTestGit(t, rootDir, "clone", csrBareDir, seedWorkDir)
	runTestGit(t, seedWorkDir, "config", "user.name", "Alice")
	runTestGit(t, seedWorkDir, "config", "user.email", "alice@company.com")
	runTestGit(t, seedWorkDir, "checkout", "-b", "main")
	if err := os.WriteFile(filepath.Join(seedWorkDir, "service.go"), []byte("package main\n// v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, seedWorkDir, "add", ".")
	runTestGit(t, seedWorkDir, "commit", "-m", "Initial CSR commit")
	runTestGit(t, seedWorkDir, "tag", "v1.0.0")
	runTestGit(t, seedWorkDir, "push", "origin", "main", "--tags")

	runTestGit(t, seedWorkDir, "checkout", "-b", "release/v1")
	if err := os.WriteFile(filepath.Join(seedWorkDir, "release.txt"), []byte("v1.0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, seedWorkDir, "add", ".")
	runTestGit(t, seedWorkDir, "commit", "-m", "Release branch commit")
	runTestGit(t, seedWorkDir, "push", "origin", "release/v1")

	// 2. Initialize MetadataStore, ObjectStorage, SyncManager, and CSR Service.
	meta := store.NewMemoryStore()
	objStore, err := store.NewLocalObjectStorage(gcsBucketDir)
	if err != nil {
		t.Fatalf("NewLocalObjectStorage failed: %v", err)
	}
	syncMgr, err := store.NewSyncManager(meta, objStore, tmpReposDir, 500, 10, 30*time.Second)
	if err != nil {
		t.Fatalf("NewSyncManager failed: %v", err)
	}

	// Provide empty token in local file-remote test so `git fetch`/`git push` runs against local csrBareDir.
	svc := NewService(
		meta,
		syncMgr,
		func(_ context.Context) (string, error) { return "", nil },
		func(_, _ string) string { return csrBareDir },
	)

	mockHTTPClient := &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			if req.URL.Path != "/v1/projects/acme-prod/repos" {
				return &http.Response{
					StatusCode: http.StatusNotFound,
					Body:       io.NopCloser(strings.NewReader("not found")),
				}, nil
			}
			payload := `{
				"repos": [
					{
						"name": "projects/acme-prod/repos/billing-service",
						"url": "https://source.developers.google.com/p/acme-prod/r/billing-service",
						"size": "49152"
					}
				]
			}`
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(strings.NewReader(payload)),
				Header:     make(http.Header),
			}, nil
		}),
	}
	svc.SetAPIBaseURL("https://sourcerepo.googleapis.com", mockHTTPClient)

	// 3. Test CSR Discovery before import.
	discovered, err := svc.ListProjectRepos(ctx, "acme-prod", "alice@company.com")
	if err != nil {
		t.Fatalf("ListProjectRepos failed: %v", err)
	}
	if len(discovered) != 1 || discovered[0].Name != "billing-service" || discovered[0].AlreadyImported {
		t.Fatalf("unexpected discovered repos before import: %+v", discovered)
	}

	// 4. Test 1-Click Bare Import from CSR into GCS + Firestore with Write-Through Mirror enabled.
	importedRepo, err := svc.ImportRepository(ctx, ImportRequest{
		GCPProject:               "acme-prod",
		CSRRepoName:              "billing-service",
		Owner:                    "acme",
		OwnerEmail:               "alice@company.com",
		Visibility:               store.VisibilityInternal,
		EnableWriteThroughMirror: true,
	})
	if err != nil {
		t.Fatalf("ImportRepository failed: %v", err)
	}
	if importedRepo.Generation != 1 || len(importedRepo.Packs) != 1 {
		t.Fatalf("expected generation=1 and 1 consolidated pack after CSR import, got gen=%d packs=%v", importedRepo.Generation, importedRepo.Packs)
	}
	if !importedRepo.CSRWriteThroughMirror || importedRepo.CSRLastSyncStatus != "imported" {
		t.Fatalf("unexpected CSR status on imported repo: %+v", importedRepo)
	}

	// Verify branches and tags were imported into Firestore.
	refs, err := meta.GetRefs(ctx, importedRepo.ID)
	if err != nil {
		t.Fatalf("GetRefs failed: %v", err)
	}
	if refs["refs/heads/main"] == "" || refs["refs/heads/release/v1"] == "" || refs["refs/tags/v1.0.0"] == "" {
		t.Fatalf("expected main, release/v1, and v1.0.0 refs in Firestore, got %v", refs)
	}

	// Discovery now marks `AlreadyImported: true`.
	discoveredAfter, err := svc.ListProjectRepos(ctx, "acme-prod", "alice@company.com")
	if err != nil {
		t.Fatalf("ListProjectRepos after import failed: %v", err)
	}
	if !discoveredAfter[0].AlreadyImported || !discoveredAfter[0].CSRWriteThroughMirror {
		t.Fatalf("expected AlreadyImported=true and CSRWriteThroughMirror=true, got %+v", discoveredAfter[0])
	}

	// 5. Test Pattern A Write-Through Mirror: commit a new change in `git-cloud-server` and verify it mirrors to CSR!
	_, err = syncMgr.WithWriteLockAndFlush(ctx, importedRepo.ID, "alice@company.com", func(repoDir string, _ *store.Repository) error {
		mainSHA := refs["refs/heads/main"]
		mergeRes, err := gitserver.MergeTree(ctx, repoDir, "refs/heads/main", "refs/heads/release/v1")
		if err != nil {
			return err
		}
		newCommitSHA, err := gitserver.CommitTree(ctx, repoDir, mergeRes.TreeSHA, []string{mainSHA, refs["refs/heads/release/v1"]}, "Alice", "alice@company.com", "Merge release/v1 into main in git-cloud-server")
		if err != nil {
			return err
		}
		return gitserver.UpdateRef(ctx, repoDir, "refs/heads/main", newCommitSHA)
	})
	if err != nil {
		t.Fatalf("WithWriteLockAndFlush merge failed: %v", err)
	}

	// Verify CSR upstream bare repository automatically received the new commit on `refs/heads/main`!
	csrBlob, err := gitserver.ReadBlob(ctx, csrBareDir, "refs/heads/main", "release.txt")
	if err != nil || strings.TrimSpace(string(csrBlob)) != "v1.0" {
		t.Fatalf("expected release.txt on upstream CSR main branch after write-through mirror, got err=%v blob=%q", err, string(csrBlob))
	}

	syncedRepo, _ := meta.GetRepository(ctx, importedRepo.ID)
	if syncedRepo.CSRLastSyncStatus != "success" {
		t.Fatalf("expected CSRLastSyncStatus == 'success', got %q", syncedRepo.CSRLastSyncStatus)
	}

	// 6. Disconnect CSR once migration is complete.
	disconnected, err := svc.ConfigureMirror(ctx, importedRepo.ID, "", "", false)
	if err != nil {
		t.Fatalf("ConfigureMirror disconnect failed: %v", err)
	}
	if disconnected.CSRWriteThroughMirror || disconnected.CSRRepoName != "" {
		t.Fatalf("expected CSR mirror disconnected, got %+v", disconnected)
	}

	// 7. Security (C-6): Prevent overwrite / mirror-hijack of existing repositories, enforce RBAC on ListProjectRepos, and validate GCP project / CSR repo names!
	_, err = svc.ImportRepository(ctx, ImportRequest{
		GCPProject:               "acme-prod",
		CSRRepoName:              "billing-service",
		Owner:                    "acme",
		TargetRepoName:           "billing-service",
		OwnerEmail:               "mallory@company.com",
		EnableWriteThroughMirror: true,
	})
	if !errors.Is(err, auth.ErrForbidden) {
		t.Fatalf("expected non-admin overwrite/hijack attempt to fail with ErrForbidden, got: %v", err)
	}

	// Even admin cannot destructively re-import over a non-empty repository (generation > 0)
	_, err = svc.ImportRepository(ctx, ImportRequest{
		GCPProject:               "acme-prod",
		CSRRepoName:              "billing-service",
		Owner:                    "acme",
		TargetRepoName:           "billing-service",
		OwnerEmail:               "alice@company.com",
		EnableWriteThroughMirror: true,
	})
	if !errors.Is(err, store.ErrAlreadyExists) {
		t.Fatalf("expected re-import over non-empty repo to fail with ErrAlreadyExists, got: %v", err)
	}

	// Verify victim repo mirror remained disconnected (not hijacked)
	afterAttempt, _ := meta.GetRepository(ctx, importedRepo.ID)
	if afterAttempt.CSRWriteThroughMirror || afterAttempt.CSRProject != "" {
		t.Fatalf("victim repository mirror config was hijacked: %+v", afterAttempt)
	}

	// Private repo visibility in ListProjectRepos: link a private repo owned by Alice and ensure Mallory cannot see its metadata
	privImported, err := svc.ImportRepository(ctx, ImportRequest{
		GCPProject:               "acme-prod",
		CSRRepoName:              "billing-service",
		Owner:                    "alice",
		TargetRepoName:           "private-billing",
		OwnerEmail:               "alice@company.com",
		Visibility:               store.VisibilityPrivate,
		EnableWriteThroughMirror: true,
	})
	if err != nil {
		t.Fatalf("ImportRepository private-billing: %v", err)
	}
	aliceView, err := svc.ListProjectRepos(ctx, "acme-prod", "alice@company.com")
	if err != nil || !aliceView[0].AlreadyImported || aliceView[0].ImportedRepoID != privImported.ID {
		t.Fatalf("expected Alice to see her private imported repo in ListProjectRepos, got err=%v view=%+v", err, aliceView)
	}
	malloryView, err := svc.ListProjectRepos(ctx, "acme-prod", "mallory@company.com")
	if err != nil {
		t.Fatalf("ListProjectRepos(mallory): %v", err)
	}
	if malloryView[0].AlreadyImported || malloryView[0].ImportedRepoID != "" || malloryView[0].CSRWriteThroughMirror {
		t.Fatalf("RBAC leak: Mallory saw Alice's private imported repo metadata: %+v", malloryView[0])
	}

	// Reject invalid GCP project IDs and CSR repo names
	for _, badProj := range []string{"../evil", "UPPERCASE-1", "short", "-leading", "trailing-", "proj?x=1"} {
		if _, err := svc.ListProjectRepos(ctx, badProj, "alice@company.com"); !errors.Is(err, store.ErrInvalidIdentifier) {
			t.Fatalf("expected invalid gcpProject %q to fail with ErrInvalidIdentifier, got: %v", badProj, err)
		}
	}
	for _, badCSRRepo := range []string{"../secret", "-upload-pack", "a//b", "/leading", "repo?token=leak"} {
		_, err := svc.ImportRepository(ctx, ImportRequest{
			GCPProject:  "acme-prod",
			CSRRepoName: badCSRRepo,
			Owner:       "alice",
			OwnerEmail:  "alice@company.com",
		})
		if !errors.Is(err, store.ErrInvalidIdentifier) {
			t.Fatalf("expected invalid csrRepoName %q to fail with ErrInvalidIdentifier, got: %v", badCSRRepo, err)
		}
	}
}

func TestCSRImportPreservesNonMainRemoteDefaultBranch(t *testing.T) {
	ctx := context.Background()
	rootDir := t.TempDir()
	csrBareDir := filepath.Join(rootDir, "csr-develop.git")
	seedWorkDir := filepath.Join(rootDir, "seed-develop")

	// Seed a CSR upstream repository whose symbolic HEAD is `refs/heads/develop`,
	// even though a secondary `refs/heads/main` branch also exists.
	if err := gitserver.InitBareRepo(ctx, csrBareDir, "refs/heads/develop"); err != nil {
		t.Fatalf("InitBareRepo: %v", err)
	}
	runTestGit(t, rootDir, "clone", csrBareDir, seedWorkDir)
	runTestGit(t, seedWorkDir, "config", "user.name", "Alice")
	runTestGit(t, seedWorkDir, "config", "user.email", "alice@company.com")
	runTestGit(t, seedWorkDir, "checkout", "-b", "develop")
	if err := os.WriteFile(filepath.Join(seedWorkDir, "README.md"), []byte("# Develop Default\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, seedWorkDir, "add", ".")
	runTestGit(t, seedWorkDir, "commit", "-m", "develop commit")
	runTestGit(t, seedWorkDir, "push", "origin", "develop")

	runTestGit(t, seedWorkDir, "checkout", "-b", "main")
	if err := os.WriteFile(filepath.Join(seedWorkDir, "legacy.txt"), []byte("legacy\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, seedWorkDir, "add", ".")
	runTestGit(t, seedWorkDir, "commit", "-m", "secondary main branch")
	runTestGit(t, seedWorkDir, "push", "origin", "main")

	meta := store.NewMemoryStore()
	objStore, err := store.NewLocalObjectStorage(filepath.Join(rootDir, "gcs"))
	if err != nil {
		t.Fatal(err)
	}
	syncMgr, err := store.NewSyncManager(meta, objStore, filepath.Join(rootDir, "tmp"), 500, 10, 30*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(
		meta,
		syncMgr,
		func(_ context.Context) (string, error) { return "", nil },
		func(_, _ string) string { return csrBareDir },
	)

	imported, err := svc.ImportRepository(ctx, ImportRequest{
		GCPProject:     "acme-prod",
		CSRRepoName:    "legacy-develop-service",
		Owner:          "acme",
		TargetRepoName: "legacy-develop-service",
		OwnerEmail:     "alice@company.com",
		Visibility:     store.VisibilityPrivate,
	})
	if err != nil {
		t.Fatalf("ImportRepository: %v", err)
	}
	if imported.DefaultBranch != "refs/heads/develop" {
		t.Fatalf("expected imported DefaultBranch to match remote HEAD refs/heads/develop, got %q", imported.DefaultBranch)
	}
}

func runTestGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
	}
}
