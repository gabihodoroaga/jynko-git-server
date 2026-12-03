import { Component, DestroyRef, OnInit, computed, inject, signal } from '@angular/core';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { CommonModule } from '@angular/common';
import { ActivatedRoute, RouterLink } from '@angular/router';
import { combineLatest } from 'rxjs';
import { ApiService } from '../../../core/services/api.service';
import { CommitDetailsResponse, FileDiff } from '../../../core/models/api.models';
import { YokoIconComponent } from '../../../shared/ui/yoko-icon.component';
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

/**
 * GITS-34: one commit and the diff it introduced (vs. its first parent), laid out like the pull request
 * "Files changed" section: changed files (tree or list) on the left, the continuous diff on the right.
 * Read-only: no per-file review state and no line discussions.
 */
@Component({
  selector: 'app-commit-detail',
  standalone: true,
  imports: [CommonModule, RouterLink, YokoIconComponent],
  template: `
    @if (loading()) {
      <div class="px-3 py-3 text-xs text-ink-3 bg-white border-b border-line-soft">Loading commit…</div>
    } @else if (error()) {
      <div role="alert" class="px-3 py-3 text-xs text-[#C92A2A] bg-[#FFF5F5] border-b border-[#FAD1D1]">
        {{ error() }}
        <a [routerLink]="commitsLink()" class="underline ml-1">Back to commits</a>
      </div>
    } @else {
      @if (details(); as d) {
      <!-- Commit header -->
      <section class="bg-white border-b border-line-soft px-3 py-3 space-y-2" data-testid="commit-header" aria-labelledby="commit-title">
        <a [routerLink]="commitsLink()" data-testid="commit-back-link"
           class="inline-flex items-center gap-1 text-xs text-ink-3 hover:text-accent-hover">
          <app-yoko-icon name="arrowLeft" [size]="14"></app-yoko-icon>
          <span>Commits</span>
        </a>
        <h1 id="commit-title" class="text-base sm:text-lg font-semibold tracking-[-0.025em] text-ink-1 break-words">{{ d.commit.subject }}</h1>
        @if (d.commit.body) {
          <pre class="m-0 font-sans text-xs text-ink-2 whitespace-pre-wrap break-words" data-testid="commit-body">{{ d.commit.body }}</pre>
        }
        <div class="text-xs text-ink-3 flex items-center flex-wrap gap-x-3 gap-y-1">
          <span data-testid="commit-author"><strong class="font-medium text-ink-1">{{ authorLabel(d) }}</strong> committed {{ d.commit.committedAt | date:'medium' }}</span>
          <span class="inline-flex items-center gap-1.5">
            <app-yoko-icon name="commit" [size]="14" class="text-ink-2"></app-yoko-icon>
            <code class="font-mono px-2 py-0.5 rounded-sm bg-surface-chip text-ink-1 border border-line-soft" [title]="d.commit.sha" data-testid="commit-sha">{{ d.commit.shortSha }}</code>
          </span>
          @if (d.parents.length) {
            <span class="inline-flex items-center gap-1.5" data-testid="commit-parents">
              <span>{{ d.parents.length === 1 ? 'Parent' : 'Parents' }}</span>
              @for (p of d.parents; track p) {
                <a [routerLink]="commitLink(p)" [title]="p"
                   class="font-mono px-2 py-0.5 rounded-sm bg-surface-chip text-ink-2 hover:text-accent-hover border border-line-soft">{{ p.slice(0, 7) }}</a>
              }
            </span>
          } @else {
            <span class="e-pill e-pill-neutral text-[11px]">Root commit</span>
          }
        </div>
      </section>

      <!-- Files changed toolbar -->
      <div class="flex flex-col sm:flex-row sm:items-center justify-between gap-2 text-xs px-3 py-2 bg-surface-sub border-b border-line-soft">
        <span class="font-semibold text-ink-1" data-testid="commit-files-summary">
          {{ d.diff.totalFiles }} {{ d.diff.totalFiles === 1 ? 'file' : 'files' }} changed
          (<span class="font-mono text-[#2B8A3E]">+{{ d.diff.totalAdditions }}</span> /
          <span class="font-mono text-[#C92A2A]">-{{ d.diff.totalDeletions }}</span>)
          @if (d.parents.length > 1) {
            <span class="font-normal text-ink-3">— compared with the first parent</span>
          }
        </span>
        @if (d.diff.files.length) {
          <div class="flex items-center gap-1.5">
            <button type="button" (click)="expandAllFiles()" class="e-btn-row">Expand all</button>
            <button type="button" (click)="collapseAllFiles()" class="e-btn-row">Collapse all</button>
          </div>
        }
      </div>

      @if (!d.diff.files.length) {
        <div class="px-3 py-3 text-xs text-ink-3 bg-white border-b border-line-soft">This commit has no file changes.</div>
      }

      <!-- Changed files panel (left, tree/list) + continuous diff (right), same layout as pull requests -->
      <div class="lg:grid lg:grid-cols-[minmax(220px,300px)_minmax(0,1fr)]" data-testid="commit-files-layout">
        @if (d.diff.files.length) {
          <aside class="bg-white border-b lg:border-b-0 lg:border-r border-line-soft lg:sticky lg:top-[var(--repo-sticky-top)] lg:self-start lg:max-h-[calc(100dvh-var(--repo-sticky-top))] flex flex-col min-h-0"
                 aria-label="Changed files"
                 data-testid="commit-file-panel">
            <div class="px-3 py-1.5 flex items-center justify-between gap-2 border-b border-line-soft bg-surface-sub">
              <button type="button" (click)="filesPanelOpen.set(!filesPanelOpen())"
                      [attr.aria-expanded]="filesPanelOpen()"
                      aria-controls="commit-file-nav"
                      class="lg:hidden flex items-center gap-1.5 text-xs font-semibold text-ink-1 cursor-pointer">
                <app-yoko-icon name="chevronDown" [size]="15" class="text-ink-2 transition-transform" [class.-rotate-90]="!filesPanelOpen()"></app-yoko-icon>
                <span>Changed files</span>
                <span class="e-pill e-pill-neutral text-[11px]">{{ d.diff.files.length }}</span>
              </button>
              <span class="hidden lg:flex items-center gap-1.5 text-xs font-semibold text-ink-1">
                <span>Changed files</span>
                <span class="e-pill e-pill-neutral text-[11px]">{{ d.diff.files.length }}</span>
              </span>
              <div role="group" aria-label="File list view" class="e-seg" data-testid="commit-file-view-switch">
                <button type="button" class="e-seg-btn" title="Show as tree" aria-label="Show as tree"
                        [attr.aria-pressed]="filesView() === 'tree'"
                        (click)="setFilesView('tree')">
                  <app-yoko-icon name="folder" [size]="14"></app-yoko-icon>
                </button>
                <button type="button" class="e-seg-btn" title="Show as list" aria-label="Show as list"
                        [attr.aria-pressed]="filesView() === 'list'"
                        (click)="setFilesView('list')">
                  <app-yoko-icon name="list" [size]="14"></app-yoko-icon>
                </button>
              </div>
            </div>

            <nav id="commit-file-nav" aria-label="Changed files"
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
                      [title]="f.displayPath + ' (' + changeStatusLabel(changeStatus(f)) + ')'"
                      data-testid="commit-file-item"
                      class="w-full flex items-center gap-1.5 pr-2 py-1 rounded-md text-left hover:bg-surface-sub cursor-pointer"
                      [class.bg-accent-wash]="selectedDiffPath() === f.displayPath"
                      [style.padding-left.px]="indent">
                <span class="w-4 shrink-0 text-center font-mono text-[11px] font-semibold"
                      [class]="changeStatusClass(changeStatus(f))"
                      [attr.aria-label]="changeStatusLabel(changeStatus(f))">{{ changeStatusLetter(changeStatus(f)) }}</span>
                <span class="flex-1 min-w-0 truncate font-mono text-xs text-ink-1"
                      [class.line-through]="changeStatus(f) === 'deleted'">{{ label }}</span>
                <span class="shrink-0 font-mono text-[11px] text-[#2B8A3E]">+{{ f.additions }}</span>
                <span class="shrink-0 font-mono text-[11px] text-[#C92A2A]">-{{ f.deletions }}</span>
              </button>
            </ng-template>
          </aside>
        }

        <div class="min-w-0" data-testid="commit-diff-panel">
          @for (file of d.diff.files; track file.displayPath; let fileIdx = $index) {
            <div class="bg-white border-b border-line-soft overflow-hidden scroll-mt-[var(--repo-sticky-top)]"
                 data-testid="commit-diff-file"
                 [id]="diffFileAnchorId(file.displayPath)">
              <div class="px-3 py-2 flex items-center justify-between gap-2 text-xs"
                   [class]="collapsedFiles().has(file.displayPath) ? 'bg-surface-sub' : 'bg-surface-sub border-b border-line-soft'">
                <button type="button" (click)="toggleFileCollapsed(file.displayPath)"
                        [attr.aria-expanded]="!collapsedFiles().has(file.displayPath)"
                        [attr.aria-controls]="'commit-diff-body-' + fileIdx"
                        [title]="collapsedFiles().has(file.displayPath) ? 'Expand file diff' : 'Collapse file diff'"
                        class="flex items-center gap-2 min-w-0 text-left rounded-md px-1 -mx-1 py-0.5 hover:bg-surface-chip cursor-pointer">
                  <app-yoko-icon name="chevronDown" [size]="15" class="text-ink-2 transition-transform" [class.-rotate-90]="collapsedFiles().has(file.displayPath)"></app-yoko-icon>
                  <span class="font-mono font-semibold text-ink-1 break-all">{{ file.displayPath }}</span>
                  @if (file.isRenamed && file.oldPath && file.oldPath !== file.displayPath) {
                    <span class="font-mono text-ink-3 break-all">(from {{ file.oldPath }})</span>
                  }
                </button>
                <span class="font-mono space-x-2 shrink-0">
                  <span class="text-[#2B8A3E] font-medium">+{{ file.additions }}</span>
                  <span class="text-[#C92A2A] font-medium">-{{ file.deletions }}</span>
                </span>
              </div>
              @if (!collapsedFiles().has(file.displayPath)) {
                <div class="overflow-x-auto" [id]="'commit-diff-body-' + fileIdx">
                  @if (file.isBinary) {
                    <div class="px-3 py-2 text-xs text-ink-3">Binary file not shown.</div>
                  } @else if (!hasHunks(file)) {
                    <div class="px-3 py-2 text-xs text-ink-3">No content changes.</div>
                  } @else {
                    <table class="w-full text-left border-collapse font-mono text-xs">
                      <tbody>
                        @for (hunk of file.hunks; track hunk.header) {
                          <tr class="diff-line-hunk border-y border-line-soft">
                            <td colspan="3" class="py-1 px-3">{{ hunk.header }}</td>
                          </tr>
                          @for (line of hunk.lines; track line.anchorId) {
                            <tr [class]="'diff-line-row ' + (line.type === 'add' ? 'diff-line-add' : (line.type === 'del' ? 'diff-line-del' : 'diff-line-ctx'))">
                              <td class="w-10 py-0.5 px-2 text-right select-none text-ink-3 border-r border-line-soft">{{ line.oldLine || '' }}</td>
                              <td class="w-10 py-0.5 px-2 text-right select-none text-ink-3 border-r border-line-soft">{{ line.newLine || '' }}</td>
                              <td class="py-0.5 px-3 whitespace-pre"><span class="select-none text-ink-3 mr-2">{{ line.prefix }}</span>{{ line.content }}</td>
                            </tr>
                          }
                        }
                      </tbody>
                    </table>
                  }
                </div>
              }
            </div>
          }
        </div>
      </div>
      }
    }
  `
})
export class CommitDetailComponent implements OnInit {
  private readonly api = inject(ApiService);
  private readonly route = inject(ActivatedRoute);
  private readonly destroyRef = inject(DestroyRef);

  readonly owner = signal<string>('');
  readonly repoName = signal<string>('');
  readonly sha = signal<string>('');
  readonly details = signal<CommitDetailsResponse | null>(null);
  readonly loading = signal<boolean>(true);
  readonly error = signal<string>('');

  readonly filesView = signal<ChangedFilesView>('tree');
  readonly filesPanelOpen = signal<boolean>(false);
  readonly collapsedTreeDirs = signal<ReadonlySet<string>>(new Set<string>());
  readonly collapsedFiles = signal<ReadonlySet<string>>(new Set<string>());
  readonly selectedDiffPath = signal<string>('');

  readonly changedTreeRows = computed<ChangedTreeRow<FileDiff>[]>(() =>
    changedFileTreeRows(this.details()?.diff?.files ?? [], this.collapsedTreeDirs())
  );
  readonly changedFilesList = computed<FileDiff[]>(() => sortedChangedFiles(this.details()?.diff?.files ?? []));
  readonly diffFileAnchorId = diffFileAnchorId;
  readonly changeStatus = changeStatus;
  readonly changeStatusLetter = changeStatusLetter;
  readonly changeStatusLabel = changeStatusLabel;

  ngOnInit(): void {
    this.filesView.set(loadChangedFilesView(this.browserStorage()));
    const parentParams$ = this.route.parent?.paramMap ?? this.route.paramMap;
    combineLatest([parentParams$, this.route.paramMap])
      .pipe(takeUntilDestroyed(this.destroyRef))
      .subscribe(([parent, own]) => {
        const owner = parent.get('owner') || '';
        const repo = parent.get('repo') || '';
        const sha = own.get('sha') || '';
        this.owner.set(owner);
        this.repoName.set(repo);
        this.sha.set(sha);
        this.load(owner, repo, sha);
      });
  }

  private load(owner: string, repo: string, sha: string): void {
    if (!owner || !repo || !sha) {
      return;
    }
    this.loading.set(true);
    this.error.set('');
    this.collapsedFiles.set(new Set<string>());
    this.collapsedTreeDirs.set(new Set<string>());
    this.selectedDiffPath.set('');
    this.api.getCommit(owner, repo, sha).subscribe({
      next: (res) => {
        this.details.set(res);
        this.loading.set(false);
      },
      error: (err) => {
        this.details.set(null);
        this.error.set(err?.status === 404 ? 'Commit not found.' : err?.error?.error || 'Failed to load commit.');
        this.loading.set(false);
      }
    });
  }

  /** Binary files and pure renames come back without hunks (`null` from the API). */
  hasHunks(file: FileDiff): boolean {
    return Array.isArray(file.hunks) && file.hunks.length > 0;
  }

  /** "Name <email>" of the commit author. */
  authorLabel(d: CommitDetailsResponse): string {
    const name = (d.commit.authorName || '').trim();
    const email = (d.commit.authorEmail || '').trim();
    return name && name.toLowerCase() !== email.toLowerCase() ? `${name} <${email}>` : email || name;
  }

  commitLink(sha: string): string[] {
    return ['/r', this.owner(), this.repoName(), 'code', 'commit', sha];
  }

  commitsLink(): string[] {
    return ['/r', this.owner(), this.repoName(), 'code'];
  }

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

  /** Scrolls the diff to `path`, expanding it first if it was collapsed. */
  selectChangedFile(path: string): void {
    this.selectedDiffPath.set(path);
    if (this.collapsedFiles().has(path)) {
      this.toggleFileCollapsed(path);
    }
    this.filesPanelOpen.set(false);
    setTimeout(() => {
      document.getElementById(diffFileAnchorId(path))?.scrollIntoView({ behavior: 'smooth', block: 'start' });
    }, 0);
  }

  toggleFileCollapsed(path: string): void {
    const next = new Set(this.collapsedFiles());
    if (next.has(path)) {
      next.delete(path);
    } else {
      next.add(path);
    }
    this.collapsedFiles.set(next);
  }

  collapseAllFiles(): void {
    this.collapsedFiles.set(new Set((this.details()?.diff?.files ?? []).map((f) => f.displayPath)));
  }

  expandAllFiles(): void {
    this.collapsedFiles.set(new Set<string>());
  }

  private browserStorage(): Storage | null {
    try {
      return typeof window !== 'undefined' ? window.localStorage : null;
    } catch {
      return null;
    }
  }
}
