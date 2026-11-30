/**
 * GITS-10: pure helpers for the pull request "changed files" panel (tree and list views).
 */

/** Minimal subset of the API `FileDiff` the panel needs. */
export interface ChangedFileSource {
  displayPath: string;
  oldPath?: string;
  newPath?: string;
  isNew?: boolean;
  isDeleted?: boolean;
  isRenamed?: boolean;
  isBinary?: boolean;
  additions: number;
  deletions: number;
}

export type ChangeStatus = 'added' | 'deleted' | 'renamed' | 'modified';

export function changeStatus(f: ChangedFileSource): ChangeStatus {
  if (f.isNew) return 'added';
  if (f.isDeleted) return 'deleted';
  if (f.isRenamed) return 'renamed';
  return 'modified';
}

/** One-letter badge (A / D / R / M) for a change status. */
export function changeStatusLetter(status: ChangeStatus): string {
  return { added: 'A', deleted: 'D', renamed: 'R', modified: 'M' }[status];
}

export function changeStatusLabel(status: ChangeStatus): string {
  return { added: 'Added', deleted: 'Deleted', renamed: 'Renamed', modified: 'Modified' }[status];
}

/** Last path segment ("web/src/a.ts" -> "a.ts"). */
export function baseName(path: string): string {
  const parts = path.split('/').filter(Boolean);
  return parts.length ? parts[parts.length - 1] : path;
}

/** Directory part ("web/src/a.ts" -> "web/src", top-level -> ""). */
export function dirName(path: string): string {
  const parts = path.split('/').filter(Boolean);
  parts.pop();
  return parts.join('/');
}

const byPath = (a: string, b: string) => a.localeCompare(b, undefined, { sensitivity: 'base', numeric: true });

/** Flat list view: files sorted by full path. */
export function sortedChangedFiles<T extends ChangedFileSource>(files: readonly T[]): T[] {
  return [...files].sort((a, b) => byPath(a.displayPath, b.displayPath));
}

export interface ChangedTreeRow<T extends ChangedFileSource = ChangedFileSource> {
  kind: 'dir' | 'file';
  /** Directory path (dirs) or file display path (files); unique per row. */
  path: string;
  /** Label shown in the row; compressed directory chains are joined with "/". */
  name: string;
  depth: number;
  /** Dirs only. */
  expanded: boolean;
  /** Files only. */
  file?: T;
}

interface DirNode<T> {
  path: string;
  dirs: Map<string, DirNode<T>>;
  files: T[];
}

/**
 * Tree view rows (depth-first, directories before files, both sorted by name).
 * Chains of directories that contain a single sub-directory and no files are compressed into one row
 * (e.g. "web/src/app"), like most code review tools. Directories in `collapsed` hide their children.
 */
export function changedFileTreeRows<T extends ChangedFileSource>(
  files: readonly T[],
  collapsed: ReadonlySet<string> = new Set()
): ChangedTreeRow<T>[] {
  const root: DirNode<T> = { path: '', dirs: new Map(), files: [] };
  for (const f of files) {
    const parts = f.displayPath.split('/').filter(Boolean);
    let node = root;
    for (let i = 0; i < parts.length - 1; i++) {
      const p = parts.slice(0, i + 1).join('/');
      let next = node.dirs.get(parts[i]);
      if (!next) {
        next = { path: p, dirs: new Map(), files: [] };
        node.dirs.set(parts[i], next);
      }
      node = next;
    }
    node.files.push(f);
  }

  const rows: ChangedTreeRow<T>[] = [];
  const walk = (node: DirNode<T>, depth: number) => {
    const dirNames = [...node.dirs.keys()].sort(byPath);
    for (const name of dirNames) {
      let dir = node.dirs.get(name)!;
      let label = name;
      while (dir.files.length === 0 && dir.dirs.size === 1) {
        const [childName, child] = [...dir.dirs.entries()][0];
        label += '/' + childName;
        dir = child;
      }
      const expanded = !collapsed.has(dir.path);
      rows.push({ kind: 'dir', path: dir.path, name: label, depth, expanded });
      if (expanded) {
        walk(dir, depth + 1);
      }
    }
    for (const f of [...node.files].sort((a, b) => byPath(baseName(a.displayPath), baseName(b.displayPath)))) {
      rows.push({ kind: 'file', path: f.displayPath, name: baseName(f.displayPath), depth, expanded: false, file: f });
    }
  };
  walk(root, 0);
  return rows;
}

/** Stable DOM id of a file's diff card, used to scroll the diff panel to it. */
export function diffFileAnchorId(path: string): string {
  return 'diff-' + path.replace(/[^a-zA-Z0-9_-]+/g, '-');
}

export type ChangedFilesView = 'tree' | 'list';

export const CHANGED_FILES_VIEW_KEY = 'jynko.pr.changedFilesView';

/** Reads the remembered view mode (defaults to "tree"); tolerant of missing/blocked storage. */
export function loadChangedFilesView(storage: Pick<Storage, 'getItem'> | null | undefined): ChangedFilesView {
  try {
    return storage?.getItem(CHANGED_FILES_VIEW_KEY) === 'list' ? 'list' : 'tree';
  } catch {
    return 'tree';
  }
}

export function saveChangedFilesView(storage: Pick<Storage, 'setItem'> | null | undefined, view: ChangedFilesView): void {
  try {
    storage?.setItem(CHANGED_FILES_VIEW_KEY, view);
  } catch {
    // Storage unavailable (private mode / quota); the choice simply isn't remembered.
  }
}
