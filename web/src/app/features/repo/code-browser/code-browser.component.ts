import { Component, DestroyRef, OnInit, computed, inject, signal } from '@angular/core';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { CommonModule } from '@angular/common';
import { FormsModule } from '@angular/forms';
import { ActivatedRoute, Router, RouterLink } from '@angular/router';
import { combineLatest, of } from 'rxjs';
import { ApiService } from '../../../core/services/api.service';
import { RepoContextService } from '../../../core/services/repo-context.service';
import { BlobResponse, BranchItem, TagItem, CommitInfo, TreeEntry } from '../../../core/models/api.models';
import {
  BranchSelectComponent,
  sortBranchesDefaultFirst
} from '../../../shared/components/branch-select.component';
import { RepoQuickstartComponent } from '../repo-quickstart.component';
import { RepoCloneBarComponent } from '../repo-clone-bar.component';
import { FileTreeComponent } from '../../../shared/components/file-tree.component';
import { FileTreeEntry } from '../../../shared/utils/file-tree';
import { isTagRef, shortRefName } from '../../../shared/utils/ref-picker';
import { CodeTab, parseCodeTab } from '../../../shared/utils/repo-header';
import { YokoIconComponent } from '../../../shared/ui/yoko-icon.component';
import { personLabel } from '../../../shared/utils/person';

/** Commits shown in the Commits view (the API caps `limit` at 200). */
const COMMIT_LIST_LIMIT = 100;

@Component({
  selector: 'app-code-browser',
  standalone: true,
  host: { class: 'block' },
  imports: [CommonModule, FormsModule, RouterLink, BranchSelectComponent, RepoQuickstartComponent, RepoCloneBarComponent, FileTreeComponent, YokoIconComponent],
  template: `
    <div>
      <!-- GITS-13: branch selector + Files | Commits switch -->
      <!-- GITS-14: flush toolbar bar (no gap above/below); clone URL + Git Auth right-aligned -->
      <div class="bg-white border-b border-line-soft px-3 py-2 lg:py-0 lg:h-12 flex flex-wrap items-center gap-2 sm:gap-3"
           data-testid="code-toolbar">
        <!-- GITS-31: no space-x here; the sr-only label would push the dropdown off the px-3 gutter -->
        <div class="flex items-center min-w-0">
          <!-- GITS-24: branch label is visually hidden (screen readers only) -->
          <label id="code-branch-label" for="code-branch-select" class="sr-only">Branch</label>
          <app-branch-select
            buttonId="code-branch-select"
            ariaLabelledBy="code-branch-label"
            headerLabel="Switch branch"
            [branches]="branches()"
            [tags]="tags()"
            [tagsEnabled]="true"
            [value]="activeBranchValue()"
            (valueChange)="onSwitchBranch($event)">
          </app-branch-select>
        </div>

        <div role="group" aria-label="Code view" data-testid="code-tab-switch" class="e-seg">
          @for (t of codeTabs; track t.id) {
            <button type="button"
                    (click)="selectCodeTab(t.id)"
                    [attr.aria-pressed]="codeTab() === t.id"
                    [attr.data-testid]="'code-tab-' + t.id"
                    class="e-seg-btn"
                    [class.is-active]="codeTab() === t.id">
              <app-yoko-icon [name]="t.id === 'commits' ? 'clock' : 'folder'" [size]="16"></app-yoko-icon>
              <span>{{ t.label }}</span>
            </button>
          }
        </div>

        <app-repo-clone-bar class="ml-auto min-w-0 max-w-full" [owner]="owner()" [repo]="repoName()"></app-repo-clone-bar>
      </div>

      @if (codeTab() === 'commits') {
        <!-- Commit list of the selected branch -->
        <section class="bg-white overflow-hidden flex flex-col lg:h-[calc(100dvh-9.25rem-1px)] lg:min-h-[24rem]"
                 aria-labelledby="commit-list-heading"
                 data-testid="commit-list">
          <div class="shrink-0 px-3 py-2.5 bg-surface-sub border-b border-line-soft flex items-center justify-between gap-3 text-xs">
            <h2 id="commit-list-heading" class="font-semibold text-ink-1">
              Commits on <code class="font-mono text-accent-hover">{{ shortRefName(activeBranchValue()) }}</code>
            </h2>
            @if (!commitsLoading() && !commitsError()) {
              <span class="text-ink-3">{{ commitCountLabel() }}</span>
            }
          </div>
          <div class="overflow-y-auto lg:flex-1 lg:min-h-0" data-testid="commit-list-scroll">
            @if (commitsLoading()) {
              <div class="px-3 py-3 text-xs text-ink-3">Loading commits…</div>
            } @else if (commitsError()) {
              <div role="alert" class="px-3 py-3 text-xs text-[#C92A2A]">
                Failed to load commits.
                <button type="button" (click)="loadCommits()" class="underline cursor-pointer">Retry</button>
              </div>
            } @else if (commits().length === 0) {
              <div class="px-3 py-3 text-xs text-ink-3">No commits on this {{ isTagRef(activeBranchValue()) ? 'tag' : 'branch' }} yet.</div>
            } @else {
              <ol class="divide-y divide-line-soft">
                @for (cm of commits(); track cm.sha) {
                  <li class="px-3 py-3 flex items-start justify-between gap-3 hover:bg-surface-sub" data-testid="commit-item">
                    <div class="min-w-0">
                      <a [routerLink]="commitLink(cm.sha)" data-testid="commit-link"
                         class="block text-sm font-medium text-ink-1 hover:text-accent-hover hover:underline break-words">{{ cm.subject }}</a>
                      <div class="text-xs text-ink-3 mt-0.5">
                        <span class="font-medium text-ink-2" data-testid="commit-author">{{ personLabel(cm.authorName, cm.authorEmail) }}</span>
                        committed {{ cm.committedAt | date:'medium' }}
                      </div>
                    </div>
                    <a [routerLink]="commitLink(cm.sha)" [title]="'View commit ' + cm.sha"
                       class="shrink-0 font-mono text-[11px] px-2 py-0.5 rounded-sm bg-surface-chip text-ink-2 hover:text-accent-hover border border-line-soft">{{ cm.shortSha }}</a>
                  </li>
                }
              </ol>
            }
          </div>
        </section>
      } @else {
      <!--
        GITS-11/GITS-12: file tree (left) + file viewer (right).
        On large screens both panes fill the rest of the viewport (below the top bar, tabs and
        branch toolbar) and scroll independently, so they always have the same height.
        GITS-14: no gaps between the sections; panes are separated by a single border.
      -->
      <div [class]="showSidebar() ? 'grid lg:grid-cols-[minmax(220px,300px)_minmax(0,1fr)] lg:h-[calc(100dvh-9.25rem-1px)] lg:min-h-[24rem]' : ''"
           data-testid="code-panes">
        @if (showSidebar()) {
          <aside class="bg-white border-b lg:border-b-0 lg:border-r border-line-soft overflow-hidden flex flex-col lg:h-full lg:min-h-0"
                 data-testid="file-tree-panel">
            <button type="button" (click)="treeOpenOnMobile.set(!treeOpenOnMobile())"
                    [attr.aria-expanded]="treeOpenOnMobile()"
                    aria-controls="file-tree-body"
                    class="lg:hidden w-full px-3 py-2.5 flex items-center justify-between text-xs font-semibold text-ink-1 bg-surface-sub cursor-pointer">
              <span class="inline-flex items-center gap-1.5">
                <app-yoko-icon name="folder" [size]="16" class="text-ink-2"></app-yoko-icon>
                <span>Browse files</span>
              </span>
              <app-yoko-icon name="chevronDown" [size]="15" class="text-ink-2 transition-transform" [class.rotate-180]="treeOpenOnMobile()"></app-yoko-icon>
            </button>
            <div class="hidden lg:block shrink-0 px-3 py-2.5 bg-surface-sub border-b border-line-soft text-xs font-semibold text-ink-1">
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

        <section [class]="showSidebar() ? 'min-w-0 bg-white flex flex-col lg:h-full lg:min-h-0' : 'min-w-0 px-3 py-4 sm:py-6 space-y-4'"
                 aria-label="File viewer"
                 data-testid="file-viewer-panel">
          @if (loading()) {
            <div class="lg:flex-1 bg-white px-3 py-3 text-xs text-ink-3">
              Loading repository contents…
            </div>
          } @else if (viewMode() === 'blob' && blobData()) {
            @if (blobData(); as blob) {
            <!-- File Blob Viewer -->
            <div class="bg-white overflow-hidden flex flex-col lg:flex-1 lg:min-h-0"
                 data-testid="file-viewer">
              <div class="shrink-0 px-3 py-2.5 bg-surface-sub border-b border-line-soft flex items-center justify-between gap-3 text-xs">
                <nav aria-label="File path" class="min-w-0 flex items-center flex-wrap gap-0.5 font-mono" data-testid="viewer-path">
                  @for (crumb of breadcrumbs(); track crumb.fullPath; let last = $last) {
                    @if (last) {
                      <span class="font-semibold text-ink-1 break-all" aria-current="page">{{ crumb.name }}</span>
                    } @else {
                      <button type="button" (click)="navigateToTree(crumb.fullPath)"
                              class="text-accent-hover hover:underline cursor-pointer">{{ crumb.name }}</button>
                      <span class="text-ink-3 px-0.5" aria-hidden="true">/</span>
                    }
                  }
                </nav>
                <span class="text-ink-3 font-mono shrink-0">{{ blob.lines?.length ?? 0 }} lines • {{ blob.size }} bytes</span>
              </div>
              <div class="overflow-auto lg:flex-1 lg:min-h-0" data-testid="file-viewer-scroll">
                <table class="w-full text-left border-collapse font-mono text-xs">
                  <tbody>
                    @for (line of blob.lines ?? []; track line.number) {
                      <tr class="hover:bg-surface-sub">
                        <td class="w-12 py-0.5 px-3 text-right select-none text-ink-3 bg-surface-sub border-r border-line-soft">{{ line.number }}</td>
                        <td class="py-0.5 px-4 whitespace-pre text-ink-1">{{ line.text }}</td>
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
              <div role="alert" class="bg-[#FFF9DB] border-b border-[#F3DF99] px-3 py-3 space-y-2">
                <p class="text-sm font-medium text-[#8C5A00]">
                  Branch <code class="font-mono px-1.5 py-0.5 rounded-sm bg-white border border-[#F3DF99]">{{ currentRef() }}</code> was not found in this repository.
                </p>
                <div>
                  <button type="button" (click)="onSwitchBranch(defaultBranchName())"
                          class="e-btn e-btn-primary text-xs">
                    Switch to {{ defaultBranchName() }}
                  </button>
                </div>
              </div>
            } @else {
              <div class="lg:flex-1 bg-white px-3 py-3 text-xs text-ink-3">
                This directory has no files.
              </div>
            }
          } @else {
            <!-- Directory listing -->
            <div class="bg-white overflow-hidden flex flex-col lg:flex-1 lg:min-h-0"
                 data-testid="file-viewer">
              @if (currentPath()) {
                <div class="shrink-0 px-3 py-2.5 bg-surface-sub border-b border-line-soft text-xs">
                  <nav aria-label="Folder path" class="flex items-center flex-wrap gap-0.5 font-mono" data-testid="viewer-path">
                    @for (crumb of breadcrumbs(); track crumb.fullPath; let last = $last) {
                      @if (last) {
                        <span class="font-semibold text-ink-1 break-all" aria-current="page">{{ crumb.name }}</span>
                      } @else {
                        <button type="button" (click)="navigateToTree(crumb.fullPath)"
                                class="text-accent-hover hover:underline cursor-pointer">{{ crumb.name }}</button>
                        <span class="text-ink-3 px-0.5" aria-hidden="true">/</span>
                      }
                    }
                  </nav>
                </div>
              }
              <div class="table-scroll-container overflow-y-auto lg:flex-1 lg:min-h-0" data-testid="file-viewer-scroll">
                <table class="w-full text-left border-collapse text-sm responsive-data-table table-gutter">
                  <thead class="sticky top-0 z-10">
                    <tr class="border-b border-line-soft text-xs text-ink-3 bg-surface-sub">
                      <th scope="col" class="py-2.5 pl-3 pr-4 font-medium">Name</th>
                      <th scope="col" class="py-2.5 px-4 font-medium">Type</th>
                      <th scope="col" class="py-2.5 pl-4 pr-3 font-medium text-right">Object SHA</th>
                    </tr>
                  </thead>
                  <tbody class="divide-y divide-line-soft">
                    @if (currentPath()) {
                      <tr class="hover:bg-surface-sub cursor-pointer" (click)="navigateToParentDir()" title="Parent directory" data-testid="code-parent-dir">
                        <td colspan="3" class="py-2.5 pl-3 pr-4 text-accent-hover font-medium font-mono text-xs">..</td>
                      </tr>
                    }
                    @for (entry of entries(); track entry.path) {
                      <tr class="hover:bg-surface-sub cursor-pointer" (click)="onOpenEntry(entry)">
                        <td data-label="Name" class="py-2.5 pl-3 pr-4 font-medium">
                          <div class="flex items-center space-x-2">
                            @if (entry.type === 'tree') {
                              <app-yoko-icon name="folder" [size]="16" class="text-accent-hover"></app-yoko-icon>
                              <span class="text-accent-hover font-semibold hover:underline">{{ entry.name }}/</span>
                            } @else {
                              <app-yoko-icon name="file" [size]="16" class="text-ink-2"></app-yoko-icon>
                              <span class="text-ink-1 hover:text-accent-hover hover:underline">{{ entry.name }}</span>
                            }
                          </div>
                        </td>
                        <td data-label="Type" class="py-2.5 px-4 text-xs text-ink-3">{{ entry.type === 'tree' ? 'Directory' : (entry.size + ' B') }}</td>
                        <td data-label="SHA" class="py-2.5 pl-4 pr-3 text-right text-xs font-mono text-ink-3">{{ entry.sha.slice(0, 8) }}</td>
                      </tr>
                    }
                  </tbody>
                </table>
              </div>
            </div>
          }
        </section>
      </div>
      }
    </div>
  `
})
export class CodeBrowserComponent implements OnInit {
  /** GITS-32: "Name <email>" author display. */
  readonly personLabel = personLabel;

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
  /** GITS-34: tags for the ref picker (from the tree response, else the repo context). */
  private readonly treeTags = signal<TagItem[] | null>(null);
  readonly tags = computed<TagItem[]>(() => this.treeTags() ?? this.ctx.tags());
  readonly isTagRef = isTagRef;
  readonly shortRefName = shortRefName;

  /** GITS-34: router link of a commit's diff page. */
  commitLink(sha: string): string[] {
    return ['/r', this.owner(), this.repoName(), 'code', 'commit', sha];
  }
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

  /** GITS-13: Files | Commits switch (`?tab=commits`). */
  readonly codeTabs: { id: CodeTab; label: string }[] = [
    { id: 'files', label: 'Files' },
    { id: 'commits', label: 'Commits' }
  ];
  readonly codeTab = signal<CodeTab>('files');
  readonly commits = signal<CommitInfo[]>([]);
  readonly commitsLoading = signal<boolean>(false);
  readonly commitsError = signal<boolean>(false);
  readonly commitCountLabel = computed<string>(() => {
    const n = this.commits().length;
    const base = `${n} commit${n === 1 ? '' : 's'}`;
    return n >= COMMIT_LIST_LIMIT ? `Latest ${base}` : base;
  });
  private commitsKey = '';
  private commitsRequest = 0;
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
          this.commits.set([]);
          this.commitsKey = '';
        }
        this.owner.set(nextOwner);
        this.repoName.set(nextRepo);

        // When `?ref=` is absent, keep `currentRef` empty so the backend resolves `repo.defaultBranch`.
        this.currentRef.set(qParams.get('ref') || '');
        this.currentPath.set(qParams.get('path') || '');
        this.viewMode.set((qParams.get('view') as 'tree' | 'blob') || 'tree');
        this.codeTab.set(parseCodeTab(qParams.get('tab')));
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
          if (this.codeTab() === 'commits') {
            this.loadCommits();
          }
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
        this.treeTags.set(res.tags ?? null);
        this.entries.set(res.entries || []);
        this.listingLoaded.set(Boolean(res.latestCommit));
        this.latestCommit.set(res.latestCommit || null);
        this.blobData.set(null);
        this.loading.set(false);
        if (this.codeTab() === 'commits') {
          this.loadCommits();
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
        view: this.viewMode() === 'blob' ? 'blob' : null,
        tab: this.codeTab() === 'commits' ? 'commits' : null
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

  selectCodeTab(tab: CodeTab): void {
    if (tab === this.codeTab()) {
      return;
    }
    // Keep ref/path/view so switching back to Files restores the same file.
    this.router.navigate([], {
      relativeTo: this.route,
      queryParams: { tab: tab === 'commits' ? 'commits' : null },
      queryParamsHandling: 'merge'
    });
  }

  /** Loads the commit list for the current branch (once per owner/repo/ref). */
  loadCommits(force = false): void {
    const owner = this.owner();
    const repo = this.repoName();
    const ref = this.currentRef();
    const key = `${owner}/${repo}@${ref}`;
    if (!owner || !repo || (!force && key === this.commitsKey && !this.commitsError())) {
      return;
    }
    this.commitsKey = key;
    const req = ++this.commitsRequest;
    this.commitsLoading.set(true);
    this.commitsError.set(false);
    this.api.getCommits(owner, repo, ref, COMMIT_LIST_LIMIT).subscribe({
      next: (res) => {
        if (req !== this.commitsRequest) {
          return;
        }
        this.commits.set(res.commits || []);
        this.commitsLoading.set(false);
      },
      error: () => {
        if (req !== this.commitsRequest) {
          return;
        }
        this.commitsError.set(true);
        this.commitsLoading.set(false);
      }
    });
  }
}
