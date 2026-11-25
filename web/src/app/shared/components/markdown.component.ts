import { ChangeDetectionStrategy, Component, computed, inject, input } from '@angular/core';
import { Router } from '@angular/router';
import { MarkdownLinkContext, renderMarkdown } from '../utils/markdown';

/**
 * Renders a Markdown string as sanitized HTML (GITS-3 / GITS-5).
 *
 * - Parsing is memoized via `computed`, so change detection does not re-parse.
 * - Output is bound through `[innerHTML]` (Angular DomSanitizer) and raw HTML in
 *   the source is escaped by `renderMarkdown`.
 * - Clicks on in-app links (`/r/...`) are routed through the Angular router
 *   instead of triggering a full page reload.
 */
@Component({
  selector: 'app-markdown',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: `<div class="markdown-body"
                  [class.markdown-compact]="compact()"
                  data-testid="markdown"
                  [innerHTML]="html()"
                  (click)="onClick($event)"></div>`
})
export class MarkdownComponent {
  private readonly router = inject(Router);

  /** Markdown source to render. */
  readonly source = input<string | null | undefined>('');
  /** How relative links are resolved to code-browser routes (omit to leave them as-is). */
  readonly linkContext = input<MarkdownLinkContext | undefined>(undefined);
  /** Treat single newlines as line breaks (comment style). */
  readonly breaks = input<boolean>(false);
  /** Smaller typography for comments and other dense UI. */
  readonly compact = input<boolean>(false);

  readonly html = computed<string>(() => {
    const src = this.source();
    if (!src) {
      return '';
    }
    return renderMarkdown(src, this.linkContext(), { breaks: this.breaks() });
  });

  onClick(event: MouseEvent): void {
    if (event.defaultPrevented || event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) {
      return;
    }
    const anchor = (event.target as HTMLElement | null)?.closest?.('a');
    const href = anchor?.getAttribute('href') || '';
    if (!anchor || anchor.target === '_blank' || !href.startsWith('/r/')) {
      return;
    }
    event.preventDefault();
    this.router.navigateByUrl(href);
  }
}
