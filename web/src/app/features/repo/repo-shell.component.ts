import { Component, OnInit, computed, inject } from '@angular/core';
import { toSignal } from '@angular/core/rxjs-interop';
import { ActivatedRoute, IsActiveMatchOptions, NavigationEnd, Router, RouterLink, RouterLinkActive, RouterOutlet } from '@angular/router';
import { filter, map } from 'rxjs';
import { RepoContextService } from '../../core/services/repo-context.service';
import { isFlushRepoSection, parseRepoRoute } from '../../shared/utils/app-breadcrumbs';

/**
 * Repository page shell (GITS-14).
 *
 * The repository name and badges live in the app top bar breadcrumb and the
 * clone URL / Git Auth in the code page toolbar, so the shell is only the tab
 * bar. Sections stack without gaps; non-code tabs get page padding.
 */
@Component({
  selector: 'app-repo-shell',
  standalone: true,
  imports: [RouterOutlet, RouterLink, RouterLinkActive],
  host: { class: 'block' },
  template: `
    @if (ctx.error()) {
      <div class="m-3 sm:m-6 p-4 rounded-xl bg-rose-50 border border-rose-200 text-sm text-rose-700">
        {{ ctx.error() }}
      </div>
    } @else {
      @if (ctx.repository(); as repo) {
        <!-- Instant Sub-Navigation Tabs (Horizontal swipeable on mobile) -->
        <nav aria-label="Repository" data-testid="repo-tabs"
             class="bg-white border-b border-slate-200 px-3 sm:px-6 lg:px-8 h-11 flex items-center space-x-1 overflow-x-auto scrollbar-none text-xs sm:text-sm">
          <a [routerLink]="['/r', repo.owner, repo.name]"
             [routerLinkActiveOptions]="overviewTabActiveOptions"
             routerLinkActive="bg-sky-50 text-sky-700 border-sky-200 font-semibold"
             data-testid="repo-tab-overview"
             class="whitespace-nowrap px-3 sm:px-3.5 py-1 rounded-md border border-transparent text-slate-600 hover:text-slate-900 hover:bg-slate-50 transition">
            Overview
          </a>
          <a [routerLink]="['/r', repo.owner, repo.name, 'code']"
             [routerLinkActiveOptions]="codeTabActiveOptions"
             routerLinkActive="bg-sky-50 text-sky-700 border-sky-200 font-semibold"
             data-testid="repo-tab-code"
             class="whitespace-nowrap px-3 sm:px-3.5 py-1 rounded-md border border-transparent text-slate-600 hover:text-slate-900 hover:bg-slate-50 transition">
            Code
          </a>
          <a [routerLink]="['/r', repo.owner, repo.name, 'pulls']"
             routerLinkActive="bg-sky-50 text-sky-700 border-sky-200 font-semibold"
             class="whitespace-nowrap px-3 sm:px-3.5 py-1 rounded-md border border-transparent text-slate-600 hover:text-slate-900 hover:bg-slate-50 transition">
            Pull Requests
          </a>
          <a [routerLink]="['/r', repo.owner, repo.name, 'compare']"
             routerLinkActive="bg-sky-50 text-sky-700 border-sky-200 font-semibold"
             class="whitespace-nowrap px-3 sm:px-3.5 py-1 rounded-md border border-transparent text-slate-600 hover:text-slate-900 hover:bg-slate-50 transition">
            Compare Branches
          </a>
          <a [routerLink]="['/r', repo.owner, repo.name, 'settings']"
             routerLinkActive="bg-sky-50 text-sky-700 border-sky-200 font-semibold"
             class="whitespace-nowrap px-3 sm:px-3.5 py-1 rounded-md border border-transparent text-slate-600 hover:text-slate-900 hover:bg-slate-50 transition">
            Settings &amp; Governance
          </a>
        </nav>

        <div [class]="flush() ? '' : 'px-3 sm:px-6 lg:px-8 py-4 sm:py-6'" data-testid="repo-content">
          <router-outlet></router-outlet>
        </div>
      } @else {
        <div class="m-3 sm:m-6 bg-white border border-slate-200 rounded-xl p-8 text-center text-sm text-slate-500">
          Loading repository...
        </div>
      }
    }
  `
})
export class RepoShellComponent implements OnInit {
  private readonly route = inject(ActivatedRoute);
  private readonly router = inject(Router);
  readonly ctx = inject(RepoContextService);

  private readonly url = toSignal(
    this.router.events.pipe(
      filter((e): e is NavigationEnd => e instanceof NavigationEnd),
      map((e) => e.urlAfterRedirects)
    ),
    { initialValue: this.router.url }
  );
  /** Code page renders edge-to-edge (no padding between toolbar and panes). */
  readonly flush = computed<boolean>(() => isFlushRepoSection(parseRepoRoute(this.url())));

  /** Overview tab: only the repository root (`?ref=` allowed), not its sub-pages. */
  readonly overviewTabActiveOptions: IsActiveMatchOptions = {
    paths: 'exact',
    queryParams: 'ignored',
    matrixParams: 'ignored',
    fragment: 'ignored'
  };

  /** Code tab stays active while browsing files/folders (`?path=&view=&ref=`). */
  readonly codeTabActiveOptions: IsActiveMatchOptions = {
    paths: 'exact',
    queryParams: 'ignored',
    matrixParams: 'ignored',
    fragment: 'ignored'
  };

  ngOnInit(): void {
    this.route.paramMap.subscribe((params) => {
      const owner = params.get('owner') || '';
      const repo = params.get('repo') || '';
      if (owner && repo) {
        this.ctx.loadRepository(owner, repo);
      }
    });
  }
}
