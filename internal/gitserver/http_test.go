package gitserver

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gabihodoroaga/jynko-git-server/internal/auth"
	"github.com/gabihodoroaga/jynko-git-server/internal/store"
)

func TestSmartHTTPGitTransportEndToEnd(t *testing.T) {
	ctx := context.Background()
	rootDir := t.TempDir()
	tmpReposDir := filepath.Join(rootDir, "tmp-repos")
	gcsBucketDir := filepath.Join(rootDir, "gcs-bucket")

	meta := store.NewMemoryStore()
	objStore, err := store.NewLocalObjectStorage(gcsBucketDir)
	if err != nil {
		t.Fatalf("NewLocalObjectStorage failed: %v", err)
	}
	syncMgr, err := store.NewSyncManager(meta, objStore, tmpReposDir, 500, 10, 30*time.Second)
	if err != nil {
		t.Fatalf("NewSyncManager failed: %v", err)
	}

	repo := &store.Repository{
		Owner:         "alice",
		OwnerEmail:    "alice@company.com",
		Name:          "cloud-app",
		Visibility:    store.VisibilityPrivate,
		DefaultBranch: "refs/heads/main",
	}
	if err := meta.CreateRepository(ctx, repo); err != nil {
		t.Fatalf("CreateRepository failed: %v", err)
	}
	_ = meta.SetCollaborator(ctx, repo.ID, &store.Collaborator{Email: "bob@company.com", Role: store.RoleRead})
	_ = meta.SetCollaborator(ctx, repo.ID, &store.Collaborator{Email: "charlie@company.com", Role: store.RoleWrite})

	authn := auth.NewAuthenticator("test-aud", false, "", func(_ context.Context, token, _ string) (string, error) {
		switch token {
		case "tok.alice.jwt":
			return "alice@company.com", nil
		case "tok.bob.jwt":
			return "bob@company.com", nil
		case "tok.charlie.jwt":
			return "charlie@company.com", nil
		case "tok.mallory.jwt":
			return "mallory@external.com", nil
		default:
			return "", errors.New("invalid token")
		}
	})

	gitHandler, err := NewHTTPHandler(meta, syncMgr, authn, tmpReposDir)
	if err != nil {
		t.Fatalf("NewHTTPHandler failed: %v", err)
	}
	defer func() { _ = gitHandler.Close() }()

	// Install a pre-receive hook that blocks direct pushes to `refs/heads/protected`
	// and inspects quarantined commits/blobs via `CommitLog` & `ListNewBlobsWithSizes`.
	gitHandler.SetPreReceiveHook(func(hookCtx context.Context, _ string, repoDir string, _ string, updates []store.RefUpdate) error {
		for _, u := range updates {
			if u.RefName == "refs/heads/protected" {
				return errors.New("[REJECTED] Branch 'protected' is locked by pre-receive policy")
			}
			if !IsZeroSHA(u.NewSHA) {
				if _, err := CommitLog(hookCtx, repoDir, u.NewSHA, 10); err != nil {
					return err
				}
				if _, err := ListNewBlobsWithSizes(hookCtx, repoDir, u.OldSHA, u.NewSHA); err != nil {
					return err
				}
			}
		}
		return nil
	})

	var postReceiveCount int
	gitHandler.SetPostReceiveHook(func(_ *store.Repository, _ string, _ string, updates []store.RefUpdate) {
		postReceiveCount += len(updates)
	})

	// Prepare a local client repository with a commit to push over Smart HTTP.
	clientDir := filepath.Join(rootDir, "client-repo")
	runCmd(t, rootDir, "git", "init", clientDir)
	runCmd(t, clientDir, "git", "config", "user.name", "Alice")
	runCmd(t, clientDir, "git", "config", "user.email", "alice@company.com")
	runCmd(t, clientDir, "git", "checkout", "-b", "main")
	writeTestFile(t, filepath.Join(clientDir, "main.go"), "package main\n\nfunc main() {}\n")
	runCmd(t, clientDir, "git", "add", ".")
	runCmd(t, clientDir, "git", "commit", "-m", "Initial commit over Smart HTTP")
	commit1SHA, err := ResolveRef(ctx, clientDir, "HEAD")
	if err != nil {
		t.Fatalf("ResolveRef failed: %v", err)
	}

	// 1. Alice advertises refs (`GET /info/refs?service=git-receive-pack`) and pushes `main` (`POST /git-receive-pack`)
	rec := sendSmartHTTPRequest(gitHandler, http.MethodGet, "/git/alice/cloud-app.git/info/refs?service=git-receive-pack", "tok.alice.jwt", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on info/refs for alice, got %d: %s", rec.Code, rec.Body.String())
	}

	pushPayload := buildReceivePackPayload(t, clientDir, ZeroSHA, commit1SHA, "refs/heads/main")
	rec = sendSmartHTTPRequest(gitHandler, http.MethodPost, "/git/alice/cloud-app.git/git-receive-pack", "tok.alice.jwt", pushPayload)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "ok refs/heads/main") {
		t.Fatalf("expected push to main to succeed, got code=%d body=%q", rec.Code, rec.Body.String())
	}

	// Verify generation bumped to 1 and packfile synced to GCS.
	storedRepo, err := meta.GetRepository(ctx, repo.ID)
	if err != nil {
		t.Fatalf("GetRepository failed: %v", err)
	}
	if storedRepo.Generation != 1 || len(storedRepo.Packs) != 1 {
		t.Fatalf("expected generation=1 and 1 pack after HTTP push, got gen=%d packs=%v", storedRepo.Generation, storedRepo.Packs)
	}
	if postReceiveCount != 1 {
		t.Fatalf("expected postReceiveCount == 1, got %d", postReceiveCount)
	}

	// 2. Mallory (not a collaborator) cannot access `/info/refs` on the private repository (403 Forbidden).
	rec = sendSmartHTTPRequest(gitHandler, http.MethodGet, "/git/alice/cloud-app.git/info/refs?service=git-upload-pack", "tok.mallory.jwt", nil)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 Forbidden for mallory on private repo, got %d", rec.Code)
	}

	// 3. Bob (RoleRead) can fetch (`GET /info/refs?service=git-upload-pack`), but gets 403 Forbidden on `git-receive-pack`!
	rec = sendSmartHTTPRequest(gitHandler, http.MethodGet, "/git/alice/cloud-app.git/info/refs?service=git-upload-pack", "tok.bob.jwt", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), commit1SHA) {
		t.Fatalf("expected bob info/refs upload-pack to succeed and advertise %s, got code=%d body=%q", commit1SHA, rec.Code, rec.Body.String())
	}
	rec = sendSmartHTTPRequest(gitHandler, http.MethodGet, "/git/alice/cloud-app.git/info/refs?service=git-receive-pack", "tok.bob.jwt", nil)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 Forbidden for bob (read-only) on git-receive-pack, got %d", rec.Code)
	}

	// 4. Charlie (RoleWrite) pushes a feature branch `refs/heads/feat-login` -> succeeds!
	writeTestFile(t, filepath.Join(clientDir, "login.go"), "package main\n")
	runCmd(t, clientDir, "git", "add", ".")
	runCmd(t, clientDir, "git", "commit", "-m", "Add login")
	commit2SHA, _ := ResolveRef(ctx, clientDir, "HEAD")

	featPayload := buildReceivePackPayload(t, clientDir, ZeroSHA, commit2SHA, "refs/heads/feat-login")
	rec = sendSmartHTTPRequest(gitHandler, http.MethodPost, "/git/alice/cloud-app.git/git-receive-pack", "tok.charlie.jwt", featPayload)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "ok refs/heads/feat-login") {
		t.Fatalf("expected charlie push to feat-login to succeed, got code=%d body=%q", rec.Code, rec.Body.String())
	}

	storedRepo, _ = meta.GetRepository(ctx, repo.ID)
	if storedRepo.Generation != 2 {
		t.Fatalf("expected generation=2 after Charlie push, got %d", storedRepo.Generation)
	}

	// 5. Charlie tries to push to `refs/heads/protected` -> rejected by pre-receive hook!
	protPayload := buildReceivePackPayload(t, clientDir, ZeroSHA, commit2SHA, "refs/heads/protected")
	rec = sendSmartHTTPRequest(gitHandler, http.MethodPost, "/git/alice/cloud-app.git/git-receive-pack", "tok.charlie.jwt", protPayload)
	if !strings.Contains(rec.Body.String(), "[REJECTED] Branch 'protected' is locked") {
		t.Fatalf("expected pre-receive rejection message in response, got %q", rec.Body.String())
	}

	// Generation must remain 2 because the pre-receive hook aborted the push.
	storedRepo, _ = meta.GetRepository(ctx, repo.ID)
	if storedRepo.Generation != 2 {
		t.Fatalf("expected generation to stay 2 after rejected push, got %d", storedRepo.Generation)
	}
}

func sendSmartHTTPRequest(h http.Handler, method, targetPath, iapToken string, body []byte) *httptest.ResponseRecorder {
	var bodyReader *bytes.Reader
	if body != nil {
		bodyReader = bytes.NewReader(body)
	} else {
		bodyReader = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, targetPath, bodyReader)
	if iapToken != "" {
		req.Header.Set("X-Goog-IAP-JWT-Assertion", iapToken)
	}
	if method == http.MethodPost {
		req.Header.Set("Content-Type", "application/x-git-receive-pack-request")
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func buildReceivePackPayload(t *testing.T, clientDir, oldSHA, newSHA, refName string) []byte {
	t.Helper()
	var buf bytes.Buffer
	cmdLine := fmt.Sprintf("%s %s %s\x00 report-status\n", oldSHA, newSHA, refName)
	buf.WriteString(fmt.Sprintf("%04x%s0000", len(cmdLine)+4, cmdLine))

	revInput := newSHA + "\n"
	if !IsZeroSHA(oldSHA) {
		revInput += "^" + oldSHA + "\n"
	}
	cmd := exec.Command("git", "-C", clientDir, "pack-objects", "--stdout", "--revs")
	cmd.Stdin = strings.NewReader(revInput)
	packBytes, err := cmd.Output()
	if err != nil {
		t.Fatalf("git pack-objects failed: %v", err)
	}
	buf.Write(packBytes)
	return buf.Bytes()
}

type faultyObjectStorage struct {
	inner       store.ObjectStorage
	failUploads atomic.Bool
}

func (f *faultyObjectStorage) UploadObject(ctx context.Context, objectKey string, r io.Reader) error {
	if f.failUploads.Load() {
		return errors.New("simulated GCS upload outage")
	}
	return f.inner.UploadObject(ctx, objectKey, r)
}

func (f *faultyObjectStorage) DownloadObject(ctx context.Context, objectKey string) (io.ReadCloser, error) {
	return f.inner.DownloadObject(ctx, objectKey)
}

func (f *faultyObjectStorage) DeleteObject(ctx context.Context, objectKey string) error {
	return f.inner.DeleteObject(ctx, objectKey)
}

func TestPushFlushFailureRejectsClientAckAndDoesNotPoisonTmpCache(t *testing.T) {
	ctx := context.Background()
	rootDir := t.TempDir()
	tmpReposDir := filepath.Join(rootDir, "tmp-repos")
	gcsBucketDir := filepath.Join(rootDir, "gcs-bucket")

	meta := store.NewMemoryStore()
	baseObj, err := store.NewLocalObjectStorage(gcsBucketDir)
	if err != nil {
		t.Fatalf("NewLocalObjectStorage: %v", err)
	}
	objStore := &faultyObjectStorage{inner: baseObj}

	syncMgr, err := store.NewSyncManager(meta, objStore, tmpReposDir, 500, 10, 30*time.Second)
	if err != nil {
		t.Fatalf("NewSyncManager: %v", err)
	}

	repo := &store.Repository{
		Owner:         "alice",
		OwnerEmail:    "alice@company.com",
		Name:          "durable-repo",
		Visibility:    store.VisibilityPrivate,
		DefaultBranch: "refs/heads/main",
	}
	if err := meta.CreateRepository(ctx, repo); err != nil {
		t.Fatalf("CreateRepository: %v", err)
	}

	authn := auth.NewAuthenticator("test-aud", false, "", func(_ context.Context, token, _ string) (string, error) {
		if token == "tok.alice.jwt" {
			return "alice@company.com", nil
		}
		return "", errors.New("invalid token")
	})

	gitHandler, err := NewHTTPHandler(meta, syncMgr, authn, tmpReposDir)
	if err != nil {
		t.Fatalf("NewHTTPHandler: %v", err)
	}
	defer func() { _ = gitHandler.Close() }()

	var postReceiveCalls int
	gitHandler.SetPostReceiveHook(func(_ *store.Repository, repoDir string, _ string, _ []store.RefUpdate) {
		postReceiveCalls++
		// Verify repoDir still exists while postReceiveFn runs
		if _, statErr := ResolveRef(ctx, repoDir, "refs/heads/main"); statErr != nil {
			t.Errorf("expected repoDir to remain accessible during postReceiveFn: %v", statErr)
		}
	})

	// Push 1 succeeds
	clientDir := filepath.Join(rootDir, "client")
	runCmd(t, rootDir, "git", "init", clientDir)
	runCmd(t, clientDir, "git", "config", "user.name", "Alice")
	runCmd(t, clientDir, "git", "config", "user.email", "alice@company.com")
	runCmd(t, clientDir, "git", "checkout", "-b", "main")
	writeTestFile(t, filepath.Join(clientDir, "v1.txt"), "v1\n")
	runCmd(t, clientDir, "git", "add", ".")
	runCmd(t, clientDir, "git", "commit", "-m", "v1")
	commit1SHA, _ := ResolveRef(ctx, clientDir, "HEAD")

	payload1 := buildReceivePackPayload(t, clientDir, ZeroSHA, commit1SHA, "refs/heads/main")
	rec := sendSmartHTTPRequest(gitHandler, http.MethodPost, "/git/alice/durable-repo.git/git-receive-pack", "tok.alice.jwt", payload1)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "ok refs/heads/main") {
		t.Fatalf("Push 1 failed: code=%d body=%q", rec.Code, rec.Body.String())
	}
	if postReceiveCalls != 1 {
		t.Fatalf("expected postReceiveCalls=1, got %d", postReceiveCalls)
	}

	// Push 2 encounters simulated GCS outage: MUST return 500 (never "ok") and MUST NOT poison /tmp cache
	writeTestFile(t, filepath.Join(clientDir, "v2.txt"), "v2-uncommitted\n")
	runCmd(t, clientDir, "git", "add", ".")
	runCmd(t, clientDir, "git", "commit", "-m", "v2")
	commit2SHA, _ := ResolveRef(ctx, clientDir, "HEAD")

	objStore.failUploads.Store(true)
	payload2 := buildReceivePackPayload(t, clientDir, commit1SHA, commit2SHA, "refs/heads/main")
	rec = sendSmartHTTPRequest(gitHandler, http.MethodPost, "/git/alice/durable-repo.git/git-receive-pack", "tok.alice.jwt", payload2)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500 Internal Server Error when GCS flush fails, got %d: %q", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "ok refs/heads/main") {
		t.Fatalf("client MUST NOT receive 'ok refs/heads/main' when storage flush failed: %q", rec.Body.String())
	}
	if postReceiveCalls != 1 {
		t.Fatalf("postReceiveHook must not fire on failed flush, got %d", postReceiveCalls)
	}

	// Verify /tmp cache is NOT serving uncommitted commit2SHA
	recRefs := sendSmartHTTPRequest(gitHandler, http.MethodGet, "/git/alice/durable-repo.git/info/refs?service=git-upload-pack", "tok.alice.jwt", nil)
	if recRefs.Code != http.StatusOK {
		t.Fatalf("info/refs after failed push returned %d", recRefs.Code)
	}
	if strings.Contains(recRefs.Body.String(), commit2SHA) {
		t.Fatalf("poisoned /tmp cache leaked uncommitted commit2SHA %s in info/refs!", commit2SHA)
	}
	if !strings.Contains(recRefs.Body.String(), commit1SHA) {
		t.Fatalf("expected canonical commit1SHA %s in info/refs, got %q", commit1SHA, recRefs.Body.String())
	}

	// Restore GCS and retry Push 2 -> write lease was cleanly released so retry succeeds!
	objStore.failUploads.Store(false)
	recRetry := sendSmartHTTPRequest(gitHandler, http.MethodPost, "/git/alice/durable-repo.git/git-receive-pack", "tok.alice.jwt", payload2)
	if recRetry.Code != http.StatusOK || !strings.Contains(recRetry.Body.String(), "ok refs/heads/main") {
		t.Fatalf("expected retry push after GCS recovery to succeed, got code=%d body=%q", recRetry.Code, recRetry.Body.String())
	}
	storedRepo, _ := meta.GetRepository(ctx, repo.ID)
	if storedRepo.Generation != 2 {
		t.Fatalf("expected generation=2 after retry push, got %d", storedRepo.Generation)
	}
}

func TestSetupPreReceiveIPCShellInjectionResistance(t *testing.T) {
	ctx := context.Background()
	rootDir := t.TempDir()
	markerFile := filepath.Join(rootDir, "pwned.marker")

	// Construct a bare repo path containing $(...), backticks, $HOME, double quotes, and single quotes!
	evilRepoDir := filepath.Join(
		rootDir,
		fmt.Sprintf(`repo-$(touch %s)-`+"`touch %s`"+`-$HOME-"dq"-'sq'.git`, markerFile, markerFile),
	)
	if err := os.MkdirAll(evilRepoDir, 0o755); err != nil {
		t.Fatalf("MkdirAll evilRepoDir: %v", err)
	}

	h := &HTTPHandler{}
	var seenUpdates []store.RefUpdate
	h.SetPreReceiveHook(func(_ context.Context, _ string, _ string, _ string, updates []store.RefUpdate) error {
		seenUpdates = append(seenUpdates, updates...)
		return nil
	})

	ipcDir, stopWatcher, err := h.setupPreReceiveIPC(ctx, evilRepoDir, "alice__test", "alice@company.com")
	if err != nil {
		t.Fatalf("setupPreReceiveIPC failed: %v", err)
	}
	defer func() {
		stopWatcher()
		_ = os.RemoveAll(ipcDir)
	}()

	scriptPath := filepath.Join(evilRepoDir, "hooks", "pre-receive")
	cmd := exec.CommandContext(ctx, "/bin/sh", scriptPath)
	cmd.Stdin = strings.NewReader(ZeroSHA + " 1111111111111111111111111111111111111111 refs/heads/main\n")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("executing generated pre-receive hook failed: %v (output=%q)", err, string(out))
	}

	if _, statErr := os.Stat(markerFile); !os.IsNotExist(statErr) {
		t.Fatalf("RCE DETECTED: shell metacharacters in repoDir executed touch %s!", markerFile)
	}
	if len(seenUpdates) != 1 || seenUpdates[0].RefName != "refs/heads/main" {
		t.Fatalf("expected preReceiveFn to receive refs/heads/main cleanly, got: %+v", seenUpdates)
	}

	// Verify parseGitHTTPPath rejects invalid owner/repo segments
	for _, badPath := range []string{
		"/git/alice/pwn$(id).git/info/refs",
		"/git/a__b/repo.git/info/refs",
		"/git/../repo.git/git-receive-pack",
		"/git/alice/-flag.git/git-upload-pack",
	} {
		if _, _, _, ok := parseGitHTTPPath(badPath); ok {
			t.Fatalf("expected parseGitHTTPPath(%q) to reject invalid identifier", badPath)
		}
	}
}
