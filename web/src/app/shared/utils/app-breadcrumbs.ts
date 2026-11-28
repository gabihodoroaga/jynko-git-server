/**
 * Top bar breadcrumb helpers (GITS-14).
 *
 * The app top bar shows a "Repositories" breadcrumb on top-level pages and,
 * since GITS-15, only `owner/repo` on repository pages.
 */

export type RepoSection = 'overview' | 'code' | 'pulls' | 'compare' | 'settings' | 'other';

export interface RepoRouteInfo {
  owner: string;
  repo: string;
  section: RepoSection;
}

const SECTIONS: readonly RepoSection[] = ['code', 'pulls', 'compare', 'settings'];

function safeDecode(segment: string): string {
  try {
    return decodeURIComponent(segment);
  } catch {
    return segment;
  }
}

/**
 * Parses a router URL (`/r/:owner/:repo[/section/...][?query][#fragment]`).
 * Returns null for non-repository pages.
 */
export function parseRepoRoute(url: string | null | undefined): RepoRouteInfo | null {
  const path = (url || '').split(/[?#]/)[0];
  const parts = path.split('/').filter(Boolean);
  if (parts.length < 3 || parts[0] !== 'r') {
    return null;
  }
  const owner = safeDecode(parts[1]);
  const repo = safeDecode(parts[2]);
  if (!owner || !repo) {
    return null;
  }
  const child = parts[3];
  const section: RepoSection = !child
    ? 'overview'
    : (SECTIONS as readonly string[]).includes(child)
      ? (child as RepoSection)
      : 'other';
  return { owner, repo, section };
}

/**
 * Repository pages that render edge-to-edge (no page padding), so the top bar,
 * tabs and page content stack without gaps. Since GITS-15 this covers every
 * repository section (overview, code, pull requests, compare, settings).
 */
export function isFlushRepoSection(info: RepoRouteInfo | null): boolean {
  return info !== null;
}

/** GITS-15: true for the home page (repository table), ignoring query/fragment. */
export function isHomeRoute(url: string | null | undefined): boolean {
  const path = (url || '/').split(/[?#]/)[0];
  return path === '' || path === '/';
}

/**
 * GITS-15: tooltip of the repo breadcrumb: `owner/repo` plus the description,
 * when there is one.
 */
export function repoBreadcrumbTitle(info: RepoRouteInfo | null, description?: string | null): string {
  if (!info) {
    return '';
  }
  const full = `${info.owner}/${info.repo}`;
  const desc = (description || '').trim();
  return desc ? `${full} — ${desc}` : full;
}
