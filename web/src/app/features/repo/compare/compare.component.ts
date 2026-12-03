import { Component, DestroyRef, OnInit, inject, signal } from '@angular/core';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { CommonModule } from '@angular/common';
import { FormsModule } from '@angular/forms';
import { ActivatedRoute, Router, RouterLink } from '@angular/router';
import { combineLatest, of } from 'rxjs';
import { ApiService } from '../../../core/services/api.service';
import { BranchItem, CommitInfo, DiffResult } from '../../../core/models/api.models';
import {
  BranchSelectComponent,
  sortBranchesDefaultFirst
} from '../../../shared/components/branch-select.component';
import { YokoIconComponent } from '../../../shared/ui/yoko-icon.component';
import { personLabel } from '../../../shared/utils/person';

@Component({
  selector: 'app-compare',
  standalone: true,
  imports: [CommonModule, FormsModule, RouterLink, BranchSelectComponent, YokoIconComponent],
  template: `
    <div>
      <!-- Base & Head Branch Selector -->
      <div class="bg-white border-b border-line-soft px-3 py-2 flex flex-col sm:flex-row sm:items-center justify-between gap-2 sm:gap-4">
        <div>
          <h2 class="text-base font-semibold text-ink-1">Compare branches &amp; open Pull Request</h2>
          <p class="text-xs text-ink-3">Select target (base) and source (head) branches to inspect commits and unified diffs</p>
        </div>
        <div class="flex flex-wrap items-center gap-2 text-xs">
          <div class="flex items-center space-x-1.5">
            <label id="compare-base-label" for="compare-base-branch" class="text-ink-2 font-medium">Base:</label>
            <app-branch-select
              buttonId="compare-base-branch"
              ariaLabelledBy="compare-base-label"
              headerLabel="Target (base) branch"
              [branches]="branches()"
              [value]="baseBranch()"
              (valueChange)="onChangeBranches($event, headBranch())">
            </app-branch-select>
          </div>
          <app-yoko-icon name="arrowLeft" [size]="16" class="text-ink-2"></app-yoko-icon>
          <div class="flex items-center space-x-1.5">
            <label id="compare-head-label" for="compare-head-branch" class="text-ink-2 font-medium">Head:</label>
            <app-branch-select
              buttonId="compare-head-branch"
              ariaLabelledBy="compare-head-label"
              headerLabel="Source (head) branch"
              [branches]="branches()"
              [value]="headBranch()"
              (valueChange)="onChangeBranches(baseBranch(), $event)">
            </app-branch-select>
          </div>
        </div>
      </div>

      @if (compareError()) {
        <div role="alert" class="px-3 py-2 bg-[#FFF5F5] border-b border-[#FAD1D1] text-xs text-[#C92A2A]">
          {{ compareError() }}
        </div>
      }

      @if (loading()) {
        <div class="bg-white border-b border-line-soft px-3 py-2.5 text-xs text-ink-3">
          Loading branch comparison…
        </div>
      } @else if (!baseBranch() || baseBranch() === headBranch()) {
        <div class="bg-white border-b border-line-soft px-3 py-2.5 text-xs text-ink-3">
          Choose two different branches above to compare commits and file diffs.
        </div>
      } @else {
        <!-- Create Pull Request Form -->
        <div class="bg-white border-b border-line-soft px-3 py-3 space-y-2.5">
          <div class="flex items-center justify-between gap-2">
            <h3 id="open-pr-heading" class="text-sm font-semibold text-ink-1">
              Open Pull Request: <code class="font-mono text-accent-hover">{{ headBranch() }}</code> → <code class="font-mono text-accent-hover">{{ baseBranch() }}</code>
            </h3>
            <span class="e-pill e-pill-accent text-[11px]">{{ commits().length }} commit(s) ahead</span>
          </div>

          @if (prError()) {
            <div role="alert" class="px-3 py-2 rounded-md bg-[#FFF5F5] border border-[#FAD1D1] text-xs text-[#C92A2A]">
              {{ prError() }}
            </div>
          }

          <form aria-labelledby="open-pr-heading" (ngSubmit)="createPullRequest()" class="space-y-2.5 text-sm">
            <div>
              <label for="compare-pr-title" class="block text-xs font-medium text-ink-1 mb-1">
                Title <span aria-hidden="true" class="text-[#C92A2A]">*</span>
              </label>
              <input id="compare-pr-title" type="text" name="title" [(ngModel)]="prTitle" required
                     placeholder="e.g. feat: add new endpoint"
                     class="e-input" />
            </div>
            <div>
              <label for="compare-pr-description" class="block text-xs font-medium text-ink-1 mb-1">
                Description
              </label>
              <textarea id="compare-pr-description" name="description" [(ngModel)]="prDescription" rows="3"
                        placeholder="Describe the changes in this pull request…"
                        class="e-textarea"></textarea>
            </div>
            <div class="flex justify-end">
              <button type="submit" [disabled]="creatingPR() || commits().length === 0"
                      class="e-btn e-btn-primary text-xs">
                {{ creatingPR() ? 'Creating Pull Request…' : 'Create Pull Request' }}
              </button>
            </div>
          </form>
        </div>

        <!-- Commits Included -->
        <div class="bg-white border-b border-line-soft overflow-hidden">
          <div class="px-3 py-2 bg-surface-sub border-b border-line-soft text-xs font-semibold text-ink-1">
            Commits ({{ commits().length }})
          </div>
          <div class="divide-y divide-line-soft">
            @for (c of commits(); track c.sha) {
              <div class="px-3 py-1.5 flex items-center justify-between text-xs">
                <div>
                  <span class="font-medium text-ink-1">{{ c.subject }}</span>
                  <span class="text-ink-3 ml-2" data-testid="commit-author">by {{ personLabel(c.authorName, c.authorEmail) }}</span>
                </div>
                <a [routerLink]="['/r', owner(), repoName(), 'code', 'commit', c.sha]" [title]="'View commit ' + c.sha"
                   data-testid="compare-commit-link"
                   class="font-mono px-2 py-0.5 rounded-sm bg-surface-chip text-ink-2 hover:text-accent-hover border border-line-soft">{{ c.shortSha }}</a>
              </div>
            }
          </div>
        </div>

        <!-- Unified Diff Viewer -->
        @if (diff(); as d) {
          <div>
            <div class="flex items-center justify-between text-xs text-ink-2 px-3 py-2 bg-surface-sub border-b border-line-soft">
              <span class="font-semibold text-ink-1">
                Files changed ({{ d.totalFiles }} files:
                <span class="font-mono text-[#2B8A3E]">+{{ d.totalAdditions }}</span> /
                <span class="font-mono text-[#C92A2A]">-{{ d.totalDeletions }}</span>)
              </span>
            </div>

            @for (file of d.files; track file.displayPath) {
              <div class="bg-white border-b border-line-soft overflow-hidden">
                <div class="px-3 py-2 bg-surface-sub border-b border-line-soft flex items-center justify-between text-xs">
                  <span class="font-mono font-semibold text-ink-1">{{ file.displayPath }}</span>
                  <div class="space-x-2 font-mono">
                    <span class="text-[#2B8A3E] font-medium">+{{ file.additions }}</span>
                    <span class="text-[#C92A2A] font-medium">-{{ file.deletions }}</span>
                  </div>
                </div>
                <div class="overflow-x-auto">
                  <table class="w-full text-left border-collapse font-mono text-xs">
                    <tbody>
                      @for (hunk of file.hunks; track hunk.header) {
                        <tr class="diff-line-hunk border-y border-line-soft">
                          <td colspan="3" class="py-1 px-3">{{ hunk.header }}</td>
                        </tr>
                        @for (line of hunk.lines; track line.anchorId) {
                          <tr [class]="line.type === 'add' ? 'diff-line-add' : (line.type === 'del' ? 'diff-line-del' : 'diff-line-ctx')">
                            <td class="w-10 py-0.5 px-2 text-right select-none text-ink-3 border-r border-line-soft">{{ line.oldLine || '' }}</td>
                            <td class="w-10 py-0.5 px-2 text-right select-none text-ink-3 border-r border-line-soft">{{ line.newLine || '' }}</td>
                            <td class="py-0.5 px-3 whitespace-pre"><span class="select-none text-ink-3 mr-2">{{ line.prefix }}</span>{{ line.content }}</td>
                          </tr>
                        }
                      }
                    </tbody>
                  </table>
                </div>
              </div>
            }
          </div>
        }
      }
    </div>
  `
})
export class CompareComponent implements OnInit {
  /** GITS-32: "Name <email>" author display. */
  readonly personLabel = personLabel;

  private readonly destroyRef = inject(DestroyRef);
  private readonly route = inject(ActivatedRoute);
  private readonly router = inject(Router);
  private readonly api = inject(ApiService);

  readonly owner = signal<string>('');
  readonly repoName = signal<string>('');
  readonly baseBranch = signal<string>('');
  readonly headBranch = signal<string>('');
  readonly branches = signal<BranchItem[]>([]);
  readonly commits = signal<CommitInfo[]>([]);
  readonly diff = signal<DiffResult | null>(null);
  readonly loading = signal<boolean>(true);
  readonly compareError = signal<string>('');

  prTitle = '';
  prDescription = '';
  readonly creatingPR = signal<boolean>(false);
  readonly prError = signal<string>('');

  ngOnInit(): void {
    const parentParams$ = this.route.parent ? this.route.parent.paramMap : of(this.route.snapshot.paramMap);
    combineLatest([parentParams$, this.route.queryParamMap])
      .pipe(takeUntilDestroyed(this.destroyRef))
      .subscribe(([params, q]) => {
        const nextOwner = params.get('owner') || '';
        const nextRepo = params.get('repo') || '';
        if (nextOwner !== this.owner() || nextRepo !== this.repoName()) {
          this.prTitle = '';
          this.prDescription = '';
          this.prError.set('');
        }
        this.owner.set(nextOwner);
        this.repoName.set(nextRepo);

        // Leave omitted `base` / `head` empty so the backend resolves `repo.defaultBranch` and first non-default branch.
        this.baseBranch.set(q.get('base') || '');
        this.headBranch.set(q.get('head') || '');
        this.loadComparison();
      });
  }

  loadComparison(): void {
    const owner = this.owner();
    const repo = this.repoName();
    if (!owner || !repo) {
      return;
    }
    this.loading.set(true);
    this.compareError.set('');
    this.api.compareBranches(owner, repo, this.baseBranch(), this.headBranch()).subscribe({
      next: (res) => {
        this.baseBranch.set(res.base);
        this.headBranch.set(res.head);
        this.branches.set(sortBranchesDefaultFirst(res.branches || []));
        this.commits.set(res.commits || []);
        this.diff.set(res.diff || null);
        this.loading.set(false);
        if (!this.prTitle && res.commits?.length > 0) {
          this.prTitle = res.commits[0].subject;
        }
      },
      error: (err) => {
        this.loading.set(false);
        this.compareError.set(err?.error?.error || 'Failed to compare branches');
      }
    });
  }

  onChangeBranches(base: string, head: string): void {
    this.prTitle = '';
    this.baseBranch.set(base);
    this.headBranch.set(head);
    this.router.navigate([], {
      relativeTo: this.route,
      queryParams: { base: base || null, head: head || null }
    });
  }

  createPullRequest(): void {
    if (!this.prTitle.trim()) {
      return;
    }
    this.creatingPR.set(true);
    this.prError.set('');
    this.api
      .createPull(this.owner(), this.repoName(), {
        title: this.prTitle.trim(),
        description: this.prDescription.trim(),
        sourceBranch: this.headBranch(),
        targetBranch: this.baseBranch()
      })
      .subscribe({
        next: (created) => {
          this.creatingPR.set(false);
          this.router.navigate(['/r', this.owner(), this.repoName(), 'pulls', created.number]);
        },
        error: (err) => {
          this.creatingPR.set(false);
          this.prError.set(err?.error?.error || 'Failed to create pull request');
        }
      });
  }
}
