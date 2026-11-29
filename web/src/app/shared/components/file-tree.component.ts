import {
  ChangeDetectionStrategy,
  Component,
  ElementRef,
  computed,
  effect,
  inject,
  input,
  output,
  signal,
  untracked
} from '@angular/core';
import { ApiService } from '../../core/services/api.service';
import { TreeEntry } from '../../core/models/api.models';
import {
  DirListings,
  FileTreeEntry,
  FileTreeRow,
  ancestorDirs,
  visibleTreeRows
} from '../utils/file-tree';
import { YokoIconComponent } from '../ui/yoko-icon.component';

/**
 * Lazily-loaded repository file tree for the code page sidebar (GITS-11).
 *
 * - Directory listings are fetched on demand (`GET /tree?path=`) and cached
 *   per (owner, repo, ref); switching branch/repo resets the cache.
 * - The ancestors of `selectedPath` are expanded automatically, so deep links,
 *   breadcrumbs and back/forward navigation keep the tree in sync.
 * - Navigation itself is owned by the parent (URL is the source of truth):
 *   the component only emits `openEntry`.
 */
@Component({
  selector: 'app-file-tree',
  standalone: true,
  imports: [YokoIconComponent],
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: `
    <nav aria-label="Repository files" class="text-[13px] select-none" data-testid="file-tree">
      @if (rootStatus() === 'loading' && rows().length === 0) {
        <div class="px-3 py-2 text-xs text-ink-3">Loading files…</div>
      } @else if (rootStatus() === 'error') {
        <div class="px-3 py-2 text-xs text-[#C92A2A]">
          Failed to load files.
          <button type="button" (click)="retry('')" class="underline cursor-pointer">Retry</button>
        </div>
      } @else if (rows().length === 0) {
        <div class="px-3 py-2 text-xs text-ink-3">No files.</div>
      }
      <ul class="py-1">
        @for (row of rows(); track row.entry.path) {
          <li>
            <div class="group flex items-center rounded-md pr-2 hover:bg-surface-sub"
                 [class.bg-accent-wash]="row.entry.path === selectedPath()"
                 [style.padding-left.px]="4 + row.depth * 14">
              @if (row.entry.type === 'tree') {
                <button type="button"
                        (click)="toggleDir(row.entry)"
                        [attr.aria-expanded]="row.expanded"
                        [attr.aria-label]="(row.expanded ? 'Collapse ' : 'Expand ') + row.entry.name"
                        data-testid="file-tree-toggle"
                        class="w-5 h-6 mr-0.5 shrink-0 flex items-center justify-center rounded-sm text-ink-2 hover:text-ink-1 focus-visible:-outline-offset-2 cursor-pointer">
                  <app-yoko-icon name="chevronRight" [size]="14" class="transition-transform" [class.rotate-90]="row.expanded"></app-yoko-icon>
                </button>
              } @else {
                <span class="w-5 mr-0.5 shrink-0" aria-hidden="true"></span>
              }
              <button type="button"
                      (click)="open(row)"
                      [attr.aria-current]="row.entry.path === selectedPath() ? 'page' : null"
                      [title]="row.entry.path"
                      [attr.data-path]="row.entry.path"
                      data-testid="file-tree-item"
                      class="flex-1 min-w-0 flex items-center gap-1.5 py-1 text-left cursor-pointer">
                <app-yoko-icon
                  [name]="row.entry.type === 'tree' ? 'folder' : 'file'"
                  [size]="16"
                  [class]="row.entry.path === selectedPath() ? 'text-accent-hover' : (row.entry.type === 'tree' ? 'text-accent-hover' : 'text-ink-2')"
                ></app-yoko-icon>
                <span class="truncate"
                      [class]="row.entry.path === selectedPath() ? 'text-accent-hover font-semibold' : (row.entry.type === 'tree' ? 'text-ink-1 font-medium' : 'text-ink-2')">{{ row.entry.name }}</span>
              </button>
            </div>
            @if (row.expanded && row.status === 'loading') {
              <div class="py-1 text-xs text-ink-3" [style.padding-left.px]="28 + (row.depth + 1) * 14">Loading…</div>
            } @else if (row.expanded && row.status === 'error') {
              <div class="py-1 text-xs text-[#C92A2A]" [style.padding-left.px]="28 + (row.depth + 1) * 14">
                Failed to load.
                <button type="button" (click)="retry(row.entry.path)" class="underline cursor-pointer">Retry</button>
              </div>
            }
          </li>
        }
      </ul>
    </nav>
  `
})
export class FileTreeComponent {
  private readonly api = inject(ApiService);
  private readonly host = inject<ElementRef<HTMLElement>>(ElementRef);

  readonly owner = input.required<string>();
  readonly repo = input.required<string>();
  /** Branch to browse ('' = repository default). */
  readonly ref = input<string>('');
  /** Path currently shown in the viewer ('' = root). */
  readonly selectedPath = input<string>('');
  /** Whether `selectedPath` is a directory (its own listing is then expanded). */
  readonly selectedIsDir = input<boolean>(true);
  /** Optional listing the parent already loaded, reused to avoid a duplicate request. */
  readonly knownListing = input<{ path: string; entries: TreeEntry[] } | null>(null);

  /** Emitted when the user picks a file or directory. */
  readonly openEntry = output<FileTreeEntry>();

  private readonly listings = signal<DirListings>({});
  private readonly expanded = signal<ReadonlySet<string>>(new Set<string>());
  /** Bumped on reset so responses for a previous repo/branch are ignored. */
  private generation = 0;

  readonly rows = computed<FileTreeRow[]>(() => visibleTreeRows(this.listings(), this.expanded()));
  readonly rootStatus = computed(() => this.listings()['']?.status ?? 'loading');

  constructor() {
    // Reset when repository or branch changes.
    effect(() => {
      const key = `${this.owner()}/${this.repo()}@${this.ref()}`;
      untracked(() => this.reset(key));
    });

    // Reuse a listing the parent already fetched.
    effect(() => {
      const known = this.knownListing();
      if (!known) {
        return;
      }
      untracked(() => {
        const current = this.listings()[known.path];
        if (current?.status !== 'loaded') {
          this.listings.update((l) => ({ ...l, [known.path]: { status: 'loaded', entries: known.entries } }));
        }
      });
    });

    // Keep the selected path visible: expand + load its ancestors (and itself for directories).
    effect(() => {
      const path = this.selectedPath();
      const isDir = this.selectedIsDir();
      this.owner();
      this.repo();
      this.ref();
      untracked(() => this.reveal(path, isDir));
    });
  }

  private resetKey = '';

  private reset(key: string): void {
    if (key === this.resetKey) {
      return;
    }
    this.resetKey = key;
    this.generation++;
    this.listings.set({});
    this.expanded.set(new Set<string>());
    this.ensureLoaded('');
  }

  private reveal(path: string, isDir: boolean): void {
    const dirs = ancestorDirs(path, isDir);
    if (dirs.length) {
      const next = new Set(this.expanded());
      dirs.forEach((d) => next.add(d));
      this.expanded.set(next);
    }
    this.ensureLoaded('');
    dirs.forEach((d) => this.ensureLoaded(d));
    this.scrollSelectedIntoView(path);
  }

  toggleDir(entry: FileTreeEntry): void {
    const next = new Set(this.expanded());
    if (next.has(entry.path)) {
      next.delete(entry.path);
    } else {
      next.add(entry.path);
      this.ensureLoaded(entry.path);
    }
    this.expanded.set(next);
  }

  open(row: FileTreeRow): void {
    if (row.entry.type === 'tree' && !row.expanded) {
      this.toggleDir(row.entry);
    }
    this.openEntry.emit(row.entry);
  }

  retry(path: string): void {
    this.listings.update((l) => {
      const next = { ...l };
      delete next[path];
      return next;
    });
    this.ensureLoaded(path);
  }

  private ensureLoaded(path: string): void {
    const owner = this.owner();
    const repo = this.repo();
    if (!owner || !repo || this.listings()[path]) {
      return;
    }
    const gen = this.generation;
    this.listings.update((l) => ({ ...l, [path]: { status: 'loading', entries: [] } }));
    this.api.getTree(owner, repo, this.ref(), path).subscribe({
      next: (res) => {
        if (gen !== this.generation) {
          return;
        }
        this.listings.update((l) => ({ ...l, [path]: { status: 'loaded', entries: res.entries || [] } }));
      },
      error: () => {
        if (gen !== this.generation) {
          return;
        }
        this.listings.update((l) => ({ ...l, [path]: { status: 'error', entries: [] } }));
      }
    });
  }

  private scrollSelectedIntoView(path: string): void {
    if (!path || typeof window === 'undefined') {
      return;
    }
    // Wait for the rows to render (listings may still be loading).
    setTimeout(() => {
      const el = Array.from(this.host.nativeElement.querySelectorAll<HTMLElement>('[data-testid="file-tree-item"]'))
        .find((b) => b.dataset['path'] === path);
      el?.scrollIntoView({ block: 'nearest' });
    }, 150);
  }
}
