import { Component, computed, input } from '@angular/core';
import { Repository } from '../../core/models/api.models';
import { csrMirrorDetails } from '../../shared/utils/repo-header';

/**
 * Repository badges shown next to the repo name in the top bar breadcrumb (GITS-14):
 * visibility, the user's role and (for CSR mirrors) a "CSR Mirror" badge whose
 * details are in a hover/focus tooltip.
 */
@Component({
  selector: 'app-repo-badges',
  standalone: true,
  host: { class: 'flex items-center gap-1.5 min-w-0' },
  template: `
    <span class="e-pill text-[11px] shrink-0"
          data-testid="repo-visibility-badge"
          [class]="repository().visibility === 'internal' ? 'e-pill-accent' : 'e-pill-neutral'">
      {{ repository().visibility }}
    </span>
    <span class="hidden sm:inline-flex e-pill e-pill-ok text-[11px] shrink-0 whitespace-nowrap"
          data-testid="repo-role-badge">
      Role: {{ role() }}
    </span>
    @if (csrDetails().length) {
      <span class="relative group shrink-0 hidden sm:inline-block" data-testid="csr-mirror-badge">
        <span tabindex="0"
              aria-describedby="csr-mirror-tooltip"
              class="e-pill e-pill-warn text-[11px] cursor-help outline-none whitespace-nowrap focus-visible:ring-2 focus-visible:ring-[#3B5BDB]">
          CSR Mirror
        </span>
        <span id="csr-mirror-tooltip" role="tooltip"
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
  readonly repository = input.required<Repository>();
  readonly role = input<string>('read');

  readonly csrDetails = computed<string[]>(() =>
    csrMirrorDetails(this.repository(), (iso) => {
      const d = new Date(iso);
      return Number.isNaN(d.getTime()) ? iso : d.toLocaleString();
    })
  );
}
