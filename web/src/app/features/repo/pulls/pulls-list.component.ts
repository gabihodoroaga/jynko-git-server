import { Component, OnInit, inject, signal } from '@angular/core';
import { CommonModule } from '@angular/common';
import { ActivatedRoute, RouterLink } from '@angular/router';
import { ApiService } from '../../../core/services/api.service';
import { PullRequest } from '../../../core/models/api.models';

@Component({
  selector: 'app-pulls-list',
  standalone: true,
  imports: [CommonModule, RouterLink],
  template: `
    <div class="space-y-4">
      <!-- Status Tabs & New PR Button -->
      <div class="bg-white border border-slate-200 rounded-xl p-3.5 sm:p-4 shadow-xs flex flex-col sm:flex-row sm:items-center justify-between gap-3">
        <div class="inline-flex rounded-lg border border-slate-200 bg-slate-50 p-0.5 text-xs overflow-x-auto">
          <button type="button" (click)="setStatus('open')"
                  [class]="statusFilter() === 'open' ? 'bg-white text-slate-900 shadow-2xs font-semibold px-3 py-1.5 rounded-md' : 'text-slate-600 hover:text-slate-900 px-3 py-1.5 rounded-md cursor-pointer'">
            Open
          </button>
          <button type="button" (click)="setStatus('merged')"
                  [class]="statusFilter() === 'merged' ? 'bg-white text-slate-900 shadow-2xs font-semibold px-3 py-1.5 rounded-md' : 'text-slate-600 hover:text-slate-900 px-3 py-1.5 rounded-md cursor-pointer'">
            Merged
          </button>
          <button type="button" (click)="setStatus('closed')"
                  [class]="statusFilter() === 'closed' ? 'bg-white text-slate-900 shadow-2xs font-semibold px-3 py-1.5 rounded-md' : 'text-slate-600 hover:text-slate-900 px-3 py-1.5 rounded-md cursor-pointer'">
            Closed
          </button>
          <button type="button" (click)="setStatus('all')"
                  [class]="statusFilter() === 'all' ? 'bg-white text-slate-900 shadow-2xs font-semibold px-3 py-1.5 rounded-md' : 'text-slate-600 hover:text-slate-900 px-3 py-1.5 rounded-md cursor-pointer'">
            All
          </button>
        </div>

        <a [routerLink]="['/r', owner(), repoName(), 'compare']"
           class="inline-flex items-center justify-center px-3.5 py-1.5 rounded-lg bg-sky-600 hover:bg-sky-500 text-white text-xs font-semibold transition">
          + New Pull Request
        </a>
      </div>

      @if (loading()) {
        <div class="bg-white border border-slate-200 rounded-xl p-8 text-center text-sm text-slate-500">
          Loading pull requests...
        </div>
      } @else if (pulls().length === 0) {
        <div class="bg-white border border-slate-200 rounded-xl p-8 sm:p-10 text-center space-y-2 shadow-xs">
          <div class="text-slate-800 font-medium text-sm">No {{ statusFilter() }} pull requests</div>
          <p class="text-xs text-slate-500">Compare two branches to open a new pull request.</p>
        </div>
      } @else {
        <div class="bg-white border border-slate-200 rounded-xl divide-y divide-slate-200 overflow-hidden shadow-xs">
          @for (pr of pulls(); track pr.number) {
            <div class="p-3.5 sm:p-4 hover:bg-slate-50 transition flex flex-col sm:flex-row sm:items-start justify-between gap-2 sm:gap-4">
              <div class="space-y-1 min-w-0">
                <div class="flex items-center flex-wrap gap-2">
                  <span class="px-2 py-0.5 text-[11px] rounded-full font-semibold border shrink-0"
                        [class]="pr.status === 'open' ? 'bg-emerald-50 text-emerald-700 border-emerald-200' : (pr.status === 'merged' ? 'bg-purple-50 text-purple-700 border-purple-200' : 'bg-slate-100 text-slate-600 border-slate-200')">
                    {{ pr.status | uppercase }}
                  </span>
                  <a [routerLink]="['/r', owner(), repoName(), 'pulls', pr.number]"
                     class="text-sm font-semibold text-slate-900 hover:text-sky-600 break-words">
                    #{{ pr.number }} {{ pr.title }}
                  </a>
                  @if (pr.hasConflicts && pr.status === 'open') {
                    <span class="px-2 py-0.5 text-[10px] rounded-full bg-rose-50 text-rose-700 border border-rose-200 font-medium shrink-0">
                      Merge Conflict
                    </span>
                  }
                </div>
                <div class="text-xs text-slate-500 flex items-center flex-wrap gap-1.5 sm:gap-2">
                  <span class="truncate max-w-[200px]">Opened by <strong class="text-slate-700">{{ pr.authorEmail }}</strong></span>
                  <span>•</span>
                  <span class="code-font text-slate-700">{{ shortRef(pr.sourceBranch) }} → {{ shortRef(pr.targetBranch) }}</span>
                </div>
              </div>
              <div class="text-left sm:text-right text-xs text-slate-500 shrink-0 flex sm:flex-col items-center sm:items-end gap-2 sm:gap-0.5 pt-1 sm:pt-0 border-t sm:border-t-0 border-slate-100">
                <span>{{ pr.approvalCount }} approval(s)</span>
                <span>{{ pr.updatedAt | date:'short' }}</span>
              </div>
            </div>
          }
        </div>
      }
    </div>
  `
})
export class PullsListComponent implements OnInit {
  private readonly route = inject(ActivatedRoute);
  private readonly api = inject(ApiService);

  readonly owner = signal<string>('');
  readonly repoName = signal<string>('');
  readonly statusFilter = signal<string>('open');
  readonly pulls = signal<PullRequest[]>([]);
  readonly loading = signal<boolean>(true);

  ngOnInit(): void {
    this.route.parent?.paramMap.subscribe((params) => {
      this.owner.set(params.get('owner') || '');
      this.repoName.set(params.get('repo') || '');
      this.loadPulls();
    });
  }

  setStatus(status: string): void {
    this.statusFilter.set(status);
    this.loadPulls();
  }

  loadPulls(): void {
    const owner = this.owner();
    const repo = this.repoName();
    if (!owner || !repo) {
      return;
    }
    this.loading.set(true);
    this.api.listPulls(owner, repo, this.statusFilter()).subscribe({
      next: (res) => {
        this.pulls.set(res.pullRequests || []);
        this.loading.set(false);
      },
      error: () => this.loading.set(false)
    });
  }

  shortRef(ref: string): string {
    return (ref || '').replace(/^refs\/heads\//, '');
  }
}
