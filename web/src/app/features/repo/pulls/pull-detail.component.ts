import { Component, OnInit, computed, inject, signal } from '@angular/core';
import { CommonModule } from '@angular/common';
import { FormsModule } from '@angular/forms';
import { ActivatedRoute, Router } from '@angular/router';
import { ApiService } from '../../../core/services/api.service';
import { RepoContextService } from '../../../core/services/repo-context.service';
import { DiffLine, FileDiff, PRDetailsResponse } from '../../../core/models/api.models';
import { AuthStateService } from '../../../core/services/auth-state.service';
import {
  KeyValueStorage,
  ViewedFiles,
  isFileViewed,
  loadViewedFiles,
  pruneViewedFiles,
  saveViewedFiles,
  setFileViewed,
  viewedStorageKey
} from '../../../shared/utils/diff-review-state';
import { MarkdownComponent } from '../../../shared/components/markdown.component';
import { repoCodeCommands } from '../../../shared/utils/repo-routes';
import { MarkdownLinkContext } from '../../../shared/utils/markdown';

@Component({
  selector: 'app-pull-detail',
  standalone: true,
  imports: [CommonModule, FormsModule, MarkdownComponent],
  template: `
    @if (loading()) {
      <div class="bg-card border-b border-border px-3 sm:px-6 lg:px-8 py-2 text-xs text-muted-foreground">
        Loading pull request details...
      </div>
    } @else {
      @if (details(); as d) {
      <div>
        <!-- PR Title & Status Header -->
        <div class="bg-card border-b border-border px-3 sm:px-6 lg:px-8 py-2 space-y-2">
          <div class="flex flex-col sm:flex-row sm:items-start justify-between gap-2 sm:gap-4">
            <div class="space-y-1 min-w-0">
              <div class="flex items-center flex-wrap gap-2">
                <span class="badge shrink-0"
                      [attr.data-variant]="d.pullRequest.status === 'open' ? 'success' : (d.pullRequest.status === 'merged' ? 'secondary' : null)"
                      [class.outline]="d.pullRequest.status !== 'open' && d.pullRequest.status !== 'merged'">
                  {{ d.pullRequest.status | uppercase }}
                </span>
                <h1 class="text-base sm:text-lg font-semibold text-foreground break-words">
                  {{ d.pullRequest.title }} <span class="text-muted-foreground font-normal">#{{ d.pullRequest.number }}</span>
                </h1>
              </div>
              <div class="text-xs text-muted-foreground flex items-center flex-wrap gap-1.5 sm:gap-2">
                <span class="truncate max-w-[200px]"><strong class="text-foreground">{{ d.pullRequest.authorEmail }}</strong> wants to merge {{ d.commits?.length ?? 0 }} commit(s) into</span>
                <code class="code-font px-2 py-0.5 rounded-xs bg-muted text-foreground border border-border">{{ shortRef(d.pullRequest.targetBranch) }}</code>
                <span>from</span>
                <code class="code-font px-2 py-0.5 rounded-xs bg-muted text-foreground border border-border">{{ shortRef(d.pullRequest.sourceBranch) }}</code>
              </div>
            </div>

            @if (d.pullRequest.status === 'open') {
              <button type="button" (click)="onClosePR()"
                      data-variant="danger"
                      class="ot-btn outline small self-start sm:self-auto shrink-0">
                Close Pull Request
              </button>
            }
          </div>

          @if (d.pullRequest.description) {
            <div class="pt-3 border-t border-border">
              <app-markdown data-testid="pr-description"
                            [source]="d.pullRequest.description"
                            [linkContext]="prLinkContext()"
                            [breaks]="true"></app-markdown>
            </div>
          }
        </div>

        @if (actionError()) {
          <div role="alert" class="ot-banner px-3 sm:px-6 lg:px-8 py-2 text-xs" data-variant="danger">
            {{ actionError() }}
          </div>
        }

        <!-- Merge Readiness, CODEOWNERS & Merge Execution Grid -->
        <div class="grid grid-cols-1 lg:grid-cols-3 gap-px bg-border border-b border-border">
          <!-- Left 2 Columns: Merge Readiness & CODEOWNERS -->
          <div class="lg:col-span-2 bg-card px-3 sm:px-6 lg:px-8 py-2 space-y-2">
            <div class="flex items-center justify-between">
              <h2 class="text-sm font-semibold text-foreground">Merge Readiness &amp; Governance Checks</h2>
              @if (d.pullRequest.status === 'merged') {
                <span class="badge" data-variant="secondary">
                  Merged by {{ d.pullRequest.mergedByEmail }} ({{ d.pullRequest.mergeCommitSha?.slice(0, 8) }})
                </span>
              } @else if (d.readiness.canMerge) {
                <span class="badge" data-variant="success">
                  Ready to Merge
                </span>
              } @else {
                <span class="badge" data-variant="warning">
                  Merge Blocked
                </span>
              }
            </div>

            <div class="grid grid-cols-1 sm:grid-cols-3 gap-3 text-xs">
              <div class="ot-status-tile p-3"
                   [attr.data-variant]="(d.pullRequest.status === 'merged' || !d.readiness.hasConflicts) ? 'success' : 'danger'">
                <div class="font-semibold">Three-Way Merge Tree</div>
                <div class="mt-0.5 text-muted-foreground">
                  @if (d.pullRequest.status === 'merged') {
                    Merged cleanly into {{ shortRef(d.pullRequest.targetBranch) }}
                  } @else {
                    {{ !d.readiness.hasConflicts ? 'No conflicts detected' : 'Has merge conflicts' }}
                  }
                </div>
              </div>
              <div class="ot-status-tile p-3"
                   [attr.data-variant]="d.readiness.approvalsSatisfied ? 'success' : 'warning'">
                <div class="font-semibold">Peer Approvals</div>
                <div class="mt-0.5 text-muted-foreground">{{ d.readiness.currentApprovals }} / {{ d.readiness.requiredApprovals }} required</div>
              </div>
              <div class="ot-status-tile p-3"
                   [attr.data-variant]="d.readiness.codeOwnersSatisfied ? 'success' : 'warning'">
                <div class="font-semibold">CODEOWNERS</div>
                <div class="mt-0.5 text-muted-foreground">{{ d.readiness.codeOwnersSatisfied ? 'Satisfied' : 'Awaiting codeowner review' }}</div>
              </div>
            </div>

            @if (d.pullRequest.status === 'open' && d.readiness.blockedReasons?.length) {
              <ul class="ot-alert text-xs space-y-1 list-disc list-inside" data-variant="danger">
                @for (reason of d.readiness.blockedReasons; track reason) {
                  <li>{{ reason }}</li>
                }
              </ul>
            }

            @if (d.readiness.codeOwnersEval.groups?.length) {
              <div class="space-y-1.5 pt-2 border-t border-border">
                <div class="text-xs font-semibold text-foreground">Matched CODEOWNERS Rules</div>
                @for (grp of d.readiness.codeOwnersEval.groups; track grp.pattern) {
                  <div class="flex items-center justify-between text-xs p-2 rounded bg-faint border border-border">
                    <div>
                      <code class="code-font font-semibold text-foreground">{{ grp.pattern }}</code>
                      <span class="text-muted-foreground ml-2">Owners: {{ grp.owners.join(', ') }}</span>
                    </div>
                    @if (grp.satisfied) {
                      <span class="text-success font-semibold">Approved by {{ grp.approvedBy }}</span>
                    } @else {
                      <span class="text-warning font-medium">Pending</span>
                    }
                  </div>
                }
              </div>
            }

            <!-- Merge Controls -->
            @if (d.pullRequest.status === 'open') {
              <div class="pt-3 border-t border-border flex flex-wrap items-center gap-3">
                <button type="button" [disabled]="!d.readiness.canMerge || merging()" (click)="onMergePR()"
                        class="ot-btn small shrink-0">
                  {{ merging() ? 'Merging...' : 'Merge Pull Request' }}
                </button>

                <div class="flex items-center flex-wrap gap-3 text-xs">
                  <select [(ngModel)]="mergeStrategy"
                          class="ot-input text-xs py-1.5 font-medium">
                    @if (d.repository.allowMergeCommit) {
                      <option value="merge">Create a merge commit (--no-ff)</option>
                    }
                    @if (d.repository.allowSquashMerge) {
                      <option value="squash">Squash and merge (single commit)</option>
                    }
                  </select>
                  <label class="inline-flex items-center space-x-1.5 text-foreground cursor-pointer">
                    <input type="checkbox" [(ngModel)]="deleteSourceBranch" />
                    <span>Delete source branch (<code class="code-font">{{ shortRef(d.pullRequest.sourceBranch) }}</code>)</span>
                  </label>
                </div>
              </div>
            }
          </div>

          <!-- Right Column: Submit Review Card -->
          <div class="bg-card px-3 sm:px-6 lg:px-8 py-2 space-y-2">
            <h2 class="text-sm font-semibold text-foreground">Peer Reviews</h2>
            @if (d.pullRequest.status === 'open') {
              <form (ngSubmit)="onSubmitReview()" class="space-y-3 text-xs">
                <div>
                  <label class="block font-medium text-foreground mb-1">Verdict</label>
                  <select name="reviewState" [(ngModel)]="reviewState"
                          class="ot-input w-full text-xs">
                    <option value="APPROVED">Approve (APPROVED)</option>
                    <option value="CHANGES_REQUESTED">Request Changes (CHANGES_REQUESTED)</option>
                    <option value="COMMENTED">Comment Only (COMMENTED)</option>
                  </select>
                </div>
                <div>
                  <label class="block font-medium text-foreground mb-1">Review Summary</label>
                  <textarea name="reviewBody" [(ngModel)]="reviewBody" rows="3" placeholder="LGTM! Clean implementation."
                            class="ot-input w-full text-xs"></textarea>
                </div>
                <button type="submit" [disabled]="submittingReview()"
                        class="ot-btn small w-full">
                  {{ submittingReview() ? 'Submitting...' : 'Submit Review' }}
                </button>
              </form>
            } @else {
              <div class="p-3 rounded bg-faint border border-border text-xs text-muted-foreground">
                This pull request is <strong class="text-foreground">{{ d.pullRequest.status }}</strong>. Formal review verdicts are locked.
              </div>
            }

            @if (d.reviews?.length) {
              <div class="pt-3 border-t border-border space-y-2">
                <div class="text-xs font-semibold text-foreground">Latest Verdict by Reviewer</div>
                @for (rev of d.reviews; track rev.reviewerEmail) {
                  <div class="p-2.5 rounded bg-faint border border-border text-xs">
                    <div class="flex items-center justify-between gap-2">
                      <span class="font-semibold text-foreground truncate">{{ rev.reviewerEmail }}</span>
                      <span class="badge"
                            [attr.data-variant]="rev.state === 'APPROVED' ? 'success' : (rev.state === 'CHANGES_REQUESTED' ? 'danger' : 'secondary')">
                        {{ rev.state }}
                      </span>
                    </div>
                  </div>
                }
              </div>
            }
          </div>
        </div>

        <!-- Unified Diff with Interactive Inline Commenting -->
        <div>
          <div class="flex flex-col sm:flex-row sm:items-center justify-between gap-2 text-xs px-3 sm:px-6 lg:px-8 py-1.5 bg-faint border-b border-border">
            <span class="font-semibold text-foreground">
              Files Changed ({{ d.diff.totalFiles }} files:
              <span class="text-success">+{{ d.diff.totalAdditions }}</span> /
              <span class="text-danger">-{{ d.diff.totalDeletions }}</span>)
              — Select a line, then click <code class="px-1.5 py-0.5 rounded-xs bg-muted text-foreground border border-border">+</code> to comment inline
            </span>
            @if (d.diff.files.length) {
              <div class="flex items-center gap-2 shrink-0" data-testid="diff-review-toolbar">
                <span class="flex items-center gap-1.5 text-muted-foreground" aria-live="polite">
                  <span class="w-16 h-1.5 rounded-full bg-muted overflow-hidden" aria-hidden="true">
                    <span class="block h-full bg-success transition-all"
                          [style.width.%]="(viewedCount() / d.diff.files.length) * 100"></span>
                  </span>
                  <span data-testid="viewed-count">{{ viewedCount() }} / {{ d.diff.files.length }} viewed</span>
                </span>
                <button type="button" (click)="expandAllFiles()"
                        class="ot-btn outline xs">
                  Expand all
                </button>
                <button type="button" (click)="collapseAllFiles()"
                        class="ot-btn outline xs">
                  Collapse all
                </button>
              </div>
            }
          </div>

          @for (file of d.diff.files; track file.displayPath; let fileIdx = $index) {
            <div class="bg-card border-b border-border overflow-hidden"
                 data-testid="diff-file"
                 [attr.data-viewed]="viewedPaths().has(file.displayPath)"
                 [attr.data-collapsed]="collapsedFiles().has(file.displayPath)">
              <div class="px-3 sm:px-6 lg:px-8 py-1.5 flex items-center justify-between gap-2 text-xs"
                   [class]="collapsedFiles().has(file.displayPath) ? 'bg-faint' : 'bg-faint border-b border-border'">
                <button type="button" (click)="toggleFileCollapsed(file.displayPath)"
                        [attr.aria-expanded]="!collapsedFiles().has(file.displayPath)"
                        [attr.aria-controls]="'diff-file-body-' + fileIdx"
                        [title]="collapsedFiles().has(file.displayPath) ? 'Expand file diff' : 'Collapse file diff'"
                        data-testid="diff-file-toggle"
                        class="flex items-center gap-2 min-w-0 text-left rounded px-1 -mx-1 py-0.5 hover:bg-accent cursor-pointer">
                  <span class="text-muted-foreground shrink-0 transition-transform inline-block w-3 text-center"
                        [class.-rotate-90]="collapsedFiles().has(file.displayPath)"
                        aria-hidden="true">▾</span>
                  <span class="code-font font-semibold break-all"
                        [class]="viewedPaths().has(file.displayPath) ? 'text-muted-foreground' : 'text-foreground'">{{ file.displayPath }}</span>
                </button>
                <div class="flex items-center gap-2 sm:gap-3 shrink-0">
                  <span class="code-font space-x-2">
                    <span class="text-success font-medium">+{{ file.additions }}</span>
                    <span class="text-danger font-medium">-{{ file.deletions }}</span>
                  </span>
                  <label class="flex items-center gap-1.5 px-2 py-1 rounded border cursor-pointer select-none font-medium transition"
                         [class]="viewedPaths().has(file.displayPath) ? 'bg-faint border-success text-success' : 'bg-card border-border text-muted-foreground hover:bg-accent'">
                    <input type="checkbox"
                           data-testid="diff-file-viewed"
                           class="w-3.5 h-3.5 cursor-pointer"
                           [checked]="viewedPaths().has(file.displayPath)"
                           (change)="toggleFileViewed(file)" />
                    Viewed
                  </label>
                </div>
              </div>
              @if (!collapsedFiles().has(file.displayPath)) {
              <div class="overflow-x-auto" [id]="'diff-file-body-' + fileIdx">
                <table class="w-full text-left border-collapse code-font text-xs">
                  <tbody>
                    @for (hunk of file.hunks; track hunk.header) {
                      <tr class="diff-hunk-row border-y border-border">
                        <td colspan="4" class="py-1 px-3">{{ hunk.header }}</td>
                      </tr>
                      @for (line of hunk.lines; track line.anchorId) {
                        <tr (click)="selectLine(file.displayPath, line)"
                            [class.is-selected]="isLineSelected(file.displayPath, line)"
                            [attr.aria-selected]="isLineSelected(file.displayPath, line)"
                            [class]="'diff-line-row group ' + (line.type === 'add' ? 'diff-line-add' : (line.type === 'del' ? 'diff-line-del' : 'text-foreground hover:bg-faint'))">
                          <td class="w-8 py-0.5 px-1 text-center select-none border-r border-border">
                            <button type="button" (click)="$event.stopPropagation(); openInlineCommentBox(file.displayPath, line)"
                                    title="Add inline comment"
                                    class="inline-comment-btn w-5 h-5 rounded-xs bg-primary text-primary-foreground font-bold text-xs cursor-pointer">
                              +
                            </button>
                          </td>
                          <td class="w-10 py-0.5 px-2 text-right select-none text-muted-foreground border-r border-border">{{ line.oldLine || '' }}</td>
                          <td class="w-10 py-0.5 px-2 text-right select-none text-muted-foreground border-r border-border">{{ line.newLine || '' }}</td>
                          <td class="py-0.5 px-3 whitespace-pre"><span class="select-none text-faint-foreground mr-2">{{ line.prefix }}</span>{{ line.content }}</td>
                        </tr>

                        <!-- Existing Inline Comments on this Line -->
                        @if (line.comments?.length) {
                          <tr class="bg-faint border-y border-border font-sans">
                            <td colspan="4" class="p-3 space-y-2">
                              @for (c of line.comments; track c.id) {
                                <div class="p-3 rounded bg-card border border-border max-w-2xl">
                                  <div class="flex items-center justify-between text-[11px] text-muted-foreground mb-1">
                                    <strong class="text-foreground">{{ c.authorEmail }}</strong>
                                    <span>Line {{ c.line }} ({{ c.side }}) • {{ c.createdAt | date:'short' }}</span>
                                  </div>
                                  <app-markdown data-testid="inline-comment-body"
                                                [source]="c.body"
                                                [linkContext]="prLinkContext()"
                                                [breaks]="true"
                                                [compact]="true"></app-markdown>
                                </div>
                              }
                            </td>
                          </tr>
                        }

                        <!-- Interactive Inline Comment Composer -->
                        @if (activeInlineKey() === inlineKey(file.displayPath, line)) {
                          <tr class="bg-faint border-y border-border font-sans">
                            <td colspan="4" class="p-3">
                              <form (ngSubmit)="submitInlineComment(file.displayPath, line)" class="max-w-2xl space-y-2">
                                <div class="text-xs font-medium text-foreground">
                                  Comment on <code class="code-font">{{ file.displayPath }}</code> line {{ lineNumber(line) }} ({{ line.side }})
                                </div>
                                <textarea name="inlineBody" [(ngModel)]="inlineCommentBody" rows="2" required
                                          placeholder="Write an inline code review comment..."
                                          class="ot-input w-full text-xs"></textarea>
                                <div class="flex items-center space-x-2">
                                  <button type="submit"
                                          class="ot-btn xs">
                                    Add Inline Comment
                                  </button>
                                  <button type="button" (click)="activeInlineKey.set('')"
                                          class="ot-btn outline xs">
                                    Cancel
                                  </button>
                                </div>
                              </form>
                            </td>
                          </tr>
                        }
                      }
                    }
                  </tbody>
                </table>
              </div>
              }
            </div>
          }
        </div>

        <!-- General Pull Request Discussion -->
        <div class="bg-card border-b border-border px-3 sm:px-6 lg:px-8 py-2 space-y-2">
          <h3 class="text-sm font-semibold text-foreground">General Discussion ({{ d.generalComments?.length || 0 }})</h3>

          @if (d.generalComments?.length) {
            <div class="space-y-3">
              @for (cm of d.generalComments; track cm.id) {
                <div class="p-3.5 rounded bg-faint border border-border text-xs">
                  <div class="flex items-center justify-between text-muted-foreground mb-1">
                    <div class="flex items-center space-x-2">
                      <strong class="text-foreground">{{ cm.authorEmail }}</strong>
                      @if (reviewBadge(cm.body); as badge) {
                        <span class="badge"
                              [attr.data-variant]="badge === 'APPROVED' ? 'success' : (badge === 'CHANGES_REQUESTED' ? 'danger' : 'secondary')">
                          Reviewed: {{ badge }}
                        </span>
                      }
                    </div>
                    <span>{{ cm.createdAt | date:'medium' }}</span>
                  </div>
                  <app-markdown data-testid="general-comment-body"
                                [source]="stripReviewPrefix(cm.body)"
                                [linkContext]="prLinkContext()"
                                [breaks]="true"
                                [compact]="true"></app-markdown>
                </div>
              }
            </div>
          }

          <form (ngSubmit)="submitGeneralComment()" class="space-y-2.5">
            <textarea name="generalComment" [(ngModel)]="generalCommentBody" rows="3" required
                      placeholder="Leave a general comment on this pull request..."
                      class="ot-input w-full text-sm"></textarea>
            <div class="flex justify-end">
              <button type="submit"
                      class="ot-btn small">
                Comment
              </button>
            </div>
          </form>
        </div>
      </div>
      }
    }
  `
})
export class PullDetailComponent implements OnInit {
  private readonly route = inject(ActivatedRoute);
  private readonly router = inject(Router);
  private readonly api = inject(ApiService);
  private readonly ctx = inject(RepoContextService);
  private readonly authState = inject(AuthStateService);

  readonly owner = signal<string>('');
  readonly repoName = signal<string>('');
  readonly prNumber = signal<number>(0);
  readonly details = signal<PRDetailsResponse | null>(null);

  /** GITS-4: files marked "Viewed" (path -> diff fingerprint), persisted in localStorage. */
  readonly viewedFiles = signal<ViewedFiles>({});
  /** GITS-4: display paths of collapsed file diffs (UI-only; viewed files start collapsed). */
  readonly collapsedFiles = signal<ReadonlySet<string>>(new Set<string>());
  /** Paths of files whose current diff is marked viewed (fingerprints computed once per change). */
  readonly viewedPaths = computed<ReadonlySet<string>>(() => {
    const viewed = this.viewedFiles();
    const files = this.details()?.diff?.files ?? [];
    return new Set(files.filter((f) => isFileViewed(viewed, f)).map((f) => f.displayPath));
  });
  readonly viewedCount = computed<number>(() => this.viewedPaths().size);
  private reviewStateKey = '';

  /** Relative links in the description/comments resolve against the PR's source branch. */
  readonly prLinkContext = computed<MarkdownLinkContext>(() => {
    const source = this.shortRef(this.details()?.pullRequest.sourceBranch || '');
    return {
      repoRoute: this.router.serializeUrl(this.router.createUrlTree(repoCodeCommands(this.owner(), this.repoName()))),
      ref: source || undefined
    };
  });
  readonly loading = signal<boolean>(true);
  readonly actionError = signal<string>('');

  mergeStrategy = 'merge';
  deleteSourceBranch = true;
  readonly merging = signal<boolean>(false);

  reviewState: 'APPROVED' | 'CHANGES_REQUESTED' | 'COMMENTED' = 'APPROVED';
  reviewBody = '';
  readonly submittingReview = signal<boolean>(false);

  readonly activeInlineKey = signal<string>('');
  /** Key of the diff line currently selected (tapped/clicked); controls add-comment button visibility. */
  readonly selectedLineKey = signal<string>('');
  inlineCommentBody = '';
  generalCommentBody = '';

  ngOnInit(): void {
    this.route.parent?.paramMap.subscribe((parent) => {
      this.owner.set(parent.get('owner') || '');
      this.repoName.set(parent.get('repo') || '');
      this.loadDetails();
    });
    this.route.paramMap.subscribe((params) => {
      this.prNumber.set(Number(params.get('number') || 0));
      this.loadDetails();
    });
  }

  loadDetails(): void {
    const owner = this.owner();
    const repo = this.repoName();
    const num = this.prNumber();
    if (!owner || !repo || !num) {
      return;
    }
    this.api.getPull(owner, repo, num).subscribe({
      next: (res) => {
        res.commits = res.commits || [];
        res.reviews = res.reviews || [];
        res.generalComments = res.generalComments || [];
        res.allComments = res.allComments || [];
        if (res.diff) {
          res.diff.files = res.diff.files || [];
        } else {
          res.diff = { files: [], totalFiles: 0, totalAdditions: 0, totalDeletions: 0, raw: '' };
        }
        if (res.readiness?.codeOwnersEval) {
          res.readiness.codeOwnersEval.groups = res.readiness.codeOwnersEval.groups || [];
        }
        this.syncFileReviewState(res.diff.files);
        this.details.set(res);
        this.mergeStrategy = res.repository.defaultMergeStrategy || 'merge';
        this.deleteSourceBranch = res.repository.autoDeleteSourceBranch;
        this.loading.set(false);
      },
      error: (err) => {
        this.actionError.set(err?.error?.error || 'Failed to load pull request');
        this.loading.set(false);
      }
    });
  }

  onMergePR(): void {
    this.merging.set(true);
    this.actionError.set('');
    this.api
      .mergePull(this.owner(), this.repoName(), this.prNumber(), {
        strategy: this.mergeStrategy,
        deleteSourceBranch: this.deleteSourceBranch
      })
      .subscribe({
        next: () => {
          this.merging.set(false);
          this.ctx.loadRepository(this.owner(), this.repoName());
          this.loadDetails();
        },
        error: (err) => {
          this.merging.set(false);
          this.actionError.set(err?.error?.error || 'Merge failed');
        }
      });
  }

  onClosePR(): void {
    this.api.closePull(this.owner(), this.repoName(), this.prNumber()).subscribe({
      next: () => this.loadDetails(),
      error: (err) => this.actionError.set(err?.error?.error || 'Failed to close PR')
    });
  }

  onSubmitReview(): void {
    this.submittingReview.set(true);
    this.actionError.set('');
    const state = this.reviewState;
    const trimmedBody = this.reviewBody.trim();
    const defaultMsg =
      state === 'APPROVED'
        ? 'Approved pull request'
        : state === 'CHANGES_REQUESTED'
          ? 'Requested changes'
          : 'Reviewed pull request';
    const commentText = `[${state}] ${trimmedBody || defaultMsg}`;

    this.api
      .submitPullReview(this.owner(), this.repoName(), this.prNumber(), {
        state,
        body: trimmedBody
      })
      .subscribe({
        next: () => {
          // Append a new comment at the bottom of the discussion list for every review (including approvals)
          this.api
            .addPullComment(this.owner(), this.repoName(), this.prNumber(), {
              body: commentText
            })
            .subscribe({
              next: () => {
                this.submittingReview.set(false);
                this.reviewBody = '';
                this.loadDetails();
              },
              error: () => {
                this.submittingReview.set(false);
                this.reviewBody = '';
                this.loadDetails();
              }
            });
        },
        error: (err) => {
          this.submittingReview.set(false);
          this.actionError.set(err?.error?.error || 'Failed to submit review');
        }
      });
  }

  inlineKey(filePath: string, line: DiffLine): string {
    return `${filePath}:${line.side}:${this.lineNumber(line)}`;
  }

  lineNumber(line: DiffLine): number {
    return line.side === 'LEFT' ? (line.oldLine || 1) : (line.newLine || 1);
  }

  isLineSelected(filePath: string, line: DiffLine): boolean {
    return this.selectedLineKey() === this.inlineKey(filePath, line);
  }

  /** Toggle selection of a diff line; the add-comment button is only shown for the selected line. */
  selectLine(filePath: string, line: DiffLine): void {
    const key = this.inlineKey(filePath, line);
    this.selectedLineKey.set(this.selectedLineKey() === key ? '' : key);
  }

  openInlineCommentBox(filePath: string, line: DiffLine): void {
    this.selectedLineKey.set(this.inlineKey(filePath, line));
    this.inlineCommentBody = '';
    this.activeInlineKey.set(this.inlineKey(filePath, line));
  }

  submitInlineComment(filePath: string, line: DiffLine): void {
    if (!this.inlineCommentBody.trim()) {
      return;
    }
    this.api
      .addPullComment(this.owner(), this.repoName(), this.prNumber(), {
        body: this.inlineCommentBody.trim(),
        filePath,
        line: this.lineNumber(line),
        side: line.side
      })
      .subscribe({
        next: () => {
          this.inlineCommentBody = '';
          this.activeInlineKey.set('');
          this.loadDetails();
        }
      });
  }

  submitGeneralComment(): void {
    if (!this.generalCommentBody.trim()) {
      return;
    }
    this.api
      .addPullComment(this.owner(), this.repoName(), this.prNumber(), {
        body: this.generalCommentBody.trim()
      })
      .subscribe({
        next: () => {
          this.generalCommentBody = '';
          this.loadDetails();
        }
      });
  }

  /** Marks a file diff as viewed (and collapses it) or unviewed (and expands it). */
  toggleFileViewed(file: FileDiff): void {
    const nowViewed = !this.viewedPaths().has(file.displayPath);
    const next = setFileViewed(this.viewedFiles(), file, nowViewed);
    this.viewedFiles.set(next);
    saveViewedFiles(this.browserStorage(), this.reviewStateKey, next);
    this.setCollapsed(file.displayPath, nowViewed);
  }

  toggleFileCollapsed(path: string): void {
    this.setCollapsed(path, !this.collapsedFiles().has(path));
  }

  collapseAllFiles(): void {
    this.collapsedFiles.set(new Set((this.details()?.diff?.files ?? []).map((f) => f.displayPath)));
  }

  expandAllFiles(): void {
    this.collapsedFiles.set(new Set<string>());
  }

  private setCollapsed(path: string, collapsed: boolean): void {
    const next = new Set(this.collapsedFiles());
    if (collapsed) {
      next.add(path);
    } else {
      next.delete(path);
    }
    this.collapsedFiles.set(next);
  }

  /**
   * Loads persisted viewed state for this PR and reconciles it with the current
   * diff. On first load of a PR, viewed files start collapsed; on reloads (e.g.
   * after posting a comment) the user's expand/collapse choices are kept, except
   * that files whose diff changed since being viewed are expanded again.
   */
  private syncFileReviewState(files: FileDiff[]): void {
    const storage = this.browserStorage();
    const key = viewedStorageKey(this.owner(), this.repoName(), this.prNumber(), this.authState.user()?.email);
    const viewed = pruneViewedFiles(loadViewedFiles(storage, key), files);
    saveViewedFiles(storage, key, viewed);

    if (key !== this.reviewStateKey) {
      this.reviewStateKey = key;
      this.collapsedFiles.set(new Set(files.filter((f) => isFileViewed(viewed, f)).map((f) => f.displayPath)));
    } else {
      const previous = this.viewedFiles();
      const next = new Set(this.collapsedFiles());
      for (const f of files) {
        if (previous[f.displayPath] !== undefined && viewed[f.displayPath] === undefined) {
          next.delete(f.displayPath);
        }
      }
      this.collapsedFiles.set(next);
    }
    this.viewedFiles.set(viewed);
  }

  private browserStorage(): KeyValueStorage | null {
    try {
      return typeof window !== 'undefined' ? window.localStorage : null;
    } catch {
      return null;
    }
  }

  shortRef(ref: string): string {
    return (ref || '').replace(/^refs\/heads\//, '');
  }

  reviewBadge(body: string): string | null {
    if (!body) {
      return null;
    }
    const m = body.match(/^\[(APPROVED|CHANGES_REQUESTED|COMMENTED)\]/);
    return m ? m[1] : null;
  }

  stripReviewPrefix(body: string): string {
    if (!body) {
      return '';
    }
    const stripped = body.replace(/^\[(APPROVED|CHANGES_REQUESTED|COMMENTED)\]\s*/, '');
    return stripped || 'Submitted formal review.';
  }
}
