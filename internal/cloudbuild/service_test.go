package cloudbuild

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gabihodoroaga/jynko-git-server/internal/store"
	"google.golang.org/api/cloudbuild/v1"
)

func initTestBareRepoWithYAML(t *testing.T, branch, yamlContent string) (string, string) {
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
	if yamlContent != "" {
		if err := os.WriteFile(filepath.Join(work, "cloudbuild.yaml"), []byte(yamlContent), 0o644); err != nil {
			t.Fatal(err)
		}
	} else {
		if err := os.WriteFile(filepath.Join(work, "README.md"), []byte("hello"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	run(work, "add", ".")
	run(work, "commit", "-m", "feat: initial")
	sha := run(work, "rev-parse", "HEAD")
	run(work, "remote", "add", "origin", bare)
	run(work, "push", "origin", branch)
	return bare, sha
}

func TestHandlePostReceive_TriggersAndPrependsIAPClone(t *testing.T) {
	ctx := context.Background()
	meta := store.NewMemoryStore()
	repo := &store.Repository{
		ID:                    "alice__svc",
		Owner:                 "alice",
		OwnerEmail:            "alice@company.com",
		Name:                  "svc",
		Visibility:            store.VisibilityPrivate,
		DefaultBranch:         "refs/heads/main",
		CloudBuildEnabled:     true,
		CloudBuildRegion:      "europe-west3",
		CloudBuildBranchRegex: "^(main|feat/.*)$",
		CloudBuildConfigPath:  "cloudbuild.yaml",
	}
	if err := meta.CreateRepository(ctx, repo); err != nil {
		t.Fatal(err)
	}

	bareDir, sha := initTestBareRepoWithYAML(t, "feat/ci", `
steps:
  - name: 'golang:1.23'
    args: ['go', 'test', './...']
`)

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

	// Ignored updates: tag push, branch deletion, non-matching branch
	svc.HandlePostReceive(ctx, repo, bareDir, "alice@company.com", []store.RefUpdate{
		{RefName: "refs/tags/v1.0.0", NewSHA: sha},
		{RefName: "refs/heads/main", NewSHA: zeroSHA},
		{RefName: "refs/heads/chore/ignored", NewSHA: sha},
		{RefName: "refs/heads/feat/ci", NewSHA: sha},
	})

	if capturedBuild == nil {
		t.Fatal("expected Cloud Build to be triggered")
	}
	if capturedProject != "my-gcp-proj" || capturedRegion != "europe-west3" {
		t.Fatalf("unexpected project/region: %s / %s", capturedProject, capturedRegion)
	}
	if len(capturedBuild.Steps) != 2 {
		t.Fatalf("expected 2 steps (jynko-clone + go test), got %d", len(capturedBuild.Steps))
	}
	if capturedBuild.Steps[0].Id != "jynko-clone" {
		t.Fatalf("expected first step to be jynko-clone, got %q", capturedBuild.Steps[0].Id)
	}
	if !strings.Contains(capturedBuild.Steps[0].Args[1], "$${TOKEN}") {
		t.Fatalf("expected escaped $$TOKEN in clone script, got:\n%s", capturedBuild.Steps[0].Args[1])
	}
	if capturedBuild.Substitutions["_BRANCH_NAME"] != "feat/ci" || capturedBuild.Substitutions["_COMMIT_SHA"] != sha {
		t.Fatalf("unexpected substitutions: %+v", capturedBuild.Substitutions)
	}
	if capturedBuild.Substitutions["_JYNKO_IAP_AUDIENCE"] != "https://jynko-git-server-prd-abc.a.run.app" {
		t.Fatalf("unexpected IAP audience: %q", capturedBuild.Substitutions["_JYNKO_IAP_AUDIENCE"])
	}
	if capturedBuild.ServiceAccount != "projects/my-gcp-proj/serviceAccounts/jynko-git-build@my-gcp-proj.iam.gserviceaccount.com" {
		t.Fatalf("unexpected ServiceAccount: %q", capturedBuild.ServiceAccount)
	}
	if capturedBuild.Options == nil || capturedBuild.Options.Logging != "CLOUD_LOGGING_ONLY" {
		t.Fatalf("expected CLOUD_LOGGING_ONLY option, got %+v", capturedBuild.Options)
	}

	updated, err := meta.GetRepository(ctx, repo.ID)
	if err != nil {
		t.Fatal(err)
	}
	if updated.CloudBuildLastBuildID != "build-12345" || updated.CloudBuildLastStatus != "triggered" {
		t.Fatalf("expected build status recorded on repo, got id=%q status=%q", updated.CloudBuildLastBuildID, updated.CloudBuildLastStatus)
	}
}

func TestHandlePostReceive_SkipsWhenNoYAML(t *testing.T) {
	ctx := context.Background()
	meta := store.NewMemoryStore()
	repo := &store.Repository{
		ID:                "alice__noyaml",
		Owner:             "alice",
		Name:              "noyaml",
		CloudBuildEnabled: true,
	}
	_ = meta.CreateRepository(ctx, repo)

	bareDir, sha := initTestBareRepoWithYAML(t, "main", "")
	called := false
	svc := NewService(meta, nil, Options{GCPProjectID: "proj"}, func(_ context.Context, _, _ string, _ *cloudbuild.Build) (string, error) {
		called = true
		return "should-not-happen", nil
	})

	svc.HandlePostReceive(ctx, repo, bareDir, "alice@company.com", []store.RefUpdate{
		{RefName: "refs/heads/main", NewSHA: sha},
	})
	if called {
		t.Fatal("expected build submitter not to be called when cloudbuild.yaml is missing")
	}
	updated, _ := meta.GetRepository(ctx, repo.ID)
	if !strings.HasPrefix(updated.CloudBuildLastStatus, "skipped:") {
		t.Fatalf("expected skipped status, got %q", updated.CloudBuildLastStatus)
	}
}

func TestConfigure_ValidatesInputs(t *testing.T) {
	ctx := context.Background()
	meta := store.NewMemoryStore()
	_ = meta.CreateRepository(ctx, &store.Repository{ID: "alice__cfg", Owner: "alice", Name: "cfg"})
	svc := NewService(meta, nil, Options{GCPProjectID: "proj", DefaultRegion: "europe-west3"}, nil)

	if _, err := svc.Configure(ctx, "alice__cfg", ConfigureRequest{Enabled: true, BranchRegex: "["}); err == nil {
		t.Fatal("expected invalid regex error")
	}
	if _, err := svc.Configure(ctx, "alice__cfg", ConfigureRequest{Enabled: true, ConfigPath: "../secret.yaml"}); err == nil {
		t.Fatal("expected invalid config path error")
	}
	if _, err := svc.Configure(ctx, "alice__cfg", ConfigureRequest{Enabled: true, ServiceAccount: "not-an-email"}); err == nil {
		t.Fatal("expected invalid service account error")
	}

	updated, err := svc.Configure(ctx, "alice__cfg", ConfigureRequest{
		Enabled:        true,
		Region:         "europe-west1",
		BranchRegex:    "^main$",
		ConfigPath:     ".cloudbuild/ci.yaml",
		ServiceAccount: "builder@proj.iam.gserviceaccount.com",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !updated.CloudBuildEnabled || updated.CloudBuildRegion != "europe-west1" || updated.CloudBuildConfigPath != ".cloudbuild/ci.yaml" {
		t.Fatalf("unexpected updated repo: %+v", updated)
	}
}
