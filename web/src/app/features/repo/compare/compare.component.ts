import { Component, DestroyRef, OnInit, inject, signal } from '@angular/core';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { CommonModule } from '@angular/common';
import { FormsModule } from '@angular/forms';
import { ActivatedRoute, Router } from '@angular/router';
import { combineLatest, of } from 'rxjs';
import { ApiService } from '../../../core/services/api.service';
import { BranchItem, CommitInfo, DiffResult } from '../../../core/models/api.models';

@Component({
  selector: 'app-compare',
  standalone: true,
  imports: [CommonModule, FormsModule],
  template: `
    <div class="space-y-5">
      <!-- Base & Head Branch Selector -->
      <div class="bg-white border border-slate-200 rounded-xl p-3.5 sm:p-4 shadow-xs flex flex-col sm:flex-row sm:items-center justify-between gap-3 sm:gap-4">
        <div>
          <h2 class="text-base font-semibold text-slate-900">Compare Branches &amp; Open Pull Request</h2>
          <p class="text-xs text-slate-500">Select target (base) and source (head) branches to inspect commits and unified diffs</p>
        </div>
        <div class="flex flex-wrap items-center gap-2 text-xs">
          <div class="flex items-center space-x-1.5">
            <label for="compare-base-branch" class="text-slate-600 font-medium">Base:</label>
            <select id="compare-base-branch" name="baseBranch"
                    [ngModel]="baseBranch()" (ngModelChange)="onChangeBranches($event, headBranch())"
                    class="px-2.5 sm:px-3 py-1.5 rounded-lg bg-slate-50 border border-slate-300 text-slate-900 code-font font-medium focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-sky-600 max-w-[130px] xs:max-w-none">
              @for (b of branches(); track b.refName) {
                <option [value]="b.name">{{ b.name }} {{ b.isDefault ? '(default)' : '' }}</option>
              }
            </select>
          </div>
          <span class="text-slate-400 font-bold" aria-hidden="true">←</span>
          <div class="flex items-center space-x-1.5">
            <label for="compare-head-branch" class="text-slate-600 font-medium">Head:</label>
            <select id="compare-head-branch" name="headBranch"
                    [ngModel]="headBranch()" (ngModelChange)="onChangeBranches(baseBranch(), $event)"
                    class="px-2.5 sm:px-3 py-1.5 rounded-lg bg-slate-50 border border-slate-300 text-slate-900 code-font font-medium focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-sky-600 max-w-[130px] xs:max-w-none">
              @for (b of branches(); track b.refName) {
                <option [value]="b.name">{{ b.name }}</option>
              }
            </select>
          </div>
        </div>
      </div>

      @if (compareError()) {
        <div role="alert" class="p-3.5 rounded-xl bg-rose-50 border border-rose-200 text-xs text-rose-700">
          {{ compareError() }}
        </div>
      }

      @if (loading()) {
        <div class="bg-white border border-slate-200 rounded-xl p-8 text-center text-sm text-slate-500">
          Loading branch comparison...
        </div>
      } @else if (!baseBranch() || baseBranch() === headBranch()) {
        <div class="bg-white border border-slate-200 rounded-xl p-8 text-center text-sm text-slate-500">
          Choose two different branches above to compare commits and file diffs.
        </div>
      } @else {
        <!-- Create Pull Request Form Card -->
        <div class="bg-white border border-slate-200 rounded-xl p-5 shadow-xs space-y-4">
          <div class="flex items-center justify-between">
            <h3 id="open-pr-heading" class="text-sm font-semibold text-slate-900">
              Open Pull Request: <code class="code-font text-sky-700">{{ headBranch() }}</code> → <code class="code-font text-sky-700">{{ baseBranch() }}</code>
            </h3>
            <span class="text-xs text-slate-500">{{ commits().length }} commit(s) ahead</span>
          </div>

          @if (prError()) {
            <div role="alert" class="p-3 rounded-lg bg-rose-50 border border-rose-200 text-xs text-rose-700">
              {{ prError() }}
            </div>
          }

          <form aria-labelledby="open-pr-heading" (ngSubmit)="createPullRequest()" class="space-y-3 text-sm">
            <div>
              <label for="compare-pr-title" class="block text-xs font-medium text-slate-700 mb-1">
                Title <span aria-hidden="true" class="text-rose-600">*</span>
              </label>
              <input id="compare-pr-title" type="text" name="title" [(ngModel)]="prTitle" required
                     placeholder="e.g. feat: add new endpoint"
                     class="w-full px-3 py-2 rounded-lg bg-white border border-slate-300 text-slate-900 text-sm focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-sky-600" />
            </div>
            <div>
              <label for="compare-pr-description" class="block text-xs font-medium text-slate-700 mb-1">
                Description
              </label>
              <textarea id="compare-pr-description" name="description" [(ngModel)]="prDescription" rows="3"
                        placeholder="Describe the changes in this pull request..."
                        class="w-full px-3 py-2 rounded-lg bg-white border border-slate-300 text-slate-900 text-sm focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-sky-600"></textarea>
            </div>
            <div class="flex justify-end">
              <button type="submit" [disabled]="creatingPR() || commits().length === 0"
                      class="px-4 py-2 rounded-lg bg-emerald-600 hover:bg-emerald-500 disabled:opacity-50 text-white text-xs font-semibold transition cursor-pointer">
                {{ creatingPR() ? 'Creating Pull Request...' : 'Create Pull Request' }}
              </button>
            </div>
          </form>
        </div>

        <!-- Commits Included -->
        <div class="bg-white border border-slate-200 rounded-xl overflow-hidden shadow-xs">
          <div class="px-4 py-2.5 bg-slate-50 border-b border-slate-200 text-xs font-semibold text-slate-700">
            Commits ({{ commits().length }})
          </div>
          <div class="divide-y divide-slate-200">
            @for (c of commits(); track c.sha) {
              <div class="px-4 py-2.5 flex items-center justify-between text-xs">
                <div>
                  <span class="font-medium text-slate-900">{{ c.subject }}</span>
                  <span class="text-slate-500 ml-2">by {{ c.authorName }}</span>
                </div>
                <code class="code-font px-2 py-0.5 rounded bg-slate-100 text-slate-700 border border-slate-200">{{ c.shortSha }}</code>
              </div>
            }
          </div>
        </div>

        <!-- Unified Diff Viewer -->
        @if (diff(); as d) {
          <div class="space-y-4">
            <div class="flex items-center justify-between text-xs text-slate-600 px-1">
              <span class="font-semibold text-slate-800">
                Files Changed ({{ d.totalFiles }} files:
                <span class="text-emerald-600">+{{ d.totalAdditions }}</span> /
                <span class="text-rose-600">-{{ d.totalDeletions }}</span>)
              </span>
            </div>

            @for (file of d.files; track file.displayPath) {
              <div class="bg-white border border-slate-200 rounded-xl overflow-hidden shadow-xs">
                <div class="px-4 py-2.5 bg-slate-50 border-b border-slate-200 flex items-center justify-between text-xs">
                  <span class="code-font font-semibold text-slate-900">{{ file.displayPath }}</span>
                  <div class="space-x-2 code-font">
                    <span class="text-emerald-600 font-medium">+{{ file.additions }}</span>
                    <span class="text-rose-600 font-medium">-{{ file.deletions }}</span>
                  </div>
                </div>
                <div class="overflow-x-auto">
                  <table class="w-full text-left border-collapse code-font text-xs">
                    <tbody>
                      @for (hunk of file.hunks; track hunk.header) {
                        <tr class="bg-sky-50/70 text-sky-800 border-y border-slate-200">
                          <td colspan="3" class="py-1 px-3">{{ hunk.header }}</td>
                        </tr>
                        @for (line of hunk.lines; track line.anchorId) {
                          <tr [class]="line.type === 'add' ? 'bg-emerald-50/70 text-emerald-950' : (line.type === 'del' ? 'bg-rose-50/70 text-rose-950' : 'text-slate-800')">
                            <td class="w-10 py-0.5 px-2 text-right select-none text-slate-400 border-r border-slate-200">{{ line.oldLine || '' }}</td>
                            <td class="w-10 py-0.5 px-2 text-right select-none text-slate-400 border-r border-slate-200">{{ line.newLine || '' }}</td>
                            <td class="py-0.5 px-3 whitespace-pre"><span class="select-none text-slate-400 mr-2">{{ line.prefix }}</span>{{ line.content }}</td>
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
        this.branches.set(res.branches || []);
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
