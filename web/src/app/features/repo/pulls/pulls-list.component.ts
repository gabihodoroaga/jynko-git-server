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
    <div>
      <!-- Status Tabs & New PR Button -->
      <div class="bg-card border-b border-border px-3 sm:px-6 lg:px-8 py-1.5 flex flex-col sm:flex-row sm:items-center justify-between gap-2">
        <div class="ot-tablist text-xs overflow-x-auto">
          <button type="button" (click)="setStatus('open')"
                  [class.is-active]="statusFilter() === 'open'"
                  class="ot-tab">
            Open
          </button>
          <button type="button" (click)="setStatus('merged')"
                  [class.is-active]="statusFilter() === 'merged'"
                  class="ot-tab">
            Merged
          </button>
          <button type="button" (click)="setStatus('closed')"
                  [class.is-active]="statusFilter() === 'closed'"
                  class="ot-tab">
            Closed
          </button>
          <button type="button" (click)="setStatus('all')"
                  [class.is-active]="statusFilter() === 'all'"
                  class="ot-tab">
            All
          </button>
        </div>

        <a [routerLink]="['/r', owner(), repoName(), 'compare']"
           class="ot-btn small">
          + New Pull Request
        </a>
      </div>

      @if (loading()) {
        <div class="bg-card border-b border-border px-3 sm:px-6 lg:px-8 py-2 text-xs text-muted-foreground">
          Loading pull requests...
        </div>
      } @else if (pulls().length === 0) {
        <div class="bg-card border-b border-border px-3 sm:px-6 lg:px-8 py-2 space-y-0.5">
          <div class="text-foreground font-medium text-sm">No {{ statusFilter() }} pull requests</div>
          <p class="text-xs text-muted-foreground">Compare two branches to open a new pull request.</p>
        </div>
      } @else {
        <div class="bg-card border-b border-border divide-y divide-border">
          @for (pr of pulls(); track pr.number) {
            <div class="px-3 sm:px-6 lg:px-8 py-2 hover:bg-faint transition flex flex-col sm:flex-row sm:items-start justify-between gap-1 sm:gap-4">
              <div class="space-y-0.5 min-w-0">
                <div class="flex items-center flex-wrap gap-2">
                  <span class="badge shrink-0"
                        [attr.data-variant]="pr.status === 'open' ? 'success' : (pr.status === 'merged' ? 'secondary' : null)"
                        [class.outline]="pr.status !== 'open' && pr.status !== 'merged'">
                    {{ pr.status | uppercase }}
                  </span>
                  <a [routerLink]="['/r', owner(), repoName(), 'pulls', pr.number]"
                     class="text-sm font-semibold text-foreground hover:underline break-words">
                    #{{ pr.number }} {{ pr.title }}
                  </a>
                  @if (pr.hasConflicts && pr.status === 'open') {
                    <span class="badge shrink-0" data-variant="danger">
                      Merge Conflict
                    </span>
                  }
                </div>
                <div class="text-xs text-muted-foreground flex items-center flex-wrap gap-1.5 sm:gap-2">
                  <span class="truncate max-w-[200px]">Opened by <strong class="text-foreground">{{ pr.authorEmail }}</strong></span>
                  <span>•</span>
                  <span class="code-font text-foreground">{{ shortRef(pr.sourceBranch) }} → {{ shortRef(pr.targetBranch) }}</span>
                </div>
              </div>
              <div class="text-left sm:text-right text-xs text-muted-foreground shrink-0 flex sm:flex-col items-center sm:items-end gap-2 sm:gap-0.5">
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
