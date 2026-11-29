/**
 * GITS-26: presentation helpers for the pull request "Merge conflicts" panel.
 * Pure functions so they can be unit tested with `node --test`.
 */
import type { ConflictFile, ConflictLine, ConflictLineKind } from '../../core/models/api.models';

/** Short branch name, e.g. "refs/heads/dev" -> "dev". */
export function shortBranch(ref: string | null | undefined): string {
  return (ref ?? '').replace(/^refs\/heads\//, '');
}

/**
 * Human label for a conflict marker row. The raw `<<<<<<<` / `=======` / `>>>>>>>` text is replaced
 * by which side the following (or preceding) lines come from.
 */
export function conflictMarkerLabel(line: ConflictLine, targetBranch: string, sourceBranch: string): string {
  switch (line.marker) {
    case 'start':
      return `Target branch (${shortBranch(targetBranch)})`;
    case 'base':
      return 'Common ancestor';
    case 'separator':
      return `Source branch (${shortBranch(sourceBranch)})`;
    case 'end':
      return 'End of conflict';
    default:
      return line.text;
  }
}

/** CSS class for a conflict line (defined in styles.css, Editorial Swiss tokens). */
export function conflictLineClass(kind: ConflictLineKind): string {
  return `conflict-line-${kind}`;
}

/** One-character gutter sign shown before each line. */
export function conflictLineSign(kind: ConflictLineKind): string {
  switch (kind) {
    case 'target':
      return '<';
    case 'source':
      return '>';
    case 'base':
      return '|';
    default:
      return ' ';
  }
}

/** "1 conflicting file" / "3 conflicting files", with the number of conflict regions when known. */
export function conflictSummary(files: readonly ConflictFile[] | null | undefined): string {
  const list = files ?? [];
  const fileWord = list.length === 1 ? 'file' : 'files';
  const regions = list.reduce((n, f) => n + (f.conflictCount || 0), 0);
  const base = `${list.length} conflicting ${fileWord}`;
  if (regions === 0) {
    return base;
  }
  return `${base}, ${regions} ${regions === 1 ? 'conflict' : 'conflicts'}`;
}

/** Explanation shown when a file has no conflict regions to display. */
export function conflictFallbackNote(file: ConflictFile): string {
  if (file.isBinary) {
    return 'Binary file: both branches changed it and it cannot be merged automatically.';
  }
  if (file.truncated && file.hunks.length === 0) {
    return 'File is too large to display its conflicts.';
  }
  if (!file.inSource || !file.inTarget) {
    return 'One branch deleted this file while the other modified it.';
  }
  return 'No conflict markers to show for this file.';
}

/** Stable DOM id for a conflicted file card. */
export function conflictAnchorId(path: string): string {
  return 'conflict-' + path.replace(/[^a-zA-Z0-9_-]+/g, '-');
}

/** GITS-28: one step of the manual conflict-resolution guide. */
export interface ConflictResolutionStep {
  text: string;
  command?: string;
}

/**
 * GITS-28: steps to resolve conflicts manually: pull the destination (target) branch, merge it into
 * the PR's source branch, fix the conflicts, commit and push again.
 */
export function conflictResolutionSteps(targetBranch: string, sourceBranch: string): ConflictResolutionStep[] {
  const target = shortBranch(targetBranch);
  const source = shortBranch(sourceBranch);
  return [
    { text: `Pull the latest ${target} (the destination branch)`, command: 'git fetch origin' },
    { text: `Switch to your branch ${source} and make sure it is up to date`, command: `git switch ${source} && git pull` },
    { text: `Merge ${target} into ${source}`, command: `git merge origin/${target}` },
    { text: 'Fix the conflicts in the files marked as conflicted, then stage them', command: 'git add -A' },
    { text: 'Commit the merge', command: 'git commit' },
    { text: `Push ${source} again; this pull request updates automatically`, command: `git push origin ${source}` }
  ];
}

/** GITS-28: true for the backend's merge-conflict blocked reason (rendered as a step-by-step guide instead). */
export function isMergeConflictReason(reason: string): boolean {
  return /^merge conflicts\b/i.test(reason.trim());
}
