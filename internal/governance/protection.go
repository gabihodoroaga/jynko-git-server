package governance

import (
	"context"
	"fmt"
	"path"
	"strings"

	"github.com/gabihodoroaga/jynko-git-server/internal/gitserver"
	"github.com/gabihodoroaga/jynko-git-server/internal/store"
)

// MatchBranchProtection finds all BranchProtection rules on a repository that match `refName`
// (e.g. "refs/heads/main" or "main") and returns a merged effective protection rule if any match.
func MatchBranchProtection(rules []*store.BranchProtection, refName string) *store.BranchProtection {
	if !strings.HasPrefix(refName, "refs/heads/") && strings.HasPrefix(refName, "refs/") {
		// Tags and non-branch refs are not matched by branch protection rules.
		return nil
	}
	shortBranch := store.ShortBranchName(refName)

	var matched []*store.BranchProtection
	for _, r := range rules {
		if r == nil {
			continue
		}
		if matchBranchPattern(r.Pattern, shortBranch) {
			matched = append(matched, r)
		}
	}
	if len(matched) == 0 {
		return nil
	}

	// Combine all matching rules using the most restrictive settings.
	combined := &store.BranchProtection{
		ID:      matched[0].ID,
		Pattern: matched[0].Pattern,
	}
	for _, m := range matched {
		if m.BlockDirectPush {
			combined.BlockDirectPush = true
		}
		if m.BlockForcePush {
			combined.BlockForcePush = true
		}
		if m.BlockDeletion {
			combined.BlockDeletion = true
		}
		if m.RequireCodeOwners {
			combined.RequireCodeOwners = true
		}
		if m.DismissStaleReviews {
			combined.DismissStaleReviews = true
		}
		if m.RequirePassingBuild {
			combined.RequirePassingBuild = true
		}
		if m.RequiredApprovals > combined.RequiredApprovals {
			combined.RequiredApprovals = m.RequiredApprovals
		}
	}
	return combined
}

func matchBranchPattern(pattern, branch string) bool {
	pattern = store.ShortBranchName(strings.TrimSpace(pattern))
	branch = store.ShortBranchName(strings.TrimSpace(branch))
	if pattern == "" || branch == "" {
		return false
	}
	if pattern == "*" || pattern == "**" || pattern == branch {
		return true
	}
	if strings.HasSuffix(pattern, "/*") {
		prefix := strings.TrimSuffix(pattern, "*")
		if strings.HasPrefix(branch, prefix) {
			return true
		}
	}
	if strings.HasSuffix(pattern, "/**") {
		prefix := strings.TrimSuffix(pattern, "**")
		if strings.HasPrefix(branch, prefix) {
			return true
		}
	}
	ok, err := path.Match(pattern, branch)
	return err == nil && ok
}

// EvaluatePushProtection validates a single ref update during `git push` against the repository's BranchProtection rules.
func EvaluatePushProtection(ctx context.Context, repoDir string, rules []*store.BranchProtection, update store.RefUpdate) error {
	bp := MatchBranchProtection(rules, update.RefName)
	if bp == nil {
		return nil
	}
	shortBranch := store.ShortBranchName(update.RefName)

	// 1. Check branch deletion (`newSHA == 0000...`).
	if gitserver.IsZeroSHA(update.NewSHA) {
		if bp.BlockDeletion {
			return fmt.Errorf("[REJECTED] Branch %q is protected and cannot be deleted", shortBranch)
		}
		return nil
	}

	// 2. Check direct push block.
	if bp.BlockDirectPush {
		return fmt.Errorf("[REJECTED] Branch %q is protected. Please push to a feature branch and open a Pull Request", shortBranch)
	}

	// 3. Check non-fast-forward force push (`oldSHA != 0000...` and `oldSHA` is not an ancestor of `newSHA`).
	if !gitserver.IsZeroSHA(update.OldSHA) && bp.BlockForcePush {
		isFF, err := gitserver.IsAncestor(ctx, repoDir, update.OldSHA, update.NewSHA)
		if err != nil {
			return fmt.Errorf("verify fast-forward on protected branch %q: %w", shortBranch, err)
		}
		if !isFF {
			return fmt.Errorf("[REJECTED] Force-push to protected branch %q is blocked", shortBranch)
		}
	}

	return nil
}

// IsBranchProtected reports whether `refName` is "protected" in the GITS-8 sense: at least one matching
// rule blocks force-pushes or deletion. Rules that only carry review requirements (approvals, CODEOWNERS)
// or only block direct pushes do not, on their own, mark a branch as protected.
func IsBranchProtected(rules []*store.BranchProtection, refName string) bool {
	bp := MatchBranchProtection(rules, refName)
	return bp != nil && (bp.BlockForcePush || bp.BlockDeletion)
}

// HasNonProtectionSettings reports whether a rule carries settings beyond the force-push/deletion
// protection flags (direct push block, approvals, CODEOWNERS, stale-review dismissal).
func HasNonProtectionSettings(bp *store.BranchProtection) bool {
	return bp != nil && (bp.BlockDirectPush || bp.RequiredApprovals > 0 || bp.RequireCodeOwners || bp.DismissStaleReviews)
}
