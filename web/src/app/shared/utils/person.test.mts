// GITS-32: authors are shown the same way everywhere — "Name <email>" (or just the email).
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { attributedLabel, attributedTitle, personLabel } from './person.ts';

const read = (rel: string) => readFileSync(new URL(rel, import.meta.url), 'utf8');

test('personLabel renders "Name <email>" and falls back to the email', () => {
  assert.equal(personLabel('Gabriel', 'gabriel@example.com'), 'Gabriel <gabriel@example.com>');
  assert.equal(personLabel('', 'gabriel@example.com'), 'gabriel@example.com');
  assert.equal(personLabel(undefined, 'gabriel@example.com'), 'gabriel@example.com');
  // Merge commits created before GITS-32 used the email as author name.
  assert.equal(personLabel('Gabriel@Example.com', 'gabriel@example.com'), 'gabriel@example.com');
  assert.equal(personLabel('  Jane   <Doe> ', 'jane@example.com'), 'Jane Doe <jane@example.com>');
  assert.equal(personLabel('Jane', ''), 'Jane');
});

test('attributed actions show the person; the agent account is only in the hover text', () => {
  const agentPR = { actorEmail: 'agent@p.iam.gserviceaccount.com', name: 'Gabriel', onBehalfOfEmail: 'gabriel@example.com' };
  assert.equal(attributedLabel(agentPR), 'Gabriel <gabriel@example.com>');
  assert.equal(attributedTitle(agentPR), 'Gabriel <gabriel@example.com> (via agent@p.iam.gserviceaccount.com)');

  const uiPR = { actorEmail: 'gabriel@example.com', name: 'Gabriel' };
  assert.equal(attributedLabel(uiPR), 'Gabriel <gabriel@example.com>');
  assert.equal(attributedTitle(uiPR), 'Gabriel <gabriel@example.com>');
  assert.equal(attributedLabel({ actorEmail: 'old@example.com' }), 'old@example.com');
});

test('every author display uses the shared helpers (no raw emails or bare names)', () => {
  const detail = read('../../features/repo/pulls/pull-detail.component.ts');
  const list = read('../../features/repo/pulls/pulls-list.component.ts');
  const code = read('../../features/repo/code-browser/code-browser.component.ts');
  const compare = read('../../features/repo/compare/compare.component.ts');

  for (const [name, src] of [['detail', detail], ['list', list], ['code', code], ['compare', compare]] as const) {
    assert.doesNotMatch(src, /\{\{\s*(pr|d\.pullRequest|c|cm|rev)\.(authorEmail|authorName|reviewerEmail|mergedByEmail)\s*\}\}/, `${name}: raw author interpolation`);
  }
  assert.match(list, /Opened by <strong[^>]*>\{\{ attributedLabel\(\{ actorEmail: pr\.authorEmail, name: pr\.authorName, onBehalfOfEmail: pr\.onBehalfOfEmail \}\) \}\}/);
  assert.match(detail, /\{\{ attributedLabel\(\{ actorEmail: d\.pullRequest\.authorEmail, name: d\.pullRequest\.authorName, onBehalfOfEmail: d\.pullRequest\.onBehalfOfEmail \}\) \}\}<\/strong> wants to merge/);
  assert.match(detail, /Merged by \{\{ attributedLabel\(\{ actorEmail: d\.pullRequest\.mergedByEmail \?\? '', name: d\.pullRequest\.mergedByName/);
  assert.match(detail, /attributedLabel\(\{ actorEmail: rev\.reviewerEmail, name: rev\.reviewerName/);
  assert.equal(detail.match(/attributedLabel\(\{ actorEmail: (c|cm)\.authorEmail, name: \1\.authorName, onBehalfOfEmail: \1\.onBehalfOfEmail \}\)/g)?.length, 2, 'inline and general comments');
  // Commit lists: name and email.
  for (const src of [detail, code]) {
    assert.match(src, /data-testid="commit-author">\{\{ personLabel\(cm\.authorName, cm\.authorEmail\) \}\}/);
  }
  assert.match(compare, /by \{\{ personLabel\(c\.authorName, c\.authorEmail\) \}\}/);
});

test('the account menu lets users set the display name', () => {
  const app = read('../../app.component.ts');
  assert.match(app, /<app-display-name-dialog #displayNameDialog><\/app-display-name-dialog>/);
  assert.equal(app.match(/\(click\)="openDisplayNameDialog\(\$event\)"/g)?.length, 2, 'desktop account menu and mobile menu');
  const dlg = read('../components/display-name-dialog.component.ts');
  assert.match(dlg, /updateDisplayName\(name\)/);
  assert.match(dlg, /\[attr\.maxlength\]="maxLength"/);
  assert.match(dlg, /DISPLAY_NAME_MAX_LENGTH = 100/, 'matches pr.MaxDisplayNameLength');
  assert.doesNotMatch(dlg, /shadow-/);
  const api = read('../../core/services/api.service.ts');
  assert.match(api, /this\.http\.put<[^>]+>\(`\$\{this\.baseUrl\}\/me\/profile`, \{ name \}\)/);
});
