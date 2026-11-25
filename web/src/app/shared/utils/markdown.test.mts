// Unit tests for the README Markdown renderer (GITS-3).
// Run with `npm test` (Node's built-in test runner with native TypeScript type stripping).
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { isMarkdownPath, renderMarkdown, resolveRepoLink } from './markdown.ts';

const ctx = { repoRoute: '/r/acme/service' };

test('isMarkdownPath recognises markdown READMEs case-insensitively', () => {
  assert.equal(isMarkdownPath('README.md'), true);
  assert.equal(isMarkdownPath('readme.MD'), true);
  assert.equal(isMarkdownPath('README.markdown'), true);
  assert.equal(isMarkdownPath('README.txt'), false);
  assert.equal(isMarkdownPath('README'), false);
  assert.equal(isMarkdownPath(''), false);
  assert.equal(isMarkdownPath(undefined), false);
});

test('renderMarkdown renders headings, emphasis, lists, code and tables', () => {
  const html = renderMarkdown(
    '# Title\n\nSome **bold** and `code`.\n\n- one\n- two\n\n```go\nfunc main() {}\n```\n\n| a | b |\n|---|---|\n| 1 | 2 |\n'
  );
  assert.match(html, /<h1>Title<\/h1>/);
  assert.match(html, /<strong>bold<\/strong>/);
  assert.match(html, /<code>code<\/code>/);
  assert.match(html, /<ul>\s*<li>one<\/li>\s*<li>two<\/li>\s*<\/ul>/);
  assert.match(html, /<pre><code class="language-go">func main\(\) \{\}/);
  assert.match(html, /<table>/);
  assert.match(html, /<td>1<\/td>/);
});

test('renderMarkdown escapes raw HTML instead of emitting it', () => {
  const html = renderMarkdown('<script>alert(1)</script>\n\nhello <img src=x onerror=alert(1)>');
  assert.doesNotMatch(html, /<script>/);
  assert.doesNotMatch(html, /<img/);
  assert.match(html, /&lt;script&gt;/);
});

test('renderMarkdown returns empty output for empty input', () => {
  assert.equal(renderMarkdown('').trim(), '');
});

test('renderMarkdown rewrites relative links to code-browser routes', () => {
  const html = renderMarkdown('[docs](docs/guide.md) [site](https://example.com) [top](#intro)', ctx);
  assert.match(html, /href="\/r\/acme\/service\?path=docs%2Fguide\.md&amp;view=blob"/);
  assert.match(html, /href="https:\/\/example\.com"/);
  assert.match(html, /href="#intro"/);
});

test('resolveRepoLink keeps absolute, protocol-relative and anchor links unchanged', () => {
  assert.equal(resolveRepoLink('https://example.com/x', ctx), 'https://example.com/x');
  assert.equal(resolveRepoLink('mailto:a@b.c', ctx), 'mailto:a@b.c');
  assert.equal(resolveRepoLink('//cdn.example.com/a.png', ctx), '//cdn.example.com/a.png');
  assert.equal(resolveRepoLink('#section', ctx), '#section');
});

test('resolveRepoLink resolves relative paths, directories, branches and ..', () => {
  assert.equal(resolveRepoLink('./LICENSE', ctx), '/r/acme/service?path=LICENSE&view=blob');
  assert.equal(resolveRepoLink('docs/', ctx), '/r/acme/service?path=docs');
  assert.equal(resolveRepoLink('a%20b.md#x', ctx), '/r/acme/service?path=a+b.md&view=blob');
  assert.equal(
    resolveRepoLink('../README.md', { ...ctx, baseDir: 'sub/dir', ref: 'feature/x' }),
    '/r/acme/service?ref=feature%2Fx&path=sub%2FREADME.md&view=blob'
  );
  assert.equal(resolveRepoLink('/', ctx), '/r/acme/service');
});

// GITS-5: PR descriptions and comments are user-typed, so single newlines become <br>.
test('renderMarkdown keeps single line breaks only when breaks is enabled', () => {
  const src = 'first line\nsecond line';
  assert.doesNotMatch(renderMarkdown(src), /<br>/);
  assert.match(renderMarkdown(src, undefined, { breaks: true }), /first line<br>second line/);
});

test('renderMarkdown renders comment-style markdown safely with breaks enabled', () => {
  const html = renderMarkdown(
    'LGTM :+1:\n- [x] tests\n- [ ] docs\n\n```diff\n- old\n+ new\n```\n<b onclick="x()">hi</b>',
    { repoRoute: '/r/acme/service', ref: 'feat/x' },
    { breaks: true }
  );
  // Rendered as glyphs (not <input>) because Angular's sanitizer strips form controls.
  assert.match(html, /<span class="task-box task-box-checked"[^>]*>☑<\/span> tests/);
  assert.match(html, /<span class="task-box"[^>]*>☐<\/span> docs/);
  assert.doesNotMatch(html, /<input/);
  assert.match(html, /<pre><code class="language-diff">- old\n\+ new/);
  assert.doesNotMatch(html, /<b onclick/);
  assert.match(html, /&lt;b onclick=/);
});

test('renderMarkdown resolves relative links in comments against the PR branch', () => {
  const html = renderMarkdown('see [main.go](main.go)', { repoRoute: '/r/acme/service', ref: 'feat/x' }, { breaks: true });
  assert.match(html, /href="\/r\/acme\/service\?ref=feat%2Fx&amp;path=main\.go&amp;view=blob"/);
});
