import { test } from 'node:test';
import assert from 'node:assert/strict';
import { isFlushRepoSection, isHomeRoute, parseRepoRoute, repoBreadcrumbTitle } from './app-breadcrumbs.ts';

test('repository URLs are parsed into owner, repo and section', () => {
  assert.deepEqual(parseRepoRoute('/r/acme/demo'), { owner: 'acme', repo: 'demo', section: 'overview' });
  assert.deepEqual(parseRepoRoute('/r/acme/demo?ref=dev'), { owner: 'acme', repo: 'demo', section: 'overview' });
  assert.deepEqual(parseRepoRoute('/r/acme/demo/code?path=a%2Fb&view=blob'), { owner: 'acme', repo: 'demo', section: 'code' });
  assert.deepEqual(parseRepoRoute('/r/acme/demo/pulls/12#c3'), { owner: 'acme', repo: 'demo', section: 'pulls' });
  assert.deepEqual(parseRepoRoute('/r/acme/demo/compare'), { owner: 'acme', repo: 'demo', section: 'compare' });
  assert.deepEqual(parseRepoRoute('/r/acme/demo/settings'), { owner: 'acme', repo: 'demo', section: 'settings' });
  assert.deepEqual(parseRepoRoute('/r/acme/demo/whatever'), { owner: 'acme', repo: 'demo', section: 'other' });
  assert.deepEqual(parseRepoRoute('/r/my%20org/my-repo/code'), { owner: 'my org', repo: 'my-repo', section: 'code' });
});

test('non-repository URLs return null', () => {
  for (const url of ['/', '', null, undefined, '/new', '/csr/import', '/r', '/r/acme', '/repos/acme/demo']) {
    assert.equal(parseRepoRoute(url), null, String(url));
  }
});

test('only the code and overview pages are rendered edge-to-edge', () => {
  assert.equal(isFlushRepoSection(parseRepoRoute('/r/a/b/code?path=x')), true);
  assert.equal(isFlushRepoSection(parseRepoRoute('/r/a/b')), true);
  assert.equal(isFlushRepoSection(parseRepoRoute('/r/a/b/settings')), false);
  assert.equal(isFlushRepoSection(parseRepoRoute('/r/a/b/pulls')), false);
  assert.equal(isFlushRepoSection(null), false);
});

test('home route detection ignores query and fragment', () => {
  for (const url of ['/', '', '/?q=x', '/#top', null, undefined]) {
    assert.equal(isHomeRoute(url), true, String(url));
  }
  for (const url of ['/new', '/csr/import', '/r/a/b']) {
    assert.equal(isHomeRoute(url), false, url);
  }
});

test('repo breadcrumb tooltip carries the full owner/repo and description', () => {
  assert.equal(repoBreadcrumbTitle(parseRepoRoute('/r/acme/demo')), 'acme/demo');
  assert.equal(repoBreadcrumbTitle(parseRepoRoute('/r/acme/demo'), '  Demo repo '), 'acme/demo — Demo repo');
  assert.equal(repoBreadcrumbTitle(null, 'x'), '');
});
