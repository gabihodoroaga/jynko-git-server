/**
 * Pure state helpers for the lazily-loaded repository file tree (GITS-11).
 *
 * The tree keeps one listing per loaded directory (keyed by its repo path,
 * '' = root) plus the set of expanded directories, and flattens them into
 * the visible rows that the sidebar renders.
 */

/** Minimal tree entry shape (subset of the API `TreeEntry`). */
export interface FileTreeEntry {
  type: 'blob' | 'tree';
  name: string;
  path: string;
}

export interface DirListing {
  status: 'loading' | 'loaded' | 'error';
  entries: FileTreeEntry[];
}

/** Directory path -> its listing ('' is the repository root). */
export type DirListings = Record<string, DirListing>;

export interface FileTreeRow {
  entry: FileTreeEntry;
  depth: number;
  /** Directories only: whether the directory is expanded. */
  expanded: boolean;
  /** Directories only: expanded but its listing is still loading / failed. */
  status?: DirListing['status'];
}

/** Directories first, then files; each group sorted case-insensitively by name. */
export function sortTreeEntries<T extends FileTreeEntry>(entries: readonly T[]): T[] {
  return [...entries].sort((a, b) => {
    if (a.type !== b.type) {
      return a.type === 'tree' ? -1 : 1;
    }
    const byName = a.name.localeCompare(b.name, undefined, { sensitivity: 'base', numeric: true });
    return byName !== 0 ? byName : a.name.localeCompare(b.name);
  });
}

/** Parent directory of a repo path ('' for top-level entries). */
export function parentDir(path: string): string {
  const parts = (path || '').split('/').filter(Boolean);
  parts.pop();
  return parts.join('/');
}

/**
 * Directories that must be expanded so `path` is visible, from the top down.
 * With `includeSelf` the path itself is included (used when it is a directory).
 * Example: ancestorDirs('a/b/c.go') -> ['a', 'a/b'].
 */
export function ancestorDirs(path: string, includeSelf = false): string[] {
  const parts = (path || '').split('/').filter(Boolean);
  const count = includeSelf ? parts.length : parts.length - 1;
  const out: string[] = [];
  for (let i = 1; i <= count; i++) {
    out.push(parts.slice(0, i).join('/'));
  }
  return out;
}

/** Flattens the loaded listings into the rows visible in the sidebar (depth-first). */
export function visibleTreeRows(listings: DirListings, expanded: ReadonlySet<string>): FileTreeRow[] {
  const rows: FileTreeRow[] = [];
  const walk = (dir: string, depth: number) => {
    const listing = listings[dir];
    if (!listing) {
      return;
    }
    for (const entry of sortTreeEntries(listing.entries)) {
      if (entry.type === 'tree') {
        const isOpen = expanded.has(entry.path);
        const child = listings[entry.path];
        rows.push({ entry, depth, expanded: isOpen, status: isOpen ? child?.status ?? 'loading' : undefined });
        if (isOpen) {
          walk(entry.path, depth + 1);
        }
      } else {
        rows.push({ entry, depth, expanded: false });
      }
    }
  };
  walk('', 0);
  return rows;
}
