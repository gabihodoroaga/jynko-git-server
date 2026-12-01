import { test } from 'node:test';
import assert from 'node:assert/strict';
import { copyToClipboard } from './clipboard.ts';

test('copyToClipboard resolves true after the text is written', async () => {
  let written = '';
  const ok = await copyToClipboard('git clone x', { writeText: async (t: string) => { written = t; } });
  assert.equal(ok, true);
  assert.equal(written, 'git clone x');
});

test('copyToClipboard resolves false when writing is rejected', async () => {
  const ok = await copyToClipboard('x', { writeText: async () => { throw new DOMException('denied', 'NotAllowedError'); } });
  assert.equal(ok, false);
});

test('copyToClipboard resolves false when the clipboard API is unavailable', async () => {
  assert.equal(await copyToClipboard('x', null), false);
});
