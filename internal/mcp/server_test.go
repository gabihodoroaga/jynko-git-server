package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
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
)

type roundTripFunc func(req *http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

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
	runGit(t, workDir, "config", "user.name", "MCP Tester")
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

func TestStreamableHTTPMCPServerAllTools(t *testing.T) {
	ctx := context.Background()
	meta := store.NewMemoryStore()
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

	// Prepare a local bare repo simulating a Cloud Source Repository (`legacy-csr-service`)
	csrBareDir := filepath.Join(t.TempDir(), "legacy-csr-service.git")
	if err := gitserver.InitBareRepo(ctx, csrBareDir, "refs/heads/main"); err != nil {
		t.Fatalf("InitBareRepo CSR: %v", err)
	}
	seedBareRepoBranch(t, csrBareDir, "main", map[string]string{
		"README.md": "# Legacy CSR Service\n",
	}, "initial csr commit")

	csrSvc := csr.NewService(meta, syncMgr, func(ctx context.Context) (string, error) {
		return "mock-sa-token", nil
	}, func(gcpProject, csrRepoName string) string {
		return csrBareDir
	})
	csrSvc.SetAPIBaseURL("https://sourcerepo.googleapis.com", &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			payload := `{"repos":[{"name":"projects/my-gcp-proj/repos/legacy-csr-service","size":"2048"}]}`
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(strings.NewReader(payload)),
				Header:     make(http.Header),
			}, nil
		}),
	})

	// Create IAP authenticator that verifies fake IAP JWT tokens of form "iap-jwt:<email>"
	authn := auth.NewAuthenticator("test-audience", false, "", func(ctx context.Context, token, audience string) (string, error) {
		if after, ok := strings.CutPrefix(token, "iap-jwt:"); ok {
			return after, nil
		}
		return "", auth.ErrUnauthenticated
	})

	mcpServer := NewServer(meta, syncMgr, prSvc, csrSvc, authn)

	// Seed a primary repository `acme/api` owned by `alice@company.com`, with `bob@company.com` as write collaborator
	repoID := store.RepoID("acme", "api")
	if err := meta.CreateRepository(ctx, &store.Repository{
		ID:                     repoID,
		Owner:                  "acme",
		Name:                   "api",
		OwnerEmail:             "alice@company.com",
		Visibility:             store.VisibilityPrivate,
		DefaultBranch:          "refs/heads/main",
		AllowMergeCommit:       true,
		AllowSquashMerge:       true,
		DefaultMergeStrategy:   store.MergeStrategyMerge,
		AutoDeleteSourceBranch: true,
	}); err != nil {
		t.Fatalf("CreateRepository: %v", err)
	}
	if err := meta.SetCollaborator(ctx, repoID, &store.Collaborator{
		Email: "bob@company.com",
		Role:  store.RoleWrite,
	}); err != nil {
		t.Fatalf("SetCollaborator: %v", err)
	}

	_, err = syncMgr.WithWriteLockAndFlush(ctx, repoID, "alice@company.com", func(repoDir string, _ *store.Repository) error {
		seedBareRepoBranch(t, repoDir, "main", map[string]string{
			"README.md":   "# Acme API\n",
			"cmd/main.go": "package main\n\nfunc main() {}\n",
		}, "Initial main commit")
		seedBareRepoBranch(t, repoDir, "feat/healthz", map[string]string{
			"cmd/main.go": "package main\n\nfunc healthz() string { return \"ok\" }\nfunc main() {}\n",
		}, "feat: add healthz endpoint")
		return nil
	})
	if err != nil {
		t.Fatalf("seed acme/api: %v", err)
	}

	// Helper to send JSON-RPC POST to /mcp
	postMCP := func(iapUser string, method string, params any) JSONRPCResponse {
		t.Helper()
		reqPayload := map[string]any{
			"jsonrpc": "2.0",
			"id":      1,
			"method":  method,
			"params":  params,
		}
		raw, _ := json.Marshal(reqPayload)
		req := httptest.NewRequest(http.MethodPost, "/mcp", bytes.NewReader(raw))
		req.Host = "jynko.example.com"
		req.Header.Set("X-Forwarded-Proto", "https")
		req.Header.Set("Content-Type", "application/json")
		if iapUser != "" {
			req.Header.Set("X-Goog-IAP-JWT-Assertion", "iap-jwt:"+iapUser)
		}
		rec := httptest.NewRecorder()
		mcpServer.ServeHTTP(rec, req)
		if iapUser == "" {
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("expected 401 for unauthenticated MCP request, got %d", rec.Code)
			}
			return JSONRPCResponse{}
		}
		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200 OK for %s, got %d: %s", method, rec.Code, rec.Body.String())
		}
		var rpcResp JSONRPCResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &rpcResp); err != nil {
			t.Fatalf("decode JSON-RPC response: %v", err)
		}
		return rpcResp
	}

	callTool := func(iapUser, toolName string, args map[string]any) (string, bool) {
		t.Helper()
		resp := postMCP(iapUser, "tools/call", map[string]any{
			"name":      toolName,
			"arguments": args,
		})
		if resp.Error != nil {
			t.Fatalf("unexpected RPC protocol error on %s: %+v", toolName, resp.Error)
		}
		rawRes, _ := json.Marshal(resp.Result)
		var toolRes CallToolResult
		if err := json.Unmarshal(rawRes, &toolRes); err != nil {
			t.Fatalf("unmarshal CallToolResult: %v", err)
		}
		if len(toolRes.Content) == 0 {
			return "", toolRes.IsError
		}
		return toolRes.Content[0].Text, toolRes.IsError
	}

	// 1. Verify unauthenticated request is rejected with 401
	postMCP("", "initialize", map[string]any{})

	// 2. Verify `initialize` and `tools/list` (all 14 tools)
	initResp := postMCP("alice@company.com", "initialize", map[string]any{})
	if initResp.Error != nil {
		t.Fatalf("initialize error: %+v", initResp.Error)
	}
	listResp := postMCP("alice@company.com", "tools/list", map[string]any{})
	if listResp.Error != nil {
		t.Fatalf("tools/list error: %+v", listResp.Error)
	}
	if len(mcpServer.Tools()) != 14 {
		t.Fatalf("expected 14 registered MCP tools, got %d", len(mcpServer.Tools()))
	}

	// 3. Test Repo & Code tools (`list_repositories`, `list_branches`, `list_files`, `read_file`, `compare_branches`)
	reposText, isErr := callTool("alice@company.com", "list_repositories", nil)
	if isErr || !strings.Contains(reposText, "acme__api") {
		t.Fatalf("list_repositories failed: isErr=%v text=%s", isErr, reposText)
	}

	// Outsider without access to private repo `acme/api` is denied by RBAC
	_, outsiderErr := callTool("outsider@company.com", "list_branches", map[string]any{
		"owner": "acme",
		"repo":  "api",
	})
	if !outsiderErr {
		t.Fatalf("expected outsider@company.com to be denied access to private repo acme/api")
	}

	branchesText, isErr := callTool("alice@company.com", "list_branches", map[string]any{
		"owner": "acme",
		"repo":  "api",
	})
	if isErr || !strings.Contains(branchesText, "feat/healthz") {
		t.Fatalf("list_branches failed: isErr=%v text=%s", isErr, branchesText)
	}

	filesText, isErr := callTool("alice@company.com", "list_files", map[string]any{
		"owner": "acme",
		"repo":  "api",
		"ref":   "main",
	})
	if isErr || !strings.Contains(filesText, "README.md") {
		t.Fatalf("list_files failed: isErr=%v text=%s", isErr, filesText)
	}

	fileContent, isErr := callTool("alice@company.com", "read_file", map[string]any{
		"owner": "acme",
		"repo":  "api",
		"ref":   "feat/healthz",
		"path":  "cmd/main.go",
	})
	if isErr || !strings.Contains(fileContent, "func healthz()") {
		t.Fatalf("read_file failed: isErr=%v content=%s", isErr, fileContent)
	}

	compareText, isErr := callTool("alice@company.com", "compare_branches", map[string]any{
		"owner": "acme",
		"repo":  "api",
		"base":  "main",
		"head":  "feat/healthz",
	})
	if isErr || !strings.Contains(compareText, "feat: add healthz endpoint") {
		t.Fatalf("compare_branches failed: isErr=%v text=%s", isErr, compareText)
	}

	// 4. Test CSR Migration tools (`list_csr_repositories` & `import_csr_repository`)
	csrListText, isErr := callTool("alice@company.com", "list_csr_repositories", map[string]any{
		"gcp_project": "my-gcp-proj",
	})
	if isErr || !strings.Contains(csrListText, "legacy-csr-service") {
		t.Fatalf("list_csr_repositories failed: isErr=%v text=%s", isErr, csrListText)
	}

	csrImportText, isErr := callTool("alice@company.com", "import_csr_repository", map[string]any{
		"gcp_project":                 "my-gcp-proj",
		"csr_repo_name":               "legacy-csr-service",
		"owner":                       "acme",
		"visibility":                  "internal",
		"enable_write_through_mirror": true,
	})
	if isErr || !strings.Contains(csrImportText, "acme__legacy-csr-service") {
		t.Fatalf("import_csr_repository failed: isErr=%v text=%s", isErr, csrImportText)
	}

	// 5. Test Pull Request tools (`create_pull_request`, `list_pull_requests`, `get_pull_request`,
	// `get_pull_request_diff`, `comment_on_pull_request`, `review_pull_request`, `merge_pull_request`)
	createPRText, isErr := callTool("bob@company.com", "create_pull_request", map[string]any{
		"owner":         "acme",
		"repo":          "api",
		"title":         "Add /healthz endpoint",
		"body":          "Adds healthcheck handler.",
		"source_branch": "feat/healthz",
		"target_branch": "main",
	})
	wantPRWebURL := "https://jynko.example.com/r/acme/api/pulls/1"
	if isErr || !strings.Contains(createPRText, "Add /healthz endpoint") || !strings.Contains(createPRText, wantPRWebURL) {
		t.Fatalf("create_pull_request failed or missing webUrl %q: isErr=%v text=%s", wantPRWebURL, isErr, createPRText)
	}

	listPRsText, isErr := callTool("alice@company.com", "list_pull_requests", map[string]any{
		"owner":  "acme",
		"repo":   "api",
		"status": "open",
	})
	if isErr || !strings.Contains(listPRsText, "Add /healthz endpoint") || !strings.Contains(listPRsText, wantPRWebURL) {
		t.Fatalf("list_pull_requests failed or missing webUrl %q: isErr=%v text=%s", wantPRWebURL, isErr, listPRsText)
	}

	commentText, isErr := callTool("alice@company.com", "comment_on_pull_request", map[string]any{
		"owner":     "acme",
		"repo":      "api",
		"number":    1,
		"body":      "Nice clean healthz implementation!",
		"file_path": "cmd/main.go",
		"line":      3,
		"side":      "RIGHT",
	})
	if isErr || !strings.Contains(commentText, "Nice clean healthz implementation!") {
		t.Fatalf("comment_on_pull_request failed: isErr=%v text=%s", isErr, commentText)
	}

	diffText, isErr := callTool("alice@company.com", "get_pull_request_diff", map[string]any{
		"owner":  "acme",
		"repo":   "api",
		"number": 1,
	})
	if isErr || !strings.Contains(diffText, "cmd/main.go") {
		t.Fatalf("get_pull_request_diff failed: isErr=%v text=%s", isErr, diffText)
	}

	reviewText, isErr := callTool("alice@company.com", "review_pull_request", map[string]any{
		"owner":  "acme",
		"repo":   "api",
		"number": 1,
		"state":  "APPROVED",
		"body":   "LGTM, shipping!",
	})
	if isErr || !strings.Contains(reviewText, `"approvalCount": 1`) {
		t.Fatalf("review_pull_request failed: isErr=%v text=%s", isErr, reviewText)
	}

	getPRText, isErr := callTool("alice@company.com", "get_pull_request", map[string]any{
		"owner":  "acme",
		"repo":   "api",
		"number": 1,
	})
	if isErr || !strings.Contains(getPRText, `"canMerge": true`) || !strings.Contains(getPRText, wantPRWebURL) {
		t.Fatalf("get_pull_request failed or missing webUrl %q: isErr=%v text=%s", wantPRWebURL, isErr, getPRText)
	}

	mergeText, isErr := callTool("alice@company.com", "merge_pull_request", map[string]any{
		"owner":                "acme",
		"repo":                 "api",
		"number":               1,
		"strategy":             "squash",
		"delete_source_branch": true,
	})
	if isErr || !strings.Contains(mergeText, `"status": "merged"`) || !strings.Contains(mergeText, wantPRWebURL) {
		t.Fatalf("merge_pull_request failed or missing webUrl %q: isErr=%v text=%s", wantPRWebURL, isErr, mergeText)
	}

	// 8. Security regression (H-1): reject Git flag injection & path traversal in MCP tools
	probeFile := filepath.Join(t.TempDir(), "mcp-flag-inject-probe")
	flagRef := "--output=" + probeFile

	for _, tc := range []struct {
		tool string
		args map[string]any
	}{
		{
			tool: "read_file",
			args: map[string]any{"owner": "acme", "repo": "api", "ref": flagRef, "path": "README.md"},
		},
		{
			tool: "read_file",
			args: map[string]any{"owner": "acme", "repo": "api", "ref": "main", "path": "../etc/passwd"},
		},
		{
			tool: "list_files",
			args: map[string]any{"owner": "acme", "repo": "api", "ref": flagRef, "path": ""},
		},
		{
			tool: "list_files",
			args: map[string]any{"owner": "acme", "repo": "api", "ref": "main", "path": "../../etc"},
		},
		{
			tool: "compare_branches",
			args: map[string]any{"owner": "acme", "repo": "api", "base": flagRef, "head": "main"},
		},
		{
			tool: "create_pull_request",
			args: map[string]any{"owner": "acme", "repo": "api", "title": "Bad PR", "source_branch": flagRef, "target_branch": "main"},
		},
	} {
		errText, toolFailed := callTool("alice@company.com", tc.tool, tc.args)
		if !toolFailed {
			t.Fatalf("expected MCP tool %s(%v) to fail validation, got success: %s", tc.tool, tc.args, errText)
		}
	}
	if _, statErr := os.Stat(probeFile); !os.IsNotExist(statErr) {
		t.Fatalf("CRITICAL: Git flag injection created probe file %s!", probeFile)
	}

	// 8. GITS-32: `on_behalf_of` attribution is only accepted from trusted agent accounts.
	if _, err := syncMgr.WithWriteLockAndFlush(ctx, repoID, "alice@company.com", func(repoDir string, _ *store.Repository) error {
		seedBareRepoBranch(t, repoDir, "feat/agent", map[string]string{"agent.txt": "agent\n"}, "feat: agent change")
		return nil
	}); err != nil {
		t.Fatalf("seed feat/agent: %v", err)
	}
	agentPR := map[string]any{
		"owner": "acme", "repo": "api", "title": "Agent PR",
		"source_branch": "feat/agent", "target_branch": "main",
		"on_behalf_of": "Alice Anders <Alice@Company.com>",
	}
	if text, isErr := callTool("bob@company.com", "create_pull_request", agentPR); !isErr || !strings.Contains(text, "trusted agent") {
		t.Fatalf("on_behalf_of from an untrusted caller must fail: isErr=%v text=%s", isErr, text)
	}
	mcpServer.SetTrustedAgentEmails([]string{" Bob@Company.com "})
	badPerson := map[string]any{}
	for k, v := range agentPR {
		badPerson[k] = v
	}
	badPerson["on_behalf_of"] = "Mallory <outsider@company.com>"
	if text, isErr := callTool("bob@company.com", "create_pull_request", badPerson); !isErr {
		t.Fatalf("on_behalf_of a person without repo access must fail: %s", text)
	}
	agentPRText, isErr := callTool("bob@company.com", "create_pull_request", agentPR)
	if isErr || !strings.Contains(agentPRText, `"authorEmail": "bob@company.com"`) ||
		!strings.Contains(agentPRText, `"authorName": "Alice Anders"`) || !strings.Contains(agentPRText, `"onBehalfOfEmail": "alice@company.com"`) {
		t.Fatalf("agent PR attribution: isErr=%v text=%s", isErr, agentPRText)
	}
	if p, err := meta.GetUserProfile(ctx, "alice@company.com"); err != nil || p.Name != "Alice Anders" {
		t.Fatalf("agent-provided name should seed the empty profile: %+v %v", p, err)
	}
	// An existing profile name is not overwritten by later agent calls; the call's own name is still recorded.
	commentText, isErr = callTool("bob@company.com", "comment_on_pull_request", map[string]any{
		"owner": "acme", "repo": "api", "number": 2, "body": "via agent", "on_behalf_of": "A. Anders <alice@company.com>",
	})
	if isErr || !strings.Contains(commentText, `"authorName": "A. Anders"`) || !strings.Contains(commentText, `"onBehalfOfEmail": "alice@company.com"`) {
		t.Fatalf("agent comment attribution: isErr=%v text=%s", isErr, commentText)
	}
	if p, _ := meta.GetUserProfile(ctx, "alice@company.com"); p == nil || p.Name != "Alice Anders" {
		t.Fatalf("existing profile name must not be overwritten: %+v", p)
	}
}
