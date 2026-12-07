package pr

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/gabihodoroaga/jynko-git-server/internal/auth"
	"github.com/gabihodoroaga/jynko-git-server/internal/gitserver"
	"github.com/gabihodoroaga/jynko-git-server/internal/governance"
	"github.com/gabihodoroaga/jynko-git-server/internal/store"
)

var (
	// ErrMergeBlocked is returned when a pull request cannot be merged due to conflicts, missing approvals, or CODEOWNERS.
	ErrMergeBlocked = errors.New("pull request merge is blocked")
	// ErrInvalidPRState is returned when attempting to merge or modify a closed/already-merged pull request.
	ErrInvalidPRState = errors.New("pull request is not open")
	// ErrSelfApproval is returned when a pull request author tries to approve or request changes on their own pull request.
	ErrSelfApproval = errors.New("pull request authors cannot approve or request changes on their own pull request")
	// ErrStaleReviewHead is returned when the source branch head moved away from the commit being reviewed.
	ErrStaleReviewHead = errors.New("pull request head commit changed; refresh before submitting review")
)

// MergeConflictMessage explains why a conflicting pull request cannot be merged and how to fix it (GITS-28):
// the target branch must be pulled and merged into the source branch locally, the conflicts resolved,
// and the result committed and pushed to the source branch again.
func MergeConflictMessage(targetBranch, sourceBranch string) string {
	target := strings.TrimPrefix(targetBranch, "refs/heads/")
	source := strings.TrimPrefix(sourceBranch, "refs/heads/")
	return fmt.Sprintf(
		"Merge conflicts with %[1]s must be resolved manually: pull the latest %[1]s, merge it into %[2]s, "+
			"fix the conflicts, then commit and push %[2]s again (git fetch origin && git switch %[2]s && "+
			"git merge origin/%[1]s, resolve, git add -A && git commit, git push origin %[2]s)",
		target, source)
}

// MergeReadiness captures the live evaluation of whether a Pull Request can be merged.
type MergeReadiness struct {
	HasConflicts        bool                            `json:"hasConflicts"`
	ConflictFiles       []string                        `json:"conflictFiles,omitempty"`
	ChangesRequestedBy  []string                        `json:"changesRequestedBy,omitempty"`
	RequiredApprovals   int                             `json:"requiredApprovals"`
	CurrentApprovals    int                             `json:"currentApprovals"`
	ApprovalsSatisfied  bool                            `json:"approvalsSatisfied"`
	RequireCodeOwners   bool                            `json:"requireCodeOwners"`
	CodeOwnersEval      governance.CodeOwnersEvaluation `json:"codeOwnersEval"`
	CodeOwnersSatisfied bool                            `json:"codeOwnersSatisfied"`
	RequirePassingBuild bool                            `json:"requirePassingBuild"`
	BuildStatus         string                          `json:"buildStatus,omitempty"`
	BuildLogURL         string                          `json:"buildLogUrl,omitempty"`
	BuildSatisfied      bool                            `json:"buildSatisfied"`
	CanMerge            bool                            `json:"canMerge"`
	BlockedReasons      []string                        `json:"blockedReasons,omitempty"`

	// mergeTree is the live merge-tree result (open PRs only), kept to build conflict details.
	mergeTree       *gitserver.MergeTreeResult
	mergeTreeSource string
}

// PRDetails bundles a PullRequest with its commits, structured diff, reviews, comments, and merge readiness.
type PRDetails struct {
	PullRequest     *store.PullRequest     `json:"pullRequest"`
	Repository      *store.Repository      `json:"repository"`
	Commits         []gitserver.CommitInfo `json:"commits"`
	Diff            *DiffResult            `json:"diff"`
	Reviews         []*store.PRReview      `json:"reviews"`
	AllComments     []*store.PRComment     `json:"allComments"`
	GeneralComments []*store.PRComment     `json:"generalComments"`
	Readiness       MergeReadiness         `json:"readiness"`
	// Conflicts lists the conflicted files with their conflict regions (GITS-26); empty when mergeable.
	Conflicts []ConflictFile `json:"conflicts"`
}

// CreatePRInput holds the parameters for opening a new Pull Request.
type CreatePRInput struct {
	RepoID       string `json:"repoId"`
	AuthorEmail  string `json:"authorEmail"`
	Title        string `json:"title"`
	Description  string `json:"description"`
	SourceBranch string `json:"sourceBranch"`
	TargetBranch string `json:"targetBranch"`
}

// MergePRInput holds the parameters for merging an open Pull Request.
type MergePRInput struct {
	RepoID             string `json:"repoId"`
	Number             int    `json:"number"`
	MergerEmail        string `json:"mergerEmail"`
	Strategy           string `json:"strategy"` // "merge" | "squash" (defaults to repo.DefaultMergeStrategy)
	DeleteSourceBranch *bool  `json:"deleteSourceBranch,omitempty"`
}

// Service manages the Pull Request lifecycle, diff parsing, reviews, inline comments,
// `CODEOWNERS` evaluation, and bare-repository merges (`git merge-tree --write-tree` + `git commit-tree`).
type Service struct {
	meta      store.MetadataStore
	syncMgr   *store.SyncManager
	govEngine *governance.Engine
}

// NewService creates a new Pull Request Service.
func NewService(meta store.MetadataStore, syncMgr *store.SyncManager, govEngine *governance.Engine) *Service {
	return &Service{
		meta:      meta,
		syncMgr:   syncMgr,
		govEngine: govEngine,
	}
}

// CreatePullRequest opens a new Pull Request, calculates its `headSHA`, `baseSHA`, conflict status,
// and matched `CODEOWNERS` rules, and persists it in `MetadataStore`.
func (s *Service) CreatePullRequest(ctx context.Context, in CreatePRInput) (*store.PullRequest, error) {
	in.Title = strings.TrimSpace(in.Title)
	if in.Title == "" {
		return nil, fmt.Errorf("pull request title is required")
	}
	rawSource := strings.TrimSpace(in.SourceBranch)
	rawTarget := strings.TrimSpace(in.TargetBranch)
	if rawSource == "" || rawTarget == "" {
		return nil, fmt.Errorf("sourceBranch and targetBranch are required")
	}
	if err := gitserver.ValidateGitRef(rawSource); err != nil {
		return nil, fmt.Errorf("invalid sourceBranch: %w", err)
	}
	if err := gitserver.ValidateGitRef(rawTarget); err != nil {
		return nil, fmt.Errorf("invalid targetBranch: %w", err)
	}

	sourceRef := store.NormalizeBranchRef(rawSource)
	targetRef := store.NormalizeBranchRef(rawTarget)
	if err := gitserver.ValidateGitRef(sourceRef); err != nil {
		return nil, fmt.Errorf("invalid sourceBranch: %w", err)
	}
	if err := gitserver.ValidateGitRef(targetRef); err != nil {
		return nil, fmt.Errorf("invalid targetBranch: %w", err)
	}
	if sourceRef == targetRef {
		return nil, fmt.Errorf("sourceBranch and targetBranch must be different")
	}

	repoDir, _, release, err := s.syncMgr.HydrateRepo(ctx, in.RepoID)
	if err != nil {
		return nil, err
	}
	defer release()

	headSHA, err := gitserver.ResolveRef(ctx, repoDir, sourceRef)
	if err != nil {
		return nil, fmt.Errorf("source branch %q does not exist: %w", store.ShortBranchName(sourceRef), err)
	}
	targetSHA, err := gitserver.ResolveRef(ctx, repoDir, targetRef)
	if err != nil {
		return nil, fmt.Errorf("target branch %q does not exist: %w", store.ShortBranchName(targetRef), err)
	}

	baseSHA, err := gitserver.MergeBase(ctx, repoDir, targetSHA, headSHA)
	if err != nil {
		baseSHA = targetSHA
	}

	mergeRes, err := gitserver.MergeTree(ctx, repoDir, targetRef, sourceRef)
	if err != nil {
		return nil, err
	}

	codeOwnerGroups, err := s.computeRequiredCodeOwnerSummaries(ctx, repoDir, targetRef, baseSHA, headSHA)
	if err != nil {
		return nil, err
	}

	authorEmail := strings.ToLower(strings.TrimSpace(in.AuthorEmail))
	authorName, onBehalfOf := s.attributeActor(ctx, authorEmail)
	pr := &store.PullRequest{
		Title:                   in.Title,
		Description:             strings.TrimSpace(in.Description),
		AuthorEmail:             authorEmail,
		AuthorName:              authorName,
		OnBehalfOfEmail:         onBehalfOf,
		SourceBranch:            sourceRef,
		TargetBranch:            targetRef,
		HeadSHA:                 headSHA,
		BaseSHA:                 baseSHA,
		Status:                  store.PRStatusOpen,
		HasConflicts:            mergeRes.HasConflicts,
		ApprovalCount:           0,
		RequiredCodeOwnerGroups: codeOwnerGroups,
	}

	created, err := s.meta.CreatePullRequest(ctx, in.RepoID, pr)
	if err != nil {
		return nil, err
	}

	if s.govEngine != nil {
		s.govEngine.DispatchWebhooksAsync(in.RepoID, "pull_request.opened", in.AuthorEmail, created)
	}
	return created, nil
}

// GetPullRequestDetails loads a Pull Request along with its live commits, structured diff,
// inline & general comments, reviews, and merge readiness checklist.
func (s *Service) GetPullRequestDetails(ctx context.Context, repoID string, number int) (*PRDetails, error) {
	repoDir, repo, release, err := s.syncMgr.HydrateRepo(ctx, repoID)
	if err != nil {
		return nil, err
	}
	defer release()

	pr, err := s.meta.GetPullRequest(ctx, repoID, number)
	if err != nil {
		return nil, err
	}

	// Refresh live SHAs if the PR is still open.
	if pr.Status == store.PRStatusOpen {
		_ = s.refreshPRGitState(ctx, repoID, repoDir, pr)
	}

	reviews, err := s.meta.ListPRReviews(ctx, repoID, number)
	if err != nil {
		return nil, err
	}
	if reviews == nil {
		reviews = []*store.PRReview{}
	}
	comments, err := s.meta.ListPRComments(ctx, repoID, number)
	if err != nil {
		return nil, err
	}
	if comments == nil {
		comments = []*store.PRComment{}
	}

	revRange := pr.BaseSHA + ".." + pr.HeadSHA
	commits, _ := gitserver.CommitLog(ctx, repoDir, revRange, 100)
	if commits == nil {
		commits = []gitserver.CommitInfo{}
	}

	// GITS-32: back-fill display names of records created before the user set a profile name.
	names := s.newNameCache()
	names.fillPR(ctx, pr)
	names.fillReviews(ctx, reviews)
	names.fillComments(ctx, comments)

	rawDiff, _ := gitserver.DiffUnified(ctx, repoDir, pr.BaseSHA, pr.HeadSHA, false)
	parsedDiff := ParseUnifiedDiff(rawDiff)
	generalComments := AttachCommentsToDiff(parsedDiff, comments)

	readiness, err := s.evaluateMergeReadiness(ctx, repoID, repoDir, pr, reviews)
	if err != nil {
		return nil, err
	}
	if readiness.CodeOwnersEval.Groups == nil {
		readiness.CodeOwnersEval.Groups = []governance.CodeOwnerGroupStatus{}
	}

	conflicts := []ConflictFile{}
	if pr.Status == store.PRStatusOpen && readiness.HasConflicts && readiness.mergeTree != nil {
		conflicts = BuildConflictFiles(ctx, repoDir, readiness.mergeTree,
			pr.TargetBranch, readiness.mergeTreeSource,
			strings.TrimPrefix(pr.TargetBranch, "refs/heads/"), strings.TrimPrefix(pr.SourceBranch, "refs/heads/"))
	}

	return &PRDetails{
		PullRequest:     pr,
		Repository:      repo,
		Commits:         commits,
		Diff:            parsedDiff,
		Reviews:         reviews,
		AllComments:     comments,
		GeneralComments: generalComments,
		Readiness:       readiness,
		Conflicts:       conflicts,
	}, nil
}

// AddComment posts either a general PR comment or an inline diff comment (when `filePath != ""` and `line > 0`).
func (s *Service) AddComment(ctx context.Context, repoID string, number int, authorEmail, body, filePath string, line int, side string) (*store.PRComment, error) {
	body = strings.TrimSpace(body)
	if body == "" {
		return nil, fmt.Errorf("comment body is required")
	}

	pr, err := s.meta.GetPullRequest(ctx, repoID, number)
	if err != nil {
		return nil, err
	}

	cleanFile := strings.TrimPrefix(strings.TrimSpace(filePath), "/")
	normSide := strings.ToUpper(strings.TrimSpace(side))
	if cleanFile != "" && normSide != "LEFT" {
		normSide = "RIGHT"
	}

	cleanAuthor := strings.ToLower(strings.TrimSpace(authorEmail))
	authorName, onBehalfOf := s.attributeActor(ctx, cleanAuthor)
	comment := &store.PRComment{
		AuthorEmail:     cleanAuthor,
		AuthorName:      authorName,
		OnBehalfOfEmail: onBehalfOf,
		Body:            body,
		FilePath:        cleanFile,
		Line:            line,
		Side:            normSide,
	}
	if cleanFile != "" {
		comment.CommitSHA = pr.HeadSHA
	}

	if err := s.meta.AddPRComment(ctx, repoID, number, comment); err != nil {
		return nil, err
	}
	return comment, nil
}

// SubmitReview records a formal review (`APPROVED`, `CHANGES_REQUESTED`, or `COMMENTED`) on a Pull Request
// and updates the PR's approval count in Firestore.
func (s *Service) SubmitReview(ctx context.Context, repoID string, number int, reviewerEmail, state, body string) (*store.PullRequest, error) {
	return s.SubmitReviewAtHead(ctx, repoID, number, reviewerEmail, state, body, "")
}

// SubmitReviewAtHead records a formal review on a Pull Request while enforcing:
// 1. At least `RoleWrite` for `APPROVED` / `CHANGES_REQUESTED` (`RoleRead` for `COMMENTED`),
// 2. No self-approval or self-`CHANGES_REQUESTED` by the PR author, and
// 3. `HeadSHA` TOCTOU protection when `expectedHeadSHA` is provided or when the source branch moved concurrently.
func (s *Service) SubmitReviewAtHead(ctx context.Context, repoID string, number int, reviewerEmail, state, body, expectedHeadSHA string) (*store.PullRequest, error) {
	normState := strings.ToUpper(strings.TrimSpace(state))
	switch normState {
	case store.ReviewApproved, store.ReviewChangesRequested, store.ReviewCommented:
	default:
		return nil, fmt.Errorf("invalid review state %q: must be APPROVED, CHANGES_REQUESTED, or COMMENTED", state)
	}

	requiredRole := store.RoleWrite
	if normState == store.ReviewCommented {
		requiredRole = store.RoleRead
	}
	if _, _, err := auth.CheckRepoAccess(ctx, s.meta, repoID, reviewerEmail, requiredRole); err != nil {
		return nil, err
	}

	pr, err := s.meta.GetPullRequest(ctx, repoID, number)
	if err != nil {
		return nil, err
	}
	if pr.Status != store.PRStatusOpen {
		return nil, ErrInvalidPRState
	}

	normReviewer := strings.ToLower(strings.TrimSpace(reviewerEmail))
	if (normState == store.ReviewApproved || normState == store.ReviewChangesRequested) && strings.EqualFold(normReviewer, pr.AuthorEmail) {
		return nil, ErrSelfApproval
	}

	priorHeadSHA := strings.TrimSpace(pr.HeadSHA)
	wantSHA := strings.TrimSpace(expectedHeadSHA)

	// Check canonical ref in MetadataStore first so cross-instance pushes invalidate stale cached generations.
	if liveRef, refErr := s.meta.GetRef(ctx, repoID, pr.SourceBranch); refErr == nil && liveRef != nil && liveRef.SHA != "" {
		if wantSHA != "" && !strings.EqualFold(wantSHA, liveRef.SHA) {
			return nil, fmt.Errorf("%w: expected %s, current head is %s", ErrStaleReviewHead, wantSHA, liveRef.SHA)
		}
	}

	repoDir, _, release, err := s.syncMgr.HydrateRepo(ctx, repoID)
	if err != nil {
		return nil, err
	}
	defer release()

	liveHeadSHA, err := gitserver.ResolveRef(ctx, repoDir, pr.SourceBranch)
	if err != nil {
		return nil, fmt.Errorf("resolve source branch %q: %w", pr.SourceBranch, err)
	}

	_ = s.refreshPRGitState(ctx, repoID, repoDir, pr)

	if wantSHA != "" && !strings.EqualFold(wantSHA, liveHeadSHA) {
		return nil, fmt.Errorf("%w: expected %s, current head is %s", ErrStaleReviewHead, wantSHA, liveHeadSHA)
	}
	if wantSHA == "" && normState == store.ReviewApproved && priorHeadSHA != "" && !strings.EqualFold(priorHeadSHA, liveHeadSHA) {
		return nil, fmt.Errorf("%w: pull request head moved from %s to %s", ErrStaleReviewHead, priorHeadSHA, liveHeadSHA)
	}

	reviewerName, reviewerOnBehalfOf := s.attributeActor(ctx, normReviewer)
	review := &store.PRReview{
		ReviewerEmail:   normReviewer,
		ReviewerName:    reviewerName,
		OnBehalfOfEmail: reviewerOnBehalfOf,
		State:           normState,
		CommitSHA:       liveHeadSHA,
		Body:            strings.TrimSpace(body),
	}
	if err := s.meta.UpsertPRReview(ctx, repoID, number, review); err != nil {
		return nil, err
	}

	reviews, err := s.meta.ListPRReviews(ctx, repoID, number)
	if err != nil {
		return nil, err
	}
	readiness, err := s.evaluateMergeReadiness(ctx, repoID, repoDir, pr, reviews)
	if err != nil {
		return nil, err
	}
	pr.ApprovalCount = readiness.CurrentApprovals
	if err := s.meta.UpdatePullRequest(ctx, repoID, pr); err != nil {
		return nil, err
	}

	if s.govEngine != nil {
		s.govEngine.DispatchWebhooksAsync(repoID, "pull_request.reviewed", reviewerEmail, map[string]any{
			"pullRequest": pr,
			"review":      review,
		})
	}
	return pr, nil
}

// MergePullRequest verifies merge readiness (conflicts, required approvals, `CODEOWNERS`, no changes requested),
// performs a bare-repository 3-way merge (`git merge-tree --write-tree` + `git commit-tree`) using either
// `--no-ff` (`"merge"`) or `"squash"`, optionally deletes the source branch, and flushes to GCS + Firestore.
func (s *Service) MergePullRequest(ctx context.Context, in MergePRInput) (*store.PullRequest, error) {
	var mergedPR *store.PullRequest

	_, err := s.syncMgr.WithWriteLockAndFlush(ctx, in.RepoID, in.MergerEmail, func(repoDir string, repo *store.Repository) error {
		pr, err := s.meta.GetPullRequest(ctx, in.RepoID, in.Number)
		if err != nil {
			return err
		}
		if pr.Status != store.PRStatusOpen {
			return ErrInvalidPRState
		}

		if err := s.refreshPRGitState(ctx, in.RepoID, repoDir, pr); err != nil {
			return err
		}

		reviews, err := s.meta.ListPRReviews(ctx, in.RepoID, in.Number)
		if err != nil {
			return err
		}

		readiness, err := s.evaluateMergeReadiness(ctx, in.RepoID, repoDir, pr, reviews)
		if err != nil {
			return err
		}
		if !readiness.CanMerge {
			return fmt.Errorf("%w: %s", ErrMergeBlocked, strings.Join(readiness.BlockedReasons, "; "))
		}

		// Determine merge strategy ("merge" vs "squash") and verify project settings allow it.
		strategy := strings.ToLower(strings.TrimSpace(in.Strategy))
		if strategy == "" {
			strategy = repo.DefaultMergeStrategy
		}
		if strategy == "" {
			strategy = store.MergeStrategyMerge
		}
		switch strategy {
		case store.MergeStrategyMerge:
			if !repo.AllowMergeCommit {
				return fmt.Errorf("merge commits (--no-ff) are disabled for this repository")
			}
		case store.MergeStrategySquash:
			if !repo.AllowSquashMerge {
				return fmt.Errorf("squash merges are disabled for this repository")
			}
		default:
			return fmt.Errorf("unsupported merge strategy %q", strategy)
		}

		targetSHA, err := gitserver.ResolveRef(ctx, repoDir, pr.TargetBranch)
		if err != nil {
			return fmt.Errorf("resolve target branch %q: %w", pr.TargetBranch, err)
		}
		sourceSHA, err := gitserver.ResolveRef(ctx, repoDir, pr.SourceBranch)
		if err != nil {
			return fmt.Errorf("resolve source branch %q: %w", pr.SourceBranch, err)
		}

		mergeRes, err := gitserver.MergeTree(ctx, repoDir, pr.TargetBranch, pr.SourceBranch)
		if err != nil {
			return err
		}
		if mergeRes.HasConflicts {
			return fmt.Errorf("%w: %s", ErrMergeBlocked, MergeConflictMessage(pr.TargetBranch, pr.SourceBranch))
		}

		var parents []string
		var commitMsg string
		if strategy == store.MergeStrategySquash {
			parents = []string{targetSHA}
			commits, _ := gitserver.CommitLog(ctx, repoDir, targetSHA+".."+sourceSHA, 50)
			var bodyLines []string
			if pr.Description != "" {
				bodyLines = append(bodyLines, pr.Description, "")
			}
			for _, c := range commits {
				bodyLines = append(bodyLines, fmt.Sprintf("* %s (%s)", c.Subject, c.ShortSHA))
			}
			commitMsg = fmt.Sprintf("%s (#%d)", pr.Title, pr.Number)
			if len(bodyLines) > 0 {
				commitMsg += "\n\n" + strings.Join(bodyLines, "\n")
			}
		} else {
			parents = []string{targetSHA, sourceSHA}
			commitMsg = fmt.Sprintf("Merge pull request #%d from %s\n\n%s", pr.Number, store.ShortBranchName(pr.SourceBranch), pr.Title)
		}

		// GITS-32: the merge commit is authored by the person shown as merger ("Name <email>"), falling back
		// to the email as name when no display name is known.
		mergerEmail := strings.ToLower(strings.TrimSpace(in.MergerEmail))
		mergerName, mergerOnBehalfOf := s.attributeActor(ctx, mergerEmail)
		commitAuthorEmail := displayEmail(mergerEmail, mergerOnBehalfOf)
		commitAuthorName := mergerName
		if commitAuthorName == "" {
			commitAuthorName = commitAuthorEmail
		}
		mergeCommitSHA, err := gitserver.CommitTree(ctx, repoDir, mergeRes.TreeSHA, parents, commitAuthorName, commitAuthorEmail, commitMsg)
		if err != nil {
			return err
		}

		if err := gitserver.UpdateRef(ctx, repoDir, pr.TargetBranch, mergeCommitSHA); err != nil {
			return err
		}

		shouldDeleteSource := repo.AutoDeleteSourceBranch
		if in.DeleteSourceBranch != nil {
			shouldDeleteSource = *in.DeleteSourceBranch
		}
		if shouldDeleteSource && pr.SourceBranch != repo.DefaultBranch && pr.SourceBranch != pr.TargetBranch {
			// Never auto-delete a protected source branch (GITS-8), e.g. when promoting `dev` -> `stg`.
			protections, err := s.meta.ListBranchProtections(ctx, in.RepoID)
			if err != nil {
				return fmt.Errorf("load branch protections: %w", err)
			}
			if sp := governance.MatchBranchProtection(protections, pr.SourceBranch); sp == nil || !sp.BlockDeletion {
				_ = gitserver.DeleteRef(ctx, repoDir, pr.SourceBranch)
			}
		}

		pr.Status = store.PRStatusMerged
		pr.MergedByEmail = mergerEmail
		pr.MergedByName = mergerName
		pr.MergedOnBehalfOfEmail = mergerOnBehalfOf
		pr.MergeCommitSHA = mergeCommitSHA
		pr.ApprovalCount = readiness.CurrentApprovals
		mergedPR = pr
		return nil
	})
	if err != nil {
		return nil, err
	}

	if err := s.meta.UpdatePullRequest(ctx, in.RepoID, mergedPR); err != nil {
		return nil, err
	}

	if s.govEngine != nil {
		s.govEngine.DispatchWebhooksAsync(in.RepoID, "pull_request.merged", in.MergerEmail, mergedPR)
	}
	return mergedPR, nil
}

// ClosePullRequest closes an open Pull Request without merging it.
func (s *Service) ClosePullRequest(ctx context.Context, repoID string, number int, actorEmail string) (*store.PullRequest, error) {
	pr, err := s.meta.GetPullRequest(ctx, repoID, number)
	if err != nil {
		return nil, err
	}
	if pr.Status != store.PRStatusOpen {
		return nil, ErrInvalidPRState
	}
	pr.Status = store.PRStatusClosed
	if err := s.meta.UpdatePullRequest(ctx, repoID, pr); err != nil {
		return nil, err
	}
	if s.govEngine != nil {
		s.govEngine.DispatchWebhooksAsync(repoID, "pull_request.closed", actorEmail, pr)
	}
	return pr, nil
}

// SyncOpenPullRequestsOnPush recalculates `HeadSHA`, `BaseSHA`, conflict status, `CODEOWNERS`,
// and approval counts for all open PRs affected by a `git push`.
func (s *Service) SyncOpenPullRequestsOnPush(ctx context.Context, repoID, repoDir, actorEmail string, updates []store.RefUpdate) {
	touchedBranches := make(map[string]bool)
	for _, u := range updates {
		if strings.HasPrefix(u.RefName, "refs/heads/") && !gitserver.IsZeroSHA(u.NewSHA) {
			touchedBranches[u.RefName] = true
		}
	}
	if len(touchedBranches) == 0 {
		return
	}

	openPRs, err := s.meta.ListPullRequests(ctx, repoID, store.PRStatusOpen)
	if err != nil {
		return
	}

	for _, pr := range openPRs {
		if !touchedBranches[pr.SourceBranch] && !touchedBranches[pr.TargetBranch] {
			continue
		}
		if err := s.refreshPRGitState(ctx, repoID, repoDir, pr); err == nil {
			if s.govEngine != nil {
				s.govEngine.DispatchWebhooksAsync(repoID, "pull_request.updated", actorEmail, pr)
			}
		}
	}
}

func (s *Service) refreshPRGitState(ctx context.Context, repoID, repoDir string, pr *store.PullRequest) error {
	headSHA, err := gitserver.ResolveRef(ctx, repoDir, pr.SourceBranch)
	if err != nil {
		return err
	}
	targetSHA, err := gitserver.ResolveRef(ctx, repoDir, pr.TargetBranch)
	if err != nil {
		return err
	}
	baseSHA, err := gitserver.MergeBase(ctx, repoDir, targetSHA, headSHA)
	if err != nil {
		baseSHA = targetSHA
	}
	mergeRes, err := gitserver.MergeTree(ctx, repoDir, pr.TargetBranch, pr.SourceBranch)
	if err != nil {
		return err
	}
	codeOwnerGroups, _ := s.computeRequiredCodeOwnerSummaries(ctx, repoDir, pr.TargetBranch, baseSHA, headSHA)

	changed := pr.HeadSHA != headSHA || pr.BaseSHA != baseSHA || pr.HasConflicts != mergeRes.HasConflicts
	pr.HeadSHA = headSHA
	pr.BaseSHA = baseSHA
	pr.HasConflicts = mergeRes.HasConflicts
	pr.RequiredCodeOwnerGroups = codeOwnerGroups

	reviews, _ := s.meta.ListPRReviews(ctx, repoID, pr.Number)
	if readiness, err := s.evaluateMergeReadiness(ctx, repoID, repoDir, pr, reviews); err == nil {
		if pr.ApprovalCount != readiness.CurrentApprovals {
			pr.ApprovalCount = readiness.CurrentApprovals
			changed = true
		}
	}

	if changed {
		return s.meta.UpdatePullRequest(ctx, repoID, pr)
	}
	return nil
}

func (s *Service) computeRequiredCodeOwnerSummaries(ctx context.Context, repoDir, targetRef, baseSHA, headSHA string) ([]string, error) {
	rules, found, err := governance.LoadCodeOwners(ctx, repoDir, targetRef)
	if err != nil || !found {
		return nil, err
	}
	changedFiles, err := gitserver.DiffNameOnly(ctx, repoDir, baseSHA, headSHA, false)
	if err != nil {
		return nil, err
	}
	eval := governance.EvaluatePRCodeOwners(rules, changedFiles, nil)
	var summaries []string
	for _, g := range eval.Groups {
		summaries = append(summaries, governance.FormatGroupSummary(g.Pattern, g.Owners))
	}
	return summaries, nil
}

func (s *Service) evaluateMergeReadiness(ctx context.Context, repoID, repoDir string, pr *store.PullRequest, reviews []*store.PRReview) (MergeReadiness, error) {
	var readiness MergeReadiness

	repo, err := s.meta.GetRepository(ctx, repoID)
	if err != nil {
		return readiness, err
	}

	protections, err := s.meta.ListBranchProtections(ctx, repoID)
	if err != nil {
		return readiness, err
	}
	bp := governance.MatchBranchProtection(protections, pr.TargetBranch)
	dismissStale := false
	if bp != nil {
		readiness.RequiredApprovals = bp.RequiredApprovals
		readiness.RequireCodeOwners = bp.RequireCodeOwners
		readiness.RequirePassingBuild = bp.RequirePassingBuild
		dismissStale = bp.DismissStaleReviews
	}

	if pr.HeadSHA != "" {
		if runs, err := s.meta.ListBuildRuns(ctx, repoID, "", pr.HeadSHA, 1); err == nil && len(runs) > 0 && runs[0] != nil {
			readiness.BuildStatus = runs[0].Status
			readiness.BuildLogURL = runs[0].LogURL
		}
	}
	if readiness.RequirePassingBuild {
		readiness.BuildSatisfied = readiness.BuildStatus == store.BuildStatusSuccess
	} else {
		readiness.BuildSatisfied = true
	}

	// Only check live merge conflicts via `git merge-tree --write-tree` when the PR is still open.
	// Once merged (e.g. via squash merge or with source branch deleted), running merge-tree between
	// targetBranch and sourceBranch is invalid and would falsely report conflicts.
	if pr.Status == store.PRStatusOpen {
		sourceTarget := pr.SourceBranch
		if pr.HeadSHA != "" {
			sourceTarget = pr.HeadSHA
		}
		mergeRes, err := gitserver.MergeTree(ctx, repoDir, pr.TargetBranch, sourceTarget)
		if err == nil {
			readiness.HasConflicts = mergeRes.HasConflicts
			readiness.ConflictFiles = mergeRes.ConflictFiles
			readiness.mergeTree = mergeRes
			readiness.mergeTreeSource = sourceTarget
		} else {
			readiness.HasConflicts = pr.HasConflicts
		}
	} else {
		readiness.HasConflicts = false
	}

	approvedEmails := make(map[string]bool)
	for _, rev := range reviews {
		if rev == nil {
			continue
		}
		email := strings.ToLower(strings.TrimSpace(rev.ReviewerEmail))
		if email == "" {
			continue
		}
		if rev.State == store.ReviewApproved || rev.State == store.ReviewChangesRequested {
			if strings.EqualFold(email, pr.AuthorEmail) {
				continue
			}
			role, roleErr := auth.EffectiveRepoRole(ctx, s.meta, repo, email)
			if roleErr != nil || !auth.HasMinimumRole(role, store.RoleWrite) {
				continue
			}
		}
		switch rev.State {
		case store.ReviewApproved:
			if dismissStale && rev.CommitSHA != "" && rev.CommitSHA != pr.HeadSHA {
				// Stale approval on an older commit is ignored when DismissStaleReviews is active.
				continue
			}
			approvedEmails[email] = true
		case store.ReviewChangesRequested:
			readiness.ChangesRequestedBy = append(readiness.ChangesRequestedBy, email)
		}
	}

	readiness.CurrentApprovals = len(approvedEmails)
	readiness.ApprovalsSatisfied = readiness.CurrentApprovals >= readiness.RequiredApprovals

	// Evaluate CODEOWNERS on target branch
	rules, found, _ := governance.LoadCodeOwners(ctx, repoDir, pr.TargetBranch)
	if found {
		changedFiles, _ := gitserver.DiffNameOnly(ctx, repoDir, pr.BaseSHA, pr.HeadSHA, false)
		trustedDomain := governance.ExtractTrustedHandleDomain(repo.OwnerEmail)
		readiness.CodeOwnersEval = governance.EvaluatePRCodeOwnersForDomain(rules, changedFiles, approvedEmails, trustedDomain)
	} else {
		readiness.CodeOwnersEval = governance.CodeOwnersEvaluation{AllSatisfied: true}
	}

	if readiness.RequireCodeOwners {
		readiness.CodeOwnersSatisfied = readiness.CodeOwnersEval.AllSatisfied
	} else {
		readiness.CodeOwnersSatisfied = true
	}

	if pr.Status == store.PRStatusOpen {
		if readiness.HasConflicts {
			readiness.BlockedReasons = append(readiness.BlockedReasons, MergeConflictMessage(pr.TargetBranch, pr.SourceBranch))
		}
		if len(readiness.ChangesRequestedBy) > 0 {
			readiness.BlockedReasons = append(readiness.BlockedReasons, fmt.Sprintf("Changes requested by %s", strings.Join(readiness.ChangesRequestedBy, ", ")))
		}
		if !readiness.ApprovalsSatisfied {
			readiness.BlockedReasons = append(readiness.BlockedReasons, fmt.Sprintf("Requires %d approval(s) (currently %d)", readiness.RequiredApprovals, readiness.CurrentApprovals))
		}
		if !readiness.CodeOwnersSatisfied {
			for _, g := range readiness.CodeOwnersEval.Groups {
				if !g.Satisfied {
					readiness.BlockedReasons = append(readiness.BlockedReasons, fmt.Sprintf("Waiting for CODEOWNERS approval on %s (%s)", g.Pattern, strings.Join(g.Owners, ", ")))
				}
			}
		}
		if readiness.RequirePassingBuild && !readiness.BuildSatisfied {
			switch readiness.BuildStatus {
			case "", store.BuildStatusQueued, store.BuildStatusWorking:
				readiness.BlockedReasons = append(readiness.BlockedReasons, "Waiting for Cloud Build check to pass")
			default:
				readiness.BlockedReasons = append(readiness.BlockedReasons, fmt.Sprintf("Cloud Build check failed (%s)", readiness.BuildStatus))
			}
		}
	}

	readiness.CanMerge = pr.Status == store.PRStatusOpen && len(readiness.BlockedReasons) == 0
	return readiness, nil
}
