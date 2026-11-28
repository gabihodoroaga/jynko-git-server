import {
  Component,
  ElementRef,
  HostListener,
  ViewChild,
  computed,
  input,
  output,
  signal
} from '@angular/core';
import { CommonModule } from '@angular/common';
import { BranchItem } from '../../core/models/api.models';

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
  imports: [CommonModule],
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
            class="branch-select-trigger min-h-8 px-2.5 sm:px-3 py-1.5 rounded bg-card hover:bg-accent disabled:opacity-50 border border-input text-foreground text-xs transition cursor-pointer inline-flex items-center justify-between gap-2"
            [class.w-full]="fullWidth()"
            [class.min-w-[9.25rem]]="!fullWidth()"
            [class.max-w-[14.5rem]]="!fullWidth()"
            [class.sm:max-w-[18rem]]="!fullWidth()">
      <span class="inline-flex items-center gap-1.5 min-w-0">
        <!-- Git Branch Icon -->
        <svg aria-hidden="true" class="w-3.5 h-3.5 text-muted-foreground shrink-0" fill="none" stroke="currentColor" viewBox="0 0 24 24">
          <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2"
                d="M7 7a2 2 0 100-4 2 2 0 000 4zm0 0v10m0 0a2 2 0 100 4 2 2 0 000-4zm10-6a2 2 0 100-4 2 2 0 000 4zm0 0v1a4 4 0 01-4 4H7"></path>
        </svg>
        <span class="code-font font-semibold text-foreground truncate">
          {{ selectedBranch()?.name || fallbackDisplayName() }}
        </span>
        @if (selectedBranch()?.isDefault) {
          <span class="badge font-sans shrink-0" data-variant="secondary">
            default
          </span>
        }
        @if (selectedBranch()?.isProtected) {
          <svg aria-label="protected" role="img" class="w-3 h-3 text-warning shrink-0" fill="none" stroke="currentColor" viewBox="0 0 24 24"><title>Protected branch</title><path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M12 15v2m-6 4h12a2 2 0 002-2v-6a2 2 0 00-2-2H6a2 2 0 00-2 2v6a2 2 0 002 2zm10-10V7a4 4 0 00-8 0v4h8z"></path></svg>
        }
      </span>

      <svg aria-hidden="true"
           class="w-3.5 h-3.5 text-muted-foreground shrink-0 transition-transform duration-150"
           [class.rotate-180]="isOpen()"
           fill="none" stroke="currentColor" viewBox="0 0 24 24">
        <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M19 9l-7 7-7-7"></path>
      </svg>
    </button>

    <!-- Immediately follows trigger; rendered in browser top-layer via Popover API -->
    <div #popoverPanel
         [id]="popoverId"
         [attr.popover]="'auto'"
         (toggle)="onPopoverToggle($event)"
         (keydown)="onPopoverKeydown($event)"
         class="branch-select-popover w-72 sm:w-80 max-w-[calc(100vw-1rem)] rounded border border-border bg-card shadow-md p-0 text-foreground z-50 overflow-hidden">
      <!-- Dropdown Header -->
      <div class="px-3 py-2 bg-faint border-b border-border flex items-center justify-between gap-2">
        <span class="text-[11px] font-semibold text-foreground">{{ headerLabel() }}</span>
        <span class="text-[10px] font-medium text-muted-foreground">
          {{ orderedBranches().length }} {{ orderedBranches().length === 1 ? 'branch' : 'branches' }}
        </span>
      </div>

      <!-- Search Filter (shown automatically when repository has > 5 branches) -->
      @if (showFilter()) {
        <search class="p-2 border-b border-border bg-card">
          <label [for]="filterInputId" class="sr-only">Filter branches</label>
          <input #filterInput
                 [id]="filterInputId"
                 type="search"
                 placeholder="Filter branches…"
                 autocomplete="off"
                 autocorrect="off"
                 autocapitalize="none"
                 spellcheck="false"
                 [value]="filterQuery()"
                 (input)="onFilterInput($event)"
                 (keydown)="onFilterKeydown($event)"
                 class="branch-select-filter ot-input w-full min-h-8 px-2.5 py-1 text-xs code-font" />
        </search>
      }

      <!-- Accessible Listbox Options (Default branch is ALWAYS listed first) -->
      <div #listboxEl
           [id]="listboxId"
           role="listbox"
           [attr.aria-labelledby]="ariaLabelledBy() || resolvedButtonId()"
           class="max-h-68 overflow-y-auto p-1 divide-y divide-border">
        @if (filteredBranches().length === 0) {
          <div class="px-3 py-4 text-center text-xs text-muted-foreground">
            No branches matching <code class="code-font text-foreground">{{ filterQuery() }}</code>
          </div>
        } @else {
          @for (b of filteredBranches(); track b.refName) {
            <button type="button"
                    role="option"
                    [attr.data-branch-option]="optionValue(b)"
                    [attr.aria-selected]="isSelected(b)"
                    (click)="selectBranch(b, $event)"
                    class="branch-select-option w-full min-h-9 px-2.5 py-2 rounded text-left text-xs flex items-center justify-between gap-2 transition cursor-pointer"
                    [class.bg-accent]="isSelected(b)"
                    [class.text-foreground]="isSelected(b)"
                    [class.text-muted-foreground]="!isSelected(b)"
                    [class.hover:bg-faint]="!isSelected(b)">
              <span class="inline-flex items-center gap-2 min-w-0">
                <!-- Leading checkmark slot keeps all branch names aligned -->
                <span class="w-4 h-4 inline-flex items-center justify-center shrink-0" aria-hidden="true">
                  @if (isSelected(b)) {
                    <svg class="w-3.5 h-3.5 text-foreground" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                      <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2.5" d="M5 13l4 4L19 7"></path>
                    </svg>
                  }
                </span>

                <span class="code-font truncate text-foreground"
                      [class.font-semibold]="isSelected(b) || b.isDefault"
                      [class.font-medium]="!isSelected(b) && !b.isDefault">
                  {{ b.name }}
                </span>

                @if (b.isDefault) {
                  <span class="badge font-sans shrink-0" data-variant="secondary">
                    default
                  </span>
                }
                @if (b.isProtected) {
                  <svg aria-label="protected" role="img" class="w-3 h-3 text-warning shrink-0" fill="none" stroke="currentColor" viewBox="0 0 24 24"><title>Protected branch</title><path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M12 15v2m-6 4h12a2 2 0 002-2v-6a2 2 0 00-2-2H6a2 2 0 00-2 2v6a2 2 0 002 2zm10-10V7a4 4 0 00-8 0v4h8z"></path></svg>
                }
              </span>

              @if (b.sha) {
                <span class="code-font text-[11px] text-faint-foreground shrink-0">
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
  readonly disabled = input<boolean>(false);

  readonly valueChange = output<string>();

  @ViewChild('triggerBtn') private triggerBtnRef?: ElementRef<HTMLButtonElement>;
  @ViewChild('popoverPanel') private popoverPanelRef?: ElementRef<HTMLElement>;
  @ViewChild('listboxEl') private listboxElRef?: ElementRef<HTMLElement>;
  @ViewChild('filterInput') private filterInputRef?: ElementRef<HTMLInputElement>;

  private readonly instanceUid = ++nextBranchSelectInstanceId;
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

  readonly showFilter = computed<boolean>(() => this.orderedBranches().length > 5);

  readonly filteredBranches = computed<BranchItem[]>(() => {
    const all = this.orderedBranches();
    const q = this.filterQuery().trim().toLowerCase();
    if (!q) {
      return all;
    }
    return all.filter((b) => b.name.toLowerCase().includes(q));
  });

  readonly selectedBranch = computed<BranchItem | undefined>(() => {
    const list = this.orderedBranches();
    const rawVal = (this.value() || '').trim();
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
    return raw.startsWith('refs/heads/') ? raw.slice('refs/heads/'.length) : raw;
  });

  optionValue(branch: BranchItem): string {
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
      return;
    }

    if (trigger && !this.supportsAnchorPositioning()) {
      this.positionFallback(popover, trigger);
    }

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

  @HostListener('window:resize')
  @HostListener('window:scroll')
  onViewportChange(): void {
    if (!this.isOpen() || this.supportsAnchorPositioning()) {
      return;
    }
    const popover = this.popoverPanelRef?.nativeElement;
    const trigger = this.triggerBtnRef?.nativeElement;
    if (popover && trigger) {
      this.positionFallback(popover, trigger);
    }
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

  private positionFallback(popover: HTMLElement, trigger: HTMLElement): void {
    if (typeof window === 'undefined') {
      return;
    }
    const triggerRect = trigger.getBoundingClientRect();
    const minWidth = Math.min(Math.max(triggerRect.width, 272), window.innerWidth - 16);
    popover.style.minWidth = `${Math.round(minWidth)}px`;

    const menuRect = popover.getBoundingClientRect();
    const menuWidth = menuRect.width || minWidth;
    const menuHeight = menuRect.height || 240;
    const margin = 8;

    let left = triggerRect.left;
    if (left + menuWidth > window.innerWidth - margin) {
      left = Math.max(margin, window.innerWidth - menuWidth - margin);
    }
    if (left < margin) {
      left = margin;
    }

    let top = triggerRect.bottom + 6;
    if (top + menuHeight > window.innerHeight - margin && triggerRect.top - menuHeight - 6 >= margin) {
      top = triggerRect.top - menuHeight - 6;
    }

    popover.style.left = `${Math.round(left)}px`;
    popover.style.top = `${Math.round(top)}px`;
  }

  private openPopover(popover: HTMLElement, source: HTMLElement): void {
    const anyPopover = popover as HTMLElement & {
      showPopover?: (options?: { source?: HTMLElement }) => void;
    };
    if (typeof anyPopover.showPopover === 'function') {
      try {
        anyPopover.showPopover({ source });
      } catch {
        anyPopover.showPopover();
      }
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

  private supportsAnchorPositioning(): boolean {
    return typeof CSS !== 'undefined' && typeof CSS.supports === 'function' && CSS.supports('position-area', 'block-end');
  }
}
