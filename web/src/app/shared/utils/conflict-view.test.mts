// GITS-26: PR merge-conflict view helpers. Run with `npm test`.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import {
  conflictAnchorId,
  conflictFallbackNote,
  conflictLineClass,
  conflictLineSign,
  conflictMarkerLabel,
  conflictResolutionSteps,
  isMergeConflictReason,
  conflictSummary,
  shortBranch
} from './conflict-view.ts';
import type { ConflictFile } from '../../core/models/api.models';

const file = (over: Partial<ConflictFile> = {}): ConflictFile => ({
  path: 'internal/app.go',
  status: 'Both modified',
  types: ['contents'],
  messages: [],
  inBase: true,
  inTarget: true,
  inSource: true,
  isBinary: false,
  truncated: false,
  conflictCount: 1,
  hunks: [],
  ...over
});

test('marker rows are labelled with the side and branch instead of raw markers', () => {
  const start = { number: 3, kind: 'marker' as const, marker: 'start' as const, text: '<<<<<<< dev' };
  const sep = { number: 5, kind: 'marker' as const, marker: 'separator' as const, text: '=======' };
  const base = { number: 4, kind: 'marker' as const, marker: 'base' as const, text: '||||||| base' };
  const end = { number: 7, kind: 'marker' as const, marker: 'end' as const, text: '>>>>>>> feat/x' };
  assert.equal(conflictMarkerLabel(start, 'refs/heads/dev', 'refs/heads/feat/x'), 'Target branch (dev)');
  assert.equal(conflictMarkerLabel(sep, 'refs/heads/dev', 'refs/heads/feat/x'), 'Source branch (feat/x)');
  assert.equal(conflictMarkerLabel(base, 'dev', 'feat/x'), 'Common ancestor');
  assert.equal(conflictMarkerLabel(end, 'dev', 'feat/x'), 'End of conflict');
});

test('line classes and gutter signs distinguish target, source, base and context', () => {
  assert.equal(conflictLineClass('target'), 'conflict-line-target');
  assert.equal(conflictLineClass('source'), 'conflict-line-source');
  assert.deepEqual(['target', 'source', 'base', 'context'].map((k) => conflictLineSign(k as never)), ['<', '>', '|', ' ']);
  const css = readFileSync(new URL('../../../styles.css', import.meta.url), 'utf8');
  for (const k of ['context', 'target', 'base', 'source', 'marker']) {
    assert.match(css, new RegExp(`\\.conflict-line-${k}\\s*\\{`), `styles.css defines .conflict-line-${k}`);
  }
});

test('summary counts files and conflict regions', () => {
  assert.equal(conflictSummary([]), '0 conflicting files');
  assert.equal(conflictSummary([file()]), '1 conflicting file, 1 conflict');
  assert.equal(conflictSummary([file({ conflictCount: 2 }), file({ path: 'b', conflictCount: 0 })]), '2 conflicting files, 2 conflicts');
  assert.equal(conflictSummary([file({ conflictCount: 0 })]), '1 conflicting file');
  assert.equal(conflictSummary(null), '0 conflicting files');
});

test('fallback note explains files without displayable conflict regions', () => {
  assert.match(conflictFallbackNote(file({ isBinary: true, types: ['binary'] })), /Binary file/);
  assert.match(conflictFallbackNote(file({ inSource: false, types: ['modify/delete'] })), /deleted/);
  assert.match(conflictFallbackNote(file({ truncated: true })), /too large/);
});

test('anchor ids and resolution commands', () => {
  assert.equal(conflictAnchorId('web/src/app (x).ts'), 'conflict-web-src-app-x-ts');
  assert.equal(shortBranch('refs/heads/feat/gits-26'), 'feat/gits-26');
  const cmds = conflictResolutionSteps('refs/heads/dev', 'refs/heads/feat/x').map((st) => st.command).join('\n');
  assert.match(cmds, /git switch feat\/x/);
  assert.match(cmds, /git merge origin\/dev/);
  assert.match(cmds, /git push origin feat\/x/);
});

test('PR detail page renders the conflicts panel with files and both sides', () => {
  const src = readFileSync(new URL('../../features/repo/pulls/pull-detail.component.ts', import.meta.url), 'utf8');
  assert.match(src, /@if \(d\.pullRequest\.status === 'open' && d\.conflicts\?\.length\)/, 'panel shown only for open PRs with conflicts');
  for (const id of ['pr-conflicts', 'conflict-file-list', 'conflict-file', 'conflict-hunks', 'conflict-messages', 'view-conflicts-link', 'conflict-resolve-help']) {
    assert.match(src, new RegExp(`data-testid="${id}"`), `template has ${id}`);
  }
  assert.match(src, /conflictMarkerLabel\(ln, d\.pullRequest\.targetBranch, d\.pullRequest\.sourceBranch\)/);
  assert.match(src, /\[class\]="conflictLineClass\(ln\.kind\)"/);
  assert.doesNotMatch(src.slice(src.indexOf('data-testid="pr-conflicts"'), src.indexOf('<!-- Unified Diff')), /shadow-/, 'no drop shadows');
});

test('GITS-28: resolution guide tells the user to pull the target, merge it into the source, fix, commit and push', () => {
  const steps = conflictResolutionSteps('refs/heads/dev', 'refs/heads/feat/x');
  assert.deepEqual(steps.map((s) => s.command), [
    'git fetch origin',
    'git switch feat/x && git pull',
    'git merge origin/dev',
    'git add -A',
    'git commit',
    'git push origin feat/x'
  ]);
  const text = steps.map((s) => s.text).join(' | ');
  assert.match(text, /Pull the latest dev/);
  assert.match(text, /Merge dev into feat\/x/);
  assert.match(text, /Fix the conflicts/);
  assert.match(text, /Commit/);
  assert.match(text, /Push feat\/x again/);
});

test('GITS-28: the backend conflict reason is replaced by the guide, other reasons stay', () => {
  assert.equal(isMergeConflictReason('Merge conflicts with dev must be resolved manually: pull the latest dev, ...'), true);
  assert.equal(isMergeConflictReason('Merge conflicts must be resolved'), true);
  assert.equal(isMergeConflictReason('Requires 2 approval(s) (currently 0)'), false);

  const src = readFileSync(new URL('../../features/repo/pulls/pull-detail.component.ts', import.meta.url), 'utf8');
  const guide = src.slice(src.indexOf('data-testid="conflict-resolution-guide"'));
  assert.ok(guide.length > 0, 'conflict resolution guide rendered');
  assert.match(src, /@if \(d\.pullRequest\.status === 'open' && d\.readiness\.hasConflicts\) \{\s*<!-- GITS-28/, 'guide shown for open conflicting PRs');
  assert.match(guide, /data-testid="conflict-resolution-steps"/);
  assert.match(guide, /conflictResolutionSteps\(d\.pullRequest\.targetBranch, d\.pullRequest\.sourceBranch\)/);
  assert.match(src, /@for \(reason of otherBlockedReasons\(d\); track reason\)/, 'conflict reason not duplicated in the list');
});
