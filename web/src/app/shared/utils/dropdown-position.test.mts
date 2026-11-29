// GITS-19: the branch dropdown must open just below the element that triggered it,
// not at a fixed position on the left side of the screen. Run with `npm test`.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import {
  computeDropdownPosition,
  DROPDOWN_MIN_WIDTH,
  DROPDOWN_OFFSET,
  DROPDOWN_VIEWPORT_MARGIN
} from './dropdown-position.ts';

const viewport = { width: 1440, height: 900 };
const menu = { width: 320, height: 300 };
const rect = (left: number, top: number, width = 180, height = 36) =>
  ({ left, top, width, bottom: top + height });

test('opens just below the trigger, left-aligned with it', () => {
  // e.g. the compare page "Head" selector, far from the left edge
  const trigger = rect(640, 180);
  const pos = computeDropdownPosition(trigger, menu, viewport);
  assert.equal(pos.left, 640);
  assert.equal(pos.top, trigger.bottom + DROPDOWN_OFFSET);
  assert.equal(pos.placement, 'below');
});

test('follows the trigger position (not a fixed left-side location)', () => {
  const a = computeDropdownPosition(rect(24, 120), menu, viewport);
  const b = computeDropdownPosition(rect(900, 400), menu, viewport);
  assert.equal(a.left, 24);
  assert.equal(b.left, 900);
  assert.equal(b.top, 400 + 36 + DROPDOWN_OFFSET);
});

test('shifts left to stay inside the viewport near the right edge', () => {
  const pos = computeDropdownPosition(rect(1300, 180), menu, viewport);
  assert.equal(pos.left, viewport.width - menu.width - DROPDOWN_VIEWPORT_MARGIN);
  assert.equal(pos.placement, 'below');
});

test('flips above the trigger only when there is no room below', () => {
  const trigger = rect(400, 800);
  const pos = computeDropdownPosition(trigger, menu, viewport);
  assert.equal(pos.placement, 'above');
  assert.equal(pos.top, trigger.top - DROPDOWN_OFFSET - menu.height);

  // No room above either: stay below.
  const tiny = { width: 400, height: 320 };
  const low = computeDropdownPosition(rect(10, 150), menu, tiny);
  assert.equal(low.placement, 'below');
});

test('keeps the viewport margin and a sensible min width on mobile', () => {
  const phone = { width: 375, height: 740 };
  const pos = computeDropdownPosition(rect(2, 100, 140), { width: 0, height: 0 }, phone);
  assert.equal(pos.left, DROPDOWN_VIEWPORT_MARGIN);
  assert.equal(pos.minWidth, DROPDOWN_MIN_WIDTH);
  const narrow = computeDropdownPosition(rect(2, 100, 140), { width: 0, height: 0 }, { width: 240, height: 600 });
  assert.equal(narrow.minWidth, 240 - 2 * DROPDOWN_VIEWPORT_MARGIN);
});

test('branch-select always positions the popover from its trigger', () => {
  const src = readFileSync(new URL('../components/branch-select.component.ts', import.meta.url), 'utf8');
  assert.match(src, /import \{ computeDropdownPosition \} from '\.\.\/utils\/dropdown-position'/);
  assert.doesNotMatch(src, /supportsAnchorPositioning/,
    'positioning must not be skipped in anchor-positioning browsers (no position-anchor is declared)');
  assert.match(src, /showPopover\(\{ source \}\);[\s\S]*?this\.positionBelowTrigger\(popover, source\)/,
    'popover must be placed right after it is shown');
  assert.match(src, /addEventListener\('scroll', this\.onViewportChange, \{ capture: true/,
    'must stay anchored while any scroll container scrolls');
});
