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

/**
 * GITS-22: shared horizontal page gutter. It equals the top bar logo's top inset
 * ((h-14 - h-8) / 2 = 12px = px-3) at every breakpoint, so the left margin matches the top margin.
 */
const GUTTER = 'px-3';
const hasGutter = (cls: string) => new RegExp(`(^|\\s)${GUTTER}(\\s|$)`).test(cls);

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
  assert.match(main, /activeRepo\(\)( \|\| isHome\(\))? \? 'pb-\[env\(safe-area-inset-bottom\)\]'/, 'repo pages: main has no padding');
  const code = read('./features/repo/code-browser/code-browser.component.ts');
  assert.match(code, /template: `\s*<div>/, 'code page root has no vertical spacing');
  const panes = code.match(/\[class\]="showSidebar\(\) \? '(grid[^']*)'/)![1];
  assert.doesNotMatch(panes, /(^|\s)gap-/, `file panes have a gap: "${panes}"`);
  const toolbar = code.match(/<div class="([^"]*)"\s*data-testid="code-toolbar"/)![1];
  assert.doesNotMatch(toolbar, /(^|\s)(rounded|m[ty]?-|shadow)/, `toolbar is not a floating card: "${toolbar}"`);
});

// GITS-15: New menu lives on the home page toolbar; compact repository table; repo-name-only breadcrumb.
test('top bar has no New button; the New menu (create + CSR Migration Hub) lives on the home page', () => {
  const header = headerOf(read('./app.component.ts'));
  assert.doesNotMatch(header, /new-repo-menu|new-repo-button|routerLink="\/new"|New Repository/, 'no New button/link in the top bar');
  const dash = read('./features/dashboard/dashboard.component.ts');
  const menu = dash.slice(dash.indexOf('data-testid="new-repo-menu"'), dash.indexOf('<!-- GITS-15: repository list'));
  assert.match(menu, /data-testid="new-repo-button"/);
  assert.match(menu, /routerLink="\/new"/);
  assert.match(menu, /routerLink="\/csr\/import"/);
  assert.match(menu, /role="menu"/);
});

test('home page toolbar holds only the search box, the visibility filter and the New menu', () => {
  const dash = read('./features/dashboard/dashboard.component.ts');
  const toolbar = dash.slice(dash.indexOf('data-testid="dashboard-toolbar"'), dash.indexOf('<!-- GITS-15: repository list'));
  assert.match(toolbar, /type="search"/);
  assert.match(toolbar, /aria-label="Filter by visibility"/);
  assert.match(toolbar, /data-testid="new-repo-menu"/);
  assert.doesNotMatch(dash, /<h1\b/, 'no page title on the home page');
  assert.doesNotMatch(dash, /Instant client-side filtering/, 'no subtitle on the home page');
});

test('repository list is compact, edge-to-edge rows without a table header', () => {
  const dash = read('./features/dashboard/dashboard.component.ts');
  const root = classOf(dash, /template:\s*`\s*<div\b[^>]*>/);
  assert.doesNotMatch(root, /(^|\s)(p[xytblr]?-|m[xytblr]?-|space-y-|gap-|rounded|shadow)/, `dashboard root has spacing: "${root}"`);
  assert.match(dash, /data-testid="repo-list"/);
  assert.match(dash, /data-testid="repo-row"/);
  assert.doesNotMatch(dash, /<thead\b|<th\b/, 'no table header');
  assert.doesNotMatch(dash, /p-4|p-6|p-8|p-10|space-y-3|rounded-xl p-/, 'no padded cards');
  const main = read('./app.component.ts').match(/<main\b[^>]*>/)![0];
  assert.match(main, /activeRepo\(\) \|\| isHome\(\) \? 'pb-\[env\(safe-area-inset-bottom\)\]'/, 'home page: main has no padding');
});

test('each repository row shows all its details and links (none hidden on small screens)', () => {
  const dash = read('./features/dashboard/dashboard.component.ts');
  const row = dash.slice(dash.indexOf('data-testid="repo-row"'), dash.indexOf('</li>'));
  for (const re of [/repo\.owner \}\}\/\{\{ repo\.name/, /<app-repo-badges \[repository\]="repo" variant="list">/,
    /visibleRepoDescription\(repo\)/, /shortBranch\(repo\.defaultBranch\)/, /repo\.defaultMergeStrategy/, /gen #\{\{ repo\.generation/, /pack\(s\)/]) {
    assert.match(row, re);
  }
  for (const section of ['code', 'pulls', 'compare', 'settings']) {
    assert.match(row, new RegExp(`repo\\.name, '${section}'\\]`), `${section} link`);
  }
  assert.match(row, />Pull Requests</);
  assert.doesNotMatch(row, /(^|\s)hidden(\s|")/, 'no details hidden on small screens');
});

test('repository pages show namespace/repo in the top bar (no "Repositories" crumb)', () => {
  const header = headerOf(read('./app.component.ts'));
  const nav = header.slice(header.indexOf('aria-label="Breadcrumb"'), header.indexOf('</nav>'));
  const repoBranch = nav.slice(nav.indexOf('@if (activeRepo(); as r)'), nav.indexOf('} @else {'));
  assert.match(repoBranch, /data-testid="breadcrumb-repo"/);
  const link = repoBranch.slice(repoBranch.indexOf('data-testid="breadcrumb-repo"'), repoBranch.indexOf('</a>'));
  assert.match(link, /\{\{ r\.owner \}\}[\s\S]*\/[\s\S]*\{\{ r\.repo \}\}/, 'repo link shows owner/repo');
  assert.doesNotMatch(repoBranch, /Repositories|breadcrumb-home/, 'no Repositories crumb on repo pages');
});

test('overview README renders edge-to-edge without card chrome or large padding', () => {
  const ov = read('./features/repo/overview/repo-overview.component.ts');
  const section = ov.match(/<section class="([^"]*)"\s*aria-labelledby="readme-heading"/)![1];
  assert.doesNotMatch(section, /(^|\s)(rounded|shadow|border|m[xytblr]?-|p[xytblr]?-)/, `README section is a card: "${section}"`);
  // GITS-17/GITS-22: the shared page gutter (px-3) is allowed; anything else stays compact.
  const md = ov.match(/<app-markdown class="([^"]*)"/)![1].replace(GUTTER, '');
  assert.doesNotMatch(md, /(^|\s)(sm:)?p[xytblr]?-([4-9]|\d\d)/, `README markdown has large padding: "${md}"`);
  assert.doesNotMatch(ov, /rounded-xl|p-8|p-5/, 'no padded cards on the overview page');
});

test('pull request, compare and settings pages have no card chrome, margins or large padding (GITS-15)', () => {
  const CHROME = /class="[^"]*(rounded-xl|rounded-2xl|shadow-xs|shadow-sm|(?<![\w:-])(sm:)?p-[4-9]|(?<![\w:-])(sm:)?p-1\d|(?<![\w:-])mb-4|(?<![\w:-])m-[3-9]|space-y-[4-9]|gap-[5-9])[^"]*"/;
  for (const f of ['./features/repo/pulls/pulls-list.component.ts', './features/repo/pulls/pull-detail.component.ts',
    './features/repo/compare/compare.component.ts', './features/repo/settings/repo-settings.component.ts',
    './features/repo/repo-shell.component.ts']) {
    const m = read(f).match(CHROME);
    assert.equal(m, null, `${f}: ${m?.[0]}`);
  }
  const shell = read('./features/repo/repo-shell.component.ts');
  assert.match(shell, /\[class\]="flush\(\) \? ''/, 'repo content wrapper drops padding when flush');
});

// GITS-17: main page polish.
test('top bar, home toolbar and repo rows share the same horizontal gutter (left edges aligned)', () => {
  const header = headerOf(read('./app.component.ts'));
  assert.ok(hasGutter(classOf(header, /<div\b[^>]*h-14[^>]*>/)), 'top bar gutter');
  const dash = read('./features/dashboard/dashboard.component.ts');
  assert.ok(hasGutter(classOf(dash, /<div\b[^>]*data-testid="dashboard-toolbar"[^>]*>/)), 'toolbar gutter');
  assert.ok(hasGutter(classOf(dash, /<li\b[^>]*data-testid="repo-row"[^>]*>/)), 'repo row gutter');
});

test('repo rows are full-width, taller, two-line, with visible dividers', () => {
  const dash = read('./features/dashboard/dashboard.component.ts');
  const list = classOf(dash, /<ul\b[^>]*data-testid="repo-list"[^>]*>/);
  assert.match(list, /(^|\s)w-full(\s|$)/);
  assert.match(list, /(^|\s)divide-line-soft(\s|$)/);
  const row = classOf(dash, /<li\b[^>]*data-testid="repo-row"[^>]*>/);
  assert.match(row, /(^|\s)w-full(\s|$)/);
  assert.match(row, /(^|\s)py-3(\s|$)/, 'row has vertical padding');
  assert.match(dash, /data-testid="repo-line-1"/);
  assert.match(dash, /data-testid="repo-details"/);
});

test('repo action links are styled as buttons', () => {
  const dash = read('./features/dashboard/dashboard.component.ts');
  const links = dash.slice(dash.indexOf('data-testid="repo-links"'), dash.indexOf('</li>'));
  const anchors = links.match(/<a\b[^>]*>/g) ?? [];
  assert.equal(anchors.length, 4);
  for (const a of anchors) {
    assert.match(a, /class="[^"]*\be-btn-row\b[^"]*"/, a);
  }
});

test('every repository page uses the same left/right gutter as the top bar and home page (GITS-17)', () => {
  const files = {
    shell: './features/repo/repo-shell.component.ts',
    overview: './features/repo/overview/repo-overview.component.ts',
    code: './features/repo/code-browser/code-browser.component.ts',
    pulls: './features/repo/pulls/pulls-list.component.ts',
    pull: './features/repo/pulls/pull-detail.component.ts',
    compare: './features/repo/compare/compare.component.ts',
    settings: './features/repo/settings/repo-settings.component.ts'
  };
  const src = Object.fromEntries(Object.entries(files).map(([k, f]) => [k, read(f)]));
  assert.ok(hasGutter(classOf(src.shell, /<nav\b[^>]*data-testid="repo-tabs"[^>]*>/)), 'tabs');
  assert.ok(hasGutter(classOf(src.code, /<div\b[^>]*data-testid="code-toolbar"[^>]*>|<div class="[^"]*"\s*data-testid="code-toolbar"/)), 'code toolbar');
  assert.ok(hasGutter(src.overview.match(/<app-markdown class="([^"]*)"/)![1]), 'README');
  const firstBar = (s: string) => s.match(/class="(bg-white border-b border-line-soft [^"]*)"/)![1];
  assert.ok(hasGutter(firstBar(src.pulls)), 'PR list toolbar');
  assert.ok(hasGutter(firstBar(src.pull)), 'PR detail header');
  assert.ok(hasGutter(firstBar(src.compare)), 'compare toolbar');
  for (const m of src.settings.matchAll(/<div class="bg-white ([^"]*space-y-2)">/g)) {
    assert.ok(hasGutter(m[1]), `settings section: ${m[1]}`);
  }
  for (const [k, s] of Object.entries(src)) {
    // Section/bar containers must not use a gutter other than the shared one.
    const bad = s.match(/class="(?:bg-white border-b border-line-soft|bg-white) px-(?!3 )[\d.]+ py-[^"]*"/);
    assert.equal(bad, null, `${k}: ${bad?.[0]}`);
  }
});

test('Editorial Swiss tokens, zero drop shadows, and Yoko Stroke icon registry are wired', () => {
  const styles = read('../styles.css');
  assert.match(styles, /--accent:\s*#3B5BDB;/);
  assert.match(styles, /--accent-hover:\s*#2B4EC7;/);
  assert.match(styles, /--ink-1:\s*#111827;/);
  assert.match(styles, /--line:\s*#D1D5DB;/);
  assert.equal(/box-shadow:\s+(?!none\b)/.test(styles), false, 'styles.css must not use non-none box-shadow');

  const icons = read('./shared/ui/yoko-icons.ts');
  for (const key of ['search', 'plus', 'cross', 'check', 'clock', 'cloudAccept', 'copy', 'setting', 'user', 'warning', 'book', 'folder', 'file', 'document', 'arrowLeft', 'chevronDown', 'path', 'repeat', 'desktop']) {
    assert.ok(icons.includes(`${key}:`), `YOKO_ICONS missing ${key}`);
  }

  const iconCmp = read('./shared/ui/yoko-icon.component.ts');
  assert.match(iconCmp, /size = input<number>\(16\);/);
  assert.match(iconCmp, /strokeWidth = input<number>\(2\);/);

  const fileTree = read('./shared/components/file-tree.component.ts');
  assert.equal(fileTree.includes('folderOpen'), false, 'file-tree should use single-contour folder icon');
});

// GITS-22: consistent margins.
test('the page gutter is the same at every breakpoint and equals the top bar logo top inset', () => {
  const header = headerOf(read('./app.component.ts'));
  const bar = classOf(header, /<div\b[^>]*h-14[^>]*>/);
  assert.ok(hasGutter(bar), `top bar gutter: "${bar}"`);
  assert.match(header, /class="inline-flex items-center justify-center w-8 h-8 /, 'logo is h-8 inside the h-14 bar (12px top inset = px-3)');
  const files = ['./app.component.ts', './features/dashboard/dashboard.component.ts',
    './features/repo/repo-shell.component.ts', './features/repo/repo-quickstart.component.ts',
    './features/repo/overview/repo-overview.component.ts', './features/repo/code-browser/code-browser.component.ts',
    './features/repo/pulls/pulls-list.component.ts', './features/repo/pulls/pull-detail.component.ts',
    './features/repo/compare/compare.component.ts', './features/repo/settings/repo-settings.component.ts'];
  for (const f of files) {
    const m = read(f).match(/(?:sm|md|lg|xl):p[lrx]-(?:6|8|\[[^\]]*rem\])/);
    assert.equal(m, null, `${f}: breakpoint gutter override ${m?.[0]}`);
  }
});

test('code browser directory listing keeps the page gutter on mobile', () => {
  const code = read('./features/repo/code-browser/code-browser.component.ts');
  assert.match(code, /<table class="[^"]*\bresponsive-data-table table-gutter\b[^"]*">/);
  const styles = read('../styles.css');
  const mobile = styles.slice(styles.indexOf('@media (max-width: 639px)'));
  assert.match(mobile, /\.responsive-data-table\.table-gutter td\s*\{\s*padding-left:\s*0\.75rem !important;\s*padding-right:\s*0\.75rem !important;/);
  const tree = classOf(code, /<div id="file-tree-body"[\s\S]*?>/);
  assert.match(tree, /(^|\s)px-1\.5(\s|$)/, 'file tree keeps a left inset on mobile');
});

test('PR diff add-comment button is shown only on line hover (desktop) or selection (mobile)', () => {
  const css = read('../styles.css').replace(/\/\*[\s\S]*?\*\//g, '');
  const pull = read('./features/repo/pulls/pull-detail.component.ts');

  // Template: rows carry the selection state and the button carries the hook class.
  assert.match(pull, /class="inline-comment-btn\b/, 'add-comment button must use .inline-comment-btn');
  assert.match(pull, /\[class\.is-selected\]="isLineSelected\(/, 'diff rows must toggle .is-selected');
  assert.match(pull, /\(click\)="selectLine\(/, 'tapping a diff row must select the line');

  // Hidden (and not tappable) by default.
  const base = css.match(/(^|\n)\.inline-comment-btn\s*\{([^}]*)\}/);
  assert.ok(base, '.inline-comment-btn base rule missing');
  assert.match(base[2], /opacity:\s*0\s*;/);
  assert.match(base[2], /pointer-events:\s*none\s*;/);

  // Revealed on hover, only for devices with a real hover pointer.
  assert.match(css,
    /@media\s*\(hover:\s*hover\)\s*and\s*\(pointer:\s*fine\)\s*\{\s*\.diff-line-row:hover \.inline-comment-btn\s*\{[^}]*opacity:\s*1/,
    'button must appear on row hover inside a (hover: hover) media query');

  // Revealed when the line is selected (mobile tap) or keyboard-focused.
  assert.match(css,
    /\.diff-line-row\.is-selected \.inline-comment-btn,\s*\.inline-comment-btn:focus-visible\s*\{[^}]*opacity:\s*1[^}]*pointer-events:\s*auto/,
    'button must appear for the selected line and on keyboard focus');
});

test('GITS-24: top bar home crumb and mobile menu say "Repos"', () => {
  const app = read('./app.component.ts');
  const header = headerOf(app);
  const home = header.slice(header.indexOf('data-testid="breadcrumb-home"'));
  assert.match(home.slice(0, home.indexOf('</a>')), />\s*Repos\s*$/, 'home crumb reads "Repos"');
  assert.doesNotMatch(app, />\s*Repositories\s*</, 'no "Repositories" text left in the app shell');
  assert.match(app, /<span>Repos<\/span>/, 'mobile menu link reads "Repos"');
});

test('GITS-24: code page has no visible "Branch:" label next to the branch selector', () => {
  const code = read('./features/repo/code-browser/code-browser.component.ts');
  const toolbar = code.slice(code.indexOf('data-testid="code-toolbar"'), code.indexOf("@if (codeTab() === 'commits')"));
  assert.doesNotMatch(toolbar, /Branch:/, 'visible "Branch:" label removed');
  const label = toolbar.match(/<label\b[^>]*id="code-branch-label"[^>]*>/);
  assert.ok(label, 'accessible label kept for the branch selector');
  assert.match(label[0], /class="sr-only"/, 'label is screen-reader only');
});

test('GITS-24: repo pills (visibility, role, CSR mirror) share one size', () => {
  const src = read('./features/repo/repo-badges.component.ts');
  const shared = src.match(/REPO_BADGE_CLASS = '([^']+)'/);
  assert.ok(shared, 'shared REPO_BADGE_CLASS constant');
  for (const cls of ['e-pill', 'h-5', 'text-[11px]', 'leading-none']) {
    assert.ok(shared[1].split(/\s+/).includes(cls), `shared pill class includes ${cls}`);
  }
  const pills = src.match(/<span\b[^>]*\[class\]="badgeClass\b[^>]*>/g) ?? [];
  assert.equal(pills.length, 3, 'visibility, role and CSR mirror pills all use badgeClass');
  assert.match(src, /\[attr\.aria-describedby\]="tooltipId"/, 'tooltip id is unique per instance (one per home page row)');
  assert.match(src, /\[id\]="tooltipId"/);
  assert.doesNotMatch(src, /id="csr-mirror-tooltip"/, 'no hard-coded (duplicated) tooltip id');
  assert.doesNotMatch(src, /class="e-pill\b/, 'no pill with its own ad-hoc sizing');
  assert.doesNotMatch(src, /inline-block/, 'CSR tooltip wrapper must not add inline-block line-box height');
  assert.match(src, /visibilityLabel\(\)/, 'visibility shown in sentence case');
});

test('GITS-30: "Git Auth" button label and copy icons in the top right of each instruction snippet', () => {
  const bar = read('./features/repo/repo-clone-bar.component.ts');
  assert.match(bar, /<span>Git Auth<\/span>/, 'button is labelled "Git Auth"');
  assert.doesNotMatch(bar, /Git Auth \(IAP\)/, 'no "(IAP)" suffix on the button');

  const dialog = bar.slice(bar.indexOf('<dialog #iapDialog'), bar.indexOf('</dialog>'));
  assert.doesNotMatch(dialog, /Copy commands|Copy clone command'\s*\}\}|Copy install command'\s*\}\}|e-btn-row/,
    'no text copy buttons in the dialog');
  const snippets = dialog.split('data-testid="git-auth-snippet"').slice(1);
  assert.equal(snippets.length, 5, 'every command block has a copy icon');
  for (const s of snippets) {
    const btn = s.slice(s.indexOf('<button'), s.indexOf('</button>'));
    assert.match(btn, /data-testid="git-auth-copy"/);
    assert.match(btn, /class="absolute top-1\.5 right-1\.5 /, 'icon sits in the top right of the panel');
    assert.match(btn, /\[attr\.aria-label\]=/, 'icon-only button has an accessible label');
    assert.match(btn, /<app-yoko-icon \[name\]="copiedKey\(\) === '\w+' \? 'check' : 'copy'"/);
    assert.doesNotMatch(btn, /shadow-/);
    assert.match(s.slice(0, s.indexOf('<button')), /<pre class="[^"]*\bpr-10\b/, 'text keeps clear of the icon');
  }
});

test('GITS-30: copy confirmations wait for the clipboard write to succeed', () => {
  const bar = read('./features/repo/repo-clone-bar.component.ts');
  assert.match(bar, /async copyText\(text: string, key: CopyKey\)[\s\S]*?if \(!\(await copyToClipboard\(text\)\)\) return;\s*this\.copiedKey\.set\(key\)/);
  assert.match(bar, /async copyCloneUrl\([\s\S]*?if \(!\(await copyToClipboard\([^)]*\)\)\)\) return;\s*this\.copied\.set\(true\)/);
  assert.doesNotMatch(bar, /navigator\.clipboard/, 'all clipboard access goes through copyToClipboard');
});

test('GITS-31: repo tabs are sticky and aligned with the top bar home icon; branch dropdown sits on the gutter', () => {
  const shell = read('./features/repo/repo-shell.component.ts');
  const nav = classOf(shell, /<nav aria-label="Repository"[^>]*>/);
  assert.match(nav, /\bsticky top-\[var\(--app-header-h\)\] z-20\b/, 'tabs stay pinned under the app header');
  assert.match(nav, /\bh-11\b/, 'tabs height matches --repo-tabs-h');
  assert.match(nav, /\boverflow-x-auto scrollbar-none\b/);
  assert.ok(/\bbg-white\b/.test(nav), 'opaque background so content scrolls underneath');
  // The first tab is pulled left by its own horizontal padding (.e-nav-tab 0.625rem = -ml-2.5), so its icon
  // starts on the shared px-3 gutter, like the top bar home icon.
  assert.match(nav, /\bpx-3\b/);
  assert.match(shell, /data-testid="repo-tab-overview"\s*class="e-nav-tab -ml-2\.5"/);
  const css = read('../styles.css');
  assert.match(css, /\.e-nav-tab \{[^}]*padding: 0\.25rem 0\.625rem;/, 'tab padding the alignment relies on');

  const code = read('./features/repo/code-browser/code-browser.component.ts');
  const toolbar = code.slice(code.indexOf('data-testid="code-toolbar"'), code.indexOf('<app-branch-select'));
  assert.match(toolbar, /px-3/, 'toolbar uses the shared gutter');
  const wrapper = toolbar.slice(toolbar.lastIndexOf('<div class="'));
  assert.doesNotMatch(wrapper, /space-x-/, 'no sibling margin from the sr-only label before the dropdown');

  const pr = read('./features/repo/pulls/pull-detail.component.ts');
  assert.doesNotMatch(pr, /\btop-14\b|scroll-mt-14\b|6\.25rem/, 'PR sticky offsets come from --repo-sticky-top');
  assert.equal(pr.match(/scroll-mt-\[var\(--repo-sticky-top\)\]/g)?.length, 3, 'conflicts panel + conflict and diff file anchors');

  // Offsets are defined once; the tabs height is border-box (border-b is inside h-11), the header adds a 1px border.
  const header = classOf(read('./app.component.ts'), /<header\b[^>]*>/);
  assert.match(header, /\bborder-b\b.*\bsticky top-0\b.*pt-\[env\(safe-area-inset-top\)\]/);
  assert.match(css, /--app-header-h: calc\(3\.5rem \+ 1px \+ env\(safe-area-inset-top\)\);/);
  assert.match(css, /--repo-tabs-h: 2\.75rem;/);
  assert.match(css, /--repo-sticky-top: calc\(var\(--app-header-h\) \+ var\(--repo-tabs-h\)\);/);
  assert.match(css, /\.scrollbar-none \{\s*scrollbar-width: none;\s*\}\s*\.scrollbar-none::-webkit-scrollbar \{\s*display: none;/, 'scrollbar-none is defined');
});

test('GITS-31: code page parent directory row shows only ".."', () => {
  const code = read('./features/repo/code-browser/code-browser.component.ts');
  assert.doesNotMatch(code, /\(parent directory\)/);
  assert.match(code, /data-testid="code-parent-dir">\s*<td[^>]*>\.\.<\/td>/);
});

test('GITS-33: home page rows use the repo page pills; description and details each on their own line', () => {
  const dash = read('./features/dashboard/dashboard.component.ts');
  const row = dash.slice(dash.indexOf('data-testid="repo-row"'), dash.indexOf('</li>'));
  const line1 = row.slice(row.indexOf('data-testid="repo-line-1"'), row.indexOf('</div>'));
  assert.match(line1, /<app-repo-badges \[repository\]="repo" variant="list"><\/app-repo-badges>/, 'visibility + CSR mirror pills next to the name');
  assert.doesNotMatch(line1, /description|CSR: /, 'no description or long CSR pill on the name line');

  const descAt = row.indexOf('data-testid="repo-description"');
  const detailsAt = row.indexOf('data-testid="repo-details"');
  assert.ok(row.indexOf('data-testid="repo-line-1"') < descAt && descAt < detailsAt, 'name, then description, then details');
  assert.match(row, /<p class="m-0 text-ink-2 break-words" data-testid="repo-description">/, 'description is a block of its own');
  // The left column stacks its lines vertically at every width (the row itself goes side-by-side with the links on md+).
  assert.match(row, /<div class="flex-1 min-w-0 space-y-1\.5">/);

  const badges = read('./features/repo/repo-badges.component.ts');
  assert.match(badges, /readonly variant = input<'topbar' \| 'list'>\('topbar'\)/);
  assert.match(badges, /@if \(variant\(\) === 'topbar'\) \{\s*<span [^>]*data-testid="repo-role-badge"/, 'role pill only in the top bar');
  assert.match(badges, /variant\(\) === 'list' \? 'inline-flex' : 'hidden sm:inline-flex'/, 'CSR mirror pill always visible in the list');
});

test('GITS-36: Cloud Build on push uses the same section design as the other repo settings', () => {
  const settings = read('./features/repo/settings/repo-settings.component.ts');
  const start = settings.indexOf('<!-- 7. Cloud Build on push');
  assert.ok(start > 0, 'Cloud Build section exists');
  const section = settings.slice(start, settings.indexOf('</form>', start));
  // Same white card, gutter and vertical rhythm as sections 1-6; spans both columns so the grid has no empty cell.
  assert.match(section, /<div class="bg-white lg:col-span-2 px-3 py-2 space-y-2">/);
  assert.doesNotMatch(section, /py-4|mb-3/, 'no one-off spacing');
  // Numbered heading like the other sections, with the status pill on the heading row (as in the CSR mirror section).
  assert.match(section, /<h2 class="text-sm font-semibold text-ink-1">7\. Cloud Build on push<\/h2>/);
  assert.match(section, /<span class="e-pill e-pill-warn text-\[11px\][^"]*">\s*Status: \{\{ r\.cloudBuildLastStatus \}\}/);
  assert.match(section, /<p class="text-xs text-ink-2">/);
  // Form fields stack on mobile, like every other settings grid.
  assert.match(section, /<form \(ngSubmit\)="saveCloudBuild\(\)" class="space-y-3 text-xs">/);
  assert.match(section, /<div class="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-4 gap-3">/);
});

test('GITS-37: clone bar shows only "owner/repo.git"; tooltip and Copy use the full URL', () => {
  const bar = read('./features/repo/repo-clone-bar.component.ts');
  const code = bar.match(/<code\b[^>]*data-testid="repo-clone-url"[^>]*>([\s\S]*?)<\/code>/);
  assert.ok(code, 'clone URL element exists');
  assert.match(code[0], /\[title\]="cloneUrl\(owner\(\), repo\(\)\)"/, 'full URL is the tooltip');
  assert.equal(code[1].trim(), '{{ clonePath(owner(), repo()) }}', 'only the project path is displayed');
  assert.match(bar, /clonePath\(owner: string, repo: string\): string \{\s*return `\$\{owner\}\/\$\{repo\}\.git`;/);
  assert.match(bar, /cloneUrl\(owner: string, repo: string\): string \{\s*return `\$\{this\.originUrl\(\)\}\/git\/\$\{this\.clonePath\(owner, repo\)\}`;/);
  assert.match(bar, /async copyCloneUrl\([\s\S]*?copyToClipboard\(this\.cloneUrl\(owner, repo\)\)/, 'Copy copies the full URL');
});
