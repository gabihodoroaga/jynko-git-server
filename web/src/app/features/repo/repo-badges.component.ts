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
    <span class="px-2 py-0.5 text-[11px] rounded-full border font-medium shrink-0"
          data-testid="repo-visibility-badge"
          [class]="repository().visibility === 'internal' ? 'bg-sky-50 text-sky-700 border-sky-200' : 'bg-slate-100 text-slate-700 border-slate-200'">
      {{ repository().visibility }}
    </span>
    <span class="hidden sm:inline px-2 py-0.5 text-[11px] rounded-full bg-emerald-50 text-emerald-700 border border-emerald-200 font-medium shrink-0 whitespace-nowrap"
          data-testid="repo-role-badge">
      Role: {{ role() }}
    </span>
    @if (csrDetails().length) {
      <span class="relative group shrink-0 hidden sm:inline-block" data-testid="csr-mirror-badge">
        <span tabindex="0"
              aria-describedby="csr-mirror-tooltip"
              class="px-2 py-0.5 text-[11px] rounded-full bg-amber-50 text-amber-800 border border-amber-200 font-medium cursor-help outline-none whitespace-nowrap focus-visible:ring-2 focus-visible:ring-amber-400">
          CSR Mirror
        </span>
        <span id="csr-mirror-tooltip" role="tooltip"
              class="pointer-events-none invisible opacity-0 group-hover:visible group-hover:opacity-100 group-focus-within:visible group-focus-within:opacity-100 transition-opacity absolute left-0 top-full mt-1.5 z-40 w-max max-w-[min(22rem,80vw)] rounded-lg bg-slate-900 text-slate-100 text-[11px] leading-relaxed px-3 py-2 shadow-lg">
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
