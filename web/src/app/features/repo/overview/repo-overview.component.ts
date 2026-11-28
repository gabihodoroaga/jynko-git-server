import { Component, DestroyRef, OnInit, computed, inject, signal } from '@angular/core';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { ActivatedRoute, Router, RouterLink } from '@angular/router';
import { combineLatest, of } from 'rxjs';
import { ApiService } from '../../../core/services/api.service';
import { RepoContextService } from '../../../core/services/repo-context.service';
import { MarkdownComponent } from '../../../shared/components/markdown.component';
import { MarkdownLinkContext, isMarkdownPath } from '../../../shared/utils/markdown';
import { repoCodeCommands } from '../../../shared/utils/repo-routes';
import { RepoQuickstartComponent } from '../repo-quickstart.component';

/**
 * Repository Overview tab (GITS-12): renders only the repository README.
 * File browsing lives on the Code tab (`/r/:owner/:repo/code`).
 */
@Component({
  selector: 'app-repo-overview',
  standalone: true,
  imports: [RouterLink, MarkdownComponent, RepoQuickstartComponent],
  host: { class: 'block' },
  template: `
    @if (loading()) {
      <div class="bg-white border-b border-slate-200 px-3 sm:px-6 lg:px-8 py-2 text-xs text-slate-500">
        Loading overview...
      </div>
    } @else if (error()) {
      <div role="alert" class="px-3 sm:px-6 lg:px-8 py-2 bg-rose-50 border-b border-rose-200 text-xs text-rose-700">
        Failed to load the repository overview.
        <button type="button" (click)="reload()" class="underline cursor-pointer">Retry</button>
      </div>
    } @else if (isEmptyRepo()) {
      <app-repo-quickstart [owner]="owner()" [repo]="repoName()" [defaultBranch]="defaultBranchName()"></app-repo-quickstart>
    } @else if (readmeContent()) {
      <!-- GITS-15: README renders edge-to-edge (no card, margins or large padding) -->
      <section class="bg-white"
               aria-labelledby="readme-heading"
               data-testid="overview-readme">
        <div class="px-3 sm:px-6 lg:px-8 py-1.5 bg-slate-50 border-b border-slate-200 flex items-center justify-between gap-3 text-xs">
          <h2 id="readme-heading" class="font-semibold text-slate-700 code-font truncate">{{ readmeName() }}</h2>
          <a [routerLink]="codeCommands()"
             [queryParams]="readmeFileQuery()"
             class="shrink-0 text-sky-600 hover:text-sky-500 font-medium">
            View file
          </a>
        </div>
        @if (readmeIsMarkdown()) {
          <!-- Rendered Markdown (sanitized; see MarkdownComponent) -->
          <app-markdown class="block px-3 sm:px-6 lg:px-8 py-2"
                        data-testid="readme-markdown"
                        [source]="readmeContent()"
                        [linkContext]="readmeLinkContext()"></app-markdown>
        } @else {
          <pre class="px-3 sm:px-6 lg:px-8 py-2 m-0 text-sm text-slate-800 whitespace-pre-wrap font-sans leading-relaxed">{{ readmeContent() }}</pre>
        }
      </section>
    } @else {
      <div class="bg-white border-b border-slate-200 px-3 sm:px-6 lg:px-8 py-2 space-y-1" data-testid="overview-no-readme">
        <p class="text-sm text-slate-600">This repository does not have a README yet.</p>
        <p class="text-xs text-slate-500">Add a <code class="code-font px-1 py-0.5 rounded bg-slate-100">README.md</code> to the repository root to describe the project here.</p>
        <a [routerLink]="codeCommands()" [queryParams]="refQuery()"
           class="inline-block px-3.5 py-1.5 rounded-lg bg-sky-600 hover:bg-sky-500 text-white text-xs font-semibold transition">
          Browse code
        </a>
      </div>
    }
  `
})
export class RepoOverviewComponent implements OnInit {
  private readonly destroyRef = inject(DestroyRef);
  private readonly route = inject(ActivatedRoute);
  private readonly router = inject(Router);
  private readonly api = inject(ApiService);
  private readonly ctx = inject(RepoContextService);

  readonly owner = signal<string>('');
  readonly repoName = signal<string>('');
  /** `?ref=` from the URL ('' = repository default branch). */
  readonly requestedRef = signal<string>('');

  readonly loading = signal<boolean>(true);
  readonly error = signal<boolean>(false);
  readonly hasCommits = signal<boolean>(true);
  readonly readmeContent = signal<string>('');
  readonly readmePath = signal<string>('');

  readonly readmeName = computed<string>(() => this.readmePath() || 'README.md');
  // Older servers only return `readmeContent` (always README.md-first), so default to Markdown.
  readonly readmeIsMarkdown = computed<boolean>(() => !this.readmePath() || isMarkdownPath(this.readmePath()));
  readonly isEmptyRepo = computed<boolean>(() => !this.hasCommits());

  readonly defaultBranchName = computed<string>(() => {
    const def = this.ctx.branches().find((b) => b.isDefault)?.name;
    if (def) {
      return def;
    }
    const raw = this.ctx.repository()?.defaultBranch || '';
    return (raw.startsWith('refs/heads/') ? raw.slice('refs/heads/'.length) : raw) || 'main';
  });

  readonly codeCommands = computed<string[]>(() => repoCodeCommands(this.owner(), this.repoName()));
  readonly refQuery = computed<Record<string, string>>(() => {
    const query: Record<string, string> = {};
    if (this.requestedRef()) {
      query['ref'] = this.requestedRef();
    }
    return query;
  });
  readonly readmeFileQuery = computed<Record<string, string>>(() => ({
    ...this.refQuery(),
    path: this.readmeName(),
    view: 'blob'
  }));

  /** Relative links in the README open in the Code tab. */
  readonly readmeLinkContext = computed<MarkdownLinkContext>(() => ({
    repoRoute: this.router.serializeUrl(this.router.createUrlTree(this.codeCommands())),
    ref: this.requestedRef() || undefined,
    baseDir: ''
  }));

  ngOnInit(): void {
    const parentParams$ = this.route.parent ? this.route.parent.paramMap : of(this.route.snapshot.paramMap);
    combineLatest([parentParams$, this.route.queryParamMap])
      .pipe(takeUntilDestroyed(this.destroyRef))
      .subscribe(([params, query]) => {
        this.owner.set(params.get('owner') || '');
        this.repoName.set(params.get('repo') || '');
        this.requestedRef.set(query.get('ref') || '');
        this.reload();
      });
  }

  reload(): void {
    const owner = this.owner();
    const repo = this.repoName();
    if (!owner || !repo) {
      return;
    }
    this.loading.set(true);
    this.error.set(false);
    this.api.getTree(owner, repo, this.requestedRef(), '').subscribe({
      next: (res) => {
        if (owner !== this.owner() || repo !== this.repoName()) {
          return;
        }
        this.hasCommits.set(Boolean(res.latestCommit) || (res.branches || []).some((b) => Boolean(b.sha)));
        this.readmeContent.set(res.readmeContent || '');
        this.readmePath.set(res.readmePath || '');
        this.loading.set(false);
      },
      error: () => {
        this.error.set(true);
        this.loading.set(false);
      }
    });
  }
}
