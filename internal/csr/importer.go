package csr

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/gabihodoroaga/jynko-git-server/internal/auth"
	"github.com/gabihodoroaga/jynko-git-server/internal/gitserver"
	"github.com/gabihodoroaga/jynko-git-server/internal/store"
	"golang.org/x/oauth2/google"
)

var gcpProjectIDRegex = regexp.MustCompile(`^[a-z][a-z0-9-]{4,28}[a-z0-9]$`)

// ValidateGCPProjectID ensures `gcpProject` matches Google Cloud's project ID format (`^[a-z][a-z0-9-]{4,28}[a-z0-9]$`).
func ValidateGCPProjectID(gcpProject string) error {
	p := strings.TrimSpace(gcpProject)
	if !gcpProjectIDRegex.MatchString(p) {
		return fmt.Errorf("%w: invalid gcpProject %q (must match ^[a-z][a-z0-9-]{4,28}[a-z0-9]$)", store.ErrInvalidIdentifier, gcpProject)
	}
	return nil
}

// ValidateCSRRepoName validates a Cloud Source Repository name (`[a-zA-Z0-9._-]+` segments separated by `/`),
// rejecting path traversal, leading `-`, URL query/fragment characters, and empty segments.
func ValidateCSRRepoName(csrRepoName string) error {
	name := strings.TrimSpace(csrRepoName)
	if len(name) == 0 || len(name) > 128 {
		return fmt.Errorf("%w: csrRepoName must be between 1 and 128 characters", store.ErrInvalidIdentifier)
	}
	if strings.HasPrefix(name, "/") || strings.HasSuffix(name, "/") {
		return fmt.Errorf("%w: csrRepoName cannot start or end with '/'", store.ErrInvalidIdentifier)
	}
	segments := strings.Split(name, "/")
	for _, seg := range segments {
		if seg == "" || seg == "." || seg == ".." || strings.HasPrefix(seg, "-") {
			return fmt.Errorf("%w: invalid csrRepoName segment %q", store.ErrInvalidIdentifier, seg)
		}
		for i := 0; i < len(seg); i++ {
			c := seg[i]
			isAlphaNum := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
			if !isAlphaNum && c != '.' && c != '_' && c != '-' {
				return fmt.Errorf("%w: csrRepoName contains invalid character %q", store.ErrInvalidIdentifier, c)
			}
		}
	}
	return nil
}

// TokenProvider returns a short-lived GCP OAuth2 Bearer access token for authenticating with
// `sourcerepo.googleapis.com` and `source.developers.google.com`.
type TokenProvider func(ctx context.Context) (string, error)

// DefaultGCPTokenProvider fetches an OAuth2 access token from Google Application Default Credentials
// (such as the attached Cloud Run Service Account via the GCP Metadata Server).
func DefaultGCPTokenProvider(ctx context.Context) (string, error) {
	creds, err := google.FindDefaultCredentials(ctx, "https://www.googleapis.com/auth/cloud-platform")
	if err != nil {
		return "", fmt.Errorf("find google default credentials: %w", err)
	}
	tok, err := creds.TokenSource.Token()
	if err != nil {
		return "", fmt.Errorf("fetch google oauth2 token: %w", err)
	}
	return tok.AccessToken, nil
}

// RemoteURLResolver resolves the Git clone/push URL for a given GCP project and CSR repository name.
type RemoteURLResolver func(gcpProject, csrRepoName string) string

// DefaultCSRRemoteURLResolver returns the canonical Cloud Source Repositories HTTPS URL.
func DefaultCSRRemoteURLResolver(gcpProject, csrRepoName string) string {
	return fmt.Sprintf("https://source.developers.google.com/p/%s/r/%s", gcpProject, csrRepoName)
}

// CSRRepoInfo describes a repository discovered in Google Cloud Source Repositories.
type CSRRepoInfo struct {
	FullName              string `json:"fullName"` // e.g. "projects/my-proj/repos/my-repo"
	GCPProject            string `json:"gcpProject"`
	Name                  string `json:"name"` // e.g. "my-repo"
	URL                   string `json:"url"`
	SizeBytes             int64  `json:"sizeBytes"`
	AlreadyImported       bool   `json:"alreadyImported"`
	ImportedRepoID        string `json:"importedRepoId,omitempty"`
	CSRWriteThroughMirror bool   `json:"csrWriteThroughMirror"`
}

// ImportRequest specifies parameters for importing a repository from Cloud Source Repositories.
type ImportRequest struct {
	GCPProject               string `json:"gcpProject"`
	CSRRepoName              string `json:"csrRepoName"`
	Owner                    string `json:"owner"`
	OwnerEmail               string `json:"ownerEmail"`
	TargetRepoName           string `json:"targetRepoName"`
	Description              string `json:"description"`
	Visibility               string `json:"visibility"`
	EnableWriteThroughMirror bool   `json:"enableWriteThroughMirror"`
}

// Service manages Cloud Source Repositories discovery, 1-click bare imports into GCS + Firestore,
// and Pattern A write-through mirroring from `git-cloud-server` to CSR.
type Service struct {
	meta          store.MetadataStore
	syncMgr       *store.SyncManager
	httpClient    *http.Client
	apiBaseURL    string
	tokenProvider TokenProvider
	urlResolver   RemoteURLResolver
}

// NewService creates a new CSR integration service and wires the AfterFlushHook on `syncMgr`
// for automatic Pattern A write-through mirroring.
func NewService(meta store.MetadataStore, syncMgr *store.SyncManager, tokenProvider TokenProvider, urlResolver RemoteURLResolver) *Service {
	if tokenProvider == nil {
		tokenProvider = DefaultGCPTokenProvider
	}
	if urlResolver == nil {
		urlResolver = DefaultCSRRemoteURLResolver
	}
	svc := &Service{
		meta:          meta,
		syncMgr:       syncMgr,
		httpClient:    &http.Client{Timeout: 30 * time.Second},
		apiBaseURL:    "https://sourcerepo.googleapis.com",
		tokenProvider: tokenProvider,
		urlResolver:   urlResolver,
	}
	if syncMgr != nil {
		syncMgr.SetAfterFlushHook(svc.handleAfterFlush)
	}
	return svc
}

// SetAPIBaseURL overrides the Cloud Source Repositories REST API base URL (used in tests).
func (s *Service) SetAPIBaseURL(baseURL string, client *http.Client) {
	s.apiBaseURL = strings.TrimRight(baseURL, "/")
	if client != nil {
		s.httpClient = client
	}
}

type csrListResponse struct {
	Repos []struct {
		Name string      `json:"name"`
		URL  string      `json:"url"`
		Size json.Number `json:"size"`
	} `json:"repos"`
}

// ListProjectRepos queries `GET /v1/projects/{gcpProject}/repos` on `sourcerepo.googleapis.com`
// and annotates each repository with its current import/mirror status visible to `userEmail`.
func (s *Service) ListProjectRepos(ctx context.Context, gcpProject, userEmail string) ([]CSRRepoInfo, error) {
	gcpProject = strings.TrimSpace(gcpProject)
	if err := ValidateGCPProjectID(gcpProject); err != nil {
		return nil, err
	}

	token, err := s.tokenProvider(ctx)
	if err != nil {
		return nil, err
	}

	endpoint := fmt.Sprintf("%s/v1/projects/%s/repos", s.apiBaseURL, gcpProject)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}

	resp, err := s.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("query sourcerepo.googleapis.com: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("sourcerepo api returned %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var parsed csrListResponse
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, fmt.Errorf("decode sourcerepo response: %w", err)
	}

	// Cross-reference only against repositories visible to the authenticated caller (`userEmail`).
	existingRepos, _ := s.meta.ListRepositories(ctx, userEmail)
	byCSRKey := make(map[string]*store.Repository)
	for _, r := range existingRepos {
		if r.CSRProject != "" && r.CSRRepoName != "" {
			byCSRKey[r.CSRProject+"/"+r.CSRRepoName] = r
		}
	}

	var out []CSRRepoInfo
	prefix := fmt.Sprintf("projects/%s/repos/", gcpProject)
	for _, item := range parsed.Repos {
		shortName := strings.TrimPrefix(item.Name, prefix)
		var sizeBytes int64
		if item.Size != "" {
			sizeBytes, _ = strconv.ParseInt(string(item.Size), 10, 64)
		}
		info := CSRRepoInfo{
			FullName:   item.Name,
			GCPProject: gcpProject,
			Name:       shortName,
			URL:        item.URL,
			SizeBytes:  sizeBytes,
		}
		if info.URL == "" {
			info.URL = s.urlResolver(gcpProject, shortName)
		}
		if linked, ok := byCSRKey[gcpProject+"/"+shortName]; ok {
			info.AlreadyImported = true
			info.ImportedRepoID = linked.ID
			info.CSRWriteThroughMirror = linked.CSRWriteThroughMirror
		}
		out = append(out, info)
	}
	return out, nil
}

// ImportRepository clones all branches and tags from a Cloud Source Repository into `/tmp`,
// consolidates its objects into a single `.pack` + `.idx` pair (`git repack -ad`),
// uploads them to GCS, and commits all refs and CSR metadata to Firestore.
func (s *Service) ImportRepository(ctx context.Context, req ImportRequest) (*store.Repository, error) {
	req.OwnerEmail = strings.ToLower(strings.TrimSpace(req.OwnerEmail))
	if req.OwnerEmail == "" {
		return nil, auth.ErrUnauthenticated
	}
	req.GCPProject = strings.TrimSpace(req.GCPProject)
	req.CSRRepoName = strings.TrimSpace(req.CSRRepoName)
	if req.GCPProject == "" || req.CSRRepoName == "" {
		return nil, fmt.Errorf("%w: gcpProject and csrRepoName are required", store.ErrInvalidIdentifier)
	}
	if err := ValidateGCPProjectID(req.GCPProject); err != nil {
		return nil, err
	}
	if err := ValidateCSRRepoName(req.CSRRepoName); err != nil {
		return nil, err
	}

	targetName := strings.TrimSuffix(strings.TrimSpace(req.TargetRepoName), ".git")
	if targetName == "" {
		targetName = strings.TrimSuffix(strings.ReplaceAll(req.CSRRepoName, "/", "-"), ".git")
		for strings.Contains(targetName, "__") {
			targetName = strings.ReplaceAll(targetName, "__", "_")
		}
	}
	owner := strings.TrimSpace(req.Owner)
	if owner == "" {
		owner = req.GCPProject
	}
	if err := store.ValidateOwnerAndRepo(owner, targetName); err != nil {
		return nil, err
	}
	visibility := strings.TrimSpace(req.Visibility)
	if visibility == "" {
		visibility = store.VisibilityPrivate
	}
	desc := strings.TrimSpace(req.Description)
	if desc == "" {
		desc = fmt.Sprintf("Imported from Cloud Source Repositories (%s/%s)", req.GCPProject, req.CSRRepoName)
	}

	token, err := s.tokenProvider(ctx)
	if err != nil {
		return nil, err
	}
	sourceURL := s.urlResolver(req.GCPProject, req.CSRRepoName)
	remoteDefaultBranch := detectRemoteDefaultBranch(ctx, sourceURL, token)

	defaultBranch := "refs/heads/main"
	if remoteDefaultBranch != "" {
		defaultBranch = remoteDefaultBranch
	}

	repoID := store.RepoID(owner, targetName)
	repo := &store.Repository{
		ID:                    repoID,
		Owner:                 owner,
		OwnerEmail:            req.OwnerEmail,
		Name:                  targetName,
		Description:           desc,
		Visibility:            visibility,
		DefaultBranch:         defaultBranch,
		CSRProject:            req.GCPProject,
		CSRRepoName:           req.CSRRepoName,
		CSRWriteThroughMirror: false,
	}
	if err := s.meta.CreateRepository(ctx, repo); err != nil {
		if !errors.Is(err, store.ErrAlreadyExists) {
			return nil, fmt.Errorf("create target repository %s: %w", repoID, err)
		}
		// Repository already exists: require RoleAdmin via CheckRepoAccess AND only allow retrying an empty (generation == 0) skeleton.
		existing, _, accessErr := auth.CheckRepoAccess(ctx, s.meta, repoID, req.OwnerEmail, store.RoleAdmin)
		if accessErr != nil {
			return nil, accessErr
		}
		if existing.Generation > 0 {
			return nil, fmt.Errorf("%w: repository %s already exists and contains commits", store.ErrAlreadyExists, repoID)
		}
		if remoteDefaultBranch != "" && existing.DefaultBranch != remoteDefaultBranch {
			_, _ = s.meta.MutateRepository(ctx, repoID, func(cur *store.Repository) error {
				cur.DefaultBranch = remoteDefaultBranch
				return nil
			})
		}
	}

	// Temporarily suppress write-through mirror during the initial import flush itself.
	updatedRepo, err := s.syncMgr.WithWriteLockAndFlush(ctx, repoID, req.OwnerEmail, func(repoDir string, _ *store.Repository) error {
		if err := gitFetchAllFromCSR(ctx, repoDir, sourceURL, token); err != nil {
			return err
		}
		// Consolidate all imported objects into a single clean packfile (`git repack -ad`).
		if err := gitserver.RepackAll(ctx, repoDir); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("import csr repo %s/%s: %w", req.GCPProject, req.CSRRepoName, err)
	}

	syncedAt := time.Now().UTC()
	finalRepo, err := s.meta.MutateRepository(ctx, repoID, func(cur *store.Repository) error {
		cur.CSRProject = req.GCPProject
		cur.CSRRepoName = req.CSRRepoName
		cur.CSRWriteThroughMirror = req.EnableWriteThroughMirror
		cur.CSRLastSyncedAt = syncedAt
		cur.CSRLastSyncStatus = "imported"
		return nil
	})
	if err != nil {
		return nil, err
	}
	_ = updatedRepo
	return finalRepo, nil
}

func detectRemoteDefaultBranch(ctx context.Context, sourceURL, bearerToken string) string {
	var args []string
	if strings.TrimSpace(bearerToken) != "" {
		args = append(args, "-c", "http.extraHeader=Authorization: Bearer "+strings.TrimSpace(bearerToken))
	}
	args = append(args, "ls-remote", "--symref", sourceURL, "HEAD")
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	if err := cmd.Run(); err != nil {
		return ""
	}
	for _, line := range strings.Split(stdout.String(), "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "ref: ") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) >= 3 && fields[2] == "HEAD" && strings.HasPrefix(fields[1], "refs/heads/") {
			if err := gitserver.ValidateGitRef(fields[1]); err == nil {
				return fields[1]
			}
		}
	}
	return ""
}

func gitFetchAllFromCSR(ctx context.Context, repoDir, sourceURL, bearerToken string) error {
	var args []string
	if strings.TrimSpace(bearerToken) != "" {
		args = append(args, "-c", "http.extraHeader=Authorization: Bearer "+strings.TrimSpace(bearerToken))
	}
	args = append(args, "-C", repoDir, "fetch", "--prune", "--no-tags", sourceURL,
		"+refs/heads/*:refs/heads/*",
		"+refs/tags/*:refs/tags/*",
	)
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("git fetch from csr (%s): %w (%s)", sourceURL, err, strings.TrimSpace(stderr.String()))
	}
	return nil
}
