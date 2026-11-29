/**
 * GITS-19: viewport placement for dropdown popovers (e.g. the branch selector).
 *
 * The popover renders in the browser top layer with `position: fixed`, so it must be placed
 * explicitly from the trigger's viewport rect. Default placement is just below the trigger,
 * left-aligned with it. It is shifted left to stay inside the viewport, and flipped above
 * the trigger only when there is not enough room below but there is room above.
 */
export interface RectLike {
  readonly top: number;
  readonly left: number;
  readonly bottom: number;
  readonly width: number;
}

export interface DropdownPlacement {
  readonly top: number;
  readonly left: number;
  readonly minWidth: number;
  readonly placement: 'below' | 'above';
}

/** Gap between the trigger and the dropdown, in px. */
export const DROPDOWN_OFFSET = 6;
/** Minimum distance kept from the viewport edges, in px. */
export const DROPDOWN_VIEWPORT_MARGIN = 8;
/** Minimum dropdown width (matches `w-72`), in px. */
export const DROPDOWN_MIN_WIDTH = 272;

export function computeDropdownPosition(
  trigger: RectLike,
  menu: { readonly width: number; readonly height: number },
  viewport: { readonly width: number; readonly height: number }
): DropdownPlacement {
  const margin = DROPDOWN_VIEWPORT_MARGIN;
  const minWidth = Math.min(Math.max(trigger.width, DROPDOWN_MIN_WIDTH), viewport.width - 2 * margin);
  const menuWidth = Math.max(menu.width, minWidth);
  const menuHeight = menu.height > 0 ? menu.height : 240;

  let left = trigger.left;
  if (left + menuWidth > viewport.width - margin) {
    left = viewport.width - menuWidth - margin;
  }
  left = Math.max(margin, left);

  let top = trigger.bottom + DROPDOWN_OFFSET;
  let placement: 'below' | 'above' = 'below';
  const aboveTop = trigger.top - DROPDOWN_OFFSET - menuHeight;
  if (top + menuHeight > viewport.height - margin && aboveTop >= margin) {
    top = aboveTop;
    placement = 'above';
  }

  return { top: Math.round(top), left: Math.round(left), minWidth: Math.round(minWidth), placement };
}
