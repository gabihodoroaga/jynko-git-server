package web

import (
	"bytes"
	"context"
	"embed"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"github.com/gabihodoroaga/jinko-git-server/internal/auth"
	"github.com/gabihodoroaga/jinko-git-server/internal/csr"
	"github.com/gabihodoroaga/jinko-git-server/internal/gitserver"
	"github.com/gabihodoroaga/jinko-git-server/internal/governance"
	"github.com/gabihodoroaga/jinko-git-server/internal/pr"
	"github.com/gabihodoroaga/jinko-git-server/internal/store"
)

//go:embed templates/*.html
var templateFS embed.FS

// BlobLine holds a single line of a file blob for line-numbered display.
type BlobLine struct {
	Number int
	Text   string
}

// Handler serves the Server-Rendered Go `html/template` + HTMX + Tailwind CSS Web UI.
type Handler struct {
	meta      store.MetadataStore
	syncMgr   *store.SyncManager
	prSvc     *pr.Service
	csrSvc    *csr.Service
	govEngine *governance.Engine
	authn     *auth.Authenticator
	tmpl      *template.Template
	mux       *http.ServeMux
}

// NewHandler creates and initializes the Web UI HTTP handler with all embedded HTML templates.
func NewHandler(
	meta store.MetadataStore,
	syncMgr *store.SyncManager,
	prSvc *pr.Service,
	csrSvc *csr.Service,
	govEngine *governance.Engine,
	authn *auth.Authenticator,
) (*Handler, error) {
	funcMap := template.FuncMap{
		"shortRef": store.ShortBranchName,
		"sliceSHA": func(sha string) string {
			if len(sha) > 8 {
				return sha[:8]
			}
			return sha
		},
	}

	tmpl, err := template.New("").Funcs(funcMap).ParseFS(templateFS, "templates/*.html")
	if err != nil {
		return nil, fmt.Errorf("parse embedded web templates: %w", err)
	}

	h := &Handler{
		meta:      meta,
		syncMgr:   syncMgr,
		prSvc:     prSvc,
		csrSvc:    csrSvc,
		govEngine: govEngine,
		authn:     authn,
		tmpl:      tmpl,
		mux:       http.NewServeMux(),
	}
	h.registerRoutes()
	return h, nil
}

// ServeHTTP authenticates the request via Google Cloud IAP (if not already in context) and routes to the Web UI.
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	userEmail := auth.UserFromContext(r.Context())
	if userEmail == "" && h.authn != nil {
		var err error
		userEmail, err = h.authn.AuthenticateRequest(r)
		if err != nil {
			w.Header().Set("WWW-Authenticate", `Bearer realm="Google Cloud IAP"`)
			http.Error(w, err.Error(), http.StatusUnauthorized)
			return
		}
		r = r.WithContext(auth.WithUser(r.Context(), userEmail))
	}
	h.mux.ServeHTTP(w, r)
}

func (h *Handler) registerRoutes() {
	h.mux.HandleFunc("GET /{$}", h.handleDashboard)
	h.mux.HandleFunc("POST /repos/new", h.handleCreateRepo)
	h.mux.HandleFunc("GET /repos/import/csr", h.handleCSRImportPage)
	h.mux.HandleFunc("POST /repos/import/csr", h.handleCSRImportSubmit)

	// Code browser
	h.mux.HandleFunc("GET /repos/{owner}/{repo}", h.handleRepoRoot)
	h.mux.HandleFunc("GET /repos/{owner}/{repo}/tree/{rest...}", h.handleRepoTree)
	h.mux.HandleFunc("GET /repos/{owner}/{repo}/blob/{rest...}", h.handleRepoBlob)

	// Branch compare
	h.mux.HandleFunc("GET /repos/{owner}/{repo}/compare", h.handleCompare)

	// Pull requests
	h.mux.HandleFunc("GET /repos/{owner}/{repo}/pulls", h.handlePullsList)
	h.mux.HandleFunc("POST /repos/{owner}/{repo}/pulls", h.handleCreatePull)
	h.mux.HandleFunc("GET /repos/{owner}/{repo}/pulls/{number}", h.handlePullView)
	h.mux.HandleFunc("POST /repos/{owner}/{repo}/pulls/{number}/comments", h.handlePullComment)
	h.mux.HandleFunc("POST /repos/{owner}/{repo}/pulls/{number}/reviews", h.handlePullReview)
	h.mux.HandleFunc("POST /repos/{owner}/{repo}/pulls/{number}/merge", h.handlePullMerge)
	h.mux.HandleFunc("POST /repos/{owner}/{repo}/pulls/{number}/close", h.handlePullClose)

	// Repository Settings
	h.mux.HandleFunc("GET /repos/{owner}/{repo}/settings", h.handleSettingsPage)
	h.mux.HandleFunc("POST /repos/{owner}/{repo}/settings/general", h.handleSettingsGeneral)
	h.mux.HandleFunc("POST /repos/{owner}/{repo}/settings/collaborators", h.handleSettingsCollaborators)
	h.mux.HandleFunc("POST /repos/{owner}/{repo}/settings/protections", h.handleSettingsProtections)
	h.mux.HandleFunc("POST /repos/{owner}/{repo}/settings/hooks", h.handleSettingsHooks)
	h.mux.HandleFunc("POST /repos/{owner}/{repo}/settings/webhooks", h.handleSettingsWebhooks)
	h.mux.HandleFunc("POST /repos/{owner}/{repo}/settings/csr", h.handleSettingsCSR)
	h.mux.HandleFunc("POST /repos/{owner}/{repo}/settings/csr-sync", h.handleSettingsCSRSync)
}

func (h *Handler) handleDashboard(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	userEmail := auth.UserFromContext(ctx)
	repos, err := h.meta.ListRepositories(ctx, userEmail)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	defaultOwner := userEmail
	if at := strings.IndexByte(userEmail, '@'); at > 0 {
		defaultOwner = userEmail[:at]
	}

	h.render(w, "dashboard.html", map[string]any{
		"Title":        "Dashboard",
		"CurrentUser":  userEmail,
		"Repositories": repos,
		"DefaultOwner": defaultOwner,
		"Flash":        r.URL.Query().Get("flash"),
		"Error":        r.URL.Query().Get("error"),
	})
}

func (h *Handler) handleCreateRepo(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	userEmail := auth.UserFromContext(ctx)
	if err := r.ParseForm(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	owner := strings.TrimSpace(r.FormValue("owner"))
	name := strings.TrimSpace(r.FormValue("name"))
	desc := strings.TrimSpace(r.FormValue("description"))
	vis := strings.TrimSpace(r.FormValue("visibility"))
	if vis == "" {
		vis = store.VisibilityPrivate
	}

	repo := &store.Repository{
		ID:                     store.RepoID(owner, name),
		Owner:                  owner,
		Name:                   name,
		OwnerEmail:             userEmail,
		Description:            desc,
		Visibility:             vis,
		DefaultBranch:          "refs/heads/main",
		AllowMergeCommit:       true,
		AllowSquashMerge:       true,
		DefaultMergeStrategy:   store.MergeStrategyMerge,
		AutoDeleteSourceBranch: true,
	}
	if err := h.meta.CreateRepository(ctx, repo); err != nil {
		http.Redirect(w, r, "/?error="+url.QueryEscape(err.Error()), http.StatusSeeOther)
		return
	}

	http.Redirect(w, r, fmt.Sprintf("/repos/%s/%s?flash=%s", repo.Owner, repo.Name, url.QueryEscape("Repository created")), http.StatusSeeOther)
}

func (h *Handler) handleCSRImportPage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	userEmail := auth.UserFromContext(ctx)
	project := strings.TrimSpace(r.URL.Query().Get("project"))

	var csrRepos []csr.CSRRepoInfo
	var errMsg string
	if project != "" && h.csrSvc != nil {
		var err error
		csrRepos, err = h.csrSvc.ListProjectRepos(ctx, project)
		if err != nil {
			errMsg = err.Error()
		}
	}
	if qErr := r.URL.Query().Get("error"); qErr != "" {
		errMsg = qErr
	}

	h.render(w, "csr_import.html", map[string]any{
		"Title":       "CSR Migration & Write-Through Mirror",
		"CurrentUser": userEmail,
		"GCPProject":  project,
		"CSRRepos":    csrRepos,
		"Flash":       r.URL.Query().Get("flash"),
		"Error":       errMsg,
	})
}

func (h *Handler) handleCSRImportSubmit(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	userEmail := auth.UserFromContext(ctx)
	if h.csrSvc == nil {
		http.Error(w, "CSR service is not configured", http.StatusServiceUnavailable)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	project := strings.TrimSpace(r.FormValue("gcp_project"))
	csrName := strings.TrimSpace(r.FormValue("csr_repo_name"))
	owner := strings.TrimSpace(r.FormValue("owner"))
	vis := strings.TrimSpace(r.FormValue("visibility"))
	enableMirror := r.FormValue("enable_write_through_mirror") == "true"

	imported, err := h.csrSvc.ImportRepository(ctx, csr.ImportRequest{
		GCPProject:               project,
		CSRRepoName:              csrName,
		Owner:                    owner,
		OwnerEmail:               userEmail,
		Visibility:               vis,
		EnableWriteThroughMirror: enableMirror,
	})
	if err != nil {
		http.Redirect(w, r, "/repos/import/csr?project="+url.QueryEscape(project)+"&error="+url.QueryEscape(err.Error()), http.StatusSeeOther)
		return
	}

	http.Redirect(w, r, fmt.Sprintf("/repos/%s/%s?flash=%s", imported.Owner, imported.Name, url.QueryEscape("Imported from Cloud Source Repositories")), http.StatusSeeOther)
}

func (h *Handler) handleRepoRoot(w http.ResponseWriter, r *http.Request) {
	ref := strings.TrimSpace(r.URL.Query().Get("ref"))
	h.serveRepoTree(w, r, ref, "", false)
}

func (h *Handler) handleRepoTree(w http.ResponseWriter, r *http.Request) {
	rest := r.PathValue("rest")
	h.serveRepoTree(w, r, "", rest, true)
}

func (h *Handler) serveRepoTree(w http.ResponseWriter, r *http.Request, ref, rawRest string, resolveFromRest bool) {
	ctx := r.Context()
	userEmail := auth.UserFromContext(ctx)
	owner := r.PathValue("owner")
	repoName := r.PathValue("repo")
	repoID := store.RepoID(owner, repoName)

	repo, _, err := auth.CheckRepoAccess(ctx, h.meta, repoID, userEmail, store.RoleRead)
	if err != nil {
		h.writeAccessError(w, err)
		return
	}

	repoDir, _, release, err := h.syncMgr.HydrateRepo(ctx, repoID)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	defer release()

	branches := h.listShortBranches(ctx, repoID, repo.DefaultBranch)
	treePath := rawRest
	if resolveFromRest {
		ref, treePath = resolveRefAndPath(branches, rawRest)
	}
	if ref == "" {
		ref = store.ShortBranchName(repo.DefaultBranch)
	}
	fullRef := store.NormalizeBranchRef(ref)

	entries, _ := gitserver.ListTree(ctx, repoDir, fullRef, treePath)
	var latestCommit *gitserver.CommitInfo
	if commits, err := gitserver.CommitLog(ctx, repoDir, fullRef, 1); err == nil && len(commits) > 0 {
		latestCommit = &commits[0]
	}

	var readmeText string
	if treePath == "" {
		for _, candidate := range []string{"README.md", "readme.md", "README.txt", "README"} {
			if raw, err := gitserver.ReadBlob(ctx, repoDir, fullRef, candidate); err == nil && len(raw) > 0 {
				readmeText = string(raw)
				break
			}
		}
	}

	h.render(w, "repo_tree.html", map[string]any{
		"Title":         repo.Owner + "/" + repo.Name,
		"CurrentUser":   userEmail,
		"Repository":    repo,
		"ActiveTab":     "code",
		"Branches":      branches,
		"CurrentBranch": ref,
		"TreePath":      treePath,
		"Entries":       entries,
		"LatestCommit":  latestCommit,
		"ReadmeContent": readmeText,
		"Flash":         r.URL.Query().Get("flash"),
		"Error":         r.URL.Query().Get("error"),
	})
}

func (h *Handler) handleRepoBlob(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	userEmail := auth.UserFromContext(ctx)
	owner := r.PathValue("owner")
	repoName := r.PathValue("repo")
	rawRest := r.PathValue("rest")
	repoID := store.RepoID(owner, repoName)

	repo, _, err := auth.CheckRepoAccess(ctx, h.meta, repoID, userEmail, store.RoleRead)
	if err != nil {
		h.writeAccessError(w, err)
		return
	}

	repoDir, _, release, err := h.syncMgr.HydrateRepo(ctx, repoID)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	defer release()

	branches := h.listShortBranches(ctx, repoID, repo.DefaultBranch)
	ref, blobPath := resolveRefAndPath(branches, rawRest)

	fullRef := store.NormalizeBranchRef(ref)
	raw, err := gitserver.ReadBlob(ctx, repoDir, fullRef, blobPath)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}

	rawLines := strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
	lines := make([]BlobLine, 0, len(rawLines))
	for i, l := range rawLines {
		lines = append(lines, BlobLine{Number: i + 1, Text: l})
	}

	h.render(w, "repo_blob.html", map[string]any{
		"Title":         blobPath + " · " + repo.Owner + "/" + repo.Name,
		"CurrentUser":   userEmail,
		"Repository":    repo,
		"ActiveTab":     "code",
		"CurrentBranch": ref,
		"BlobPath":      blobPath,
		"BlobLines":     lines,
	})
}

func (h *Handler) handleCompare(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	userEmail := auth.UserFromContext(ctx)
	owner := r.PathValue("owner")
	repoName := r.PathValue("repo")
	repoID := store.RepoID(owner, repoName)

	repo, _, err := auth.CheckRepoAccess(ctx, h.meta, repoID, userEmail, store.RoleRead)
	if err != nil {
		h.writeAccessError(w, err)
		return
	}

	branches := h.listShortBranches(ctx, repoID, repo.DefaultBranch)
	baseBranch := strings.TrimSpace(r.URL.Query().Get("base"))
	if baseBranch == "" {
		baseBranch = store.ShortBranchName(repo.DefaultBranch)
	}
	headBranch := strings.TrimSpace(r.URL.Query().Get("head"))
	if headBranch == "" {
		headBranch = baseBranch
		for _, b := range branches {
			if b != baseBranch {
				headBranch = b
				break
			}
		}
	}

	var commits []gitserver.CommitInfo
	var parsedDiff *pr.DiffResult
	if baseBranch != headBranch {
		repoDir, _, release, err := h.syncMgr.HydrateRepo(ctx, repoID)
		if err == nil {
			baseRef := store.NormalizeBranchRef(baseBranch)
			headRef := store.NormalizeBranchRef(headBranch)
			commits, _ = gitserver.CommitLog(ctx, repoDir, baseRef+".."+headRef, 100)
			rawDiff, _ := gitserver.DiffUnified(ctx, repoDir, baseRef, headRef, true)
			parsedDiff = pr.ParseUnifiedDiff(rawDiff)
			release()
		}
	}

	h.render(w, "compare.html", map[string]any{
		"Title":       "Compare · " + repo.Owner + "/" + repo.Name,
		"CurrentUser": userEmail,
		"Repository":  repo,
		"ActiveTab":   "compare",
		"Branches":    branches,
		"BaseBranch":  baseBranch,
		"HeadBranch":  headBranch,
		"Commits":     commits,
		"Diff":        parsedDiff,
	})
}

func (h *Handler) handlePullsList(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	userEmail := auth.UserFromContext(ctx)
	owner := r.PathValue("owner")
	repoName := r.PathValue("repo")
	repoID := store.RepoID(owner, repoName)

	repo, _, err := auth.CheckRepoAccess(ctx, h.meta, repoID, userEmail, store.RoleRead)
	if err != nil {
		h.writeAccessError(w, err)
		return
	}

	statusFilter := strings.TrimSpace(r.URL.Query().Get("status"))
	if statusFilter == "" {
		statusFilter = store.PRStatusOpen
	}
	prs, err := h.meta.ListPullRequests(ctx, repoID, statusFilter)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	h.render(w, "pulls_list.html", map[string]any{
		"Title":        "Pull Requests · " + repo.Owner + "/" + repo.Name,
		"CurrentUser":  userEmail,
		"Repository":   repo,
		"ActiveTab":    "pulls",
		"StatusFilter": statusFilter,
		"PullRequests": prs,
		"Flash":        r.URL.Query().Get("flash"),
		"Error":        r.URL.Query().Get("error"),
	})
}

func (h *Handler) handleCreatePull(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	userEmail := auth.UserFromContext(ctx)
	owner := r.PathValue("owner")
	repoName := r.PathValue("repo")
	repoID := store.RepoID(owner, repoName)

	if _, _, err := auth.CheckRepoAccess(ctx, h.meta, repoID, userEmail, store.RoleWrite); err != nil {
		h.writeAccessError(w, err)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	created, err := h.prSvc.CreatePullRequest(ctx, pr.CreatePRInput{
		RepoID:       repoID,
		AuthorEmail:  userEmail,
		Title:        r.FormValue("title"),
		Description:  r.FormValue("description"),
		SourceBranch: r.FormValue("source_branch"),
		TargetBranch: r.FormValue("target_branch"),
	})
	if err != nil {
		http.Redirect(w, r, fmt.Sprintf("/repos/%s/%s/pulls?error=%s", owner, repoName, url.QueryEscape(err.Error())), http.StatusSeeOther)
		return
	}

	http.Redirect(w, r, fmt.Sprintf("/repos/%s/%s/pulls/%d?flash=%s", owner, repoName, created.Number, url.QueryEscape("Pull Request opened")), http.StatusSeeOther)
}

func (h *Handler) handlePullView(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	userEmail := auth.UserFromContext(ctx)
	owner := r.PathValue("owner")
	repoName := r.PathValue("repo")
	repoID := store.RepoID(owner, repoName)
	number, err := strconv.Atoi(r.PathValue("number"))
	if err != nil {
		http.Error(w, "invalid pull request number", http.StatusBadRequest)
		return
	}

	repo, _, err := auth.CheckRepoAccess(ctx, h.meta, repoID, userEmail, store.RoleRead)
	if err != nil {
		h.writeAccessError(w, err)
		return
	}

	details, err := h.prSvc.GetPullRequestDetails(ctx, repoID, number)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}

	h.render(w, "pull_view.html", map[string]any{
		"Title":       fmt.Sprintf("PR #%d · %s/%s", number, owner, repoName),
		"CurrentUser": userEmail,
		"Repository":  repo,
		"ActiveTab":   "pulls",
		"Details":     details,
		"Flash":       r.URL.Query().Get("flash"),
		"Error":       r.URL.Query().Get("error"),
	})
}

func (h *Handler) handlePullComment(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	userEmail := auth.UserFromContext(ctx)
	owner := r.PathValue("owner")
	repoName := r.PathValue("repo")
	repoID := store.RepoID(owner, repoName)
	number, _ := strconv.Atoi(r.PathValue("number"))

	if _, _, err := auth.CheckRepoAccess(ctx, h.meta, repoID, userEmail, store.RoleRead); err != nil {
		h.writeAccessError(w, err)
		return
	}
	_ = r.ParseForm()
	line, _ := strconv.Atoi(r.FormValue("line"))
	_, err := h.prSvc.AddComment(
		ctx,
		repoID,
		number,
		userEmail,
		r.FormValue("body"),
		r.FormValue("file_path"),
		line,
		r.FormValue("side"),
	)
	if err != nil {
		http.Redirect(w, r, fmt.Sprintf("/repos/%s/%s/pulls/%d?error=%s", owner, repoName, number, url.QueryEscape(err.Error())), http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/repos/%s/%s/pulls/%d?flash=%s", owner, repoName, number, url.QueryEscape("Comment added")), http.StatusSeeOther)
}

func (h *Handler) handlePullReview(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	userEmail := auth.UserFromContext(ctx)
	owner := r.PathValue("owner")
	repoName := r.PathValue("repo")
	repoID := store.RepoID(owner, repoName)
	number, _ := strconv.Atoi(r.PathValue("number"))

	if _, _, err := auth.CheckRepoAccess(ctx, h.meta, repoID, userEmail, store.RoleRead); err != nil {
		h.writeAccessError(w, err)
		return
	}
	_ = r.ParseForm()
	_, err := h.prSvc.SubmitReview(ctx, repoID, number, userEmail, r.FormValue("state"), r.FormValue("body"))
	if err != nil {
		http.Redirect(w, r, fmt.Sprintf("/repos/%s/%s/pulls/%d?error=%s", owner, repoName, number, url.QueryEscape(err.Error())), http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/repos/%s/%s/pulls/%d?flash=%s", owner, repoName, number, url.QueryEscape("Review submitted")), http.StatusSeeOther)
}

func (h *Handler) handlePullMerge(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	userEmail := auth.UserFromContext(ctx)
	owner := r.PathValue("owner")
	repoName := r.PathValue("repo")
	repoID := store.RepoID(owner, repoName)
	number, _ := strconv.Atoi(r.PathValue("number"))

	if _, _, err := auth.CheckRepoAccess(ctx, h.meta, repoID, userEmail, store.RoleWrite); err != nil {
		h.writeAccessError(w, err)
		return
	}
	_ = r.ParseForm()
	delBranch := r.FormValue("delete_source_branch") == "true"
	_, err := h.prSvc.MergePullRequest(ctx, pr.MergePRInput{
		RepoID:             repoID,
		Number:             number,
		MergerEmail:        userEmail,
		Strategy:           r.FormValue("strategy"),
		DeleteSourceBranch: &delBranch,
	})
	if err != nil {
		http.Redirect(w, r, fmt.Sprintf("/repos/%s/%s/pulls/%d?error=%s", owner, repoName, number, url.QueryEscape(err.Error())), http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/repos/%s/%s/pulls/%d?flash=%s", owner, repoName, number, url.QueryEscape("Pull Request merged!")), http.StatusSeeOther)
}

func (h *Handler) handlePullClose(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	userEmail := auth.UserFromContext(ctx)
	owner := r.PathValue("owner")
	repoName := r.PathValue("repo")
	repoID := store.RepoID(owner, repoName)
	number, _ := strconv.Atoi(r.PathValue("number"))

	if _, _, err := auth.CheckRepoAccess(ctx, h.meta, repoID, userEmail, store.RoleWrite); err != nil {
		h.writeAccessError(w, err)
		return
	}
	if _, err := h.prSvc.ClosePullRequest(ctx, repoID, number, userEmail); err != nil {
		http.Redirect(w, r, fmt.Sprintf("/repos/%s/%s/pulls/%d?error=%s", owner, repoName, number, url.QueryEscape(err.Error())), http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/repos/%s/%s/pulls/%d?flash=%s", owner, repoName, number, url.QueryEscape("Pull Request closed")), http.StatusSeeOther)
}

func (h *Handler) handleSettingsPage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	userEmail := auth.UserFromContext(ctx)
	owner := r.PathValue("owner")
	repoName := r.PathValue("repo")
	repoID := store.RepoID(owner, repoName)

	repo, _, err := auth.CheckRepoAccess(ctx, h.meta, repoID, userEmail, store.RoleAdmin)
	if err != nil {
		h.writeAccessError(w, err)
		return
	}

	collabs, _ := h.meta.ListCollaborators(ctx, repoID)
	protections, _ := h.meta.ListBranchProtections(ctx, repoID)
	hooksCfg, _ := h.meta.GetHooksConfig(ctx, repoID)
	if hooksCfg == nil {
		hooksCfg = &store.HooksConfig{}
	}
	webhooks, _ := h.meta.ListWebhooks(ctx, repoID)

	h.render(w, "settings.html", map[string]any{
		"Title":             "Settings · " + owner + "/" + repoName,
		"CurrentUser":       userEmail,
		"Repository":        repo,
		"ActiveTab":         "settings",
		"Collaborators":     collabs,
		"BranchProtections": protections,
		"HooksConfig":       hooksCfg,
		"Webhooks":          webhooks,
		"Flash":             r.URL.Query().Get("flash"),
		"Error":             r.URL.Query().Get("error"),
	})
}

func (h *Handler) handleSettingsGeneral(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	userEmail := auth.UserFromContext(ctx)
	owner := r.PathValue("owner")
	repoName := r.PathValue("repo")
	repoID := store.RepoID(owner, repoName)

	repo, _, err := auth.CheckRepoAccess(ctx, h.meta, repoID, userEmail, store.RoleAdmin)
	if err != nil {
		h.writeAccessError(w, err)
		return
	}
	_ = r.ParseForm()
	repo.Description = strings.TrimSpace(r.FormValue("description"))
	repo.Visibility = strings.TrimSpace(r.FormValue("visibility"))
	repo.DefaultMergeStrategy = strings.TrimSpace(r.FormValue("default_merge_strategy"))
	repo.AllowMergeCommit = r.FormValue("allow_merge_commit") == "true"
	repo.AllowSquashMerge = r.FormValue("allow_squash_merge") == "true"
	repo.AutoDeleteSourceBranch = r.FormValue("auto_delete_source_branch") == "true"

	if err := h.meta.UpdateRepository(ctx, repo); err != nil {
		http.Redirect(w, r, fmt.Sprintf("/repos/%s/%s/settings?error=%s", owner, repoName, url.QueryEscape(err.Error())), http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/repos/%s/%s/settings?flash=%s", owner, repoName, url.QueryEscape("General settings saved")), http.StatusSeeOther)
}

func (h *Handler) handleSettingsCollaborators(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	userEmail := auth.UserFromContext(ctx)
	owner := r.PathValue("owner")
	repoName := r.PathValue("repo")
	repoID := store.RepoID(owner, repoName)

	if _, _, err := auth.CheckRepoAccess(ctx, h.meta, repoID, userEmail, store.RoleAdmin); err != nil {
		h.writeAccessError(w, err)
		return
	}
	_ = r.ParseForm()
	email := strings.ToLower(strings.TrimSpace(r.FormValue("email")))
	if r.FormValue("action") == "remove" {
		_ = h.meta.RemoveCollaborator(ctx, repoID, email)
	} else {
		_ = h.meta.SetCollaborator(ctx, repoID, &store.Collaborator{
			Email: email,
			Role:  strings.TrimSpace(r.FormValue("role")),
		})
	}
	http.Redirect(w, r, fmt.Sprintf("/repos/%s/%s/settings?flash=%s", owner, repoName, url.QueryEscape("Collaborators updated")), http.StatusSeeOther)
}

func (h *Handler) handleSettingsProtections(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	userEmail := auth.UserFromContext(ctx)
	owner := r.PathValue("owner")
	repoName := r.PathValue("repo")
	repoID := store.RepoID(owner, repoName)

	if _, _, err := auth.CheckRepoAccess(ctx, h.meta, repoID, userEmail, store.RoleAdmin); err != nil {
		h.writeAccessError(w, err)
		return
	}
	_ = r.ParseForm()
	if r.FormValue("action") == "delete" {
		_ = h.meta.DeleteBranchProtection(ctx, repoID, r.FormValue("id"))
	} else {
		approvals, _ := strconv.Atoi(r.FormValue("required_approvals"))
		pattern := strings.TrimSpace(r.FormValue("pattern"))
		_ = h.meta.UpsertBranchProtection(ctx, repoID, &store.BranchProtection{
			ID:                  strings.ReplaceAll(pattern, "/", "__"),
			Pattern:             pattern,
			BlockDirectPush:     r.FormValue("block_direct_push") == "true",
			BlockForcePush:      r.FormValue("block_force_push") == "true",
			BlockDeletion:       r.FormValue("block_deletion") == "true",
			RequiredApprovals:   approvals,
			RequireCodeOwners:   r.FormValue("require_code_owners") == "true",
			DismissStaleReviews: r.FormValue("dismiss_stale_reviews") == "true",
		})
	}
	http.Redirect(w, r, fmt.Sprintf("/repos/%s/%s/settings?flash=%s", owner, repoName, url.QueryEscape("Branch protections updated")), http.StatusSeeOther)
}

func (h *Handler) handleSettingsHooks(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	userEmail := auth.UserFromContext(ctx)
	owner := r.PathValue("owner")
	repoName := r.PathValue("repo")
	repoID := store.RepoID(owner, repoName)

	if _, _, err := auth.CheckRepoAccess(ctx, h.meta, repoID, userEmail, store.RoleAdmin); err != nil {
		h.writeAccessError(w, err)
		return
	}
	_ = r.ParseForm()
	maxBlob, _ := strconv.ParseInt(r.FormValue("max_file_size_bytes"), 10, 64)
	_ = h.meta.SaveHooksConfig(ctx, repoID, &store.HooksConfig{
		BranchNameRegex:      strings.TrimSpace(r.FormValue("branch_name_regex")),
		CommitMsgRegex:       strings.TrimSpace(r.FormValue("commit_msg_regex")),
		MaxFileSizeBytes:     maxBlob,
		EnableSecretScan:     r.FormValue("enable_secret_scan") == "true",
		SyncPreReceiveURL:    strings.TrimSpace(r.FormValue("sync_pre_receive_url")),
		SyncPreReceiveSecret: strings.TrimSpace(r.FormValue("sync_pre_receive_secret")),
	})
	http.Redirect(w, r, fmt.Sprintf("/repos/%s/%s/settings?flash=%s", owner, repoName, url.QueryEscape("Pre-receive hooks saved")), http.StatusSeeOther)
}

func (h *Handler) handleSettingsWebhooks(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	userEmail := auth.UserFromContext(ctx)
	owner := r.PathValue("owner")
	repoName := r.PathValue("repo")
	repoID := store.RepoID(owner, repoName)

	if _, _, err := auth.CheckRepoAccess(ctx, h.meta, repoID, userEmail, store.RoleAdmin); err != nil {
		h.writeAccessError(w, err)
		return
	}
	_ = r.ParseForm()
	if r.FormValue("action") == "delete" {
		_ = h.meta.DeleteWebhook(ctx, repoID, r.FormValue("id"))
	} else {
		_ = h.meta.CreateWebhook(ctx, repoID, &store.Webhook{
			TargetURL: strings.TrimSpace(r.FormValue("target_url")),
			Secret:    strings.TrimSpace(r.FormValue("secret")),
			Events:    []string{"*"},
			Active:    true,
		})
	}
	http.Redirect(w, r, fmt.Sprintf("/repos/%s/%s/settings?flash=%s", owner, repoName, url.QueryEscape("Webhooks updated")), http.StatusSeeOther)
}

func (h *Handler) handleSettingsCSR(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	userEmail := auth.UserFromContext(ctx)
	owner := r.PathValue("owner")
	repoName := r.PathValue("repo")
	repoID := store.RepoID(owner, repoName)

	if _, _, err := auth.CheckRepoAccess(ctx, h.meta, repoID, userEmail, store.RoleAdmin); err != nil {
		h.writeAccessError(w, err)
		return
	}
	_ = r.ParseForm()
	if h.csrSvc != nil {
		_, err := h.csrSvc.ConfigureMirror(
			ctx,
			repoID,
			r.FormValue("csr_project"),
			r.FormValue("csr_repo_name"),
			r.FormValue("csr_write_through_mirror") == "true",
		)
		if err != nil {
			http.Redirect(w, r, fmt.Sprintf("/repos/%s/%s/settings?error=%s", owner, repoName, url.QueryEscape(err.Error())), http.StatusSeeOther)
			return
		}
	}
	http.Redirect(w, r, fmt.Sprintf("/repos/%s/%s/settings?flash=%s", owner, repoName, url.QueryEscape("CSR mirror settings saved")), http.StatusSeeOther)
}

func (h *Handler) handleSettingsCSRSync(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	userEmail := auth.UserFromContext(ctx)
	owner := r.PathValue("owner")
	repoName := r.PathValue("repo")
	repoID := store.RepoID(owner, repoName)

	if _, _, err := auth.CheckRepoAccess(ctx, h.meta, repoID, userEmail, store.RoleAdmin); err != nil {
		h.writeAccessError(w, err)
		return
	}
	if h.csrSvc != nil {
		if _, err := h.csrSvc.SyncRepoNow(ctx, repoID); err != nil {
			http.Redirect(w, r, fmt.Sprintf("/repos/%s/%s/settings?error=%s", owner, repoName, url.QueryEscape(err.Error())), http.StatusSeeOther)
			return
		}
	}
	http.Redirect(w, r, fmt.Sprintf("/repos/%s/%s/settings?flash=%s", owner, repoName, url.QueryEscape("Synced to Cloud Source Repositories")), http.StatusSeeOther)
}

func (h *Handler) listShortBranches(ctx context.Context, repoID, defaultBranch string) []string {
	refs, _ := h.meta.GetRefs(ctx, repoID)
	var out []string
	seen := make(map[string]bool)
	for refName := range refs {
		if strings.HasPrefix(refName, "refs/heads/") {
			short := store.ShortBranchName(refName)
			seen[short] = true
			out = append(out, short)
		}
	}
	sort.Strings(out)
	defShort := store.ShortBranchName(defaultBranch)
	if defShort != "" && !seen[defShort] {
		out = append([]string{defShort}, out...)
	}
	return out
}

// resolveRefAndPath splits a combined `{ref}/{path}` URL tail (such as `feature/hodo-001/readme.md`)
// by matching the longest known branch name first, falling back to splitting on the first `/`.
func resolveRefAndPath(branches []string, rawRest string) (string, string) {
	rest := strings.Trim(rawRest, "/")
	if rest == "" {
		return "", ""
	}

	sorted := make([]string, len(branches))
	copy(sorted, branches)
	sort.Slice(sorted, func(i, j int) bool {
		return len(sorted[i]) > len(sorted[j])
	})

	for _, b := range sorted {
		if rest == b {
			return b, ""
		}
		if after, ok := strings.CutPrefix(rest, b+"/"); ok {
			return b, after
		}
	}

	parts := strings.SplitN(rest, "/", 2)
	if len(parts) == 2 {
		return parts[0], parts[1]
	}
	return rest, ""
}

func (h *Handler) writeAccessError(w http.ResponseWriter, err error) {
	if strings.Contains(err.Error(), "not found") {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	http.Error(w, err.Error(), http.StatusForbidden)
}

func (h *Handler) render(w http.ResponseWriter, name string, data map[string]any) {
	var buf bytes.Buffer
	if err := h.tmpl.ExecuteTemplate(&buf, name, data); err != nil {
		http.Error(w, "template render error: "+err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = buf.WriteTo(w)
}
