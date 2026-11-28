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
    <div class="w-full bg-background">
      <!-- GITS-15: toolbar holds only the search box, the visibility filter and the New menu -->
      <!-- GITS-17: same horizontal gutter as the top bar and repo rows, so their left edges line up -->
      <div class="flex flex-wrap items-center gap-2 px-3 sm:px-6 lg:px-8 py-2 border-b border-border bg-card" data-testid="dashboard-toolbar">
        <label for="repo-filter-input" class="sr-only">Filter repositories</label>
        <input id="repo-filter-input"
               type="search"
               [ngModel]="searchQuery()"
               (ngModelChange)="searchQuery.set($event)"
               placeholder="Filter repositories..."
               class="ot-input text-xs py-1.5 px-3 flex-1 min-w-0 sm:flex-none sm:w-64" />
        <div role="group" aria-label="Filter by visibility" class="ot-tablist text-xs">
          @for (opt of visibilityOptions; track opt.value) {
            <button type="button" (click)="visibilityFilter.set(opt.value)"
                    [attr.aria-pressed]="visibilityFilter() === opt.value"
                    class="ot-tab">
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
                  class="ot-btn small">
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
                 class="absolute right-0 top-full mt-1.5 z-40 w-72 max-w-[calc(100vw-1.5rem)] rounded border border-border bg-card p-1 shadow-md text-left">
              <a routerLink="/new" role="menuitem" (click)="closeNewMenu()"
                 data-testid="new-repo-menu-create"
                 class="flex items-start gap-2.5 rounded px-3 py-2.5 hover:bg-accent focus:bg-accent outline-none transition">
                <span aria-hidden="true" class="mt-0.5 text-foreground">＋</span>
                <span class="min-w-0">
                  <span class="block text-sm font-semibold text-foreground">New repository</span>
                  <span class="block text-xs text-muted-foreground">Create an empty repository</span>
                </span>
              </a>
              <a routerLink="/csr/import" role="menuitem" (click)="closeNewMenu()"
                 data-testid="new-repo-menu-csr"
                 class="flex items-start gap-2.5 rounded px-3 py-2.5 hover:bg-accent focus:bg-accent outline-none transition">
                <span aria-hidden="true" class="mt-0.5 text-warning">⇄</span>
                <span class="min-w-0">
                  <span class="flex items-center gap-1.5 text-sm font-semibold text-foreground">
                    CSR Migration Hub
                    <span class="badge" data-variant="warning">Mirror</span>
                  </span>
                  <span class="block text-xs text-muted-foreground">Import or mirror from Cloud Source Repositories</span>
                </span>
              </a>
            </div>
          }
        </div>
      </div>

      <!-- GITS-15: repository list as edge-to-edge rows (no header), with all details and links per repo -->
      @if (loading()) {
        <div class="px-3 sm:px-6 lg:px-8 py-3 text-xs text-muted-foreground border-b border-border">Loading repositories...</div>
      } @else if (filteredRepos().length === 0) {
        <div class="px-3 sm:px-6 lg:px-8 py-3 text-xs text-muted-foreground border-b border-border" data-testid="dashboard-empty">
          No matching repositories found.
          <a routerLink="/new" class="text-foreground underline underline-offset-2 font-medium">Create one</a>
          or
          <a routerLink="/csr/import" class="text-foreground underline underline-offset-2 font-medium">import from Cloud Source Repositories</a>.
        </div>
      } @else {
        <!-- GITS-17: full-width rows with visible dividers, two lines per repo and real buttons -->
        <ul class="w-full divide-y divide-border border-b border-border" data-testid="repo-list">
          @for (repo of filteredRepos(); track repo.id) {
            <li class="w-full flex flex-col md:flex-row md:items-center gap-x-4 gap-y-2 px-3 sm:px-6 lg:px-8 py-3 text-xs hover:bg-faint transition" data-testid="repo-row">
              <div class="flex-1 min-w-0 space-y-1.5">
                <!-- Line 1: name, badges and description -->
                <div class="flex items-center flex-wrap gap-x-2 gap-y-1 min-w-0" data-testid="repo-line-1">
                  <a [routerLink]="['/r', repo.owner, repo.name]"
                     class="text-sm font-semibold text-foreground hover:underline break-all">
                    {{ repo.owner }}/{{ repo.name }}
                  </a>
                  <span class="badge shrink-0"
                        [attr.data-variant]="repo.visibility === 'internal' ? 'secondary' : null"
                        [class.outline]="repo.visibility !== 'internal'">
                    {{ repo.visibility }}
                  </span>
                  @if (repo.csrRepoName) {
                    <span class="badge truncate max-w-full" data-variant="warning">
                      CSR: {{ repo.csrProject }}/{{ repo.csrRepoName }}
                      @if (repo.csrWriteThroughMirror) { (Write-Through) }
                    </span>
                  }
                  @if (repo.description) {
                    <span class="text-muted-foreground break-words min-w-0">{{ repo.description }}</span>
                  }
                </div>

                <!-- Line 2: details -->
                <div class="flex items-center flex-wrap gap-x-3 gap-y-0.5 text-muted-foreground" data-testid="repo-details">
                  <span>Default: <strong class="code-font text-foreground">{{ shortBranch(repo.defaultBranch) }}</strong></span>
                  <span>Strategy: <strong class="text-foreground">{{ repo.defaultMergeStrategy }}</strong></span>
                  <span class="code-font">gen #{{ repo.generation }}</span>
                  <span>{{ repo.packs?.length ?? 0 }} pack(s)</span>
                </div>
              </div>

              <!-- Action buttons -->
              <div class="flex items-center flex-wrap gap-1.5 shrink-0" data-testid="repo-links">
                <a [routerLink]="['/r', repo.owner, repo.name, 'code']" class="ot-btn outline xs">Code</a>
                <a [routerLink]="['/r', repo.owner, repo.name, 'pulls']" class="ot-btn outline xs">Pull Requests</a>
                <a [routerLink]="['/r', repo.owner, repo.name, 'compare']" class="ot-btn outline xs">Compare</a>
                <a [routerLink]="['/r', repo.owner, repo.name, 'settings']" class="ot-btn outline xs">Settings</a>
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
