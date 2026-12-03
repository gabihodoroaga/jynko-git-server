/**
 * GITS-34: helpers for the code page ref picker (branches and tags).
 * Tags are addressed by their full ref (`refs/tags/<name>`) so they never clash with a branch name.
 */
export const TAG_REF_PREFIX = 'refs/tags/';

export function isTagRef(ref: string | null | undefined): boolean {
  return (ref ?? '').trim().startsWith(TAG_REF_PREFIX);
}

/** Display name of a ref: strips `refs/heads/` and `refs/tags/`. */
export function shortRefName(ref: string | null | undefined): string {
  const r = (ref ?? '').trim();
  if (r.startsWith('refs/heads/')) return r.slice('refs/heads/'.length);
  if (r.startsWith(TAG_REF_PREFIX)) return r.slice(TAG_REF_PREFIX.length);
  return r;
}

/** Tags newest-version first (natural order, so v1.10.0 sorts above v1.9.0). */
export function sortTagsNewestFirst<T extends { name: string }>(tags: readonly T[]): T[] {
  return [...tags].sort((a, b) => b.name.localeCompare(a.name, undefined, { numeric: true, sensitivity: 'base' }));
}
