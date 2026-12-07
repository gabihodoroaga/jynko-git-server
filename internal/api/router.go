package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gabihodoroaga/jynko-git-server/internal/auth"
	"github.com/gabihodoroaga/jynko-git-server/internal/cloudbuild"
	"github.com/gabihodoroaga/jynko-git-server/internal/csr"
	"github.com/gabihodoroaga/jynko-git-server/internal/gitserver"
	"github.com/gabihodoroaga/jynko-git-server/internal/governance"
	"github.com/gabihodoroaga/jynko-git-server/internal/logging"
	"github.com/gabihodoroaga/jynko-git-server/internal/pr"
	"github.com/gabihodoroaga/jynko-git-server/internal/store"
	"github.com/gabihodoroaga/jynko-git-server/internal/tracing"
	"github.com/gabihodoroaga/jynko-git-server/internal/version"
	"github.com/gin-gonic/gin"
)

func init() {
	_ = mime.AddExtensionType(".webmanifest", "application/manifest+json")
}

// BlobLine holds a single line of a file blob for line-numbered display.
type BlobLine struct {
	Number int    `json:"number"`
	Text   string `json:"text"`
}

// BranchItem describes a repository branch for the UI.
// TagItem is a Git tag exposed to the code page ref picker (GITS-34). SHA is the ref target (the tag
// object for annotated tags); tree, blob and commit endpoints accept RefName (`refs/tags/<name>`) as `ref`.
type TagItem struct {
	Name    string `json:"name"`
	RefName string `json:"refName"`
	SHA     string `json:"sha"`
}

type BranchItem struct {
	Name      string `json:"name"`
	RefName   string `json:"refName"`
	SHA       string `json:"sha"`
	IsDefault bool   `json:"isDefault"`
	// IsProtected is true when a matching BranchProtection rule (exact or pattern) blocks force-push or deletion.
	IsProtected bool `json:"isProtected"`
}

// RedactedSecretPlaceholder masks non-empty webhook and pre-receive secrets in API responses.
const RedactedSecretPlaceholder = "••••••••"

// RouterConfig holds dependencies for the Gin HTTP server & REST API.
type RouterConfig struct {
	GCPProjectID       string
	AllowedCORSOrigins []string
	Meta               store.MetadataStore
	SyncMgr            *store.SyncManager
	PRSvc              *pr.Service
	CSRSvc             *csr.Service
	CloudBuildSvc      *cloudbuild.Service
	GovEngine          *governance.Engine
	Authn              *auth.Authenticator
	GitHandler         http.Handler
	MCPServer          http.Handler
	SPADistDir         string
}

// Server wraps the Gin Engine and exposes `/api/v1/*`, `/git/*`, `/mcp`, `/healthz`, and the Angular SPA.
type Server struct {
	cfg    RouterConfig
	engine *gin.Engine
}

// NewServer creates and configures the Gin HTTP Engine.
func NewServer(cfg RouterConfig) *Server {
	gin.SetMode(gin.ReleaseMode)
	engine := gin.New()
	engine.Use(tracing.GinMiddleware(), gcpRequestLoggerMiddleware(cfg.GCPProjectID), gin.Recovery(), versionHeadersMiddleware(), corsMiddleware(cfg.AllowedCORSOrigins))

	s := &Server{
		cfg:    cfg,
		engine: engine,
	}
	s.registerRoutes()
	return s
}

// Engine returns the underlying `*gin.Engine`.
func (s *Server) Engine() *gin.Engine {
	return s.engine
}

// ServeHTTP implements `http.Handler`.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.engine.ServeHTTP(w, r)
}

func gcpRequestLoggerMiddleware(projectID string) gin.HandlerFunc {
	return func(c *gin.Context) {
		start := time.Now()
		ctx := logging.WithRequestTrace(c.Request.Context(), c.Request, projectID)
		c.Request = c.Request.WithContext(ctx)

		c.Next()

		latency := time.Since(start)
		status := c.Writer.Status()
		httpReq := logging.HTTPRequestPayload{
			RequestMethod: c.Request.Method,
			RequestURL:    c.Request.URL.RequestURI(),
			Protocol:      c.Request.Proto,
			Status:        status,
			ResponseSize:  strconv.Itoa(max(0, c.Writer.Size())),
			UserAgent:     c.Request.UserAgent(),
			RemoteIP:      c.ClientIP(),
			Referer:       c.Request.Referer(),
			Latency:       fmt.Sprintf("%.6fs", latency.Seconds()),
		}

		attrs := []any{
			slog.Any("httpRequest", httpReq),
		}
		if userEmail, ok := c.Get("userEmail"); ok && userEmail != "" {
			attrs = append(attrs, slog.Any("userEmail", userEmail))
		}

		var errDetail string
		if len(c.Errors) > 0 {
			errDetail = c.Errors.String()
		} else if he, ok := c.Get("handlerError"); ok {
			errDetail = fmt.Sprint(he)
		}
		if errDetail != "" {
			attrs = append(attrs, slog.String("error", errDetail))
		}

		msg := fmt.Sprintf("%s %s -> %d", c.Request.Method, c.Request.URL.Path, status)
		if errDetail != "" && status >= 400 {
			msg = fmt.Sprintf("%s %s -> %d: %s", c.Request.Method, c.Request.URL.Path, status, errDetail)
		}

		switch {
		case status >= 500:
			slog.ErrorContext(c.Request.Context(), msg, attrs...)
		case status >= 400:
			slog.WarnContext(c.Request.Context(), msg, attrs...)
		default:
			slog.InfoContext(c.Request.Context(), msg, attrs...)
		}
	}
}

func versionHeadersMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		ver := version.Current()
		c.Header("X-Jynko-Version", ver.Version)
		c.Header("X-Jynko-Build-Id", ver.BuildID)
		c.Next()
	}
}

func corsMiddleware(allowedOrigins []string) gin.HandlerFunc {
	allowlist := make(map[string]bool, len(allowedOrigins))
	for _, raw := range allowedOrigins {
		if norm, ok := canonicalOrigin(raw); ok {
			allowlist[norm] = true
		}
	}

	return func(c *gin.Context) {
		c.Writer.Header().Add("Vary", "Origin")

		rawOrigin := strings.TrimSpace(c.GetHeader("Origin"))
		if rawOrigin == "" {
			if c.Request.Method == http.MethodOptions {
				c.AbortWithStatus(http.StatusNoContent)
				return
			}
			c.Next()
			return
		}

		normOrigin, validOrigin := canonicalOrigin(rawOrigin)
		allowed := validOrigin && (isSameOrigin(normOrigin, c.Request) || allowlist[normOrigin])
		if !allowed {
			if c.Request.Method == http.MethodOptions {
				c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "CORS origin not allowed"})
				return
			}
			if c.Request.Method != http.MethodGet &&
				c.Request.Method != http.MethodHead &&
				strings.HasPrefix(c.Request.URL.Path, "/api/") {
				c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "cross-origin request blocked"})
				return
			}
			c.Next()
			return
		}

		c.Header("Access-Control-Allow-Origin", normOrigin)
		c.Header("Access-Control-Allow-Credentials", "true")
		c.Header("Access-Control-Allow-Headers", "Content-Type, Authorization, X-Goog-IAP-JWT-Assertion, X-Dev-User-Email, X-Requested-With, Cache-Control")
		c.Header("Access-Control-Expose-Headers", "X-Jynko-Version, X-Jynko-Build-Id")
		c.Header("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
		if c.Request.Method == http.MethodOptions {
			c.AbortWithStatus(http.StatusNoContent)
			return
		}
		c.Next()
	}
}

func canonicalOrigin(raw string) (string, bool) {
	trimmed := strings.TrimRight(strings.TrimSpace(raw), "/")
	if trimmed == "" || trimmed == "*" || strings.EqualFold(trimmed, "null") {
		return "", false
	}
	u, err := url.Parse(trimmed)
	if err != nil || u.Host == "" || u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
		return "", false
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", false
	}
	return scheme + "://" + strings.ToLower(u.Host), true
}

func isSameOrigin(normOrigin string, r *http.Request) bool {
	if r == nil || strings.TrimSpace(r.Host) == "" {
		return false
	}
	reqScheme := "http"
	if xfp := strings.TrimSpace(strings.Split(r.Header.Get("X-Forwarded-Proto"), ",")[0]); xfp != "" {
		reqScheme = strings.ToLower(xfp)
	} else if r.TLS != nil {
		reqScheme = "https"
	}
	reqOrigin := reqScheme + "://" + strings.ToLower(strings.TrimSpace(r.Host))
	return normOrigin == reqOrigin
}

func (s *Server) iapAuthMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		userEmail := auth.UserFromContext(c.Request.Context())
		if userEmail == "" && s.cfg.Authn != nil {
			id, err := s.cfg.Authn.AuthenticateRequestDetailed(c.Request)
			if err != nil {
				c.Header("WWW-Authenticate", `Bearer realm="Google Cloud IAP"`)
				c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": err.Error()})
				return
			}
			userEmail = id.Email
			c.Request = c.Request.WithContext(auth.WithIdentity(c.Request.Context(), id))
		}
		c.Set("userEmail", userEmail)
		c.Next()
	}
}

func (s *Server) registerRoutes() {
	s.engine.GET("/healthz", func(c *gin.Context) {
		ver := version.Current()
		c.JSON(http.StatusOK, gin.H{
			"status":  "ok",
			"version": ver.Version,
			"commit":  ver.Commit,
			"buildId": ver.BuildID,
		})
	})

	if s.cfg.GitHandler != nil {
		s.engine.Any("/git/*path", gin.WrapH(s.cfg.GitHandler))
	}
	if s.cfg.MCPServer != nil {
		s.engine.Any("/mcp", gin.WrapH(s.cfg.MCPServer))
		s.engine.Any("/mcp/*path", gin.WrapH(s.cfg.MCPServer))
	}

	// Logout endpoint accepts both authenticated and expired-cookie callers (still guarded by CORS/CSRF).
	s.engine.POST("/api/v1/auth/logout", s.handleLogout)

	v1 := s.engine.Group("/api/v1")
	v1.Use(s.iapAuthMiddleware())
	{
		v1.GET("/me", s.handleGetMe)
		v1.PUT("/me/profile", s.handleUpdateMyProfile)
		v1.GET("/version", s.handleGetVersion)

		// Repositories
		v1.GET("/repos", s.handleListRepos)
		v1.POST("/repos", s.handleCreateRepo)
		v1.GET("/repos/:owner/:repo", s.handleGetRepo)
		v1.PATCH("/repos/:owner/:repo", s.handleUpdateRepo)

		// Code Browser & Git Refs (Query-Param Based so `/` in branch names works cleanly)
		v1.GET("/repos/:owner/:repo/branches", s.handleListBranches)
		v1.PUT("/repos/:owner/:repo/branches/protection", s.handleSetBranchProtected)
		v1.GET("/repos/:owner/:repo/tree", s.handleGetTree)
		v1.GET("/repos/:owner/:repo/blob", s.handleGetBlob)
		v1.GET("/repos/:owner/:repo/commits", s.handleGetCommits)
		v1.GET("/repos/:owner/:repo/commits/:sha", s.handleGetCommit)
		v1.GET("/repos/:owner/:repo/compare", s.handleCompare)

		// Pull Requests, Reviews & Comments
		v1.GET("/repos/:owner/:repo/pulls", s.handleListPulls)
		v1.POST("/repos/:owner/:repo/pulls", s.handleCreatePull)
		v1.GET("/repos/:owner/:repo/pulls/:number", s.handleGetPull)
		v1.POST("/repos/:owner/:repo/pulls/:number/comments", s.handleAddPullComment)
		v1.POST("/repos/:owner/:repo/pulls/:number/reviews", s.handleSubmitPullReview)
		v1.POST("/repos/:owner/:repo/pulls/:number/merge", s.handleMergePull)
		v1.POST("/repos/:owner/:repo/pulls/:number/close", s.handleClosePull)

		// Repository Governance & Settings
		v1.GET("/repos/:owner/:repo/settings", s.handleGetSettingsBundle)
		v1.GET("/repos/:owner/:repo/collaborators", s.handleListCollaborators)
		v1.PUT("/repos/:owner/:repo/collaborators", s.handleUpsertCollaborator)
		v1.DELETE("/repos/:owner/:repo/collaborators/:email", s.handleRemoveCollaborator)

		v1.GET("/repos/:owner/:repo/protections", s.handleListProtections)
		v1.PUT("/repos/:owner/:repo/protections", s.handleUpsertProtection)
		v1.DELETE("/repos/:owner/:repo/protections/:id", s.handleDeleteProtection)

		v1.GET("/repos/:owner/:repo/hooks", s.handleGetHooks)
		v1.PUT("/repos/:owner/:repo/hooks", s.handleSaveHooks)

		v1.GET("/repos/:owner/:repo/webhooks", s.handleListWebhooks)
		v1.POST("/repos/:owner/:repo/webhooks", s.handleCreateWebhook)
		v1.DELETE("/repos/:owner/:repo/webhooks/:id", s.handleDeleteWebhook)

		// Cloud Source Repositories (CSR) Discovery, Import & Write-Through Mirror
		v1.GET("/csr/repos", s.handleListCSRRepos)
		v1.POST("/csr/import", s.handleImportCSRRepo)
		v1.PUT("/repos/:owner/:repo/csr", s.handleConfigureCSRMirror)
		v1.POST("/repos/:owner/:repo/csr/sync", s.handleSyncCSRMirrorNow)

		// Cloud Build Integration (for non-CSR-mirror repositories)
		v1.GET("/repos/:owner/:repo/cloudbuild", s.handleGetCloudBuild)
		v1.PUT("/repos/:owner/:repo/cloudbuild", s.handleConfigureCloudBuild)
		v1.POST("/repos/:owner/:repo/cloudbuild/trigger", s.handleTriggerCloudBuild)
		v1.GET("/repos/:owner/:repo/builds", s.handleListCloudBuilds)
		v1.GET("/repos/:owner/:repo/commits/:sha/status", s.handleGetCommitBuildStatus)
		v1.POST("/integrations/cloudbuild/pubsub", s.handleCloudBuildPubSub)
	}

	// Serve Angular SPA static bundle & client-side route fallback to index.html
	s.engine.NoRoute(func(c *gin.Context) {
		urlPath := c.Request.URL.Path
		if urlPath == "/api" || strings.HasPrefix(urlPath, "/api/") ||
			urlPath == "/git" || strings.HasPrefix(urlPath, "/git/") ||
			strings.HasPrefix(urlPath, "/mcp") {
			c.JSON(http.StatusNotFound, gin.H{"error": "endpoint not found"})
			return
		}
		isDownloadPath := urlPath == "/downloads" || strings.HasPrefix(urlPath, "/downloads/")
		if s.cfg.SPADistDir != "" {
			if absDist, err := filepath.Abs(s.cfg.SPADistDir); err == nil {
				cleanRel := strings.TrimPrefix(filepath.Clean("/"+urlPath), "/")
				candidate := filepath.Join(absDist, cleanRel)
				relCheck, relErr := filepath.Rel(absDist, candidate)
				if relErr == nil && relCheck != ".." && !strings.HasPrefix(relCheck, ".."+string(filepath.Separator)) {
					if info, statErr := os.Stat(candidate); statErr == nil && !info.IsDir() {
						if cleanRel == "sw.js" {
							c.Header("Service-Worker-Allowed", "/")
							c.Header("Cache-Control", "no-cache, no-store, must-revalidate")
							c.Header("Content-Type", "application/javascript; charset=utf-8")
						} else if cleanRel == "index.html" || cleanRel == "" || cleanRel == "." {
							c.Header("Cache-Control", "no-cache, must-revalidate")
						} else if cleanRel == "manifest.webmanifest" || cleanRel == "manifest.json" {
							c.Header("Content-Type", "application/manifest+json")
							c.Header("Cache-Control", "no-cache")
						} else if strings.HasPrefix(cleanRel, "downloads/") {
							c.Header("Content-Disposition", fmt.Sprintf("attachment; filename=%q", filepath.Base(cleanRel)))
							c.Header("Content-Type", "application/octet-stream")
							c.Header("Cache-Control", "no-cache, must-revalidate")
						}
						c.File(candidate)
						return
					}
				}
			}
			if isDownloadPath {
				c.JSON(http.StatusNotFound, gin.H{"error": "requested CLI binary not found"})
				return
			}
			indexFile := filepath.Join(s.cfg.SPADistDir, "index.html")
			if _, err := os.Stat(indexFile); err == nil {
				c.Header("Cache-Control", "no-cache, must-revalidate")
				c.File(indexFile)
				return
			}
		}
		if isDownloadPath {
			c.JSON(http.StatusNotFound, gin.H{"error": "requested CLI binary not found"})
			return
		}
		c.JSON(http.StatusOK, gin.H{
			"service": "jynko-git-server",
			"status":  "running",
			"hint":    "Build the Angular frontend in ./web (`npm run build`) or run `npm start` inside ./web on port 4204.",
		})
	})
}

func (s *Server) respondInternalError(c *gin.Context, opMsg string, err error) {
	_ = c.Error(err)
	if err != nil {
		c.Set("handlerError", err.Error())
		slog.ErrorContext(c.Request.Context(), opMsg,
			slog.String("path", c.Request.URL.Path),
			slog.String("method", c.Request.Method),
			slog.Int("status", http.StatusInternalServerError),
			slog.Any("error", err),
		)
		c.JSON(http.StatusInternalServerError, gin.H{
			"error": fmt.Sprintf("%s: %v", opMsg, err),
		})
		return
	}
	slog.ErrorContext(c.Request.Context(), opMsg,
		slog.String("path", c.Request.URL.Path),
		slog.String("method", c.Request.Method),
		slog.Int("status", http.StatusInternalServerError),
	)
	c.JSON(http.StatusInternalServerError, gin.H{"error": opMsg})
}

func (s *Server) respondClientError(c *gin.Context, status int, msg string, err error) {
	fullMsg := msg
	if err != nil {
		_ = c.Error(err)
		c.Set("handlerError", err.Error())
		fullMsg = fmt.Sprintf("%s: %v", msg, err)
	}
	slog.WarnContext(c.Request.Context(), msg,
		slog.String("path", c.Request.URL.Path),
		slog.String("method", c.Request.Method),
		slog.Int("status", status),
		slog.Any("error", err),
	)
	c.JSON(status, gin.H{"error": fullMsg})
}

func (s *Server) checkAccess(c *gin.Context, requiredRole string) (*store.Repository, string, string, bool) {
	ctx := c.Request.Context()
	userEmail := auth.UserFromContext(ctx)
	owner := strings.TrimSpace(c.Param("owner"))
	repoName := strings.TrimSuffix(strings.TrimSpace(c.Param("repo")), ".git")
	if err := store.ValidateOwnerAndRepo(owner, repoName); err != nil {
		_ = c.Error(err)
		c.Set("handlerError", err.Error())
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return nil, "", "", false
	}
	repoID := store.RepoID(owner, repoName)

	repo, actualRole, err := auth.CheckRepoAccess(ctx, s.cfg.Meta, repoID, userEmail, requiredRole)
	if err != nil {
		status := http.StatusForbidden
		if errors.Is(err, store.ErrNotFound) || strings.Contains(err.Error(), "not found") {
			status = http.StatusNotFound
		}
		_ = c.Error(err)
		c.Set("handlerError", err.Error())
		c.JSON(status, gin.H{"error": err.Error()})
		return nil, "", "", false
	}
	return repo, repoID, actualRole, true
}

func (s *Server) handleGetMe(c *gin.Context) {
	ctx := c.Request.Context()
	userEmail := auth.UserFromContext(ctx)
	defaultOwner := userEmail
	if at := strings.IndexByte(userEmail, '@'); at > 0 {
		defaultOwner = userEmail[:at]
	}
	defaultOwner = sanitizeDefaultOwner(defaultOwner)

	allowDevAuth := s.cfg.Authn != nil && s.cfg.Authn.AllowDevAuth()
	authMode := string(auth.MethodFromContext(ctx))
	if authMode == "" {
		if allowDevAuth {
			authMode = string(auth.AuthMethodDev)
		} else {
			authMode = string(auth.AuthMethodIAP)
		}
	}

	resp := gin.H{
		"email":        userEmail,
		"name":         s.myDisplayName(ctx, userEmail),
		"defaultOwner": defaultOwner,
		"authMode":     authMode,
		"allowDevAuth": allowDevAuth,
	}
	if allowDevAuth {
		if defaultDev := s.cfg.Authn.DefaultDevUserEmail(); defaultDev != "" {
			resp["defaultDevEmail"] = defaultDev
		}
	}

	c.Header("Cache-Control", "no-store, no-cache, must-revalidate")
	c.JSON(http.StatusOK, resp)
}

// myDisplayName returns the user's profile display name (GITS-32), or "" when none is set.
func (s *Server) myDisplayName(ctx context.Context, email string) string {
	if s.cfg.PRSvc != nil {
		return s.cfg.PRSvc.ProfileName(ctx, email)
	}
	if s.cfg.Meta == nil {
		return ""
	}
	if p, err := s.cfg.Meta.GetUserProfile(ctx, email); err == nil && p != nil {
		return pr.CleanDisplayName(p.Name)
	}
	return ""
}

// handleUpdateMyProfile sets the signed-in user's display name (GITS-32), shown as "Name <email>" on pull
// requests, reviews, comments and merge commits. IAP only asserts an email, so the name is user-provided.
func (s *Server) handleUpdateMyProfile(c *gin.Context) {
	ctx := c.Request.Context()
	userEmail := auth.UserFromContext(ctx)
	if userEmail == "" {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthenticated"})
		return
	}
	var body struct {
		Name string `json:"name"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if len([]rune(strings.TrimSpace(body.Name))) > pr.MaxDisplayNameLength {
		c.JSON(http.StatusBadRequest, gin.H{"error": fmt.Sprintf("name must be at most %d characters", pr.MaxDisplayNameLength)})
		return
	}
	name := pr.CleanDisplayName(body.Name)
	if err := s.cfg.Meta.SetUserProfile(ctx, &store.UserProfile{Email: userEmail, Name: name, UpdatedAt: time.Now().UTC()}); err != nil {
		s.respondInternalError(c, "failed to update profile", err)
		return
	}
	c.Header("Cache-Control", "no-store, no-cache, must-revalidate")
	c.JSON(http.StatusOK, gin.H{"email": userEmail, "name": name})
}

func (s *Server) handleLogout(c *gin.Context) {
	c.Header("Clear-Site-Data", `"cookies", "storage", "cache"`)
	c.Header("Cache-Control", "no-store, no-cache, must-revalidate")
	c.JSON(http.StatusOK, gin.H{
		"status":            "logged_out",
		"iapClearCookieUrl": "/?gcp-iap-mode=CLEAR_LOGIN_COOKIE",
	})
}

func (s *Server) handleGetVersion(c *gin.Context) {
	c.Header("Cache-Control", "no-store, no-cache, must-revalidate")
	c.JSON(http.StatusOK, version.Current())
}

func sanitizeDefaultOwner(raw string) string {
	var b strings.Builder
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		isAlphaNum := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
		if isAlphaNum || c == '.' || c == '_' || c == '-' {
			b.WriteByte(c)
		} else {
			b.WriteByte('-')
		}
	}
	out := strings.TrimLeft(b.String(), "-")
	for strings.Contains(out, "__") {
		out = strings.ReplaceAll(out, "__", "_")
	}
	if out == "" || out == "." || out == ".." {
		return "user"
	}
	if len(out) > 128 {
		out = out[:128]
	}
	return out
}

func (s *Server) handleListRepos(c *gin.Context) {
	ctx := c.Request.Context()
	userEmail := auth.UserFromContext(ctx)
	visFilter := strings.ToLower(strings.TrimSpace(c.Query("visibility")))

	repos, err := s.cfg.Meta.ListRepositories(ctx, userEmail)
	if err != nil {
		s.respondInternalError(c, "failed to list repositories", err)
		return
	}
	out := make([]*store.Repository, 0, len(repos))
	for _, r := range repos {
		if visFilter != "" && !strings.EqualFold(r.Visibility, visFilter) {
			continue
		}
		out = append(out, r)
	}
	c.JSON(http.StatusOK, gin.H{"repositories": out})
}

func (s *Server) handleCreateRepo(c *gin.Context) {
	ctx := c.Request.Context()
	userEmail := auth.UserFromContext(ctx)

	var body struct {
		Owner       string `json:"owner"`
		Name        string `json:"name"`
		Description string `json:"description"`
		Visibility  string `json:"visibility"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	owner := strings.TrimSpace(body.Owner)
	name := strings.TrimSuffix(strings.TrimSpace(body.Name), ".git")
	if owner == "" || name == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "owner and name are required"})
		return
	}
	if err := store.ValidateOwnerAndRepo(owner, name); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	vis := strings.TrimSpace(body.Visibility)
	if vis == "" {
		vis = store.VisibilityPrivate
	}

	repo := &store.Repository{
		ID:                     store.RepoID(owner, name),
		Owner:                  owner,
		Name:                   name,
		OwnerEmail:             userEmail,
		Description:            strings.TrimSpace(body.Description),
		Visibility:             vis,
		DefaultBranch:          "refs/heads/main",
		AllowMergeCommit:       true,
		AllowSquashMerge:       true,
		DefaultMergeStrategy:   store.MergeStrategyMerge,
		AutoDeleteSourceBranch: true,
	}
	if err := s.cfg.Meta.CreateRepository(ctx, repo); err != nil {
		if errors.Is(err, store.ErrAlreadyExists) {
			_ = c.Error(err)
			c.Set("handlerError", err.Error())
			c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
			return
		}
		s.respondInternalError(c, "failed to create repository", err)
		return
	}
	c.JSON(http.StatusCreated, repo)
}

func (s *Server) handleGetRepo(c *gin.Context) {
	repo, repoID, role, ok := s.checkAccess(c, store.RoleRead)
	if !ok {
		return
	}
	branches := s.listBranchItems(c.Request.Context(), repoID, repo.DefaultBranch)
	c.JSON(http.StatusOK, gin.H{
		"repository": repo,
		"role":       role,
		"branches":   branches,
		"tags":       s.listTagItems(c.Request.Context(), repoID),
	})
}

func (s *Server) handleUpdateRepo(c *gin.Context) {
	_, repoID, _, ok := s.checkAccess(c, store.RoleAdmin)
	if !ok {
		return
	}
	var body struct {
		Description            *string `json:"description"`
		Visibility             *string `json:"visibility"`
		DefaultBranch          *string `json:"defaultBranch"`
		AllowMergeCommit       *bool   `json:"allowMergeCommit"`
		AllowSquashMerge       *bool   `json:"allowSquashMerge"`
		DefaultMergeStrategy   *string `json:"defaultMergeStrategy"`
		AutoDeleteSourceBranch *bool   `json:"autoDeleteSourceBranch"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	var normalizedDefault string
	if body.DefaultBranch != nil && strings.TrimSpace(*body.DefaultBranch) != "" {
		rawDefault := strings.TrimSpace(*body.DefaultBranch)
		if err := gitserver.ValidateGitRef(rawDefault); err != nil {
			s.respondClientError(c, http.StatusBadRequest, err.Error(), err)
			return
		}
		normalizedDefault = store.NormalizeBranchRef(rawDefault)
		if err := gitserver.ValidateGitRef(normalizedDefault); err != nil {
			s.respondClientError(c, http.StatusBadRequest, err.Error(), err)
			return
		}
	}

	updatedRepo, err := s.cfg.Meta.MutateRepository(c.Request.Context(), repoID, func(repo *store.Repository) error {
		if body.Description != nil {
			repo.Description = strings.TrimSpace(*body.Description)
		}
		if body.Visibility != nil && strings.TrimSpace(*body.Visibility) != "" {
			repo.Visibility = strings.TrimSpace(*body.Visibility)
		}
		if normalizedDefault != "" {
			repo.DefaultBranch = normalizedDefault
		}
		if body.AllowMergeCommit != nil {
			repo.AllowMergeCommit = *body.AllowMergeCommit
		}
		if body.AllowSquashMerge != nil {
			repo.AllowSquashMerge = *body.AllowSquashMerge
		}
		if body.DefaultMergeStrategy != nil && strings.TrimSpace(*body.DefaultMergeStrategy) != "" {
			repo.DefaultMergeStrategy = strings.TrimSpace(*body.DefaultMergeStrategy)
		}
		if body.AutoDeleteSourceBranch != nil {
			repo.AutoDeleteSourceBranch = *body.AutoDeleteSourceBranch
		}
		return nil
	})
	if err != nil {
		s.respondInternalError(c, "failed to update repository", err)
		return
	}
	c.JSON(http.StatusOK, updatedRepo)
}

func (s *Server) handleListBranches(c *gin.Context) {
	repo, repoID, _, ok := s.checkAccess(c, store.RoleRead)
	if !ok {
		return
	}
	branches := s.listBranchItems(c.Request.Context(), repoID, repo.DefaultBranch)
	c.JSON(http.StatusOK, gin.H{"branches": branches, "tags": s.listTagItems(c.Request.Context(), repoID)})
}

func (s *Server) handleGetTree(c *gin.Context) {
	ctx := c.Request.Context()
	repo, repoID, _, ok := s.checkAccess(c, store.RoleRead)
	if !ok {
		return
	}

	branches, effectiveDefault := s.listBranchItemsAndDefault(ctx, repoID, repo.DefaultBranch)

	ref := strings.TrimSpace(c.Query("ref"))
	if ref == "" {
		ref = effectiveDefault
	}
	if err := gitserver.ValidateGitRef(ref); err != nil {
		s.respondClientError(c, http.StatusBadRequest, err.Error(), err)
		return
	}
	fullRef := store.NormalizeBranchRef(ref)
	if err := gitserver.ValidateGitRef(fullRef); err != nil {
		s.respondClientError(c, http.StatusBadRequest, err.Error(), err)
		return
	}
	treePath, err := gitserver.CleanAndValidateGitPath(strings.TrimSpace(c.Query("path")), true)
	if err != nil {
		s.respondClientError(c, http.StatusBadRequest, err.Error(), err)
		return
	}

	repoDir, _, release, err := s.cfg.SyncMgr.HydrateRepo(ctx, repoID)
	if err != nil {
		s.respondInternalError(c, "failed to hydrate repository tree", err)
		return
	}
	defer release()

	entries, _ := gitserver.ListTree(ctx, repoDir, fullRef, treePath)
	if entries == nil {
		entries = []gitserver.TreeEntry{}
	}

	var latestCommit *gitserver.CommitInfo
	if commits, err := gitserver.CommitLog(ctx, repoDir, fullRef, 1); err == nil && len(commits) > 0 {
		latestCommit = &commits[0]
	}

	var readmeContent, readmePath string
	if treePath == "" {
		for _, candidate := range readmeCandidates(entries) {
			if raw, err := gitserver.ReadBlob(ctx, repoDir, fullRef, candidate); err == nil && len(raw) > 0 {
				readmeContent = string(raw)
				readmePath = candidate
				break
			}
		}
	}

	c.JSON(http.StatusOK, gin.H{
		"ref":           ref,
		"path":          treePath,
		"branches":      branches,
		"tags":          s.listTagItems(ctx, repoID),
		"entries":       entries,
		"latestCommit":  latestCommit,
		"readmeContent": readmeContent,
		"readmePath":    readmePath,
	})
}

// readmeNamePriority lists recognised README file names (lower-cased) in order
// of preference. Markdown variants win so the web UI can render them.
var readmeNamePriority = []string{"readme.md", "readme.markdown", "readme.txt", "readme"}

// readmeCandidates returns the README blob paths present in a root tree listing,
// matched case-insensitively and ordered by readmeNamePriority (exact-case
// "README.*" first among equal names).
func readmeCandidates(entries []gitserver.TreeEntry) []string {
	var out []string
	for _, want := range readmeNamePriority {
		var upper, other []string
		for _, e := range entries {
			if e.Type != "blob" || strings.ToLower(e.Name) != want {
				continue
			}
			if strings.HasPrefix(e.Name, "README") {
				upper = append(upper, e.Path)
			} else {
				other = append(other, e.Path)
			}
		}
		out = append(out, upper...)
		out = append(out, other...)
	}
	return out
}

func (s *Server) handleGetBlob(c *gin.Context) {
	ctx := c.Request.Context()
	repo, repoID, _, ok := s.checkAccess(c, store.RoleRead)
	if !ok {
		return
	}

	ref := strings.TrimSpace(c.Query("ref"))
	if ref == "" {
		_, ref = s.listBranchItemsAndDefault(ctx, repoID, repo.DefaultBranch)
	}
	if err := gitserver.ValidateGitRef(ref); err != nil {
		s.respondClientError(c, http.StatusBadRequest, err.Error(), err)
		return
	}
	fullRef := store.NormalizeBranchRef(ref)
	if err := gitserver.ValidateGitRef(fullRef); err != nil {
		s.respondClientError(c, http.StatusBadRequest, err.Error(), err)
		return
	}
	rawPath := strings.TrimSpace(c.Query("path"))
	if strings.Trim(rawPath, "/") == "" {
		s.respondClientError(c, http.StatusBadRequest, "path query parameter is required", nil)
		return
	}
	blobPath, err := gitserver.CleanAndValidateGitPath(rawPath, false)
	if err != nil {
		s.respondClientError(c, http.StatusBadRequest, err.Error(), err)
		return
	}

	repoDir, _, release, err := s.cfg.SyncMgr.HydrateRepo(ctx, repoID)
	if err != nil {
		s.respondInternalError(c, "failed to hydrate repository blob", err)
		return
	}
	defer release()

	raw, err := gitserver.ReadBlob(ctx, repoDir, fullRef, blobPath)
	if err != nil {
		if errors.Is(err, gitserver.ErrInvalidGitRef) || errors.Is(err, gitserver.ErrInvalidGitPath) {
			s.respondClientError(c, http.StatusBadRequest, err.Error(), err)
			return
		}
		s.respondClientError(c, http.StatusNotFound, "file not found", err)
		return
	}

	content := string(raw)
	rawLines := strings.Split(strings.TrimSuffix(content, "\n"), "\n")
	lines := make([]BlobLine, 0, len(rawLines))
	for i, l := range rawLines {
		lines = append(lines, BlobLine{Number: i + 1, Text: l})
	}

	c.JSON(http.StatusOK, gin.H{
		"ref":     ref,
		"path":    blobPath,
		"size":    len(raw),
		"content": content,
		"lines":   lines,
	})
}

func (s *Server) handleGetCommits(c *gin.Context) {
	ctx := c.Request.Context()
	repo, repoID, _, ok := s.checkAccess(c, store.RoleRead)
	if !ok {
		return
	}
	ref := strings.TrimSpace(c.Query("ref"))
	if ref == "" {
		_, ref = s.listBranchItemsAndDefault(ctx, repoID, repo.DefaultBranch)
	}
	if err := gitserver.ValidateGitRef(ref); err != nil {
		s.respondClientError(c, http.StatusBadRequest, err.Error(), err)
		return
	}
	fullRef := store.NormalizeBranchRef(ref)
	if err := gitserver.ValidateGitRef(fullRef); err != nil {
		s.respondClientError(c, http.StatusBadRequest, err.Error(), err)
		return
	}
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "50"))
	if limit <= 0 || limit > 200 {
		limit = 50
	}

	repoDir, _, release, err := s.cfg.SyncMgr.HydrateRepo(ctx, repoID)
	if err != nil {
		s.respondInternalError(c, "failed to hydrate repository commits", err)
		return
	}
	defer release()

	commits, _ := gitserver.CommitLog(ctx, repoDir, fullRef, limit)
	if commits == nil {
		commits = []gitserver.CommitInfo{}
	}
	c.JSON(http.StatusOK, gin.H{
		"ref":     ref,
		"commits": commits,
	})
}

// commitSHAPattern matches abbreviated or full commit SHAs (SHA-1 or SHA-256).
var commitSHAPattern = regexp.MustCompile(`^[0-9a-fA-F]{4,64}$`)

// handleGetCommit returns one commit with its parents and the diff it introduced (GITS-34).
func (s *Server) handleGetCommit(c *gin.Context) {
	ctx := c.Request.Context()
	_, repoID, _, ok := s.checkAccess(c, store.RoleRead)
	if !ok {
		return
	}
	sha := strings.TrimSpace(c.Param("sha"))
	if !commitSHAPattern.MatchString(sha) {
		s.respondClientError(c, http.StatusBadRequest, "invalid commit SHA", nil)
		return
	}

	repoDir, _, release, err := s.cfg.SyncMgr.HydrateRepo(ctx, repoID)
	if err != nil {
		s.respondInternalError(c, "failed to hydrate repository commit", err)
		return
	}
	defer release()

	fullSHA, err := gitserver.ResolveRef(ctx, repoDir, sha)
	if err != nil {
		s.respondClientError(c, http.StatusNotFound, "commit not found", err)
		return
	}
	commits, err := gitserver.CommitLog(ctx, repoDir, fullSHA, 1)
	if err != nil || len(commits) == 0 {
		s.respondClientError(c, http.StatusNotFound, "commit not found", err)
		return
	}
	parents, err := gitserver.CommitParents(ctx, repoDir, fullSHA)
	if err != nil {
		s.respondInternalError(c, "failed to read commit parents", err)
		return
	}
	if parents == nil {
		parents = []string{}
	}
	rawDiff, err := gitserver.CommitDiff(ctx, repoDir, fullSHA)
	if err != nil {
		s.respondInternalError(c, "failed to diff commit", err)
		return
	}
	parsedDiff := pr.ParseUnifiedDiff(rawDiff)
	if parsedDiff.Files == nil {
		parsedDiff.Files = []pr.FileDiff{}
	}
	c.JSON(http.StatusOK, gin.H{
		"commit":  commits[0],
		"parents": parents,
		"diff":    parsedDiff,
	})
}

func (s *Server) handleCompare(c *gin.Context) {
	ctx := c.Request.Context()
	repo, repoID, _, ok := s.checkAccess(c, store.RoleRead)
	if !ok {
		return
	}

	branches, effectiveDefault := s.listBranchItemsAndDefault(ctx, repoID, repo.DefaultBranch)
	baseBranch := strings.TrimSpace(c.Query("base"))
	if baseBranch == "" {
		baseBranch = effectiveDefault
	}
	if err := gitserver.ValidateGitRef(baseBranch); err != nil {
		s.respondClientError(c, http.StatusBadRequest, err.Error(), err)
		return
	}
	headBranch := strings.TrimSpace(c.Query("head"))
	if headBranch == "" {
		headBranch = baseBranch
		for _, b := range branches {
			if b.Name != baseBranch {
				headBranch = b.Name
				break
			}
		}
	}
	if err := gitserver.ValidateGitRef(headBranch); err != nil {
		s.respondClientError(c, http.StatusBadRequest, err.Error(), err)
		return
	}

	commits := []gitserver.CommitInfo{}
	parsedDiff := &pr.DiffResult{Files: []pr.FileDiff{}}
	if baseBranch != headBranch {
		baseRef := store.NormalizeBranchRef(baseBranch)
		headRef := store.NormalizeBranchRef(headBranch)
		if err := gitserver.ValidateGitRef(baseRef); err != nil {
			s.respondClientError(c, http.StatusBadRequest, err.Error(), err)
			return
		}
		if err := gitserver.ValidateGitRef(headRef); err != nil {
			s.respondClientError(c, http.StatusBadRequest, err.Error(), err)
			return
		}
		repoDir, _, release, err := s.cfg.SyncMgr.HydrateRepo(ctx, repoID)
		if err == nil {
			if cList, err := gitserver.CommitLog(ctx, repoDir, baseRef+".."+headRef, 100); err == nil && cList != nil {
				commits = cList
			}
			rawDiff, _ := gitserver.DiffUnified(ctx, repoDir, baseRef, headRef, true)
			parsedDiff = pr.ParseUnifiedDiff(rawDiff)
			if parsedDiff.Files == nil {
				parsedDiff.Files = []pr.FileDiff{}
			}
			release()
		}
	}

	c.JSON(http.StatusOK, gin.H{
		"base":     baseBranch,
		"head":     headBranch,
		"branches": branches,
		"commits":  commits,
		"diff":     parsedDiff,
	})
}

func (s *Server) handleListPulls(c *gin.Context) {
	ctx := c.Request.Context()
	_, repoID, _, ok := s.checkAccess(c, store.RoleRead)
	if !ok {
		return
	}
	status := strings.TrimSpace(c.DefaultQuery("status", store.PRStatusOpen))
	prs, err := s.cfg.Meta.ListPullRequests(ctx, repoID, status)
	if err != nil {
		s.respondInternalError(c, "failed to list pull requests", err)
		return
	}
	if prs == nil {
		prs = []*store.PullRequest{}
	}
	if s.cfg.PRSvc != nil {
		s.cfg.PRSvc.FillPullRequestNames(ctx, prs...)
	}
	c.JSON(http.StatusOK, gin.H{"pullRequests": prs})
}

func (s *Server) handleCreatePull(c *gin.Context) {
	ctx := c.Request.Context()
	userEmail := auth.UserFromContext(ctx)
	_, repoID, _, ok := s.checkAccess(c, store.RoleWrite)
	if !ok {
		return
	}

	var body struct {
		Title        string `json:"title"`
		Description  string `json:"description"`
		SourceBranch string `json:"sourceBranch"`
		TargetBranch string `json:"targetBranch"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	created, err := s.cfg.PRSvc.CreatePullRequest(ctx, pr.CreatePRInput{
		RepoID:       repoID,
		AuthorEmail:  userEmail,
		Title:        body.Title,
		Description:  body.Description,
		SourceBranch: body.SourceBranch,
		TargetBranch: body.TargetBranch,
	})
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusCreated, created)
}

func (s *Server) handleGetPull(c *gin.Context) {
	ctx := c.Request.Context()
	_, repoID, _, ok := s.checkAccess(c, store.RoleRead)
	if !ok {
		return
	}
	number, err := strconv.Atoi(c.Param("number"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid pull request number"})
		return
	}
	details, err := s.cfg.PRSvc.GetPullRequestDetails(ctx, repoID, number)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, details)
}

func (s *Server) handleAddPullComment(c *gin.Context) {
	ctx := c.Request.Context()
	userEmail := auth.UserFromContext(ctx)
	_, repoID, _, ok := s.checkAccess(c, store.RoleRead)
	if !ok {
		return
	}
	number, err := strconv.Atoi(c.Param("number"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid pull request number"})
		return
	}
	var body struct {
		Body     string `json:"body"`
		FilePath string `json:"filePath"`
		Line     int    `json:"line"`
		Side     string `json:"side"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	comment, err := s.cfg.PRSvc.AddComment(ctx, repoID, number, userEmail, body.Body, body.FilePath, body.Line, body.Side)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusCreated, comment)
}

func (s *Server) handleSubmitPullReview(c *gin.Context) {
	ctx := c.Request.Context()
	userEmail := auth.UserFromContext(ctx)

	var body struct {
		State     string `json:"state"`
		Body      string `json:"body"`
		HeadSHA   string `json:"headSha"`
		CommitSHA string `json:"commitSha"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	requiredRole := store.RoleWrite
	if strings.EqualFold(strings.TrimSpace(body.State), store.ReviewCommented) {
		requiredRole = store.RoleRead
	}
	_, repoID, _, ok := s.checkAccess(c, requiredRole)
	if !ok {
		return
	}

	number, err := strconv.Atoi(c.Param("number"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid pull request number"})
		return
	}

	expectedSHA := strings.TrimSpace(body.HeadSHA)
	if expectedSHA == "" {
		expectedSHA = strings.TrimSpace(body.CommitSHA)
	}

	updatedPR, err := s.cfg.PRSvc.SubmitReviewAtHead(ctx, repoID, number, userEmail, body.State, body.Body, expectedSHA)
	if err != nil {
		switch {
		case errors.Is(err, auth.ErrForbidden), errors.Is(err, pr.ErrSelfApproval):
			s.respondClientError(c, http.StatusForbidden, err.Error(), err)
		case errors.Is(err, pr.ErrStaleReviewHead), errors.Is(err, pr.ErrInvalidPRState):
			s.respondClientError(c, http.StatusConflict, err.Error(), err)
		case errors.Is(err, store.ErrNotFound):
			s.respondClientError(c, http.StatusNotFound, err.Error(), err)
		default:
			s.respondClientError(c, http.StatusBadRequest, err.Error(), err)
		}
		return
	}
	c.JSON(http.StatusOK, updatedPR)
}

func (s *Server) handleMergePull(c *gin.Context) {
	ctx := c.Request.Context()
	userEmail := auth.UserFromContext(ctx)
	_, repoID, _, ok := s.checkAccess(c, store.RoleWrite)
	if !ok {
		return
	}
	number, err := strconv.Atoi(c.Param("number"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid pull request number"})
		return
	}
	var body struct {
		Strategy           string `json:"strategy"`
		DeleteSourceBranch *bool  `json:"deleteSourceBranch"`
	}
	_ = c.ShouldBindJSON(&body)
	mergedPR, err := s.cfg.PRSvc.MergePullRequest(ctx, pr.MergePRInput{
		RepoID:             repoID,
		Number:             number,
		MergerEmail:        userEmail,
		Strategy:           body.Strategy,
		DeleteSourceBranch: body.DeleteSourceBranch,
	})
	if err != nil {
		c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, mergedPR)
}

func (s *Server) handleClosePull(c *gin.Context) {
	ctx := c.Request.Context()
	userEmail := auth.UserFromContext(ctx)
	_, repoID, _, ok := s.checkAccess(c, store.RoleWrite)
	if !ok {
		return
	}
	number, err := strconv.Atoi(c.Param("number"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid pull request number"})
		return
	}
	closedPR, err := s.cfg.PRSvc.ClosePullRequest(ctx, repoID, number, userEmail)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, closedPR)
}

func (s *Server) handleGetSettingsBundle(c *gin.Context) {
	ctx := c.Request.Context()
	repo, repoID, _, ok := s.checkAccess(c, store.RoleAdmin)
	if !ok {
		return
	}
	collabs, _ := s.cfg.Meta.ListCollaborators(ctx, repoID)
	if collabs == nil {
		collabs = []*store.Collaborator{}
	}
	protections, _ := s.cfg.Meta.ListBranchProtections(ctx, repoID)
	if protections == nil {
		protections = []*store.BranchProtection{}
	}
	hooksCfg, _ := s.cfg.Meta.GetHooksConfig(ctx, repoID)
	if hooksCfg == nil {
		hooksCfg = &store.HooksConfig{}
	}
	webhooks, _ := s.cfg.Meta.ListWebhooks(ctx, repoID)
	if webhooks == nil {
		webhooks = []*store.Webhook{}
	}

	c.JSON(http.StatusOK, gin.H{
		"repository":        repo,
		"collaborators":     collabs,
		"branchProtections": protections,
		"hooksConfig":       redactHooksConfig(hooksCfg),
		"webhooks":          redactWebhooks(webhooks),
	})
}

func (s *Server) handleListCollaborators(c *gin.Context) {
	_, repoID, _, ok := s.checkAccess(c, store.RoleAdmin)
	if !ok {
		return
	}
	collabs, _ := s.cfg.Meta.ListCollaborators(c.Request.Context(), repoID)
	if collabs == nil {
		collabs = []*store.Collaborator{}
	}
	c.JSON(http.StatusOK, gin.H{"collaborators": collabs})
}

func (s *Server) handleUpsertCollaborator(c *gin.Context) {
	_, repoID, _, ok := s.checkAccess(c, store.RoleAdmin)
	if !ok {
		return
	}
	var body struct {
		Email string `json:"email"`
		Role  string `json:"role"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	collab := &store.Collaborator{
		Email: strings.ToLower(strings.TrimSpace(body.Email)),
		Role:  strings.ToLower(strings.TrimSpace(body.Role)),
	}
	if err := s.cfg.Meta.SetCollaborator(c.Request.Context(), repoID, collab); err != nil {
		s.respondInternalError(c, "failed to save collaborator", err)
		return
	}
	c.JSON(http.StatusOK, collab)
}

func (s *Server) handleRemoveCollaborator(c *gin.Context) {
	_, repoID, _, ok := s.checkAccess(c, store.RoleAdmin)
	if !ok {
		return
	}
	email := strings.ToLower(strings.TrimSpace(c.Param("email")))
	if err := s.cfg.Meta.RemoveCollaborator(c.Request.Context(), repoID, email); err != nil {
		s.respondInternalError(c, "failed to remove collaborator", err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (s *Server) handleListProtections(c *gin.Context) {
	_, repoID, _, ok := s.checkAccess(c, store.RoleAdmin)
	if !ok {
		return
	}
	protections, _ := s.cfg.Meta.ListBranchProtections(c.Request.Context(), repoID)
	if protections == nil {
		protections = []*store.BranchProtection{}
	}
	c.JSON(http.StatusOK, gin.H{"branchProtections": protections})
}

func (s *Server) handleUpsertProtection(c *gin.Context) {
	_, repoID, _, ok := s.checkAccess(c, store.RoleAdmin)
	if !ok {
		return
	}
	var bp store.BranchProtection
	if err := c.ShouldBindJSON(&bp); err != nil {
		s.respondClientError(c, http.StatusBadRequest, "invalid protection body", err)
		return
	}
	bp.Pattern = strings.TrimSpace(bp.Pattern)
	if bp.Pattern == "" {
		s.respondClientError(c, http.StatusBadRequest, "pattern is required", nil)
		return
	}
	if bp.ID == "" {
		bp.ID = store.EncodeRefKey(bp.Pattern)
	}
	if err := s.cfg.Meta.UpsertBranchProtection(c.Request.Context(), repoID, &bp); err != nil {
		s.respondInternalError(c, "failed to save branch protection", err)
		return
	}
	c.JSON(http.StatusOK, bp)
}

func (s *Server) handleDeleteProtection(c *gin.Context) {
	_, repoID, _, ok := s.checkAccess(c, store.RoleAdmin)
	if !ok {
		return
	}
	id := strings.TrimSpace(c.Param("id"))
	if err := s.cfg.Meta.DeleteBranchProtection(c.Request.Context(), repoID, id); err != nil {
		s.respondInternalError(c, "failed to delete branch protection", err)
		return
	}
	c.Status(http.StatusNoContent)
}

// handleSetBranchProtected marks a single branch as protected or unprotected (GITS-8).
//
// Protecting a branch sets `blockForcePush` and `blockDeletion` on its exact-name BranchProtection rule
// (creating the rule if needed); any other settings already on that rule (approvals, CODEOWNERS, ...) are kept.
// Unprotecting clears those two flags on every exact-name rule (e.g. both `main` and `refs/heads/main`) and
// deletes a rule only when no other settings remain on it, so advanced review requirements are never lost.
// When the branch is still protected by a wildcard pattern rule (e.g. `release/*`), unprotecting returns 409
// so the admin edits that pattern rule instead.
func (s *Server) handleSetBranchProtected(c *gin.Context) {
	ctx := c.Request.Context()
	_, repoID, _, ok := s.checkAccess(c, store.RoleAdmin)
	if !ok {
		return
	}
	var body struct {
		Branch    string `json:"branch"`
		Protected *bool  `json:"protected"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		s.respondClientError(c, http.StatusBadRequest, "invalid branch protection body", err)
		return
	}
	if body.Protected == nil {
		s.respondClientError(c, http.StatusBadRequest, "protected is required", nil)
		return
	}
	branch := store.ShortBranchName(strings.TrimSpace(body.Branch))
	if branch == "" || strings.ContainsAny(branch, "*?[") {
		s.respondClientError(c, http.StatusBadRequest, "a concrete branch name is required", nil)
		return
	}
	fullRef := store.NormalizeBranchRef(branch)
	if err := gitserver.ValidateGitRef(fullRef); err != nil {
		s.respondClientError(c, http.StatusBadRequest, err.Error(), err)
		return
	}

	protections, err := s.cfg.Meta.ListBranchProtections(ctx, repoID)
	if err != nil {
		s.respondInternalError(c, "failed to load branch protections", err)
		return
	}
	// All rules whose pattern names exactly this branch (`main` and `refs/heads/main` are equivalent).
	var exact []*store.BranchProtection
	for _, bp := range protections {
		if bp != nil && store.ShortBranchName(strings.TrimSpace(bp.Pattern)) == branch {
			exact = append(exact, bp)
		}
	}

	if *body.Protected {
		bp := &store.BranchProtection{ID: store.EncodeRefKey(branch), Pattern: branch}
		if len(exact) > 0 {
			cp := *exact[0]
			bp = &cp
		}
		bp.BlockForcePush = true
		bp.BlockDeletion = true
		if err := s.cfg.Meta.UpsertBranchProtection(ctx, repoID, bp); err != nil {
			s.respondInternalError(c, "failed to save branch protection", err)
			return
		}
		c.JSON(http.StatusOK, gin.H{"branch": branch, "isProtected": true, "protection": bp})
		return
	}

	for _, r := range exact {
		if !r.BlockForcePush && !r.BlockDeletion {
			continue
		}
		if governance.HasNonProtectionSettings(r) {
			cp := *r
			cp.BlockForcePush = false
			cp.BlockDeletion = false
			if err := s.cfg.Meta.UpsertBranchProtection(ctx, repoID, &cp); err != nil {
				s.respondInternalError(c, "failed to save branch protection", err)
				return
			}
			continue
		}
		if err := s.cfg.Meta.DeleteBranchProtection(ctx, repoID, r.ID); err != nil {
			s.respondInternalError(c, "failed to delete branch protection", err)
			return
		}
	}

	remaining, err := s.cfg.Meta.ListBranchProtections(ctx, repoID)
	if err != nil {
		s.respondInternalError(c, "failed to load branch protections", err)
		return
	}
	if governance.IsBranchProtected(remaining, fullRef) {
		var patterns []string
		for _, r := range remaining {
			if r != nil && governance.IsBranchProtected([]*store.BranchProtection{r}, fullRef) {
				patterns = append(patterns, r.Pattern)
			}
		}
		c.JSON(http.StatusConflict, gin.H{
			"error":           fmt.Sprintf("branch %q is still protected by pattern rule(s) %s; edit or delete them in repository settings", branch, strings.Join(patterns, ", ")),
			"branch":          branch,
			"isProtected":     true,
			"matchedPatterns": patterns,
		})
		return
	}
	c.JSON(http.StatusOK, gin.H{"branch": branch, "isProtected": false})
}

func (s *Server) handleGetHooks(c *gin.Context) {
	_, repoID, _, ok := s.checkAccess(c, store.RoleAdmin)
	if !ok {
		return
	}
	cfg, err := s.cfg.Meta.GetHooksConfig(c.Request.Context(), repoID)
	if err != nil {
		s.respondInternalError(c, "failed to get hooks configuration", err)
		return
	}
	c.JSON(http.StatusOK, redactHooksConfig(cfg))
}

func (s *Server) handleSaveHooks(c *gin.Context) {
	_, repoID, _, ok := s.checkAccess(c, store.RoleAdmin)
	if !ok {
		return
	}
	var cfg store.HooksConfig
	if err := c.ShouldBindJSON(&cfg); err != nil {
		s.respondClientError(c, http.StatusBadRequest, "invalid hooks configuration body", err)
		return
	}
	cfg.BranchNameRegex = strings.TrimSpace(cfg.BranchNameRegex)
	cfg.CommitMsgRegex = strings.TrimSpace(cfg.CommitMsgRegex)
	cfg.SyncPreReceiveURL = strings.TrimSpace(cfg.SyncPreReceiveURL)

	if cfg.BranchNameRegex != "" {
		if _, err := regexp.Compile(cfg.BranchNameRegex); err != nil {
			s.respondClientError(c, http.StatusBadRequest, fmt.Sprintf("invalid branchNameRegex: %v", err), err)
			return
		}
	}
	if cfg.CommitMsgRegex != "" {
		if _, err := regexp.Compile(cfg.CommitMsgRegex); err != nil {
			s.respondClientError(c, http.StatusBadRequest, fmt.Sprintf("invalid commitMsgRegex: %v", err), err)
			return
		}
	}
	if cfg.SyncPreReceiveURL != "" {
		if _, err := governance.ValidateOutboundHookURL(cfg.SyncPreReceiveURL); err != nil {
			s.respondClientError(c, http.StatusBadRequest, fmt.Sprintf("invalid syncPreReceiveUrl: %v", err), err)
			return
		}
	}

	if cfg.SyncPreReceiveSecret == RedactedSecretPlaceholder {
		existing, err := s.cfg.Meta.GetHooksConfig(c.Request.Context(), repoID)
		if err != nil {
			s.respondInternalError(c, "failed to load existing hooks configuration", err)
			return
		}
		if existing != nil {
			cfg.SyncPreReceiveSecret = existing.SyncPreReceiveSecret
		} else {
			cfg.SyncPreReceiveSecret = ""
		}
	}
	if err := s.cfg.Meta.SaveHooksConfig(c.Request.Context(), repoID, &cfg); err != nil {
		s.respondInternalError(c, "failed to save hooks configuration", err)
		return
	}
	c.JSON(http.StatusOK, redactHooksConfig(&cfg))
}

func (s *Server) handleListWebhooks(c *gin.Context) {
	_, repoID, _, ok := s.checkAccess(c, store.RoleAdmin)
	if !ok {
		return
	}
	whs, _ := s.cfg.Meta.ListWebhooks(c.Request.Context(), repoID)
	c.JSON(http.StatusOK, gin.H{"webhooks": redactWebhooks(whs)})
}

func (s *Server) handleCreateWebhook(c *gin.Context) {
	_, repoID, _, ok := s.checkAccess(c, store.RoleAdmin)
	if !ok {
		return
	}
	var wh store.Webhook
	if err := c.ShouldBindJSON(&wh); err != nil {
		s.respondClientError(c, http.StatusBadRequest, "invalid webhook body", err)
		return
	}
	wh.TargetURL = strings.TrimSpace(wh.TargetURL)
	if wh.TargetURL == "" {
		s.respondClientError(c, http.StatusBadRequest, "targetUrl is required", nil)
		return
	}
	if _, err := governance.ValidateOutboundHookURL(wh.TargetURL); err != nil {
		s.respondClientError(c, http.StatusBadRequest, fmt.Sprintf("invalid targetUrl: %v", err), err)
		return
	}
	if wh.Secret == RedactedSecretPlaceholder {
		s.respondClientError(c, http.StatusBadRequest, "webhook secret cannot be the redacted placeholder", nil)
		return
	}
	if len(wh.Events) == 0 {
		wh.Events = []string{"*"}
	}
	wh.Active = true
	if err := s.cfg.Meta.CreateWebhook(c.Request.Context(), repoID, &wh); err != nil {
		s.respondInternalError(c, "failed to create webhook", err)
		return
	}
	c.JSON(http.StatusCreated, redactWebhook(&wh))
}

func redactHooksConfig(cfg *store.HooksConfig) *store.HooksConfig {
	if cfg == nil {
		return &store.HooksConfig{}
	}
	cp := *cfg
	if cp.SyncPreReceiveSecret != "" {
		cp.SyncPreReceiveSecret = RedactedSecretPlaceholder
	}
	return &cp
}

func redactWebhook(wh *store.Webhook) *store.Webhook {
	if wh == nil {
		return nil
	}
	cp := *wh
	cp.Events = append([]string(nil), wh.Events...)
	if cp.Secret != "" {
		cp.Secret = RedactedSecretPlaceholder
	}
	return &cp
}

func redactWebhooks(whs []*store.Webhook) []*store.Webhook {
	out := make([]*store.Webhook, 0, len(whs))
	for _, wh := range whs {
		if wh != nil {
			out = append(out, redactWebhook(wh))
		}
	}
	return out
}

func (s *Server) handleDeleteWebhook(c *gin.Context) {
	_, repoID, _, ok := s.checkAccess(c, store.RoleAdmin)
	if !ok {
		return
	}
	id := strings.TrimSpace(c.Param("id"))
	if err := s.cfg.Meta.DeleteWebhook(c.Request.Context(), repoID, id); err != nil {
		s.respondInternalError(c, "failed to delete webhook", err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (s *Server) handleListCSRRepos(c *gin.Context) {
	if s.cfg.CSRSvc == nil {
		s.respondClientError(c, http.StatusServiceUnavailable, "CSR integration service is not configured", nil)
		return
	}
	project := strings.TrimSpace(c.Query("project"))
	if project == "" {
		s.respondClientError(c, http.StatusBadRequest, "project query parameter is required", nil)
		return
	}
	userEmail := auth.UserFromContext(c.Request.Context())
	repos, err := s.cfg.CSRSvc.ListProjectRepos(c.Request.Context(), project, userEmail)
	if err != nil {
		if errors.Is(err, store.ErrInvalidIdentifier) {
			s.respondClientError(c, http.StatusBadRequest, err.Error(), err)
			return
		}
		s.respondInternalError(c, "failed to list Cloud Source Repositories", err)
		return
	}
	if repos == nil {
		repos = []csr.CSRRepoInfo{}
	}
	c.JSON(http.StatusOK, gin.H{"project": project, "repositories": repos})
}

func (s *Server) handleImportCSRRepo(c *gin.Context) {
	if s.cfg.CSRSvc == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "CSR integration service is not configured"})
		return
	}
	userEmail := auth.UserFromContext(c.Request.Context())
	var req csr.ImportRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	req.OwnerEmail = userEmail
	imported, err := s.cfg.CSRSvc.ImportRepository(c.Request.Context(), req)
	if err != nil {
		switch {
		case errors.Is(err, auth.ErrUnauthenticated):
			c.JSON(http.StatusUnauthorized, gin.H{"error": err.Error()})
		case errors.Is(err, auth.ErrForbidden):
			c.JSON(http.StatusForbidden, gin.H{"error": err.Error()})
		case errors.Is(err, store.ErrAlreadyExists):
			c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
		default:
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		}
		return
	}
	c.JSON(http.StatusCreated, imported)
}

func (s *Server) handleConfigureCSRMirror(c *gin.Context) {
	_, repoID, _, ok := s.checkAccess(c, store.RoleAdmin)
	if !ok {
		return
	}
	var body struct {
		CSRProject            string `json:"csrProject"`
		CSRRepoName           string `json:"csrRepoName"`
		CSRWriteThroughMirror bool   `json:"csrWriteThroughMirror"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	updated, err := s.cfg.CSRSvc.ConfigureMirror(c.Request.Context(), repoID, body.CSRProject, body.CSRRepoName, body.CSRWriteThroughMirror)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, updated)
}

func (s *Server) handleSyncCSRMirrorNow(c *gin.Context) {
	_, repoID, _, ok := s.checkAccess(c, store.RoleAdmin)
	if !ok {
		return
	}
	updated, err := s.cfg.CSRSvc.SyncRepoNow(c.Request.Context(), repoID)
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, updated)
}

func (s *Server) handleGetCloudBuild(c *gin.Context) {
	repo, _, _, ok := s.checkAccess(c, store.RoleRead)
	if !ok {
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"cloudBuildEnabled":            repo.CloudBuildEnabled,
		"cloudBuildRegion":             repo.CloudBuildRegion,
		"cloudBuildBranchRegex":        repo.CloudBuildBranchRegex,
		"cloudBuildExcludeBranchRegex": repo.CloudBuildExcludeBranchRegex,
		"cloudBuildTagRegex":           repo.CloudBuildTagRegex,
		"cloudBuildIncludedPaths":      repo.CloudBuildIncludedPaths,
		"cloudBuildIgnoredPaths":       repo.CloudBuildIgnoredPaths,
		"cloudBuildConfigPath":         repo.CloudBuildConfigPath,
		"cloudBuildServiceAccount":     repo.CloudBuildServiceAccount,
		"cloudBuildLastTriggeredAt":    repo.CloudBuildLastTriggeredAt,
		"cloudBuildLastBuildId":        repo.CloudBuildLastBuildID,
		"cloudBuildLastStatus":         repo.CloudBuildLastStatus,
	})
}

func (s *Server) handleConfigureCloudBuild(c *gin.Context) {
	_, repoID, _, ok := s.checkAccess(c, store.RoleAdmin)
	if !ok {
		return
	}
	if s.cfg.CloudBuildSvc == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "Cloud Build integration is not configured"})
		return
	}
	var req cloudbuild.ConfigureRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	updated, err := s.cfg.CloudBuildSvc.Configure(c.Request.Context(), repoID, req)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, updated)
}

func (s *Server) handleTriggerCloudBuild(c *gin.Context) {
	_, repoID, email, ok := s.checkAccess(c, store.RoleWrite)
	if !ok {
		return
	}
	if s.cfg.CloudBuildSvc == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "Cloud Build integration is not configured"})
		return
	}
	var req struct {
		Branch string `json:"branch"`
	}
	_ = c.ShouldBindJSON(&req)
	buildID, err := s.cfg.CloudBuildSvc.TriggerBranch(c.Request.Context(), repoID, req.Branch, email)
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"buildId": buildID})
}

func (s *Server) handleListCloudBuilds(c *gin.Context) {
	_, repoID, _, ok := s.checkAccess(c, store.RoleRead)
	if !ok {
		return
	}
	branch := strings.TrimSpace(c.Query("branch"))
	sha := strings.TrimSpace(c.Query("sha"))
	limit := 20
	if rawLimit := strings.TrimSpace(c.Query("limit")); rawLimit != "" {
		if n, err := strconv.Atoi(rawLimit); err == nil && n > 0 && n <= 100 {
			limit = n
		}
	}
	var (
		runs []*store.BuildRun
		err  error
	)
	if s.cfg.CloudBuildSvc != nil {
		runs, err = s.cfg.CloudBuildSvc.ListBuilds(c.Request.Context(), repoID, branch, sha, limit)
	} else {
		runs, err = s.cfg.Meta.ListBuildRuns(c.Request.Context(), repoID, branch, sha, limit)
	}
	if err != nil {
		s.respondInternalError(c, "failed to list builds", err)
		return
	}
	if runs == nil {
		runs = []*store.BuildRun{}
	}
	c.JSON(http.StatusOK, gin.H{"builds": runs})
}

func (s *Server) handleGetCommitBuildStatus(c *gin.Context) {
	_, repoID, _, ok := s.checkAccess(c, store.RoleRead)
	if !ok {
		return
	}
	sha := strings.TrimSpace(c.Param("sha"))
	if sha == "" {
		s.respondClientError(c, http.StatusBadRequest, "commit sha is required", nil)
		return
	}
	var (
		runs []*store.BuildRun
		err  error
	)
	if s.cfg.CloudBuildSvc != nil {
		runs, err = s.cfg.CloudBuildSvc.ListBuilds(c.Request.Context(), repoID, "", sha, 10)
	} else {
		runs, err = s.cfg.Meta.ListBuildRuns(c.Request.Context(), repoID, "", sha, 10)
	}
	if err != nil {
		s.respondInternalError(c, "failed to get commit build status", err)
		return
	}
	if runs == nil {
		runs = []*store.BuildRun{}
	}
	var latest *store.BuildRun
	status := ""
	if len(runs) > 0 {
		latest = runs[0]
		status = latest.Status
	}
	c.JSON(http.StatusOK, gin.H{
		"sha":    sha,
		"status": status,
		"latest": latest,
		"builds": runs,
	})
}

func (s *Server) handleCloudBuildPubSub(c *gin.Context) {
	if s.cfg.CloudBuildSvc == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "Cloud Build integration is not configured"})
		return
	}
	body, err := io.ReadAll(io.LimitReader(c.Request.Body, 1<<20))
	if err != nil {
		s.respondClientError(c, http.StatusBadRequest, "failed to read request body", err)
		return
	}
	run, err := s.cfg.CloudBuildSvc.HandlePubSubPush(c.Request.Context(), body)
	if err != nil {
		s.respondClientError(c, http.StatusBadRequest, err.Error(), err)
		return
	}
	if run == nil {
		c.Status(http.StatusNoContent)
		return
	}
	c.JSON(http.StatusOK, run)
}

func (s *Server) listBranchItems(ctx context.Context, repoID, defaultBranch string) []BranchItem {
	items, _ := s.listBranchItemsAndDefault(ctx, repoID, defaultBranch)
	return items
}

// listTagItems returns the repository's tags (`refs/tags/*`) sorted by name (GITS-34).
func (s *Server) listTagItems(ctx context.Context, repoID string) []TagItem {
	refs, _ := s.cfg.Meta.GetRefs(ctx, repoID)
	out := make([]TagItem, 0)
	for refName, sha := range refs {
		if !strings.HasPrefix(refName, "refs/tags/") || strings.HasSuffix(refName, "^{}") {
			continue
		}
		out = append(out, TagItem{Name: strings.TrimPrefix(refName, "refs/tags/"), RefName: refName, SHA: sha})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func (s *Server) listBranchItemsAndDefault(ctx context.Context, repoID, defaultBranch string) ([]BranchItem, string) {
	refs, _ := s.cfg.Meta.GetRefs(ctx, repoID)
	protections, _ := s.cfg.Meta.ListBranchProtections(ctx, repoID)
	defNorm := store.SelectDefaultBranch(defaultBranch, refs)
	var refNames []string
	for refName := range refs {
		if strings.HasPrefix(refName, "refs/heads/") {
			refNames = append(refNames, refName)
		}
	}
	// Always place the effective default branch first, then sort remaining branches alphabetically.
	sort.Slice(refNames, func(i, j int) bool {
		iDef := refNames[i] == defNorm
		jDef := refNames[j] == defNorm
		if iDef != jDef {
			return iDef
		}
		return refNames[i] < refNames[j]
	})
	out := make([]BranchItem, 0, len(refNames)+1)
	seenDefault := false
	for _, refName := range refNames {
		isDef := refName == defNorm
		if isDef {
			seenDefault = true
		}
		out = append(out, BranchItem{
			Name:        store.ShortBranchName(refName),
			RefName:     refName,
			SHA:         refs[refName],
			IsDefault:   isDef,
			IsProtected: governance.IsBranchProtected(protections, refName),
		})
	}
	if len(out) == 0 && defNorm != "" && !seenDefault {
		out = append(out, BranchItem{
			Name:        store.ShortBranchName(defNorm),
			RefName:     defNorm,
			SHA:         "",
			IsDefault:   true,
			IsProtected: governance.IsBranchProtected(protections, defNorm),
		})
	}
	return out, store.ShortBranchName(defNorm)
}
