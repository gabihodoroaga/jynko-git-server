import { ChangeDetectionStrategy, Component, computed, input } from '@angular/core';
import { YOKO_ICONS, YokoIconName } from './yoko-icons';

@Component({
  selector: 'app-yoko-icon',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  host: {
    class: 'inline-flex items-center justify-center shrink-0',
    '[attr.aria-hidden]': 'true',
  },
  template: `
    <svg
      [attr.width]="size()"
      [attr.height]="size()"
      viewBox="0 0 24 24"
      fill="none"
      aria-hidden="true"
      class="block shrink-0"
      [class]="svgClass()"
    >
      @for (p of paths(); track p.d) {
        <path
          [attr.d]="p.d"
          stroke="currentColor"
          [attr.stroke-width]="strokeWidth()"
          [attr.stroke-linecap]="p.linecap ?? null"
          [attr.stroke-linejoin]="p.linejoin ?? null"
        />
      }
    </svg>
  `,
})
export class YokoIconComponent {
  readonly name = input.required<YokoIconName>();
  readonly size = input<number>(16);
  readonly strokeWidth = input<number>(2);
  readonly svgClass = input<string>('');

  protected readonly paths = computed(() => YOKO_ICONS[this.name()] ?? YOKO_ICONS.file);
}
