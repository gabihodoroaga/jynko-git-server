package pr

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/gabihodoroaga/jynko-git-server/internal/auth"
	"github.com/gabihodoroaga/jynko-git-server/internal/gitserver"
	"github.com/gabihodoroaga/jynko-git-server/internal/governance"
	"github.com/gabihodoroaga/jynko-git-server/internal/store"
)

func commitFilesToBareRepo(t *testing.T, bareRepoDir, branch string, files map[string]string, msg string) string {
	t.Helper()
	ctx := context.Background()
	workDir := t.TempDir()

	runGit(t, workDir, "init")
	runGit(t, workDir, "config", "user.name", "PR Tester")
	runGit(t, workDir, "config", "user.email", "tester@company.com")
	runGit(t, workDir, "remote", "add", "origin", bareRepoDir)

	// Fetch existing refs if any exist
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
			t.Fatalf("mkdir %s: %v", full, err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatalf("write %s: %v", full, err)
		}
	}

	runGit(t, workDir, "add", "-A")
	runGit(t, workDir, "commit", "-m", msg)
	runGit(t, workDir, "push", "origin", "HEAD:refs/heads/"+branch)

	sha, err := gitserver.ResolveRef(ctx, bareRepoDir, "refs/heads/"+branch)
	if err != nil {
		t.Fatalf("ResolveRef(%s): %v", branch, err)
	}
	return sha
}

func runGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
	}
}

func TestPullRequestWorkflowAndMergeStrategies(t *testing.T) {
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
	prSvc := NewService(meta, syncMgr, govEngine)

	repoID := store.RepoID("acme", "payments")
	repo := &store.Repository{
		Owner:                  "acme",
		Name:                   "payments",
		OwnerEmail:             "owner@company.com",
		Visibility:             store.VisibilityPrivate,
		DefaultBranch:          "refs/heads/main",
		AllowMergeCommit:       true,
		AllowSquashMerge:       true,
		DefaultMergeStrategy:   store.MergeStrategyMerge,
		AutoDeleteSourceBranch: true,
	}
	if err := meta.CreateRepository(ctx, repo); err != nil {
		t.Fatalf("CreateRepository: %v", err)
	}
	for _, collabEmail := range []string{
		"dev@company.com",
		"sec-lead@company.com",
		"arch-lead@company.com",
		"peer@company.com",
	} {
		if err := meta.SetCollaborator(ctx, repoID, &store.Collaborator{
			Email: collabEmail,
			Role:  store.RoleWrite,
		}); err != nil {
			t.Fatalf("SetCollaborator(%s): %v", collabEmail, err)
		}
	}

	// Configure branch protection on main: 2 required approvals + CODEOWNERS + DismissStaleReviews
	if err := meta.UpsertBranchProtection(ctx, repoID, &store.BranchProtection{
		Pattern:             "main",
		BlockDirectPush:     true,
		BlockForcePush:      true,
		BlockDeletion:       true,
		RequiredApprovals:   2,
		RequireCodeOwners:   true,
		DismissStaleReviews: true,
	}); err != nil {
		t.Fatalf("UpsertBranchProtection: %v", err)
	}

	// Seed main branch with CODEOWNERS and initial service code, plus feature/billing branch
	_, err = syncMgr.WithWriteLockAndFlush(ctx, repoID, "owner@company.com", func(repoDir string, _ *store.Repository) error {
		commitFilesToBareRepo(t, repoDir, "main", map[string]string{
			".github/CODEOWNERS": "* arch-lead@company.com\n/internal/billing/ sec-lead@company.com\n",
			"README.md":          "# Payments Service\n",
			"internal/billing/charge.go": `package billing

func Charge(cents int) int {
	return cents
}
`,
		}, "Initial main commit")

		commitFilesToBareRepo(t, repoDir, "feature/billing", map[string]string{
			"internal/billing/charge.go": `package billing

func Charge(cents int) int {
	if cents < 0 {
		return 0
	}
	return cents
}
`,
		}, "feat: guard negative charge amounts")
		return nil
	})
	if err != nil {
		t.Fatalf("seed repo: %v", err)
	}

	// 1. Open PR #1 from feature/billing -> main
	pr1, err := prSvc.CreatePullRequest(ctx, CreatePRInput{
		RepoID:       repoID,
		AuthorEmail:  "dev@company.com",
		Title:        "Guard negative charge amounts",
		Description:  "Ensures negative amounts return 0.",
		SourceBranch: "feature/billing",
		TargetBranch: "main",
	})
	if err != nil {
		t.Fatalf("CreatePullRequest: %v", err)
	}
	if pr1.Number != 1 {
		t.Fatalf("expected PR #1, got #%d", pr1.Number)
	}
	if pr1.HasConflicts {
		t.Fatalf("expected no conflicts on PR #1")
	}
	if len(pr1.RequiredCodeOwnerGroups) == 0 {
		t.Fatalf("expected CODEOWNERS groups to be detected on PR #1")
	}

	// 2. Add general comment + inline diff comment on internal/billing/charge.go line 4
	if _, err := prSvc.AddComment(ctx, repoID, pr1.Number, "reviewer@company.com", "Looks promising overall!", "", 0, ""); err != nil {
		t.Fatalf("AddComment (general): %v", err)
	}
	if _, err := prSvc.AddComment(ctx, repoID, pr1.Number, "sec-lead@company.com", "Should we return an error instead of 0?", "internal/billing/charge.go", 4, "RIGHT"); err != nil {
		t.Fatalf("AddComment (inline): %v", err)
	}

	// 3. Inspect PRDetails: verify structured diff, attached inline comment, and blocked readiness
	details, err := prSvc.GetPullRequestDetails(ctx, repoID, pr1.Number)
	if err != nil {
		t.Fatalf("GetPullRequestDetails: %v", err)
	}
	if len(details.Commits) != 1 {
		t.Fatalf("expected 1 commit in PR, got %d", len(details.Commits))
	}
	if len(details.GeneralComments) != 1 {
		t.Fatalf("expected 1 general comment, got %d", len(details.GeneralComments))
	}
	if details.Diff == nil || len(details.Diff.Files) != 1 {
		t.Fatalf("expected 1 changed file in diff, got %+v", details.Diff)
	}
	inlineAttached := false
	for _, h := range details.Diff.Files[0].Hunks {
		for _, dl := range h.Lines {
			if len(dl.Comments) > 0 {
				inlineAttached = true
			}
		}
	}
	if !inlineAttached {
		t.Fatalf("expected inline comment on line 4 of internal/billing/charge.go to be attached to diff")
	}
	if details.Readiness.CanMerge {
		t.Fatalf("expected CanMerge == false before approvals")
	}

	// 4. Attempting to merge before approvals must fail with ErrMergeBlocked
	_, err = prSvc.MergePullRequest(ctx, MergePRInput{
		RepoID:      repoID,
		Number:      pr1.Number,
		MergerEmail: "owner@company.com",
	})
	if !errors.Is(err, ErrMergeBlocked) {
		t.Fatalf("expected ErrMergeBlocked, got %v", err)
	}

	// 5. Submit 1st approval from sec-lead@company.com (satisfies CODEOWNERS for /internal/billing/, but only 1/2 approvals)
	if _, err := prSvc.SubmitReview(ctx, repoID, pr1.Number, "sec-lead@company.com", store.ReviewApproved, "Security LGTM"); err != nil {
		t.Fatalf("SubmitReview (sec-lead): %v", err)
	}
	details, err = prSvc.GetPullRequestDetails(ctx, repoID, pr1.Number)
	if err != nil {
		t.Fatalf("GetPullRequestDetails after 1st review: %v", err)
	}
	if !details.Readiness.CodeOwnersSatisfied {
		t.Fatalf("expected CodeOwnersSatisfied == true after sec-lead@company.com approval")
	}
	if details.Readiness.ApprovalsSatisfied || details.Readiness.CanMerge {
		t.Fatalf("expected ApprovalsSatisfied == false with 1/2 approvals")
	}

	// 6. Test DismissStaleReviews: push a new commit to feature/billing and run SyncOpenPullRequestsOnPush
	var newHeadSHA string
	_, err = syncMgr.WithWriteLockAndFlush(ctx, repoID, "dev@company.com", func(repoDir string, _ *store.Repository) error {
		oldSHA := details.PullRequest.HeadSHA
		newHeadSHA = commitFilesToBareRepo(t, repoDir, "feature/billing", map[string]string{
			"internal/billing/charge.go": `package billing

// Charge returns non-negative cents.
func Charge(cents int) int {
	if cents < 0 {
		return 0
	}
	return cents
}
`,
		}, "docs: add Charge comment")
		prSvc.SyncOpenPullRequestsOnPush(ctx, repoID, repoDir, "dev@company.com", []store.RefUpdate{
			{RefName: "refs/heads/feature/billing", OldSHA: oldSHA, NewSHA: newHeadSHA},
		})
		return nil
	})
	if err != nil {
		t.Fatalf("push second commit: %v", err)
	}

	details, err = prSvc.GetPullRequestDetails(ctx, repoID, pr1.Number)
	if err != nil {
		t.Fatalf("GetPullRequestDetails after push: %v", err)
	}
	if details.PullRequest.HeadSHA != newHeadSHA {
		t.Fatalf("expected HeadSHA updated to %s, got %s", newHeadSHA, details.PullRequest.HeadSHA)
	}
	if details.Readiness.CurrentApprovals != 0 || details.Readiness.CodeOwnersSatisfied {
		t.Fatalf("expected stale approval to be dismissed after new commit on source branch, got CurrentApprovals=%d CodeOwnersSatisfied=%v",
			details.Readiness.CurrentApprovals, details.Readiness.CodeOwnersSatisfied)
	}

	// 7. Re-approve with sec-lead@company.com and peer@company.com (2 approvals + CODEOWNERS satisfied)
	if _, err := prSvc.SubmitReview(ctx, repoID, pr1.Number, "sec-lead@company.com", store.ReviewApproved, "Re-approving latest commit"); err != nil {
		t.Fatalf("SubmitReview sec-lead: %v", err)
	}
	if _, err := prSvc.SubmitReview(ctx, repoID, pr1.Number, "peer@company.com", store.ReviewApproved, "LGTM"); err != nil {
		t.Fatalf("SubmitReview peer: %v", err)
	}

	details, err = prSvc.GetPullRequestDetails(ctx, repoID, pr1.Number)
	if err != nil {
		t.Fatalf("GetPullRequestDetails after 2 approvals: %v", err)
	}
	if !details.Readiness.CanMerge {
		t.Fatalf("expected CanMerge == true, blockedReasons=%v", details.Readiness.BlockedReasons)
	}

	// 8. Merge PR #1 using "--no-ff" ("merge") strategy + auto-delete source branch
	mergedPR, err := prSvc.MergePullRequest(ctx, MergePRInput{
		RepoID:      repoID,
		Number:      pr1.Number,
		MergerEmail: "owner@company.com",
		Strategy:    store.MergeStrategyMerge,
	})
	if err != nil {
		t.Fatalf("MergePullRequest: %v", err)
	}
	if mergedPR.Status != store.PRStatusMerged || mergedPR.MergeCommitSHA == "" {
		t.Fatalf("expected PR #1 status=merged with MergeCommitSHA, got %+v", mergedPR)
	}

	// Verify source branch was deleted and main has the merged file
	repoDir, _, release, err := syncMgr.HydrateRepo(ctx, repoID)
	if err != nil {
		t.Fatalf("HydrateRepo: %v", err)
	}
	if _, err := gitserver.ResolveRef(ctx, repoDir, "refs/heads/feature/billing"); err == nil {
		release()
		t.Fatalf("expected feature/billing branch to be auto-deleted after merge")
	}
	blob, err := gitserver.ReadBlob(ctx, repoDir, "refs/heads/main", "internal/billing/charge.go")
	release()
	if err != nil || len(blob) == 0 {
		t.Fatalf("ReadBlob on main after merge failed: err=%v", err)
	}

	// 9. Test Squash Merge on PR #2 (feature/readme -> main, touching README.md owned by arch-lead@company.com)
	_, err = syncMgr.WithWriteLockAndFlush(ctx, repoID, "dev@company.com", func(rDir string, _ *store.Repository) error {
		commitFilesToBareRepo(t, rDir, "feature/readme", map[string]string{
			"README.md": "# Payments Service\n\nStep 1 docs.\n",
		}, "docs: step 1")
		commitFilesToBareRepo(t, rDir, "feature/readme", map[string]string{
			"README.md": "# Payments Service\n\nStep 1 & Step 2 docs.\n",
		}, "docs: step 2")
		return nil
	})
	if err != nil {
		t.Fatalf("seed feature/readme: %v", err)
	}

	pr2, err := prSvc.CreatePullRequest(ctx, CreatePRInput{
		RepoID:       repoID,
		AuthorEmail:  "dev@company.com",
		Title:        "Update README documentation",
		Description:  "Adds step 1 and step 2 docs.",
		SourceBranch: "feature/readme",
		TargetBranch: "main",
	})
	if err != nil {
		t.Fatalf("CreatePullRequest #2: %v", err)
	}

	if _, err := prSvc.SubmitReview(ctx, repoID, pr2.Number, "arch-lead@company.com", store.ReviewApproved, "Docs LGTM"); err != nil {
		t.Fatalf("SubmitReview arch-lead: %v", err)
	}
	if _, err := prSvc.SubmitReview(ctx, repoID, pr2.Number, "peer@company.com", store.ReviewApproved, "LGTM"); err != nil {
		t.Fatalf("SubmitReview peer: %v", err)
	}

	keepBranch := false
	mergedPR2, err := prSvc.MergePullRequest(ctx, MergePRInput{
		RepoID:             repoID,
		Number:             pr2.Number,
		MergerEmail:        "arch-lead@company.com",
		Strategy:           store.MergeStrategySquash,
		DeleteSourceBranch: &keepBranch,
	})
	if err != nil {
		t.Fatalf("MergePullRequest #2 (squash): %v", err)
	}
	if mergedPR2.Status != store.PRStatusMerged {
		t.Fatalf("expected PR #2 merged, got %s", mergedPR2.Status)
	}
}

func TestPRReviewSecurityGuardsSelfApprovalRoleReadAndHeadTOCTOU(t *testing.T) {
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
	prSvc := NewService(meta, syncMgr, govEngine)

	repoID := store.RepoID("acme", "internal-sec")
	repo := &store.Repository{
		Owner:                  "acme",
		Name:                   "internal-sec",
		OwnerEmail:             "owner@company.com",
		Visibility:             store.VisibilityInternal,
		DefaultBranch:          "refs/heads/main",
		AllowMergeCommit:       true,
		AllowSquashMerge:       true,
		DefaultMergeStrategy:   store.MergeStrategyMerge,
		AutoDeleteSourceBranch: false,
	}
	if err := meta.CreateRepository(ctx, repo); err != nil {
		t.Fatalf("CreateRepository: %v", err)
	}
	if err := meta.SetCollaborator(ctx, repoID, &store.Collaborator{
		Email: "author@company.com",
		Role:  store.RoleWrite,
	}); err != nil {
		t.Fatalf("SetCollaborator author: %v", err)
	}
	if err := meta.SetCollaborator(ctx, repoID, &store.Collaborator{
		Email: "reviewer@company.com",
		Role:  store.RoleWrite,
	}); err != nil {
		t.Fatalf("SetCollaborator reviewer: %v", err)
	}
	// External contractor with matching local-part "sec-lead" on a DIFFERENT domain!
	if err := meta.SetCollaborator(ctx, repoID, &store.Collaborator{
		Email: "sec-lead@external-vendor.com",
		Role:  store.RoleWrite,
	}); err != nil {
		t.Fatalf("SetCollaborator external: %v", err)
	}
	if err := meta.SetCollaborator(ctx, repoID, &store.Collaborator{
		Email: "sec-lead@company.com",
		Role:  store.RoleWrite,
	}); err != nil {
		t.Fatalf("SetCollaborator sec-lead@company.com: %v", err)
	}

	if err := meta.UpsertBranchProtection(ctx, repoID, &store.BranchProtection{
		Pattern:             "main",
		RequiredApprovals:   1,
		RequireCodeOwners:   true,
		DismissStaleReviews: true,
	}); err != nil {
		t.Fatalf("UpsertBranchProtection: %v", err)
	}

	_, err = syncMgr.WithWriteLockAndFlush(ctx, repoID, "owner@company.com", func(repoDir string, _ *store.Repository) error {
		commitFilesToBareRepo(t, repoDir, "main", map[string]string{
			"CODEOWNERS": "/sec/ @sec-lead\n",
			"sec/key.go": "package sec\n",
		}, "Initial main")
		commitFilesToBareRepo(t, repoDir, "feat/sec", map[string]string{
			"sec/key.go": "package sec\n// v1\n",
		}, "feat: v1")
		return nil
	})
	if err != nil {
		t.Fatalf("seed: %v", err)
	}

	prObj, err := prSvc.CreatePullRequest(ctx, CreatePRInput{
		RepoID:       repoID,
		AuthorEmail:  "author@company.com",
		Title:        "Update sec/key.go",
		SourceBranch: "feat/sec",
		TargetBranch: "main",
	})
	if err != nil {
		t.Fatalf("CreatePullRequest: %v", err)
	}
	initialHeadSHA := prObj.HeadSHA

	// 1. Implicit RoleRead user on an `internal` repo CAN comment, CANNOT approve or request changes!
	if _, err := prSvc.SubmitReview(ctx, repoID, prObj.Number, "bystander@company.com", store.ReviewCommented, "Just reading"); err != nil {
		t.Fatalf("expected RoleRead bystander COMMENTED review to succeed, got %v", err)
	}
	if _, err := prSvc.SubmitReview(ctx, repoID, prObj.Number, "bystander@company.com", store.ReviewApproved, "Trying to approve"); !errors.Is(err, auth.ErrForbidden) {
		t.Fatalf("expected RoleRead bystander APPROVED review to fail with ErrForbidden, got %v", err)
	}
	if _, err := prSvc.SubmitReview(ctx, repoID, prObj.Number, "bystander@company.com", store.ReviewChangesRequested, "Trying to block PR"); !errors.Is(err, auth.ErrForbidden) {
		t.Fatalf("expected RoleRead bystander CHANGES_REQUESTED review to fail with ErrForbidden, got %v", err)
	}

	// 2. PR Author CANNOT self-approve or self-request-changes, but CAN submit COMMENTED!
	if _, err := prSvc.SubmitReview(ctx, repoID, prObj.Number, "author@company.com", store.ReviewApproved, "Self LGTM"); !errors.Is(err, ErrSelfApproval) {
		t.Fatalf("expected PR author self-approval to fail with ErrSelfApproval, got %v", err)
	}
	if _, err := prSvc.SubmitReview(ctx, repoID, prObj.Number, "author@company.com", store.ReviewChangesRequested, "Self block"); !errors.Is(err, ErrSelfApproval) {
		t.Fatalf("expected PR author CHANGES_REQUESTED to fail with ErrSelfApproval, got %v", err)
	}
	if _, err := prSvc.SubmitReview(ctx, repoID, prObj.Number, "author@company.com", store.ReviewCommented, "Author note"); err != nil {
		t.Fatalf("expected PR author COMMENTED review to succeed, got %v", err)
	}

	// 3. Cross-domain `@sec-lead` spoofing check: `sec-lead@external-vendor.com` approves,
	// which satisfies RequiredApprovals (1) because they have RoleWrite, MUST NOT satisfy `@sec-lead` CODEOWNERS!
	if _, err := prSvc.SubmitReviewAtHead(ctx, repoID, prObj.Number, "sec-lead@external-vendor.com", store.ReviewApproved, "Vendor LGTM", initialHeadSHA); err != nil {
		t.Fatalf("SubmitReviewAtHead vendor: %v", err)
	}
	details, err := prSvc.GetPullRequestDetails(ctx, repoID, prObj.Number)
	if err != nil {
		t.Fatalf("GetPullRequestDetails: %v", err)
	}
	if details.Readiness.CodeOwnersSatisfied || details.Readiness.CanMerge {
		t.Fatalf("CRITICAL: cross-domain sec-lead@external-vendor.com satisfied @sec-lead CODEOWNERS! readiness=%+v", details.Readiness)
	}

	// 4. HeadSHA TOCTOU race check: push a new commit to `feat/sec` WITHOUT calling SyncOpenPullRequestsOnPush yet!
	var secondHeadSHA string
	_, err = syncMgr.WithWriteLockAndFlush(ctx, repoID, "author@company.com", func(repoDir string, _ *store.Repository) error {
		secondHeadSHA = commitFilesToBareRepo(t, repoDir, "feat/sec", map[string]string{
			"sec/key.go": "package sec\n// v2 unreviewed push\n",
		}, "feat: v2")
		return nil
	})
	if err != nil {
		t.Fatalf("push v2: %v", err)
	}

	// 4a. Reviewer passing stale `initialHeadSHA` MUST be rejected with ErrStaleReviewHead!
	if _, err := prSvc.SubmitReviewAtHead(ctx, repoID, prObj.Number, "sec-lead@company.com", store.ReviewApproved, "Approve v1", initialHeadSHA); !errors.Is(err, ErrStaleReviewHead) {
		t.Fatalf("expected ErrStaleReviewHead when approving stale headSHA, got %v", err)
	}

	// 4b. Even if another push (`v3`) lands before SyncOpenPullRequestsOnPush updates `pr.HeadSHA`,
	// calling `SubmitReview` without explicit SHA while `pr.HeadSHA != liveHeadSHA` MUST also reject!
	var thirdHeadSHA string
	_, err = syncMgr.WithWriteLockAndFlush(ctx, repoID, "author@company.com", func(repoDir string, _ *store.Repository) error {
		thirdHeadSHA = commitFilesToBareRepo(t, repoDir, "feat/sec", map[string]string{
			"sec/key.go": "package sec\n// v3 stealth push\n",
		}, "feat: v3")
		return nil
	})
	if err != nil {
		t.Fatalf("push v3: %v", err)
	}
	if secondHeadSHA == thirdHeadSHA {
		t.Fatalf("expected distinct SHAs")
	}
	if _, err := prSvc.SubmitReview(ctx, repoID, prObj.Number, "sec-lead@company.com", store.ReviewApproved, "Blind approve"); !errors.Is(err, ErrStaleReviewHead) {
		t.Fatalf("expected ErrStaleReviewHead when pr.HeadSHA was stale relative to live branch head, got %v", err)
	}

	// 5. Once `sec-lead@company.com` (same org domain as `owner@company.com`) approves `thirdHeadSHA`, CODEOWNERS is satisfied!
	if _, err := prSvc.SubmitReviewAtHead(ctx, repoID, prObj.Number, "sec-lead@company.com", store.ReviewApproved, "Verified v3 LGTM", thirdHeadSHA); err != nil {
		t.Fatalf("SubmitReviewAtHead sec-lead@company.com: %v", err)
	}
	details, err = prSvc.GetPullRequestDetails(ctx, repoID, prObj.Number)
	if err != nil {
		t.Fatalf("GetPullRequestDetails final: %v", err)
	}
	if !details.Readiness.CodeOwnersSatisfied || !details.Readiness.CanMerge {
		t.Fatalf("expected CanMerge=true after org sec-lead@company.com approved thirdHeadSHA, got %+v", details.Readiness)
	}
}

// TestMergeDoesNotDeleteProtectedSourceBranch verifies GITS-8: auto-delete of the source branch on merge
// must never remove a protected branch (e.g. promoting `dev` -> `stg`), while unprotected branches are still cleaned up.
func TestMergeDoesNotDeleteProtectedSourceBranch(t *testing.T) {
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
	prSvc := NewService(meta, syncMgr, governance.NewEngine(meta, nil))

	repoID := store.RepoID("acme", "promo")
	if err := meta.CreateRepository(ctx, &store.Repository{
		Owner:                  "acme",
		Name:                   "promo",
		OwnerEmail:             "owner@company.com",
		Visibility:             store.VisibilityPrivate,
		DefaultBranch:          "refs/heads/main",
		AllowMergeCommit:       true,
		DefaultMergeStrategy:   store.MergeStrategyMerge,
		AutoDeleteSourceBranch: true,
	}); err != nil {
		t.Fatalf("CreateRepository: %v", err)
	}
	if err := meta.UpsertBranchProtection(ctx, repoID, &store.BranchProtection{
		ID: "dev", Pattern: "dev", BlockForcePush: true, BlockDeletion: true,
	}); err != nil {
		t.Fatalf("UpsertBranchProtection: %v", err)
	}

	_, err = syncMgr.WithWriteLockAndFlush(ctx, repoID, "owner@company.com", func(repoDir string, _ *store.Repository) error {
		commitFilesToBareRepo(t, repoDir, "main", map[string]string{"README.md": "v1\n"}, "init")
		commitFilesToBareRepo(t, repoDir, "dev", map[string]string{"README.md": "v2\n"}, "dev change")
		commitFilesToBareRepo(t, repoDir, "feature/x", map[string]string{"x.txt": "x\n"}, "feature change")
		return nil
	})
	if err != nil {
		t.Fatalf("seed branches: %v", err)
	}

	merge := func(source, target string) {
		t.Helper()
		created, err := prSvc.CreatePullRequest(ctx, CreatePRInput{
			RepoID: repoID, AuthorEmail: "owner@company.com", Title: "promote " + source,
			SourceBranch: source, TargetBranch: target,
		})
		if err != nil {
			t.Fatalf("CreatePullRequest %s->%s: %v", source, target, err)
		}
		if _, err := prSvc.MergePullRequest(ctx, MergePRInput{
			RepoID: repoID, Number: created.Number, MergerEmail: "owner@company.com", Strategy: store.MergeStrategyMerge,
		}); err != nil {
			t.Fatalf("MergePullRequest %s->%s: %v", source, target, err)
		}
	}

	merge("dev", "main")
	merge("feature/x", "dev")

	refs, err := meta.GetRefs(ctx, repoID)
	if err != nil {
		t.Fatalf("GetRefs: %v", err)
	}
	if _, ok := refs["refs/heads/dev"]; !ok {
		t.Fatalf("protected source branch dev was deleted on merge; refs=%v", refs)
	}
	if _, ok := refs["refs/heads/feature/x"]; ok {
		t.Fatalf("unprotected source branch feature/x should have been auto-deleted; refs=%v", refs)
	}
}

func TestPRMergeReadiness_RequirePassingBuild(t *testing.T) {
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
	prSvc := NewService(meta, syncMgr, govEngine)

	repoID := store.RepoID("acme", "build-gate")
	repo := &store.Repository{
		Owner:                "acme",
		Name:                 "build-gate",
		OwnerEmail:           "owner@company.com",
		Visibility:           store.VisibilityPrivate,
		DefaultBranch:        "refs/heads/main",
		AllowMergeCommit:     true,
		DefaultMergeStrategy: store.MergeStrategyMerge,
	}
	if err := meta.CreateRepository(ctx, repo); err != nil {
		t.Fatalf("CreateRepository: %v", err)
	}
	if _, err := syncMgr.WithWriteLockAndFlush(ctx, repoID, "owner@company.com", func(repoDir string, _ *store.Repository) error {
		commitFilesToBareRepo(t, repoDir, "main", map[string]string{"README.md": "v1\n"}, "init")
		commitFilesToBareRepo(t, repoDir, "feature/x", map[string]string{"x.txt": "x\n"}, "feature change")
		return nil
	}); err != nil {
		t.Fatalf("seed repo: %v", err)
	}
	if err := meta.UpsertBranchProtection(ctx, repoID, &store.BranchProtection{
		ID:                  "main-rule",
		Pattern:             "main",
		RequirePassingBuild: true,
	}); err != nil {
		t.Fatalf("UpsertBranchProtection: %v", err)
	}

	created, err := prSvc.CreatePullRequest(ctx, CreatePRInput{
		RepoID: repoID, AuthorEmail: "owner@company.com", Title: "feat: gated",
		SourceBranch: "feature/x", TargetBranch: "main",
	})
	if err != nil {
		t.Fatalf("CreatePullRequest: %v", err)
	}

	// 1. No build yet -> blocked
	details, err := prSvc.GetPullRequestDetails(ctx, repoID, created.Number)
	if err != nil {
		t.Fatalf("GetPullRequestDetails: %v", err)
	}
	if details.Readiness.CanMerge || details.Readiness.BuildSatisfied {
		t.Fatalf("expected PR to be blocked without passing build, got %+v", details.Readiness)
	}

	// 2. Build FAILURE -> still blocked
	_ = meta.UpsertBuildRun(ctx, repoID, &store.BuildRun{
		ID:        "b-fail",
		CommitSHA: created.HeadSHA,
		Branch:    "feature/x",
		Status:    store.BuildStatusFailure,
		LogURL:    "https://console.cloud.google.com/b-fail",
		CreatedAt: time.Now().UTC(),
	})
	details, _ = prSvc.GetPullRequestDetails(ctx, repoID, created.Number)
	if details.Readiness.CanMerge || details.Readiness.BuildStatus != store.BuildStatusFailure {
		t.Fatalf("expected PR blocked on FAILURE, got %+v", details.Readiness)
	}

	// 3. Newer build SUCCESS -> mergeable
	_ = meta.UpsertBuildRun(ctx, repoID, &store.BuildRun{
		ID:        "b-pass",
		CommitSHA: created.HeadSHA,
		Branch:    "feature/x",
		Status:    store.BuildStatusSuccess,
		LogURL:    "https://console.cloud.google.com/b-pass",
		CreatedAt: time.Now().UTC().Add(time.Second),
	})
	details, _ = prSvc.GetPullRequestDetails(ctx, repoID, created.Number)
	if !details.Readiness.CanMerge || !details.Readiness.BuildSatisfied {
		t.Fatalf("expected PR mergeable after SUCCESS build, got %+v", details.Readiness)
	}
}
