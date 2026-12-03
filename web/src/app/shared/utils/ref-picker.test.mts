// GITS-34: protected branch icon, browsing code by tag, and the commit diff page.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { isTagRef, shortRefName, sortTagsNewestFirst } from './ref-picker.ts';

const read = (rel: string) => readFileSync(new URL(rel, import.meta.url), 'utf8');

test('ref helpers: tags are full refs, display names drop the prefix, newest version first', () => {
  assert.equal(isTagRef('refs/tags/v1.0.0'), true);
  assert.equal(isTagRef('main'), false);
  assert.equal(isTagRef('refs/heads/release'), false);
  assert.equal(shortRefName('refs/tags/v1.0.0'), 'v1.0.0');
  assert.equal(shortRefName('refs/heads/feat/x'), 'feat/x');
  assert.equal(shortRefName('dev'), 'dev');
  assert.deepEqual(sortTagsNewestFirst([{ name: 'v1.9.0' }, { name: 'v1.10.0' }, { name: 'v1.2.0' }]).map((t) => t.name), ['v1.10.0', 'v1.9.0', 'v1.2.0']);
});

test('protected branches use the padlock icon (not the warning triangle)', () => {
  const icons = read('../ui/yoko-icons.ts');
  for (const key of ['lock', 'tag', 'commit']) {
    assert.ok(icons.includes(`  ${key}: [`), `YOKO_ICONS missing ${key}`);
  }
  const select = read('../components/branch-select.component.ts');
  assert.doesNotMatch(select, /name="warning"/);
  assert.equal(select.match(/<app-yoko-icon name="lock" [^>]*title="Protected branch" aria-label="Protected branch"/g)?.length, 2, 'trigger and options');
});

test('the code page ref picker offers tags; tags are selected by their full ref', () => {
  const select = read('../components/branch-select.component.ts');
  assert.match(select, /readonly tags = input<TagItem\[\]>\(\[\]\);/);
  assert.match(select, /data-testid="ref-select-tab-branches"/);
  assert.match(select, /data-testid="ref-select-tab-tags"/);
  assert.match(select, /if \(isTagRef\(branch\.refName\)\) \{\s*return branch\.refName;/, 'tag options emit refs/tags/…');
  assert.match(select, /\[name\]="selectedIsTag\(\) \? 'tag' : 'path'"/, 'trigger shows a tag icon for tags');

  const code = read('../../features/repo/code-browser/code-browser.component.ts');
  assert.match(code, /\[tags\]="tags\(\)"\s*\[tagsEnabled\]="true"/);
  assert.match(code, /this\.treeTags\.set\(res\.tags \?\? null\)/);
});

test('commits link to a commit diff page laid out like the pull request files view', () => {
  const routes = read('../../app.routes.ts');
  assert.match(routes, /\{ path: 'code\/commit\/:sha', component: CommitDetailComponent \}/);
  const shell = read('../../features/repo/repo-shell.component.ts');
  assert.match(shell, /codeTabActiveOptions: IsActiveMatchOptions = \{\s*paths: 'subset'/, 'Code tab stays active on commit pages');

  const code = read('../../features/repo/code-browser/code-browser.component.ts');
  assert.match(code, /return \['\/r', this\.owner\(\), this\.repoName\(\), 'code', 'commit', sha\];/);
  assert.equal(code.match(/\[routerLink\]="commitLink\(cm\.sha\)"/g)?.length, 2, 'subject and SHA link to the commit');
  const pr = read('../../features/repo/pulls/pull-detail.component.ts');
  assert.equal(pr.match(/\[routerLink\]="\['\/r', owner\(\), repoName\(\), 'code', 'commit', cm\.sha\]"/g)?.length, 2);
  const compare = read('../../features/repo/compare/compare.component.ts');
  assert.match(compare, /\[routerLink\]="\['\/r', owner\(\), repoName\(\), 'code', 'commit', c\.sha\]"/);

  const page = read('../../features/repo/commit/commit-detail.component.ts');
  assert.match(page, /this\.api\.getCommit\(owner, repo, sha\)/);
  assert.match(page, /lg:grid lg:grid-cols-\[minmax\(220px,300px\)_minmax\(0,1fr\)\]" data-testid="commit-files-layout"/, 'same two-column layout as PRs');
  assert.match(page, /lg:sticky lg:top-\[var\(--repo-sticky-top\)\]/, 'file panel pinned below the repo tabs');
  assert.match(page, /changedFileTreeRows\(/);
  assert.match(page, /\(click\)="setFilesView\('tree'\)"/);
  assert.match(page, /\(click\)="setFilesView\('list'\)"/);
  assert.match(page, /scroll-mt-\[var\(--repo-sticky-top\)\]/);
  assert.doesNotMatch(page, /type="checkbox"|Viewed|inline-comment|textarea/, 'read-only: no viewed checkbox or comments');
  assert.doesNotMatch(page, /shadow-/);

  const api = read('../../core/services/api.service.ts');
  assert.match(api, /\/commits\/\$\{encodeURIComponent\(sha\)\}/);
});
