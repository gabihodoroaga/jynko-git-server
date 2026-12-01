// GITS-10: PR changed-files panel (tree / list) and diff scrolling. Run with `npm test`.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import {
  CHANGED_FILES_VIEW_KEY,
  baseName,
  changeStatus,
  changeStatusLetter,
  changedFileTreeRows,
  diffFileAnchorId,
  dirName,
  loadChangedFilesView,
  saveChangedFilesView,
  sortedChangedFiles,
  type ChangedFileSource
} from './changed-files.ts';

const f = (displayPath: string, over: Partial<ChangedFileSource> = {}): ChangedFileSource => ({
  displayPath, additions: 1, deletions: 0, ...over
});

const files = [
  f('web/src/app/b.ts'),
  f('README.md', { isNew: true }),
  f('web/src/app/a.ts', { isDeleted: true }),
  f('internal/pr/service.go'),
  f('internal/pr/conflicts.go', { isRenamed: true }),
  f('internal/api/router.go'),
  f('web/src/styles.css')
];

test('status letters for added / deleted / renamed / modified files', () => {
  assert.deepEqual(files.map((x) => changeStatusLetter(changeStatus(x))), ['M', 'A', 'D', 'M', 'R', 'M', 'M']);
});

test('list view sorts files by full path', () => {
  assert.deepEqual(sortedChangedFiles(files).map((x) => x.displayPath), [
    'internal/api/router.go',
    'internal/pr/conflicts.go',
    'internal/pr/service.go',
    'README.md',
    'web/src/app/a.ts',
    'web/src/app/b.ts',
    'web/src/styles.css'
  ]);
});

test('tree view nests directories before files and compresses single-child chains', () => {
  const rows = changedFileTreeRows(files).map((r) => `${'  '.repeat(r.depth)}${r.kind === 'dir' ? r.name + '/' : r.name}`);
  assert.deepEqual(rows, [
    'internal/',
    '  api/',
    '    router.go',
    '  pr/',
    '    conflicts.go',
    '    service.go',
    'web/src/',
    '  app/',
    '    a.ts',
    '    b.ts',
    '  styles.css',
    'README.md'
  ]);
  const compressed = changedFileTreeRows(files).find((r) => r.name === 'web/src');
  assert.equal(compressed?.path, 'web/src', 'compressed dir row keeps the deepest path for collapsing');
});

test('collapsing a tree directory hides its descendants only', () => {
  const rows = changedFileTreeRows(files, new Set(['internal']));
  const names = rows.map((r) => r.name);
  assert.ok(names.includes('internal'));
  assert.ok(!names.includes('router.go') && !names.includes('service.go'));
  assert.ok(names.includes('styles.css') && names.includes('README.md'));
  assert.equal(rows.find((r) => r.path === 'internal')?.expanded, false);
});

test('file rows carry the source file; helpers for names and anchors', () => {
  const row = changedFileTreeRows(files).find((r) => r.kind === 'file' && r.name === 'router.go');
  assert.equal(row?.file?.displayPath, 'internal/api/router.go');
  assert.equal(baseName('a/b/c.ts'), 'c.ts');
  assert.equal(dirName('a/b/c.ts'), 'a/b');
  assert.equal(dirName('c.ts'), '');
  assert.equal(diffFileAnchorId('web/src/app (1).ts'), 'diff-web-src-app-1-ts');
});

test('view mode is remembered and defaults to tree; storage failures are tolerated', () => {
  const store = new Map<string, string>();
  const storage = { getItem: (k: string) => store.get(k) ?? null, setItem: (k: string, v: string) => void store.set(k, v) };
  assert.equal(loadChangedFilesView(storage), 'tree');
  saveChangedFilesView(storage, 'list');
  assert.equal(store.get(CHANGED_FILES_VIEW_KEY), 'list');
  assert.equal(loadChangedFilesView(storage), 'list');
  const broken = { getItem: () => { throw new Error('blocked'); }, setItem: () => { throw new Error('quota'); } };
  assert.equal(loadChangedFilesView(broken), 'tree');
  assert.doesNotThrow(() => saveChangedFilesView(broken, 'list'));
  assert.equal(loadChangedFilesView(null), 'tree');
});

test('PR page: file panel on the left, continuous diff panel on the right, click scrolls to the file', () => {
  const src = readFileSync(new URL('../../features/repo/pulls/pull-detail.component.ts', import.meta.url), 'utf8');
  const layout = src.slice(src.indexOf('data-testid="pr-files-layout"'));
  assert.match(src, /class="lg:grid lg:grid-cols-\[minmax\(220px,300px\)_minmax\(0,1fr\)\]" data-testid="pr-files-layout"/, 'two-column layout on large screens');
  const panelIdx = layout.indexOf('data-testid="pr-file-panel"');
  const diffIdx = layout.indexOf('data-testid="pr-diff-panel"');
  assert.ok(panelIdx > 0 && diffIdx > panelIdx, 'file panel precedes (left of) the diff panel');
  assert.match(layout, /lg:sticky lg:top-\[var\(--repo-sticky-top\)\] lg:self-start lg:max-h-\[calc\(100dvh-var\(--repo-sticky-top\)\)\]/, 'file panel stays visible below the header and the sticky repo tabs');
  assert.match(layout.slice(diffIdx), /@for \(file of d\.diff\.files; track file\.displayPath/, 'diff panel is still one continuous list');
  assert.match(layout, /\[id\]="diffFileAnchorId\(file\.displayPath\)"/, 'diff cards are anchorable');
  assert.match(layout, /\(click\)="selectChangedFile\(f\.displayPath\)"/, 'clicking a file selects it');
  assert.match(src, /selectChangedFile\(path: string\): void \{[\s\S]*?scrollIntoView\(/, 'selecting scrolls the diff panel');
  assert.match(src, /selectChangedFile\(path: string\): void \{[\s\S]*?this\.setCollapsed\(path, false\)/, 'collapsed (viewed) diffs are expanded first');
  assert.match(layout, /data-testid="pr-file-view-tree"[\s\S]*?setFilesView\('tree'\)/);
  assert.match(layout, /data-testid="pr-file-view-list"[\s\S]*?setFilesView\('list'\)/);
  assert.match(layout, /@if \(filesView\(\) === 'tree'\)/, 'tree and list views');
  assert.doesNotMatch(layout.slice(0, diffIdx), /shadow-/, 'no drop shadows (DESIGN.md)');
});
