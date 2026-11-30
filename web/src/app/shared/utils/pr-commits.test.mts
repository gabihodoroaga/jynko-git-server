// GITS-25: collapsible commit list on the pull request page. Run with `npm test`.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { commitCountLabel, isCommitListTruncated, PR_COMMITS_LIMIT } from './pr-commits.ts';

const read = (rel: string) => readFileSync(new URL(rel, import.meta.url), 'utf8');

test('commit count label is pluralised', () => {
  assert.equal(commitCountLabel(0), '0 commits');
  assert.equal(commitCountLabel(1), '1 commit');
  assert.equal(commitCountLabel(7), '7 commits');
});

test('truncation note matches the backend CommitLog limit', () => {
  assert.equal(isCommitListTruncated(99), false);
  assert.equal(isCommitListTruncated(PR_COMMITS_LIMIT), true);
  const service = read('../../../../../internal/pr/service.go');
  assert.match(service, new RegExp(`CommitLog\\(ctx, repoDir, revRange, ${PR_COMMITS_LIMIT}\\)`),
    'PR_COMMITS_LIMIT must equal the limit used by GetPullRequestDetails');
});

test('PR page has a collapsible commits panel (collapsed by default)', () => {
  const src = read('../../features/repo/pulls/pull-detail.component.ts');
  assert.match(src, /readonly commitsOpen = signal<boolean>\(false\)/, 'collapsed by default');

  const start = src.indexOf('data-testid="pr-commits"');
  assert.ok(start > 0, 'commits panel present');
  const panel = src.slice(start, src.indexOf('</section>', start));
  assert.match(panel, /data-testid="pr-commits-toggle"/);
  assert.match(panel, /\(click\)="commitsOpen\.set\(!commitsOpen\(\)\)"/, 'toggle button flips the panel');
  assert.match(panel, /\[attr\.aria-expanded\]="commitsOpen\(\)"/, 'toggle exposes aria-expanded');
  assert.match(panel, /aria-controls="pr-commits-body"/);
  assert.match(panel, /@if \(commitsOpen\(\)\)\s*\{\s*<div id="pr-commits-body"/, 'body rendered only when open');
  assert.match(panel, /@for \(cm of d\.commits; track cm\.sha\)/, 'lists every commit');
  for (const field of ['cm.subject', 'cm.authorName', 'cm.committedAt', 'cm.shortSha']) {
    assert.ok(panel.includes(field), `commit row shows ${field}`);
  }
  assert.doesNotMatch(panel, /shadow-/, 'no drop shadows (DESIGN.md)');

  // Panel sits directly above the "Files changed" panel (below merge readiness and conflicts).
  assert.ok(start > src.indexOf('<!-- Merge Readiness'), 'commits panel follows merge readiness');
  assert.ok(start < src.indexOf('Files changed ({{'), 'commits panel sits directly above the Files changed panel');
  assert.ok(start < src.indexOf('<!-- Unified Diff'), 'commits panel precedes the diff');
});
