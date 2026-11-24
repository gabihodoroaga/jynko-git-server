package governance

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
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

	"github.com/gabihodoroaga/jynko-git-server/internal/gitserver"
	"github.com/gabihodoroaga/jynko-git-server/internal/store"
)

type mockRoundTripper func(req *http.Request) (*http.Response, error)

func (m mockRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	return m(req)
}

func TestCodeOwnersParserAndEvaluator(t *testing.T) {
	codeOwnersText := `
# Global fallback owner
* @platform-lead@company.com

# Auth directory requires security approval
/internal/auth/** sec-lead@company.com cto@company.com

# Database migrations
*.sql dba@company.com
`
	rules := ParseCodeOwners(codeOwnersText)
	if len(rules) != 3 {
		t.Fatalf("expected 3 CODEOWNERS rules, got %d", len(rules))
	}

	changedFiles := []string{
		"README.md",
		"internal/auth/iap.go",
		"migrations/001_init.sql",
	}

	// Only platform-lead and dba approved; sec-lead/cto has not approved yet.
	eval := EvaluatePRCodeOwners(rules, changedFiles, map[string]bool{
		"platform-lead@company.com": true,
		"dba@company.com":           true,
	})
	if eval.AllSatisfied {
		t.Fatalf("expected AllSatisfied == false when /internal/auth/** is unapproved, got %+v", eval)
	}
	if len(eval.Groups) != 3 {
		t.Fatalf("expected 3 matched CODEOWNERS groups, got %d", len(eval.Groups))
	}

	// Once cto@company.com approves, all 3 groups are satisfied!
	eval2 := EvaluatePRCodeOwners(rules, changedFiles, map[string]bool{
		"platform-lead@company.com": true,
		"dba@company.com":           true,
		"cto@company.com":           true,
	})
	if !eval2.AllSatisfied {
		t.Fatalf("expected AllSatisfied == true once cto@company.com approved, got %+v", eval2)
	}

	// Domain-scoped `@handle` verification (H-5):
	handleRules := ParseCodeOwners("/auth/** @sec-lead\n")
	if evalCross := EvaluatePRCodeOwnersForDomain(handleRules, []string{"auth/jwt.go"}, map[string]bool{
		"sec-lead@attacker.org": true,
	}, "company.com"); evalCross.AllSatisfied {
		t.Fatalf("expected cross-domain sec-lead@attacker.org NOT to satisfy @sec-lead for company.com")
	}
	if evalOrg := EvaluatePRCodeOwnersForDomain(handleRules, []string{"auth/jwt.go"}, map[string]bool{
		"sec-lead@company.com": true,
	}, "company.com"); !evalOrg.AllSatisfied {
		t.Fatalf("expected same-domain sec-lead@company.com to satisfy @sec-lead for company.com")
	}
	// Public freemail domains (e.g. gmail.com) must NEVER allow `@handle` wildcarding across unrelated accounts!
	if got := ExtractTrustedHandleDomain("alice@gmail.com"); got != "" {
		t.Fatalf("expected empty trusted handle domain for gmail.com, got %q", got)
	}
	if evalFreemail := EvaluatePRCodeOwnersForDomain(handleRules, []string{"auth/jwt.go"}, map[string]bool{
		"sec-lead@gmail.com": true,
	}, ExtractTrustedHandleDomain("owner@gmail.com")); evalFreemail.AllSatisfied {
		t.Fatalf("expected gmail.com NOT to satisfy bare @sec-lead handle")
	}
}

func TestPreReceivePipelineAndWebhooks(t *testing.T) {
	ctx := context.Background()
	rootDir := t.TempDir()
	bareDir := filepath.Join(rootDir, "repo.git")
	workDir := filepath.Join(rootDir, "work")

	if err := gitserver.InitBareRepo(ctx, bareDir, "refs/heads/main"); err != nil {
		t.Fatalf("InitBareRepo failed: %v", err)
	}
	runGit(t, rootDir, "clone", bareDir, workDir)
	runGit(t, workDir, "config", "user.name", "Alice")
	runGit(t, workDir, "config", "user.email", "alice@company.com")
	runGit(t, workDir, "checkout", "-b", "main")
	if err := os.WriteFile(filepath.Join(workDir, "app.go"), []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, workDir, "add", ".")
	runGit(t, workDir, "commit", "-m", "FEAT-1: Initial commit")
	runGit(t, workDir, "push", "origin", "main")

	refs, _ := gitserver.ShowRefs(ctx, bareDir)
	mainSHA := refs["refs/heads/main"]

	meta := store.NewMemoryStore()
	repo := &store.Repository{
		ID:         store.RepoID("acme", "core"),
		Owner:      "acme",
		OwnerEmail: "alice@company.com",
		Name:       "core",
	}
	_ = meta.CreateRepository(ctx, repo)

	// Protect `main` against direct push, force push, and deletion.
	_ = meta.UpsertBranchProtection(ctx, repo.ID, &store.BranchProtection{
		Pattern:         "main",
		BlockDirectPush: true,
		BlockForcePush:  true,
		BlockDeletion:   true,
	})

	// Configure built-in policy hooks:
	// - Branch name must match `^(feat|fix)/[a-z0-9-]+$`
	// - Commit subject must match `^(FEAT|FIX)-[0-9]+:`
	// - Max file size: 1024 bytes
	// - Secret scanning: enabled
	_ = meta.SaveHooksConfig(ctx, repo.ID, &store.HooksConfig{
		BranchNameRegex:  `^(feat|fix)/[a-z0-9-]+$`,
		CommitMsgRegex:   `^(FEAT|FIX)-[0-9]+:`,
		MaxFileSizeBytes: 1024,
		EnableSecretScan: true,
	})

	var lastWebhookSig string
	var lastWebhookEvent string
	syncHookAllowed := true

	httpClient := &http.Client{
		Transport: mockRoundTripper(func(req *http.Request) (*http.Response, error) {
			bodyBytes, _ := io.ReadAll(req.Body)
			if req.URL.Host == "pre-receive.internal" {
				expectedSig := ComputeHMACSignature("sync-secret", bodyBytes)
				if req.Header.Get("X-GitServer-Signature-256") != expectedSig {
					return &http.Response{
						StatusCode: http.StatusUnauthorized,
						Body:       io.NopCloser(strings.NewReader(`{"allowed":false,"message":"invalid signature"}`)),
					}, nil
				}
				if !syncHookAllowed {
					return &http.Response{
						StatusCode: http.StatusOK,
						Body:       io.NopCloser(strings.NewReader(`{"allowed":false,"message":"CI policy freeze active"}`)),
					}, nil
				}
				return &http.Response{
					StatusCode: http.StatusOK,
					Body:       io.NopCloser(strings.NewReader(`{"allowed":true}`)),
				}, nil
			}
			// Async webhook endpoint
			lastWebhookSig = req.Header.Get("X-GitServer-Signature-256")
			lastWebhookEvent = req.Header.Get("X-GitServer-Event")
			return &http.Response{
				StatusCode: http.StatusAccepted,
				Body:       io.NopCloser(strings.NewReader("ok")),
			}, nil
		}),
	}

	engine := NewEngine(meta, httpClient)

	// 1. Direct push to protected `main` -> rejected!
	err := engine.RunPreReceive(ctx, repo.ID, bareDir, "alice@company.com", []store.RefUpdate{
		{RefName: "refs/heads/main", OldSHA: mainSHA, NewSHA: mainSHA},
	})
	if err == nil || !strings.Contains(err.Error(), "is protected") {
		t.Fatalf("expected protected branch direct push rejection, got %v", err)
	}

	// 2. Branch deletion on protected `main` -> rejected!
	err = engine.RunPreReceive(ctx, repo.ID, bareDir, "alice@company.com", []store.RefUpdate{
		{RefName: "refs/heads/main", OldSHA: mainSHA, NewSHA: gitserver.ZeroSHA},
	})
	if err == nil || !strings.Contains(err.Error(), "cannot be deleted") {
		t.Fatalf("expected protected branch deletion rejection, got %v", err)
	}

	// 3. Invalid branch name (`bad-branch`) -> rejected by BranchNameRegex!
	err = engine.RunPreReceive(ctx, repo.ID, bareDir, "alice@company.com", []store.RefUpdate{
		{RefName: "refs/heads/bad-branch", OldSHA: gitserver.ZeroSHA, NewSHA: mainSHA},
	})
	if err == nil || !strings.Contains(err.Error(), "Branch name \"bad-branch\" does not match") {
		t.Fatalf("expected branch regex rejection, got %v", err)
	}

	// 4. Commit message regex check: push a commit with bad subject (`bad commit message`) -> rejected!
	runGit(t, workDir, "checkout", "-b", "feat/test-hooks")
	if err := os.WriteFile(filepath.Join(workDir, "small.txt"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, workDir, "add", ".")
	runGit(t, workDir, "commit", "-m", "bad commit message without ticket")
	runGit(t, workDir, "push", "origin", "feat/test-hooks")
	refs, _ = gitserver.ShowRefs(ctx, bareDir)
	badCommitSHA := refs["refs/heads/feat/test-hooks"]

	err = engine.RunPreReceive(ctx, repo.ID, bareDir, "alice@company.com", []store.RefUpdate{
		{RefName: "refs/heads/feat/test-hooks", OldSHA: mainSHA, NewSHA: badCommitSHA},
	})
	if err == nil || !strings.Contains(err.Error(), "does not match required pattern") {
		t.Fatalf("expected commit message regex rejection, got %v", err)
	}

	// 5. Max file size check: commit a 2048-byte file (> 1024 limit) with valid commit message -> rejected!
	runGit(t, workDir, "reset", "--hard", mainSHA)
	if err := os.WriteFile(filepath.Join(workDir, "large.bin"), []byte(strings.Repeat("A", 2048)), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, workDir, "add", ".")
	runGit(t, workDir, "commit", "-m", "FEAT-2: Add large file")
	runGit(t, workDir, "push", "--force", "origin", "feat/test-hooks")
	refs, _ = gitserver.ShowRefs(ctx, bareDir)
	largeBlobSHA := refs["refs/heads/feat/test-hooks"]

	err = engine.RunPreReceive(ctx, repo.ID, bareDir, "alice@company.com", []store.RefUpdate{
		{RefName: "refs/heads/feat/test-hooks", OldSHA: mainSHA, NewSHA: largeBlobSHA},
	})
	if err == nil || !strings.Contains(err.Error(), "exceeds maximum allowed blob size") {
		t.Fatalf("expected max file size rejection, got %v", err)
	}

	// 6. Secret scan check: commit an AWS Access Key ID (`AKIAIOSFODNN7EXAMPLE`) -> rejected!
	runGit(t, workDir, "reset", "--hard", mainSHA)
	if err := os.WriteFile(filepath.Join(workDir, "config.env"), []byte("AWS_KEY=AKIAIOSFODNN7EXAMPLE\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, workDir, "add", ".")
	runGit(t, workDir, "commit", "-m", "FEAT-3: Add config")
	runGit(t, workDir, "push", "--force", "origin", "feat/test-hooks")
	refs, _ = gitserver.ShowRefs(ctx, bareDir)
	secretCommitSHA := refs["refs/heads/feat/test-hooks"]

	err = engine.RunPreReceive(ctx, repo.ID, bareDir, "alice@company.com", []store.RefUpdate{
		{RefName: "refs/heads/feat/test-hooks", OldSHA: mainSHA, NewSHA: secretCommitSHA},
	})
	if err == nil || !strings.Contains(err.Error(), "Secret scan detected AWS Access Key ID") {
		t.Fatalf("expected secret scan rejection, got %v", err)
	}

	// 6b. Multi-commit secret scan bypass check (H-5): add a GitHub PAT in commit 1, delete the file in commit 2,
	// and push both commits together — MUST STILL BE REJECTED even though `mainSHA..head` net tree diff is empty!
	runGit(t, workDir, "reset", "--hard", mainSHA)
	fakePAT := "ghp_" + strings.Repeat("a1B2", 9) // 36 alnum chars after ghp_
	if err := os.WriteFile(filepath.Join(workDir, "temp-secret.txt"), []byte("TOKEN="+fakePAT+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, workDir, "add", ".")
	runGit(t, workDir, "commit", "-m", "FEAT-30: Accidentally add token")
	runGit(t, workDir, "rm", "temp-secret.txt")
	runGit(t, workDir, "commit", "-m", "FEAT-31: Remove temp-secret.txt")
	runGit(t, workDir, "push", "--force", "origin", "feat/test-hooks")
	refs, _ = gitserver.ShowRefs(ctx, bareDir)
	addedRemovedSecretSHA := refs["refs/heads/feat/test-hooks"]

	err = engine.RunPreReceive(ctx, repo.ID, bareDir, "alice@company.com", []store.RefUpdate{
		{RefName: "refs/heads/feat/test-hooks", OldSHA: mainSHA, NewSHA: addedRemovedSecretSHA},
	})
	if err == nil || !strings.Contains(err.Error(), "GitHub Personal Access Token") {
		t.Fatalf("expected secret added and removed in same push to be rejected, got %v", err)
	}

	// 6c. Added line starting with `++` (`+++` in unified diff) must NOT be skipped as a file header!
	runGit(t, workDir, "reset", "--hard", mainSHA)
	if err := os.WriteFile(filepath.Join(workDir, "plusplus.txt"), []byte("++AKIAIOSFODNN7EXAMPLE\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, workDir, "add", ".")
	runGit(t, workDir, "commit", "-m", "FEAT-32: Leading double-plus secret")
	runGit(t, workDir, "push", "--force", "origin", "feat/test-hooks")
	refs, _ = gitserver.ShowRefs(ctx, bareDir)
	plusPlusSecretSHA := refs["refs/heads/feat/test-hooks"]

	err = engine.RunPreReceive(ctx, repo.ID, bareDir, "alice@company.com", []store.RefUpdate{
		{RefName: "refs/heads/feat/test-hooks", OldSHA: mainSHA, NewSHA: plusPlusSecretSHA},
	})
	if err == nil || !strings.Contains(err.Error(), "AWS Access Key ID") {
		t.Fatalf("expected ++-prefixed secret line to be rejected, got %v", err)
	}

	// 6d. Unbounded commit inspection check (H-5): push 110 commits where the OLDEST commit (#1, >100 back)
	// violates CommitMsgRegex — MUST BE REJECTED!
	runGit(t, workDir, "reset", "--hard", mainSHA)
	for i := 1; i <= 110; i++ {
		content := strings.Repeat("x", i%17+1) + "\n"
		if err := os.WriteFile(filepath.Join(workDir, "seq.txt"), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		runGit(t, workDir, "add", "seq.txt")
		msg := "FEAT-100: Valid commit"
		if i == 1 {
			msg = "sneaky invalid oldest commit beyond 100 cap"
		}
		runGit(t, workDir, "commit", "-m", msg)
	}
	runGit(t, workDir, "push", "--force", "origin", "feat/test-hooks")
	refs, _ = gitserver.ShowRefs(ctx, bareDir)
	manyCommitsSHA := refs["refs/heads/feat/test-hooks"]

	err = engine.RunPreReceive(ctx, repo.ID, bareDir, "alice@company.com", []store.RefUpdate{
		{RefName: "refs/heads/feat/test-hooks", OldSHA: mainSHA, NewSHA: manyCommitsSHA},
	})
	if err == nil || !strings.Contains(err.Error(), "sneaky invalid oldest commit") {
		t.Fatalf("expected oldest commit in 110-commit push to be rejected by CommitMsgRegex, got %v", err)
	}

	// 7. Clean commit + Synchronous HTTP Pre-Receive Hook (both allowed and rejected states)
	runGit(t, workDir, "reset", "--hard", mainSHA)
	if err := os.WriteFile(filepath.Join(workDir, "clean.go"), []byte("package main\n// clean\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, workDir, "add", ".")
	runGit(t, workDir, "commit", "-m", "FEAT-4: Clean feature commit")
	runGit(t, workDir, "push", "--force", "origin", "feat/test-hooks")
	refs, _ = gitserver.ShowRefs(ctx, bareDir)
	cleanCommitSHA := refs["refs/heads/feat/test-hooks"]

	_ = meta.SaveHooksConfig(ctx, repo.ID, &store.HooksConfig{
		BranchNameRegex:      `^(feat|fix)/[a-z0-9-]+$`,
		CommitMsgRegex:       `^(FEAT|FIX)-[0-9]+:`,
		MaxFileSizeBytes:     1024,
		EnableSecretScan:     true,
		SyncPreReceiveURL:    "https://pre-receive.internal/validate",
		SyncPreReceiveSecret: "sync-secret",
	})

	syncHookAllowed = false
	err = engine.RunPreReceive(ctx, repo.ID, bareDir, "alice@company.com", []store.RefUpdate{
		{RefName: "refs/heads/feat/test-hooks", OldSHA: mainSHA, NewSHA: cleanCommitSHA},
	})
	if err == nil || !strings.Contains(err.Error(), "CI policy freeze active") {
		t.Fatalf("expected external sync pre-receive rejection, got %v", err)
	}

	syncHookAllowed = true
	err = engine.RunPreReceive(ctx, repo.ID, bareDir, "alice@company.com", []store.RefUpdate{
		{RefName: "refs/heads/feat/test-hooks", OldSHA: mainSHA, NewSHA: cleanCommitSHA},
	})
	if err != nil {
		t.Fatalf("expected clean commit with allowed sync hook to pass, got %v", err)
	}

	// 8. Test HMAC-SHA256 Webhook Dispatcher
	_ = meta.CreateWebhook(ctx, repo.ID, &store.Webhook{
		ID:        "wh-1",
		TargetURL: "https://webhooks.internal/events",
		Secret:    "wh-secret-123",
		Events:    []string{"push", "pull_request.*"},
		Active:    true,
	})
	if err := engine.DispatchWebhooks(ctx, repo.ID, "pull_request.opened", "alice@company.com", map[string]any{"number": 1}); err != nil {
		t.Fatalf("DispatchWebhooks failed: %v", err)
	}
	if lastWebhookEvent != "pull_request.opened" || !strings.HasPrefix(lastWebhookSig, "sha256=") {
		t.Fatalf("unexpected webhook headers: event=%q sig=%q", lastWebhookEvent, lastWebhookSig)
	}
	hooks, _ := meta.ListWebhooks(ctx, repo.ID)
	if len(hooks) != 1 || hooks[0].LastStatusCode != http.StatusAccepted {
		t.Fatalf("expected webhook LastStatusCode=202, got %+v", hooks[0])
	}
}

func runGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
	}
}

type countingReadCloser struct {
	r     io.Reader
	bytes atomic.Int64
}

func (c *countingReadCloser) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.bytes.Add(int64(n))
	return n, err
}

func (c *countingReadCloser) Close() error {
	return nil
}

func TestSSRFProtectionAndBoundedHookResponses(t *testing.T) {
	ctx := context.Background()

	// 1. ValidateOutboundHookURL blocks metadata, loopback, RFC1918, CGNAT, NAT64, IPv4-mapped IPv6,
	// obfuscated numeric/hex/octal IPs, bad schemes, and embedded credentials.
	blockedURLs := []string{
		"",
		"http://169.254.169.254/computeMetadata/v1/instance/service-accounts/default/token",
		"http://[::ffff:169.254.169.254]/computeMetadata/v1/",
		"http://[64:ff9b::a9fe:a9fe]/computeMetadata/v1/",
		"http://metadata.google.internal/computeMetadata/v1/",
		"http://metadata.google.internal./computeMetadata/v1/",
		"http://metadata/computeMetadata/v1/",
		"http://internal.google.internal/hook",
		"http://localhost:8080/hook",
		"http://sub.localhost/hook",
		"http://127.0.0.1:8080/hook",
		"http://127.12.34.56/hook",
		"http://[::1]:8080/hook",
		"http://0.0.0.0/hook",
		"http://10.0.0.5/hook",
		"http://100.64.0.1/hook",
		"http://172.16.0.1/hook",
		"http://192.168.1.1/hook",
		"http://[fc00::1]/hook",
		"http://[fe80::1]/hook",
		"http://2130706433/hook",
		"http://0x7f000001/hook",
		"http://0177.0.0.1/hook",
		"file:///etc/passwd",
		"gopher://127.0.0.1:6379/_INFO",
		"https://user:secret@hooks.example.com/hook",
	}
	for _, raw := range blockedURLs {
		if _, err := ValidateOutboundHookURL(raw); !errors.Is(err, ErrBlockedHookURL) {
			t.Fatalf("expected ValidateOutboundHookURL(%q) to fail with ErrBlockedHookURL, got %v", raw, err)
		}
	}

	allowedURLs := []string{
		"https://hooks.example.com/git/pre-receive",
		"https://8.8.8.8:8443/webhook",
		"https://[2606:4700:4700::1111]/webhook",
	}
	for _, raw := range allowedURLs {
		if _, err := ValidateOutboundHookURL(raw); err != nil {
			t.Fatalf("expected ValidateOutboundHookURL(%q) to succeed, got %v", raw, err)
		}
	}

	// 2. Dial-time / socket-level SSRF guard in NewSafeWebhookHTTPClient refuses loopback connections.
	var loopbackHit atomic.Bool
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		loopbackHit.Store(true)
		w.WriteHeader(http.StatusOK)
	}))
	defer ts.Close()

	safeClient := NewSafeWebhookHTTPClient(2 * time.Second)
	if _, err := safeClient.Get(ts.URL); !errors.Is(err, ErrBlockedHookURL) {
		t.Fatalf("expected NewSafeWebhookHTTPClient to block loopback server %s with ErrBlockedHookURL, got %v", ts.URL, err)
	}
	if loopbackHit.Load() {
		t.Fatalf("loopback httptest.Server was reached despite NewSafeWebhookHTTPClient SSRF dialer guard")
	}

	// 3. Prepare bare repo + Engine to test redirect blocking, 64 KiB cap, fail-closed HTML, and error sanitization.
	rootDir := t.TempDir()
	bareDir := filepath.Join(rootDir, "repo.git")
	workDir := filepath.Join(rootDir, "work")
	if err := gitserver.InitBareRepo(ctx, bareDir, "refs/heads/main"); err != nil {
		t.Fatal(err)
	}
	runGit(t, rootDir, "clone", bareDir, workDir)
	runGit(t, workDir, "config", "user.name", "Alice")
	runGit(t, workDir, "config", "user.email", "alice@company.com")
	runGit(t, workDir, "checkout", "-b", "main")
	if err := os.WriteFile(filepath.Join(workDir, "main.go"), []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, workDir, "add", ".")
	runGit(t, workDir, "commit", "-m", "initial")
	runGit(t, workDir, "push", "origin", "main")
	refs, _ := gitserver.ShowRefs(ctx, bareDir)
	mainSHA := refs["refs/heads/main"]

	runGit(t, workDir, "checkout", "-b", "feat/h6")
	if err := os.WriteFile(filepath.Join(workDir, "h6.go"), []byte("package main\n// h6\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, workDir, "add", ".")
	runGit(t, workDir, "commit", "-m", "h6 commit")
	runGit(t, workDir, "push", "origin", "feat/h6")
	refs, _ = gitserver.ShowRefs(ctx, bareDir)
	featSHA := refs["refs/heads/feat/h6"]

	meta := store.NewMemoryStore()
	repoID := store.RepoID("acme", "h6")
	_ = meta.CreateRepository(ctx, &store.Repository{
		ID:         repoID,
		Owner:      "acme",
		OwnerEmail: "alice@company.com",
		Name:       "h6",
	})

	var metadataHit atomic.Bool
	var webhookBodyReader *countingReadCloser
	var preReceiveBodyReader *countingReadCloser
	mode := ""

	customClient := &http.Client{
		Transport: mockRoundTripper(func(req *http.Request) (*http.Response, error) {
			if req.URL.Host == "169.254.169.254" {
				metadataHit.Store(true)
				return &http.Response{
					StatusCode: http.StatusOK,
					Body:       io.NopCloser(strings.NewReader(`{"access_token":"leaked"}`)),
				}, nil
			}
			switch mode {
			case "redirect":
				hdr := make(http.Header)
				hdr.Set("Location", "http://169.254.169.254/computeMetadata/v1/instance/service-accounts/default/token")
				return &http.Response{
					StatusCode: http.StatusFound,
					Header:     hdr,
					Body:       io.NopCloser(strings.NewReader("")),
				}, nil
			case "oversize_prereceive":
				preReceiveBodyReader = &countingReadCloser{
					r: bytes.NewReader(bytes.Repeat([]byte("X"), 256*1024)),
				}
				return &http.Response{
					StatusCode: http.StatusOK,
					Body:       preReceiveBodyReader,
				}, nil
			case "html_200":
				return &http.Response{
					StatusCode: http.StatusOK,
					Body:       io.NopCloser(strings.NewReader("<html><body>SSO Login Required</body></html>")),
				}, nil
			case "ansi_long_message":
				longMsg := "\x1b[31mPOLICY ALERT\x1b[0m\n" + strings.Repeat("Z", 1200)
				raw, _ := json.Marshal(SyncPreReceiveResponse{Allowed: false, Message: longMsg})
				return &http.Response{
					StatusCode: http.StatusForbidden,
					Body:       io.NopCloser(bytes.NewReader(raw)),
				}, nil
			case "oversize_webhook":
				webhookBodyReader = &countingReadCloser{
					r: bytes.NewReader(bytes.Repeat([]byte("W"), 1024*1024)),
				}
				return &http.Response{
					StatusCode: http.StatusAccepted,
					Body:       webhookBodyReader,
				}, nil
			default:
				return &http.Response{
					StatusCode: http.StatusOK,
					Body:       io.NopCloser(strings.NewReader(`{"allowed":true}`)),
				}, nil
			}
		}),
	}
	engine := NewEngine(meta, customClient)
	updates := []store.RefUpdate{{RefName: "refs/heads/feat/h6", OldSHA: mainSHA, NewSHA: featSHA}}

	// 3a. Stored SSRF URL in HooksConfig is blocked before HTTP callout even happens
	_ = meta.SaveHooksConfig(ctx, repoID, &store.HooksConfig{
		SyncPreReceiveURL: "http://169.254.169.254/computeMetadata/v1/",
	})
	if err := engine.RunPreReceive(ctx, repoID, bareDir, "alice@company.com", updates); err == nil || !errors.Is(err, ErrBlockedHookURL) {
		t.Fatalf("expected stored metadata URL in HooksConfig to fail with ErrBlockedHookURL, got %v", err)
	}

	// 3b. 302 Redirect to 169.254.169.254 is NOT followed in either pre-receive or webhooks
	_ = meta.SaveHooksConfig(ctx, repoID, &store.HooksConfig{
		SyncPreReceiveURL: "https://hooks.example.com/pre-receive",
	})
	mode = "redirect"
	err := engine.RunPreReceive(ctx, repoID, bareDir, "alice@company.com", updates)
	if err == nil || !strings.Contains(err.Error(), "HTTP 302") {
		t.Fatalf("expected 302 redirect to be rejected without following, got %v", err)
	}
	if metadataHit.Load() {
		t.Fatalf("169.254.169.254 redirect target was requested during pre-receive")
	}

	_ = meta.CreateWebhook(ctx, repoID, &store.Webhook{
		ID:        "wh-redir",
		TargetURL: "https://hooks.example.com/webhook",
		Events:    []string{"push"},
		Active:    true,
	})
	if err := engine.DispatchWebhooks(ctx, repoID, "push", "alice@company.com", map[string]any{"ok": true}); err != nil {
		t.Fatalf("DispatchWebhooks failed: %v", err)
	}
	if metadataHit.Load() {
		t.Fatalf("169.254.169.254 redirect target was requested during webhook dispatch")
	}
	whs, _ := meta.ListWebhooks(ctx, repoID)
	if len(whs) != 1 || whs[0].LastStatusCode != http.StatusFound {
		t.Fatalf("expected webhook LastStatusCode=302 (unfollowed), got %+v", whs)
	}

	// 3c. Oversized pre-receive response (> 64 KiB) stops reading at 64 KiB + 1 and rejects cleanly
	mode = "oversize_prereceive"
	err = engine.RunPreReceive(ctx, repoID, bareDir, "alice@company.com", updates)
	if err == nil || !strings.Contains(err.Error(), "exceeded maximum allowed size") {
		t.Fatalf("expected oversized pre-receive response to be rejected, got %v", err)
	}
	if gotRead := preReceiveBodyReader.bytes.Load(); gotRead > MaxHookResponseBytes+1 {
		t.Fatalf("expected pre-receive reader to stop at %d bytes, read %d bytes", MaxHookResponseBytes+1, gotRead)
	}

	// 3d. 200 OK with non-JSON HTML body fails closed
	mode = "html_200"
	err = engine.RunPreReceive(ctx, repoID, bareDir, "alice@company.com", updates)
	if err == nil || !strings.Contains(err.Error(), "SSO Login Required") {
		t.Fatalf("expected 200 OK non-JSON HTML response to fail closed, got %v", err)
	}

	// 3e. ANSI escape codes stripped and long message capped to MaxHookErrorMessageChars
	mode = "ansi_long_message"
	err = engine.RunPreReceive(ctx, repoID, bareDir, "alice@company.com", updates)
	if err == nil {
		t.Fatalf("expected rejection for ansi_long_message")
	}
	if strings.Contains(err.Error(), "\x1b") {
		t.Fatalf("expected ANSI escape characters to be stripped from error message, got %q", err.Error())
	}
	if !strings.HasSuffix(err.Error(), "...") || len(err.Error()) > MaxHookErrorMessageChars+100 {
		t.Fatalf("expected truncated error message ending in '...', got len=%d: %q", len(err.Error()), err.Error())
	}

	// 3f. Oversized webhook response drains at most MaxHookResponseBytes (64 KiB)
	mode = "oversize_webhook"
	if err := engine.DispatchWebhooks(ctx, repoID, "push", "alice@company.com", map[string]any{"ok": true}); err != nil {
		t.Fatalf("DispatchWebhooks failed: %v", err)
	}
	if gotRead := webhookBodyReader.bytes.Load(); gotRead > MaxHookResponseBytes {
		t.Fatalf("expected webhook response drain to cap at %d bytes, drained %d bytes", MaxHookResponseBytes, gotRead)
	}
}

func TestIsBranchProtectedRequiresForcePushOrDeletionBlock(t *testing.T) {
	rules := []*store.BranchProtection{
		{ID: "main", Pattern: "main", RequiredApprovals: 2, RequireCodeOwners: true},
		{ID: "dev", Pattern: "dev", BlockDeletion: true},
		{ID: "release", Pattern: "release/*", BlockForcePush: true},
	}
	cases := map[string]bool{
		"refs/heads/main":        false,
		"refs/heads/dev":         true,
		"refs/heads/release/1.0": true,
		"refs/heads/feature/a":   false,
		"refs/tags/v1":           false,
	}
	for ref, want := range cases {
		if got := IsBranchProtected(rules, ref); got != want {
			t.Errorf("IsBranchProtected(%q) = %v, want %v", ref, got, want)
		}
	}
	if HasNonProtectionSettings(rules[1]) || !HasNonProtectionSettings(rules[0]) {
		t.Errorf("HasNonProtectionSettings returned unexpected results")
	}
}
