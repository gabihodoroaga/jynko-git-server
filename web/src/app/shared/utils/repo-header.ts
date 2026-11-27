/**
 * Helpers for the repository header and code page toolbar (GITS-13).
 */

/** Subset of `Repository` needed to describe a CSR mirror. */
export interface CsrMirrorInfo {
  description?: string;
  csrProject?: string;
  csrRepoName?: string;
  csrWriteThroughMirror?: boolean;
  csrLastSyncedAt?: string;
  csrLastSyncStatus?: string;
}

const CSR_IMPORT_PREFIX = 'Imported from Cloud Source Repositories';

export function isCsrMirror(repo: CsrMirrorInfo | null | undefined): boolean {
  return Boolean(repo?.csrRepoName);
}

/**
 * True for the description the CSR importer generates automatically
 * ("Imported from Cloud Source Repositories (project/repo)"). That text only
 * repeats the mirror details, which now live in the "CSR Mirror" tooltip.
 */
export function isCsrImportDescription(repo: CsrMirrorInfo | null | undefined): boolean {
  return isCsrMirror(repo) && (repo?.description || '').trim().startsWith(CSR_IMPORT_PREFIX);
}

/** Description to show under the repository name ('' when there is nothing useful to show). */
export function visibleRepoDescription(repo: CsrMirrorInfo | null | undefined): string {
  if (!repo || isCsrImportDescription(repo)) {
    return '';
  }
  return (repo.description || '').trim();
}

/** Detail lines for the "CSR Mirror" badge tooltip. */
export function csrMirrorDetails(
  repo: CsrMirrorInfo | null | undefined,
  formatDate: (iso: string) => string = (iso) => iso
): string[] {
  if (!isCsrMirror(repo) || !repo) {
    return [];
  }
  const source = repo.csrProject ? `${repo.csrProject}/${repo.csrRepoName}` : `${repo.csrRepoName}`;
  const lines = [
    `Cloud Source Repositories: ${source}`,
    `Write-through mirror: ${repo.csrWriteThroughMirror ? 'on' : 'off'}`
  ];
  if (hasTimestamp(repo.csrLastSyncedAt)) {
    const status = repo.csrLastSyncStatus ? ` (${repo.csrLastSyncStatus})` : '';
    lines.push(`Last sync: ${formatDate(repo.csrLastSyncedAt as string)}${status}`);
  } else if (repo.csrLastSyncStatus) {
    lines.push(`Last sync: ${repo.csrLastSyncStatus}`);
  }
  return lines;
}

/** False for empty values and Go's zero time (`0001-01-01T00:00:00Z`, i.e. "never"). */
function hasTimestamp(iso: string | undefined): boolean {
  if (!iso) {
    return false;
  }
  const t = Date.parse(iso);
  return !Number.isNaN(t) && new Date(t).getUTCFullYear() > 1970;
}

/** Code page sub-view selected with the Files | Commits toggle (`?tab=commits`). */
export type CodeTab = 'files' | 'commits';

export function parseCodeTab(value: string | null | undefined): CodeTab {
  return value === 'commits' ? 'commits' : 'files';
}
