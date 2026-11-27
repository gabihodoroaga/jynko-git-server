/**
 * Top bar breadcrumb helpers (GITS-14).
 *
 * The app top bar shows `Repositories / owner/repo` instead of a separate
 * "Repositories" button and repository header card.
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
 * tabs, branch toolbar and file panes stack without gaps.
 */
export function isFlushRepoSection(info: RepoRouteInfo | null): boolean {
  return info?.section === 'code';
}
