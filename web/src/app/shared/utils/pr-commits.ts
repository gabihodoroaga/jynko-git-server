/**
 * GITS-25: helpers for the collapsible commit list on the pull request page.
 */

/** Maximum number of commits the PR details API returns (`CommitLog(..., 100)` in internal/pr/service.go). */
export const PR_COMMITS_LIMIT = 100;

/** "1 commit" / "12 commits". */
export function commitCountLabel(count: number): string {
  return `${count} ${count === 1 ? 'commit' : 'commits'}`;
}

/** True when the list may have been cut off at the API limit. */
export function isCommitListTruncated(count: number, limit: number = PR_COMMITS_LIMIT): boolean {
  return count >= limit;
}
