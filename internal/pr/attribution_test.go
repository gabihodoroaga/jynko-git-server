package pr

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/gabihodoroaga/jynko-git-server/internal/governance"
	"github.com/gabihodoroaga/jynko-git-server/internal/store"
)

func TestParsePersonAndFormatPerson(t *testing.T) {
	cases := []struct {
		raw, name, email string
		wantErr          bool
	}{
		{raw: "Gabriel <Gabriel@Example.com>", name: "Gabriel", email: "gabriel@example.com"},
		{raw: `"Doe, Jane" <jane@example.com>`, name: "Doe, Jane", email: "jane@example.com"},
		{raw: "jane@example.com", name: "", email: "jane@example.com"},
		{raw: "", wantErr: true},
		{raw: "not an email", wantErr: true},
		{raw: "Jane <>", wantErr: true},
	}
	for _, tc := range cases {
		name, email, err := ParsePerson(tc.raw)
		if tc.wantErr {
			if !errors.Is(err, ErrInvalidPerson) {
				t.Errorf("ParsePerson(%q) err = %v, want ErrInvalidPerson", tc.raw, err)
			}
			continue
		}
		if err != nil || name != tc.name || email != tc.email {
			t.Errorf("ParsePerson(%q) = %q, %q, %v; want %q, %q", tc.raw, name, email, err, tc.name, tc.email)
		}
	}

	if got := FormatPerson("Gabriel", "gabriel@example.com"); got != "Gabriel <gabriel@example.com>" {
		t.Errorf("FormatPerson = %q", got)
	}
	if got := FormatPerson("", "gabriel@example.com"); got != "gabriel@example.com" {
		t.Errorf("FormatPerson without name = %q", got)
	}
	if got := FormatPerson("gabriel@example.com", "gabriel@example.com"); got != "gabriel@example.com" {
		t.Errorf("FormatPerson with email as name = %q", got)
	}
}

func TestCleanDisplayName(t *testing.T) {
	if got := CleanDisplayName("  Jane\t\n <Doe>  "); got != "Jane Doe" {
		t.Errorf("CleanDisplayName = %q, want %q", got, "Jane Doe")
	}
	long := strings.Repeat("é", MaxDisplayNameLength+20)
	if got := []rune(CleanDisplayName(long)); len(got) != MaxDisplayNameLength {
		t.Errorf("CleanDisplayName length = %d, want %d", len(got), MaxDisplayNameLength)
	}
}

// GITS-32: PRs, comments, reviews and merges record "Name <email>" attribution; merge commits use it as author.
func TestPullRequestAttribution(t *testing.T) {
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
	svc := NewService(meta, syncMgr, governance.NewEngine(meta, nil))

	const owner = "owner@company.com"
	const agent = "agent@project.iam.gserviceaccount.com"
	repoID := store.RepoID("acme", "names")
	if err := meta.CreateRepository(ctx, &store.Repository{
		Owner: "acme", Name: "names", OwnerEmail: owner, Visibility: store.VisibilityPrivate,
		DefaultBranch: "refs/heads/main", AllowMergeCommit: true, DefaultMergeStrategy: store.MergeStrategyMerge,
	}); err != nil {
		t.Fatalf("CreateRepository: %v", err)
	}
	if err := meta.SetCollaborator(ctx, repoID, &store.Collaborator{Email: agent, Role: store.RoleWrite}); err != nil {
		t.Fatalf("SetCollaborator: %v", err)
	}
	if _, err := syncMgr.WithWriteLockAndFlush(ctx, repoID, owner, func(repoDir string, _ *store.Repository) error {
		commitFilesToBareRepo(t, repoDir, "main", map[string]string{"README.md": "v1\n"}, "init")
		commitFilesToBareRepo(t, repoDir, "feat/a", map[string]string{"a.txt": "a\n"}, "a")
		commitFilesToBareRepo(t, repoDir, "feat/b", map[string]string{"b.txt": "b\n"}, "b")
		return nil
	}); err != nil {
		t.Fatalf("seed: %v", err)
	}

	// 1. UI user without a profile name: email only; PR created before the name is set gets it back-filled on read.
	prA, err := svc.CreatePullRequest(ctx, CreatePRInput{RepoID: repoID, AuthorEmail: owner, Title: "a", SourceBranch: "feat/a", TargetBranch: "main"})
	if err != nil {
		t.Fatalf("CreatePullRequest: %v", err)
	}
	if prA.AuthorName != "" || prA.OnBehalfOfEmail != "" {
		t.Fatalf("no profile yet: AuthorName=%q OnBehalfOf=%q", prA.AuthorName, prA.OnBehalfOfEmail)
	}
	if err := meta.SetUserProfile(ctx, &store.UserProfile{Email: owner, Name: "Olga Owner"}); err != nil {
		t.Fatalf("SetUserProfile: %v", err)
	}
	listed, _ := meta.ListPullRequests(ctx, repoID, store.PRStatusOpen)
	svc.FillPullRequestNames(ctx, listed...)
	for _, p := range listed {
		if p.Number == prA.Number && p.AuthorName != "Olga Owner" {
			t.Fatalf("back-filled AuthorName = %q", p.AuthorName)
		}
	}

	// 2. Profile name is recorded on comments and on the merge commit author.
	c, err := svc.AddComment(ctx, repoID, prA.Number, owner, "looks good", "", 0, "")
	if err != nil {
		t.Fatalf("AddComment: %v", err)
	}
	if c.AuthorName != "Olga Owner" {
		t.Fatalf("comment AuthorName = %q", c.AuthorName)
	}
	merged, err := svc.MergePullRequest(ctx, MergePRInput{RepoID: repoID, Number: prA.Number, MergerEmail: owner, Strategy: store.MergeStrategyMerge})
	if err != nil {
		t.Fatalf("MergePullRequest: %v", err)
	}
	if merged.MergedByName != "Olga Owner" || merged.MergedByEmail != owner {
		t.Fatalf("merged by = %q <%s>", merged.MergedByName, merged.MergedByEmail)
	}
	if got := mergeCommitAuthor(t, syncMgr, repoID, merged.MergeCommitSHA); got != "Olga Owner <owner@company.com>" {
		t.Fatalf("merge commit author = %q", got)
	}

	// 3. Trusted agent acting for the owner: actor stays the agent (RBAC), display is the person.
	agentCtx := WithAttribution(ctx, Attribution{Name: "Olga O.", OnBehalfOfEmail: "Owner@Company.com"})
	prB, err := svc.CreatePullRequest(agentCtx, CreatePRInput{RepoID: repoID, AuthorEmail: agent, Title: "b", SourceBranch: "feat/b", TargetBranch: "main"})
	if err != nil {
		t.Fatalf("CreatePullRequest (agent): %v", err)
	}
	if prB.AuthorEmail != agent || prB.OnBehalfOfEmail != owner || prB.AuthorName != "Olga O." {
		t.Fatalf("agent PR attribution = %q <%s> via %s", prB.AuthorName, prB.OnBehalfOfEmail, prB.AuthorEmail)
	}
	// Without an agent-provided name the person's profile name is used.
	noNameCtx := WithAttribution(ctx, Attribution{OnBehalfOfEmail: owner})
	rv, err := svc.SubmitReview(noNameCtx, repoID, prB.Number, agent, store.ReviewCommented, "note")
	if err != nil {
		t.Fatalf("SubmitReview: %v", err)
	}
	_ = rv
	details, err := svc.GetPullRequestDetails(ctx, repoID, prB.Number)
	if err != nil {
		t.Fatalf("GetPullRequestDetails: %v", err)
	}
	if len(details.Reviews) != 1 || details.Reviews[0].ReviewerName != "Olga Owner" || details.Reviews[0].OnBehalfOfEmail != owner {
		t.Fatalf("review attribution = %+v", details.Reviews)
	}
	mergedB, err := svc.MergePullRequest(agentCtx, MergePRInput{RepoID: repoID, Number: prB.Number, MergerEmail: agent, Strategy: store.MergeStrategyMerge})
	if err != nil {
		t.Fatalf("MergePullRequest (agent): %v", err)
	}
	if mergedB.MergedByEmail != agent || mergedB.MergedOnBehalfOfEmail != owner || mergedB.MergedByName != "Olga O." {
		t.Fatalf("agent merge attribution = %+v", mergedB)
	}
	if got := mergeCommitAuthor(t, syncMgr, repoID, mergedB.MergeCommitSHA); got != "Olga O. <owner@company.com>" {
		t.Fatalf("agent merge commit author = %q", got)
	}
}

func mergeCommitAuthor(t *testing.T, syncMgr *store.SyncManager, repoID, sha string) string {
	t.Helper()
	repoDir, _, release, err := syncMgr.HydrateRepo(context.Background(), repoID)
	if err != nil {
		t.Fatalf("HydrateRepo: %v", err)
	}
	defer release()
	out, err := exec.Command("git", "-C", repoDir, "log", "-1", "--format=%an <%ae>", sha).Output()
	if err != nil {
		t.Fatalf("git log: %v", err)
	}
	return strings.TrimSpace(string(out))
}
