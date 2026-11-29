# Jynko Editorial Swiss (`Direction C`) — Design System

This document is the authoritative UI specification for the `jynko-git-server` Angular 19 + Tailwind CSS frontend (`web/`).

---

## 1. Design Philosophy & Hard Constraints

- **Direction:** **Editorial Swiss** — pure `#FFFFFF` canvas, 3-step ink hierarchy (`#111827` / `#4B5563` / `#6B7280`), `1px` hairlines (`#D1D5DB` / `#ECEEF2`), architectural micro-corners (`3px` / `4px` / `6px`), calm **Faded Cobalt (`#3B5BDB`)** primary actions, and semantic signal washes.
- **Preserve the edge-to-edge 2-bar layout rhythm:** Do **not** add a left sidebar rail, collapsible navigation drawer, announcement banners, or padded outer cards. Keep the sticky top header, repository tab bar, shared horizontal gutter (`px-3`), and full-width hairline rows.
- **Zero drop shadows:** `box-shadow: none` everywhere. Never use Tailwind `shadow-*` utilities (`shadow-xs`, `shadow-sm`, `shadow-lg`, `shadow-xl`, etc.). Depth comes strictly from `1px` hairlines and subtle surface shifts (`#FFFFFF` / `#FCFCFD` / `#F9FAFB` / `#F3F4F6`).
- **Zero OS emojis in UI templates:** Never use OS emojis (`📁`, `📄`, `📂`, `🕘`, `🔑`, `🔒`, `💡`, `🍏`, `🪟`, `🐧`, `✕`, etc.) in Angular components. Use `<app-yoko-icon>` (`web/src/app/shared/ui/yoko-icon.component.ts`). *(Note: `web/src/app/shared/utils/markdown.ts` retains `☑`/`☐` for rendered Markdown task lists as asserted by `markdown.test.mts`.)*
- **Sentence case everywhere:** Avoid `UPPERCASE` (`uppercase` CSS / `| uppercase` pipe) on table headers, section headings, buttons, and status badges. Keep proper initialisms (`HTTP`, `CSR`, `IAP`, `CODEOWNERS`, `SHA`, `PWA`, `README.md`, `RBAC`, `HMAC-SHA256`, `GCP`, `Dev`).

---

## 2. Design Tokens

### CSS Custom Properties (`web/src/styles.css`)

```css
:root {
  /* Surfaces */
  --bg: #FFFFFF;
  --bg-bar: #FCFCFD;
  --bg-sub: #F9FAFB;
  --bg-chip: #F3F4F6;
  --bg-hover: #F9FAFB;
  --code-bg: #181C24;

  /* Hairlines */
  --line: #D1D5DB;
  --line-soft: #ECEEF2;

  /* 3-Step Editorial Ink Hierarchy */
  --ink-1: #111827;   /* Primary titles, headings, bold metadata values */
  --ink-2: #4B5563;   /* Descriptions, body text, nav items at rest, icons */
  --ink-3: #6B7280;   /* Muted metadata keys, timestamps, SHAs */

  /* Primary Accent (Faded Cobalt) */
  --accent: #3B5BDB;        /* Primary CTA buttons */
  --accent-hover: #2B4EC7;  /* Primary CTA hover, links, active tab text */
  --accent-wash: #EDF2FF;   /* Active tabs, default branch pill, active highlights */
  --accent-line: #D0DCFF;

  /* Semantic Signal Washes */
  --ok-fg: #2B8A3E;     --ok-bg: #EBFBEE;     --ok-line: #C7EFCF;     /* Admin role, healthy checks, +diff */
  --warn-fg: #8C5A00;   --warn-bg: #FFF9DB;   --warn-line: #F3DF99;   /* CSR Mirror, protected branch */
  --err-fg: #C92A2A;    --err-bg: #FFF5F5;    --err-line: #FAD1D1;    /* Destructive Remove/Delete, -diff */
  --merged-fg: #5F3DC4; --merged-bg: #F3F0FF; --merged-line: #DFD5FF; /* Merged PRs */

  /* Architectural Micro-Corners */
  --r-sm: 3px;   /* Tags, status pills, inner segmented tabs */
  --r-md: 4px;   /* Buttons, inputs, selects, segmented tracks, active nav tabs */
  --r-lg: 6px;   /* Modals, fenced code blocks, callouts */

  /* Font stacks */
  --font-sans: Inter, -apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, sans-serif;
  --font-mono: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;

  color-scheme: light;
}
```

### Tailwind Play CDN Mapping & PWA (`web/src/index.html`, `web/public/*`)

- `web/src/index.html` configures `tailwind.config` with:
  - `colors.ink.{1,2,3}` (`#111827`, `#4B5563`, `#6B7280`)
  - `colors.line.{DEFAULT,soft}` (`#D1D5DB`, `#ECEEF2`)
  - `colors.surface.{DEFAULT,bar,sub,chip}` (`#FFFFFF`, `#FCFCFD`, `#F9FAFB`, `#F3F4F6`)
  - `colors.accent.{DEFAULT,hover,wash,line}` (`#3B5BDB`, `#2B4EC7`, `#EDF2FF`, `#D0DCFF`)
  - `borderRadius.{sm,md,lg}` (`3px`, `4px`, `6px`)
  - `fontFamily.{sans,mono}`
- PWA `theme_color` is `#3B5BDB` and `background_color` is `#FFFFFF` in `web/src/index.html`, `web/public/manifest.webmanifest`, `web/public/manifest.json`, and `web/public/sw.js` (offline fallback card uses `#FFFFFF`, `1px solid #D1D5DB`, `6px` radius, `#3B5BDB` button, zero shadows).

---

## 3. Typography & Control Geometry

| Role | Size | Weight | Tracking / Features | Color |
| :--- | :--- | :--- | :--- | :--- |
| Document / README H1 | `1.5rem` (README) / `1.25rem` (page) | `600` | `-0.025em`, `text-wrap: balance` | `--ink-1` |
| Section Heading | `0.875rem`–`1rem` | `600` | `-0.025em`, `text-wrap: balance` | `--ink-1` |
| Row Primary Title | `0.875rem` (`text-sm`) | `600` | `-0.025em` | `--ink-1` or `--accent-hover` |
| Body / Description / Input | `0.875rem` (`14px`) | `400` | unitless `line-height: 1.5` | `--ink-2` / `--ink-1` |
| Toolbar / Tab / Button | `0.8125rem` (`13px`) | `500`–`600` | `line-height: 1.25` | `--ink-2` / `--accent-hover` |
| Table Head / Metadata / Pills | `0.75rem` (`12px`) | `500` | Sentence case | `--ink-3` / `--ink-2` |
| Monospace (SHAs, refs, sizes, regex, diffs) | `0.75rem`–`0.8125rem` | `400`–`600` | `font-variant-numeric: tabular-nums` | `--ink-1` (values) / `--ink-3` (SHAs) |

- **Control sizing (`min-block-size`, never fixed `height` on text controls):**
  - `2.25rem` (`36px`) for `.e-btn`, `.e-input`, `.e-select`.
  - `1.875rem` (`30px`) for `.e-btn-row` (`Code`, `Pull Requests`, `Compare`, `Settings`), `.e-seg-btn`, and `.e-nav-tab`.
- **Accessibility & global defaults:** `color-scheme: light`, `accent-color: var(--accent)`, `::selection` (`--accent-wash` / `--accent-hover`), and `:focus-visible` (`2px solid var(--accent)`, `outline-offset: 2px`).

---

## 4. Shared Unlayered CSS Primitives (`web/src/styles.css`)

Because `web/src/index.html` loads Tailwind Play CDN (which injects unlayered preflight styles such as `button { background-color: transparent }` at runtime), all `.e-*` primitives in `web/src/styles.css` are defined **unlayered** so they win the cascade cleanly:

- **Buttons:**
  - `.e-btn`: base button (`min-block-size: 2.25rem`, `4px` radius, `0.8125rem`, `font-weight: 500`, `box-shadow: none`).
  - `.e-btn-primary`: `#3B5BDB` fill, `#2B4EC7` hover, `#FFFFFF` text.
  - `.e-btn-outline`: `#FFFFFF` fill, `1px solid #D1D5DB`, `#111827` text, `#F9FAFB` hover.
  - `.e-btn-row`: compact `1.875rem` row quick-link/action button (`1px solid #D1D5DB`, `#4B5563` → `#111827`).
  - `.e-btn-ghost`: transparent background, `#F3F4F6` hover.
  - `.e-btn-danger` / `.e-btn-danger-solid`: `--err-*` outline and solid destructive buttons.
- **Form Controls:**
  - `.e-input`, `.e-select`, `.e-textarea`: `1px solid #D1D5DB`, `4px` radius, focus border `#3B5BDB`, `resize: vertical` on `.e-textarea`.
- **Segmented Control:**
  - `.e-seg`: `#F3F4F6` track, `1px solid #ECEEF2`, `4px` radius, `2px` padding.
  - `.e-seg-btn`: `1.875rem`, `3px` radius; active state (`.is-active`, `[aria-pressed="true"]`, `[aria-selected="true"]`) uses `#FFFFFF` fill, `#111827` semibold text, `1px solid #ECEEF2`.
- **Status Pills (`3px` radius, `0.75rem`, `font-weight: 500`):**
  - `.e-pill-neutral` (`#F3F4F6` / `#4B5563`)
  - `.e-pill-accent` (`#EDF2FF` / `#2B4EC7`)
  - `.e-pill-ok` (`#EBFBEE` / `#2B8A3E`)
  - `.e-pill-warn` (`#FFF9DB` / `#8C5A00` + `1px solid #F3DF99`)
  - `.e-pill-err` (`#FFF5F5` / `#C92A2A`)
  - `.e-pill-merged` (`#F3F0FF` / `#5F3DC4`)
- **Repo Navigation Tabs:**
  - `.e-nav-tab` (`4px` radius, `#4B5563`, `#F3F4F6` hover) and `.e-nav-tab-active` (`#EDF2FF` fill, `#2B4EC7` semibold).
- **Dialogs, Diffs & Markdown:**
  - `dialog`: `6px` radius, `1px solid #D1D5DB`, `box-shadow: none`, `rgba(17, 24, 39, 0.38)` backdrop.
  - `.diff-line-add` (`--ok-bg`), `.diff-line-del` (`--err-bg`), `.diff-line-hunk` (`--accent-wash`), `.diff-line-ctx` (`--bg`).
  - Merge conflicts (GITS-26): `.conflict-line-target` (`--accent-wash`, base branch side), `.conflict-line-source` (`--ok-bg`, PR branch side), `.conflict-line-base` (`--bg-chip`, common ancestor), `.conflict-line-marker` (`--err-bg` / `--err-fg`, labelled side headers instead of raw `<<<<<<<` markers), `.conflict-line-context` (`--bg`).
  - `.markdown-body`: `-0.025em` headings, `#F3F4F6` inline code chips (`3px` radius), `#181C24` fenced code blocks (`6px` radius).

---

## 5. Iconography — Yoko Stroke (`web/src/app/shared/ui/`)

Icons are served via `<app-yoko-icon>` (`web/src/app/shared/ui/yoko-icon.component.ts`) backed by `YOKO_ICONS` (`web/src/app/shared/ui/yoko-icons.ts`), extracted from `/Users/gabrielhodoroaga/Projects/tmp/yoko/stroke/` (`viewBox="0 0 24 24"`, `fill="none"`, `stroke="currentColor"`).

### Registered Icons (`YokoIconName`)
`search`, `plus`, `cross`, `check`, `checkCircle`, `clock`, `cloudAccept`, `copy`, `setting`, `user`, `warning`, `book`, `folder`, `folderOpen`, `file`, `document`, `save`, `arrowLeft`, `arrowRight`, `chevronDown`, `chevronRight`, `path`, `repeat`, `desktop`, `download`, `externalLink`, `info`, `list`, `edit`, `trash`.

### Optical Crispness Rules
1. **Stroke weight `2` (default):** `<app-yoko-icon>` defaults to `strokeWidth = 2` (overriding the `24×24` source `1.5`), so a `16px` icon renders a `1.33px` stroke instead of a blurry sub-pixel `< 1px` stroke.
2. **Standardized sizes:**
   - **`16px`** (default) for inline, navigation tab, form, and table icons.
   - **`18px`** for the `32×32` top-left logo tile and modal/download tiles.
   - **`14px`–`15px`** minimum for chevrons and compact copy/pill icons (avoid `12px–13px`).
3. **Resting contrast:** Use `text-ink-2` (`#4B5563` / inherited `currentColor`) at rest rather than `text-ink-3` (`#6B7280`).
4. **Tree views (`file-tree.component.ts`):** Always use the single-contour `folder` icon (never `folderOpen` at `16px`), paired with a rotated `14px` `chevronRight` toggle button (`mr-0.5`, `focus-visible:-outline-offset-2` so the focus ring never overlaps the folder icon).

---

## 6. Layout & Regression Invariants (`web/src/app/app-layout.test.mts`)

Every page shares the horizontal gutter `px-3` (12px at every breakpoint — equal to the top bar logo's top inset, so the left margin matches the top margin; GITS-22) and is guarded by `web/src/app/app-layout.test.mts`. Preserve these invariants whenever editing `web/`:

- **Top bar (`app.component.ts`):** Inner container retains `h-14` and `px-3`. `data-testid="app-home-icon"` must directly contain an inline `<svg>` in its template (`width="18" height="18"`, `stroke-width="2"`).
- **Dashboard (`dashboard.component.ts`):** `data-testid="repo-list"` uses `w-full divide-line-soft`; `data-testid="repo-row"` retains `w-full` and `py-3` with no `hidden` class; `data-testid="repo-links"` anchors use `.e-btn-row`; CSR mirror text retains `Write-Through`.
- **Repository views (`repo-shell`, `repo-overview`, `code-browser`, `pulls-list`, `pull-detail`, `compare`, `repo-settings`):**
  - `data-testid="code-toolbar"` must have no `rounded`, `m[ty]?-`, or `shadow` classes.
  - `repo-overview.component.ts` `<section aria-labelledby="readme-heading">` keeps `class="bg-white"` and `<app-markdown class="block px-3 py-2">` (no `py-4+` or card chrome).
  - First bar in `pulls-list`, `pull-detail`, and `compare` keeps `bg-white border-b border-line-soft px-3 ...`.
  - All 6 sections in `repo-settings.component.ts` keep `<div class="bg-white px-3 py-2 space-y-2">`.
  - Repo views must contain **zero** matches for `CHROME` (`rounded-xl|rounded-2xl|shadow-xs|shadow-sm|p-[4-9]|p-1\d|mb-4|m-[3-9]|space-y-[4-9]|gap-[5-9]`).
- **Design system guard:** `styles.css` defines `--accent: #3B5BDB`, `--accent-hover: #2B4EC7`, `--ink-1: #111827`, `--line: #D1D5DB`, and contains no non-`none` `box-shadow`.

---

## 7. Verification

Run both commands after any frontend change:

```bash
npm --prefix web test
npm --prefix web run build
```
