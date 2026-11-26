// GITS-9 layout regression test: the app shell and top-level pages must use the
// full page width (no max-w-* / mx-auto container caps), so wide content such as
// PR diffs with long lines is not squeezed into a fixed-width column.
// Run with `npm test`.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

const read = (rel: string) => readFileSync(new URL(rel, import.meta.url), 'utf8');

/** Returns the class attribute of the first element whose opening tag matches `tagRe`. */
function classOf(source: string, tagRe: RegExp): string {
  const m = source.match(tagRe);
  assert.ok(m, `element ${tagRe} not found`);
  const cls = m[0].match(/class="([^"]*)"/);
  assert.ok(cls, `element ${tagRe} has no class attribute`);
  return cls[1];
}

const WIDTH_CAP = /(^|\s)(max-w-(?!full\b|none\b)[\w-]+|container)(\s|$)/;

test('app <main> spans the full page width', () => {
  const cls = classOf(read('./app.component.ts'), /<main\b[^>]*>/);
  assert.doesNotMatch(cls, WIDTH_CAP, `main has a width cap: "${cls}"`);
  assert.match(cls, /(^|\s)w-full(\s|$)/);
  assert.match(cls, /(^|\s)min-w-0(\s|$)/, 'main needs min-w-0 so wide tables scroll inside their card instead of widening the page');
});

test('app header and banners are not width-capped', () => {
  const src = read('./app.component.ts');
  assert.doesNotMatch(src, /max-w-7xl/);
  const header = src.slice(src.indexOf('<header'), src.indexOf('</header>'));
  const inner = classOf(header, /<div\b[^>]*h-14[^>]*>/);
  assert.doesNotMatch(inner, WIDTH_CAP, `header container has a width cap: "${inner}"`);
});

test('dashboard page is not width-capped', () => {
  const src = read('./features/dashboard/dashboard.component.ts');
  const root = classOf(src, /template:\s*`\s*<div\b[^>]*>/);
  assert.doesNotMatch(root, WIDTH_CAP, `dashboard root has a width cap: "${root}"`);
});
