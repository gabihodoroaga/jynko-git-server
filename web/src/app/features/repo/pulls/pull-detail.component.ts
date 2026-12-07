import { Component, OnInit, computed, inject, signal } from '@angular/core';
import { CommonModule } from '@angular/common';
import { FormsModule } from '@angular/forms';
import { ActivatedRoute, Router, RouterLink } from '@angular/router';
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
import { YokoIconComponent } from '../../../shared/ui/yoko-icon.component';
import {
  conflictAnchorId,
  conflictFallbackNote,
  conflictLineClass,
  conflictLineSign,
  conflictMarkerLabel,
  isMergeConflictReason,
  conflictSummary
} from '../../../shared/utils/conflict-view';
import { commitCountLabel, isCommitListTruncated } from '../../../shared/utils/pr-commits';
import { attributedLabel, attributedTitle, personLabel } from '../../../shared/utils/person';
import {
  ChangeStatus,
  ChangedFilesView,
  ChangedTreeRow,
  changeStatus,
  changeStatusLabel,
  changeStatusLetter,
  changedFileTreeRows,
  diffFileAnchorId,
  loadChangedFilesView,
  saveChangedFilesView,
  sortedChangedFiles
} from '../../../shared/utils/changed-files';

@Component({
  selector: 'app-pull-detail',
  standalone: true,
  imports: [CommonModule, FormsModule, RouterLink, MarkdownComponent, YokoIconComponent],
  template: `
    @if (loading()) {
      <div class="bg-white border-b border-line-soft px-3 py-2.5 text-xs text-ink-3">
        Loading pull request details…
      </div>
    } @else {
      @if (details(); as d) {
      <div>
        <!-- PR Title & Status Header -->
        <div class="bg-white border-b border-line-soft px-3 py-3 space-y-2">
          <div class="flex flex-col sm:flex-row sm:items-start justify-between gap-2 sm:gap-4">
            <div class="space-y-1 min-w-0">
              <div class="flex items-center flex-wrap gap-2">
                <span class="e-pill text-xs shrink-0"
                      [class]="d.pullRequest.status === 'open' ? 'e-pill-ok' : (d.pullRequest.status === 'merged' ? 'e-pill-merged' : 'e-pill-neutral')">
                  {{ d.pullRequest.status === 'open' ? 'Open' : (d.pullRequest.status === 'merged' ? 'Merged' : 'Closed') }}
                </span>
                <h1 class="text-base sm:text-lg font-semibold text-ink-1 break-words">
                  {{ d.pullRequest.title }} <span class="text-ink-3 font-normal font-mono">#{{ d.pullRequest.number }}</span>
                </h1>
              </div>
              <div class="text-xs text-ink-3 flex items-center flex-wrap gap-1.5 sm:gap-2">
                <span class="truncate max-w-full sm:max-w-[32rem]" data-testid="pr-author"
                      [title]="attributedTitle({ actorEmail: d.pullRequest.authorEmail, name: d.pullRequest.authorName, onBehalfOfEmail: d.pullRequest.onBehalfOfEmail })"><strong class="text-ink-1">{{ attributedLabel({ actorEmail: d.pullRequest.authorEmail, name: d.pullRequest.authorName, onBehalfOfEmail: d.pullRequest.onBehalfOfEmail }) }}</strong> wants to merge {{ d.commits?.length ?? 0 }} commit(s) into</span>
                <code class="font-mono px-2 py-0.5 rounded-sm bg-surface-chip text-ink-1 border border-line-soft">{{ shortRef(d.pullRequest.targetBranch) }}</code>
                <span>from</span>
                <code class="font-mono px-2 py-0.5 rounded-sm bg-surface-chip text-ink-1 border border-line-soft">{{ shortRef(d.pullRequest.sourceBranch) }}</code>
              </div>
            </div>

            @if (d.pullRequest.status === 'open') {
              <button type="button" (click)="onClosePR()"
                      class="e-btn e-btn-danger text-xs self-start sm:self-auto shrink-0">
                Close Pull Request
              </button>
            }
          </div>

          @if (d.pullRequest.description) {
            <div class="pt-3 border-t border-line-soft">
              <app-markdown data-testid="pr-description"
                            [source]="d.pullRequest.description"
                            [linkContext]="prLinkContext()"
                            [breaks]="true"></app-markdown>
            </div>
          }
        </div>

        @if (actionError()) {
          <div class="px-3 py-2 bg-[#FFF5F5] border-b border-[#FAD1D1] text-xs text-[#C92A2A]">
            {{ actionError() }}
          </div>
        }

        <!-- Merge Readiness, CODEOWNERS & Merge Execution Grid -->
        <div class="grid grid-cols-1 lg:grid-cols-3 gap-px bg-line-soft border-b border-line-soft">
          <!-- Left 2 Columns: Merge Readiness & CODEOWNERS -->
          <div class="lg:col-span-2 bg-white px-3 py-3 space-y-2.5">
            <div class="flex items-center justify-between gap-2">
              <h2 class="text-sm font-semibold text-ink-1">Merge readiness &amp; governance checks</h2>
              @if (d.pullRequest.status === 'merged') {
                <span class="e-pill e-pill-merged" data-testid="pr-merged-by"
                      [title]="attributedTitle({ actorEmail: d.pullRequest.mergedByEmail ?? '', name: d.pullRequest.mergedByName, onBehalfOfEmail: d.pullRequest.mergedOnBehalfOfEmail })">
                  Merged by {{ attributedLabel({ actorEmail: d.pullRequest.mergedByEmail ?? '', name: d.pullRequest.mergedByName, onBehalfOfEmail: d.pullRequest.mergedOnBehalfOfEmail }) }} ({{ d.pullRequest.mergeCommitSha?.slice(0, 8) }})
                </span>
              } @else if (d.readiness.canMerge) {
                <span class="e-pill e-pill-ok">
                  <app-yoko-icon name="check" [size]="14"></app-yoko-icon>
                  <span>Ready to merge</span>
                </span>
              } @else {
                <span class="e-pill e-pill-warn">
                  <app-yoko-icon name="warning" [size]="14"></app-yoko-icon>
                  <span>Merge blocked</span>
                </span>
              }
            </div>

            <div class="grid grid-cols-1 sm:grid-cols-3 gap-3 text-xs">
              <div class="p-3 rounded-md border"
                   [class]="(d.pullRequest.status === 'merged' || !d.readiness.hasConflicts) ? 'bg-[#EBFBEE] border-[#C7EFCF] text-[#2B8A3E]' : 'bg-[#FFF5F5] border-[#FAD1D1] text-[#C92A2A]'">
                <div class="font-semibold flex items-center gap-1.5">
                  <app-yoko-icon [name]="(d.pullRequest.status === 'merged' || !d.readiness.hasConflicts) ? 'check' : 'warning'" [size]="15"></app-yoko-icon>
                  <span>Three-way merge tree</span>
                </div>
                <div class="mt-0.5">
                  @if (d.pullRequest.status === 'merged') {
                    Merged cleanly into {{ shortRef(d.pullRequest.targetBranch) }}
                  } @else {
                    {{ !d.readiness.hasConflicts ? 'No conflicts detected' : 'Has merge conflicts' }}
                  }
                </div>
                @if (d.pullRequest.status === 'open' && d.conflicts?.length) {
                  <a [href]="'#pr-conflicts'" (click)="scrollToConflicts($event)"
                     data-testid="view-conflicts-link"
                     class="mt-1 inline-flex items-center gap-1 font-semibold underline underline-offset-2 hover:no-underline">
                    View {{ conflictSummary(d.conflicts) }}
                  </a>
                }
              </div>
              <div class="p-3 rounded-md border"
                   [class]="d.readiness.approvalsSatisfied ? 'bg-[#EBFBEE] border-[#C7EFCF] text-[#2B8A3E]' : 'bg-[#FFF9DB] border-[#F3DF99] text-[#8C5A00]'">
                <div class="font-semibold flex items-center gap-1.5">
                  <app-yoko-icon [name]="d.readiness.approvalsSatisfied ? 'check' : 'clock'" [size]="15"></app-yoko-icon>
                  <span>Peer approvals</span>
                </div>
                <div class="mt-0.5">{{ d.readiness.currentApprovals }} / {{ d.readiness.requiredApprovals }} required</div>
              </div>
              <div class="p-3 rounded-md border"
                   [class]="d.readiness.codeOwnersSatisfied ? 'bg-[#EBFBEE] border-[#C7EFCF] text-[#2B8A3E]' : 'bg-[#FFF9DB] border-[#F3DF99] text-[#8C5A00]'">
                <div class="font-semibold flex items-center gap-1.5">
                  <app-yoko-icon [name]="d.readiness.codeOwnersSatisfied ? 'check' : 'clock'" [size]="15"></app-yoko-icon>
                  <span>CODEOWNERS</span>
                </div>
                <div class="mt-0.5">{{ d.readiness.codeOwnersSatisfied ? 'Satisfied' : 'Awaiting codeowner review' }}</div>
              </div>
              @if (d.readiness.requirePassingBuild || d.readiness.buildStatus) {
                <div class="p-3 rounded-md border"
                     [class]="d.readiness.buildStatus === 'SUCCESS' ? 'bg-[#EBFBEE] border-[#C7EFCF] text-[#2B8A3E]' : (d.readiness.buildStatus === 'FAILURE' || d.readiness.buildStatus === 'INTERNAL_ERROR' || d.readiness.buildStatus === 'TIMEOUT' || d.readiness.buildStatus === 'CANCELLED') ? 'bg-[#FFF5F5] border-[#FAD1D1] text-[#C92A2A]' : 'bg-[#FFF9DB] border-[#F3DF99] text-[#8C5A00]'">
                  <div class="font-semibold flex items-center gap-1.5">
                    <app-yoko-icon [name]="d.readiness.buildStatus === 'SUCCESS' ? 'check' : (d.readiness.buildStatus === 'FAILURE' || d.readiness.buildStatus === 'INTERNAL_ERROR' || d.readiness.buildStatus === 'TIMEOUT' || d.readiness.buildStatus === 'CANCELLED') ? 'warning' : 'clock'" [size]="15"></app-yoko-icon>
                    <span>Cloud Build</span>
                  </div>
                  <div class="mt-0.5 flex items-center justify-between gap-2">
                    <span>{{ d.readiness.buildStatus || 'Pending' }}</span>
                    @if (d.readiness.buildLogUrl) {
                      <a [href]="d.readiness.buildLogUrl" target="_blank" rel="noopener noreferrer"
                         class="underline underline-offset-2 hover:no-underline">Logs</a>
                    }
                  </div>
                </div>
              }
            </div>

            @if (d.pullRequest.status === 'open' && d.readiness.hasConflicts) {
              <!-- GITS-28: explain how to resolve merge conflicts manually -->
              <div class="text-xs bg-[#FFF5F5] border border-[#FAD1D1] rounded-md p-3 space-y-2" data-testid="conflict-resolution-guide"
                   role="note" aria-labelledby="conflict-guide-heading">
                <div id="conflict-guide-heading" class="font-semibold text-[#C92A2A] flex items-center gap-1.5">
                  <app-yoko-icon name="warning" [size]="15"></app-yoko-icon>
                  <span>
                    This branch has conflicts with <code class="font-mono">{{ shortRef(d.pullRequest.targetBranch) }}</code>
                    that must be resolved manually
                  </span>
                </div>
                <p class="text-ink-2" data-testid="conflict-resolution-message">
                  Merge <code class="font-mono">{{ shortRef(d.pullRequest.targetBranch) }}</code> into
                  <code class="font-mono">{{ shortRef(d.pullRequest.sourceBranch) }}</code> on your machine, fix the conflicts,
                  then commit and push again:
                </p>
              </div>
            }

            @if (d.pullRequest.status === 'open' && otherBlockedReasons(d).length) {
              <ul class="text-xs text-[#C92A2A] bg-[#FFF5F5] border border-[#FAD1D1] rounded-md p-3 space-y-1 list-disc list-inside">
                @for (reason of otherBlockedReasons(d); track reason) {
                  <li>{{ reason }}</li>
                }
              </ul>
            }

            @if (d.readiness.codeOwnersEval.groups?.length) {
              <div class="space-y-1.5 pt-2 border-t border-line-soft">
                <div class="text-xs font-semibold text-ink-1">Matched CODEOWNERS rules</div>
                @for (grp of d.readiness.codeOwnersEval.groups; track grp.pattern) {
                  <div class="flex items-center justify-between text-xs p-2 rounded-md bg-surface-sub border border-line-soft">
                    <div>
                      <code class="font-mono font-semibold text-ink-1">{{ grp.pattern }}</code>
                      <span class="text-ink-3 ml-2">Owners: {{ grp.owners.join(', ') }}</span>
                    </div>
                    @if (grp.satisfied) {
                      <span class="text-[#2B8A3E] font-semibold">Approved by {{ grp.approvedBy }}</span>
                    } @else {
                      <span class="text-[#8C5A00] font-medium">Pending</span>
                    }
                  </div>
                }
              </div>
            }

            <!-- Merge Controls -->
            @if (d.pullRequest.status === 'open') {
              <div class="pt-3 border-t border-line-soft flex flex-wrap items-center gap-3">
                <button type="button" [disabled]="!d.readiness.canMerge || merging()" (click)="onMergePR()"
                        class="e-btn e-btn-primary text-xs shrink-0">
                  {{ merging() ? 'Merging…' : 'Merge Pull Request' }}
                </button>

                <div class="flex items-center flex-wrap gap-3 text-xs">
                  <select [(ngModel)]="mergeStrategy" class="e-select w-auto font-medium text-xs">
                    @if (d.repository.allowMergeCommit) {
                      <option value="merge">Create a merge commit (--no-ff)</option>
                    }
                    @if (d.repository.allowSquashMerge) {
                      <option value="squash">Squash and merge (single commit)</option>
                    }
                  </select>
                  <label class="inline-flex items-center space-x-1.5 text-ink-2 cursor-pointer">
                    <input type="checkbox" [(ngModel)]="deleteSourceBranch" />
                    <span>Delete source branch (<code class="font-mono">{{ shortRef(d.pullRequest.sourceBranch) }}</code>)</span>
                  </label>
                </div>
              </div>
            }
          </div>

          <!-- Right Column: Submit Review -->
          <div class="bg-white px-3 py-3 space-y-2.5">
            <h2 class="text-sm font-semibold text-ink-1">Peer reviews</h2>
            @if (d.pullRequest.status === 'open') {
              <form (ngSubmit)="onSubmitReview()" class="space-y-3 text-xs">
                <div>
                  <label class="block font-medium text-ink-1 mb-1">Verdict</label>
                  <select name="reviewState" [(ngModel)]="reviewState" class="e-select text-xs">
                    <option value="APPROVED">Approve (APPROVED)</option>
                    <option value="CHANGES_REQUESTED">Request changes (CHANGES_REQUESTED)</option>
                    <option value="COMMENTED">Comment only (COMMENTED)</option>
                  </select>
                </div>
                <div>
                  <label class="block font-medium text-ink-1 mb-1">Review summary</label>
                  <textarea name="reviewBody" [(ngModel)]="reviewBody" rows="3" placeholder="LGTM! Clean implementation."
                            class="e-textarea text-xs"></textarea>
                </div>
                <button type="submit" [disabled]="submittingReview()"
                        class="w-full e-btn e-btn-primary text-xs">
                  {{ submittingReview() ? 'Submitting…' : 'Submit review' }}
                </button>
              </form>
            } @else {
              <div class="p-3 rounded-md bg-surface-sub border border-line-soft text-xs text-ink-2">
                This pull request is <strong>{{ d.pullRequest.status }}</strong>. Formal review verdicts are locked.
              </div>
            }

            @if (d.reviews?.length) {
              <div class="pt-3 border-t border-line-soft space-y-2">
                <div class="text-xs font-semibold text-ink-1">Latest verdict by reviewer</div>
                @for (rev of d.reviews; track rev.reviewerEmail) {
                  <div class="p-2.5 rounded-md bg-surface-sub border border-line-soft text-xs">
                    <div class="flex items-center justify-between gap-2">
                      <span class="font-semibold text-ink-1 truncate" [title]="attributedTitle({ actorEmail: rev.reviewerEmail, name: rev.reviewerName, onBehalfOfEmail: rev.onBehalfOfEmail })">{{ attributedLabel({ actorEmail: rev.reviewerEmail, name: rev.reviewerName, onBehalfOfEmail: rev.onBehalfOfEmail }) }}</span>
                      <span class="e-pill text-[11px]"
                            [class]="rev.state === 'APPROVED' ? 'e-pill-ok' : (rev.state === 'CHANGES_REQUESTED' ? 'e-pill-err' : 'e-pill-neutral')">
                        {{ rev.state }}
                      </span>
                    </div>
                  </div>
                }
              </div>
            }
          </div>
        </div>

        <!-- GITS-26: Merge conflicts: conflicted files and both sides of every conflict region -->
        @if (d.pullRequest.status === 'open' && d.conflicts?.length) {
          <section id="pr-conflicts" data-testid="pr-conflicts" aria-labelledby="pr-conflicts-heading"
                   class="border-b border-line-soft scroll-mt-[var(--repo-sticky-top)]">
            <div class="flex flex-col sm:flex-row sm:items-center justify-between gap-2 text-xs px-3 py-2 bg-[#FFF5F5] border-b border-[#FAD1D1]">
              <h2 id="pr-conflicts-heading" class="font-semibold text-[#C92A2A] flex items-center gap-1.5">
                <app-yoko-icon name="warning" [size]="16"></app-yoko-icon>
                <span>Merge conflicts: {{ conflictSummary(d.conflicts) }}</span>
              </h2>
              <span class="text-ink-2">
                <code class="font-mono">{{ shortRef(d.pullRequest.sourceBranch) }}</code> cannot be merged cleanly into
                <code class="font-mono">{{ shortRef(d.pullRequest.targetBranch) }}</code>
              </span>
            </div>

            <!-- Conflicted files index -->
            <ul class="bg-white border-b border-line-soft divide-y divide-line-soft text-xs" data-testid="conflict-file-list">
              @for (cf of d.conflicts; track cf.path) {
                <li class="px-3 py-1.5 flex items-center justify-between gap-2">
                  <a [href]="'#' + conflictAnchorId(cf.path)" (click)="scrollToConflictFile($event, cf.path)"
                     class="font-mono text-accent-hover hover:underline break-all">{{ cf.path }}</a>
                  <span class="flex items-center gap-1.5 shrink-0">
                    @if (cf.conflictCount) {
                      <span class="text-ink-3">{{ cf.conflictCount }} {{ cf.conflictCount === 1 ? 'conflict' : 'conflicts' }}</span>
                    }
                    <span class="e-pill e-pill-err text-[11px]">{{ cf.status }}</span>
                  </span>
                </li>
              }
            </ul>

            @for (cf of d.conflicts; track cf.path; let cIdx = $index) {
              <div class="bg-white border-b border-line-soft overflow-hidden scroll-mt-[var(--repo-sticky-top)]"
                   data-testid="conflict-file"
                   [id]="conflictAnchorId(cf.path)">
                <div class="px-3 py-2 flex items-center justify-between gap-2 text-xs bg-surface-sub"
                     [class.border-b]="!collapsedConflicts().has(cf.path)"
                     [class.border-line-soft]="!collapsedConflicts().has(cf.path)">
                  <button type="button" (click)="toggleConflictCollapsed(cf.path)"
                          [attr.aria-expanded]="!collapsedConflicts().has(cf.path)"
                          [attr.aria-controls]="'conflict-body-' + cIdx"
                          data-testid="conflict-file-toggle"
                          class="flex items-center gap-2 min-w-0 text-left rounded-md px-1 -mx-1 py-0.5 hover:bg-surface-chip cursor-pointer">
                    <app-yoko-icon name="chevronDown" [size]="15" class="text-ink-2 transition-transform" [class.-rotate-90]="collapsedConflicts().has(cf.path)"></app-yoko-icon>
                    <span class="font-mono font-semibold break-all text-ink-1">{{ cf.path }}</span>
                  </button>
                  <span class="flex items-center gap-1.5 shrink-0">
                    @for (t of cf.types; track t) {
                      <span class="e-pill e-pill-neutral text-[11px] font-mono">{{ t }}</span>
                    }
                    <span class="e-pill e-pill-err text-[11px]">{{ cf.status }}</span>
                  </span>
                </div>

                @if (!collapsedConflicts().has(cf.path)) {
                  <div [id]="'conflict-body-' + cIdx">
                    @if (cf.messages.length) {
                      <ul class="px-3 py-2 text-xs text-ink-2 space-y-0.5 border-b border-line-soft" data-testid="conflict-messages">
                        @for (m of cf.messages; track m) {
                          <li class="font-mono break-all">{{ m }}</li>
                        }
                      </ul>
                    }

                    @if (cf.hunks.length) {
                      <div class="overflow-x-auto">
                        <table class="w-full text-left border-collapse font-mono text-xs" data-testid="conflict-hunks">
                          <tbody>
                            @for (h of cf.hunks; track h.startLine) {
                              <tr class="diff-line-hunk border-y border-line-soft">
                                <td colspan="3" class="py-1 px-3">Lines {{ h.startLine }}–{{ h.endLine }}</td>
                              </tr>
                              @for (ln of h.lines; track ln.number) {
                                @if (ln.kind === 'marker') {
                                  <tr class="conflict-line-marker" [attr.data-marker]="ln.marker" [attr.title]="ln.text">
                                    <td class="w-10 py-0.5 px-2 text-right select-none border-r border-line-soft">{{ ln.number }}</td>
                                    <td colspan="2" class="py-0.5 px-3 font-sans font-semibold">{{ conflictMarkerLabel(ln, d.pullRequest.targetBranch, d.pullRequest.sourceBranch) }}</td>
                                  </tr>
                                } @else {
                                  <tr [class]="conflictLineClass(ln.kind)" [attr.data-kind]="ln.kind">
                                    <td class="w-10 py-0.5 px-2 text-right select-none text-ink-3 border-r border-line-soft">{{ ln.number }}</td>
                                    <td class="w-5 py-0.5 text-center select-none text-ink-3">{{ conflictLineSign(ln.kind) }}</td>
                                    <td class="py-0.5 pr-3 whitespace-pre">{{ ln.text }}</td>
                                  </tr>
                                }
                              }
                            }
                          </tbody>
                        </table>
                      </div>
                      @if (cf.truncated) {
                        <div class="px-3 py-2 text-xs text-ink-3 border-t border-line-soft">Some conflicts are not shown because the file is too large.</div>
                      }
                    } @else {
                      <div class="px-3 py-3 text-xs text-ink-2">{{ conflictFallbackNote(cf) }}</div>
                    }
                  </div>
                }
              </div>
            }

          </section>
        }

        <!-- GITS-25: collapsible list of the commits in this pull request -->
        <section class="bg-white border-b border-line-soft" data-testid="pr-commits" aria-labelledby="pr-commits-heading">
          <h2 id="pr-commits-heading" class="m-0">
            <button type="button" (click)="commitsOpen.set(!commitsOpen())"
                    [attr.aria-expanded]="commitsOpen()"
                    aria-controls="pr-commits-body"
                    data-testid="pr-commits-toggle"
                    class="w-full px-3 py-2 flex items-center justify-between gap-2 text-xs bg-surface-sub hover:bg-surface-chip transition cursor-pointer"
                    [class.border-b]="commitsOpen()"
                    [class.border-line-soft]="commitsOpen()">
              <span class="flex items-center gap-2 font-semibold text-ink-1">
                <app-yoko-icon name="chevronDown" [size]="15" class="text-ink-2 transition-transform" [class.-rotate-90]="!commitsOpen()"></app-yoko-icon>
                <span>Commits</span>
                <span class="e-pill e-pill-neutral text-[11px]" data-testid="pr-commits-count">{{ d.commits?.length ?? 0 }}</span>
              </span>
              <span class="text-ink-3 font-medium">{{ commitsOpen() ? 'Hide' : 'Show' }} {{ commitCountLabel(d.commits?.length ?? 0) }}</span>
            </button>
          </h2>
          @if (commitsOpen()) {
            <div id="pr-commits-body" data-testid="pr-commits-body">
              @if (!d.commits?.length) {
                <div class="px-3 py-3 text-xs text-ink-3">No commits between {{ shortRef(d.pullRequest.targetBranch) }} and {{ shortRef(d.pullRequest.sourceBranch) }}.</div>
              } @else {
                <ol class="divide-y divide-line-soft">
                  @for (cm of d.commits; track cm.sha) {
                    <li class="px-3 py-2.5 flex items-start justify-between gap-3 hover:bg-surface-sub" data-testid="pr-commit-item">
                      <div class="min-w-0">
                        <a [routerLink]="['/r', owner(), repoName(), 'code', 'commit', cm.sha]" data-testid="pr-commit-link"
                           class="block text-sm font-medium text-ink-1 hover:text-accent-hover hover:underline break-words">{{ cm.subject }}</a>
                        <div class="text-xs text-ink-3 mt-0.5">
                          <span class="font-medium text-ink-2" data-testid="commit-author">{{ personLabel(cm.authorName, cm.authorEmail) }}</span>
                          committed {{ cm.committedAt | date:'medium' }}
                        </div>
                      </div>
                      <a [routerLink]="['/r', owner(), repoName(), 'code', 'commit', cm.sha]" [title]="'View commit ' + cm.sha"
                         class="shrink-0 font-mono text-[11px] px-2 py-0.5 rounded-sm bg-surface-chip text-ink-2 hover:text-accent-hover border border-line-soft">{{ cm.shortSha }}</a>
                    </li>
                  }
                </ol>
                @if (isCommitListTruncated(d.commits!.length)) {
                  <div class="px-3 py-2 text-xs text-ink-3 border-t border-line-soft">Showing the latest {{ d.commits!.length }} commits.</div>
                }
              }
            </div>
          }
        </section>

        <!-- Unified Diff with Interactive Inline Commenting -->
        <div>
          <div class="flex flex-col sm:flex-row sm:items-center justify-between gap-2 text-xs px-3 py-2 bg-surface-sub border-b border-line-soft">
            <span class="font-semibold text-ink-1">
              Files changed ({{ d.diff.totalFiles }} files:
              <span class="font-mono text-[#2B8A3E]">+{{ d.diff.totalAdditions }}</span> /
              <span class="font-mono text-[#C92A2A]">-{{ d.diff.totalDeletions }}</span>)
              — Select a line, then click <code class="font-mono px-1.5 py-0.5 rounded-sm bg-accent-wash text-accent-hover border border-accent-line">+</code> to comment inline
            </span>
            @if (d.diff.files.length) {
              <div class="flex items-center gap-2 shrink-0" data-testid="diff-review-toolbar">
                <span class="flex items-center gap-1.5 text-ink-2" aria-live="polite">
                  <span class="w-16 h-1.5 rounded-full bg-surface-chip overflow-hidden" aria-hidden="true">
                    <span class="block h-full bg-[#2B8A3E] transition-all"
                          [style.width.%]="(viewedCount() / d.diff.files.length) * 100"></span>
                  </span>
                  <span data-testid="viewed-count">{{ viewedCount() }} / {{ d.diff.files.length }} viewed</span>
                </span>
                <button type="button" (click)="expandAllFiles()" class="e-btn-row">
                  Expand all
                </button>
                <button type="button" (click)="collapseAllFiles()" class="e-btn-row">
                  Collapse all
                </button>
              </div>
            }
          </div>

          <!-- GITS-10: changed files panel (left, tree/list) + continuous diff panel (right) -->
          <div class="lg:grid lg:grid-cols-[minmax(220px,300px)_minmax(0,1fr)]" data-testid="pr-files-layout">
            @if (d.diff.files.length) {
              <aside class="bg-white border-b lg:border-b-0 lg:border-r border-line-soft lg:sticky lg:top-[var(--repo-sticky-top)] lg:self-start lg:max-h-[calc(100dvh-var(--repo-sticky-top))] flex flex-col min-h-0"
                     aria-label="Changed files"
                     data-testid="pr-file-panel">
                <div class="px-3 py-1.5 flex items-center justify-between gap-2 border-b border-line-soft bg-surface-sub">
                  <button type="button" (click)="filesPanelOpen.set(!filesPanelOpen())"
                          [attr.aria-expanded]="filesPanelOpen()"
                          aria-controls="pr-file-nav"
                          data-testid="pr-file-panel-toggle"
                          class="lg:hidden flex items-center gap-1.5 text-xs font-semibold text-ink-1 cursor-pointer">
                    <app-yoko-icon name="chevronDown" [size]="15" class="text-ink-2 transition-transform" [class.-rotate-90]="!filesPanelOpen()"></app-yoko-icon>
                    <span>Changed files</span>
                    <span class="e-pill e-pill-neutral text-[11px]">{{ d.diff.files.length }}</span>
                  </button>
                  <span class="hidden lg:flex items-center gap-1.5 text-xs font-semibold text-ink-1">
                    <span>Changed files</span>
                    <span class="e-pill e-pill-neutral text-[11px]">{{ d.diff.files.length }}</span>
                  </span>
                  <div role="group" aria-label="File list view" class="e-seg" data-testid="pr-file-view-switch">
                    <button type="button" class="e-seg-btn" title="Show as tree" aria-label="Show as tree"
                            data-testid="pr-file-view-tree"
                            [attr.aria-pressed]="filesView() === 'tree'"
                            (click)="setFilesView('tree')">
                      <app-yoko-icon name="folder" [size]="14"></app-yoko-icon>
                    </button>
                    <button type="button" class="e-seg-btn" title="Show as list" aria-label="Show as list"
                            data-testid="pr-file-view-list"
                            [attr.aria-pressed]="filesView() === 'list'"
                            (click)="setFilesView('list')">
                      <app-yoko-icon name="list" [size]="14"></app-yoko-icon>
                    </button>
                  </div>
                </div>

                <nav id="pr-file-nav" aria-label="Changed files" data-testid="pr-file-nav"
                     class="lg:block overflow-y-auto min-h-0 py-1 text-[13px] select-none max-h-[50dvh] lg:max-h-none"
                     [class.hidden]="!filesPanelOpen()">
                  <ul>
                    @if (filesView() === 'tree') {
                      @for (row of changedTreeRows(); track row.kind + ':' + row.path) {
                        <li>
                          @if (row.kind === 'dir') {
                            <button type="button" (click)="toggleTreeDir(row.path)"
                                    [attr.aria-expanded]="row.expanded"
                                    [title]="row.path"
                                    data-testid="pr-file-dir"
                                    class="w-full flex items-center gap-1 pr-2 py-1 rounded-md text-left text-ink-2 hover:bg-surface-sub cursor-pointer"
                                    [style.padding-left.px]="8 + row.depth * 14">
                              <app-yoko-icon name="chevronRight" [size]="14" class="shrink-0 transition-transform" [class.rotate-90]="row.expanded"></app-yoko-icon>
                              <app-yoko-icon [name]="row.expanded ? 'folderOpen' : 'folder'" [size]="16" class="shrink-0 text-accent-hover"></app-yoko-icon>
                              <span class="truncate">{{ row.name }}</span>
                            </button>
                          } @else {
                            <ng-container *ngTemplateOutlet="fileRow; context: { $implicit: row.file, label: row.name, indent: 8 + row.depth * 14 + 18 }"></ng-container>
                          }
                        </li>
                      }
                    } @else {
                      @for (f of changedFilesList(); track f.displayPath) {
                        <li>
                          <ng-container *ngTemplateOutlet="fileRow; context: { $implicit: f, label: f.displayPath, indent: 8 }"></ng-container>
                        </li>
                      }
                    }
                  </ul>
                </nav>

                <ng-template #fileRow let-f let-label="label" let-indent="indent">
                  <button type="button" (click)="selectChangedFile(f.displayPath)"
                          [attr.aria-current]="selectedDiffPath() === f.displayPath ? 'true' : null"
                          [attr.data-path]="f.displayPath"
                          [title]="f.displayPath + ' (' + changeStatusLabel(changeStatus(f)) + ')'"
                          data-testid="pr-file-item"
                          class="w-full flex items-center gap-1.5 pr-2 py-1 rounded-md text-left hover:bg-surface-sub cursor-pointer"
                          [class.bg-accent-wash]="selectedDiffPath() === f.displayPath"
                          [style.padding-left.px]="indent">
                    <span class="w-4 shrink-0 text-center font-mono text-[11px] font-semibold"
                          [class]="changeStatusClass(changeStatus(f))"
                          [attr.aria-label]="changeStatusLabel(changeStatus(f))">{{ changeStatusLetter(changeStatus(f)) }}</span>
                    <span class="flex-1 min-w-0 truncate font-mono text-xs"
                          [class.line-through]="changeStatus(f) === 'deleted'"
                          [class.text-ink-3]="viewedPaths().has(f.displayPath)"
                          [class.text-ink-1]="!viewedPaths().has(f.displayPath)">{{ label }}</span>
                    @if (viewedPaths().has(f.displayPath)) {
                      <app-yoko-icon name="check" [size]="14" class="shrink-0 text-[#2B8A3E]" title="Viewed"></app-yoko-icon>
                    }
                    <span class="shrink-0 font-mono text-[11px] text-[#2B8A3E]">+{{ f.additions }}</span>
                    <span class="shrink-0 font-mono text-[11px] text-[#C92A2A]">-{{ f.deletions }}</span>
                  </button>
                </ng-template>
              </aside>
            }

            <div class="min-w-0" data-testid="pr-diff-panel">
            @for (file of d.diff.files; track file.displayPath; let fileIdx = $index) {
              <div class="bg-white border-b border-line-soft overflow-hidden scroll-mt-[var(--repo-sticky-top)]"
                   data-testid="diff-file"
                   [id]="diffFileAnchorId(file.displayPath)"
                   [attr.data-viewed]="viewedPaths().has(file.displayPath)"
                   [attr.data-collapsed]="collapsedFiles().has(file.displayPath)">
                <div class="px-3 py-2 flex items-center justify-between gap-2 text-xs"
                     [class]="collapsedFiles().has(file.displayPath) ? 'bg-surface-sub' : 'bg-surface-sub border-b border-line-soft'">
                  <button type="button" (click)="toggleFileCollapsed(file.displayPath)"
                          [attr.aria-expanded]="!collapsedFiles().has(file.displayPath)"
                          [attr.aria-controls]="'diff-file-body-' + fileIdx"
                          [title]="collapsedFiles().has(file.displayPath) ? 'Expand file diff' : 'Collapse file diff'"
                          data-testid="diff-file-toggle"
                          class="flex items-center gap-2 min-w-0 text-left rounded-md px-1 -mx-1 py-0.5 hover:bg-surface-chip cursor-pointer">
                    <app-yoko-icon name="chevronDown" [size]="15" class="text-ink-2 transition-transform" [class.-rotate-90]="collapsedFiles().has(file.displayPath)"></app-yoko-icon>
                    <span class="font-mono font-semibold break-all"
                          [class]="viewedPaths().has(file.displayPath) ? 'text-ink-3' : 'text-ink-1'">{{ file.displayPath }}</span>
                  </button>
                  <div class="flex items-center gap-2 sm:gap-3 shrink-0">
                    <span class="font-mono space-x-2">
                      <span class="text-[#2B8A3E] font-medium">+{{ file.additions }}</span>
                      <span class="text-[#C92A2A] font-medium">-{{ file.deletions }}</span>
                    </span>
                    <label class="flex items-center gap-1.5 px-2 py-1 rounded-md border cursor-pointer select-none font-medium transition"
                           [class]="viewedPaths().has(file.displayPath) ? 'bg-accent-wash border-accent-line text-accent-hover' : 'bg-white border-line text-ink-2 hover:bg-surface-sub'">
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
                  <table class="w-full text-left border-collapse font-mono text-xs">
                    <tbody>
                      @for (hunk of file.hunks; track hunk.header) {
                        <tr class="diff-line-hunk border-y border-line-soft">
                          <td colspan="4" class="py-1 px-3">{{ hunk.header }}</td>
                        </tr>
                        @for (line of hunk.lines; track line.anchorId) {
                          <tr (click)="selectLine(file.displayPath, line)"
                              [class.is-selected]="isLineSelected(file.displayPath, line)"
                              [attr.aria-selected]="isLineSelected(file.displayPath, line)"
                              [class]="'diff-line-row group ' + (line.type === 'add' ? 'diff-line-add' : (line.type === 'del' ? 'diff-line-del' : 'diff-line-ctx hover:bg-surface-sub'))">
                            <td class="w-8 py-0.5 px-1 text-center select-none border-r border-line-soft">
                              <button type="button" (click)="$event.stopPropagation(); openInlineCommentBox(file.displayPath, line)"
                                      title="Add inline comment"
                                      class="inline-comment-btn w-5 h-5 rounded-sm bg-accent hover:bg-accent-hover text-white font-bold text-xs cursor-pointer">
                                +
                              </button>
                            </td>
                            <td class="w-10 py-0.5 px-2 text-right select-none text-ink-3 border-r border-line-soft">{{ line.oldLine || '' }}</td>
                            <td class="w-10 py-0.5 px-2 text-right select-none text-ink-3 border-r border-line-soft">{{ line.newLine || '' }}</td>
                            <td class="py-0.5 px-3 whitespace-pre"><span class="select-none text-ink-3 mr-2">{{ line.prefix }}</span>{{ line.content }}</td>
                          </tr>

                          <!-- Existing Inline Comments on this Line -->
                          @if (line.comments?.length) {
                            <tr class="bg-surface-sub border-y border-line-soft font-sans">
                              <td colspan="4" class="p-3 space-y-2">
                                @for (c of line.comments; track c.id) {
                                  <div class="p-3 rounded-md bg-white border border-line max-w-2xl">
                                    <div class="flex items-center justify-between text-[11px] text-ink-3 mb-1">
                                      <strong class="text-ink-1" [title]="attributedTitle({ actorEmail: c.authorEmail, name: c.authorName, onBehalfOfEmail: c.onBehalfOfEmail })">{{ attributedLabel({ actorEmail: c.authorEmail, name: c.authorName, onBehalfOfEmail: c.onBehalfOfEmail }) }}</strong>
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
                            <tr class="bg-accent-wash border-y border-accent-line font-sans">
                              <td colspan="4" class="p-3">
                                <form (ngSubmit)="submitInlineComment(file.displayPath, line)" class="max-w-2xl space-y-2">
                                  <div class="text-xs font-medium text-ink-1">
                                    Comment on <code class="font-mono">{{ file.displayPath }}</code> line {{ lineNumber(line) }} ({{ line.side }})
                                  </div>
                                  <textarea name="inlineBody" [(ngModel)]="inlineCommentBody" rows="2" required
                                            placeholder="Write an inline code review comment…"
                                            class="e-textarea text-xs"></textarea>
                                  <div class="flex items-center space-x-2">
                                    <button type="submit" class="e-btn e-btn-primary text-xs">
                                      Add inline comment
                                    </button>
                                    <button type="button" (click)="activeInlineKey.set('')" class="e-btn e-btn-outline text-xs">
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
          </div>
        </div>

        <!-- General Pull Request Discussion -->
        <div class="bg-white border-b border-line-soft px-3 py-3 space-y-2.5">
          <h3 class="text-sm font-semibold text-ink-1">General discussion ({{ d.generalComments?.length || 0 }})</h3>

          @if (d.generalComments?.length) {
            <div class="space-y-3">
              @for (cm of d.generalComments; track cm.id) {
                <div class="p-3.5 rounded-md bg-surface-sub border border-line-soft text-xs">
                  <div class="flex items-center justify-between text-ink-3 mb-1">
                    <div class="flex items-center space-x-2">
                      <strong class="text-ink-1" [title]="attributedTitle({ actorEmail: cm.authorEmail, name: cm.authorName, onBehalfOfEmail: cm.onBehalfOfEmail })">{{ attributedLabel({ actorEmail: cm.authorEmail, name: cm.authorName, onBehalfOfEmail: cm.onBehalfOfEmail }) }}</strong>
                      @if (reviewBadge(cm.body); as badge) {
                        <span class="e-pill text-[11px]"
                              [class]="badge === 'APPROVED' ? 'e-pill-ok' : (badge === 'CHANGES_REQUESTED' ? 'e-pill-err' : 'e-pill-neutral')">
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
                      placeholder="Leave a general comment on this pull request…"
                      class="e-textarea text-sm"></textarea>
            <div class="flex justify-end">
              <button type="submit" class="e-btn e-btn-primary text-xs">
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
  /** GITS-32: "Name <email>" author display. */
  readonly attributedLabel = attributedLabel;
  readonly attributedTitle = attributedTitle;
  readonly personLabel = personLabel;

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

  /** GITS-26: conflicted files whose conflict view is collapsed (all expanded by default). */
  readonly collapsedConflicts = signal<ReadonlySet<string>>(new Set<string>());
  readonly conflictSummary = conflictSummary;
  readonly conflictAnchorId = conflictAnchorId;
  readonly conflictMarkerLabel = conflictMarkerLabel;
  readonly conflictLineClass = conflictLineClass;
  readonly conflictLineSign = conflictLineSign;
  readonly conflictFallbackNote = conflictFallbackNote;
  /** GITS-10: changed files panel (tree/list), mobile toggle, collapsed tree dirs and selected file. */
  readonly filesView = signal<ChangedFilesView>('tree');
  readonly filesPanelOpen = signal<boolean>(false);
  readonly collapsedTreeDirs = signal<ReadonlySet<string>>(new Set<string>());
  readonly selectedDiffPath = signal<string>('');
  readonly changedTreeRows = computed<ChangedTreeRow<FileDiff>[]>(() =>
    changedFileTreeRows(this.details()?.diff?.files ?? [], this.collapsedTreeDirs())
  );
  readonly changedFilesList = computed<FileDiff[]>(() => sortedChangedFiles(this.details()?.diff?.files ?? []));
  readonly diffFileAnchorId = diffFileAnchorId;
  readonly changeStatus = changeStatus;
  readonly changeStatusLetter = changeStatusLetter;
  readonly changeStatusLabel = changeStatusLabel;

  /** GITS-25: commit list panel (collapsed by default). */
  readonly commitsOpen = signal<boolean>(false);
  readonly commitCountLabel = commitCountLabel;
  readonly isCommitListTruncated = isCommitListTruncated;

  readonly activeInlineKey = signal<string>('');
  /** Key of the diff line currently selected (tapped/clicked); controls add-comment button visibility. */
  readonly selectedLineKey = signal<string>('');
  inlineCommentBody = '';
  generalCommentBody = '';

  ngOnInit(): void {
    this.filesView.set(loadChangedFilesView(this.browserStorage()));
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

  /** GITS-10: switch the changed files panel between tree and list (remembered per browser). */
  setFilesView(view: ChangedFilesView): void {
    this.filesView.set(view);
    saveChangedFilesView(this.browserStorage(), view);
  }

  toggleTreeDir(path: string): void {
    const next = new Set(this.collapsedTreeDirs());
    if (next.has(path)) {
      next.delete(path);
    } else {
      next.add(path);
    }
    this.collapsedTreeDirs.set(next);
  }

  changeStatusClass(status: ChangeStatus): string {
    switch (status) {
      case 'added':
        return 'text-[#2B8A3E]';
      case 'deleted':
        return 'text-[#C92A2A]';
      case 'renamed':
        return 'text-[#8C5A00]';
      default:
        return 'text-accent-hover';
    }
  }

  /** GITS-10: scroll the diff panel to `path` (expanding its diff if it was collapsed, e.g. viewed). */
  selectChangedFile(path: string): void {
    this.selectedDiffPath.set(path);
    if (this.collapsedFiles().has(path)) {
      this.setCollapsed(path, false);
    }
    this.filesPanelOpen.set(false);
    // Wait for the expanded diff (and the closed mobile panel) to render before scrolling.
    setTimeout(() => {
      document.getElementById(diffFileAnchorId(path))?.scrollIntoView({ behavior: 'smooth', block: 'start' });
    }, 0);
  }

  /** GITS-26: expand/collapse a conflicted file's conflict view. */
  toggleConflictCollapsed(path: string): void {
    const next = new Set(this.collapsedConflicts());
    if (next.has(path)) {
      next.delete(path);
    } else {
      next.add(path);
    }
    this.collapsedConflicts.set(next);
  }

  /** GITS-28: blocked reasons other than merge conflicts (those get the step-by-step guide). */
  otherBlockedReasons(d: PRDetailsResponse): string[] {
    const reasons = d.readiness.blockedReasons ?? [];
    return d.readiness.hasConflicts ? reasons.filter((r) => !isMergeConflictReason(r)) : reasons;
  }

  scrollToConflicts(event: Event): void {
    event.preventDefault();
    document.getElementById('pr-conflicts')?.scrollIntoView({ behavior: 'smooth', block: 'start' });
  }

  scrollToConflictFile(event: Event, path: string): void {
    event.preventDefault();
    if (this.collapsedConflicts().has(path)) {
      this.toggleConflictCollapsed(path);
    }
    document.getElementById(conflictAnchorId(path))?.scrollIntoView({ behavior: 'smooth', block: 'start' });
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
