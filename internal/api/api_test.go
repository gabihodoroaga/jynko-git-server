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

	"github.com/gabihodoroaga/jynko-git-server/internal/auth"
	"github.com/gabihodoroaga/jynko-git-server/internal/csr"
	"github.com/gabihodoroaga/jynko-git-server/internal/gitserver"
	"github.com/gabihodoroaga/jynko-git-server/internal/governance"
	"github.com/gabihodoroaga/jynko-git-server/internal/pr"
	"github.com/gabihodoroaga/jynko-git-server/internal/store"
	"github.com/gabihodoroaga/jynko-git-server/internal/version"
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
	syncMgr, err := store.NewSyncManager(meta, obj, t.TempDir(), 512, 50, 30*time.Second)
	if err != nil {
		t.Fatalf("NewSyncManager: %v", err)
	}
	govEngine := governance.NewEngine(meta, nil)
	prSvc := pr.NewService(meta, syncMgr, govEngine)
	csrSvc := csr.NewService(meta, syncMgr, func(ctx context.Context) (string, error) {
		return "mock-token", nil
	}, nil)
	authn := auth.NewAuthenticator("test-audience", true, "alice@company.com", func(ctx context.Context, token, audience string) (string, error) {
		if email, ok := strings.CutPrefix(token, "user:"); ok {
			return email, nil
		}
		return "", auth.ErrUnauthenticated
	})

	srv := NewServer(RouterConfig{
		Meta:      meta,
		SyncMgr:   syncMgr,
		PRSvc:     prSvc,
		CSRSvc:    csrSvc,
		GovEngine: govEngine,
		Authn:     authn,
	})

	doJSONAs := func(userToken, method, url string, payload any) *httptest.ResponseRecorder {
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
		if userToken != "" {
			req.Header.Set("X-Goog-IAP-JWT-Assertion", userToken)
		}
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		return rec
	}
	doJSON := func(method, url string, payload any) *httptest.ResponseRecorder {
		return doJSONAs("", method, url, payload)
	}

	// 0. Reject invalid / shell-injection / collision repository identifiers with 400 Bad Request
	for _, bad := range []map[string]any{
		{"owner": "acme", "name": "pwn$(id)"},
		{"owner": "a__b", "name": "service"},
		{"owner": "acme", "name": ".."},
		{"owner": "acme", "name": "-bad-flag"},
	} {
		badRec := doJSON(http.MethodPost, "/api/v1/repos", bad)
		if badRec.Code != http.StatusBadRequest {
			t.Fatalf("POST /api/v1/repos(%v) expected 400, got %d: %s", bad, badRec.Code, badRec.Body.String())
		}
	}

	// 1. Create repository via POST /api/v1/repos
	rec := doJSON(http.MethodPost, "/api/v1/repos", map[string]any{
		"owner":       "acme",
		"name":        "jynko-service",
		"description": "jynko Core Service",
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
	if _, err := reloadedMeta.GetRepository(ctx, store.RepoID("acme", "jynko-service")); err != nil {
		t.Fatalf("expected acme/jynko-service to persist across restart: %v", err)
	}

	// Seed `main` and slash-named branch `feature/hodo-001`
	repoID := store.RepoID("acme", "jynko-service")
	_, err = syncMgr.WithWriteLockAndFlush(ctx, repoID, "alice@company.com", func(repoDir string, _ *store.Repository) error {
		seedBareRepoBranch(t, repoDir, "main", map[string]string{
			"README.md": "# jynko Service\n",
			"main.go":   "package main\nfunc main() {}\n",
		}, "Initial commit")
		seedBareRepoBranch(t, repoDir, "feature/hodo-001", map[string]string{
			"README.md": "# jynko Service\nUpdated in feature/hodo-001\n",
			"main.go":   "package main\nfunc hodo001() {}\nfunc main() {}\n",
		}, "feat: hodo-001 implementation")
		return nil
	})
	if err != nil {
		t.Fatalf("seed repo: %v", err)
	}

	// 2. Test Tree & Blob with slash-containing branch `feature/hodo-001`
	rec = doJSON(http.MethodGet, "/api/v1/repos/acme/jynko-service/tree?ref=feature/hodo-001", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Updated in feature/hodo-001") {
		t.Fatalf("GET /tree?ref=feature/hodo-001 failed: code=%d body=%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"readmePath":"README.md"`) {
		t.Fatalf("GET /tree expected readmePath README.md (GITS-3), body=%s", rec.Body.String())
	}

	rec = doJSON(http.MethodGet, "/api/v1/repos/acme/jynko-service/blob?ref=feature/hodo-001&path=main.go", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "hodo001()") {
		t.Fatalf("GET /blob?ref=feature/hodo-001&path=main.go failed: code=%d body=%s", rec.Code, rec.Body.String())
	}

	// 2b. Security regression (H-1): reject Git flag injection & path traversal with 400 Bad Request
	probePath := filepath.Join(t.TempDir(), "api-flag-injection")
	for _, badURL := range []string{
		"/api/v1/repos/acme/jynko-service/tree?ref=--output=" + probePath,
		"/api/v1/repos/acme/jynko-service/tree?ref=main&path=../etc",
		"/api/v1/repos/acme/jynko-service/blob?ref=--output=" + probePath + "&path=README.md",
		"/api/v1/repos/acme/jynko-service/blob?ref=main&path=../../etc/passwd",
		"/api/v1/repos/acme/jynko-service/commits?ref=--output=" + probePath,
		"/api/v1/repos/acme/jynko-service/compare?base=--output=" + probePath + "&head=main",
	} {
		badRec := doJSON(http.MethodGet, badURL, nil)
		if badRec.Code != http.StatusBadRequest {
			t.Fatalf("GET %s expected 400 Bad Request, got %d: %s", badURL, badRec.Code, badRec.Body.String())
		}
	}
	if _, statErr := os.Stat(probePath); !os.IsNotExist(statErr) {
		t.Fatalf("CRITICAL: Git flag injection created probe file %s!", probePath)
	}

	// 3. Test Compare (`GET /api/v1/repos/acme/jynko-service/compare?base=main&head=feature/hodo-001`)
	rec = doJSON(http.MethodGet, "/api/v1/repos/acme/jynko-service/compare?base=main&head=feature/hodo-001", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"totalFiles":2`) {
		t.Fatalf("GET /compare failed: code=%d body=%s", rec.Code, rec.Body.String())
	}

	// 4. Test PR Lifecycle (`POST /pulls`, `POST /comments`, `POST /reviews`, `POST /merge`)
	rec = doJSON(http.MethodPost, "/api/v1/repos/acme/jynko-service/pulls", map[string]any{
		"title":        "Implement HODO-001",
		"description":  "Implements feature/hodo-001",
		"sourceBranch": "feature/hodo-001",
		"targetBranch": "main",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /pulls expected 201, got %d: %s", rec.Code, rec.Body.String())
	}

	rec = doJSON(http.MethodPost, "/api/v1/repos/acme/jynko-service/pulls/1/comments", map[string]any{
		"body":     "Inline comment on main.go line 2",
		"filePath": "main.go",
		"line":     2,
		"side":     "RIGHT",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /pulls/1/comments expected 201, got %d: %s", rec.Code, rec.Body.String())
	}

	// Self-approval by PR author (`alice@company.com`) MUST return 403 Forbidden (H-5)
	rec = doJSON(http.MethodPost, "/api/v1/repos/acme/jynko-service/pulls/1/reviews", map[string]any{
		"state": "APPROVED",
		"body":  "Self LGTM",
	})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("POST /pulls/1/reviews (self-approval) expected 403, got %d: %s", rec.Code, rec.Body.String())
	}

	// Read-only internal user (`viewer@company.com`) MUST return 403 on APPROVED / CHANGES_REQUESTED, 200 on COMMENTED (H-5)
	rec = doJSONAs("user:viewer@company.com", http.MethodPost, "/api/v1/repos/acme/jynko-service/pulls/1/reviews", map[string]any{
		"state": "CHANGES_REQUESTED",
		"body":  "Trying to block without write role",
	})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("POST /pulls/1/reviews (RoleRead CHANGES_REQUESTED) expected 403, got %d: %s", rec.Code, rec.Body.String())
	}
	rec = doJSONAs("user:viewer@company.com", http.MethodPost, "/api/v1/repos/acme/jynko-service/pulls/1/reviews", map[string]any{
		"state": "COMMENTED",
		"body":  "Read-only comment is fine",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /pulls/1/reviews (RoleRead COMMENTED) expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	// Grant `bob@company.com` RoleWrite: stale `headSha` returns 409 Conflict, valid approval returns 200 OK!
	if err := meta.SetCollaborator(ctx, repoID, &store.Collaborator{
		Email: "bob@company.com",
		Role:  store.RoleWrite,
	}); err != nil {
		t.Fatalf("SetCollaborator bob: %v", err)
	}
	rec = doJSONAs("user:bob@company.com", http.MethodPost, "/api/v1/repos/acme/jynko-service/pulls/1/reviews", map[string]any{
		"state":   "APPROVED",
		"body":    "Stale SHA",
		"headSha": "0000000000000000000000000000000000000001",
	})
	if rec.Code != http.StatusConflict {
		t.Fatalf("POST /pulls/1/reviews (stale headSha) expected 409, got %d: %s", rec.Code, rec.Body.String())
	}

	rec = doJSONAs("user:bob@company.com", http.MethodPost, "/api/v1/repos/acme/jynko-service/pulls/1/reviews", map[string]any{
		"state": "APPROVED",
		"body":  "LGTM",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /pulls/1/reviews expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	rec = doJSON(http.MethodPost, "/api/v1/repos/acme/jynko-service/pulls/1/merge", map[string]any{
		"strategy":           "merge",
		"deleteSourceBranch": true,
	})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"status":"merged"`) {
		t.Fatalf("POST /pulls/1/merge failed: code=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestPWAStaticRoutes(t *testing.T) {
	tempDist := t.TempDir()
	if err := os.WriteFile(filepath.Join(tempDist, "manifest.webmanifest"), []byte(`{"name":"jynko"}`), 0644); err != nil {
		t.Fatalf("failed to create manifest: %v", err)
	}
	if err := os.WriteFile(filepath.Join(tempDist, "manifest.json"), []byte(`{"name":"jynko"}`), 0644); err != nil {
		t.Fatalf("failed to create manifest.json: %v", err)
	}
	if err := os.WriteFile(filepath.Join(tempDist, "sw.js"), []byte(`// sw`), 0644); err != nil {
		t.Fatalf("failed to create sw.js: %v", err)
	}
	if err := os.WriteFile(filepath.Join(tempDist, "index.html"), []byte(`<!doctype html><html></html>`), 0644); err != nil {
		t.Fatalf("failed to create index.html: %v", err)
	}

	authn := auth.NewAuthenticator("test-audience", true, "alice@company.com", func(ctx context.Context, token, audience string) (string, error) {
		if email, ok := strings.CutPrefix(token, "user:"); ok {
			return email, nil
		}
		return "", auth.ErrUnauthenticated
	})
	srv := NewServer(RouterConfig{
		SPADistDir: tempDist,
		Authn:      authn,
	})

	// 1. Test /manifest.webmanifest
	req := httptest.NewRequest(http.MethodGet, "/manifest.webmanifest", nil)
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /manifest.webmanifest expected 200, got %d", rec.Code)
	}
	if !strings.Contains(rec.Header().Get("Content-Type"), "application/manifest+json") {
		t.Errorf("expected Content-Type application/manifest+json, got %s", rec.Header().Get("Content-Type"))
	}

	// 2. Test /sw.js
	req = httptest.NewRequest(http.MethodGet, "/sw.js", nil)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /sw.js expected 200, got %d", rec.Code)
	}
	if rec.Header().Get("Service-Worker-Allowed") != "/" {
		t.Errorf("expected Service-Worker-Allowed '/', got %s", rec.Header().Get("Service-Worker-Allowed"))
	}
	if !strings.Contains(rec.Header().Get("Content-Type"), "application/javascript") {
		t.Errorf("expected Content-Type application/javascript, got %s", rec.Header().Get("Content-Type"))
	}

	// 3. Test SPA route fallback & index.html cache-control
	req = httptest.NewRequest(http.MethodGet, "/repos/owner/repo", nil)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /repos/owner/repo expected 200, got %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "<!doctype html>") {
		t.Errorf("expected fallback to index.html, got %s", rec.Body.String())
	}
	if !strings.Contains(rec.Header().Get("Cache-Control"), "no-cache") {
		t.Errorf("expected index.html fallback Cache-Control no-cache, got %q", rec.Header().Get("Cache-Control"))
	}

	// 4. Test /api/v1/version and X-Jynko-* version headers
	expectedVer := version.Current()
	req = httptest.NewRequest(http.MethodGet, "/api/v1/version", nil)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/version expected 200, got %d", rec.Code)
	}
	if rec.Header().Get("X-Jynko-Version") != expectedVer.Version {
		t.Errorf("expected X-Jynko-Version %q, got %q", expectedVer.Version, rec.Header().Get("X-Jynko-Version"))
	}
	if rec.Header().Get("X-Jynko-Build-Id") != expectedVer.BuildID {
		t.Errorf("expected X-Jynko-Build-Id %q, got %q", expectedVer.BuildID, rec.Header().Get("X-Jynko-Build-Id"))
	}
	var verResp version.Info
	if err := json.Unmarshal(rec.Body.Bytes(), &verResp); err != nil {
		t.Fatalf("unmarshal /api/v1/version: %v", err)
	}
	if verResp.Version != expectedVer.Version || verResp.BuildID != expectedVer.BuildID {
		t.Errorf("unexpected version payload: %+v (want %+v)", verResp, expectedVer)
	}

	// 5. H-9: Missing `/downloads/*` MUST return 404 JSON (never `index.html`), while present binaries serve cleanly as attachments.
	for _, missingDL := range []string{"/downloads", "/downloads/", "/downloads/jynko-darwin-arm64"} {
		req = httptest.NewRequest(http.MethodGet, missingDL, nil)
		rec = httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("GET %s expected 404 when binary is missing, got %d: %s", missingDL, rec.Code, rec.Body.String())
		}
		if strings.Contains(rec.Body.String(), "<!doctype html>") {
			t.Fatalf("GET %s served index.html instead of 404 JSON", missingDL)
		}
	}

	if err := os.MkdirAll(filepath.Join(tempDist, "downloads"), 0o755); err != nil {
		t.Fatal(err)
	}
	fakeBin := []byte{0xcf, 0xfa, 0xed, 0xfe, 0x01, 0x02}
	if err := os.WriteFile(filepath.Join(tempDist, "downloads", "jynko-darwin-arm64"), fakeBin, 0o755); err != nil {
		t.Fatal(err)
	}
	req = httptest.NewRequest(http.MethodGet, "/downloads/jynko-darwin-arm64", nil)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /downloads/jynko-darwin-arm64 expected 200 when present, got %d", rec.Code)
	}
	if gotCT := rec.Header().Get("Content-Type"); !strings.Contains(gotCT, "application/octet-stream") {
		t.Errorf("expected Content-Type application/octet-stream, got %q", gotCT)
	}
	if gotCD := rec.Header().Get("Content-Disposition"); !strings.Contains(gotCD, "jynko-darwin-arm64") {
		t.Errorf("expected Content-Disposition attachment filename, got %q", gotCD)
	}
	if !bytes.Equal(rec.Body.Bytes(), fakeBin) {
		t.Errorf("downloaded binary payload mismatch: got %x, want %x", rec.Body.Bytes(), fakeBin)
	}
}

func TestCORSOriginAllowlistAndSecretRedaction(t *testing.T) {
	ctx := context.Background()
	meta := store.NewMemoryStore()
	obj, err := store.NewLocalObjectStorage(t.TempDir())
	if err != nil {
		t.Fatalf("NewLocalObjectStorage: %v", err)
	}
	syncMgr, err := store.NewSyncManager(meta, obj, t.TempDir(), 50, 10, 5*time.Second)
	if err != nil {
		t.Fatalf("NewSyncManager: %v", err)
	}
	authn := auth.NewAuthenticator("", true, "alice@company.com", nil)
	srv := NewServer(RouterConfig{
		AllowedCORSOrigins: []string{"http://localhost:4204/"},
		Meta:               meta,
		SyncMgr:            syncMgr,
		Authn:              authn,
	})

	// 1. Disallowed cross-origin OPTIONS preflight MUST return 403 without ACAO
	req := httptest.NewRequest(http.MethodOptions, "https://jynko.example.com/api/v1/repos", nil)
	req.Host = "jynko.example.com"
	req.Header.Set("X-Forwarded-Proto", "https")
	req.Header.Set("Origin", "https://evil.example")
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for untrusted cross-origin OPTIONS, got %d", rec.Code)
	}
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Fatalf("expected empty ACAO for untrusted origin, got %q", got)
	}

	// 2. Disallowed cross-origin POST mutation MUST be blocked with 403
	req = httptest.NewRequest(http.MethodPost, "https://jynko.example.com/api/v1/repos", strings.NewReader(`{"owner":"alice","name":"csrf-repo","visibility":"private"}`))
	req.Host = "jynko.example.com"
	req.Header.Set("X-Forwarded-Proto", "https")
	req.Header.Set("Origin", "https://evil.example")
	req.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for untrusted cross-origin POST, got %d", rec.Code)
	}

	// 3. Disallowed cross-origin GET omits ACAO/ACAC headers
	req = httptest.NewRequest(http.MethodGet, "https://jynko.example.com/api/v1/repos", nil)
	req.Host = "jynko.example.com"
	req.Header.Set("X-Forwarded-Proto", "https")
	req.Header.Set("Origin", "https://evil.example")
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Fatalf("expected no ACAO for untrusted cross-origin GET, got %q", got)
	}
	if got := rec.Header().Get("Access-Control-Allow-Credentials"); got != "" {
		t.Fatalf("expected no ACAC for untrusted cross-origin GET, got %q", got)
	}

	// 4. Same-origin and allowlisted origins receive exact ACAO + ACAC=true
	req = httptest.NewRequest(http.MethodGet, "https://jynko.example.com/api/v1/repos", nil)
	req.Host = "jynko.example.com"
	req.Header.Set("X-Forwarded-Proto", "https")
	req.Header.Set("Origin", "https://jynko.example.com")
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for same-origin GET, got %d", rec.Code)
	}
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "https://jynko.example.com" {
		t.Fatalf("expected same-origin ACAO, got %q", got)
	}

	req = httptest.NewRequest(http.MethodOptions, "https://jynko.example.com/api/v1/repos", nil)
	req.Host = "jynko.example.com"
	req.Header.Set("X-Forwarded-Proto", "https")
	req.Header.Set("Origin", "http://localhost:4204")
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("expected 204 for allowlisted origin OPTIONS, got %d", rec.Code)
	}
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "http://localhost:4204" {
		t.Fatalf("expected allowlisted ACAO http://localhost:4204, got %q", got)
	}

	// 5. Create repo (verifying non-null `"packs":[]` for C-9), save HooksConfig & Webhook secrets -> verify redaction
	req = httptest.NewRequest(http.MethodPost, "/api/v1/repos", strings.NewReader(`{"owner":"alice","name":"sec-test","visibility":"private"}`))
	req.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /repos expected 201, got %d: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"packs":[]`) {
		t.Fatalf("expected newly created repo JSON to serialize non-null \"packs\":[], got: %s", rec.Body.String())
	}

	rawHookSecret := "pre-receive-hmac-secret-999"
	hooksBody, _ := json.Marshal(store.HooksConfig{
		CommitMsgRegex:       "^feat:",
		SyncPreReceiveURL:    "https://policy.internal/hook",
		SyncPreReceiveSecret: rawHookSecret,
	})
	req = httptest.NewRequest(http.MethodPut, "/api/v1/repos/alice/sec-test/hooks", bytes.NewReader(hooksBody))
	req.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT /hooks expected 200, got %d", rec.Code)
	}
	if strings.Contains(rec.Body.String(), rawHookSecret) {
		t.Fatalf("PUT /hooks leaked raw SyncPreReceiveSecret in response: %s", rec.Body.String())
	}

	rawWebhookSecret := "outbound-webhook-hmac-777"
	whBody, _ := json.Marshal(map[string]any{
		"targetUrl": "https://ci.example.com/hook",
		"secret":    rawWebhookSecret,
		"events":    []string{"push"},
	})
	req = httptest.NewRequest(http.MethodPost, "/api/v1/repos/alice/sec-test/webhooks", bytes.NewReader(whBody))
	req.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /webhooks expected 201, got %d: %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), rawWebhookSecret) {
		t.Fatalf("POST /webhooks leaked raw Webhook.Secret in response: %s", rec.Body.String())
	}

	// Verify GET /settings, GET /hooks, and GET /webhooks redact secrets
	for _, endpoint := range []string{
		"/api/v1/repos/alice/sec-test/settings",
		"/api/v1/repos/alice/sec-test/hooks",
		"/api/v1/repos/alice/sec-test/webhooks",
	} {
		req = httptest.NewRequest(http.MethodGet, endpoint, nil)
		rec = httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s expected 200, got %d", endpoint, rec.Code)
		}
		bodyStr := rec.Body.String()
		if strings.Contains(bodyStr, rawHookSecret) || strings.Contains(bodyStr, rawWebhookSecret) {
			t.Fatalf("GET %s leaked plaintext secret: %s", endpoint, bodyStr)
		}
		if !strings.Contains(bodyStr, RedactedSecretPlaceholder) {
			t.Fatalf("GET %s expected redacted placeholder %q in %s", endpoint, RedactedSecretPlaceholder, bodyStr)
		}
	}

	// Re-saving hooks with RedactedSecretPlaceholder preserves the underlying stored secret
	roundTripBody, _ := json.Marshal(store.HooksConfig{
		CommitMsgRegex:       "^(feat|fix):",
		SyncPreReceiveURL:    "https://policy.internal/hook",
		SyncPreReceiveSecret: RedactedSecretPlaceholder,
	})
	req = httptest.NewRequest(http.MethodPut, "/api/v1/repos/alice/sec-test/hooks", bytes.NewReader(roundTripBody))
	req.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("round-trip PUT /hooks expected 200, got %d", rec.Code)
	}

	storedHooks, err := meta.GetHooksConfig(ctx, store.RepoID("alice", "sec-test"))
	if err != nil {
		t.Fatalf("GetHooksConfig: %v", err)
	}
	if storedHooks.SyncPreReceiveSecret != rawHookSecret {
		t.Fatalf("expected stored SyncPreReceiveSecret %q to be preserved after round-trip, got %q", rawHookSecret, storedHooks.SyncPreReceiveSecret)
	}
	if storedHooks.CommitMsgRegex != "^(feat|fix):" {
		t.Fatalf("expected updated CommitMsgRegex, got %q", storedHooks.CommitMsgRegex)
	}

	// 6. H-6: PUT /hooks and POST /webhooks reject SSRF URLs (metadata, loopback, private, IPv6-mapped) and invalid regexes with 400 Bad Request
	for _, badHookCfg := range []store.HooksConfig{
		{SyncPreReceiveURL: "http://169.254.169.254/computeMetadata/v1/instance/service-accounts/default/token"},
		{SyncPreReceiveURL: "http://[::ffff:169.254.169.254]/computeMetadata/v1/"},
		{SyncPreReceiveURL: "http://metadata.google.internal/computeMetadata/v1/"},
		{SyncPreReceiveURL: "http://127.0.0.1:8080/hook"},
		{SyncPreReceiveURL: "http://localhost:8080/hook"},
		{SyncPreReceiveURL: "http://10.0.0.8/hook"},
		{SyncPreReceiveURL: "file:///etc/passwd"},
		{BranchNameRegex: "[unclosed"},
		{CommitMsgRegex: "(unclosed"},
	} {
		raw, _ := json.Marshal(badHookCfg)
		req = httptest.NewRequest(http.MethodPut, "/api/v1/repos/alice/sec-test/hooks", bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		rec = httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected PUT /hooks with %+v to fail with 400, got %d: %s", badHookCfg, rec.Code, rec.Body.String())
		}
	}

	for _, badWebhookURL := range []string{
		"http://169.254.169.254/computeMetadata/v1/",
		"http://[::ffff:169.254.169.254]/computeMetadata/v1/",
		"http://metadata.google.internal./computeMetadata/v1/",
		"http://127.0.0.1:9000/events",
		"http://localhost/events",
		"http://192.168.1.50/events",
		"https://admin:pass@ci.example.com/events",
	} {
		raw, _ := json.Marshal(map[string]any{
			"targetUrl": badWebhookURL,
			"events":    []string{"push"},
		})
		req = httptest.NewRequest(http.MethodPost, "/api/v1/repos/alice/sec-test/webhooks", bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		rec = httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected POST /webhooks with targetUrl=%q to fail with 400, got %d: %s", badWebhookURL, rec.Code, rec.Body.String())
		}
	}
}

func TestNonMainDefaultBranchTreeBlobCommitsAndCompare(t *testing.T) {
	ctx := context.Background()
	rootDir := t.TempDir()
	meta := store.NewMemoryStore()
	obj, err := store.NewLocalObjectStorage(filepath.Join(rootDir, "gcs"))
	if err != nil {
		t.Fatalf("NewLocalObjectStorage: %v", err)
	}
	syncMgr, err := store.NewSyncManager(meta, obj, filepath.Join(rootDir, "tmp"), 200, 10, 30*time.Second)
	if err != nil {
		t.Fatalf("NewSyncManager: %v", err)
	}

	// Create repository that initially starts with `DefaultBranch: "refs/heads/main"` (standard POST /repos),
	// then receives commits ONLY on `master` and `feat/login` (just like CSR-imported or legacy `master` repos).
	repoID := store.RepoID("acme", "legacy-master")
	if err := meta.CreateRepository(ctx, &store.Repository{
		ID:            repoID,
		Owner:         "acme",
		Name:          "legacy-master",
		OwnerEmail:    "alice@company.com",
		Visibility:    store.VisibilityPrivate,
		DefaultBranch: "refs/heads/main",
	}); err != nil {
		t.Fatal(err)
	}

	seedWork := filepath.Join(rootDir, "seed-master")
	_, err = syncMgr.WithWriteLockAndFlush(ctx, repoID, "alice@company.com", func(repoDir string, _ *store.Repository) error {
		runGit(t, rootDir, "clone", repoDir, seedWork)
		runGit(t, seedWork, "config", "user.name", "Alice")
		runGit(t, seedWork, "config", "user.email", "alice@company.com")
		runGit(t, seedWork, "checkout", "-b", "master")
		if err := os.WriteFile(filepath.Join(seedWork, "README.md"), []byte("# Legacy Master Service\n"), 0o644); err != nil {
			return err
		}
		runGit(t, seedWork, "add", ".")
		runGit(t, seedWork, "commit", "-m", "initial master commit")
		runGit(t, seedWork, "push", "origin", "master")

		runGit(t, seedWork, "checkout", "-b", "feat/login")
		if err := os.WriteFile(filepath.Join(seedWork, "login.go"), []byte("package main\nfunc login() {}\n"), 0o644); err != nil {
			return err
		}
		runGit(t, seedWork, "add", ".")
		runGit(t, seedWork, "commit", "-m", "feat: add login handler")
		runGit(t, seedWork, "push", "origin", "feat/login")
		return nil
	})
	if err != nil {
		t.Fatalf("seed master repo: %v", err)
	}

	authn := auth.NewAuthenticator("", true, "alice@company.com", nil)
	srv := NewServer(RouterConfig{
		Meta:    meta,
		SyncMgr: syncMgr,
		Authn:   authn,
	})

	// 1. GET /tree without `?ref=` (as CodeBrowserComponent now requests) resolves `master` and returns files + README!
	req := httptest.NewRequest(http.MethodGet, "/api/v1/repos/acme/legacy-master/tree", nil)
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /tree expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var treePayload struct {
		Ref           string       `json:"ref"`
		ReadmeContent string       `json:"readmeContent"`
		Branches      []BranchItem `json:"branches"`
		Entries       []struct {
			Name string `json:"name"`
		} `json:"entries"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &treePayload); err != nil {
		t.Fatalf("unmarshal /tree: %v", err)
	}
	if treePayload.Ref != "master" || len(treePayload.Entries) != 1 || !strings.Contains(treePayload.ReadmeContent, "Legacy Master Service") {
		t.Fatalf("expected /tree without ref to resolve master with README.md, got %+v", treePayload)
	}

	// 2. GET /blob?path=README.md without `?ref=` resolves `master`
	req = httptest.NewRequest(http.MethodGet, "/api/v1/repos/acme/legacy-master/blob?path=README.md", nil)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"ref":"master"`) {
		t.Fatalf("expected GET /blob without ref to resolve master, got %d: %s", rec.Code, rec.Body.String())
	}

	// 3. GET /compare without `?base=` or `?head=` AND with `?head=feat/login` (CodeBrowser "Compare / Open PR" link)
	// resolves `base="master"` and `head="feat/login"` with 1 commit and diff!
	for _, compareURL := range []string{
		"/api/v1/repos/acme/legacy-master/compare",
		"/api/v1/repos/acme/legacy-master/compare?head=feat%2Flogin",
	} {
		req = httptest.NewRequest(http.MethodGet, compareURL, nil)
		rec = httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s expected 200, got %d: %s", compareURL, rec.Code, rec.Body.String())
		}
		var cmpPayload struct {
			Base    string `json:"base"`
			Head    string `json:"head"`
			Commits []any  `json:"commits"`
			Diff    struct {
				TotalFiles int `json:"totalFiles"`
			} `json:"diff"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &cmpPayload); err != nil {
			t.Fatalf("unmarshal %s: %v", compareURL, err)
		}
		if cmpPayload.Base != "master" || cmpPayload.Head != "feat/login" || len(cmpPayload.Commits) != 1 || cmpPayload.Diff.TotalFiles != 1 {
			t.Fatalf("GET %s expected base=master, head=feat/login, 1 commit, 1 file diff; got %+v", compareURL, cmpPayload)
		}
	}

	// 4. Even if metadata DefaultBranch points to a stale/non-existent branch (`refs/heads/main`) while only `master` & `feat/login` exist,
	// `/tree` without `?ref=` still resolves `master` via SelectDefaultBranch!
	_, err = meta.MutateRepository(ctx, repoID, func(r *store.Repository) error {
		r.DefaultBranch = "refs/heads/stale-deleted-branch"
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	req = httptest.NewRequest(http.MethodGet, "/api/v1/repos/acme/legacy-master/tree", nil)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"ref":"master"`) {
		t.Fatalf("expected /tree fallback to existing master branch when DefaultBranch is stale, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestMeAuthModesDevSwitchAndLogoutClearSiteData(t *testing.T) {
	meta := store.NewMemoryStore()

	// 1. Production IAP mode (`allowDevAuth == false`)
	iapAuthn := auth.NewAuthenticator("iap-aud", false, "ignored-dev@localhost", func(_ context.Context, token, aud string) (string, error) {
		if aud == "iap-aud" && token == "valid.iap.jwt" {
			return "alice@company.com", nil
		}
		return "", auth.ErrUnauthenticated
	})
	prodSrv := NewServer(RouterConfig{
		Meta:  meta,
		Authn: iapAuthn,
	})

	reqMe := httptest.NewRequest(http.MethodGet, "/api/v1/me", nil)
	reqMe.Header.Set("X-Goog-IAP-JWT-Assertion", "valid.iap.jwt")
	recMe := httptest.NewRecorder()
	prodSrv.ServeHTTP(recMe, reqMe)
	if recMe.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/me (IAP) expected 200, got %d: %s", recMe.Code, recMe.Body.String())
	}
	var prodMe map[string]any
	if err := json.Unmarshal(recMe.Body.Bytes(), &prodMe); err != nil {
		t.Fatalf("unmarshal /me: %v", err)
	}
	if prodMe["email"] != "alice@company.com" || prodMe["authMode"] != "iap" || prodMe["allowDevAuth"] != false {
		t.Fatalf("unexpected IAP /me payload: %+v", prodMe)
	}
	if _, hasDevEmail := prodMe["defaultDevEmail"]; hasDevEmail {
		t.Fatalf("expected defaultDevEmail to be omitted when allowDevAuth=false, got %+v", prodMe)
	}

	// 2. POST /api/v1/auth/logout works even without valid IAP credentials (e.g. expired cookie)
	// and emits Clear-Site-Data: "cookies", "storage", "cache"
	reqLogout := httptest.NewRequest(http.MethodPost, "/api/v1/auth/logout", nil)
	recLogout := httptest.NewRecorder()
	prodSrv.ServeHTTP(recLogout, reqLogout)
	if recLogout.Code != http.StatusOK {
		t.Fatalf("POST /api/v1/auth/logout expected 200, got %d: %s", recLogout.Code, recLogout.Body.String())
	}
	clearSiteData := recLogout.Header().Get("Clear-Site-Data")
	if clearSiteData != `"cookies", "storage", "cache"` {
		t.Fatalf("expected Clear-Site-Data header, got %q", clearSiteData)
	}
	if !strings.Contains(recLogout.Body.String(), "CLEAR_LOGIN_COOKIE") {
		t.Fatalf("expected iapClearCookieUrl in logout response, got %s", recLogout.Body.String())
	}

	// 3. Local Dev mode (`allowDevAuth == true`): exposes defaultDevEmail and switches user via X-Dev-User-Email
	devAuthn := auth.NewAuthenticator("", true, "dev@localhost", nil)
	devSrv := NewServer(RouterConfig{
		Meta:  meta,
		Authn: devAuthn,
	})

	reqDevDefault := httptest.NewRequest(http.MethodGet, "/api/v1/me", nil)
	recDevDefault := httptest.NewRecorder()
	devSrv.ServeHTTP(recDevDefault, reqDevDefault)
	if recDevDefault.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/me (dev default) expected 200, got %d", recDevDefault.Code)
	}
	var devMe map[string]any
	_ = json.Unmarshal(recDevDefault.Body.Bytes(), &devMe)
	if devMe["email"] != "dev@localhost" || devMe["authMode"] != "dev" || devMe["allowDevAuth"] != true || devMe["defaultDevEmail"] != "dev@localhost" {
		t.Fatalf("unexpected dev default /me payload: %+v", devMe)
	}

	reqDevSwitched := httptest.NewRequest(http.MethodGet, "/api/v1/me", nil)
	reqDevSwitched.Header.Set("X-Dev-User-Email", "bob.reviewer@company.com")
	recDevSwitched := httptest.NewRecorder()
	devSrv.ServeHTTP(recDevSwitched, reqDevSwitched)
	if recDevSwitched.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/me (dev switched) expected 200, got %d", recDevSwitched.Code)
	}
	var switchedMe map[string]any
	_ = json.Unmarshal(recDevSwitched.Body.Bytes(), &switchedMe)
	if switchedMe["email"] != "bob.reviewer@company.com" || switchedMe["defaultOwner"] != "bob.reviewer" || switchedMe["authMode"] != "dev" {
		t.Fatalf("unexpected dev switched /me payload: %+v", switchedMe)
	}
}

func TestDefaultBranchAlwaysListedFirst(t *testing.T) {
	ctx := context.Background()
	meta := store.NewMemoryStore()
	repoID := store.RepoID("acme", "branch-order")
	if err := meta.CreateRepository(ctx, &store.Repository{
		ID:            repoID,
		Owner:         "acme",
		Name:          "branch-order",
		OwnerEmail:    "alice@company.com",
		Visibility:    store.VisibilityPrivate,
		DefaultBranch: "refs/heads/main",
	}); err != nil {
		t.Fatal(err)
	}

	// Seed refs where alphabetically earlier branches ("aaa-alpha", "develop") precede "main"
	leaseGen, err := meta.AcquireWriteLease(ctx, repoID, "test-holder", 30*time.Second)
	if err != nil {
		t.Fatalf("AcquireWriteLease: %v", err)
	}
	_, err = meta.CommitRepoFlush(ctx, repoID, "test-holder", leaseGen, nil, map[string]string{
		"refs/heads/aaa-alpha":   "1111111111111111111111111111111111111111",
		"refs/heads/develop":     "2222222222222222222222222222222222222222",
		"refs/heads/main":        "3333333333333333333333333333333333333333",
		"refs/heads/zzz-release": "4444444444444444444444444444444444444444",
	}, "refs/heads/main", "alice@company.com")
	if err != nil {
		t.Fatalf("CommitRepoFlush: %v", err)
	}

	srv := NewServer(RouterConfig{
		Meta:  meta,
		Authn: auth.NewAuthenticator("", true, "alice@company.com", nil),
	})

	req := httptest.NewRequest(http.MethodGet, "/api/v1/repos/acme/branch-order/branches", nil)
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /branches expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	var payload struct {
		Branches []BranchItem `json:"branches"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("unmarshal /branches: %v", err)
	}
	wantOrder := []string{"main", "aaa-alpha", "develop", "zzz-release"}
	if len(payload.Branches) != len(wantOrder) {
		t.Fatalf("expected %d branches, got %+v", len(wantOrder), payload.Branches)
	}
	for i, want := range wantOrder {
		if payload.Branches[i].Name != want {
			t.Fatalf("index %d: expected branch %q, got %q (all=%+v)", i, want, payload.Branches[i].Name, payload.Branches)
		}
	}
	if !payload.Branches[0].IsDefault {
		t.Fatalf("expected branches[0] (%s) to have IsDefault=true", payload.Branches[0].Name)
	}
}

// TestSetBranchProtectedToggle verifies GITS-8: an admin can mark multiple branches protected/unprotected,
// branch listings expose `isProtected`, and protected branches reject force-push and deletion.
func TestSetBranchProtectedToggle(t *testing.T) {
	ctx := context.Background()
	meta := store.NewMemoryStore()
	repoID := store.RepoID("acme", "guarded")
	if err := meta.CreateRepository(ctx, &store.Repository{
		ID: repoID, Owner: "acme", Name: "guarded", OwnerEmail: "alice@company.com",
		Visibility: store.VisibilityPrivate, DefaultBranch: "refs/heads/main",
	}); err != nil {
		t.Fatal(err)
	}
	leaseGen, err := meta.AcquireWriteLease(ctx, repoID, "test-holder", 30*time.Second)
	if err != nil {
		t.Fatalf("AcquireWriteLease: %v", err)
	}
	if _, err := meta.CommitRepoFlush(ctx, repoID, "test-holder", leaseGen, nil, map[string]string{
		"refs/heads/main":        "1111111111111111111111111111111111111111",
		"refs/heads/stg":         "2222222222222222222222222222222222222222",
		"refs/heads/release/1.0": "3333333333333333333333333333333333333333",
		"refs/heads/feature/a":   "4444444444444444444444444444444444444444",
	}, "refs/heads/main", "alice@company.com"); err != nil {
		t.Fatalf("CommitRepoFlush: %v", err)
	}

	srv := NewServer(RouterConfig{
		Meta:  meta,
		Authn: auth.NewAuthenticator("", true, "alice@company.com", nil),
	})

	do := func(method, path, body string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		return rec
	}
	protectedSet := func() map[string]bool {
		t.Helper()
		rec := do(http.MethodGet, "/api/v1/repos/acme/guarded/branches", "")
		if rec.Code != http.StatusOK {
			t.Fatalf("GET branches: %d %s", rec.Code, rec.Body.String())
		}
		var payload struct {
			Branches []BranchItem `json:"branches"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
			t.Fatal(err)
		}
		out := map[string]bool{}
		for _, b := range payload.Branches {
			out[b.Name] = b.IsProtected
		}
		return out
	}
	const endpoint = "/api/v1/repos/acme/guarded/branches/protection"

	// Protect multiple branches.
	for _, b := range []string{"main", "stg", "release/1.0"} {
		if rec := do(http.MethodPut, endpoint, `{"branch":"`+b+`","protected":true}`); rec.Code != http.StatusOK {
			t.Fatalf("protect %s: %d %s", b, rec.Code, rec.Body.String())
		}
	}
	got := protectedSet()
	if !got["main"] || !got["stg"] || !got["release/1.0"] || got["feature/a"] {
		t.Fatalf("unexpected protected set after protect: %v", got)
	}

	rules, _ := meta.ListBranchProtections(ctx, repoID)
	for _, b := range []string{"main", "stg", "release/1.0"} {
		ref := "refs/heads/" + b
		del := store.RefUpdate{RefName: ref, OldSHA: strings.Repeat("1", 40), NewSHA: strings.Repeat("0", 40)}
		if err := governance.EvaluatePushProtection(ctx, t.TempDir(), rules, del); err == nil || !strings.Contains(err.Error(), "cannot be deleted") {
			t.Fatalf("expected deletion of %s to be rejected, got %v", b, err)
		}
	}
	unprotectedDel := store.RefUpdate{RefName: "refs/heads/feature/a", OldSHA: strings.Repeat("4", 40), NewSHA: strings.Repeat("0", 40)}
	if err := governance.EvaluatePushProtection(ctx, t.TempDir(), rules, unprotectedDel); err != nil {
		t.Fatalf("deleting unprotected branch should be allowed: %v", err)
	}

	// Protecting again preserves existing extra settings on the exact rule.
	if err := meta.UpsertBranchProtection(ctx, repoID, &store.BranchProtection{
		ID: store.EncodeRefKey("main"), Pattern: "main", RequiredApprovals: 2,
	}); err != nil {
		t.Fatal(err)
	}
	if rec := do(http.MethodPut, endpoint, `{"branch":"main","protected":true}`); rec.Code != http.StatusOK {
		t.Fatalf("re-protect main: %d %s", rec.Code, rec.Body.String())
	}
	rules, _ = meta.ListBranchProtections(ctx, repoID)
	if bp := governance.MatchBranchProtection(rules, "refs/heads/main"); bp == nil || bp.RequiredApprovals != 2 || !bp.BlockForcePush || !bp.BlockDeletion {
		t.Fatalf("expected main rule to keep approvals and block force/deletion, got %+v", bp)
	}

	// Unprotect one branch: its plain protection rule is removed entirely.
	if rec := do(http.MethodPut, endpoint, `{"branch":"stg","protected":false}`); rec.Code != http.StatusOK {
		t.Fatalf("unprotect stg: %d %s", rec.Code, rec.Body.String())
	}
	got = protectedSet()
	if !got["main"] || got["stg"] || !got["release/1.0"] {
		t.Fatalf("unexpected protected set after unprotect: %v", got)
	}
	rules, _ = meta.ListBranchProtections(ctx, repoID)
	if bp := governance.MatchBranchProtection(rules, "refs/heads/stg"); bp != nil {
		t.Fatalf("expected stg rule to be deleted, got %+v", bp)
	}

	// Unprotecting a branch whose rule carries review settings keeps the rule, only clearing force/deletion flags.
	if rec := do(http.MethodPut, endpoint, `{"branch":"main","protected":false}`); rec.Code != http.StatusOK {
		t.Fatalf("unprotect main: %d %s", rec.Code, rec.Body.String())
	}
	rules, _ = meta.ListBranchProtections(ctx, repoID)
	if bp := governance.MatchBranchProtection(rules, "refs/heads/main"); bp == nil || bp.RequiredApprovals != 2 || bp.BlockForcePush || bp.BlockDeletion {
		t.Fatalf("expected main rule kept with approvals=2 and no force/deletion block, got %+v", bp)
	}
	if got = protectedSet(); got["main"] {
		t.Fatalf("main should be reported unprotected when only review settings remain: %v", got)
	}

	// Duplicate exact-name rules (`stg` and `refs/heads/stg`) are all cleared on unprotect.
	for _, pat := range []string{"stg", "refs/heads/stg"} {
		if err := meta.UpsertBranchProtection(ctx, repoID, &store.BranchProtection{
			ID: store.EncodeRefKey(pat), Pattern: pat, BlockForcePush: true, BlockDeletion: true,
		}); err != nil {
			t.Fatal(err)
		}
	}
	if rec := do(http.MethodPut, endpoint, `{"branch":"stg","protected":false}`); rec.Code != http.StatusOK {
		t.Fatalf("unprotect stg with duplicate rules: %d %s", rec.Code, rec.Body.String())
	}
	if got = protectedSet(); got["stg"] {
		t.Fatalf("stg should be unprotected after clearing duplicate rules: %v", got)
	}

	// Unprotecting a branch still covered by a wildcard rule is rejected with 409.
	if err := meta.UpsertBranchProtection(ctx, repoID, &store.BranchProtection{
		ID: store.EncodeRefKey("release/*"), Pattern: "release/*", BlockDeletion: true,
	}); err != nil {
		t.Fatal(err)
	}
	rec := do(http.MethodPut, endpoint, `{"branch":"release/1.0","protected":false}`)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "release/*") {
		t.Fatalf("expected 409 mentioning release/*, got %d %s", rec.Code, rec.Body.String())
	}

	// Non-admin collaborators cannot change branch protection.
	if err := meta.SetCollaborator(ctx, repoID, &store.Collaborator{Email: "bob@company.com", Role: store.RoleWrite}); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPut, endpoint, strings.NewReader(`{"branch":"feature/a","protected":true}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Dev-User-Email", "bob@company.com")
	rbacRec := httptest.NewRecorder()
	srv.ServeHTTP(rbacRec, req)
	if rbacRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for write collaborator, got %d %s", rbacRec.Code, rbacRec.Body.String())
	}
	if got = protectedSet(); got["feature/a"] {
		t.Fatalf("feature/a must not be protected by a non-admin request: %v", got)
	}

	// Validation errors.
	for _, body := range []string{`{"branch":"","protected":true}`, `{"branch":"release/*","protected":true}`, `{"branch":"main"}`} {
		if rec := do(http.MethodPut, endpoint, body); rec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 for %s, got %d %s", body, rec.Code, rec.Body.String())
		}
	}
}

// GITS-3: README detection is case-insensitive and prefers Markdown so the UI can render it.
func TestReadmeCandidates(t *testing.T) {
	blob := func(name string) gitserver.TreeEntry {
		return gitserver.TreeEntry{Type: "blob", Name: name, Path: name}
	}
	cases := []struct {
		name    string
		entries []gitserver.TreeEntry
		want    []string
	}{
		{"none", []gitserver.TreeEntry{blob("main.go")}, nil},
		{"lowercase md", []gitserver.TreeEntry{blob("main.go"), blob("readme.md")}, []string{"readme.md"}},
		{"mixed case md", []gitserver.TreeEntry{blob("Readme.MD")}, []string{"Readme.MD"}},
		{"markdown preferred over txt and plain", []gitserver.TreeEntry{blob("README"), blob("README.txt"), blob("README.md")}, []string{"README.md", "README.txt", "README"}},
		{"markdown extension", []gitserver.TreeEntry{blob("README.markdown"), blob("README")}, []string{"README.markdown", "README"}},
		{"uppercase first", []gitserver.TreeEntry{blob("readme.md"), blob("README.md")}, []string{"README.md", "readme.md"}},
		{"directories ignored", []gitserver.TreeEntry{{Type: "tree", Name: "README.md", Path: "README.md"}}, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := readmeCandidates(tc.entries)
			if strings.Join(got, ",") != strings.Join(tc.want, ",") {
				t.Fatalf("readmeCandidates() = %v, want %v", got, tc.want)
			}
		})
	}
}

// GITS-34: tags are listed for the ref picker and browsable as `ref=refs/tags/<name>`; a single commit
// returns its parents and the diff it introduced (root commits diff against the empty tree).
func TestTagsAndCommitDiff(t *testing.T) {
	ctx := context.Background()
	rootDir := t.TempDir()
	meta := store.NewMemoryStore()
	obj, err := store.NewLocalObjectStorage(filepath.Join(rootDir, "gcs"))
	if err != nil {
		t.Fatalf("NewLocalObjectStorage: %v", err)
	}
	syncMgr, err := store.NewSyncManager(meta, obj, filepath.Join(rootDir, "tmp"), 200, 10, 30*time.Second)
	if err != nil {
		t.Fatalf("NewSyncManager: %v", err)
	}
	repoID := store.RepoID("acme", "tagged")
	if err := meta.CreateRepository(ctx, &store.Repository{
		ID: repoID, Owner: "acme", Name: "tagged", OwnerEmail: "alice@company.com",
		Visibility: store.VisibilityPrivate, DefaultBranch: "refs/heads/main",
	}); err != nil {
		t.Fatal(err)
	}

	seedWork := filepath.Join(rootDir, "seed")
	var rootSHA, secondSHA string
	_, err = syncMgr.WithWriteLockAndFlush(ctx, repoID, "alice@company.com", func(repoDir string, _ *store.Repository) error {
		runGit(t, rootDir, "clone", repoDir, seedWork)
		runGit(t, seedWork, "config", "user.name", "Alice")
		runGit(t, seedWork, "config", "user.email", "alice@company.com")
		runGit(t, seedWork, "checkout", "-b", "main")
		if err := os.WriteFile(filepath.Join(seedWork, "README.md"), []byte("v1\n"), 0o644); err != nil {
			return err
		}
		runGit(t, seedWork, "add", ".")
		runGit(t, seedWork, "commit", "-m", "initial")
		runGit(t, seedWork, "tag", "-a", "v1.0.0", "-m", "release 1")
		if err := os.WriteFile(filepath.Join(seedWork, "README.md"), []byte("v2\n"), 0o644); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(seedWork, "NEW.md"), []byte("new\n"), 0o644); err != nil {
			return err
		}
		runGit(t, seedWork, "add", ".")
		runGit(t, seedWork, "commit", "-m", "second", "-m", "details")
		runGit(t, seedWork, "tag", "light")
		runGit(t, seedWork, "push", "origin", "main", "--tags")
		rootSHA = strings.TrimSpace(gitOutput(t, seedWork, "rev-parse", "HEAD~1"))
		secondSHA = strings.TrimSpace(gitOutput(t, seedWork, "rev-parse", "HEAD"))
		return nil
	})
	if err != nil {
		t.Fatalf("seed: %v", err)
	}

	srv := NewServer(RouterConfig{Meta: meta, SyncMgr: syncMgr, Authn: auth.NewAuthenticator("", true, "alice@company.com", nil)})
	get := func(path string) (int, map[string]any) {
		t.Helper()
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		var body map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &body)
		return rec.Code, body
	}

	// Tags listed on /branches, /tree and the repo endpoint.
	for _, path := range []string{"/api/v1/repos/acme/tagged/branches", "/api/v1/repos/acme/tagged/tree", "/api/v1/repos/acme/tagged"} {
		code, body := get(path)
		raw, _ := json.Marshal(body["tags"])
		if code != http.StatusOK || !strings.Contains(string(raw), `"name":"light","refName":"refs/tags/light"`) || !strings.Contains(string(raw), `"refName":"refs/tags/v1.0.0"`) {
			t.Fatalf("%s tags: %d %s", path, code, raw)
		}
	}

	// Browse code at the annotated tag: README is still v1, NEW.md does not exist yet.
	code, body := get("/api/v1/repos/acme/tagged/tree?ref=refs/tags/v1.0.0")
	if code != http.StatusOK || body["ref"] != "refs/tags/v1.0.0" || body["readmeContent"] != "v1\n" {
		t.Fatalf("tree at tag: %d %+v", code, body)
	}
	if entries, _ := json.Marshal(body["entries"]); strings.Contains(string(entries), "NEW.md") {
		t.Fatalf("tree at tag must not contain NEW.md: %s", entries)
	}
	if code, body := get("/api/v1/repos/acme/tagged/blob?ref=refs/tags/light&path=NEW.md"); code != http.StatusOK || body["content"] != "new\n" {
		t.Fatalf("blob at lightweight tag: %d %+v", code, body)
	}
	if code, body := get("/api/v1/repos/acme/tagged/commits?ref=refs/tags/v1.0.0"); code != http.StatusOK || len(body["commits"].([]any)) != 1 {
		t.Fatalf("commits at tag: %d %+v", code, body)
	}

	// Commit diff vs first parent (abbreviated SHA accepted).
	code, body = get("/api/v1/repos/acme/tagged/commits/" + secondSHA[:10])
	if code != http.StatusOK {
		t.Fatalf("commit: %d %+v", code, body)
	}
	commit := body["commit"].(map[string]any)
	if commit["sha"] != secondSHA || commit["subject"] != "second" || commit["body"] != "details" {
		t.Fatalf("commit info: %+v", commit)
	}
	if parents := body["parents"].([]any); len(parents) != 1 || parents[0] != rootSHA {
		t.Fatalf("parents: %+v", parents)
	}
	diffRaw, _ := json.Marshal(body["diff"])
	if !strings.Contains(string(diffRaw), `"displayPath":"NEW.md"`) || !strings.Contains(string(diffRaw), `"displayPath":"README.md"`) || !strings.Contains(string(diffRaw), `"totalFiles":2`) {
		t.Fatalf("commit diff: %s", diffRaw)
	}

	// Root commit: no parents, diff against the empty tree.
	code, body = get("/api/v1/repos/acme/tagged/commits/" + rootSHA)
	diffRaw, _ = json.Marshal(body["diff"])
	if code != http.StatusOK || len(body["parents"].([]any)) != 0 || !strings.Contains(string(diffRaw), `"isNew":true`) {
		t.Fatalf("root commit: %d parents=%v diff=%s", code, body["parents"], diffRaw)
	}

	// Validation.
	if code, _ := get("/api/v1/repos/acme/tagged/commits/not-a-sha"); code != http.StatusBadRequest {
		t.Fatalf("invalid sha: expected 400, got %d", code)
	}
	if code, _ := get("/api/v1/repos/acme/tagged/commits/" + strings.Repeat("a", 40)); code != http.StatusNotFound {
		t.Fatalf("unknown sha: expected 404, got %d", code)
	}
}

func gitOutput(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("git %v: %v", args, err)
	}
	return string(out)
}
