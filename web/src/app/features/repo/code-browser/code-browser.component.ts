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
import { isMarkdownPath, renderMarkdown } from '../../../shared/utils/markdown';

@Component({
  selector: 'app-code-browser',
  standalone: true,
  imports: [CommonModule, FormsModule, RouterLink, BranchSelectComponent],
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

      <!--Latest Commit Banner -->
      @if (latestCommit(); as c) {
        <div class="bg-white border border-slate-200 rounded-xl px-3.5 sm:px-4 py-2.5 shadow-2xs flex flex-col sm:flex-row sm:items-center justify-between gap-1.5 text-xs">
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
        <div class="bg-white border border-slate-200 rounded-xl overflow-hidden shadow-xs">
          <div class="px-4 py-2.5 bg-slate-50 border-b border-slate-200 flex items-center justify-between text-xs font-semibold text-slate-700">
            <span>Recent Commits on <code class="code-font text-sky-700">{{ currentRef() }}</code></span>
            <span class="text-slate-500">{{ commits().length }} commits</span>
          </div>
          <div class="divide-y divide-slate-200 max-h-80 overflow-y-auto">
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
        <div class="bg-white border border-slate-200 rounded-xl p-8 text-center text-sm text-slate-500">
          Loading repository contents...
        </div>
      } @else {
        @if (viewMode() === 'blob' && blobData(); as blob) {
          <!-- File Blob Viewer -->
          <div class="bg-white border border-slate-200 rounded-xl overflow-hidden shadow-xs">
            <div class="px-4 py-2.5 bg-slate-50 border-b border-slate-200 flex items-center justify-between text-xs">
              <div class="flex items-center space-x-2">
                <button type="button" (click)="navigateToParentDir()"
                        class="px-2 py-1 rounded bg-white hover:bg-slate-100 text-slate-700 border border-slate-200 font-medium cursor-pointer">
                  ← Back to folder
                </button>
                <span class="code-font font-semibold text-slate-900">{{ blob.path }}</span>
              </div>
              <span class="text-slate-500 code-font">{{ blob.lines?.length ?? 0 }} lines • {{ blob.size }} bytes</span>
            </div>
            <div class="overflow-x-auto">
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
        } @else {
        <!-- Directory Tree View -->
        @if (entries().length === 0 && !hasRealBranches()) {
          <!-- Empty Repo Quickstart Instructions -->
          <div class="bg-white border border-slate-200 rounded-xl p-6 shadow-xs space-y-5">
            <div class="flex flex-col sm:flex-row sm:items-center justify-between gap-3 pb-3 border-b border-slate-200">
              <div>
                <h3 class="text-base font-semibold text-slate-900">Quick Setup — Push Your First Commit</h3>
                <p class="text-xs text-slate-500 mt-0.5">This bare repository is initialized and ready to receive Git pushes over Smart HTTP.</p>
              </div>
              <div class="flex items-center space-x-1 bg-slate-100 p-0.5 rounded-lg text-xs font-medium">
                <button type="button"
                        (click)="setupMode.set('iap')"
                        [class]="setupMode() === 'iap' ? 'bg-white text-sky-700 shadow-xs' : 'text-slate-600 hover:text-slate-900'"
                        class="px-2.5 py-1 rounded-md transition cursor-pointer flex items-center gap-1">
                  <span aria-hidden="true">🔑</span>
                  <span>GCP IAP Auth</span>
                </button>
                <button type="button"
                        (click)="setupMode.set('standard')"
                        [class]="setupMode() === 'standard' ? 'bg-white text-slate-900 shadow-xs' : 'text-slate-600 hover:text-slate-900'"
                        class="px-2.5 py-1 rounded-md transition cursor-pointer">
                  Standard / Dev
                </button>
              </div>
            </div>

            @if (setupMode() === 'iap') {
              <div class="space-y-4">
                <div class="space-y-1.5">
                  <div class="flex items-center justify-between text-xs">
                    <span class="font-semibold text-slate-800">1. Authenticate &amp; configure Git once</span>
                    <button type="button" (click)="copySnippet(jynkoAuthCmd(), 'helper')"
                            class="px-2 py-0.5 rounded bg-slate-100 hover:bg-slate-200 text-slate-700 border border-slate-200 font-medium transition cursor-pointer">
                      {{ copiedHelper() ? 'Copied!' : 'Copy Commands' }}
                    </button>
                  </div>
                  <p class="text-xs text-slate-600">
                    Runs one-time Google login and configures <code class="code-font bg-slate-100 px-1 py-0.5 rounded">git-remote-jynko</code> so tokens auto-refresh silently (~150ms) and never expire:
                  </p>
                  <pre class="code-font text-xs bg-slate-900 text-slate-100 p-3 rounded-lg overflow-x-auto whitespace-pre-wrap">{{ jynkoAuthCmd() }}</pre>
                </div>

                <div class="space-y-1.5">
                  <div class="flex items-center justify-between text-xs">
                    <span class="font-semibold text-slate-800">2. Create or clone a new repository</span>
                    <button type="button" (click)="copySnippet(pushCommands(), 'push')"
                            class="px-2 py-0.5 rounded bg-slate-100 hover:bg-slate-200 text-slate-700 border border-slate-200 font-medium transition cursor-pointer">
                      {{ copiedPush() ? 'Copied!' : 'Copy Commands' }}
                    </button>
                  </div>
                  <pre class="code-font text-xs bg-slate-900 text-slate-100 p-4 rounded-lg overflow-x-auto whitespace-pre-wrap">{{ pushCommands() }}</pre>
                </div>

                <div class="space-y-1.5">
                  <div class="flex items-center justify-between text-xs">
                    <span class="font-semibold text-slate-800">3. Push an existing repository from the command line (Add Remote)</span>
                    <button type="button" (click)="copySnippet(existingRepoCommands(), 'existing')"
                            class="px-2 py-0.5 rounded bg-slate-100 hover:bg-slate-200 text-slate-700 border border-slate-200 font-medium transition cursor-pointer">
                      {{ copiedExisting() ? 'Copied!' : 'Copy Commands' }}
                    </button>
                  </div>
                  <p class="text-xs text-slate-600">
                    Run inside your existing local Git repository directory to link <code class="code-font bg-slate-100 px-1 py-0.5 rounded">origin</code> and push all branches &amp; tags:
                  </p>
                  <pre class="code-font text-xs bg-slate-900 text-slate-100 p-4 rounded-lg overflow-x-auto whitespace-pre-wrap">{{ existingRepoCommands() }}</pre>
                </div>

                <div class="text-[11px] text-slate-600 bg-sky-50/70 border border-sky-100 rounded-lg p-3 space-y-1">
                  <div class="flex items-center justify-between">
                    <span class="font-medium text-slate-800">💡 One-off clone without global ~/.gitconfig setup:</span>
                    <button type="button" (click)="copySnippet(singleCloneCmd(), 'single')"
                            class="px-2 py-0.5 rounded bg-white hover:bg-slate-50 text-slate-700 border border-sky-200 font-medium transition cursor-pointer">
                      {{ copiedSingle() ? 'Copied!' : 'Copy Single Command' }}
                    </button>
                  </div>
                  <code class="code-font text-[11px] block text-slate-800 bg-white p-2 rounded border border-sky-200 select-all overflow-x-auto">{{ singleCloneCmd() }}</code>
                </div>
              </div>
            } @else {
              <div class="space-y-4">
                <div class="space-y-2">
                  <div class="flex items-center justify-between text-xs">
                    <span class="font-semibold text-slate-800">1. Clone and push initial commit</span>
                    <button type="button" (click)="copySnippet(standardPushCommands(), 'push')"
                            class="px-2 py-0.5 rounded bg-slate-100 hover:bg-slate-200 text-slate-700 border border-slate-200 font-medium transition cursor-pointer">
                      {{ copiedPush() ? 'Copied!' : 'Copy Commands' }}
                    </button>
                  </div>
                  <pre class="code-font text-xs bg-slate-900 text-slate-100 p-4 rounded-lg overflow-x-auto whitespace-pre-wrap">{{ standardPushCommands() }}</pre>
                </div>

                <div class="space-y-2">
                  <div class="flex items-center justify-between text-xs">
                    <span class="font-semibold text-slate-800">2. Or push an existing repository (Add Remote)</span>
                    <button type="button" (click)="copySnippet(existingRepoCommands(), 'existing')"
                            class="px-2 py-0.5 rounded bg-slate-100 hover:bg-slate-200 text-slate-700 border border-slate-200 font-medium transition cursor-pointer">
                      {{ copiedExisting() ? 'Copied!' : 'Copy Commands' }}
                    </button>
                  </div>
                  <pre class="code-font text-xs bg-slate-900 text-slate-100 p-4 rounded-lg overflow-x-auto whitespace-pre-wrap">{{ existingRepoCommands() }}</pre>
                </div>
              </div>
            }
          </div>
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
            <div class="bg-white border border-slate-200 rounded-xl p-8 text-center text-sm text-slate-500">
              This directory has no files.
            </div>
          }
        } @else {
          <div class="bg-white border border-slate-200 rounded-xl overflow-hidden shadow-xs">
            <div class="table-scroll-container">
              <table class="w-full text-left border-collapse text-sm responsive-data-table">
                <thead>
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

          @if (readmeContent()) {
            <section class="bg-white border border-slate-200 rounded-xl overflow-hidden shadow-xs" aria-labelledby="readme-heading">
              <div id="readme-heading" class="px-4 py-2.5 bg-slate-50 border-b border-slate-200 text-xs font-semibold text-slate-700 code-font">
                {{ readmeName() }}
              </div>
              @if (readmeIsMarkdown()) {
                <!-- Rendered Markdown (bound via [innerHTML] so Angular's DomSanitizer cleans it) -->
                <div class="markdown-body p-5 sm:p-6"
                     data-testid="readme-markdown"
                     [innerHTML]="readmeHtml()"
                     (click)="onReadmeClick($event)"></div>
              } @else {
                <pre class="p-5 text-sm text-slate-800 whitespace-pre-wrap font-sans leading-relaxed">{{ readmeContent() }}</pre>
              }
            </section>
          }
        }
        }
      }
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
  readonly readmeContent = signal<string>('');
  readonly readmePath = signal<string>('');
  readonly readmeName = computed<string>(() => this.readmePath() || 'README.md');
  // Older servers only return `readmeContent` (always README.md-first), so default to Markdown.
  readonly readmeIsMarkdown = computed<boolean>(() => !this.readmePath() || isMarkdownPath(this.readmePath()));
  readonly readmeHtml = computed<string>(() => {
    const content = this.readmeContent();
    if (!content || !this.readmeIsMarkdown()) {
      return '';
    }
    const ref = this.currentRef();
    return renderMarkdown(content, {
      repoRoute: this.router.serializeUrl(this.router.createUrlTree(['/r', this.owner(), this.repoName()])),
      ref: ref && ref !== this.defaultBranchName() ? ref : undefined,
      baseDir: this.currentPath()
    });
  });
  readonly blobData = signal<BlobResponse | null>(null);
  readonly loading = signal<boolean>(true);

  readonly showCommits = signal<boolean>(false);
  readonly commits = signal<CommitInfo[]>([]);
  readonly origin = typeof window !== 'undefined' ? window.location.origin : 'http://localhost:8084';

  readonly setupMode = signal<'iap' | 'standard'>('iap');
  readonly copiedHelper = signal<boolean>(false);
  readonly copiedPush = signal<boolean>(false);
  readonly copiedExisting = signal<boolean>(false);
  readonly copiedSingle = signal<boolean>(false);

  originHost(): string {
    try {
      return new URL(this.origin).host;
    } catch {
      return this.origin.replace(/^https?:\/\//, '');
    }
  }

  jynkoAuthCmd(): string {
    return `jynko login
jynko setup-git --host="${this.originHost()}"`;
  }

  singleCloneCmd(): string {
    return `git -c http.extraHeader="Authorization: Bearer $(jynko token)" clone ${this.origin}/git/${this.owner()}/${this.repoName()}.git`;
  }

  pushCommands(): string {
    const branch = this.defaultBranchName();
    return `git clone ${this.origin}/git/${this.owner()}/${this.repoName()}.git
cd ${this.repoName()}
echo "# ${this.repoName()}" > README.md
git add README.md
git commit -m "chore: initial commit"
git push -u origin ${branch}`;
  }

  existingRepoCommands(): string {
    const remoteUrl = `${this.origin}/git/${this.owner()}/${this.repoName()}.git`;
    return `cd existing-repo
git remote add origin ${remoteUrl}
git push -u origin --all
git push -u origin --tags`;
  }

  standardPushCommands(): string {
    return this.pushCommands();
  }

  copySnippet(text: string, type: 'helper' | 'push' | 'existing' | 'single'): void {
    if (typeof navigator !== 'undefined' && navigator.clipboard) {
      navigator.clipboard.writeText(text);
      if (type === 'helper') {
        this.copiedHelper.set(true);
        setTimeout(() => this.copiedHelper.set(false), 1800);
      } else if (type === 'push') {
        this.copiedPush.set(true);
        setTimeout(() => this.copiedPush.set(false), 1800);
      } else if (type === 'existing') {
        this.copiedExisting.set(true);
        setTimeout(() => this.copiedExisting.set(false), 1800);
      } else if (type === 'single') {
        this.copiedSingle.set(true);
        setTimeout(() => this.copiedSingle.set(false), 1800);
      }
    }
  }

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
        this.latestCommit.set(res.latestCommit || null);
        this.readmeContent.set(res.readmeContent || '');
        this.readmePath.set(res.readmePath || '');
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

  onOpenEntry(entry: TreeEntry): void {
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

  /** Route in-app README links through the Angular router instead of a full page reload. */
  onReadmeClick(event: MouseEvent): void {
    if (event.defaultPrevented || event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) {
      return;
    }
    const anchor = (event.target as HTMLElement | null)?.closest?.('a');
    const href = anchor?.getAttribute('href') || '';
    if (!anchor || anchor.target === '_blank' || !href.startsWith('/r/')) {
      return;
    }
    event.preventDefault();
    this.router.navigateByUrl(href);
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
