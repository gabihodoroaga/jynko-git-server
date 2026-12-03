package api

import (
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
	"github.com/gabihodoroaga/jynko-git-server/internal/store"
)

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
