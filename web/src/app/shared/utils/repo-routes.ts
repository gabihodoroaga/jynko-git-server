/**
 * Repository page routes (GITS-12).
 *
 * `/r/:owner/:repo`       -> Overview (README only)
 * `/r/:owner/:repo/code`  -> Code browser (file tree + viewer, `?ref=&path=&view=`)
 *
 * Before GITS-12 the code browser lived at the repository root, so old links
 * (bookmarks, rendered Markdown, shared URLs) look like `/r/o/r?path=src&view=blob`.
 * Those are redirected to the Code tab with the same query parameters.
 */

/** Query parameters that only make sense on the code browser. */
const CODE_BROWSER_PARAMS = ['path', 'view'] as const;

/** True when root-route query parameters address a file/folder (legacy code-browser link). */
export function isLegacyCodeBrowserQuery(queryParams: Record<string, unknown> | null | undefined): boolean {
  if (!queryParams) {
    return false;
  }
  return CODE_BROWSER_PARAMS.some((key) => {
    const value = queryParams[key];
    return value !== undefined && value !== null && value !== '';
  });
}

/** Router commands for the code browser of a repository. */
export function repoCodeCommands(owner: string, repo: string): string[] {
  return ['/r', owner, repo, 'code'];
}
