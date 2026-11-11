package gitserver

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gabihodoroaga/jynko-git-server/internal/auth"
	"github.com/gabihodoroaga/jynko-git-server/internal/store"
	"github.com/sosedoff/gitkit"
)

// PreReceiveHookFunc is called during `git push` before any refs are updated in the bare repository.
// Returning a non-nil error rejects the push and streams the error message back to the Git client.
type PreReceiveHookFunc func(ctx context.Context, repoID, repoDir, pusherEmail string, updates []store.RefUpdate) error

// PostReceiveHookFunc is called after a `git push` has been flushed to GCS and committed in Firestore.
type PostReceiveHookFunc func(repo *store.Repository, repoDir, pusherEmail string, updates []store.RefUpdate)

// HTTPHandler wraps `sosedoff/gitkit` with Google Cloud IAP authentication, per-repo RBAC,
// Approach A `/tmp` packfile hydration/flushing, and pre/post-receive hook callbacks.
type HTTPHandler struct {
	meta          store.MetadataStore
	syncMgr       *store.SyncManager
	authenticator *auth.Authenticator
	gitkitServer  *gitkit.Server

	preReceiveFn  PreReceiveHookFunc
	postReceiveFn PostReceiveHookFunc
}

// NewHTTPHandler initializes the Smart HTTP Git server handler.
func NewHTTPHandler(meta store.MetadataStore, syncMgr *store.SyncManager, authenticator *auth.Authenticator, tmpReposDir string) (*HTTPHandler, error) {
	gk := gitkit.New(gitkit.Config{
		Dir:        tmpReposDir,
		AutoCreate: false,
		AutoHooks:  false,
		Auth:       false, // Handled by our IAP + RBAC middleware
	})

	return &HTTPHandler{
		meta:          meta,
		syncMgr:       syncMgr,
		authenticator: authenticator,
		gitkitServer:  gk,
	}, nil
}

// Close is a no-op retained for lifecycle symmetry.
func (h *HTTPHandler) Close() error {
	return nil
}

// SetPreReceiveHook registers the pre-receive validation callback (Protected Branches, Policy Hooks, Sync HTTP Hook).
func (h *HTTPHandler) SetPreReceiveHook(fn PreReceiveHookFunc) {
	h.preReceiveFn = fn
}

// SetPostReceiveHook registers the post-receive callback (Webhooks, PR auto-sync).
func (h *HTTPHandler) SetPostReceiveHook(fn PostReceiveHookFunc) {
	h.postReceiveFn = fn
}

// ServeHTTP handles Smart HTTP Git requests under `/git/{owner}/{repo}.git/*`.
func (h *HTTPHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	userEmail := auth.UserFromContext(r.Context())
	if userEmail == "" && h.authenticator != nil {
		var err error
		userEmail, err = h.authenticator.AuthenticateRequest(r)
		if err != nil {
			w.Header().Set("WWW-Authenticate", `Bearer realm="Google Cloud IAP"`)
			http.Error(w, err.Error(), http.StatusUnauthorized)
			return
		}
		r = r.WithContext(auth.WithUser(r.Context(), userEmail))
	}

	owner, repoName, subPath, ok := parseGitHTTPPath(r.URL.Path)
	if !ok {
		http.NotFound(w, r)
		return
	}

	repoID := store.RepoID(owner, repoName)
	isWriteOp := isGitWriteRequest(r, subPath)
	requiredRole := store.RoleRead
	if isWriteOp {
		requiredRole = store.RoleWrite
	}

	_, _, err := auth.CheckRepoAccess(r.Context(), h.meta, repoID, userEmail, requiredRole)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			http.NotFound(w, r)
			return
		}
		if errors.Is(err, auth.ErrForbidden) {
			http.Error(w, err.Error(), http.StatusForbidden)
			return
		}
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	// Rewrite path to `/{repoID}.git{subPath}` so gitkit resolves `<tmpReposDir>/{repoID}.git`.
	r2 := r.Clone(r.Context())
	r2.URL.Path = "/" + repoID + ".git" + subPath

	// Case 1: Reference advertisement (`/info/refs`) or fetch/clone (`POST /git-upload-pack`)
	if subPath != "/git-receive-pack" {
		_, _, release, err := h.syncMgr.HydrateRepo(r.Context(), repoID)
		if err != nil {
			http.Error(w, fmt.Sprintf("hydrate repo: %v", err), http.StatusInternalServerError)
			return
		}
		defer release()

		h.gitkitServer.ServeHTTP(w, r2)
		return
	}

	// Case 2: Push (`POST /git-receive-pack`) — acquire write lease, hydrate, run pre-receive + receive-pack
	// into an in-memory response buffer, durably flush to GCS + Firestore BEFORE acknowledging "ok" to the client!
	holder := fmt.Sprintf("push-%d", time.Now().UnixNano())
	repoDir, _, leaseGen, releaseRef, abort, err := h.syncMgr.HydrateForWrite(r.Context(), repoID, holder)
	if err != nil {
		if errors.Is(err, store.ErrLeaseLocked) {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		http.Error(w, fmt.Sprintf("hydrate for write: %v", err), http.StatusInternalServerError)
		return
	}

	ipcDir, stopWatcher, err := h.setupPreReceiveIPC(r.Context(), repoDir, repoID, userEmail)
	if err != nil {
		abort()
		http.Error(w, fmt.Sprintf("setup pre-receive hook: %v", err), http.StatusInternalServerError)
		return
	}

	beforeRefs, _ := ShowRefs(r.Context(), repoDir)

	bufW := newBufferedResponseWriter()
	h.gitkitServer.ServeHTTP(bufW, r2)

	stopWatcher()
	_ = os.RemoveAll(ipcDir)

	if bufW.code >= http.StatusBadRequest {
		h.syncMgr.InvalidateCache(repoID)
		abort()
		bufW.FlushTo(w)
		return
	}

	// Detach from client request cancellation so an in-flight GCS/Firestore commit cannot be torn mid-write.
	flushCtx, flushCancel := context.WithTimeout(context.WithoutCancel(r.Context()), 5*time.Minute)
	defer flushCancel()

	afterRefs, err := ShowRefs(flushCtx, repoDir)
	if err != nil {
		h.syncMgr.InvalidateCache(repoID)
		abort()
		http.Error(w, fmt.Sprintf("inspect pushed refs: %v", err), http.StatusInternalServerError)
		return
	}

	changedUpdates := computeRefDiff(beforeRefs, afterRefs, userEmail)
	if len(changedUpdates) == 0 {
		// Push was rejected by pre-receive hook or was a no-op; release lease and send gitkit's response.
		abort()
		bufW.FlushTo(w)
		return
	}

	updatedRepo, err := h.syncMgr.FlushHydratedRepo(flushCtx, repoID, holder, userEmail, leaseGen, nil)
	if err != nil {
		releaseRef()
		slog.ErrorContext(r.Context(), "failed to flush pushed objects to storage",
			slog.String("repoId", repoID),
			slog.String("pusherEmail", userEmail),
			slog.Any("error", err),
		)
		http.Error(w, fmt.Sprintf("failed to persist pushed objects to storage: %v", err), http.StatusInternalServerError)
		return
	}

	// Storage commit succeeded: now acknowledge "ok" to the Git client!
	bufW.FlushTo(w)

	slog.InfoContext(r.Context(), "git push flushed successfully",
		slog.String("repoId", repoID),
		slog.String("pusherEmail", userEmail),
		slog.Int64("generation", updatedRepo.Generation),
		slog.Int("updatedRefs", len(changedUpdates)),
	)

	if h.postReceiveFn != nil {
		h.postReceiveFn(updatedRepo, repoDir, userEmail, changedUpdates)
	}
	releaseRef()
}

type bufferedResponseWriter struct {
	header http.Header
	body   bytes.Buffer
	code   int
}

func newBufferedResponseWriter() *bufferedResponseWriter {
	return &bufferedResponseWriter{
		header: make(http.Header),
		code:   http.StatusOK,
	}
}

func (b *bufferedResponseWriter) Header() http.Header {
	return b.header
}

func (b *bufferedResponseWriter) WriteHeader(statusCode int) {
	b.code = statusCode
}

func (b *bufferedResponseWriter) Write(p []byte) (int, error) {
	return b.body.Write(p)
}

// Flush satisfies http.Flusher (required by gitkit's writeFlusher) while keeping bytes buffered
// in memory until FlushTo is explicitly called after durable GCS/Firestore commit.
func (b *bufferedResponseWriter) Flush() {}

func (b *bufferedResponseWriter) FlushTo(w http.ResponseWriter) {
	dst := w.Header()
	for k, vals := range b.header {
		dst[k] = append([]string(nil), vals...)
	}
	w.WriteHeader(b.code)
	_, _ = w.Write(b.body.Bytes())
}

// setupPreReceiveIPC installs a POSIX `/bin/sh` pre-receive script in `<repoDir>/hooks/pre-receive`
// that communicates with an in-process watcher goroutine via `<repoDir>/.hook-ipc` in `/tmp` RAM.
// This requires zero external network calls or binaries (`curl` is not needed).
func (h *HTTPHandler) setupPreReceiveIPC(ctx context.Context, repoDir, repoID, pusherEmail string) (string, func(), error) {
	ipcDir := filepath.Join(repoDir, ".hook-ipc")
	_ = os.RemoveAll(ipcDir)
	if err := os.MkdirAll(ipcDir, 0o755); err != nil {
		return "", nil, err
	}

	hooksDir := filepath.Join(repoDir, "hooks")
	if err := os.MkdirAll(hooksDir, 0o755); err != nil {
		return "", nil, err
	}

	reqFile := filepath.Join(ipcDir, "stdin")
	envFile := filepath.Join(ipcDir, "git.env")
	reqReady := filepath.Join(ipcDir, "req.ready")
	respMsg := filepath.Join(ipcDir, "resp.msg")
	respCode := filepath.Join(ipcDir, "resp.code")

	quotedIPCDir, err := shellQuotePOSIX(ipcDir)
	if err != nil {
		return "", nil, err
	}

	script := fmt.Sprintf(`#!/bin/sh
IPC_DIR=%s
cat > "$IPC_DIR/stdin"
{
  [ -n "$GIT_OBJECT_DIRECTORY" ] && printf "GIT_OBJECT_DIRECTORY=%%s\n" "$GIT_OBJECT_DIRECTORY"
  [ -n "$GIT_ALTERNATE_OBJECT_DIRECTORIES" ] && printf "GIT_ALTERNATE_OBJECT_DIRECTORIES=%%s\n" "$GIT_ALTERNATE_OBJECT_DIRECTORIES"
  [ -n "$GIT_QUARANTINE_PATH" ] && printf "GIT_QUARANTINE_PATH=%%s\n" "$GIT_QUARANTINE_PATH"
} > "$IPC_DIR/git.env"
: > "$IPC_DIR/req.ready"
while [ ! -f "$IPC_DIR/resp.code" ]; do
  sleep 0.01
done
CODE=$(cat "$IPC_DIR/resp.code")
if [ "$CODE" != "0" ]; then
  cat "$IPC_DIR/resp.msg" >&2
  exit 1
fi
exit 0
`, quotedIPCDir)

	scriptPath := filepath.Join(hooksDir, "pre-receive")
	if err := atomicWriteFile(scriptPath, []byte(script), 0o755); err != nil {
		return "", nil, err
	}

	watchCtx, cancel := context.WithCancel(ctx)
	doneCh := make(chan struct{})
	go func() {
		defer close(doneCh)
		ticker := time.NewTicker(5 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-watchCtx.Done():
				return
			case <-ticker.C:
				if _, err := os.Stat(reqReady); err == nil {
					_ = os.Remove(reqReady)
					raw, _ := os.ReadFile(reqFile)
					rawEnv, _ := os.ReadFile(envFile)
					var hookEnv []string
					for _, line := range strings.Split(string(rawEnv), "\n") {
						if trimmed := strings.TrimSpace(line); trimmed != "" {
							hookEnv = append(hookEnv, trimmed)
						}
					}
					updates, parseErr := parsePreReceiveStdin(bytes.NewReader(raw))
					var hookErr error
					if parseErr != nil {
						hookErr = parseErr
					} else if h.preReceiveFn != nil && len(updates) > 0 {
						hookErr = h.preReceiveFn(WithGitEnv(watchCtx, hookEnv), repoID, repoDir, pusherEmail, updates)
					}
					if hookErr != nil {
						slog.WarnContext(watchCtx, "pre-receive hook rejected git push",
							slog.String("repoId", repoID),
							slog.String("pusherEmail", pusherEmail),
							slog.String("reason", hookErr.Error()),
						)
						_ = os.WriteFile(respMsg, []byte(hookErr.Error()+"\n"), 0o644)
						_ = atomicWriteFile(respCode, []byte("1"), 0o644)
					} else {
						_ = atomicWriteFile(respCode, []byte("0"), 0o644)
					}
					return
				}
			}
		}
	}()

	stop := func() {
		cancel()
		<-doneCh
	}
	return ipcDir, stop, nil
}

func parsePreReceiveStdin(r io.Reader) ([]store.RefUpdate, error) {
	var updates []store.RefUpdate
	scanner := bufio.NewScanner(r)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 3 {
			continue
		}
		updates = append(updates, store.RefUpdate{
			OldSHA:  fields[0],
			NewSHA:  fields[1],
			RefName: fields[2],
		})
	}
	return updates, scanner.Err()
}

func computeRefDiff(before, after map[string]string, pusherEmail string) []store.RefUpdate {
	var updates []store.RefUpdate
	seen := make(map[string]bool)
	for ref, newSHA := range after {
		seen[ref] = true
		oldSHA := before[ref]
		if oldSHA != newSHA {
			if oldSHA == "" {
				oldSHA = ZeroSHA
			}
			updates = append(updates, store.RefUpdate{
				RefName:        ref,
				OldSHA:         oldSHA,
				NewSHA:         newSHA,
				UpdatedByEmail: pusherEmail,
			})
		}
	}
	for ref, oldSHA := range before {
		if !seen[ref] {
			updates = append(updates, store.RefUpdate{
				RefName:        ref,
				OldSHA:         oldSHA,
				NewSHA:         ZeroSHA,
				UpdatedByEmail: pusherEmail,
			})
		}
	}
	return updates
}

func isGitWriteRequest(r *http.Request, subPath string) bool {
	if subPath == "/git-receive-pack" {
		return true
	}
	if subPath == "/info/refs" && r.URL.Query().Get("service") == "git-receive-pack" {
		return true
	}
	return false
}

// shellQuotePOSIX wraps `s` in POSIX single quotes (`'...'`), where every character except `'`
// is strictly literal (preventing `$(...)`, backtick, and `$VAR` expansion), and escapes `'` as `'\''`.
func shellQuotePOSIX(s string) (string, error) {
	if strings.ContainsRune(s, 0) {
		return "", errors.New("path contains NUL byte")
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'", nil
}

// parseGitHTTPPath parses `/git/{owner}/{repo}[.git]/{subPath}` into (owner, repo, subPath, ok).
func parseGitHTTPPath(urlPath string) (string, string, string, bool) {
	trimmed := strings.TrimPrefix(urlPath, "/git/")
	if trimmed == urlPath {
		return "", "", "", false
	}

	for _, suffix := range []string{"/info/refs", "/git-upload-pack", "/git-receive-pack"} {
		if strings.HasSuffix(trimmed, suffix) {
			repoPart := strings.TrimSuffix(trimmed, suffix)
			parts := strings.Split(strings.Trim(repoPart, "/"), "/")
			if len(parts) != 2 {
				return "", "", "", false
			}
			owner := parts[0]
			repo := strings.TrimSuffix(parts[1], ".git")
			if err := store.ValidateOwnerAndRepo(owner, repo); err != nil {
				return "", "", "", false
			}
			return owner, repo, suffix, true
		}
	}
	return "", "", "", false
}
