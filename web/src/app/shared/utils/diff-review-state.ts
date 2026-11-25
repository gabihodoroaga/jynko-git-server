/**
 * Per-file "Viewed" tracking for the pull request diff (GITS-4).
 *
 * Viewed state is stored in the browser (localStorage), keyed per user and
 * pull request. Each viewed file stores a fingerprint of its diff, so a file
 * automatically becomes "unviewed" again when new commits change it, the same
 * way GitHub handles it.
 */

/** Minimal shape of a file diff needed to fingerprint it (subset of `FileDiff`). */
export interface FingerprintableFile {
  displayPath: string;
  oldPath?: string;
  newPath?: string;
  isBinary?: boolean;
  additions?: number;
  deletions?: number;
  hunks?: { header: string; lines: { prefix: string; content: string }[] }[];
}

/** Map of file display path -> fingerprint of the diff that was marked viewed. */
export type ViewedFiles = Record<string, string>;

/** Minimal storage interface (satisfied by `window.localStorage`). */
export interface KeyValueStorage {
  getItem(key: string): string | null;
  setItem(key: string, value: string): void;
  removeItem(key: string): void;
}

const STORAGE_PREFIX = 'jynko.pr-viewed.v1';

/** 32-bit FNV-1a hash rendered as 8 hex chars. Fast, stable, non-cryptographic. */
function fnv1a(text: string, seed = 0x811c9dc5): number {
  let h = seed >>> 0;
  for (let i = 0; i < text.length; i++) {
    h ^= text.charCodeAt(i);
    h = Math.imul(h, 0x01000193) >>> 0;
  }
  return h;
}

/** Fingerprint of a file's diff content; changes whenever the diff changes. */
export function fileFingerprint(file: FingerprintableFile): string {
  let h = fnv1a(`${file.oldPath ?? ''}\u0000${file.newPath ?? ''}\u0000${file.isBinary ? 1 : 0}\u0000${file.additions ?? 0}/${file.deletions ?? 0}`);
  for (const hunk of file.hunks ?? []) {
    h = fnv1a(`\u0001${hunk.header}`, h);
    for (const line of hunk.lines ?? []) {
      h = fnv1a(`\u0002${line.prefix}${line.content}`, h);
    }
  }
  return h.toString(16).padStart(8, '0');
}

/** localStorage key for one user's viewed files on one pull request. */
export function viewedStorageKey(owner: string, repo: string, prNumber: number, userEmail?: string): string {
  return `${STORAGE_PREFIX}:${(userEmail || 'anonymous').toLowerCase()}:${owner}/${repo}#${prNumber}`;
}

export function loadViewedFiles(storage: KeyValueStorage | null | undefined, key: string): ViewedFiles {
  if (!storage) {
    return {};
  }
  try {
    const raw = storage.getItem(key);
    if (!raw) {
      return {};
    }
    const parsed: unknown = JSON.parse(raw);
    if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) {
      return {};
    }
    const out: ViewedFiles = {};
    for (const [path, fp] of Object.entries(parsed as Record<string, unknown>)) {
      if (typeof fp === 'string') {
        out[path] = fp;
      }
    }
    return out;
  } catch {
    return {};
  }
}

export function saveViewedFiles(storage: KeyValueStorage | null | undefined, key: string, viewed: ViewedFiles): void {
  if (!storage) {
    return;
  }
  try {
    if (Object.keys(viewed).length === 0) {
      storage.removeItem(key);
    } else {
      storage.setItem(key, JSON.stringify(viewed));
    }
  } catch {
    // Storage full / disabled (private mode): viewed state just won't persist.
  }
}

/** True when the file was marked viewed and its diff has not changed since. */
export function isFileViewed(viewed: ViewedFiles, file: FingerprintableFile): boolean {
  const fp = viewed[file.displayPath];
  return fp !== undefined && fp === fileFingerprint(file);
}

/** Returns a new map with the file marked viewed (true) or unviewed (false). */
export function setFileViewed(viewed: ViewedFiles, file: FingerprintableFile, isViewed: boolean): ViewedFiles {
  const next = { ...viewed };
  if (isViewed) {
    next[file.displayPath] = fileFingerprint(file);
  } else {
    delete next[file.displayPath];
  }
  return next;
}

/**
 * Drops entries for files that are no longer in the diff or whose diff changed
 * since they were marked viewed, so stale state does not pile up in storage.
 */
export function pruneViewedFiles(viewed: ViewedFiles, files: FingerprintableFile[]): ViewedFiles {
  const next: ViewedFiles = {};
  for (const file of files) {
    if (isFileViewed(viewed, file)) {
      next[file.displayPath] = viewed[file.displayPath];
    }
  }
  return next;
}
