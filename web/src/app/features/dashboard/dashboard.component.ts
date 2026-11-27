import { Component, OnInit, computed, inject, signal } from '@angular/core';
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
    <div class="w-full space-y-4">
      <!-- Top Bar: Title, Search, Filter & New Repository Button -->
      <div class="bg-white border border-slate-200 rounded-xl p-4 shadow-xs flex flex-col sm:flex-row sm:items-center justify-between gap-3">
        <div>
          <h1 class="text-lg font-semibold text-slate-900">Repositories</h1>
          <p class="text-xs text-slate-500">Instant client-side filtering • Backed by GCS packfiles &amp; Firestore atomic refs</p>
        </div>
        <div class="flex flex-wrap items-center gap-2">
          <label for="repo-filter-input" class="sr-only">Filter repositories</label>
          <input id="repo-filter-input"
                 type="search"
                 [ngModel]="searchQuery()"
                 (ngModelChange)="searchQuery.set($event)"
                 placeholder="Filter repositories..."
                 class="px-3 py-1.5 text-xs rounded-lg border border-slate-300 bg-white text-slate-900 focus:border-sky-500 focus-visible:outline-2 focus-visible:outline-offset-1 focus-visible:outline-sky-600 w-full sm:w-52 flex-1 sm:flex-none" />
          <div role="group" aria-label="Filter by visibility" class="inline-flex rounded-lg border border-slate-200 bg-slate-50 p-0.5 text-xs">
            <button type="button" (click)="visibilityFilter.set('')"
                    [attr.aria-pressed]="visibilityFilter() === ''"
                    [class]="visibilityFilter() === '' ? 'bg-white text-slate-900 shadow-2xs font-medium px-2.5 py-1 rounded-md min-h-6' : 'text-slate-600 hover:text-slate-900 px-2.5 py-1 rounded-md min-h-6'">
              All
            </button>
            <button type="button" (click)="visibilityFilter.set('private')"
                    [attr.aria-pressed]="visibilityFilter() === 'private'"
                    [class]="visibilityFilter() === 'private' ? 'bg-white text-slate-900 shadow-2xs font-medium px-2.5 py-1 rounded-md min-h-6' : 'text-slate-600 hover:text-slate-900 px-2.5 py-1 rounded-md min-h-6'">
              Private
            </button>
            <button type="button" (click)="visibilityFilter.set('internal')"
                    [attr.aria-pressed]="visibilityFilter() === 'internal'"
                    [class]="visibilityFilter() === 'internal' ? 'bg-white text-slate-900 shadow-2xs font-medium px-2.5 py-1 rounded-md min-h-6' : 'text-slate-600 hover:text-slate-900 px-2.5 py-1 rounded-md min-h-6'">
              Internal
            </button>
          </div>
          <a routerLink="/new"
             class="inline-flex items-center space-x-1.5 px-3 py-1.5 rounded-lg bg-emerald-600 hover:bg-emerald-500 text-white text-xs font-semibold shadow-xs transition cursor-pointer">
            <svg aria-hidden="true" class="w-3.5 h-3.5" fill="none" stroke="currentColor" viewBox="0 0 24 24">
              <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2.5" d="M12 4v16m8-8H4"></path>
            </svg>
            <span>New</span>
          </a>
        </div>
      </div>

      <!-- Repositories List View -->
      @if (loading()) {
        <div class="bg-white border border-slate-200 rounded-xl p-8 text-center text-sm text-slate-500">
          Loading repositories...
        </div>
      } @else if (filteredRepos().length === 0) {
        <div class="bg-white border border-slate-200 rounded-xl p-6 sm:p-10 text-center space-y-4 shadow-xs">
          <div class="w-12 h-12 mx-auto rounded-full bg-slate-100 flex items-center justify-center text-slate-500">
            <svg aria-hidden="true" class="w-6 h-6" fill="none" stroke="currentColor" viewBox="0 0 24 24">
              <path stroke-linecap="round" stroke-linejoin="round" stroke-width="1.5"
                    d="M3 7v10a2 2 0 002 2h14a2 2 0 002-2V9a2 2 0 00-2-2h-6l-2-2H5a2 2 0 00-2 2z"></path>
            </svg>
          </div>
          <div>
            <div class="text-slate-900 font-semibold text-base">No matching repositories found</div>
            <p class="text-xs text-slate-500 max-w-md mx-auto mt-1">
              Create a new repository to get started, or import existing repositories from Google Cloud Source Repositories.
            </p>
          </div>
          <div class="flex flex-col sm:flex-row items-stretch sm:items-center justify-center gap-2.5 pt-1 max-w-md mx-auto">
            <a routerLink="/new"
               class="inline-flex items-center justify-center space-x-1.5 px-4 py-2 rounded-lg bg-emerald-600 hover:bg-emerald-500 text-white text-xs font-semibold shadow-xs transition">
              <svg aria-hidden="true" class="w-3.5 h-3.5" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2.5" d="M12 4v16m8-8H4"></path>
              </svg>
              <span>New Repository</span>
            </a>
            <a routerLink="/csr/import"
               class="inline-flex items-center justify-center space-x-1.5 px-4 py-2 rounded-lg bg-amber-50 hover:bg-amber-100 text-amber-800 border border-amber-200 text-xs font-medium transition text-center">
              <span>Import from Cloud Source Repositories</span>
            </a>
          </div>
        </div>
      } @else {
        <div class="space-y-3">
          @for (repo of filteredRepos(); track repo.id) {
            <div class="bg-white border border-slate-200 hover:border-sky-300 rounded-xl p-4 transition shadow-xs">
              <div class="flex flex-col sm:flex-row sm:items-start justify-between gap-2 sm:gap-4">
                <div class="space-y-1 min-w-0">
                  <div class="flex items-center flex-wrap gap-2">
                    <a [routerLink]="['/r', repo.owner, repo.name]"
                       class="text-base font-semibold text-sky-600 hover:text-sky-700 hover:underline break-all">
                      {{ repo.owner }}/{{ repo.name }}
                    </a>
                    <span class="px-2 py-0.5 text-[11px] rounded-full border font-medium shrink-0"
                          [class]="repo.visibility === 'internal' ? 'bg-sky-50 text-sky-700 border-sky-200' : 'bg-slate-100 text-slate-700 border-slate-200'">
                      {{ repo.visibility }}
                    </span>
                    @if (repo.csrRepoName) {
                      <span class="px-2 py-0.5 text-[11px] rounded-full bg-amber-50 text-amber-800 border border-amber-200 font-medium truncate max-w-full">
                        CSR: {{ repo.csrProject }}/{{ repo.csrRepoName }}
                        @if (repo.csrWriteThroughMirror) { (Write-Through) }
                      </span>
                    }
                  </div>
                  @if (repo.description) {
                    <p class="text-sm text-slate-600 break-words">{{ repo.description }}</p>
                  }
                </div>
                <div class="text-left sm:text-right text-xs text-slate-500 shrink-0 flex sm:flex-col items-center sm:items-end gap-2 sm:gap-0.5">
                  <span class="code-font bg-slate-50 sm:bg-transparent px-1.5 sm:px-0 py-0.5 rounded border sm:border-0 border-slate-200">gen #{{ repo.generation }}</span>
                  <span>{{ repo.packs?.length ?? 0 }} pack(s)</span>
                </div>
              </div>
              <div class="mt-3 pt-3 border-t border-slate-100 flex flex-wrap items-center justify-between text-xs text-slate-500 gap-2">
                <div class="flex items-center space-x-2 sm:space-x-3">
                  <span>Default: <strong class="code-font text-slate-700">{{ shortBranch(repo.defaultBranch) }}</strong></span>
                  <span class="hidden xs:inline text-slate-300">•</span>
                  <span class="hidden xs:inline">Strategy: <strong class="text-slate-700">{{ repo.defaultMergeStrategy }}</strong></span>
                </div>
                <div class="flex items-center space-x-1 sm:space-x-3">
                  <a [routerLink]="['/r', repo.owner, repo.name, 'code']" class="px-2 py-1 rounded hover:bg-slate-100 text-slate-600 hover:text-sky-600 font-medium transition">Code</a>
                  <a [routerLink]="['/r', repo.owner, repo.name, 'pulls']" class="px-2 py-1 rounded hover:bg-slate-100 text-slate-600 hover:text-sky-600 font-medium transition">Pull Requests</a>
                  <a [routerLink]="['/r', repo.owner, repo.name, 'compare']" class="px-2 py-1 rounded hover:bg-slate-100 text-slate-600 hover:text-sky-600 font-medium transition">Compare</a>
                  <a [routerLink]="['/r', repo.owner, repo.name, 'settings']" class="px-2 py-1 rounded hover:bg-slate-100 text-slate-600 hover:text-sky-600 font-medium transition">Settings</a>
                </div>
              </div>
            </div>
          }
        </div>
      }
    </div>
  `
})
export class DashboardComponent implements OnInit {
  private readonly api = inject(ApiService);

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
}
