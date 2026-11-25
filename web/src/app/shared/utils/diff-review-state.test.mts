// Unit tests for PR diff "Viewed" tracking (GITS-4). Run with `npm test`.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import {
  fileFingerprint,
  isFileViewed,
  loadViewedFiles,
  pruneViewedFiles,
  saveViewedFiles,
  setFileViewed,
  viewedStorageKey,
  type KeyValueStorage
} from './diff-review-state.ts';

function file(path: string, lines: string[] = ['+a']) {
  return {
    displayPath: path,
    oldPath: path,
    newPath: path,
    additions: lines.filter((l) => l.startsWith('+')).length,
    deletions: lines.filter((l) => l.startsWith('-')).length,
    hunks: [{ header: '@@ -1,1 +1,1 @@', lines: lines.map((l) => ({ prefix: l[0], content: l.slice(1) })) }]
  };
}

class MemoryStorage implements KeyValueStorage {
  data = new Map<string, string>();
  getItem(k: string) { return this.data.has(k) ? this.data.get(k)! : null; }
  setItem(k: string, v: string) { this.data.set(k, v); }
  removeItem(k: string) { this.data.delete(k); }
}

test('fileFingerprint is stable and changes when the diff changes', () => {
  assert.equal(fileFingerprint(file('a.go')), fileFingerprint(file('a.go')));
  assert.match(fileFingerprint(file('a.go')), /^[0-9a-f]{8}$/);
  assert.notEqual(fileFingerprint(file('a.go', ['+x'])), fileFingerprint(file('a.go', ['+y'])));
  assert.notEqual(fileFingerprint(file('a.go', ['+x'])), fileFingerprint(file('a.go', ['-x'])));
  assert.notEqual(fileFingerprint(file('a.go')), fileFingerprint(file('b.go')));
});

test('setFileViewed / isFileViewed toggle without mutating the input', () => {
  const a = file('a.go');
  const empty = {};
  const viewed = setFileViewed(empty, a, true);
  assert.deepEqual(empty, {});
  assert.equal(isFileViewed(viewed, a), true);
  assert.equal(isFileViewed(viewed, file('b.go')), false);
  const unviewed = setFileViewed(viewed, a, false);
  assert.equal(isFileViewed(unviewed, a), false);
  assert.deepEqual(unviewed, {});
});

test('a viewed file becomes unviewed when its diff changes (new push)', () => {
  const viewed = setFileViewed({}, file('a.go', ['+v1']), true);
  assert.equal(isFileViewed(viewed, file('a.go', ['+v1'])), true);
  assert.equal(isFileViewed(viewed, file('a.go', ['+v2'])), false);
});

test('pruneViewedFiles drops removed and changed files', () => {
  let viewed = setFileViewed({}, file('keep.go'), true);
  viewed = setFileViewed(viewed, file('changed.go', ['+old']), true);
  viewed = setFileViewed(viewed, file('gone.go'), true);
  const pruned = pruneViewedFiles(viewed, [file('keep.go'), file('changed.go', ['+new'])]);
  assert.deepEqual(Object.keys(pruned), ['keep.go']);
});

test('viewedStorageKey is scoped per user and pull request', () => {
  assert.equal(viewedStorageKey('acme', 'demo', 3, 'Alice@Example.com'), 'jynko.pr-viewed.v1:alice@example.com:acme/demo#3');
  assert.notEqual(viewedStorageKey('acme', 'demo', 3, 'a@x'), viewedStorageKey('acme', 'demo', 4, 'a@x'));
  assert.notEqual(viewedStorageKey('acme', 'demo', 3, 'a@x'), viewedStorageKey('acme', 'demo', 3, 'b@x'));
  assert.match(viewedStorageKey('acme', 'demo', 3), /:anonymous:/);
});

test('save/load round-trips and removes the key when nothing is viewed', () => {
  const storage = new MemoryStorage();
  const key = viewedStorageKey('acme', 'demo', 1, 'a@x');
  const viewed = setFileViewed({}, file('a.go'), true);
  saveViewedFiles(storage, key, viewed);
  assert.deepEqual(loadViewedFiles(storage, key), viewed);
  saveViewedFiles(storage, key, {});
  assert.equal(storage.getItem(key), null);
});

test('loadViewedFiles tolerates missing storage, corrupt JSON and bad shapes', () => {
  const storage = new MemoryStorage();
  assert.deepEqual(loadViewedFiles(null, 'k'), {});
  storage.setItem('k', '{not json');
  assert.deepEqual(loadViewedFiles(storage, 'k'), {});
  storage.setItem('k', '["a.go"]');
  assert.deepEqual(loadViewedFiles(storage, 'k'), {});
  storage.setItem('k', '{"a.go":"deadbeef","b.go":42}');
  assert.deepEqual(loadViewedFiles(storage, 'k'), { 'a.go': 'deadbeef' });
});

test('saveViewedFiles swallows storage errors (e.g. quota / private mode)', () => {
  const throwing: KeyValueStorage = {
    getItem: () => null,
    setItem: () => { throw new Error('QuotaExceededError'); },
    removeItem: () => { throw new Error('SecurityError'); }
  };
  assert.doesNotThrow(() => saveViewedFiles(throwing, 'k', { 'a.go': 'x' }));
  assert.doesNotThrow(() => saveViewedFiles(throwing, 'k', {}));
});
