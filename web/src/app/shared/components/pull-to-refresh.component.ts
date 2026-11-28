import { Component, NgZone, OnDestroy, OnInit, computed, inject, signal } from '@angular/core';
import { PwaService } from '../../core/services/pwa.service';

/** Finger travel (after resistance) required to trigger a refresh. */
export const PULL_THRESHOLD_PX = 72;
/** Maximum visual travel of the indicator. */
const PULL_MAX_PX = 120;
/** Dampens finger movement so the indicator feels "elastic". */
const PULL_RESISTANCE = 0.5;

/**
 * Converts raw vertical finger movement into indicator travel (with resistance, clamped).
 */
export function pullDistance(rawDeltaY: number): number {
  if (rawDeltaY <= 0) {
    return 0;
  }
  return Math.min(PULL_MAX_PX, rawDeltaY * PULL_RESISTANCE);
}

/**
 * Pull-to-refresh gesture for the installed (standalone) PWA.
 *
 * Standalone PWAs have no browser chrome, so users have no reload button and (on iOS) no native
 * pull-to-refresh. When the page is scrolled to the very top, dragging down past the threshold
 * calls `PwaService.refreshApp()`, which reloads the app and applies any pending deployment.
 *
 * In a regular browser tab the gesture is disabled so it never competes with the browser's own
 * pull-to-refresh.
 */
@Component({
  selector: 'app-pull-to-refresh',
  standalone: true,
  template: `
    @if (pwa.isStandalone() && (distance() > 0 || pwa.reloading())) {
      <div class="fixed inset-x-0 z-50 flex justify-center pointer-events-none"
           [style.top]="'calc(env(safe-area-inset-top) + 0.5rem)'"
           [style.transform]="'translateY(' + indicatorOffset() + 'px)'"
           [style.transition]="dragging() ? 'none' : 'transform 200ms ease-out'"
           aria-hidden="true">
        <div class="w-10 h-10 rounded-full bg-card border border-border shadow-md flex items-center justify-center"
             [class.text-foreground]="armed() || pwa.reloading()"
             [class.text-muted-foreground]="!armed() && !pwa.reloading()"
             [style.opacity]="pwa.reloading() ? 1 : 0.4 + progress() * 0.6">
          @if (pwa.reloading()) {
            <svg class="w-5 h-5 animate-spin" fill="none" viewBox="0 0 24 24">
              <circle class="opacity-25" cx="12" cy="12" r="10" stroke="currentColor" stroke-width="3"></circle>
              <path class="opacity-90" fill="currentColor" d="M4 12a8 8 0 018-8v3a5 5 0 00-5 5H4z"></path>
            </svg>
          } @else {
            <svg class="w-5 h-5" fill="none" stroke="currentColor" viewBox="0 0 24 24"
                 [style.transform]="'rotate(' + progress() * 270 + 'deg)'">
              <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2"
                    d="M4 4v5h.582m15.356 2A8.001 8.001 0 004.582 9m0 0H9m11 11v-5h-.581m0 0a8.003 8.003 0 01-15.357-2m15.357 2H15"></path>
            </svg>
          }
        </div>
      </div>
      @if (armed() && !pwa.reloading()) {
        <span class="sr-only">Release to refresh</span>
      }
    }
  `
})
export class PullToRefreshComponent implements OnInit, OnDestroy {
  readonly pwa = inject(PwaService);
  private readonly zone = inject(NgZone);

  readonly distance = signal<number>(0);
  readonly dragging = signal<boolean>(false);

  readonly progress = computed(() => Math.min(1, this.distance() / PULL_THRESHOLD_PX));
  readonly armed = computed(() => this.distance() >= PULL_THRESHOLD_PX);
  readonly indicatorOffset = computed(() => (this.pwa.reloading() ? PULL_THRESHOLD_PX / 2 : this.distance() - 48));

  private startY: number | null = null;
  private startX = 0;
  private abortGesture = false;

  private readonly onTouchStart = (e: TouchEvent) => this.handleTouchStart(e);
  private readonly onTouchMove = (e: TouchEvent) => this.handleTouchMove(e);
  private readonly onTouchEnd = () => this.handleTouchEnd();

  ngOnInit(): void {
    if (typeof document === 'undefined') return;
    // Registered outside Angular so every touchmove does not trigger change detection;
    // signal writes still schedule rendering of this component.
    this.zone.runOutsideAngular(() => {
      document.addEventListener('touchstart', this.onTouchStart, { passive: true });
      document.addEventListener('touchmove', this.onTouchMove, { passive: false });
      document.addEventListener('touchend', this.onTouchEnd, { passive: true });
      document.addEventListener('touchcancel', this.onTouchEnd, { passive: true });
    });
  }

  ngOnDestroy(): void {
    if (typeof document === 'undefined') return;
    document.removeEventListener('touchstart', this.onTouchStart);
    document.removeEventListener('touchmove', this.onTouchMove);
    document.removeEventListener('touchend', this.onTouchEnd);
    document.removeEventListener('touchcancel', this.onTouchEnd);
  }

  private handleTouchStart(e: TouchEvent): void {
    this.reset();
    if (!this.pwa.isStandalone() || this.pwa.reloading() || e.touches.length !== 1) {
      return;
    }
    if (window.scrollY > 0 || isInsideScrolledOrModalArea(e.target)) {
      return;
    }
    this.startY = e.touches[0].clientY;
    this.startX = e.touches[0].clientX;
  }

  private handleTouchMove(e: TouchEvent): void {
    if (this.startY === null || this.abortGesture) {
      return;
    }
    if (e.touches.length !== 1 || window.scrollY > 0) {
      this.cancel();
      return;
    }
    const dy = e.touches[0].clientY - this.startY;
    const dx = e.touches[0].clientX - this.startX;

    // Horizontal swipes (code views, tab bars) and upward scrolls are not pulls.
    if (!this.dragging() && (dy <= 0 || Math.abs(dx) > Math.abs(dy))) {
      if (Math.abs(dx) > 10 || dy < -10) {
        this.cancel();
      }
      return;
    }

    this.dragging.set(true);
    this.distance.set(pullDistance(dy));
    // Keep the page from rubber-banding while the indicator is being pulled.
    if (e.cancelable && dy > 0) {
      e.preventDefault();
    }
  }

  private handleTouchEnd(): void {
    const shouldRefresh = this.dragging() && this.armed() && !this.abortGesture;
    this.reset();
    if (shouldRefresh) {
      this.zone.run(() => void this.pwa.refreshApp());
    }
  }

  private cancel(): void {
    this.abortGesture = true;
    this.distance.set(0);
    this.dragging.set(false);
  }

  private reset(): void {
    this.startY = null;
    this.abortGesture = false;
    this.distance.set(0);
    this.dragging.set(false);
  }
}

/**
 * True when the touch starts inside an open dialog/popover or inside a nested scroll container
 * that is not at its top, so pulling there should scroll that element instead of refreshing.
 */
function isInsideScrolledOrModalArea(target: EventTarget | null): boolean {
  let el = target instanceof Element ? target : null;
  while (el && el !== document.body && el !== document.documentElement) {
    if (el instanceof HTMLDialogElement && el.open) {
      return true;
    }
    if (isPopoverOpen(el)) {
      return true;
    }
    if (el.scrollTop > 0) {
      return true;
    }
    el = el.parentElement;
  }
  return false;
}

function isPopoverOpen(el: Element): boolean {
  try {
    return el.matches(':popover-open');
  } catch {
    // Browsers without the Popover API reject the selector
    return false;
  }
}
