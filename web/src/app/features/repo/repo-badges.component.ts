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
    <span class="badge shrink-0"
          data-testid="repo-visibility-badge"
          [attr.data-variant]="repository().visibility === 'internal' ? 'secondary' : null"
          [class.outline]="repository().visibility !== 'internal'">
      {{ repository().visibility }}
    </span>
    <span class="hidden sm:inline-flex badge shrink-0 whitespace-nowrap"
          data-variant="secondary"
          data-testid="repo-role-badge">
      Role: {{ role() }}
    </span>
    @if (csrDetails().length) {
      <span class="relative group shrink-0 hidden sm:inline-block" data-testid="csr-mirror-badge">
        <span tabindex="0"
              aria-describedby="csr-mirror-tooltip"
              data-variant="warning"
              class="badge cursor-help outline-none whitespace-nowrap">
          CSR Mirror
        </span>
        <span id="csr-mirror-tooltip" role="tooltip"
              class="pointer-events-none invisible opacity-0 group-hover:visible group-hover:opacity-100 group-focus-within:visible group-focus-within:opacity-100 transition-opacity absolute left-0 top-full mt-1.5 z-40 w-max max-w-[min(22rem,80vw)] rounded bg-primary text-primary-foreground text-[11px] leading-relaxed px-3 py-2 shadow-md">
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
