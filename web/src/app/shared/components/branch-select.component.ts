import {
  Component,
  DestroyRef,
  ElementRef,
  HostListener,
  ViewChild,
  inject,
  computed,
  input,
  output,
  signal
} from '@angular/core';
import { CommonModule } from '@angular/common';
import { BranchItem, TagItem } from '../../core/models/api.models';
import { isTagRef, sortTagsNewestFirst } from '../utils/ref-picker';
import { YokoIconComponent } from '../ui/yoko-icon.component';
import { computeDropdownPosition } from '../utils/dropdown-position';

let nextBranchSelectInstanceId = 0;

/**
 * Sorts branches so the repository's default branch (`isDefault === true`) is ALWAYS placed first,
 * followed by all remaining branches sorted alphabetically by short name.
 */
export function sortBranchesDefaultFirst(branches: readonly BranchItem[]): BranchItem[] {
  return [...branches].sort((a, b) => {
    if (Boolean(a.isDefault) !== Boolean(b.isDefault)) {
      return a.isDefault ? -1 : 1;
    }
    return a.name.localeCompare(b.name);
  });
}

@Component({
  selector: 'app-branch-select',
  standalone: true,
  imports: [CommonModule, YokoIconComponent],
  host: {
    '[class.block]': 'fullWidth()',
    '[class.w-full]': 'fullWidth()',
    '[class.inline-block]': '!fullWidth()'
  },
  template: `
    <button #triggerBtn
            [id]="resolvedButtonId()"
            type="button"
            aria-haspopup="listbox"
            [attr.aria-expanded]="isOpen()"
            [attr.aria-controls]="listboxId"
            [attr.aria-labelledby]="triggerAriaLabelledBy()"
            [disabled]="disabled() || orderedBranches().length === 0"
            (click)="toggleDropdown($event)"
            (keydown)="onTriggerKeydown($event)"
            class="branch-select-trigger min-h-9 px-2.5 sm:px-3 py-1.5 rounded-md bg-white hover:bg-surface-sub disabled:opacity-60 border border-line text-ink-1 text-xs transition cursor-pointer inline-flex items-center justify-between gap-2"
            [class.w-full]="fullWidth()"
            [class.min-w-[9.25rem]]="!fullWidth()"
            [class.max-w-[14.5rem]]="!fullWidth()"
            [class.sm:max-w-[18rem]]="!fullWidth()">
      <span class="inline-flex items-center gap-1.5 min-w-0">
        <app-yoko-icon [name]="selectedIsTag() ? 'tag' : 'path'" [size]="16" class="text-ink-2"
                       [attr.data-testid]="selectedIsTag() ? 'ref-select-tag-icon' : null"></app-yoko-icon>
        <span class="font-mono font-semibold text-ink-1 truncate">
          {{ selectedBranch()?.name || fallbackDisplayName() }}
        </span>
        @if (selectedBranch()?.isDefault) {
          <span class="e-pill e-pill-accent text-[11px] shrink-0">
            default
          </span>
        }
        @if (selectedBranch()?.isProtected) {
          <app-yoko-icon name="lock" [size]="14" class="text-ink-2 shrink-0" title="Protected branch" aria-label="Protected branch" data-testid="branch-protected-icon"></app-yoko-icon>
        }
      </span>

      <app-yoko-icon
        name="chevronDown"
        [size]="14"
        class="text-ink-2 transition-transform duration-150"
        [class.rotate-180]="isOpen()"
      ></app-yoko-icon>
    </button>

    <!-- Rendered in the browser top layer via the Popover API; placed just below the trigger (GITS-19) -->
    <div #popoverPanel
         [id]="popoverId"
         [attr.popover]="'auto'"
         (toggle)="onPopoverToggle($event)"
         (keydown)="onPopoverKeydown($event)"
         class="branch-select-popover w-72 sm:w-80 max-w-[calc(100vw-1rem)] rounded-lg border border-line bg-white p-0 text-ink-1 z-50 overflow-hidden">
      <!-- Dropdown Header -->
      <div class="px-3 py-2 bg-surface-sub border-b border-line-soft flex items-center justify-between gap-2">
        <span class="text-xs font-semibold text-ink-1">{{ tagsEnabled() ? 'Switch branch or tag' : headerLabel() }}</span>
        <span class="text-[11px] font-medium text-ink-3">
          @if (activeTab() === 'tags') {
            {{ orderedTags().length }} {{ orderedTags().length === 1 ? 'tag' : 'tags' }}
          } @else {
            {{ orderedBranches().length }} {{ orderedBranches().length === 1 ? 'branch' : 'branches' }}
          }
        </span>
      </div>

      <!-- GITS-34: Branches | Tags switch (code page) -->
      @if (tagsEnabled()) {
        <div class="px-2 pt-2 bg-white" data-testid="ref-select-tabs">
          <div role="group" aria-label="Reference type" class="e-seg w-full">
            <button type="button" class="e-seg-btn flex-1 justify-center"
                    data-testid="ref-select-tab-branches"
                    [attr.aria-pressed]="activeTab() === 'branches'"
                    (click)="setTab('branches')">
              <app-yoko-icon name="path" [size]="14"></app-yoko-icon>
              <span>Branches</span>
            </button>
            <button type="button" class="e-seg-btn flex-1 justify-center"
                    data-testid="ref-select-tab-tags"
                    [attr.aria-pressed]="activeTab() === 'tags'"
                    (click)="setTab('tags')">
              <app-yoko-icon name="tag" [size]="14"></app-yoko-icon>
              <span>Tags</span>
            </button>
          </div>
        </div>
      }

      <!-- Search Filter (shown automatically when repository has > 5 branches) -->
      @if (showFilter()) {
        <search class="p-2 border-b border-line-soft bg-white">
          <label [for]="filterInputId" class="sr-only">{{ activeTab() === 'tags' ? 'Filter tags' : 'Filter branches' }}</label>
          <input #filterInput
                 [id]="filterInputId"
                 type="search"
                 [placeholder]="activeTab() === 'tags' ? 'Filter tags…' : 'Filter branches…'"
                 autocomplete="off"
                 autocorrect="off"
                 autocapitalize="none"
                 spellcheck="false"
                 [value]="filterQuery()"
                 (input)="onFilterInput($event)"
                 (keydown)="onFilterKeydown($event)"
                 class="branch-select-filter e-input text-xs font-mono" />
        </search>
      }

      <!-- Accessible Listbox Options (Default branch is ALWAYS listed first) -->
      <div #listboxEl
           [id]="listboxId"
           role="listbox"
           [attr.aria-labelledby]="ariaLabelledBy() || resolvedButtonId()"
           class="max-h-68 overflow-y-auto p-1 divide-y divide-line-soft">
        @if (visibleItems().length === 0) {
          <div class="px-3 py-4 text-center text-xs text-ink-3" data-testid="ref-select-empty">
            @if (filterQuery().trim()) {
              No {{ activeTab() === 'tags' ? 'tags' : 'branches' }} matching <code class="font-mono text-ink-1">{{ filterQuery() }}</code>
            } @else {
              No {{ activeTab() === 'tags' ? 'tags' : 'branches' }} yet
            }
          </div>
        } @else {
          @for (b of visibleItems(); track b.refName) {
            <button type="button"
                    role="option"
                    [attr.data-branch-option]="optionValue(b)"
                    [attr.aria-selected]="isSelected(b)"
                    (click)="selectBranch(b, $event)"
                    class="branch-select-option w-full min-h-9 px-2.5 py-2 rounded-md text-left text-xs flex items-center justify-between gap-2 transition cursor-pointer"
                    [class.bg-accent-wash]="isSelected(b)"
                    [class.text-accent-hover]="isSelected(b)"
                    [class.text-ink-2]="!isSelected(b)"
                    [class.hover:bg-surface-sub]="!isSelected(b)">
              <span class="inline-flex items-center gap-2 min-w-0">
                <!-- Leading checkmark slot keeps all branch names aligned -->
                <span class="w-4 h-4 inline-flex items-center justify-center shrink-0" aria-hidden="true">
                  @if (isSelected(b)) {
                    <app-yoko-icon name="check" [size]="16" class="text-accent"></app-yoko-icon>
                  }
                </span>

                <span class="font-mono truncate"
                      [class.font-semibold]="isSelected(b) || b.isDefault"
                      [class.font-medium]="!isSelected(b) && !b.isDefault">
                  {{ b.name }}
                </span>

                @if (b.isDefault) {
                  <span class="e-pill e-pill-accent text-[11px] shrink-0">
                    default
                  </span>
                }
                @if (b.isProtected) {
                  <app-yoko-icon name="lock" [size]="14" class="text-ink-2 shrink-0" title="Protected branch" aria-label="Protected branch" data-testid="branch-protected-icon"></app-yoko-icon>
                }
              </span>

              @if (b.sha) {
                <span class="font-mono text-[11px] text-ink-3 shrink-0">
                  {{ b.sha.slice(0, 7) }}
                </span>
              }
            </button>
          }
        }
      </div>
    </div>
  `
})
export class BranchSelectComponent {
  readonly branches = input.required<BranchItem[]>();
  readonly value = input<string>('');
  readonly valueMode = input<'name' | 'refName'>('name');
  readonly buttonId = input<string>('');
  readonly ariaLabelledBy = input<string>('');
  readonly headerLabel = input<string>('Switch branch');
  readonly fullWidth = input<boolean>(false);
  /** GITS-34: tags offered next to branches (Branches | Tags switch). Tags emit their full `refs/tags/…` ref. */
  readonly tags = input<TagItem[]>([]);
  readonly tagsEnabled = input<boolean>(false);
  readonly disabled = input<boolean>(false);

  readonly valueChange = output<string>();

  @ViewChild('triggerBtn') private triggerBtnRef?: ElementRef<HTMLButtonElement>;
  @ViewChild('popoverPanel') private popoverPanelRef?: ElementRef<HTMLElement>;
  @ViewChild('listboxEl') private listboxElRef?: ElementRef<HTMLElement>;
  @ViewChild('filterInput') private filterInputRef?: ElementRef<HTMLInputElement>;

  private readonly instanceUid = ++nextBranchSelectInstanceId;
  /** Repositions the open dropdown when any scroll container (captured) or the viewport changes. */
  private readonly onViewportChange = (): void => this.repositionIfOpen();

  constructor() {
    inject(DestroyRef).onDestroy(() => this.detachViewportListeners());
  }
  readonly popoverId = `branch-select-popover-${this.instanceUid}`;
  readonly listboxId = `branch-select-listbox-${this.instanceUid}`;
  readonly filterInputId = `branch-select-filter-${this.instanceUid}`;

  readonly isOpen = signal<boolean>(false);
  readonly filterQuery = signal<string>('');
  private openViaKeyboard = false;

  readonly resolvedButtonId = computed<string>(() => {
    return this.buttonId().trim() || `branch-select-btn-${this.instanceUid}`;
  });

  readonly triggerAriaLabelledBy = computed<string | null>(() => {
    const ext = this.ariaLabelledBy().trim();
    if (!ext) {
      return null;
    }
    return `${ext} ${this.resolvedButtonId()}`;
  });

  /** Always places the default branch (`isDefault: true`) first, then alphabetical. */
  readonly orderedBranches = computed<BranchItem[]>(() => {
    return sortBranchesDefaultFirst(this.branches() ?? []);
  });

  /**
   * GITS-34: tags as picker items (never default/protected), newest version first. The SHA is not shown:
   * for annotated tags it is the tag object, not the commit, which would be misleading next to branches.
   */
  readonly orderedTags = computed<BranchItem[]>(() =>
    sortTagsNewestFirst(this.tags() ?? []).map((t) => ({ name: t.name, refName: t.refName, sha: '', isDefault: false }))
  );

  /** Which list the dropdown shows; reset to the selected ref's kind whenever it opens. */
  readonly activeTab = signal<'branches' | 'tags'>('branches');

  readonly selectedIsTag = computed<boolean>(() => isTagRef(this.value()));

  private readonly activeItems = computed<BranchItem[]>(() =>
    this.activeTab() === 'tags' ? this.orderedTags() : this.orderedBranches()
  );

  readonly showFilter = computed<boolean>(() => this.activeItems().length > 5);

  /** Options shown in the listbox: the active list (branches or tags), filtered. */
  readonly visibleItems = computed<BranchItem[]>(() => {
    const all = this.activeItems();
    const q = this.filterQuery().trim().toLowerCase();
    if (!q) {
      return all;
    }
    return all.filter((b) => b.name.toLowerCase().includes(q));
  });

  setTab(tab: 'branches' | 'tags'): void {
    this.activeTab.set(tab);
    this.filterQuery.set('');
  }

  readonly selectedBranch = computed<BranchItem | undefined>(() => {
    const rawVal = (this.value() || '').trim();
    if (isTagRef(rawVal)) {
      return this.orderedTags().find((t) => t.refName === rawVal);
    }
    const list = this.orderedBranches();
    if (!rawVal) {
      return list[0];
    }
    const shortVal = rawVal.startsWith('refs/heads/') ? rawVal.slice('refs/heads/'.length) : rawVal;
    return (
      list.find((b) => this.optionValue(b) === rawVal) ??
      list.find((b) => b.name === shortVal) ??
      list[0]
    );
  });

  readonly fallbackDisplayName = computed<string>(() => {
    const raw = (this.value() || '').trim();
    if (!raw) {
      return 'main';
    }
    if (raw.startsWith('refs/heads/')) return raw.slice('refs/heads/'.length);
    if (isTagRef(raw)) return raw.slice('refs/tags/'.length);
    return raw;
  });

  optionValue(branch: BranchItem): string {
    if (isTagRef(branch.refName)) {
      return branch.refName;
    }
    return this.valueMode() === 'refName' ? branch.refName : branch.name;
  }

  isSelected(branch: BranchItem): boolean {
    const sel = this.selectedBranch();
    return Boolean(sel && sel.refName === branch.refName);
  }

  toggleDropdown(event: MouseEvent): void {
    event.preventDefault();
    const popover = this.popoverPanelRef?.nativeElement;
    const trigger = this.triggerBtnRef?.nativeElement;
    if (!popover || !trigger) {
      return;
    }
    this.openViaKeyboard = event.detail === 0;
    if (this.isPopoverOpen(popover)) {
      this.closeDropdown({ restoreFocus: this.openViaKeyboard, fromPointer: !this.openViaKeyboard });
    } else {
      this.filterQuery.set('');
      this.openPopover(popover, trigger);
    }
  }

  onTriggerKeydown(event: KeyboardEvent): void {
    if (event.key !== 'ArrowDown' && event.key !== 'ArrowUp') {
      return;
    }
    event.preventDefault();
    const popover = this.popoverPanelRef?.nativeElement;
    const trigger = this.triggerBtnRef?.nativeElement;
    if (!popover || !trigger) {
      return;
    }
    this.openViaKeyboard = true;
    if (!this.isPopoverOpen(popover)) {
      this.filterQuery.set('');
      this.openPopover(popover, trigger);
    } else {
      this.focusSelectedOrBoundaryOption(event.key === 'ArrowUp' ? 'last' : 'selected');
    }
  }

  onPopoverToggle(event: Event): void {
    const popover = this.popoverPanelRef?.nativeElement;
    const trigger = this.triggerBtnRef?.nativeElement;
    if (!popover) {
      return;
    }
    const toggleState = (event as { newState?: string }).newState;
    const open = toggleState ? toggleState === 'open' : this.isPopoverOpen(popover);
    this.isOpen.set(open);

    if (!open) {
      this.openViaKeyboard = false;
      this.detachViewportListeners();
      return;
    }

    if (trigger) {
      this.positionBelowTrigger(popover, trigger);
    }
    this.attachViewportListeners();

    setTimeout(() => {
      if (this.showFilter() && !this.openViaKeyboard) {
        this.filterInputRef?.nativeElement.focus({ preventScroll: true });
      } else {
        this.focusSelectedOrBoundaryOption('selected');
      }
    }, 0);
  }

  onFilterInput(event: Event): void {
    const val = (event.target as HTMLInputElement).value;
    this.filterQuery.set(val);
  }

  onFilterKeydown(event: KeyboardEvent): void {
    if (event.key === 'ArrowDown') {
      event.preventDefault();
      this.focusSelectedOrBoundaryOption('first');
    }
  }

  onPopoverKeydown(event: KeyboardEvent): void {
    if (event.key === 'Escape') {
      event.preventDefault();
      event.stopPropagation();
      this.closeDropdown({ restoreFocus: true, fromPointer: false });
      return;
    }

    if (event.key === 'Tab') {
      this.closeDropdown({ restoreFocus: false, fromPointer: false });
      return;
    }

    const options = this.getOptionButtons();
    if (options.length === 0) {
      return;
    }

    const active = document.activeElement as HTMLButtonElement | null;
    const currentIdx = active ? options.indexOf(active) : -1;

    if (event.key === 'Home') {
      if (active !== this.filterInputRef?.nativeElement) {
        event.preventDefault();
        options[0].focus({ preventScroll: true });
        options[0].scrollIntoView({ block: 'nearest' });
      }
      return;
    }

    if (event.key === 'End') {
      if (active !== this.filterInputRef?.nativeElement) {
        event.preventDefault();
        const last = options[options.length - 1];
        last.focus({ preventScroll: true });
        last.scrollIntoView({ block: 'nearest' });
      }
      return;
    }

    if (event.key === 'ArrowDown' || event.key === 'ArrowUp') {
      event.preventDefault();
      const delta = event.key === 'ArrowUp' ? -1 : 1;
      const nextIdx =
        currentIdx < 0
          ? delta > 0
            ? 0
            : options.length - 1
          : (currentIdx + delta + options.length) % options.length;
      options[nextIdx].focus({ preventScroll: true });
      options[nextIdx].scrollIntoView({ block: 'nearest' });
    }
  }

  selectBranch(branch: BranchItem, event: MouseEvent): void {
    const nextVal = this.optionValue(branch);
    const fromPointer = event.detail > 0;
    this.closeDropdown({ restoreFocus: true, fromPointer });
    if (nextVal !== this.value()) {
      this.valueChange.emit(nextVal);
    }
  }

  private repositionIfOpen(): void {
    const popover = this.popoverPanelRef?.nativeElement;
    const trigger = this.triggerBtnRef?.nativeElement;
    if (this.isOpen() && popover && trigger) {
      this.positionBelowTrigger(popover, trigger);
    }
  }

  private attachViewportListeners(): void {
    if (typeof window === 'undefined') {
      return;
    }
    window.addEventListener('resize', this.onViewportChange, { passive: true });
    // Capture phase so scrolling any ancestor container (not just the window) keeps it anchored.
    window.addEventListener('scroll', this.onViewportChange, { capture: true, passive: true });
  }

  private detachViewportListeners(): void {
    if (typeof window === 'undefined') {
      return;
    }
    window.removeEventListener('resize', this.onViewportChange);
    window.removeEventListener('scroll', this.onViewportChange, { capture: true });
  }

  @HostListener('document:pointerdown', ['$event'])
  onDocumentPointerDown(event: PointerEvent): void {
    if (!this.isOpen() || this.supportsNativePopover()) {
      return;
    }
    const target = event.target as Node | null;
    if (!target) {
      return;
    }
    const trigger = this.triggerBtnRef?.nativeElement;
    const popover = this.popoverPanelRef?.nativeElement;
    if (trigger?.contains(target) || popover?.contains(target)) {
      return;
    }
    this.closeDropdown({ restoreFocus: false, fromPointer: true });
  }

  private focusSelectedOrBoundaryOption(mode: 'selected' | 'first' | 'last'): void {
    const options = this.getOptionButtons();
    if (options.length === 0) {
      return;
    }
    let target = options[0];
    if (mode === 'last') {
      target = options[options.length - 1];
    } else if (mode === 'selected') {
      const selectedEl = options.find((btn) => btn.getAttribute('aria-selected') === 'true');
      if (selectedEl) {
        target = selectedEl;
      }
    }
    target.focus({ preventScroll: true });
    target.scrollIntoView({ block: 'nearest' });
  }

  private getOptionButtons(): HTMLButtonElement[] {
    const listbox = this.listboxElRef?.nativeElement;
    if (!listbox) {
      return [];
    }
    return Array.from(listbox.querySelectorAll<HTMLButtonElement>('button[role="option"]')).filter(
      (btn) => !btn.disabled
    );
  }

  /**
   * GITS-19: always place the dropdown from the trigger's viewport rect. CSS anchor positioning
   * is not relied on (no `position-anchor` is declared), which previously left the popover at the
   * stylesheet's fixed fallback on the left side of the screen in anchor-capable browsers.
   */
  private positionBelowTrigger(popover: HTMLElement, trigger: HTMLElement): void {
    if (typeof window === 'undefined') {
      return;
    }
    const triggerRect = trigger.getBoundingClientRect();
    const viewport = { width: window.innerWidth, height: window.innerHeight };
    const first = computeDropdownPosition(triggerRect, { width: 0, height: 0 }, viewport);
    popover.style.minWidth = `${first.minWidth}px`;

    const menuRect = popover.getBoundingClientRect();
    const pos = computeDropdownPosition(triggerRect, { width: menuRect.width, height: menuRect.height }, viewport);
    popover.style.left = `${pos.left}px`;
    popover.style.top = `${pos.top}px`;
    popover.dataset['placement'] = pos.placement;
  }

  private openPopover(popover: HTMLElement, source: HTMLElement): void {
    this.activeTab.set(this.tagsEnabled() && this.selectedIsTag() ? 'tags' : 'branches');
    const anyPopover = popover as HTMLElement & {
      showPopover?: (options?: { source?: HTMLElement }) => void;
    };
    if (typeof anyPopover.showPopover === 'function') {
      try {
        anyPopover.showPopover({ source });
      } catch {
        anyPopover.showPopover();
      }
      // Place it before the next paint; the async `toggle` event repositions again once open.
      this.positionBelowTrigger(popover, source);
      return;
    }
    popover.classList.add(':popover-open');
    this.onPopoverToggle({ newState: 'open' } as unknown as Event);
  }

  private closeDropdown(opts: { restoreFocus: boolean; fromPointer: boolean }): void {
    const popover = this.popoverPanelRef?.nativeElement;
    const trigger = this.triggerBtnRef?.nativeElement;
    if (!popover || !this.isPopoverOpen(popover)) {
      return;
    }
    if (opts.restoreFocus && trigger) {
      try {
        (trigger as HTMLElement & { focus: (o?: FocusOptions & { focusVisible?: boolean }) => void }).focus({
          preventScroll: true,
          focusVisible: !opts.fromPointer
        });
      } catch {
        trigger.focus({ preventScroll: true });
      }
    }
    const anyPopover = popover as HTMLElement & { hidePopover?: () => void };
    if (typeof anyPopover.hidePopover === 'function') {
      anyPopover.hidePopover();
      return;
    }
    popover.classList.remove(':popover-open');
    this.onPopoverToggle({ newState: 'closed' } as unknown as Event);
  }

  private isPopoverOpen(popover: HTMLElement): boolean {
    try {
      if (popover.matches(':popover-open')) {
        return true;
      }
    } catch {
      // Older engines without :popover-open pseudo-class
    }
    return popover.classList.contains(':popover-open');
  }

  private supportsNativePopover(): boolean {
    return typeof HTMLElement !== 'undefined' && Object.hasOwn(HTMLElement.prototype, 'popover');
  }
}
