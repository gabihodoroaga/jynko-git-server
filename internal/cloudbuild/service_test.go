package cloudbuild

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gabihodoroaga/jynko-git-server/internal/store"
	"google.golang.org/api/cloudbuild/v1"
)

func initTestBareRepoWithFiles(t *testing.T, branch, commitMsg string, files map[string]string) (string, string, string) {
	t.Helper()
	tmp := t.TempDir()
	work := filepath.Join(tmp, "work")
	bare := filepath.Join(tmp, "bare.git")

	run := func(dir string, args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Tester",
			"GIT_AUTHOR_EMAIL=tester@company.com",
			"GIT_COMMITTER_NAME=Tester",
			"GIT_COMMITTER_EMAIL=tester@company.com",
		)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
		}
		return strings.TrimSpace(string(out))
	}

	run(tmp, "init", "--bare", bare)
	run(tmp, "init", work)
	run(work, "checkout", "-b", branch)
	for rel, content := range files {
		full := filepath.Join(work, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	run(work, "add", ".")
	run(work, "commit", "-m", commitMsg)
	sha1 := run(work, "rev-parse", "HEAD")
	run(work, "remote", "add", "origin", bare)
	run(work, "push", "origin", branch)
	return bare, work, sha1
}

func TestHandlePostReceive_TriggersAndPrependsIAPClone(t *testing.T) {
	ctx := context.Background()
	meta := store.NewMemoryStore()
	repo := &store.Repository{
		ID:                           "alice__svc",
		Owner:                        "alice",
		OwnerEmail:                   "alice@company.com",
		Name:                         "svc",
		Visibility:                   store.VisibilityPrivate,
		DefaultBranch:                "refs/heads/main",
		CloudBuildEnabled:            true,
		CloudBuildRegion:             "europe-west3",
		CloudBuildBranchRegex:        "^(main|feat/.*)$",
		CloudBuildExcludeBranchRegex: "^feat/wip-.*$",
		CloudBuildConfigPath:         "cloudbuild.yaml",
	}
	if err := meta.CreateRepository(ctx, repo); err != nil {
		t.Fatal(err)
	}

	bareDir, _, sha := initTestBareRepoWithFiles(t, "feat/ci", "feat: initial", map[string]string{
		"cloudbuild.yaml": "steps:\n  - name: 'golang:1.23'\n    args: ['go', 'test', './...']\n",
	})

	var capturedProject, capturedRegion string
	var capturedBuild *cloudbuild.Build
	svc := NewService(meta, nil, Options{
		GCPProjectID:          "my-gcp-proj",
		DefaultRegion:         "europe-west3",
		DefaultServiceAccount: "jynko-git-build@my-gcp-proj.iam.gserviceaccount.com",
		BaseURL:               "https://jynko-git-server-prd-abc.a.run.app",
	}, func(_ context.Context, projectID, region string, build *cloudbuild.Build) (string, error) {
		capturedProject = projectID
		capturedRegion = region
		capturedBuild = build
		return "build-12345", nil
	})

	// Ignored updates: tag push, branch deletion, non-matching branch, excluded branch
	svc.HandlePostReceive(ctx, repo, bareDir, "alice@company.com", []store.RefUpdate{
		{RefName: "refs/tags/v1.0.0", NewSHA: sha},
		{RefName: "refs/heads/main", NewSHA: zeroSHA},
		{RefName: "refs/heads/chore/ignored", NewSHA: sha},
		{RefName: "refs/heads/feat/wip-1", NewSHA: sha},
		{RefName: "refs/heads/feat/ci", NewSHA: sha},
	})

	if capturedBuild == nil {
		t.Fatal("expected Cloud Build to be triggered")
	}
	if capturedProject != "my-gcp-proj" || capturedRegion != "europe-west3" {
		t.Fatalf("unexpected project/region: %s / %s", capturedProject, capturedRegion)
	}
	if len(capturedBuild.Steps) != 2 || capturedBuild.Steps[0].Id != "jynko-clone" {
		t.Fatalf("expected jynko-clone + 1 step, got %+v", capturedBuild.Steps)
	}
	if !strings.Contains(capturedBuild.Steps[0].Args[1], "$${TOKEN}") {
		t.Fatalf("expected escaped $${TOKEN} in clone script")
	}
	if capturedBuild.Substitutions["_BRANCH_NAME"] != "feat/ci" || capturedBuild.Substitutions["_COMMIT_SHA"] != sha {
		t.Fatalf("unexpected substitutions: %+v", capturedBuild.Substitutions)
	}

	runs, err := meta.ListBuildRuns(ctx, repo.ID, "", sha, 10)
	if err != nil || len(runs) != 1 || runs[0].Status != store.BuildStatusQueued || runs[0].ID != "build-12345" {
		t.Fatalf("expected BuildRun persisted as QUEUED, got %+v (err=%v)", runs, err)
	}
}

func TestHandlePostReceive_PathFiltersAndSkipCI(t *testing.T) {
	ctx := context.Background()
	meta := store.NewMemoryStore()
	repo := &store.Repository{
		ID:                      "alice__mono",
		Owner:                   "alice",
		Name:                    "mono",
		CloudBuildEnabled:       true,
		CloudBuildIncludedPaths: []string{"services/api/**"},
		CloudBuildIgnoredPaths:  []string{"**/*.md"},
	}
	_ = meta.CreateRepository(ctx, repo)

	bareDir, workDir, sha1 := initTestBareRepoWithFiles(t, "main", "feat: init", map[string]string{
		"cloudbuild.yaml":         "steps:\n  - name: 'alpine'\n    args: ['echo', 'ok']\n",
		"services/api/handler.go": "package api\n",
	})

	runGit := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = workDir
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=T", "GIT_AUTHOR_EMAIL=t@c.com", "GIT_COMMITTER_NAME=T", "GIT_COMMITTER_EMAIL=t@c.com")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}

	// Commit 2: only docs changed -> should be skipped by path filter
	_ = os.WriteFile(filepath.Join(workDir, "services/api/README.md"), []byte("docs"), 0o644)
	runGit("add", ".")
	runGit("commit", "-m", "docs: update readme")
	sha2 := runGit("rev-parse", "HEAD")
	runGit("push", "origin", "main")

	// Commit 3: code changed but [skip ci] -> should be skipped
	_ = os.WriteFile(filepath.Join(workDir, "services/api/handler.go"), []byte("package api\n// v2\n"), 0o644)
	runGit("add", ".")
	runGit("commit", "-m", "chore: bump [skip ci]")
	sha3 := runGit("rev-parse", "HEAD")
	runGit("push", "origin", "main")

	triggers := 0
	svc := NewService(meta, nil, Options{GCPProjectID: "proj"}, func(_ context.Context, _, _ string, _ *cloudbuild.Build) (string, error) {
		triggers++
		return "b-1", nil
	})

	svc.HandlePostReceive(ctx, repo, bareDir, "alice@company.com", []store.RefUpdate{
		{RefName: "refs/heads/main", OldSHA: sha1, NewSHA: sha2},
		{RefName: "refs/heads/main", OldSHA: sha2, NewSHA: sha3},
	})
	if triggers != 0 {
		t.Fatalf("expected 0 triggers for ignored path + [skip ci], got %d", triggers)
	}

	// Commit 4: real code change without [skip ci] -> should trigger
	_ = os.WriteFile(filepath.Join(workDir, "services/api/handler.go"), []byte("package api\n// v3\n"), 0o644)
	runGit("add", ".")
	runGit("commit", "-m", "feat: api change")
	sha4 := runGit("rev-parse", "HEAD")
	runGit("push", "origin", "main")

	svc.HandlePostReceive(ctx, repo, bareDir, "alice@company.com", []store.RefUpdate{
		{RefName: "refs/heads/main", OldSHA: sha3, NewSHA: sha4},
	})
	if triggers != 1 {
		t.Fatalf("expected 1 trigger for services/api/handler.go, got %d", triggers)
	}
}

func TestListBuilds_RefreshesOnDemandAndPubSub(t *testing.T) {
	ctx := context.Background()
	meta := store.NewMemoryStore()
	_ = meta.CreateRepository(ctx, &store.Repository{ID: "alice__ci", Owner: "alice", Name: "ci"})
	_ = meta.UpsertBuildRun(ctx, "alice__ci", &store.BuildRun{
		ID:        "b-queued",
		CommitSHA: "abc1234",
		Branch:    "main",
		Status:    store.BuildStatusQueued,
		CreatedAt: time.Now().UTC().Add(-10 * time.Second),
		UpdatedAt: time.Now().UTC().Add(-10 * time.Second),
	})

	svc := NewServiceWithFetcher(meta, nil, Options{GCPProjectID: "proj"}, nil,
		func(_ context.Context, _, _, buildID string) (*cloudbuild.Build, error) {
			return &cloudbuild.Build{Id: buildID, Status: store.BuildStatusSuccess, LogUrl: "https://console.cloud.google.com/b-queued"}, nil
		},
	)

	runs, err := svc.ListBuilds(ctx, "alice__ci", "main", "", 10)
	if err != nil || len(runs) != 1 || runs[0].Status != store.BuildStatusSuccess {
		t.Fatalf("expected on-demand refresh to SUCCESS, got %+v (err=%v)", runs, err)
	}

	// Test Pub/Sub push update
	payloadBytes, _ := json.Marshal(cloudbuild.Build{
		Id:            "b-pubsub",
		Status:        store.BuildStatusFailure,
		LogUrl:        "https://console.cloud.google.com/b-pubsub",
		Substitutions: map[string]string{"_REPO_ID": "alice__ci", "_BRANCH_NAME": "feat/x", "_COMMIT_SHA": "def5678"},
	})
	envBytes, _ := json.Marshal(map[string]any{
		"message": map[string]any{
			"data": base64.StdEncoding.EncodeToString(payloadBytes),
		},
	})
	updatedRun, err := svc.HandlePubSubPush(ctx, envBytes)
	if err != nil || updatedRun == nil || updatedRun.Status != store.BuildStatusFailure {
		t.Fatalf("expected Pub/Sub push to persist FAILURE, got %+v (err=%v)", updatedRun, err)
	}
}
