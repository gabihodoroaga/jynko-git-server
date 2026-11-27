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

// GITS-14: compact top bar with breadcrumb navigation and an edge-to-edge repository layout.
const headerOf = (src: string) => src.slice(src.indexOf('<header'), src.indexOf('</header>'));

test('top bar shows only the logo icon (no product name, no version badge)', () => {
  const header = headerOf(read('./app.component.ts'));
  const home = header.slice(header.indexOf('data-testid="app-home-icon"'), header.indexOf('</a>', header.indexOf('data-testid="app-home-icon"')));
  assert.ok(home.includes('<svg'), 'home link keeps the icon');
  assert.doesNotMatch(home.replace(/aria-label="[^"]*"|title="[^"]*"/g, ''), /jynko/i, 'home link has no visible product name');
  assert.doesNotMatch(header, /v\{\{\s*ver\.version\s*\}\}/, 'version badge removed from the top bar');
});

test('top bar uses breadcrumb navigation instead of a Repositories button', () => {
  const header = headerOf(read('./app.component.ts'));
  assert.match(header, /aria-label="Breadcrumb"/);
  assert.match(header, /data-testid="breadcrumb-home"/);
  assert.match(header, /data-testid="breadcrumb-repo"/);
  assert.match(header, /<app-repo-badges\b/);
  assert.doesNotMatch(header, /aria-label="Primary"/, 'old primary nav (Repositories button) removed');
});

test('repository header card is gone; clone URL and Git Auth live in the code toolbar', () => {
  const shell = read('./features/repo/repo-shell.component.ts');
  assert.doesNotMatch(shell, /repo-clone-bar|iapDialog|csr-mirror-badge/);
  const code = read('./features/repo/code-browser/code-browser.component.ts');
  const toolbar = code.slice(code.indexOf('data-testid="code-toolbar"'), code.indexOf("@if (codeTab() === 'commits')"));
  assert.match(toolbar, /<app-repo-clone-bar class="ml-auto/, 'clone bar is right-aligned in the branch toolbar');
});

test('no gaps between top bar, tabs, branch toolbar and file panes', () => {
  const app = read('./app.component.ts');
  const main = app.match(/<main\b[^>]*>/)![0];
  assert.match(main, /activeRepo\(\) \? 'pb-\[env\(safe-area-inset-bottom\)\]'/, 'repo pages: main has no padding');
  const code = read('./features/repo/code-browser/code-browser.component.ts');
  assert.match(code, /template: `\s*<div>/, 'code page root has no vertical spacing');
  const panes = code.match(/\[class\]="showSidebar\(\) \? '(grid[^']*)'/)![1];
  assert.doesNotMatch(panes, /(^|\s)gap-/, `file panes have a gap: "${panes}"`);
  const toolbar = code.match(/<div class="([^"]*)"\s*data-testid="code-toolbar"/)![1];
  assert.doesNotMatch(toolbar, /(^|\s)(rounded|m[ty]?-|shadow)/, `toolbar is not a floating card: "${toolbar}"`);
});

test('CSR Migration Hub is embedded in the New Repository menu, not a separate top bar link', () => {
  const header = headerOf(read('./app.component.ts'));
  const bar = header.slice(0, header.indexOf('<!-- Mobile Dropdown Navigation Menu -->'));
  const menu = bar.slice(bar.indexOf('data-testid="new-repo-menu"'), bar.indexOf('<!-- User Account Menu'));
  assert.match(menu, /routerLink="\/new"/);
  assert.match(menu, /routerLink="\/csr\/import"/);
  assert.match(menu, /role="menu"/);
  const outside = bar.replace(menu, '');
  assert.doesNotMatch(outside, /routerLink="\/csr\/import"|CSR Migration Hub/, 'no standalone CSR Migration Hub link in the top bar');
});
