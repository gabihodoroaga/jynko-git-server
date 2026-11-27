import { test } from 'node:test';
import assert from 'node:assert/strict';
import { isLegacyCodeBrowserQuery, repoCodeCommands } from './repo-routes.ts';

test('legacy code-browser links (path/view on the repo root) are detected', () => {
  assert.equal(isLegacyCodeBrowserQuery({ path: 'src/main.go', view: 'blob' }), true);
  assert.equal(isLegacyCodeBrowserQuery({ path: 'docs' }), true);
  assert.equal(isLegacyCodeBrowserQuery({ view: 'blob' }), true);
  assert.equal(isLegacyCodeBrowserQuery({ ref: 'dev', path: 'a' }), true);
});

test('overview URLs are not redirected', () => {
  assert.equal(isLegacyCodeBrowserQuery({}), false);
  assert.equal(isLegacyCodeBrowserQuery(null), false);
  assert.equal(isLegacyCodeBrowserQuery(undefined), false);
  assert.equal(isLegacyCodeBrowserQuery({ ref: 'dev' }), false);
  assert.equal(isLegacyCodeBrowserQuery({ path: '' }), false);
});

test('code route commands', () => {
  assert.deepEqual(repoCodeCommands('acme', 'demo'), ['/r', 'acme', 'demo', 'code']);
});
