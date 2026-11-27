import { test } from 'node:test';
import assert from 'node:assert/strict';
import {
  csrMirrorDetails,
  isCsrImportDescription,
  isCsrMirror,
  parseCodeTab,
  visibleRepoDescription
} from './repo-header.ts';

const mirror = {
  description: 'Imported from Cloud Source Repositories (proj-1/svc)',
  csrProject: 'proj-1',
  csrRepoName: 'svc',
  csrWriteThroughMirror: true,
  csrLastSyncedAt: '2026-11-27T10:00:00Z',
  csrLastSyncStatus: 'ok'
};

test('CSR mirror detection', () => {
  assert.equal(isCsrMirror(mirror), true);
  assert.equal(isCsrMirror({ description: 'x' }), false);
  assert.equal(isCsrMirror(null), false);
});

test('auto-generated CSR import description is hidden, real descriptions are kept', () => {
  assert.equal(isCsrImportDescription(mirror), true);
  assert.equal(visibleRepoDescription(mirror), '');
  assert.equal(visibleRepoDescription({ ...mirror, description: 'Billing service' }), 'Billing service');
  // Same text on a non-mirror repo is the user's own description.
  assert.equal(visibleRepoDescription({ description: 'Imported from Cloud Source Repositories (a/b)' }), 'Imported from Cloud Source Repositories (a/b)');
  assert.equal(visibleRepoDescription({ description: '  ' }), '');
  assert.equal(visibleRepoDescription(undefined), '');
});

test('CSR mirror tooltip details', () => {
  assert.deepEqual(csrMirrorDetails(mirror), [
    'Cloud Source Repositories: proj-1/svc',
    'Write-through mirror: on',
    'Last sync: 2026-11-27T10:00:00Z (ok)'
  ]);
  assert.deepEqual(csrMirrorDetails({ csrRepoName: 'svc', csrWriteThroughMirror: false }), [
    'Cloud Source Repositories: svc',
    'Write-through mirror: off'
  ]);
  assert.deepEqual(csrMirrorDetails(mirror, () => 'today')[2], 'Last sync: today (ok)');
  assert.deepEqual(csrMirrorDetails({ description: 'plain' }), []);
  // Never synced: the backend sends Go's zero time.
  assert.deepEqual(
    csrMirrorDetails({ csrRepoName: 'svc', csrLastSyncedAt: '0001-01-01T00:00:00Z', csrLastSyncStatus: 'pending' }),
    ['Cloud Source Repositories: svc', 'Write-through mirror: off', 'Last sync: pending']
  );
  assert.equal(csrMirrorDetails({ csrRepoName: 'svc', csrLastSyncedAt: '0001-01-01T00:00:00Z' }).length, 2);
});

test('code tab parsing defaults to files', () => {
  assert.equal(parseCodeTab('commits'), 'commits');
  assert.equal(parseCodeTab('files'), 'files');
  assert.equal(parseCodeTab(null), 'files');
  assert.equal(parseCodeTab('bogus'), 'files');
});
