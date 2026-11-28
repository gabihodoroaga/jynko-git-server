import { Component, ElementRef, HostListener, Injector, OnInit, ViewChild, afterNextRender, computed, inject, signal } from '@angular/core';
import { CommonModule } from '@angular/common';
import { FormsModule } from '@angular/forms';
import { RouterLink } from '@angular/router';
import { ApiService } from '../../core/services/api.service';
import { Repository } from '../../core/models/api.models';

@Component({
  selector: 'app-dashboard',
  standalone: true,
  imports: [CommonModule, FormsModule, RouterLink],
  template: `
    <div class="w-full bg-white">
      <!-- GITS-15: toolbar holds only the search box, the visibility filter and the New menu -->
      <!-- GITS-17: same horizontal gutter as the top bar and repo rows, so their left edges line up -->
      <div class="flex flex-wrap items-center gap-2 px-3 sm:px-6 lg:px-8 py-2 border-b border-slate-200" data-testid="dashboard-toolbar">
        <label for="repo-filter-input" class="sr-only">Filter repositories</label>
        <input id="repo-filter-input"
               type="search"
               [ngModel]="searchQuery()"
               (ngModelChange)="searchQuery.set($event)"
               placeholder="Filter repositories..."
               class="px-3 py-1.5 text-xs rounded-lg border border-slate-300 bg-white text-slate-900 focus:border-sky-500 focus-visible:outline-2 focus-visible:outline-offset-1 focus-visible:outline-sky-600 flex-1 min-w-0 sm:flex-none sm:w-64" />
        <div role="group" aria-label="Filter by visibility" class="inline-flex rounded-lg border border-slate-200 bg-slate-50 p-0.5 text-xs">
          @for (opt of visibilityOptions; track opt.value) {
            <button type="button" (click)="visibilityFilter.set(opt.value)"
                    [attr.aria-pressed]="visibilityFilter() === opt.value"
                    [class]="visibilityFilter() === opt.value ? 'bg-white text-slate-900 shadow-2xs font-medium px-2.5 py-1 rounded-md min-h-6' : 'text-slate-600 hover:text-slate-900 px-2.5 py-1 rounded-md min-h-6'">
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
                  class="inline-flex items-center space-x-1.5 min-h-8 px-3 py-1.5 rounded-lg bg-emerald-600 hover:bg-emerald-500 text-white text-xs font-semibold shadow-xs transition cursor-pointer">
            <svg aria-hidden="true" class="w-3.5 h-3.5" fill="none" stroke="currentColor" viewBox="0 0 24 24">
              <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2.5" d="M12 4v16m8-8H4"></path>
            </svg>
            <span>New</span>
            <svg aria-hidden="true" class="w-3 h-3 opacity-80 transition-transform" [class.rotate-180]="newMenuOpen()" fill="none" stroke="currentColor" viewBox="0 0 24 24">
              <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2.5" d="M19 9l-7 7-7-7"></path>
            </svg>
          </button>
          @if (newMenuOpen()) {
            <div id="new-repo-menu-list"
                 role="menu"
                 aria-labelledby="new-repo-menu-trigger"
                 class="absolute right-0 top-full mt-1.5 z-40 w-72 max-w-[calc(100vw-1.5rem)] rounded-xl border border-slate-200 bg-white p-1.5 shadow-lg text-left">
              <a routerLink="/new" role="menuitem" (click)="closeNewMenu()"
                 data-testid="new-repo-menu-create"
                 class="flex items-start gap-2.5 rounded-lg px-3 py-2.5 hover:bg-slate-50 focus:bg-slate-50 outline-none transition">
                <span aria-hidden="true" class="mt-0.5 text-emerald-600">＋</span>
                <span class="min-w-0">
                  <span class="block text-sm font-semibold text-slate-900">New repository</span>
                  <span class="block text-xs text-slate-500">Create an empty repository</span>
                </span>
              </a>
              <a routerLink="/csr/import" role="menuitem" (click)="closeNewMenu()"
                 data-testid="new-repo-menu-csr"
                 class="flex items-start gap-2.5 rounded-lg px-3 py-2.5 hover:bg-slate-50 focus:bg-slate-50 outline-none transition">
                <span aria-hidden="true" class="mt-0.5 text-amber-600">⇄</span>
                <span class="min-w-0">
                  <span class="flex items-center gap-1.5 text-sm font-semibold text-slate-900">
                    CSR Migration Hub
                    <span class="px-1.5 py-0.5 text-[10px] rounded-full bg-amber-50 text-amber-700 border border-amber-200 font-medium">Mirror</span>
                  </span>
                  <span class="block text-xs text-slate-500">Import or mirror from Cloud Source Repositories</span>
                </span>
              </a>
            </div>
          }
        </div>
      </div>

      <!-- GITS-15: repository list as edge-to-edge rows (no header), with all details and links per repo -->
      @if (loading()) {
        <div class="px-3 sm:px-6 lg:px-8 py-3 text-xs text-slate-500 border-b border-slate-200">Loading repositories...</div>
      } @else if (filteredRepos().length === 0) {
        <div class="px-3 sm:px-6 lg:px-8 py-3 text-xs text-slate-500 border-b border-slate-200" data-testid="dashboard-empty">
          No matching repositories found.
          <a routerLink="/new" class="text-sky-600 hover:underline font-medium">Create one</a>
          or
          <a routerLink="/csr/import" class="text-sky-600 hover:underline font-medium">import from Cloud Source Repositories</a>.
        </div>
      } @else {
        <!-- GITS-17: full-width rows with visible dividers, two lines per repo and real buttons -->
        <ul class="w-full divide-y divide-slate-200 border-b border-slate-200" data-testid="repo-list">
          @for (repo of filteredRepos(); track repo.id) {
            <li class="w-full flex flex-col md:flex-row md:items-center gap-x-4 gap-y-2 px-3 sm:px-6 lg:px-8 py-3 text-xs hover:bg-sky-50/50 transition" data-testid="repo-row">
              <div class="flex-1 min-w-0 space-y-1.5">
                <!-- Line 1: name, badges and description -->
                <div class="flex items-center flex-wrap gap-x-2 gap-y-1 min-w-0" data-testid="repo-line-1">
                  <a [routerLink]="['/r', repo.owner, repo.name]"
                     class="text-sm font-semibold text-sky-600 hover:text-sky-700 hover:underline break-all">
                    {{ repo.owner }}/{{ repo.name }}
                  </a>
                  <span class="px-1.5 py-0.5 text-[10px] rounded-full border font-medium shrink-0"
                        [class]="repo.visibility === 'internal' ? 'bg-sky-50 text-sky-700 border-sky-200' : 'bg-slate-100 text-slate-700 border-slate-200'">
                    {{ repo.visibility }}
                  </span>
                  @if (repo.csrRepoName) {
                    <span class="px-1.5 py-0.5 text-[10px] rounded-full bg-amber-50 text-amber-800 border border-amber-200 font-medium truncate max-w-full">
                      CSR: {{ repo.csrProject }}/{{ repo.csrRepoName }}
                      @if (repo.csrWriteThroughMirror) { (Write-Through) }
                    </span>
                  }
                  @if (repo.description) {
                    <span class="text-slate-600 break-words min-w-0">{{ repo.description }}</span>
                  }
                </div>

                <!-- Line 2: details -->
                <div class="flex items-center flex-wrap gap-x-3 gap-y-0.5 text-slate-500" data-testid="repo-details">
                  <span>Default: <strong class="code-font text-slate-700">{{ shortBranch(repo.defaultBranch) }}</strong></span>
                  <span>Strategy: <strong class="text-slate-700">{{ repo.defaultMergeStrategy }}</strong></span>
                  <span class="code-font">gen #{{ repo.generation }}</span>
                  <span>{{ repo.packs?.length ?? 0 }} pack(s)</span>
                </div>
              </div>

              <!-- Action buttons -->
              <div class="flex items-center flex-wrap gap-1.5 shrink-0" data-testid="repo-links">
                <a [routerLink]="['/r', repo.owner, repo.name, 'code']" class="inline-flex items-center px-2.5 py-1 rounded-md border border-slate-300 bg-white hover:bg-slate-50 hover:border-slate-400 text-slate-700 font-medium shadow-2xs transition">Code</a>
                <a [routerLink]="['/r', repo.owner, repo.name, 'pulls']" class="inline-flex items-center px-2.5 py-1 rounded-md border border-slate-300 bg-white hover:bg-slate-50 hover:border-slate-400 text-slate-700 font-medium shadow-2xs transition">Pull Requests</a>
                <a [routerLink]="['/r', repo.owner, repo.name, 'compare']" class="inline-flex items-center px-2.5 py-1 rounded-md border border-slate-300 bg-white hover:bg-slate-50 hover:border-slate-400 text-slate-700 font-medium shadow-2xs transition">Compare</a>
                <a [routerLink]="['/r', repo.owner, repo.name, 'settings']" class="inline-flex items-center px-2.5 py-1 rounded-md border border-slate-300 bg-white hover:bg-slate-50 hover:border-slate-400 text-slate-700 font-medium shadow-2xs transition">Settings</a>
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
