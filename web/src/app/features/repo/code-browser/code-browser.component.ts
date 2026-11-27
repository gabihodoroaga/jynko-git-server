import { Component, DestroyRef, OnInit, computed, inject, signal } from '@angular/core';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { CommonModule } from '@angular/common';
import { FormsModule } from '@angular/forms';
import { ActivatedRoute, Router, RouterLink } from '@angular/router';
import { combineLatest, of } from 'rxjs';
import { ApiService } from '../../../core/services/api.service';
import { RepoContextService } from '../../../core/services/repo-context.service';
import { BlobResponse, BranchItem, CommitInfo, TreeEntry } from '../../../core/models/api.models';
import {
  BranchSelectComponent,
  sortBranchesDefaultFirst
} from '../../../shared/components/branch-select.component';
import { RepoQuickstartComponent } from '../repo-quickstart.component';
import { FileTreeComponent } from '../../../shared/components/file-tree.component';
import { FileTreeEntry } from '../../../shared/utils/file-tree';

@Component({
  selector: 'app-code-browser',
  standalone: true,
  imports: [CommonModule, FormsModule, RouterLink, BranchSelectComponent, RepoQuickstartComponent, FileTreeComponent],
  template: `
    <div class="space-y-4">
      <!-- Branch Selector, Breadcrumbs & Compare Shortcut -->
      <div class="bg-white border border-slate-200 rounded-xl p-3 sm:p-3.5 shadow-xs flex flex-col sm:flex-row sm:items-center justify-between gap-3">
        <div class="flex flex-wrap items-center gap-2 sm:gap-2.5">
          <!-- Styled Branch Selector (default branch always first, supports '/' in branch names) -->
          <div class="flex items-center space-x-1.5 sm:space-x-2">
            <label id="code-branch-label" for="code-branch-select" class="text-xs font-medium text-slate-600">Branch:</label>
            <app-branch-select
              buttonId="code-branch-select"
              ariaLabelledBy="code-branch-label"
              headerLabel="Switch branch"
              [branches]="branches()"
              [value]="activeBranchValue()"
              (valueChange)="onSwitchBranch($event)">
            </app-branch-select>
          </div>

          <!-- Path Breadcrumbs -->
          <div class="flex items-center flex-wrap gap-1 text-xs code-font pl-2 border-l border-slate-200">
            <button type="button" (click)="navigateToTree('')"
                    class="px-2 py-1 rounded hover:bg-slate-100 text-sky-600 font-semibold cursor-pointer">
              {{ repoName() }}
            </button>
            @for (crumb of breadcrumbs(); track crumb.fullPath; let last = $last) {
              <span class="text-slate-400" aria-hidden="true">/</span>
              @if (last && viewMode() === 'blob') {
                <span class="px-2 py-1 text-slate-900 font-semibold truncate max-w-[150px]">{{ crumb.name }}</span>
              } @else {
                <button type="button" (click)="navigateToTree(crumb.fullPath)"
                        class="px-2 py-1 rounded hover:bg-slate-100 text-sky-600 font-medium cursor-pointer truncate max-w-[150px]">
                  {{ crumb.name }}
                </button>
              }
            }
          </div>
        </div>

        <div class="flex items-center space-x-2 text-xs">
          <button type="button" (click)="toggleCommitsPanel()"
                  [attr.aria-expanded]="showCommits()"
                  class="flex-1 sm:flex-none text-center px-3 py-1.5 rounded-lg bg-slate-100 hover:bg-slate-200 text-slate-700 font-medium transition cursor-pointer">
            {{ showCommits() ? 'Hide Commits' : 'Commits' }}
          </button>
          <a [routerLink]="['/r', owner(), repoName(), 'compare']"
             [queryParams]="currentRef() ? { head: currentRef() } : {}"
             class="flex-1 sm:flex-none text-center px-3 py-1.5 rounded-lg bg-sky-600 hover:bg-sky-500 text-white font-medium transition">
            Compare / Open PR
          </a>
        </div>
      </div>

      <!--
        GITS-11/GITS-12: file tree (left) + file viewer (right).
        On large screens both panes are exactly one viewport tall (minus the sticky app header)
        and scroll independently, so the browser and the viewer always have the same height.
      -->
      <div [class]="showSidebar() ? 'grid gap-4 lg:grid-cols-[minmax(220px,300px)_minmax(0,1fr)] lg:h-[calc(100dvh-6rem)] lg:min-h-[24rem]' : ''"
           data-testid="code-panes">
        @if (showSidebar()) {
          <aside class="bg-white border border-slate-200 rounded-xl shadow-xs overflow-hidden flex flex-col lg:h-full lg:min-h-0"
                 data-testid="file-tree-panel">
            <button type="button" (click)="treeOpenOnMobile.set(!treeOpenOnMobile())"
                    [attr.aria-expanded]="treeOpenOnMobile()"
                    aria-controls="file-tree-body"
                    class="lg:hidden w-full px-3 py-2.5 flex items-center justify-between text-xs font-semibold text-slate-700 bg-slate-50 cursor-pointer">
              <span>📁 Browse files</span>
              <span aria-hidden="true">{{ treeOpenOnMobile() ? '▲' : '▼' }}</span>
            </button>
            <div class="hidden lg:block shrink-0 px-3 py-2.5 bg-slate-50 border-b border-slate-200 text-xs font-semibold text-slate-700">
              Files
            </div>
            <div id="file-tree-body"
                 data-testid="file-tree-scroll"
                 class="lg:block lg:flex-1 lg:min-h-0 overflow-y-auto max-h-[60vh] lg:max-h-none px-1.5"
                 [class.hidden]="!treeOpenOnMobile()">
              <app-file-tree
                [owner]="owner()"
                [repo]="repoName()"
                [ref]="activeBranchValue()"
                [selectedPath]="currentPath()"
                [selectedIsDir]="viewMode() !== 'blob'"
                [knownListing]="knownListing()"
                (openEntry)="onTreeOpen($event)">
              </app-file-tree>
            </div>
          </aside>
        }

        <section [class]="showSidebar() ? 'min-w-0 flex flex-col gap-4 lg:h-full lg:min-h-0' : 'min-w-0 space-y-4'"
                 aria-label="File viewer"
                 data-testid="file-viewer-panel">
          <!-- Latest Commit Banner -->
          @if (latestCommit(); as c) {
            <div class="shrink-0 bg-white border border-slate-200 rounded-xl px-3.5 sm:px-4 py-2.5 shadow-2xs flex flex-col sm:flex-row sm:items-center justify-between gap-1.5 text-xs">
              <div class="flex items-center space-x-2 truncate">
                <span class="font-semibold text-slate-800 shrink-0">{{ c.authorName }}</span>
                <span class="text-slate-600 truncate">{{ c.subject }}</span>
              </div>
              <div class="flex items-center space-x-2 sm:space-x-3 text-slate-500 shrink-0">
                <span class="code-font px-2 py-0.5 rounded bg-slate-100 text-slate-700 border border-slate-200 text-[11px]">{{ c.shortSha }}</span>
                <span class="text-[11px]">{{ c.committedAt | date:'mediumDate' }}</span>
              </div>
            </div>
          }

          <!-- Collapsible Commit History Panel -->
          @if (showCommits()) {
            <div class="shrink-0 bg-white border border-slate-200 rounded-xl overflow-hidden shadow-xs">
              <div class="px-4 py-2.5 bg-slate-50 border-b border-slate-200 flex items-center justify-between text-xs font-semibold text-slate-700">
                <span>Recent Commits on <code class="code-font text-sky-700">{{ currentRef() }}</code></span>
                <span class="text-slate-500">{{ commits().length }} commits</span>
              </div>
              <div class="divide-y divide-slate-200 max-h-60 overflow-y-auto">
                @for (cm of commits(); track cm.sha) {
                  <div class="px-4 py-2.5 flex items-center justify-between text-xs hover:bg-slate-50">
                    <div>
                      <div class="font-medium text-slate-900">{{ cm.subject }}</div>
                      <div class="text-slate-500">{{ cm.authorName }} &lt;{{ cm.authorEmail }}&gt; • {{ cm.committedAt | date:'medium' }}</div>
                    </div>
                    <code class="code-font px-2 py-0.5 rounded bg-slate-100 text-slate-700 border border-slate-200">{{ cm.shortSha }}</code>
                  </div>
                }
              </div>
            </div>
          }

          @if (loading()) {
            <div class="lg:flex-1 bg-white border border-slate-200 rounded-xl p-8 text-center text-sm text-slate-500">
              Loading repository contents...
            </div>
          } @else if (viewMode() === 'blob' && blobData()) {
            @if (blobData(); as blob) {
            <!-- File Blob Viewer -->
            <div class="bg-white border border-slate-200 rounded-xl overflow-hidden shadow-xs flex flex-col lg:flex-1 lg:min-h-0"
                 data-testid="file-viewer">
              <div class="shrink-0 px-4 py-2.5 bg-slate-50 border-b border-slate-200 flex items-center justify-between gap-3 text-xs">
                <span class="code-font font-semibold text-slate-900 truncate min-w-0" [title]="blob.path">{{ blob.path }}</span>
                <span class="text-slate-500 code-font shrink-0">{{ blob.lines?.length ?? 0 }} lines • {{ blob.size }} bytes</span>
              </div>
              <div class="overflow-auto lg:flex-1 lg:min-h-0" data-testid="file-viewer-scroll">
                <table class="w-full text-left border-collapse code-font text-xs">
                  <tbody>
                    @for (line of blob.lines ?? []; track line.number) {
                      <tr class="hover:bg-sky-50/50">
                        <td class="w-12 py-0.5 px-3 text-right select-none text-slate-400 bg-slate-50 border-r border-slate-200">{{ line.number }}</td>
                        <td class="py-0.5 px-4 whitespace-pre text-slate-800">{{ line.text }}</td>
                      </tr>
                    }
                  </tbody>
                </table>
              </div>
            </div>
            }
          } @else if (entries().length === 0 && !hasRealBranches()) {
            <!-- Empty Repo Quickstart Instructions -->
            <app-repo-quickstart [owner]="owner()" [repo]="repoName()" [defaultBranch]="defaultBranchName()"></app-repo-quickstart>
          } @else if (entries().length === 0) {
            @if (!latestCommit()) {
              <div role="alert" class="bg-amber-50 border border-amber-200 rounded-xl p-6 text-center space-y-3">
                <p class="text-sm font-medium text-amber-900">
                  Branch <code class="code-font px-1.5 py-0.5 rounded bg-white border border-amber-200">{{ currentRef() }}</code> was not found in this repository.
                </p>
                <div>
                  <button type="button" (click)="onSwitchBranch(defaultBranchName())"
                          class="px-3.5 py-1.5 rounded-lg bg-sky-600 hover:bg-sky-500 text-white text-xs font-semibold transition cursor-pointer">
                    Switch to {{ defaultBranchName() }}
                  </button>
                </div>
              </div>
            } @else {
              <div class="lg:flex-1 bg-white border border-slate-200 rounded-xl p-8 text-center text-sm text-slate-500">
                This directory has no files.
              </div>
            }
          } @else {
            <!-- Directory listing -->
            <div class="bg-white border border-slate-200 rounded-xl overflow-hidden shadow-xs flex flex-col lg:flex-1 lg:min-h-0"
                 data-testid="file-viewer">
              <div class="table-scroll-container overflow-y-auto lg:flex-1 lg:min-h-0" data-testid="file-viewer-scroll">
                <table class="w-full text-left border-collapse text-sm responsive-data-table">
                  <thead class="sticky top-0 z-10">
                    <tr class="border-b border-slate-200 text-xs text-slate-500 bg-slate-50">
                      <th scope="col" class="py-2.5 px-4 font-medium">Name</th>
                      <th scope="col" class="py-2.5 px-4 font-medium">Type</th>
                      <th scope="col" class="py-2.5 px-4 font-medium text-right">Object SHA</th>
                    </tr>
                  </thead>
                  <tbody class="divide-y divide-slate-200">
                    @if (currentPath()) {
                      <tr class="hover:bg-slate-50 cursor-pointer" (click)="navigateToParentDir()">
                        <td colspan="3" class="py-2.5 px-4 text-sky-600 font-medium code-font text-xs">.. (Parent directory)</td>
                      </tr>
                    }
                    @for (entry of entries(); track entry.path) {
                      <tr class="hover:bg-slate-50 cursor-pointer" (click)="onOpenEntry(entry)">
                        <td data-label="Name" class="py-2.5 px-4 font-medium">
                          <div class="flex items-center space-x-2">
                            @if (entry.type === 'tree') {
                              <span class="text-sky-500" aria-hidden="true">📁</span>
                              <span class="text-sky-700 hover:underline">{{ entry.name }}/</span>
                            } @else {
                              <span class="text-slate-400" aria-hidden="true">📄</span>
                              <span class="text-slate-800 hover:text-sky-600 hover:underline">{{ entry.name }}</span>
                            }
                          </div>
                        </td>
                        <td data-label="Type" class="py-2.5 px-4 text-xs text-slate-500">{{ entry.type === 'tree' ? 'Directory' : (entry.size + ' B') }}</td>
                        <td data-label="SHA" class="py-2.5 px-4 text-right text-xs code-font text-slate-400">{{ entry.sha.slice(0, 8) }}</td>
                      </tr>
                    }
                  </tbody>
                </table>
              </div>
            </div>
          }
        </section>
      </div>
    </div>
  `
})
export class CodeBrowserComponent implements OnInit {
  private readonly destroyRef = inject(DestroyRef);
  private readonly route = inject(ActivatedRoute);
  private readonly router = inject(Router);
  private readonly api = inject(ApiService);
  private readonly ctx = inject(RepoContextService);

  readonly owner = signal<string>('');
  readonly repoName = signal<string>('');
  readonly currentRef = signal<string>('');
  readonly currentPath = signal<string>('');
  readonly viewMode = signal<'tree' | 'blob'>('tree');

  private readonly treeBranches = signal<BranchItem[]>([]);
  readonly branches = computed<BranchItem[]>(() => {
    const local = this.treeBranches();
    return sortBranchesDefaultFirst(local.length > 0 ? local : this.ctx.branches());
  });
  readonly hasRealBranches = computed<boolean>(() => this.branches().some((b) => Boolean(b.sha)));
  readonly defaultBranchName = computed<string>(() => {
    const defItem = this.branches().find((b) => b.isDefault);
    if (defItem?.name) {
      return defItem.name;
    }
    const raw = this.ctx.repository()?.defaultBranch || '';
    if (raw.startsWith('refs/heads/')) {
      return raw.slice('refs/heads/'.length);
    }
    return raw || 'main';
  });
  readonly activeBranchValue = computed<string>(() => this.currentRef() || this.defaultBranchName());

  readonly entries = signal<TreeEntry[]>([]);
  readonly latestCommit = signal<CommitInfo | null>(null);
  readonly blobData = signal<BlobResponse | null>(null);
  readonly loading = signal<boolean>(true);

  /** GITS-11: show the file tree once the repository has content. */
  readonly showSidebar = computed<boolean>(() => Boolean(this.owner() && this.repoName()) && this.hasRealBranches());
  /** On small screens the tree is a collapsible panel above the viewer. */
  readonly treeOpenOnMobile = signal<boolean>(false);
  /** Directory listing already loaded for the viewer, shared with the tree to avoid a duplicate request. */
  readonly knownListing = computed<{ path: string; entries: TreeEntry[] } | null>(() =>
    !this.loading() && this.viewMode() === 'tree' && this.listingLoaded()
      ? { path: this.currentPath(), entries: this.entries() }
      : null
  );
  private readonly listingLoaded = signal<boolean>(false);

  readonly showCommits = signal<boolean>(false);
  readonly commits = signal<CommitInfo[]>([]);
  readonly breadcrumbs = computed(() => {
    const p = this.currentPath();
    if (!p) {
      return [];
    }
    const parts = p.split('/').filter(Boolean);
    return parts.map((name, idx) => ({
      name,
      fullPath: parts.slice(0, idx + 1).join('/')
    }));
  });

  ngOnInit(): void {
    const parentParams$ = this.route.parent ? this.route.parent.paramMap : of(this.route.snapshot.paramMap);
    combineLatest([parentParams$, this.route.queryParamMap])
      .pipe(takeUntilDestroyed(this.destroyRef))
      .subscribe(([parentParams, qParams]) => {
        const nextOwner = parentParams.get('owner') || '';
        const nextRepo = parentParams.get('repo') || '';
        if (nextOwner !== this.owner() || nextRepo !== this.repoName()) {
          this.treeBranches.set([]);
          this.showCommits.set(false);
          this.commits.set([]);
        }
        this.owner.set(nextOwner);
        this.repoName.set(nextRepo);

        // When `?ref=` is absent, keep `currentRef` empty so the backend resolves `repo.defaultBranch`.
        this.currentRef.set(qParams.get('ref') || '');
        this.currentPath.set(qParams.get('path') || '');
        this.viewMode.set((qParams.get('view') as 'tree' | 'blob') || 'tree');
        this.reloadView();
      });
  }

  reloadView(): void {
    const owner = this.owner();
    const repo = this.repoName();
    if (!owner || !repo) {
      return;
    }
    this.loading.set(true);
    const ref = this.currentRef();
    const path = this.currentPath();

    if (this.viewMode() === 'blob' && path) {
      this.api.getBlob(owner, repo, ref, path).subscribe({
        next: (blob) => {
          this.blobData.set(blob);
          this.currentRef.set(blob.ref);
          this.loading.set(false);
        },
        error: () => {
          this.viewMode.set('tree');
          this.loadTree(owner, repo, ref, path);
        }
      });
    } else {
      this.loadTree(owner, repo, ref, path);
    }
  }

  private loadTree(owner: string, repo: string, ref: string, path: string): void {
    this.api.getTree(owner, repo, ref, path).subscribe({
      next: (res) => {
        this.currentRef.set(res.ref);
        this.treeBranches.set(res.branches || []);
        this.entries.set(res.entries || []);
        this.listingLoaded.set(Boolean(res.latestCommit));
        this.latestCommit.set(res.latestCommit || null);
        this.blobData.set(null);
        this.loading.set(false);
        if (this.showCommits()) {
          this.api.getCommits(owner, repo, res.ref).subscribe({
            next: (cRes) => this.commits.set(cRes.commits || [])
          });
        }
      },
      error: () => this.loading.set(false)
    });
  }

  onSwitchBranch(newBranch: string): void {
    const nextRef = newBranch === this.defaultBranchName() ? null : newBranch;
    this.currentRef.set(newBranch);
    this.router.navigate([], {
      relativeTo: this.route,
      queryParams: {
        ref: nextRef,
        path: this.currentPath() || null,
        view: this.viewMode() === 'blob' ? 'blob' : null
      }
    });
  }

  /** File tree selection: same navigation as the directory listing; closes the tree on small screens. */
  onTreeOpen(entry: FileTreeEntry): void {
    if (entry.type === 'blob') {
      this.treeOpenOnMobile.set(false);
    }
    this.onOpenEntry(entry);
  }

  onOpenEntry(entry: Pick<TreeEntry, 'type' | 'path'>): void {
    if (entry.type === 'tree') {
      this.navigateToTree(entry.path);
    } else {
      const refParam = this.currentRef() && this.currentRef() !== this.defaultBranchName() ? this.currentRef() : null;
      this.router.navigate([], {
        relativeTo: this.route,
        queryParams: {
          ref: refParam,
          path: entry.path,
          view: 'blob'
        }
      });
    }
  }

  navigateToTree(path: string): void {
    const refParam = this.currentRef() && this.currentRef() !== this.defaultBranchName() ? this.currentRef() : null;
    this.router.navigate([], {
      relativeTo: this.route,
      queryParams: {
        ref: refParam,
        path: path || null,
        view: null
      }
    });
  }

  navigateToParentDir(): void {
    const parts = this.currentPath().split('/').filter(Boolean);
    parts.pop();
    this.navigateToTree(parts.join('/'));
  }

  toggleCommitsPanel(): void {
    const next = !this.showCommits();
    this.showCommits.set(next);
    if (next) {
      this.api.getCommits(this.owner(), this.repoName(), this.currentRef()).subscribe({
        next: (res) => this.commits.set(res.commits || [])
      });
    }
  }
}
