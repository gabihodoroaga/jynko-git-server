import { Component, computed, input } from '@angular/core';
import { Repository } from '../../core/models/api.models';
import { csrMirrorDetails } from '../../shared/utils/repo-header';

/** Shared size for all repository pills in the top bar and the home page list (GITS-24, GITS-33). */
export const REPO_BADGE_CLASS = 'e-pill h-5 text-[11px] leading-none whitespace-nowrap';

let nextTooltipId = 0;

/**
 * Repository badges shown next to the repo name in the top bar breadcrumb (GITS-14):
 * visibility, the user's role and (for CSR mirrors) a "CSR mirror" badge whose
 * details are in a hover/focus tooltip.
 *
 * GITS-33: also used on the home page repo list (`variant="list"`): no role pill (it is per-repo
 * context the list does not load) and the CSR mirror pill stays visible on small screens.
 */
@Component({
  selector: 'app-repo-badges',
  standalone: true,
  host: { class: 'flex items-center gap-1.5 min-w-0' },
  template: `
    <!-- GITS-24: all repo pills share one size (badgeClass) so private / role / CSR mirror line up -->
    <span [class]="badgeClass + ' shrink-0'"
          data-testid="repo-visibility-badge"
          [class.e-pill-accent]="repository().visibility === 'internal'"
          [class.e-pill-neutral]="repository().visibility !== 'internal'">
      {{ visibilityLabel() }}
    </span>
    @if (variant() === 'topbar') {
      <span [class]="badgeClass + ' e-pill-ok shrink-0 hidden sm:inline-flex'"
            data-testid="repo-role-badge">
        Role: {{ role() }}
      </span>
    }
    @if (csrDetails().length) {
      <span data-testid="csr-mirror-badge"
            [class]="'relative group shrink-0 items-center ' + (variant() === 'list' ? 'inline-flex' : 'hidden sm:inline-flex')">
        <span tabindex="0"
              [attr.aria-describedby]="tooltipId"
              [class]="badgeClass + ' e-pill-warn cursor-help outline-none focus-visible:ring-2 focus-visible:ring-[#3B5BDB]'">
          CSR mirror
        </span>
        <span [id]="tooltipId" role="tooltip"
              class="pointer-events-none invisible opacity-0 group-hover:visible group-hover:opacity-100 group-focus-within:visible group-focus-within:opacity-100 transition-opacity absolute left-0 top-full mt-1.5 z-40 w-max max-w-[min(22rem,80vw)] rounded-md border border-[#2A303C] bg-[#181C24] text-[#F3F4F6] text-[11px] leading-relaxed px-3 py-2">
          @for (line of csrDetails(); track line) {
            <span class="block break-all">{{ line }}</span>
          }
        </span>
      </span>
    }
  `
})
export class RepoBadgesComponent {
  /** GITS-24: identical box for every repo pill (fixed height, font size and line-height). */
  readonly badgeClass = REPO_BADGE_CLASS;

  readonly repository = input.required<Repository>();
  readonly role = input<string>('read');
  /** "topbar" (repo pages: visibility + role + CSR) or "list" (home page rows: visibility + CSR). */
  readonly variant = input<'topbar' | 'list'>('topbar');

  /** Unique per instance: the home page renders one tooltip per CSR-mirrored repo row. */
  readonly tooltipId = `csr-mirror-tooltip-${++nextTooltipId}`;

  /** Sentence case visibility label ("Private" / "Internal"). */
  readonly visibilityLabel = computed<string>(() => {
    const v = (this.repository().visibility || '').trim();
    return v ? v.charAt(0).toUpperCase() + v.slice(1) : '';
  });

  readonly csrDetails = computed<string[]>(() =>
    csrMirrorDetails(this.repository(), (iso) => {
      const d = new Date(iso);
      return Number.isNaN(d.getTime()) ? iso : d.toLocaleString();
    })
  );
}
