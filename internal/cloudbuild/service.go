package cloudbuild

import (
	"bytes"
	"context"
	"encoding/base64"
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

// BuildFetcher fetches the current state of a Cloud Build job by ID.
type BuildFetcher func(ctx context.Context, projectID, region, buildID string) (*cloudbuild.Build, error)

// ConfigureRequest holds per-repository Cloud Build trigger settings.
type ConfigureRequest struct {
	Enabled            bool     `json:"cloudBuildEnabled"`
	Region             string   `json:"cloudBuildRegion"`
	BranchRegex        string   `json:"cloudBuildBranchRegex"`
	ExcludeBranchRegex string   `json:"cloudBuildExcludeBranchRegex"`
	TagRegex           string   `json:"cloudBuildTagRegex"`
	IncludedPaths      []string `json:"cloudBuildIncludedPaths"`
	IgnoredPaths       []string `json:"cloudBuildIgnoredPaths"`
	ConfigPath         string   `json:"cloudBuildConfigPath"`
	ServiceAccount     string   `json:"cloudBuildServiceAccount"`
}

// Service triggers Google Cloud Build pipelines on git push for non-CSR-mirror repositories.
type Service struct {
	meta      store.MetadataStore
	syncMgr   *store.SyncManager
	opts      Options
	submitter BuildSubmitter
	fetcher   BuildFetcher
}

// NewService creates a Cloud Build trigger service. If `submitter` is nil, the real
// `google.golang.org/api/cloudbuild/v1` client using Application Default Credentials is used.
func NewService(meta store.MetadataStore, syncMgr *store.SyncManager, opts Options, submitter BuildSubmitter) *Service {
	return NewServiceWithFetcher(meta, syncMgr, opts, submitter, nil)
}

// NewServiceWithFetcher creates a Cloud Build trigger service with an optional custom BuildFetcher for testing.
func NewServiceWithFetcher(meta store.MetadataStore, syncMgr *store.SyncManager, opts Options, submitter BuildSubmitter, fetcher BuildFetcher) *Service {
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
	if fetcher == nil && opts.GCPProjectID != "" {
		fetcher = defaultBuildFetcher
	}

	return &Service{
		meta:      meta,
		syncMgr:   syncMgr,
		opts:      opts,
		submitter: submitter,
		fetcher:   fetcher,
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

func defaultBuildFetcher(ctx context.Context, projectID, region, buildID string) (*cloudbuild.Build, error) {
	if projectID == "" || buildID == "" {
		return nil, errors.New("projectID and buildID are required")
	}
	svc, err := cloudbuild.NewService(ctx)
	if err != nil {
		return nil, fmt.Errorf("init cloudbuild client: %w", err)
	}
	name := fmt.Sprintf("projects/%s/locations/%s/builds/%s", projectID, region, buildID)
	return svc.Projects.Locations.Builds.Get(name).Context(ctx).Do()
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

	excludeBranchRegex := strings.TrimSpace(req.ExcludeBranchRegex)
	if excludeBranchRegex != "" {
		if _, err := regexp.Compile(excludeBranchRegex); err != nil {
			return nil, fmt.Errorf("invalid cloudBuildExcludeBranchRegex: %w", err)
		}
	}

	tagRegex := strings.TrimSpace(req.TagRegex)
	if tagRegex != "" {
		if _, err := regexp.Compile(tagRegex); err != nil {
			return nil, fmt.Errorf("invalid cloudBuildTagRegex: %w", err)
		}
	}

	includedPaths := cleanGlobList(req.IncludedPaths)
	ignoredPaths := cleanGlobList(req.IgnoredPaths)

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
		cur.CloudBuildExcludeBranchRegex = excludeBranchRegex
		cur.CloudBuildTagRegex = tagRegex
		cur.CloudBuildIncludedPaths = includedPaths
		cur.CloudBuildIgnoredPaths = ignoredPaths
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

// HandlePostReceive inspects pushed branch and tag updates and triggers Cloud Build when enabled.
func (s *Service) HandlePostReceive(ctx context.Context, repo *store.Repository, repoDir, pusherEmail string, updates []store.RefUpdate) {
	if repo == nil || !repo.CloudBuildEnabled {
		return
	}
	branchRe, err := compileOptionalRegex(repo.CloudBuildBranchRegex)
	if err != nil {
		s.recordStatus(ctx, repo.ID, "", fmt.Sprintf("error: invalid branch regex: %v", err))
		return
	}
	excludeBranchRe, err := compileOptionalRegex(repo.CloudBuildExcludeBranchRegex)
	if err != nil {
		s.recordStatus(ctx, repo.ID, "", fmt.Sprintf("error: invalid exclude branch regex: %v", err))
		return
	}
	tagRe, err := compileOptionalRegex(repo.CloudBuildTagRegex)
	if err != nil {
		s.recordStatus(ctx, repo.ID, "", fmt.Sprintf("error: invalid tag regex: %v", err))
		return
	}

	for _, u := range updates {
		if u.NewSHA == "" || u.NewSHA == zeroSHA {
			continue
		}

		var refLabel string
		var isTag bool
		switch {
		case strings.HasPrefix(u.RefName, "refs/heads/"):
			branch := strings.TrimPrefix(u.RefName, "refs/heads/")
			if branchRe != nil && !branchRe.MatchString(branch) {
				continue
			}
			if excludeBranchRe != nil && excludeBranchRe.MatchString(branch) {
				continue
			}
			refLabel = branch
		case strings.HasPrefix(u.RefName, "refs/tags/"):
			if tagRe == nil {
				continue
			}
			tag := strings.TrimPrefix(u.RefName, "refs/tags/")
			if !tagRe.MatchString(tag) {
				continue
			}
			refLabel = tag
			isTag = true
		default:
			continue
		}

		if shouldSkipCIByCommitMessage(ctx, repoDir, u.NewSHA) {
			s.recordStatus(ctx, repo.ID, "", fmt.Sprintf("skipped: [skip ci] in %s", refLabel))
			continue
		}

		if !isTag && (len(repo.CloudBuildIncludedPaths) > 0 || len(repo.CloudBuildIgnoredPaths) > 0) {
			changed, diffErr := changedFilesForUpdate(ctx, repoDir, u.OldSHA, u.NewSHA)
			if diffErr == nil && !matchesPathFilters(changed, repo.CloudBuildIncludedPaths, repo.CloudBuildIgnoredPaths) {
				s.recordStatus(ctx, repo.ID, "", fmt.Sprintf("skipped: path filter on %s", refLabel))
				continue
			}
		}

		if _, err := s.triggerForCommit(ctx, repo, repoDir, refLabel, isTag, u.NewSHA, pusherEmail); err != nil {
			slog.WarnContext(ctx, "cloudbuild trigger failed",
				slog.String("repoId", repo.ID),
				slog.String("ref", refLabel),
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

	return s.triggerForCommit(ctx, repo, repoDir, targetBranch, false, sha, actorEmail)
}

// ListBuilds returns recent Cloud Build runs for a repository, refreshing any non-terminal runs on-demand.
func (s *Service) ListBuilds(ctx context.Context, repoID, branch, commitSHA string, limit int) ([]*store.BuildRun, error) {
	runs, err := s.meta.ListBuildRuns(ctx, repoID, branch, commitSHA, limit)
	if err != nil {
		return nil, err
	}
	if s.fetcher != nil {
		for i, r := range runs {
			if !isTerminalStatus(r.Status) && time.Since(r.UpdatedAt) > 5*time.Second {
				if refreshed, refErr := s.RefreshBuildRun(ctx, repoID, r); refErr == nil && refreshed != nil {
					runs[i] = refreshed
				}
			}
		}
	}
	return runs, nil
}

// RefreshBuildRun queries Cloud Build for the latest status of `run` and persists updates.
func (s *Service) RefreshBuildRun(ctx context.Context, repoID string, run *store.BuildRun) (*store.BuildRun, error) {
	if s.fetcher == nil || run == nil || run.ID == "" {
		return run, nil
	}
	region := run.Region
	if region == "" {
		region = s.opts.DefaultRegion
	}
	cb, err := s.fetcher(ctx, s.opts.GCPProjectID, region, run.ID)
	if err != nil || cb == nil {
		return run, err
	}
	return s.applyRemoteBuildState(ctx, repoID, run, cb)
}

// HandlePubSubPush processes a Cloud Build `cloud-builds` Pub/Sub push notification.
func (s *Service) HandlePubSubPush(ctx context.Context, body []byte) (*store.BuildRun, error) {
	var envelope struct {
		Message struct {
			Data       string            `json:"data"`
			Attributes map[string]string `json:"attributes"`
		} `json:"message"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil {
		return nil, fmt.Errorf("invalid pubsub envelope: %w", err)
	}
	if envelope.Message.Data == "" {
		return nil, errors.New("pubsub message data is empty")
	}
	decoded, err := base64.StdEncoding.DecodeString(envelope.Message.Data)
	if err != nil {
		return nil, fmt.Errorf("decode pubsub data: %w", err)
	}
	var cb cloudbuild.Build
	if err := json.Unmarshal(decoded, &cb); err != nil {
		return nil, fmt.Errorf("unmarshal cloudbuild payload: %w", err)
	}
	if cb.Id == "" {
		return nil, errors.New("cloudbuild payload missing id")
	}
	repoID := ""
	if cb.Substitutions != nil {
		repoID = strings.TrimSpace(cb.Substitutions["_REPO_ID"])
	}
	if repoID == "" {
		return nil, nil
	}

	existing, err := s.meta.GetBuildRun(ctx, repoID, cb.Id)
	if err != nil {
		if !errors.Is(err, store.ErrNotFound) {
			return nil, err
		}
		existing = &store.BuildRun{
			ID:        cb.Id,
			RepoID:    repoID,
			Branch:    cb.Substitutions["_BRANCH_NAME"],
			CommitSHA: cb.Substitutions["_COMMIT_SHA"],
			PusherEmail: cb.Substitutions["_PUSHER"],
			CreatedAt: time.Now().UTC(),
		}
	}
	return s.applyRemoteBuildState(ctx, repoID, existing, &cb)
}

func (s *Service) applyRemoteBuildState(ctx context.Context, repoID string, run *store.BuildRun, cb *cloudbuild.Build) (*store.BuildRun, error) {
	now := time.Now().UTC()
	updated := *run
	if cb.Status != "" {
		updated.Status = cb.Status
	}
	if cb.LogUrl != "" {
		updated.LogURL = cb.LogUrl
	}
	updated.UpdatedAt = now
	if isTerminalStatus(updated.Status) && updated.FinishedAt.IsZero() {
		updated.FinishedAt = now
	}
	if err := s.meta.UpsertBuildRun(ctx, repoID, &updated); err != nil {
		return nil, err
	}
	s.recordStatus(ctx, repoID, updated.ID, updated.Status)
	return &updated, nil
}

func (s *Service) triggerForCommit(ctx context.Context, repo *store.Repository, repoDir, refLabel string, isTag bool, commitSHA, actorEmail string) (string, error) {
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
		s.recordStatus(ctx, repo.ID, "", fmt.Sprintf("skipped: %s not found on %s", cfgPath, refLabel))
		return "", nil
	}

	build, err := ParseCloudBuildYAML(rawYAML)
	if err != nil {
		msg := fmt.Sprintf("error: parse %s: %v", cfgPath, err)
		s.recordStatus(ctx, repo.ID, "", msg)
		return "", err
	}

	s.prepareBuildForIAP(build, repo, refLabel, isTag, commitSHA, actorEmail)

	region := strings.TrimSpace(repo.CloudBuildRegion)
	if region == "" {
		region = s.opts.DefaultRegion
	}

	buildID, err := s.submitter(ctx, s.opts.GCPProjectID, region, build)
	if err != nil {
		s.recordStatus(ctx, repo.ID, "", fmt.Sprintf("error: %v", err))
		return "", err
	}

	now := time.Now().UTC()
	run := &store.BuildRun{
		ID:          buildID,
		RepoID:      repo.ID,
		CommitSHA:   commitSHA,
		Branch:      refLabel,
		PusherEmail: actorEmail,
		Region:      region,
		Status:      store.BuildStatusQueued,
		LogURL:      buildLogURL(s.opts.GCPProjectID, region, buildID),
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	_ = s.meta.UpsertBuildRun(ctx, repo.ID, run)
	s.recordStatus(ctx, repo.ID, buildID, store.BuildStatusQueued)

	if s.fetcher != nil {
		s.startStatusPoller(repo.ID, run)
	}
	return buildID, nil
}

func (s *Service) startStatusPoller(repoID string, initial *store.BuildRun) {
	go func() {
		defer func() { _ = recover() }()
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
		defer cancel()

		current := initial
		delays := []time.Duration{5 * time.Second, 10 * time.Second, 15 * time.Second, 30 * time.Second}
		for attempt := 0; attempt < 30; attempt++ {
			wait := delays[len(delays)-1]
			if attempt < len(delays) {
				wait = delays[attempt]
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(wait):
			}
			refreshed, err := s.RefreshBuildRun(ctx, repoID, current)
			if err == nil && refreshed != nil {
				current = refreshed
				if isTerminalStatus(current.Status) {
					return
				}
			}
		}
	}()
}

func (s *Service) prepareBuildForIAP(build *cloudbuild.Build, repo *store.Repository, refLabel string, isTag bool, commitSHA, actorEmail string) {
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
		"_BRANCH_NAME":        refLabel,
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
	if isTag {
		subs["_TAG_NAME"] = refLabel
	}
	for k, v := range subs {
		if _, exists := build.Substitutions[k]; !exists {
			build.Substitutions[k] = v
		}
	}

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

func shouldSkipCIByCommitMessage(ctx context.Context, repoDir, sha string) bool {
	if strings.TrimSpace(repoDir) == "" || sha == "" {
		return false
	}
	cmd := exec.CommandContext(ctx, "git", "-C", repoDir, "log", "-1", "--format=%B", sha)
	out, err := cmd.Output()
	if err != nil {
		return false
	}
	lower := strings.ToLower(string(out))
	return strings.Contains(lower, "[skip ci]") || strings.Contains(lower, "[ci skip]")
}

func changedFilesForUpdate(ctx context.Context, repoDir, oldSHA, newSHA string) ([]string, error) {
	if strings.TrimSpace(repoDir) == "" || newSHA == "" {
		return nil, errors.New("missing repoDir or newSHA")
	}
	var args []string
	if oldSHA == "" || oldSHA == zeroSHA {
		args = []string{"-C", repoDir, "diff-tree", "--root", "--no-commit-id", "--name-only", "-r", newSHA}
	} else {
		args = []string{"-C", repoDir, "diff-tree", "--no-commit-id", "--name-only", "-r", oldSHA, newSHA}
	}
	out, err := exec.CommandContext(ctx, "git", args...).Output()
	if err != nil {
		return nil, err
	}
	var files []string
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			files = append(files, line)
		}
	}
	return files, nil
}

func matchesPathFilters(changedFiles, included, ignored []string) bool {
	if len(changedFiles) == 0 {
		return len(included) == 0
	}
	for _, f := range changedFiles {
		if matchesAnyGlob(f, ignored) {
			continue
		}
		if len(included) == 0 || matchesAnyGlob(f, included) {
			return true
		}
	}
	return false
}

func matchesAnyGlob(filePath string, patterns []string) bool {
	for _, p := range patterns {
		if matchGlobPath(p, filePath) {
			return true
		}
	}
	return false
}

func matchGlobPath(pattern, filePath string) bool {
	pattern = strings.TrimPrefix(strings.TrimSpace(pattern), "/")
	filePath = strings.TrimPrefix(strings.TrimSpace(filePath), "/")
	if pattern == "" {
		return false
	}
	if strings.HasSuffix(pattern, "/**") {
		prefix := strings.TrimSuffix(pattern, "/**")
		return filePath == prefix || strings.HasPrefix(filePath, prefix+"/")
	}
	if strings.HasPrefix(pattern, "**/") {
		suffix := strings.TrimPrefix(pattern, "**/")
		if ok, _ := path.Match(suffix, path.Base(filePath)); ok {
			return true
		}
	}
	ok, _ := path.Match(pattern, filePath)
	return ok
}

func cleanGlobList(raw []string) []string {
	var out []string
	for _, item := range raw {
		item = strings.TrimSpace(item)
		if item != "" {
			out = append(out, item)
		}
	}
	return out
}

func compileOptionalRegex(raw string) (*regexp.Regexp, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, nil
	}
	return regexp.Compile(trimmed)
}

func isTerminalStatus(status string) bool {
	switch status {
	case store.BuildStatusSuccess, store.BuildStatusFailure, store.BuildStatusInternalError, store.BuildStatusTimeout, store.BuildStatusCancelled:
		return true
	default:
		return false
	}
}

func buildLogURL(projectID, region, buildID string) string {
	if projectID == "" || buildID == "" {
		return ""
	}
	if region == "" {
		region = "global"
	}
	return fmt.Sprintf("https://console.cloud.google.com/cloud-build/builds;region=%s/%s?project=%s", region, buildID, projectID)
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
