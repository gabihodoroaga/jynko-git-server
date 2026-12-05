package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"github.com/gabihodoroaga/jynko-git-server/internal/auth"
	"github.com/gabihodoroaga/jynko-git-server/internal/csr"
	"github.com/gabihodoroaga/jynko-git-server/internal/gitserver"
	"github.com/gabihodoroaga/jynko-git-server/internal/governance"
	"github.com/gabihodoroaga/jynko-git-server/internal/pr"
	"github.com/gabihodoroaga/jynko-git-server/internal/store"
)

type mcpContextKey string

const requestBaseURLContextKey mcpContextKey = "mcpRequestBaseURL"

func withRequestBaseURL(ctx context.Context, r *http.Request) context.Context {
	if r == nil {
		return ctx
	}
	host := strings.TrimSpace(r.Host)
	if host == "" {
		return ctx
	}
	scheme := "http"
	if xfp := strings.TrimSpace(strings.Split(r.Header.Get("X-Forwarded-Proto"), ",")[0]); xfp != "" {
		scheme = strings.ToLower(xfp)
	} else if r.TLS != nil {
		scheme = "https"
	}
	return context.WithValue(ctx, requestBaseURLContextKey, scheme+"://"+host)
}

func requestBaseURLFromContext(ctx context.Context) string {
	val, _ := ctx.Value(requestBaseURLContextKey).(string)
	return val
}

func pullRequestWebURL(ctx context.Context, owner, repo string, number int) string {
	path := fmt.Sprintf("/r/%s/%s/pulls/%d", url.PathEscape(owner), url.PathEscape(repo), number)
	if base := requestBaseURLFromContext(ctx); base != "" {
		return base + path
	}
	return path
}

// PullRequestWithURL wraps *store.PullRequest for MCP responses so callers always receive
// the canonical web UI URL (`/r/{owner}/{repo}/pulls/{number}`) instead of guessing `/git/...`.
type PullRequestWithURL struct {
	*store.PullRequest
	WebURL string `json:"webUrl"`
	URL    string `json:"url"`
}

func wrapPullRequestWithURL(ctx context.Context, owner, repo string, prObj *store.PullRequest) *PullRequestWithURL {
	if prObj == nil {
		return nil
	}
	webURL := pullRequestWebURL(ctx, owner, repo, prObj.Number)
	return &PullRequestWithURL{
		PullRequest: prObj,
		WebURL:      webURL,
		URL:         webURL,
	}
}

// ToolDefinition describes an MCP tool exposed by `tools/list`.
type ToolDefinition struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
}

// ToolContent represents a single content item in a `tools/call` response.
type ToolContent struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// CallToolResult represents the result payload of an MCP `tools/call` invocation.
type CallToolResult struct {
	Content []ToolContent `json:"content"`
	IsError bool          `json:"isError,omitempty"`
}

// JSONRPCRequest represents an incoming JSON-RPC 2.0 request or notification.
type JSONRPCRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

// JSONRPCResponse represents an outgoing JSON-RPC 2.0 response.
type JSONRPCResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *JSONRPCError   `json:"error,omitempty"`
}

// JSONRPCError represents a standard JSON-RPC 2.0 error object.
type JSONRPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// Server implements the Model Context Protocol (MCP) Streamable HTTP transport (`POST /mcp`)
// backed by our Git storage engine, Cloud Source Repositories importer, and Pull Request service.
// Every request is authenticated with Google Cloud IAP (`*auth.Authenticator`) and enforces
// per-repository RBAC (`auth.CheckRepoAccess`).
type Server struct {
	meta    store.MetadataStore
	syncMgr *store.SyncManager
	prSvc   *pr.Service
	csrSvc  *csr.Service
	auth    *auth.Authenticator
	tools   []ToolDefinition
	// trustedAgents may pass `on_behalf_of` on PR tools (GITS-32); lower-cased emails.
	trustedAgents map[string]bool
}

// NewServer creates a new Streamable HTTP MCP Server exposing all 14 Git, CSR, and PR tools.
func NewServer(
	meta store.MetadataStore,
	syncMgr *store.SyncManager,
	prSvc *pr.Service,
	csrSvc *csr.Service,
	authn *auth.Authenticator,
) *Server {
	s := &Server{
		meta:    meta,
		syncMgr: syncMgr,
		prSvc:   prSvc,
		csrSvc:  csrSvc,
		auth:    authn,
	}
	s.tools = buildToolDefinitions()
	return s
}

// SetTrustedAgentEmails configures the agent service accounts allowed to attribute pull request actions
// (create, comment, review, merge) to a person with the `on_behalf_of` argument (GITS-32).
func (s *Server) SetTrustedAgentEmails(emails []string) {
	s.trustedAgents = make(map[string]bool, len(emails))
	for _, e := range emails {
		if clean := strings.ToLower(strings.TrimSpace(e)); clean != "" {
			s.trustedAgents[clean] = true
		}
	}
}

// ErrOnBehalfOfNotAllowed is returned when a caller that is not a trusted agent passes `on_behalf_of`.
var ErrOnBehalfOfNotAllowed = errors.New("on_behalf_of is only accepted from trusted agent accounts (TRUSTED_AGENT_EMAILS)")

// withOnBehalfOf applies the optional `on_behalf_of` ("Name <email>") argument (GITS-32): only trusted agent
// accounts may use it, and the person must hold requiredRole on the repository too. Authorization keeps using
// the authenticated caller; the person is only used for display attribution. When the person has no profile
// name yet, the agent-provided name is stored so the UI shows it as well.
func (s *Server) withOnBehalfOf(ctx context.Context, callerEmail, repoID, requiredRole string, args map[string]any) (context.Context, error) {
	raw := strArg(args, "on_behalf_of")
	if raw == "" {
		return ctx, nil
	}
	if !s.trustedAgents[strings.ToLower(strings.TrimSpace(callerEmail))] {
		return ctx, ErrOnBehalfOfNotAllowed
	}
	name, email, err := pr.ParsePerson(raw)
	if err != nil {
		return ctx, fmt.Errorf("invalid on_behalf_of: %w", err)
	}
	if strings.EqualFold(email, callerEmail) {
		return ctx, nil
	}
	if _, _, err := auth.CheckRepoAccess(ctx, s.meta, repoID, email, requiredRole); err != nil {
		return ctx, fmt.Errorf("on_behalf_of %s: %w", email, err)
	}
	if name != "" && s.meta != nil {
		if p, perr := s.meta.GetUserProfile(ctx, email); errors.Is(perr, store.ErrNotFound) || (perr == nil && strings.TrimSpace(p.Name) == "") {
			_ = s.meta.SetUserProfile(ctx, &store.UserProfile{Email: email, Name: name})
		}
	}
	return pr.WithAttribution(ctx, pr.Attribution{Name: name, OnBehalfOfEmail: email}), nil
}

// Tools returns the list of 14 registered MCP tool definitions.
func (s *Server) Tools() []ToolDefinition {
	return s.tools
}

// ServeHTTP handles MCP Streamable HTTP requests (`POST /mcp`, `GET /mcp`, `DELETE /mcp`).
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	ctx := withRequestBaseURL(r.Context(), r)
	userEmail := auth.UserFromContext(ctx)
	if userEmail == "" && s.auth != nil {
		var err error
		userEmail, err = s.auth.AuthenticateRequest(r)
		if err != nil {
			w.Header().Set("WWW-Authenticate", `Bearer realm="Google Cloud IAP"`)
			http.Error(w, err.Error(), http.StatusUnauthorized)
			return
		}
		ctx = auth.WithUser(ctx, userEmail)
	}

	switch r.Method {
	case http.MethodDelete:
		w.WriteHeader(http.StatusNoContent)
		return
	case http.MethodGet:
		// Streamable HTTP SSE endpoint or server discovery check
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"name":            "git-cloud-server-mcp",
			"version":         "1.0.0",
			"protocolVersion": "2025-03-26",
			"user":            userEmail,
			"toolsCount":      len(s.tools),
		})
		return
	case http.MethodPost:
		// Handled below
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	body, err := io.ReadAll(io.LimitReader(r.Body, 10*1024*1024))
	if err != nil {
		http.Error(w, "failed to read request body", http.StatusBadRequest)
		return
	}
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 {
		http.Error(w, "empty request body", http.StatusBadRequest)
		return
	}

	// Support both single JSON-RPC object and JSON-RPC batch array.
	if trimmed[0] == '[' {
		var batch []JSONRPCRequest
		if err := json.Unmarshal(trimmed, &batch); err != nil {
			writeJSONRPC(w, r, JSONRPCResponse{
				JSONRPC: "2.0",
				ID:      json.RawMessage("null"),
				Error:   &JSONRPCError{Code: -32700, Message: "Parse error: " + err.Error()},
			})
			return
		}
		var responses []JSONRPCResponse
		for _, req := range batch {
			if resp, hasResp := s.handleJSONRPC(ctx, w, req); hasResp {
				responses = append(responses, resp)
			}
		}
		if len(responses) == 0 {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(responses)
		return
	}

	var req JSONRPCRequest
	if err := json.Unmarshal(trimmed, &req); err != nil {
		writeJSONRPC(w, r, JSONRPCResponse{
			JSONRPC: "2.0",
			ID:      json.RawMessage("null"),
			Error:   &JSONRPCError{Code: -32700, Message: "Parse error: " + err.Error()},
		})
		return
	}

	resp, hasResp := s.handleJSONRPC(ctx, w, req)
	if !hasResp {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	writeJSONRPC(w, r, resp)
}

func writeJSONRPC(w http.ResponseWriter, r *http.Request, resp JSONRPCResponse) {
	accept := r.Header.Get("Accept")
	if strings.Contains(accept, "text/event-stream") && !strings.Contains(accept, "application/json") {
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		data, _ := json.Marshal(resp)
		_, _ = fmt.Fprintf(w, "event: message\ndata: %s\n\n", string(data))
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(resp)
}

func (s *Server) handleJSONRPC(ctx context.Context, w http.ResponseWriter, req JSONRPCRequest) (JSONRPCResponse, bool) {
	// Notifications (such as `notifications/initialized`) have no ID and expect no response body.
	if len(req.ID) == 0 || string(req.ID) == "null" && strings.HasPrefix(req.Method, "notifications/") {
		return JSONRPCResponse{}, false
	}

	switch req.Method {
	case "initialize":
		w.Header().Set("Mcp-Session-Id", "git-cloud-mcp-session")
		return JSONRPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"protocolVersion": "2025-03-26",
				"capabilities": map[string]any{
					"tools": map[string]any{
						"listChanged": false,
					},
				},
				"serverInfo": map[string]any{
					"name":    "git-cloud-server",
					"version": "1.0.0",
				},
			},
		}, true

	case "ping":
		return JSONRPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result:  map[string]any{},
		}, true

	case "tools/list":
		return JSONRPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"tools": s.tools,
			},
		}, true

	case "tools/call":
		var params struct {
			Name      string         `json:"name"`
			Arguments map[string]any `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &params); err != nil {
			return JSONRPCResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Error:   &JSONRPCError{Code: -32602, Message: "Invalid params: " + err.Error()},
			}, true
		}
		res, err := s.CallTool(ctx, params.Name, params.Arguments)
		if err != nil {
			return JSONRPCResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Result: CallToolResult{
					Content: []ToolContent{{Type: "text", Text: fmt.Sprintf("Error: %v", err)}},
					IsError: true,
				},
			}, true
		}
		return JSONRPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result:  res,
		}, true

	default:
		return JSONRPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &JSONRPCError{Code: -32601, Message: fmt.Sprintf("Method not found: %s", req.Method)},
		}, true
	}
}

// CallTool executes one of the 14 registered MCP tools directly under the caller's context.
func (s *Server) CallTool(ctx context.Context, name string, args map[string]any) (CallToolResult, error) {
	userEmail := auth.UserFromContext(ctx)
	if userEmail == "" {
		return CallToolResult{}, auth.ErrUnauthenticated
	}
	if args == nil {
		args = map[string]any{}
	}

	var payload any
	var err error

	switch name {
	case "list_repositories":
		payload, err = s.toolListRepositories(ctx, userEmail, args)
	case "list_branches":
		payload, err = s.toolListBranches(ctx, userEmail, args)
	case "list_files":
		payload, err = s.toolListFiles(ctx, userEmail, args)
	case "read_file":
		payload, err = s.toolReadFile(ctx, userEmail, args)
	case "compare_branches":
		payload, err = s.toolCompareBranches(ctx, userEmail, args)
	case "list_csr_repositories":
		payload, err = s.toolListCSRRepositories(ctx, userEmail, args)
	case "import_csr_repository":
		payload, err = s.toolImportCSRRepository(ctx, userEmail, args)
	case "list_pull_requests":
		payload, err = s.toolListPullRequests(ctx, userEmail, args)
	case "get_pull_request":
		payload, err = s.toolGetPullRequest(ctx, userEmail, args)
	case "get_pull_request_diff":
		payload, err = s.toolGetPullRequestDiff(ctx, userEmail, args)
	case "create_pull_request":
		payload, err = s.toolCreatePullRequest(ctx, userEmail, args)
	case "comment_on_pull_request":
		payload, err = s.toolCommentOnPullRequest(ctx, userEmail, args)
	case "review_pull_request":
		payload, err = s.toolReviewPullRequest(ctx, userEmail, args)
	case "merge_pull_request":
		payload, err = s.toolMergePullRequest(ctx, userEmail, args)
	default:
		return CallToolResult{}, fmt.Errorf("unknown MCP tool %q", name)
	}

	if err != nil {
		return CallToolResult{}, err
	}

	if str, ok := payload.(string); ok {
		return CallToolResult{
			Content: []ToolContent{{Type: "text", Text: str}},
		}, nil
	}

	formatted, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return CallToolResult{}, err
	}
	return CallToolResult{
		Content: []ToolContent{{Type: "text", Text: string(formatted)}},
	}, nil
}

func (s *Server) toolListRepositories(ctx context.Context, userEmail string, args map[string]any) (any, error) {
	visFilter := strings.ToLower(strings.TrimSpace(strArg(args, "visibility")))
	repos, err := s.meta.ListRepositories(ctx, userEmail)
	if err != nil {
		return nil, err
	}
	var out []*store.Repository
	for _, r := range repos {
		if visFilter != "" && !strings.EqualFold(r.Visibility, visFilter) {
			continue
		}
		out = append(out, r)
	}
	return out, nil
}

func (s *Server) toolListBranches(ctx context.Context, userEmail string, args map[string]any) (any, error) {
	repoID, err := repoIDFromArgs(args)
	if err != nil {
		return nil, err
	}
	repo, _, err := auth.CheckRepoAccess(ctx, s.meta, repoID, userEmail, store.RoleRead)
	if err != nil {
		return nil, err
	}
	refs, err := s.meta.GetRefs(ctx, repoID)
	if err != nil {
		return nil, err
	}
	defNorm := store.SelectDefaultBranch(repo.DefaultBranch, refs)
	var refNames []string
	for refName := range refs {
		if strings.HasPrefix(refName, "refs/heads/") {
			refNames = append(refNames, refName)
		}
	}
	sort.Slice(refNames, func(i, j int) bool {
		iDef := refNames[i] == defNorm
		jDef := refNames[j] == defNorm
		if iDef != jDef {
			return iDef
		}
		return refNames[i] < refNames[j]
	})
	protections, _ := s.meta.ListBranchProtections(ctx, repoID)
	var branches []map[string]any
	for _, refName := range refNames {
		branches = append(branches, map[string]any{
			"name":        store.ShortBranchName(refName),
			"refName":     refName,
			"sha":         refs[refName],
			"isDefault":   refName == defNorm,
			"isProtected": governance.IsBranchProtected(protections, refName),
		})
	}
	return branches, nil
}

func (s *Server) toolListFiles(ctx context.Context, userEmail string, args map[string]any) (any, error) {
	repoID, err := repoIDFromArgs(args)
	if err != nil {
		return nil, err
	}
	repo, _, err := auth.CheckRepoAccess(ctx, s.meta, repoID, userEmail, store.RoleRead)
	if err != nil {
		return nil, err
	}
	ref := strArg(args, "ref")
	if ref == "" {
		ref = repo.DefaultBranch
	}
	if err := gitserver.ValidateGitRef(ref); err != nil {
		return nil, err
	}
	cleanPath, err := gitserver.CleanAndValidateGitPath(strArg(args, "path"), true)
	if err != nil {
		return nil, err
	}

	repoDir, _, release, err := s.syncMgr.HydrateRepo(ctx, repoID)
	if err != nil {
		return nil, err
	}
	defer release()

	return gitserver.ListTree(ctx, repoDir, ref, cleanPath)
}

func (s *Server) toolReadFile(ctx context.Context, userEmail string, args map[string]any) (any, error) {
	repoID, err := repoIDFromArgs(args)
	if err != nil {
		return nil, err
	}
	repo, _, err := auth.CheckRepoAccess(ctx, s.meta, repoID, userEmail, store.RoleRead)
	if err != nil {
		return nil, err
	}
	ref := strArg(args, "ref")
	if ref == "" {
		ref = repo.DefaultBranch
	}
	if err := gitserver.ValidateGitRef(ref); err != nil {
		return nil, err
	}
	filePath := strArg(args, "path")
	if strings.Trim(filePath, "/") == "" {
		return nil, fmt.Errorf("path is required")
	}
	cleanPath, err := gitserver.CleanAndValidateGitPath(filePath, false)
	if err != nil {
		return nil, err
	}

	repoDir, _, release, err := s.syncMgr.HydrateRepo(ctx, repoID)
	if err != nil {
		return nil, err
	}
	defer release()

	data, err := gitserver.ReadBlob(ctx, repoDir, ref, cleanPath)
	if err != nil {
		return nil, err
	}
	return string(data), nil
}

func (s *Server) toolCompareBranches(ctx context.Context, userEmail string, args map[string]any) (any, error) {
	repoID, err := repoIDFromArgs(args)
	if err != nil {
		return nil, err
	}
	if _, _, err := auth.CheckRepoAccess(ctx, s.meta, repoID, userEmail, store.RoleRead); err != nil {
		return nil, err
	}
	base := strArg(args, "base")
	head := strArg(args, "head")
	if base == "" || head == "" {
		return nil, fmt.Errorf("base and head are required")
	}
	if err := gitserver.ValidateGitRef(base); err != nil {
		return nil, err
	}
	if err := gitserver.ValidateGitRef(head); err != nil {
		return nil, err
	}

	baseRef := store.NormalizeBranchRef(base)
	headRef := store.NormalizeBranchRef(head)
	if err := gitserver.ValidateGitRef(baseRef); err != nil {
		return nil, err
	}
	if err := gitserver.ValidateGitRef(headRef); err != nil {
		return nil, err
	}

	repoDir, _, release, err := s.syncMgr.HydrateRepo(ctx, repoID)
	if err != nil {
		return nil, err
	}
	defer release()

	commits, err := gitserver.CommitLog(ctx, repoDir, baseRef+".."+headRef, 100)
	if err != nil {
		return nil, err
	}
	changedFiles, err := gitserver.DiffNameOnly(ctx, repoDir, baseRef, headRef, true)
	if err != nil {
		return nil, err
	}
	diffText, err := gitserver.DiffUnified(ctx, repoDir, baseRef, headRef, true)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"base":         store.ShortBranchName(baseRef),
		"head":         store.ShortBranchName(headRef),
		"commits":      commits,
		"changedFiles": changedFiles,
		"diff":         diffText,
	}, nil
}

func (s *Server) toolListCSRRepositories(ctx context.Context, userEmail string, args map[string]any) (any, error) {
	if s.csrSvc == nil {
		return nil, fmt.Errorf("CSR integration service is not configured")
	}
	gcpProject := strArg(args, "gcp_project")
	return s.csrSvc.ListProjectRepos(ctx, gcpProject, userEmail)
}

func (s *Server) toolImportCSRRepository(ctx context.Context, userEmail string, args map[string]any) (any, error) {
	if s.csrSvc == nil {
		return nil, fmt.Errorf("CSR integration service is not configured")
	}
	gcpProject := strArg(args, "gcp_project")
	csrRepoName := strArg(args, "csr_repo_name")
	owner := strArg(args, "owner")
	visibility := strArg(args, "visibility")
	enableMirror, _ := boolArg(args, "enable_write_through_mirror")

	return s.csrSvc.ImportRepository(ctx, csr.ImportRequest{
		GCPProject:               gcpProject,
		CSRRepoName:              csrRepoName,
		Owner:                    owner,
		OwnerEmail:               userEmail,
		Visibility:               visibility,
		EnableWriteThroughMirror: enableMirror,
	})
}

func (s *Server) toolListPullRequests(ctx context.Context, userEmail string, args map[string]any) (any, error) {
	owner, repo, repoID, err := ownerRepoAndIDFromArgs(args)
	if err != nil {
		return nil, err
	}
	if _, _, err := auth.CheckRepoAccess(ctx, s.meta, repoID, userEmail, store.RoleRead); err != nil {
		return nil, err
	}
	status := strArg(args, "status")
	prs, err := s.meta.ListPullRequests(ctx, repoID, status)
	if err != nil {
		return nil, err
	}
	s.prSvc.FillPullRequestNames(ctx, prs...)
	out := make([]*PullRequestWithURL, 0, len(prs))
	for _, p := range prs {
		out = append(out, wrapPullRequestWithURL(ctx, owner, repo, p))
	}
	return out, nil
}

func (s *Server) toolGetPullRequest(ctx context.Context, userEmail string, args map[string]any) (any, error) {
	owner, repo, repoID, err := ownerRepoAndIDFromArgs(args)
	if err != nil {
		return nil, err
	}
	if _, _, err := auth.CheckRepoAccess(ctx, s.meta, repoID, userEmail, store.RoleRead); err != nil {
		return nil, err
	}
	number, err := intArg(args, "number")
	if err != nil {
		return nil, err
	}
	details, err := s.prSvc.GetPullRequestDetails(ctx, repoID, number)
	if err != nil {
		return nil, err
	}
	wrappedPR := wrapPullRequestWithURL(ctx, owner, repo, details.PullRequest)
	return map[string]any{
		"webUrl":      wrappedPR.WebURL,
		"pullRequest": wrappedPR,
		"commits":     details.Commits,
		"reviews":     details.Reviews,
		"comments":    details.AllComments,
		"readiness":   details.Readiness,
		"conflicts":   details.Conflicts,
	}, nil
}

func (s *Server) toolGetPullRequestDiff(ctx context.Context, userEmail string, args map[string]any) (any, error) {
	repoID, err := repoIDFromArgs(args)
	if err != nil {
		return nil, err
	}
	if _, _, err := auth.CheckRepoAccess(ctx, s.meta, repoID, userEmail, store.RoleRead); err != nil {
		return nil, err
	}
	number, err := intArg(args, "number")
	if err != nil {
		return nil, err
	}
	details, err := s.prSvc.GetPullRequestDetails(ctx, repoID, number)
	if err != nil {
		return nil, err
	}
	return details.Diff, nil
}

func (s *Server) toolCreatePullRequest(ctx context.Context, userEmail string, args map[string]any) (any, error) {
	owner, repo, repoID, err := ownerRepoAndIDFromArgs(args)
	if err != nil {
		return nil, err
	}
	if _, _, err := auth.CheckRepoAccess(ctx, s.meta, repoID, userEmail, store.RoleWrite); err != nil {
		return nil, err
	}
	ctx, err = s.withOnBehalfOf(ctx, userEmail, repoID, store.RoleWrite, args)
	if err != nil {
		return nil, err
	}
	created, err := s.prSvc.CreatePullRequest(ctx, pr.CreatePRInput{
		RepoID:       repoID,
		AuthorEmail:  userEmail,
		Title:        strArg(args, "title"),
		Description:  strArg(args, "body"),
		SourceBranch: strArg(args, "source_branch"),
		TargetBranch: strArg(args, "target_branch"),
	})
	if err != nil {
		return nil, err
	}
	return wrapPullRequestWithURL(ctx, owner, repo, created), nil
}

func (s *Server) toolCommentOnPullRequest(ctx context.Context, userEmail string, args map[string]any) (any, error) {
	repoID, err := repoIDFromArgs(args)
	if err != nil {
		return nil, err
	}
	if _, _, err := auth.CheckRepoAccess(ctx, s.meta, repoID, userEmail, store.RoleRead); err != nil {
		return nil, err
	}
	ctx, err = s.withOnBehalfOf(ctx, userEmail, repoID, store.RoleRead, args)
	if err != nil {
		return nil, err
	}
	number, err := intArg(args, "number")
	if err != nil {
		return nil, err
	}
	line, _ := intArg(args, "line")
	return s.prSvc.AddComment(
		ctx,
		repoID,
		number,
		userEmail,
		strArg(args, "body"),
		strArg(args, "file_path"),
		line,
		strArg(args, "side"),
	)
}

func (s *Server) toolReviewPullRequest(ctx context.Context, userEmail string, args map[string]any) (any, error) {
	repoID, err := repoIDFromArgs(args)
	if err != nil {
		return nil, err
	}
	state := strArg(args, "state")
	requiredRole := store.RoleWrite
	if strings.EqualFold(strings.TrimSpace(state), store.ReviewCommented) {
		requiredRole = store.RoleRead
	}
	if _, _, err := auth.CheckRepoAccess(ctx, s.meta, repoID, userEmail, requiredRole); err != nil {
		return nil, err
	}
	ctx, err = s.withOnBehalfOf(ctx, userEmail, repoID, requiredRole, args)
	if err != nil {
		return nil, err
	}
	number, err := intArg(args, "number")
	if err != nil {
		return nil, err
	}
	return s.prSvc.SubmitReviewAtHead(
		ctx,
		repoID,
		number,
		userEmail,
		state,
		strArg(args, "body"),
		strArg(args, "head_sha"),
	)
}

func (s *Server) toolMergePullRequest(ctx context.Context, userEmail string, args map[string]any) (any, error) {
	owner, repo, repoID, err := ownerRepoAndIDFromArgs(args)
	if err != nil {
		return nil, err
	}
	if _, _, err := auth.CheckRepoAccess(ctx, s.meta, repoID, userEmail, store.RoleWrite); err != nil {
		return nil, err
	}
	ctx, err = s.withOnBehalfOf(ctx, userEmail, repoID, store.RoleWrite, args)
	if err != nil {
		return nil, err
	}
	number, err := intArg(args, "number")
	if err != nil {
		return nil, err
	}
	var delBranchPtr *bool
	if v, ok := boolArg(args, "delete_source_branch"); ok {
		delBranchPtr = &v
	}
	merged, err := s.prSvc.MergePullRequest(ctx, pr.MergePRInput{
		RepoID:             repoID,
		Number:             number,
		MergerEmail:        userEmail,
		Strategy:           strArg(args, "strategy"),
		DeleteSourceBranch: delBranchPtr,
	})
	if err != nil {
		return nil, err
	}
	return wrapPullRequestWithURL(ctx, owner, repo, merged), nil
}

// onBehalfOfProperty is the optional attribution argument of the PR write tools (GITS-32).
var onBehalfOfProperty = map[string]any{
	"type":        "string",
	"description": `Optional "Name <email>" of the person this agent acts for; the PR, comment, review or merge is shown as that person. Only accepted from trusted agent accounts.`,
}

func ownerRepoAndIDFromArgs(args map[string]any) (string, string, string, error) {
	owner := strArg(args, "owner")
	repo := strings.TrimSuffix(strArg(args, "repo"), ".git")
	if owner == "" || repo == "" {
		return "", "", "", fmt.Errorf("owner and repo are required")
	}
	if err := store.ValidateOwnerAndRepo(owner, repo); err != nil {
		return "", "", "", err
	}
	return owner, repo, store.RepoID(owner, repo), nil
}

func repoIDFromArgs(args map[string]any) (string, error) {
	_, _, repoID, err := ownerRepoAndIDFromArgs(args)
	return repoID, err
}

func strArg(args map[string]any, key string) string {
	v, ok := args[key]
	if !ok || v == nil {
		return ""
	}
	switch val := v.(type) {
	case string:
		return strings.TrimSpace(val)
	default:
		return strings.TrimSpace(fmt.Sprintf("%v", val))
	}
}

func intArg(args map[string]any, key string) (int, error) {
	v, ok := args[key]
	if !ok || v == nil {
		return 0, fmt.Errorf("%s is required", key)
	}
	switch val := v.(type) {
	case float64:
		return int(val), nil
	case int:
		return val, nil
	case int64:
		return int(val), nil
	case string:
		n, err := strconv.Atoi(strings.TrimSpace(val))
		if err != nil {
			return 0, fmt.Errorf("invalid integer for %s: %w", key, err)
		}
		return n, nil
	default:
		return 0, fmt.Errorf("invalid type for %s", key)
	}
}

func boolArg(args map[string]any, key string) (bool, bool) {
	v, ok := args[key]
	if !ok || v == nil {
		return false, false
	}
	switch val := v.(type) {
	case bool:
		return val, true
	case string:
		b, err := strconv.ParseBool(strings.TrimSpace(val))
		if err == nil {
			return b, true
		}
	}
	return false, false
}

func buildToolDefinitions() []ToolDefinition {
	return []ToolDefinition{
		{
			Name:        "list_repositories",
			Description: "List repositories accessible to the authenticated user/agent.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"visibility": map[string]any{"type": "string", "description": "Optional filter: private or internal"},
				},
			},
		},
		{
			Name:        "list_branches",
			Description: "List branches and their current commit SHAs.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"owner", "repo"},
				"properties": map[string]any{
					"owner": map[string]any{"type": "string"},
					"repo":  map[string]any{"type": "string"},
				},
			},
		},
		{
			Name:        "list_files",
			Description: "List files and directories at a given branch/commit and path.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"owner", "repo"},
				"properties": map[string]any{
					"owner": map[string]any{"type": "string"},
					"repo":  map[string]any{"type": "string"},
					"ref":   map[string]any{"type": "string", "description": "Branch name or commit SHA (defaults to default branch)"},
					"path":  map[string]any{"type": "string", "description": "Optional directory path within the repository"},
				},
			},
		},
		{
			Name:        "read_file",
			Description: "Read raw file contents from a branch or commit SHA.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"owner", "repo", "path"},
				"properties": map[string]any{
					"owner": map[string]any{"type": "string"},
					"repo":  map[string]any{"type": "string"},
					"ref":   map[string]any{"type": "string"},
					"path":  map[string]any{"type": "string"},
				},
			},
		},
		{
			Name:        "compare_branches",
			Description: "Return commit list and unified diff between two branches.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"owner", "repo", "base", "head"},
				"properties": map[string]any{
					"owner": map[string]any{"type": "string"},
					"repo":  map[string]any{"type": "string"},
					"base":  map[string]any{"type": "string"},
					"head":  map[string]any{"type": "string"},
				},
			},
		},
		{
			Name:        "list_csr_repositories",
			Description: "Discover existing repositories in GCP Cloud Source Repositories for a project.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"gcp_project"},
				"properties": map[string]any{
					"gcp_project": map[string]any{"type": "string"},
				},
			},
		},
		{
			Name:        "import_csr_repository",
			Description: "Import a CSR repository into GCS + Firestore and optionally enable write-through mirroring.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"gcp_project", "csr_repo_name"},
				"properties": map[string]any{
					"gcp_project":                 map[string]any{"type": "string"},
					"csr_repo_name":               map[string]any{"type": "string"},
					"owner":                       map[string]any{"type": "string"},
					"visibility":                  map[string]any{"type": "string"},
					"enable_write_through_mirror": map[string]any{"type": "boolean"},
				},
			},
		},
		{
			Name:        "list_pull_requests",
			Description: "List open, merged, or closed pull requests.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"owner", "repo"},
				"properties": map[string]any{
					"owner":  map[string]any{"type": "string"},
					"repo":   map[string]any{"type": "string"},
					"status": map[string]any{"type": "string", "description": "Optional filter: open, merged, or closed"},
				},
			},
		},
		{
			Name:        "get_pull_request",
			Description: "Get PR details, approval status, CODEOWNERS status, comments, and conflict check (conflicted files with conflict regions).",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"owner", "repo", "number"},
				"properties": map[string]any{
					"owner":  map[string]any{"type": "string"},
					"repo":   map[string]any{"type": "string"},
					"number": map[string]any{"type": "integer"},
				},
			},
		},
		{
			Name:        "get_pull_request_diff",
			Description: "Get the unified diff and changed file list for a PR.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"owner", "repo", "number"},
				"properties": map[string]any{
					"owner":  map[string]any{"type": "string"},
					"repo":   map[string]any{"type": "string"},
					"number": map[string]any{"type": "integer"},
				},
			},
		},
		{
			Name:        "create_pull_request",
			Description: "Create a new PR between two branches and return the PR details including its webUrl (/r/{owner}/{repo}/pulls/{number}).",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"owner", "repo", "title", "source_branch", "target_branch"},
				"properties": map[string]any{
					"owner":         map[string]any{"type": "string"},
					"repo":          map[string]any{"type": "string"},
					"title":         map[string]any{"type": "string"},
					"body":          map[string]any{"type": "string"},
					"source_branch": map[string]any{"type": "string"},
					"target_branch": map[string]any{"type": "string"},
					"on_behalf_of":  onBehalfOfProperty,
				},
			},
		},
		{
			Name:        "comment_on_pull_request",
			Description: "Post a general PR comment or an inline diff comment on a specific file and line.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"owner", "repo", "number", "body"},
				"properties": map[string]any{
					"owner":        map[string]any{"type": "string"},
					"repo":         map[string]any{"type": "string"},
					"number":       map[string]any{"type": "integer"},
					"body":         map[string]any{"type": "string"},
					"file_path":    map[string]any{"type": "string"},
					"line":         map[string]any{"type": "integer"},
					"side":         map[string]any{"type": "string", "description": "LEFT or RIGHT"},
					"on_behalf_of": onBehalfOfProperty,
				},
			},
		},
		{
			Name:        "review_pull_request",
			Description: "Submit a formal review (APPROVED, CHANGES_REQUESTED, COMMENTED).",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"owner", "repo", "number", "state"},
				"properties": map[string]any{
					"owner":        map[string]any{"type": "string"},
					"repo":         map[string]any{"type": "string"},
					"number":       map[string]any{"type": "integer"},
					"state":        map[string]any{"type": "string", "description": "APPROVED, CHANGES_REQUESTED, or COMMENTED"},
					"body":         map[string]any{"type": "string"},
					"head_sha":     map[string]any{"type": "string", "description": "Optional expected source branch head SHA to prevent approving a concurrently updated PR"},
					"on_behalf_of": onBehalfOfProperty,
				},
			},
		},
		{
			Name:        "merge_pull_request",
			Description: "Merge an approved PR using merge or squash strategy.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"owner", "repo", "number"},
				"properties": map[string]any{
					"owner":                map[string]any{"type": "string"},
					"repo":                 map[string]any{"type": "string"},
					"number":               map[string]any{"type": "integer"},
					"strategy":             map[string]any{"type": "string", "description": "merge or squash"},
					"delete_source_branch": map[string]any{"type": "boolean"},
					"on_behalf_of":         onBehalfOfProperty,
				},
			},
		},
	}
}
