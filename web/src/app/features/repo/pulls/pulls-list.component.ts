import { Component, OnInit, inject, signal } from '@angular/core';
import { CommonModule } from '@angular/common';
import { ActivatedRoute, RouterLink } from '@angular/router';
import { ApiService } from '../../../core/services/api.service';
import { PullRequest } from '../../../core/models/api.models';
import { YokoIconComponent } from '../../../shared/ui/yoko-icon.component';
import { attributedLabel, attributedTitle } from '../../../shared/utils/person';

@Component({
  selector: 'app-pulls-list',
  standalone: true,
  imports: [CommonModule, RouterLink, YokoIconComponent],
  template: `
    <div>
      <!-- Status Tabs & New PR Button -->
      <div class="bg-white border-b border-line-soft px-3 py-2 flex flex-col sm:flex-row sm:items-center justify-between gap-2">
        <div class="e-seg overflow-x-auto">
          <button type="button" (click)="setStatus('open')"
                  [attr.aria-pressed]="statusFilter() === 'open'"
                  class="e-seg-btn"
                  [class.is-active]="statusFilter() === 'open'">
            Open
          </button>
          <button type="button" (click)="setStatus('merged')"
                  [attr.aria-pressed]="statusFilter() === 'merged'"
                  class="e-seg-btn"
                  [class.is-active]="statusFilter() === 'merged'">
            Merged
          </button>
          <button type="button" (click)="setStatus('closed')"
                  [attr.aria-pressed]="statusFilter() === 'closed'"
                  class="e-seg-btn"
                  [class.is-active]="statusFilter() === 'closed'">
            Closed
          </button>
          <button type="button" (click)="setStatus('all')"
                  [attr.aria-pressed]="statusFilter() === 'all'"
                  class="e-seg-btn"
                  [class.is-active]="statusFilter() === 'all'">
            All
          </button>
        </div>

        <a [routerLink]="['/r', owner(), repoName(), 'compare']"
           class="e-btn e-btn-primary text-xs">
          <app-yoko-icon name="plus" [size]="16"></app-yoko-icon>
          <span>New Pull Request</span>
        </a>
      </div>

      @if (loading()) {
        <div class="bg-white border-b border-line-soft px-3 py-3 text-xs text-ink-3">
          Loading pull requests…
        </div>
      } @else if (pulls().length === 0) {
        <div class="bg-white border-b border-line-soft px-3 py-3 space-y-0.5">
          <div class="text-ink-1 font-medium text-sm">No {{ statusFilter() }} pull requests</div>
          <p class="text-xs text-ink-3">Compare two branches to open a new pull request.</p>
        </div>
      } @else {
        <div class="bg-white border-b border-line-soft divide-y divide-line-soft">
          @for (pr of pulls(); track pr.number) {
            <div class="px-3 py-2.5 hover:bg-surface-sub transition flex flex-col sm:flex-row sm:items-start justify-between gap-1.5 sm:gap-4">
              <div class="space-y-1 min-w-0">
                <div class="flex items-center flex-wrap gap-2">
                  <span class="e-pill text-[11px] shrink-0"
                        [class]="pr.status === 'open' ? 'e-pill-ok' : (pr.status === 'merged' ? 'e-pill-merged' : 'e-pill-neutral')">
                    {{ pr.status === 'open' ? 'Open' : (pr.status === 'merged' ? 'Merged' : 'Closed') }}
                  </span>
                  <a [routerLink]="['/r', owner(), repoName(), 'pulls', pr.number]"
                     class="text-sm font-semibold text-ink-1 hover:text-accent-hover break-words">
                    #{{ pr.number }} {{ pr.title }}
                  </a>
                  @if (pr.hasConflicts && pr.status === 'open') {
                    <span class="e-pill e-pill-err text-[11px] shrink-0">
                      Merge conflict
                    </span>
                  }
                </div>
                <div class="text-xs text-ink-3 flex items-center flex-wrap gap-1.5 sm:gap-2">
                  <span class="truncate max-w-full sm:max-w-[32rem]" data-testid="pr-opened-by"
                        [title]="attributedTitle({ actorEmail: pr.authorEmail, name: pr.authorName, onBehalfOfEmail: pr.onBehalfOfEmail })">Opened by <strong class="text-ink-2">{{ attributedLabel({ actorEmail: pr.authorEmail, name: pr.authorName, onBehalfOfEmail: pr.onBehalfOfEmail }) }}</strong></span>
                  <span>•</span>
                  <span class="font-mono text-ink-2">{{ shortRef(pr.sourceBranch) }} → {{ shortRef(pr.targetBranch) }}</span>
                </div>
              </div>
              <div class="text-left sm:text-right text-xs text-ink-3 shrink-0 flex sm:flex-col items-center sm:items-end gap-2 sm:gap-0.5">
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
  /** GITS-32: "Name <email>" author display. */
  readonly attributedLabel = attributedLabel;
  readonly attributedTitle = attributedTitle;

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
