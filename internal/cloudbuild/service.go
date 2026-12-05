package cloudbuild

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os/exec"
	"path"
	"regexp"
	"strings"
	"time"

	"github.com/gabihodoroaga/jynko-git-server/internal/store"
	"github.com/goccy/go-yaml"
	"google.golang.org/api/cloudbuild/v1"
)

const (
	defaultRegion     = "europe-west3"
	defaultConfigPath = "cloudbuild.yaml"
	zeroSHA           = "0000000000000000000000000000000000000000"
)

// Options configures the Cloud Build integration service.
type Options struct {
	GCPProjectID          string
	DefaultRegion         string
	DefaultServiceAccount string
	BaseURL               string // Public Cloud Run URL, e.g. https://jynko-git-server-prd-xxx.a.run.app
	IAPAudience           string // Pattern A OIDC audience (defaults to BaseURL when empty)
}

// BuildSubmitter submits a Cloud Build definition and returns the created build ID.
type BuildSubmitter func(ctx context.Context, projectID, region string, build *cloudbuild.Build) (string, error)

// ConfigureRequest holds per-repository Cloud Build trigger settings.
type ConfigureRequest struct {
	Enabled        bool   `json:"cloudBuildEnabled"`
	Region         string `json:"cloudBuildRegion"`
	BranchRegex    string `json:"cloudBuildBranchRegex"`
	ConfigPath     string `json:"cloudBuildConfigPath"`
	ServiceAccount string `json:"cloudBuildServiceAccount"`
}

// Service triggers Google Cloud Build pipelines on git push for non-CSR-mirror repositories.
type Service struct {
	meta      store.MetadataStore
	syncMgr   *store.SyncManager
	opts      Options
	submitter BuildSubmitter
}

// NewService creates a Cloud Build trigger service. If `submitter` is nil, the real
// `google.golang.org/api/cloudbuild/v1` client using Application Default Credentials is used.
func NewService(meta store.MetadataStore, syncMgr *store.SyncManager, opts Options, submitter BuildSubmitter) *Service {
	opts.GCPProjectID = strings.TrimSpace(opts.GCPProjectID)
	opts.DefaultRegion = strings.TrimSpace(opts.DefaultRegion)
	if opts.DefaultRegion == "" {
		opts.DefaultRegion = defaultRegion
	}
	opts.DefaultServiceAccount = strings.TrimSpace(opts.DefaultServiceAccount)
	opts.BaseURL = strings.TrimRight(strings.TrimSpace(opts.BaseURL), "/")
	opts.IAPAudience = strings.TrimSpace(opts.IAPAudience)
	if opts.IAPAudience == "" {
		opts.IAPAudience = opts.BaseURL
	}

	if submitter == nil {
		submitter = defaultBuildSubmitter
	}

	return &Service{
		meta:      meta,
		syncMgr:   syncMgr,
		opts:      opts,
		submitter: submitter,
	}
}

func defaultBuildSubmitter(ctx context.Context, projectID, region string, build *cloudbuild.Build) (string, error) {
	if projectID == "" {
		return "", errors.New("GCP_PROJECT_ID is required to submit Cloud Build jobs")
	}
	svc, err := cloudbuild.NewService(ctx)
	if err != nil {
		return "", fmt.Errorf("init cloudbuild client: %w", err)
	}
	parent := fmt.Sprintf("projects/%s/locations/%s", projectID, region)
	op, err := svc.Projects.Locations.Builds.Create(parent, build).Context(ctx).Do()
	if err != nil {
		return "", fmt.Errorf("cloudbuild create (%s): %w", parent, err)
	}
	if op.Metadata != nil {
		var meta struct {
			Build struct {
				ID string `json:"id"`
			} `json:"build"`
		}
		if err := json.Unmarshal(op.Metadata, &meta); err == nil && meta.Build.ID != "" {
			return meta.Build.ID, nil
		}
	}
	return op.Name, nil
}

// EffectiveServiceAccount returns the Cloud Build service account email for `repo`,
// falling back to the server-wide default when the repository does not specify one.
func (s *Service) EffectiveServiceAccount(repo *store.Repository) string {
	if repo != nil && strings.TrimSpace(repo.CloudBuildServiceAccount) != "" {
		return strings.TrimSpace(repo.CloudBuildServiceAccount)
	}
	return s.opts.DefaultServiceAccount
}

// Configure validates and persists Cloud Build trigger settings on a repository.
func (s *Service) Configure(ctx context.Context, repoID string, req ConfigureRequest) (*store.Repository, error) {
	region := strings.TrimSpace(req.Region)
	if region == "" {
		region = s.opts.DefaultRegion
	}
	if !isValidRegion(region) {
		return nil, fmt.Errorf("invalid cloudBuildRegion %q", region)
	}

	branchRegex := strings.TrimSpace(req.BranchRegex)
	if branchRegex != "" {
		if _, err := regexp.Compile(branchRegex); err != nil {
			return nil, fmt.Errorf("invalid cloudBuildBranchRegex: %w", err)
		}
	}

	cfgPath := cleanConfigPath(req.ConfigPath)
	if cfgPath == "" {
		return nil, fmt.Errorf("invalid cloudBuildConfigPath %q", req.ConfigPath)
	}

	sa := strings.TrimSpace(req.ServiceAccount)
	if sa != "" && !strings.Contains(sa, "@") {
		return nil, fmt.Errorf("cloudBuildServiceAccount must be a service account email")
	}

	updated, err := s.meta.MutateRepository(ctx, repoID, func(cur *store.Repository) error {
		cur.CloudBuildEnabled = req.Enabled
		cur.CloudBuildRegion = region
		cur.CloudBuildBranchRegex = branchRegex
		cur.CloudBuildConfigPath = cfgPath
		cur.CloudBuildServiceAccount = sa
		return nil
	})
	if err != nil {
		return nil, err
	}
	if req.Enabled {
		if effectiveSA := strings.ToLower(strings.TrimSpace(s.EffectiveServiceAccount(updated))); effectiveSA != "" {
			if _, colErr := s.meta.GetCollaborator(ctx, repoID, effectiveSA); errors.Is(colErr, store.ErrNotFound) {
				_ = s.meta.SetCollaborator(ctx, repoID, &store.Collaborator{
					Email:   effectiveSA,
					Role:    store.RoleRead,
					AddedAt: time.Now().UTC(),
				})
			}
		}
	}
	return updated, nil
}

// HandlePostReceive inspects pushed branch updates and triggers Cloud Build when enabled.
func (s *Service) HandlePostReceive(ctx context.Context, repo *store.Repository, repoDir, pusherEmail string, updates []store.RefUpdate) {
	if repo == nil || !repo.CloudBuildEnabled {
		return
	}
	var branchRe *regexp.Regexp
	if strings.TrimSpace(repo.CloudBuildBranchRegex) != "" {
		var err error
		branchRe, err = regexp.Compile(strings.TrimSpace(repo.CloudBuildBranchRegex))
		if err != nil {
			s.recordStatus(ctx, repo.ID, "", fmt.Sprintf("error: invalid branch regex: %v", err))
			return
		}
	}

	for _, u := range updates {
		if !strings.HasPrefix(u.RefName, "refs/heads/") {
			continue
		}
		if u.NewSHA == "" || u.NewSHA == zeroSHA {
			continue
		}
		branch := strings.TrimPrefix(u.RefName, "refs/heads/")
		if branchRe != nil && !branchRe.MatchString(branch) {
			continue
		}
		if _, err := s.triggerForCommit(ctx, repo, repoDir, branch, u.NewSHA, pusherEmail); err != nil {
			slog.WarnContext(ctx, "cloudbuild trigger failed",
				slog.String("repoId", repo.ID),
				slog.String("branch", branch),
				slog.String("sha", u.NewSHA),
				slog.Any("error", err),
			)
		}
	}
}

// TriggerBranch manually triggers a Cloud Build run for the specified branch (or default branch if empty).
func (s *Service) TriggerBranch(ctx context.Context, repoID, branch, actorEmail string) (string, error) {
	if s.syncMgr == nil {
		return "", errors.New("sync manager is not configured")
	}
	repoDir, repo, release, err := s.syncMgr.HydrateRepo(ctx, repoID)
	if err != nil {
		return "", err
	}
	defer release()

	if !repo.CloudBuildEnabled {
		return "", errors.New("Cloud Build is not enabled on this repository")
	}

	refs, err := s.meta.GetRefs(ctx, repoID)
	if err != nil {
		return "", err
	}
	targetBranch := strings.TrimSpace(branch)
	if targetBranch == "" {
		targetBranch = strings.TrimPrefix(store.SelectDefaultBranch(repo.DefaultBranch, refs), "refs/heads/")
	}
	targetBranch = strings.TrimPrefix(targetBranch, "refs/heads/")
	sha, ok := refs["refs/heads/"+targetBranch]
	if !ok || sha == "" {
		return "", fmt.Errorf("branch %q not found", targetBranch)
	}

	return s.triggerForCommit(ctx, repo, repoDir, targetBranch, sha, actorEmail)
}

func (s *Service) triggerForCommit(ctx context.Context, repo *store.Repository, repoDir, branch, commitSHA, actorEmail string) (string, error) {
	cfgPath := cleanConfigPath(repo.CloudBuildConfigPath)
	if cfgPath == "" {
		cfgPath = defaultConfigPath
	}

	rawYAML, found, err := readFileAtCommit(ctx, repoDir, commitSHA, cfgPath)
	if err != nil {
		msg := fmt.Sprintf("error: read %s: %v", cfgPath, err)
		s.recordStatus(ctx, repo.ID, "", msg)
		return "", err
	}
	if !found {
		s.recordStatus(ctx, repo.ID, "", fmt.Sprintf("skipped: %s not found on %s", cfgPath, branch))
		return "", nil
	}

	build, err := ParseCloudBuildYAML(rawYAML)
	if err != nil {
		msg := fmt.Sprintf("error: parse %s: %v", cfgPath, err)
		s.recordStatus(ctx, repo.ID, "", msg)
		return "", err
	}

	s.prepareBuildForIAP(build, repo, branch, commitSHA, actorEmail)

	region := strings.TrimSpace(repo.CloudBuildRegion)
	if region == "" {
		region = s.opts.DefaultRegion
	}

	buildID, err := s.submitter(ctx, s.opts.GCPProjectID, region, build)
	if err != nil {
		s.recordStatus(ctx, repo.ID, "", fmt.Sprintf("error: %v", err))
		return "", err
	}

	s.recordStatus(ctx, repo.ID, buildID, "triggered")
	return buildID, nil
}

func (s *Service) prepareBuildForIAP(build *cloudbuild.Build, repo *store.Repository, branch, commitSHA, actorEmail string) {
	baseURL := s.opts.BaseURL
	gitURL := fmt.Sprintf("%s/git/%s/%s.git", baseURL, repo.Owner, repo.Name)
	if baseURL == "" {
		gitURL = fmt.Sprintf("/git/%s/%s.git", repo.Owner, repo.Name)
	}

	iapAud := s.opts.IAPAudience
	if iapAud == "" {
		iapAud = baseURL
	}

	shortSHA := commitSHA
	if len(shortSHA) > 7 {
		shortSHA = shortSHA[:7]
	}

	if build.Substitutions == nil {
		build.Substitutions = make(map[string]string)
	}
	subs := map[string]string{
		"_BRANCH_NAME":        branch,
		"_COMMIT_SHA":         commitSHA,
		"_SHORT_SHA":          shortSHA,
		"_REPO_NAME":          repo.Name,
		"_REPO_ID":            repo.ID,
		"_OWNER":              repo.Owner,
		"_PUSHER":             actorEmail,
		"_JYNKO_BASE_URL":     baseURL,
		"_JYNKO_GIT_URL":      gitURL,
		"_JYNKO_IAP_AUDIENCE": iapAud,
	}
	for k, v := range subs {
		if _, exists := build.Substitutions[k]; !exists {
			build.Substitutions[k] = v
		}
	}

	// Prepend an IAP-authenticated git clone step using the Cloud Build SA's OIDC identity token.
	cloneScript := strings.Join([]string{
		"set -eu",
		`TOKEN=$$(curl -s -f -H "Metadata-Flavor: Google" "http://metadata.google.internal/computeMetadata/v1/instance/service-accounts/default/identity?audience=${_JYNKO_IAP_AUDIENCE}")`,
		`git config --global "http.${_JYNKO_BASE_URL}/.extraHeader" "Authorization: Bearer $${TOKEN}"`,
		"git init .",
		`git remote add origin "${_JYNKO_GIT_URL}"`,
		`git fetch --depth=1 origin "${_COMMIT_SHA}"`,
		`git checkout --detach "${_COMMIT_SHA}"`,
	}, "\n")

	cloneStep := &cloudbuild.BuildStep{
		Id:         "jynko-clone",
		Name:       "gcr.io/cloud-builders/git",
		Entrypoint: "sh",
		Args:       []string{"-c", cloneScript},
	}
	build.Steps = append([]*cloudbuild.BuildStep{cloneStep}, build.Steps...)

	sa := s.EffectiveServiceAccount(repo)
	if sa != "" && build.ServiceAccount == "" && s.opts.GCPProjectID != "" {
		if strings.HasPrefix(sa, "projects/") {
			build.ServiceAccount = sa
		} else {
			build.ServiceAccount = fmt.Sprintf("projects/%s/serviceAccounts/%s", s.opts.GCPProjectID, sa)
		}
	}

	// Cloud Build requires CLOUD_LOGGING_ONLY (or a custom LogsBucket) when ServiceAccount is specified.
	if build.ServiceAccount != "" && build.LogsBucket == "" {
		if build.Options == nil {
			build.Options = &cloudbuild.BuildOptions{}
		}
		if build.Options.Logging == "" {
			build.Options.Logging = "CLOUD_LOGGING_ONLY"
		}
	}
}

// ParseCloudBuildYAML converts a `cloudbuild.yaml` document into a `cloudbuild.Build` struct.
func ParseCloudBuildYAML(raw []byte) (*cloudbuild.Build, error) {
	jsonBytes, err := yaml.YAMLToJSON(raw)
	if err != nil {
		return nil, fmt.Errorf("yaml to json: %w", err)
	}
	var build cloudbuild.Build
	if err := json.Unmarshal(jsonBytes, &build); err != nil {
		return nil, fmt.Errorf("unmarshal build: %w", err)
	}
	if len(build.Steps) == 0 {
		return nil, errors.New("cloudbuild.yaml must define at least one step")
	}
	return &build, nil
}

func readFileAtCommit(ctx context.Context, repoDir, sha, filePath string) ([]byte, bool, error) {
	if strings.TrimSpace(repoDir) == "" {
		return nil, false, errors.New("repoDir is empty")
	}
	spec := fmt.Sprintf("%s:%s", sha, filePath)
	cmd := exec.CommandContext(ctx, "git", "-C", repoDir, "show", spec)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		errText := strings.ToLower(stderr.String())
		if strings.Contains(errText, "does not exist") || strings.Contains(errText, "exists on disk, but not in") || strings.Contains(errText, "path") {
			return nil, false, nil
		}
		return nil, false, fmt.Errorf("git show %s: %w (%s)", spec, err, strings.TrimSpace(stderr.String()))
	}
	return stdout.Bytes(), true, nil
}

func (s *Service) recordStatus(ctx context.Context, repoID, buildID, status string) {
	now := time.Now().UTC()
	_, _ = s.meta.MutateRepository(ctx, repoID, func(cur *store.Repository) error {
		cur.CloudBuildLastTriggeredAt = now
		if buildID != "" {
			cur.CloudBuildLastBuildID = buildID
		}
		cur.CloudBuildLastStatus = status
		return nil
	})
}

func cleanConfigPath(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return defaultConfigPath
	}
	if strings.HasPrefix(trimmed, "/") || strings.Contains(trimmed, "\\") {
		return ""
	}
	cleaned := path.Clean(trimmed)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return ""
	}
	return cleaned
}

func isValidRegion(region string) bool {
	if region == "" {
		return false
	}
	for _, r := range region {
		if !((r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-') {
			return false
		}
	}
	return true
}
