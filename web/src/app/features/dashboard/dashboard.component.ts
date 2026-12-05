import { Component, ElementRef, HostListener, Injector, OnInit, ViewChild, afterNextRender, computed, inject, signal } from '@angular/core';
import { CommonModule } from '@angular/common';
import { FormsModule } from '@angular/forms';
import { RouterLink } from '@angular/router';
import { ApiService } from '../../core/services/api.service';
import { Repository } from '../../core/models/api.models';
import { YokoIconComponent } from '../../shared/ui/yoko-icon.component';
import { RepoBadgesComponent } from '../repo/repo-badges.component';
import { visibleRepoDescription } from '../../shared/utils/repo-header';

@Component({
  selector: 'app-dashboard',
  standalone: true,
  imports: [CommonModule, FormsModule, RouterLink, YokoIconComponent, RepoBadgesComponent],
  template: `
    <div class="w-full bg-white">
      <!-- GITS-15: toolbar holds only the search box, the visibility filter and the New menu -->
      <!-- GITS-17: same horizontal gutter as the top bar and repo rows, so their left edges line up -->
      <div class="flex flex-wrap items-center gap-2 px-3 py-2.5 border-b border-line-soft bg-white" data-testid="dashboard-toolbar">
        <label for="repo-filter-input" class="sr-only">Filter repositories</label>
        <div class="relative flex-1 min-w-0 sm:flex-none sm:w-64">
          <app-yoko-icon name="search" [size]="16" class="text-ink-2 pointer-events-none absolute left-2.5 top-1/2 -translate-y-1/2"></app-yoko-icon>
          <input id="repo-filter-input"
                 type="search"
                 [ngModel]="searchQuery()"
                 (ngModelChange)="searchQuery.set($event)"
                 placeholder="Filter repositories..."
                 class="e-input pl-8 pr-3 text-xs" />
        </div>
        <div role="group" aria-label="Filter by visibility" class="e-seg">
          @for (opt of visibilityOptions; track opt.value) {
            <button type="button" (click)="visibilityFilter.set(opt.value)"
                    [attr.aria-pressed]="visibilityFilter() === opt.value"
                    class="e-seg-btn"
                    [class.is-active]="visibilityFilter() === opt.value">
              {{ opt.label }}
            </button>
          }
        </div>

        <!-- New menu: create a repository or import a CSR mirror (moved here from the top bar in GITS-15) -->
        <div class="relative ml-auto" data-testid="new-repo-menu" (keydown)="onNewMenuKeydown($event)">
          <button #newMenuTrigger
                  type="button"
                  id="new-repo-menu-trigger"
                  aria-haspopup="menu"
                  aria-controls="new-repo-menu-list"
                  [attr.aria-expanded]="newMenuOpen()"
                  (click)="toggleNewMenu()"
                  data-testid="new-repo-button"
                  class="e-btn e-btn-primary text-xs">
            <app-yoko-icon name="plus" [size]="16"></app-yoko-icon>
            <span>New</span>
            <app-yoko-icon name="chevronDown" [size]="14" class="opacity-85 transition-transform" [class.rotate-180]="newMenuOpen()"></app-yoko-icon>
          </button>
          @if (newMenuOpen()) {
            <div id="new-repo-menu-list"
                 role="menu"
                 aria-labelledby="new-repo-menu-trigger"
                 class="absolute right-0 top-full mt-1.5 z-40 w-72 max-w-[calc(100vw-1.5rem)] rounded-lg border border-line bg-white p-1.5 text-left">
              <a routerLink="/new" role="menuitem" (click)="closeNewMenu()"
                 data-testid="new-repo-menu-create"
                 class="flex items-start gap-2.5 rounded-md px-3 py-2.5 hover:bg-surface-sub focus:bg-surface-sub outline-none transition">
                <app-yoko-icon name="plus" [size]="16" class="mt-0.5 text-accent-hover"></app-yoko-icon>
                <span class="min-w-0">
                  <span class="block text-sm font-semibold text-ink-1">New repository</span>
                  <span class="block text-xs text-ink-3">Create an empty repository</span>
                </span>
              </a>
              <a routerLink="/csr/import" role="menuitem" (click)="closeNewMenu()"
                 data-testid="new-repo-menu-csr"
                 class="flex items-start gap-2.5 rounded-md px-3 py-2.5 hover:bg-surface-sub focus:bg-surface-sub outline-none transition">
                <app-yoko-icon name="cloudAccept" [size]="16" class="mt-0.5 text-[#8C5A00]"></app-yoko-icon>
                <span class="min-w-0">
                  <span class="flex items-center gap-1.5 text-sm font-semibold text-ink-1">
                    CSR Migration Hub
                    <span class="e-pill e-pill-warn text-[11px]">Mirror</span>
                  </span>
                  <span class="block text-xs text-ink-3">Import or mirror from Cloud Source Repositories</span>
                </span>
              </a>
            </div>
          }
        </div>
      </div>

      <!-- GITS-15: repository list as edge-to-edge rows (no header), with all details and links per repo -->
      @if (loading()) {
        <div class="px-3 py-4 text-xs text-ink-3 border-b border-line-soft">Loading repositories…</div>
      } @else if (filteredRepos().length === 0) {
        <div class="px-3 py-4 text-xs text-ink-3 border-b border-line-soft" data-testid="dashboard-empty">
          No matching repositories found.
          <a routerLink="/new" class="text-accent-hover hover:underline font-medium">Create one</a>
          or
          <a routerLink="/csr/import" class="text-accent-hover hover:underline font-medium">import from Cloud Source Repositories</a>.
        </div>
      } @else {
        <!-- GITS-17: full-width rows with visible dividers, two lines per repo and real buttons -->
        <ul class="w-full divide-y divide-line-soft border-b border-line-soft" data-testid="repo-list">
          @for (repo of filteredRepos(); track repo.id) {
            <li class="w-full flex flex-col md:flex-row md:items-center gap-x-4 gap-y-2 px-3 py-3 text-xs hover:bg-surface-sub transition" data-testid="repo-row">
              <div class="flex-1 min-w-0 space-y-1.5">
                <!-- Line 1: name + the same visibility / "CSR mirror" pills as the repo page top bar (GITS-33) -->
                <div class="flex items-center flex-wrap gap-x-2 gap-y-1 min-w-0" data-testid="repo-line-1">
                  <a [routerLink]="['/r', repo.owner, repo.name]"
                     class="text-sm font-semibold tracking-[-0.025em] text-accent-hover hover:underline break-all">
                    {{ repo.owner }}/{{ repo.name }}
                  </a>
                  <app-repo-badges [repository]="repo" variant="list"></app-repo-badges>
                </div>

                <!-- Description: always on its own line (GITS-33); the auto-generated CSR import text is
                     left out like on the repo page, its details are in the "CSR mirror" tooltip -->
                @if (visibleRepoDescription(repo); as description) {
                  <p class="m-0 text-ink-2 break-words" data-testid="repo-description">{{ description }}</p>
                }

                <!-- Details: always on their own line (GITS-33) -->
                <div class="flex items-center flex-wrap gap-x-3.5 gap-y-0.5 text-ink-3" data-testid="repo-details">
                  <span>Default: <strong class="font-mono font-semibold text-ink-1">{{ shortBranch(repo.defaultBranch) }}</strong></span>
                  <span>Strategy: <strong class="font-mono font-semibold text-ink-1">{{ repo.defaultMergeStrategy }}</strong></span>
                  <span class="font-mono">gen #{{ repo.generation }}</span>
                  <span class="font-mono">{{ repo.packs?.length ?? 0 }} pack(s)</span>
                </div>
              </div>

              <!-- Action buttons -->
              <div class="flex items-center flex-wrap gap-1.5 shrink-0" data-testid="repo-links">
                <a [routerLink]="['/r', repo.owner, repo.name, 'code']" class="e-btn-row">Code</a>
                <a [routerLink]="['/r', repo.owner, repo.name, 'pulls']" class="e-btn-row">Pull Requests</a>
                <a [routerLink]="['/r', repo.owner, repo.name, 'compare']" class="e-btn-row">Compare</a>
                <a [routerLink]="['/r', repo.owner, repo.name, 'settings']" class="e-btn-row">Settings</a>
              </div>
            </li>
          }
        </ul>
      }
    </div>
  `
})
export class DashboardComponent implements OnInit {
  private readonly api = inject(ApiService);
  private readonly injector = inject(Injector);

  readonly visibilityOptions: ReadonlyArray<{ value: string; label: string }> = [
    { value: '', label: 'All' },
    { value: 'private', label: 'Private' },
    { value: 'internal', label: 'Internal' }
  ];

  /** "New" dropdown (create / CSR Migration Hub), moved from the top bar in GITS-15. */
  readonly newMenuOpen = signal<boolean>(false);
  @ViewChild('newMenuTrigger') private newMenuTriggerRef?: ElementRef<HTMLButtonElement>;

  readonly visibleRepoDescription = visibleRepoDescription;

  readonly repos = signal<Repository[]>([]);
  readonly loading = signal<boolean>(true);
  readonly searchQuery = signal<string>('');
  readonly visibilityFilter = signal<string>('');

  readonly filteredRepos = computed(() => {
    const q = this.searchQuery().trim().toLowerCase();
    const vis = this.visibilityFilter();
    return this.repos().filter((r) => {
      if (vis && r.visibility !== vis) {
        return false;
      }
      if (!q) {
        return true;
      }
      return (
        r.name.toLowerCase().includes(q) ||
        r.owner.toLowerCase().includes(q) ||
        (r.description || '').toLowerCase().includes(q)
      );
    });
  });

  ngOnInit(): void {
    this.loadRepos();
  }

  loadRepos(): void {
    this.loading.set(true);
    this.api.listRepos().subscribe({
      next: (res) => {
        this.repos.set(res.repositories || []);
        this.loading.set(false);
      },
      error: () => this.loading.set(false)
    });
  }

  shortBranch(ref: string): string {
    return (ref || 'refs/heads/main').replace(/^refs\/heads\//, '');
  }

  toggleNewMenu(): void {
    const open = !this.newMenuOpen();
    this.newMenuOpen.set(open);
    if (open) {
      // Focus the first item once the menu has rendered.
      afterNextRender(() => this.newMenuItems()[0]?.focus(), { injector: this.injector });
    }
  }

  closeNewMenu(restoreFocus = false): void {
    if (!this.newMenuOpen()) {
      return;
    }
    this.newMenuOpen.set(false);
    if (restoreFocus) {
      this.newMenuTriggerRef?.nativeElement.focus();
    }
  }

  private newMenuItems(): HTMLElement[] {
    const list = typeof document !== 'undefined' ? document.getElementById('new-repo-menu-list') : null;
    return Array.from(list?.querySelectorAll<HTMLElement>('[role="menuitem"]') ?? []);
  }

  /** Arrow keys / Home / End move between the menu items (Escape: see onDocumentEscape). */
  onNewMenuKeydown(event: KeyboardEvent): void {
    if (!this.newMenuOpen()) {
      return;
    }
    const items = this.newMenuItems();
    if (!items.length || !['ArrowDown', 'ArrowUp', 'Home', 'End'].includes(event.key)) {
      return;
    }
    event.preventDefault();
    const idx = items.indexOf(document.activeElement as HTMLElement);
    const next =
      event.key === 'Home' ? 0
        : event.key === 'End' ? items.length - 1
          : event.key === 'ArrowDown' ? (idx + 1) % items.length
            : (idx - 1 + items.length) % items.length;
    items[next].focus();
  }

  @HostListener('document:keydown.escape')
  onDocumentEscape(): void {
    if (this.newMenuOpen()) {
      this.closeNewMenu(true);
    }
  }

  /** Closes the New menu on outside pointer/focus. */
  @HostListener('document:pointerdown', ['$event'])
  @HostListener('document:focusin', ['$event'])
  onDocumentInteraction(event: Event): void {
    const target = event.target as Node | null;
    if (!this.newMenuOpen() || !target) {
      return;
    }
    const root = this.newMenuTriggerRef?.nativeElement.parentElement;
    if (!root?.contains(target)) {
      this.closeNewMenu();
    }
  }
}
