// Unit tests for the code page file tree state (GITS-11). Run with `npm test`.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import {
  ancestorDirs,
  parentDir,
  sortTreeEntries,
  visibleTreeRows,
  type DirListings,
  type FileTreeEntry
} from './file-tree.ts';

const dir = (path: string): FileTreeEntry => ({ type: 'tree', path, name: path.split('/').pop()! });
const file = (path: string): FileTreeEntry => ({ type: 'blob', path, name: path.split('/').pop()! });
const loaded = (...entries: FileTreeEntry[]) => ({ status: 'loaded' as const, entries });

test('sortTreeEntries puts directories first, then natural, case-insensitive names', () => {
  const sorted = sortTreeEntries([file('b.go'), dir('web'), file('A.md'), dir('cmd'), file('file10.go'), file('file2.go')]);
  assert.deepEqual(sorted.map((e) => e.name), ['cmd', 'web', 'A.md', 'b.go', 'file2.go', 'file10.go']);
});

test('sortTreeEntries does not mutate its input', () => {
  const input = [file('b'), file('a')];
  sortTreeEntries(input);
  assert.deepEqual(input.map((e) => e.name), ['b', 'a']);
});

test('ancestorDirs lists the directories to expand, top-down', () => {
  assert.deepEqual(ancestorDirs('a/b/c.go'), ['a', 'a/b']);
  assert.deepEqual(ancestorDirs('a/b', true), ['a', 'a/b']);
  assert.deepEqual(ancestorDirs('README.md'), []);
  assert.deepEqual(ancestorDirs(''), []);
  assert.deepEqual(ancestorDirs('', true), []);
  assert.deepEqual(ancestorDirs('/a//b/'), ['a']);
});

test('parentDir returns the containing directory', () => {
  assert.equal(parentDir('a/b/c.go'), 'a/b');
  assert.equal(parentDir('c.go'), '');
  assert.equal(parentDir(''), '');
});

test('visibleTreeRows shows only the root when nothing is expanded', () => {
  const listings: DirListings = {
    '': loaded(file('go.mod'), dir('internal')),
    internal: loaded(file('internal/x.go'))
  };
  const rows = visibleTreeRows(listings, new Set());
  assert.deepEqual(rows.map((r) => [r.entry.path, r.depth, r.expanded]), [
    ['internal', 0, false],
    ['go.mod', 0, false]
  ]);
  assert.equal(rows[0].status, undefined);
});

test('visibleTreeRows nests expanded directories depth-first with depth', () => {
  const listings: DirListings = {
    '': loaded(file('go.mod'), dir('internal'), dir('cmd')),
    internal: loaded(dir('internal/api'), file('internal/main.go')),
    'internal/api': loaded(file('internal/api/router.go')),
    cmd: loaded(file('cmd/main.go'))
  };
  const rows = visibleTreeRows(listings, new Set(['internal', 'internal/api']));
  assert.deepEqual(rows.map((r) => `${'  '.repeat(r.depth)}${r.entry.name}`), [
    'cmd',
    'internal',
    '  api',
    '    router.go',
    '  main.go',
    'go.mod'
  ]);
});

test('visibleTreeRows reports loading / error status for expanded directories', () => {
  const listings: DirListings = {
    '': loaded(dir('a'), dir('b'), dir('c')),
    b: { status: 'error', entries: [] }
  };
  const rows = visibleTreeRows(listings, new Set(['a', 'b']));
  assert.equal(rows.find((r) => r.entry.path === 'a')?.status, 'loading');
  assert.equal(rows.find((r) => r.entry.path === 'b')?.status, 'error');
  assert.equal(rows.find((r) => r.entry.path === 'c')?.status, undefined);
});

test('visibleTreeRows returns nothing until the root listing is loaded', () => {
  assert.deepEqual(visibleTreeRows({}, new Set(['a'])), []);
});
