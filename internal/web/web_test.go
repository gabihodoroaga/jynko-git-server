package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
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
	runGit(t, workDir, "config", "user.name", "Web Tester")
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

func TestWebUIAllViewsAndWorkflows(t *testing.T) {
	ctx := context.Background()
	meta := store.NewMemoryStore()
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
	webHandler, err := NewHandler(meta, syncMgr, prSvc, csrSvc, govEngine, authn)
	if err != nil {
		t.Fatalf("NewHandler: %v", err)
	}

	// 1. Create repository via POST /repos/new
	form := url.Values{
		"owner":       {"acme"},
		"name":        {"webapp"},
		"description": {"Core web application"},
		"visibility":  {"internal"},
	}
	req := httptest.NewRequest(http.MethodPost, "/repos/new", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	webHandler.ServeHTTP(rec, req)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("POST /repos/new expected 303 redirect, got %d: %s", rec.Code, rec.Body.String())
	}

	// Seed commits into acme/webapp (`main` and `feat/ui`)
	repoID := store.RepoID("acme", "webapp")
	_, err = syncMgr.WithWriteLockAndFlush(ctx, repoID, "alice@company.com", func(repoDir string, _ *store.Repository) error {
		seedBareRepoBranch(t, repoDir, "main", map[string]string{
			"README.md": "# Acme WebApp\nWelcome to Acme WebApp.",
			"app.go":    "package main\nfunc main() {}\n",
		}, "Initial commit")
		seedBareRepoBranch(t, repoDir, "feat/ui", map[string]string{
			"app.go": "package main\nfunc renderUI() {}\nfunc main() {}\n",
		}, "feat: add renderUI")
		return nil
	})
	if err != nil {
		t.Fatalf("seed acme/webapp: %v", err)
	}

	// 2. Render Dashboard (`GET /`)
	req = httptest.NewRequest(http.MethodGet, "/", nil)
	rec = httptest.NewRecorder()
	webHandler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "acme / webapp") {
		t.Fatalf("GET / failed: code=%d body=%s", rec.Code, rec.Body.String())
	}

	// 3. Render Repo Code Tree (`GET /repos/acme/webapp`) & File Blob (`GET /repos/acme/webapp/blob/main/README.md`)
	req = httptest.NewRequest(http.MethodGet, "/repos/acme/webapp", nil)
	rec = httptest.NewRecorder()
	webHandler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Welcome to Acme WebApp.") {
		t.Fatalf("GET /repos/acme/webapp failed: code=%d body=%s", rec.Code, rec.Body.String())
	}

	req = httptest.NewRequest(http.MethodGet, "/repos/acme/webapp/blob/main/README.md", nil)
	rec = httptest.NewRecorder()
	webHandler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Acme WebApp") {
		t.Fatalf("GET /repos/acme/webapp/blob/main/README.md failed: code=%d", rec.Code)
	}

	// Verify blob view on a branch whose name contains `/` (`feat/ui`)
	req = httptest.NewRequest(http.MethodGet, "/repos/acme/webapp/blob/feat/ui/app.go", nil)
	rec = httptest.NewRecorder()
	webHandler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "renderUI") {
		t.Fatalf("GET /repos/acme/webapp/blob/feat/ui/app.go failed: code=%d body=%s", rec.Code, rec.Body.String())
	}

	// 4. Render Branch Compare (`GET /repos/acme/webapp/compare?base=main&head=feat/ui`)
	req = httptest.NewRequest(http.MethodGet, "/repos/acme/webapp/compare?base=main&head=feat/ui", nil)
	rec = httptest.NewRecorder()
	webHandler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "feat: add renderUI") {
		t.Fatalf("GET /repos/acme/webapp/compare failed: code=%d", rec.Code)
	}

	// 5. Open Pull Request (`POST /repos/acme/webapp/pulls`)
	prForm := url.Values{
		"title":         {"Add renderUI"},
		"description":   {"Adds UI rendering helper"},
		"source_branch": {"feat/ui"},
		"target_branch": {"main"},
	}
	req = httptest.NewRequest(http.MethodPost, "/repos/acme/webapp/pulls", strings.NewReader(prForm.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec = httptest.NewRecorder()
	webHandler.ServeHTTP(rec, req)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("POST /repos/acme/webapp/pulls expected 303, got %d", rec.Code)
	}

	// 6. View PR #1 (`GET /repos/acme/webapp/pulls/1`) & Merge PR #1 (`POST /repos/acme/webapp/pulls/1/merge`)
	req = httptest.NewRequest(http.MethodGet, "/repos/acme/webapp/pulls/1", nil)
	rec = httptest.NewRecorder()
	webHandler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Add renderUI") {
		t.Fatalf("GET /repos/acme/webapp/pulls/1 failed: code=%d", rec.Code)
	}

	mergeForm := url.Values{
		"strategy":             {"merge"},
		"delete_source_branch": {"true"},
	}
	req = httptest.NewRequest(http.MethodPost, "/repos/acme/webapp/pulls/1/merge", strings.NewReader(mergeForm.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec = httptest.NewRecorder()
	webHandler.ServeHTTP(rec, req)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("POST /repos/acme/webapp/pulls/1/merge expected 303, got %d", rec.Code)
	}

	// 7. Render Repo Settings (`GET /repos/acme/webapp/settings`)
	req = httptest.NewRequest(http.MethodGet, "/repos/acme/webapp/settings", nil)
	rec = httptest.NewRecorder()
	webHandler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Protected Branches") {
		t.Fatalf("GET /repos/acme/webapp/settings failed: code=%d", rec.Code)
	}
}
