import { Component, OnInit, computed, inject } from '@angular/core';
import { toSignal } from '@angular/core/rxjs-interop';
import { ActivatedRoute, IsActiveMatchOptions, NavigationEnd, Router, RouterLink, RouterLinkActive, RouterOutlet } from '@angular/router';
import { filter, map } from 'rxjs';
import { RepoContextService } from '../../core/services/repo-context.service';
import { isFlushRepoSection, parseRepoRoute } from '../../shared/utils/app-breadcrumbs';
import { YokoIconComponent } from '../../shared/ui/yoko-icon.component';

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
  imports: [RouterOutlet, RouterLink, RouterLinkActive, YokoIconComponent],
  host: { class: 'block' },
  template: `
    @if (ctx.error()) {
      <div class="px-3 py-2 bg-[#FFF5F5] border-b border-[#FAD1D1] text-xs text-[#C92A2A]">
        {{ ctx.error() }}
      </div>
    } @else {
      @if (ctx.repository(); as repo) {
        <!-- Instant Sub-Navigation Tabs (Horizontal swipeable on mobile) -->
        <!-- GITS-31: pinned under the sticky app header (--app-header-h in styles.css). The first tab is pulled left by
             its own padding (-ml-2.5 = 0.625rem) so its icon lines up with the top bar home icon on the px-3 gutter -->
        <nav aria-label="Repository" data-testid="repo-tabs"
             class="sticky top-[var(--app-header-h)] z-20 bg-white border-b border-line-soft px-3 h-11 flex items-center space-x-1 overflow-x-auto scrollbar-none text-xs sm:text-sm">
          <a [routerLink]="['/r', repo.owner, repo.name]"
             [routerLinkActiveOptions]="overviewTabActiveOptions"
             routerLinkActive="e-nav-tab-active"
             data-testid="repo-tab-overview"
             class="e-nav-tab -ml-2.5">
            <app-yoko-icon name="book"></app-yoko-icon>
            <span>Overview</span>
          </a>
          <a [routerLink]="['/r', repo.owner, repo.name, 'code']"
             [routerLinkActiveOptions]="codeTabActiveOptions"
             routerLinkActive="e-nav-tab-active"
             data-testid="repo-tab-code"
             class="e-nav-tab">
            <app-yoko-icon name="folder"></app-yoko-icon>
            <span>Code</span>
          </a>
          <a [routerLink]="['/r', repo.owner, repo.name, 'pulls']"
             routerLinkActive="e-nav-tab-active"
             class="e-nav-tab">
            <app-yoko-icon name="path"></app-yoko-icon>
            <span>Pull Requests</span>
          </a>
          <a [routerLink]="['/r', repo.owner, repo.name, 'compare']"
             routerLinkActive="e-nav-tab-active"
             class="e-nav-tab">
            <app-yoko-icon name="arrowLeft"></app-yoko-icon>
            <span>Compare Branches</span>
          </a>
          <a [routerLink]="['/r', repo.owner, repo.name, 'settings']"
             routerLinkActive="e-nav-tab-active"
             class="e-nav-tab">
            <app-yoko-icon name="setting"></app-yoko-icon>
            <span>Settings &amp; Governance</span>
          </a>
        </nav>

        <div [class]="flush() ? '' : 'px-3 py-4 sm:py-6'" data-testid="repo-content">
          <router-outlet></router-outlet>
        </div>
      } @else {
        <div class="px-3 py-2 bg-white border-b border-line-soft text-xs text-ink-3">
          Loading repository…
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

  /** Code tab stays active while browsing files/folders (`?path=&view=&ref=`) and on commit pages (GITS-34). */
  readonly codeTabActiveOptions: IsActiveMatchOptions = {
    paths: 'subset',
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
