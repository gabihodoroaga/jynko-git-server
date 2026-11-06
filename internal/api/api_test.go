package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gabihodoroaga/jinko-git-server/internal/auth"
	"github.com/gabihodoroaga/jinko-git-server/internal/csr"
	"github.com/gabihodoroaga/jinko-git-server/internal/gitserver"
	"github.com/gabihodoroaga/jinko-git-server/internal/governance"
	"github.com/gabihodoroaga/jinko-git-server/internal/pr"
	"github.com/gabihodoroaga/jinko-git-server/internal/store"
)

func runGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
	}
}

func seedBareRepoBranch(t *testing.T, bareRepoDir, branch string, files map[string]string, msg string) {
	t.Helper()
	ctx := context.Background()
	workDir := t.TempDir()

	runGit(t, workDir, "init")
	runGit(t, workDir, "config", "user.name", "API Tester")
	runGit(t, workDir, "config", "user.email", "alice@company.com")
	runGit(t, workDir, "remote", "add", "origin", bareRepoDir)

	refs, _ := gitserver.ShowRefs(ctx, bareRepoDir)
	if len(refs) > 0 {
		runGit(t, workDir, "fetch", "origin")
		if _, ok := refs["refs/heads/"+branch]; ok {
			runGit(t, workDir, "checkout", "-B", branch, "origin/"+branch)
		} else if _, ok := refs["refs/heads/main"]; ok {
			runGit(t, workDir, "checkout", "-B", branch, "origin/main")
		} else {
			runGit(t, workDir, "checkout", "-B", branch)
		}
	} else {
		runGit(t, workDir, "checkout", "-B", branch)
	}

	for relPath, content := range files {
		full := filepath.Join(workDir, filepath.FromSlash(relPath))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatalf("write: %v", err)
		}
	}

	runGit(t, workDir, "add", "-A")
	runGit(t, workDir, "commit", "-m", msg)
	runGit(t, workDir, "push", "origin", "HEAD:refs/heads/"+branch)
}

func TestGinRESTAPIEndpointsAndPersistence(t *testing.T) {
	ctx := context.Background()
	metaPath := filepath.Join(t.TempDir(), "metadata.json")
	meta, err := store.NewFileBackedMemoryStore(metaPath)
	if err != nil {
		t.Fatalf("NewFileBackedMemoryStore: %v", err)
	}
	obj, err := store.NewLocalObjectStorage(t.TempDir())
	if err != nil {
		t.Fatalf("NewLocalObjectStorage: %v", err)
	}
	syncMgr, err := store.NewSyncManager(meta, obj, t.TempDir(), 512*1024*1024, 50, 30*time.Second)
	if err != nil {
		t.Fatalf("NewSyncManager: %v", err)
	}
	govEngine := governance.NewEngine(meta, nil)
	prSvc := pr.NewService(meta, syncMgr, govEngine)
	csrSvc := csr.NewService(meta, syncMgr, func(ctx context.Context) (string, error) {
		return "mock-token", nil
	}, nil)
	authn := auth.NewAuthenticator("test-audience", true, "alice@company.com", nil)

	srv := NewServer(RouterConfig{
		Meta:      meta,
		SyncMgr:   syncMgr,
		PRSvc:     prSvc,
		CSRSvc:    csrSvc,
		GovEngine: govEngine,
		Authn:     authn,
	})

	doJSON := func(method, url string, payload any) *httptest.ResponseRecorder {
		t.Helper()
		var body *bytes.Reader
		if payload != nil {
			raw, _ := json.Marshal(payload)
			body = bytes.NewReader(raw)
		} else {
			body = bytes.NewReader(nil)
		}
		req := httptest.NewRequest(method, url, body)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		return rec
	}

	// 1. Create repository via POST /api/v1/repos
	rec := doJSON(http.MethodPost, "/api/v1/repos", map[string]any{
		"owner":       "acme",
		"name":        "jinko-service",
		"description": "Jinko Core Service",
		"visibility":  "internal",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /api/v1/repos expected 201, got %d: %s", rec.Code, rec.Body.String())
	}

	// Verify file-backed MemoryStore persisted the repository across a store reload
	reloadedMeta, err := store.NewFileBackedMemoryStore(metaPath)
	if err != nil {
		t.Fatalf("reload NewFileBackedMemoryStore: %v", err)
	}
	if _, err := reloadedMeta.GetRepository(ctx, store.RepoID("acme", "jinko-service")); err != nil {
		t.Fatalf("expected acme/jinko-service to persist across restart: %v", err)
	}

	// Seed `main` and slash-named branch `feature/hodo-001`
	repoID := store.RepoID("acme", "jinko-service")
	_, err = syncMgr.WithWriteLockAndFlush(ctx, repoID, "alice@company.com", func(repoDir string, _ *store.Repository) error {
		seedBareRepoBranch(t, repoDir, "main", map[string]string{
			"README.md": "# Jinko Service\n",
			"main.go":   "package main\nfunc main() {}\n",
		}, "Initial commit")
		seedBareRepoBranch(t, repoDir, "feature/hodo-001", map[string]string{
			"README.md": "# Jinko Service\nUpdated in feature/hodo-001\n",
			"main.go":   "package main\nfunc hodo001() {}\nfunc main() {}\n",
		}, "feat: hodo-001 implementation")
		return nil
	})
	if err != nil {
		t.Fatalf("seed repo: %v", err)
	}

	// 2. Test Tree & Blob with slash-containing branch `feature/hodo-001`
	rec = doJSON(http.MethodGet, "/api/v1/repos/acme/jinko-service/tree?ref=feature/hodo-001", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Updated in feature/hodo-001") {
		t.Fatalf("GET /tree?ref=feature/hodo-001 failed: code=%d body=%s", rec.Code, rec.Body.String())
	}

	rec = doJSON(http.MethodGet, "/api/v1/repos/acme/jinko-service/blob?ref=feature/hodo-001&path=main.go", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "hodo001()") {
		t.Fatalf("GET /blob?ref=feature/hodo-001&path=main.go failed: code=%d body=%s", rec.Code, rec.Body.String())
	}

	// 3. Test Compare (`GET /api/v1/repos/acme/jinko-service/compare?base=main&head=feature/hodo-001`)
	rec = doJSON(http.MethodGet, "/api/v1/repos/acme/jinko-service/compare?base=main&head=feature/hodo-001", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"totalFiles":2`) {
		t.Fatalf("GET /compare failed: code=%d body=%s", rec.Code, rec.Body.String())
	}

	// 4. Test PR Lifecycle (`POST /pulls`, `POST /comments`, `POST /reviews`, `POST /merge`)
	rec = doJSON(http.MethodPost, "/api/v1/repos/acme/jinko-service/pulls", map[string]any{
		"title":        "Implement HODO-001",
		"description":  "Implements feature/hodo-001",
		"sourceBranch": "feature/hodo-001",
		"targetBranch": "main",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /pulls expected 201, got %d: %s", rec.Code, rec.Body.String())
	}

	rec = doJSON(http.MethodPost, "/api/v1/repos/acme/jinko-service/pulls/1/comments", map[string]any{
		"body":     "Inline comment on main.go line 2",
		"filePath": "main.go",
		"line":     2,
		"side":     "RIGHT",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /pulls/1/comments expected 201, got %d: %s", rec.Code, rec.Body.String())
	}

	rec = doJSON(http.MethodPost, "/api/v1/repos/acme/jinko-service/pulls/1/reviews", map[string]any{
		"state": "APPROVED",
		"body":  "LGTM",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /pulls/1/reviews expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	rec = doJSON(http.MethodPost, "/api/v1/repos/acme/jinko-service/pulls/1/merge", map[string]any{
		"strategy":           "merge",
		"deleteSourceBranch": true,
	})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"status":"merged"`) {
		t.Fatalf("POST /pulls/1/merge failed: code=%d body=%s", rec.Code, rec.Body.String())
	}
}
