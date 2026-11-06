import { Component, OnInit, computed, inject, signal } from '@angular/core';
import { CommonModule } from '@angular/common';
import { FormsModule } from '@angular/forms';
import { Router, RouterLink } from '@angular/router';
import { ApiService } from '../../core/services/api.service';
import { Repository } from '../../core/models/api.models';

@Component({
  selector: 'app-dashboard',
  standalone: true,
  imports: [CommonModule, FormsModule, RouterLink],
  template: `
    <div class="grid grid-cols-1 lg:grid-cols-3 gap-6">
      <!-- Left 2 Columns: Repository Search, Filter & List -->
      <div class="lg:col-span-2 space-y-4">
        <div class="bg-white border border-slate-200 rounded-xl p-4 shadow-xs flex flex-col sm:flex-row sm:items-center justify-between gap-3">
          <div>
            <h1 class="text-lg font-semibold text-slate-900">Repositories</h1>
            <p class="text-xs text-slate-500">Instant client-side filtering • Backed by GCS packfiles &amp; Firestore atomic refs</p>
          </div>
          <div class="flex flex-wrap items-center gap-2">
            <input type="search"
                   [ngModel]="searchQuery()"
                   (ngModelChange)="searchQuery.set($event)"
                   placeholder="Filter repositories..."
                   class="px-3 py-1.5 text-xs rounded-lg border border-slate-300 bg-white text-slate-900 focus:outline-none focus:border-sky-500 w-48" />
            <div class="inline-flex rounded-lg border border-slate-200 bg-slate-50 p-0.5 text-xs">
              <button type="button" (click)="visibilityFilter.set('')"
                      [class]="visibilityFilter() === '' ? 'bg-white text-slate-900 shadow-2xs font-medium px-2.5 py-1 rounded-md' : 'text-slate-600 hover:text-slate-900 px-2.5 py-1 rounded-md'">
                All
              </button>
              <button type="button" (click)="visibilityFilter.set('private')"
                      [class]="visibilityFilter() === 'private' ? 'bg-white text-slate-900 shadow-2xs font-medium px-2.5 py-1 rounded-md' : 'text-slate-600 hover:text-slate-900 px-2.5 py-1 rounded-md'">
                Private
              </button>
              <button type="button" (click)="visibilityFilter.set('internal')"
                      [class]="visibilityFilter() === 'internal' ? 'bg-white text-slate-900 shadow-2xs font-medium px-2.5 py-1 rounded-md' : 'text-slate-600 hover:text-slate-900 px-2.5 py-1 rounded-md'">
                Internal
              </button>
            </div>
          </div>
        </div>

        @if (loading()) {
          <div class="bg-white border border-slate-200 rounded-xl p-8 text-center text-sm text-slate-500">
            Loading repositories...
          </div>
        } @else if (filteredRepos().length === 0) {
          <div class="bg-white border border-slate-200 rounded-xl p-10 text-center space-y-3 shadow-xs">
            <div class="text-slate-800 font-medium text-base">No matching repositories found</div>
            <p class="text-xs text-slate-500 max-w-md mx-auto">
              Create a new repository using the panel on the right, or import existing repositories from Google Cloud Source Repositories.
            </p>
            <div class="pt-1">
              <a routerLink="/csr/import"
                 class="inline-flex items-center space-x-1.5 px-3.5 py-2 rounded-lg bg-amber-50 hover:bg-amber-100 text-amber-800 border border-amber-200 text-xs font-medium transition">
                <span>Import from Cloud Source Repositories</span>
              </a>
            </div>
          </div>
        } @else {
          <div class="space-y-3">
            @for (repo of filteredRepos(); track repo.id) {
              <div class="bg-white border border-slate-200 hover:border-sky-300 rounded-xl p-4 transition shadow-xs">
                <div class="flex items-start justify-between gap-4">
                  <div class="space-y-1">
                    <div class="flex items-center flex-wrap gap-2">
                      <a [routerLink]="['/r', repo.owner, repo.name]"
                         class="text-base font-semibold text-sky-600 hover:text-sky-700 hover:underline">
                        {{ repo.owner }}/{{ repo.name }}
                      </a>
                      <span class="px-2 py-0.5 text-[11px] rounded-full border font-medium"
                            [class]="repo.visibility === 'internal' ? 'bg-sky-50 text-sky-700 border-sky-200' : 'bg-slate-100 text-slate-700 border-slate-200'">
                        {{ repo.visibility }}
                      </span>
                      @if (repo.csrRepoName) {
                        <span class="px-2 py-0.5 text-[11px] rounded-full bg-amber-50 text-amber-800 border border-amber-200 font-medium">
                          CSR: {{ repo.csrProject }}/{{ repo.csrRepoName }}
                          @if (repo.csrWriteThroughMirror) { (Write-Through) }
                        </span>
                      }
                    </div>
                    @if (repo.description) {
                      <p class="text-sm text-slate-600">{{ repo.description }}</p>
                    }
                  </div>
                  <div class="text-right text-xs text-slate-500 shrink-0">
                    <div class="code-font">gen #{{ repo.generation }}</div>
                    <div class="mt-0.5">{{ repo.packs.length || 0 }} pack(s)</div>
                  </div>
                </div>
                <div class="mt-3 pt-3 border-t border-slate-100 flex flex-wrap items-center justify-between text-xs text-slate-500 gap-2">
                  <div class="flex items-center space-x-3">
                    <span>Default: <strong class="code-font text-slate-700">{{ shortBranch(repo.defaultBranch) }}</strong></span>
                    <span>Strategy: <strong class="text-slate-700">{{ repo.defaultMergeStrategy }}</strong></span>
                  </div>
                  <div class="flex items-center space-x-3">
                    <a [routerLink]="['/r', repo.owner, repo.name, 'pulls']" class="text-slate-600 hover:text-sky-600 font-medium">Pull Requests</a>
                    <a [routerLink]="['/r', repo.owner, repo.name, 'compare']" class="text-slate-600 hover:text-sky-600 font-medium">Compare</a>
                    <a [routerLink]="['/r', repo.owner, repo.name, 'settings']" class="text-slate-600 hover:text-sky-600 font-medium">Settings</a>
                  </div>
                </div>
              </div>
            }
          </div>
        }
      </div>

      <!-- Right Column: Create Repository Card -->
      <div class="space-y-6">
        <div class="bg-white border border-slate-200 rounded-xl p-5 shadow-xs">
          <h2 class="text-base font-semibold text-slate-900 mb-1">Create Repository</h2>
          <p class="text-xs text-slate-500 mb-4">Initialize a new bare Git repository backed by local or GCS storage.</p>

          @if (createError()) {
            <div class="mb-3 p-2.5 rounded-lg bg-rose-50 border border-rose-200 text-xs text-rose-700">
              {{ createError() }}
            </div>
          }

          <form (ngSubmit)="onCreateRepo()" class="space-y-3.5 text-sm">
            <div>
              <label class="block text-xs font-medium text-slate-700 mb-1">Owner / Namespace</label>
              <input type="text" name="owner" [(ngModel)]="newOwner" required
                     class="w-full px-3 py-2 rounded-lg bg-white border border-slate-300 text-slate-900 text-sm focus:outline-none focus:border-sky-500" />
            </div>
            <div>
              <label class="block text-xs font-medium text-slate-700 mb-1">Repository Name</label>
              <input type="text" name="name" [(ngModel)]="newName" required placeholder="my-service"
                     class="w-full px-3 py-2 rounded-lg bg-white border border-slate-300 text-slate-900 text-sm focus:outline-none focus:border-sky-500" />
            </div>
            <div>
              <label class="block text-xs font-medium text-slate-700 mb-1">Description</label>
              <input type="text" name="description" [(ngModel)]="newDescription" placeholder="Core backend service"
                     class="w-full px-3 py-2 rounded-lg bg-white border border-slate-300 text-slate-900 text-sm focus:outline-none focus:border-sky-500" />
            </div>
            <div>
              <label class="block text-xs font-medium text-slate-700 mb-1">Visibility</label>
              <select name="visibility" [(ngModel)]="newVisibility"
                      class="w-full px-3 py-2 rounded-lg bg-white border border-slate-300 text-slate-900 text-sm focus:outline-none focus:border-sky-500">
                <option value="private">Private (Owner &amp; Collaborators only)</option>
                <option value="internal">Internal (All IAP-authenticated users can read)</option>
              </select>
            </div>
            <button type="submit" [disabled]="creating()"
                    class="w-full py-2 px-4 rounded-lg bg-sky-600 hover:bg-sky-500 disabled:opacity-50 text-white font-medium text-sm transition shadow-xs cursor-pointer">
              {{ creating() ? 'Creating...' : 'Create Repository' }}
            </button>
          </form>
        </div>
      </div>
    </div>
  `
})
export class DashboardComponent implements OnInit {
  private readonly api = inject(ApiService);
  private readonly router = inject(Router);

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

  newOwner = 'dev';
  newName = '';
  newDescription = '';
  newVisibility = 'private';
  readonly creating = signal<boolean>(false);
  readonly createError = signal<string>('');

  ngOnInit(): void {
    this.api.getMe().subscribe({
      next: (me) => {
        if (me.defaultOwner) {
          this.newOwner = me.defaultOwner;
        }
      }
    });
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

  onCreateRepo(): void {
    if (!this.newOwner.trim() || !this.newName.trim()) {
      return;
    }
    this.creating.set(true);
    this.createError.set('');
    this.api
      .createRepo({
        owner: this.newOwner.trim(),
        name: this.newName.trim(),
        description: this.newDescription.trim(),
        visibility: this.newVisibility
      })
      .subscribe({
        next: (created) => {
          this.creating.set(false);
          this.router.navigate(['/r', created.owner, created.name]);
        },
        error: (err) => {
          this.creating.set(false);
          this.createError.set(err?.error?.error || 'Failed to create repository');
        }
      });
  }

  shortBranch(ref: string): string {
    return (ref || 'refs/heads/main').replace(/^refs\/heads\//, '');
  }
}
