import { Marked, type Tokens } from 'marked';

/** README file names (lower-cased) whose content should be rendered as Markdown. */
const MARKDOWN_EXTENSIONS = ['.md', '.markdown', '.mdown', '.mkd'];

/** Returns true when the given file path points at a Markdown document. */
export function isMarkdownPath(path: string | null | undefined): boolean {
  const lower = (path || '').toLowerCase();
  return MARKDOWN_EXTENSIONS.some((ext) => lower.endsWith(ext));
}

export interface MarkdownLinkContext {
  /** Code-browser route for the repository, e.g. `/r/acme/service`. */
  repoRoute: string;
  /** Branch to keep in the generated links (omit for the default branch). */
  ref?: string;
  /** Directory of the rendered document within the repository ('' for root). */
  baseDir?: string;
}

const SCHEME_RE = /^[a-z][a-z0-9+.-]*:/i;

/**
 * Builds an in-app href for a link that appears inside a rendered document.
 * Absolute URLs (`https:`, `mailto:` ...), protocol-relative URLs and in-page
 * anchors are returned unchanged. Relative repository paths are resolved
 * against `baseDir` and turned into code-browser links (`?path=...&view=blob`).
 */
export function resolveRepoLink(href: string, ctx: MarkdownLinkContext): string {
  const trimmed = (href || '').trim();
  if (!trimmed || trimmed.startsWith('#') || trimmed.startsWith('//') || SCHEME_RE.test(trimmed)) {
    return trimmed;
  }

  // Drop query/fragment: the code browser addresses files by path only.
  const pathPart = trimmed.split('#')[0].split('?')[0];

  const isDir = pathPart.endsWith('/');
  const segments = pathPart.startsWith('/')
    ? []
    : (ctx.baseDir || '').split('/').filter(Boolean);
  for (const seg of pathPart.split('/')) {
    if (!seg || seg === '.') {
      continue;
    }
    if (seg === '..') {
      segments.pop();
    } else {
      segments.push(seg);
    }
  }

  let decoded: string[];
  try {
    decoded = segments.map((s) => decodeURIComponent(s));
  } catch {
    decoded = segments;
  }
  const resolved = decoded.join('/');

  const params = new URLSearchParams();
  if (ctx.ref) {
    params.set('ref', ctx.ref);
  }
  if (resolved) {
    params.set('path', resolved);
    if (!isDir) {
      params.set('view', 'blob');
    }
  }
  const qs = params.toString();
  return `${ctx.repoRoute}${qs ? `?${qs}` : ''}`;
}

/**
 * Renders GitHub-flavoured Markdown to an HTML string.
 *
 * The output MUST be bound through Angular's `[innerHTML]`, which runs it
 * through the built-in DomSanitizer (scripts, event handlers and
 * `javascript:` URLs are stripped). Raw HTML blocks in the source are escaped
 * here as well, so READMEs, PR descriptions and comments cannot inject markup.
 */
export interface RenderMarkdownOptions {
  /**
   * Treat single newlines as `<br>` (GitHub comment style). Use for
   * user-typed text such as PR descriptions and comments; leave off for files.
   */
  breaks?: boolean;
}

export function renderMarkdown(
  source: string,
  linkCtx?: MarkdownLinkContext,
  options: RenderMarkdownOptions = {}
): string {
  const md = new Marked({ gfm: true, breaks: Boolean(options.breaks), async: false });
  md.use({
    renderer: {
      html(token: Tokens.HTML | Tokens.Tag): string {
        return escapeHtml(token.text);
      },
      // Angular's DomSanitizer strips <input>, so task-list boxes are rendered as glyphs.
      checkbox({ checked }: Tokens.Checkbox): string {
        return checked
          ? '<span class="task-box task-box-checked" title="Done">☑</span> '
          : '<span class="task-box" title="Not done">☐</span> ';
      }
    },
    walkTokens(token) {
      if (!linkCtx) {
        return;
      }
      if (token.type === 'link') {
        (token as Tokens.Link).href = resolveRepoLink((token as Tokens.Link).href, linkCtx);
      }
    }
  });
  return md.parse(source || '') as string;
}

function escapeHtml(text: string): string {
  return text
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;')
    .replace(/'/g, '&#39;');
}
