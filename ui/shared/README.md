# Shared UI components

`@mustardseednetworks/ui-shared` is the page-body half of the four product UIs
(`seed`, `stem`, `niac-go`, `trellis`) and the colour theme they share. The
shell, the login and the colours already matched; the audit of 2026-11-22 found
the bodies did not: four table patterns, nested versus flat cards at different
radii, no shared empty state, three styles of destructive action, Help as a
modal in one product and a drawer in the others, a toggle with no visible track
in dark mode. The owner's rule is that page bodies are fully harmonised, so each
of these exists once, here.

It is source-available under BUSL-1.1 like the rest of roots. It ships as a
tarball attached to each `ui-shared-vX.Y.Z` GitHub release and is never
published to a registry. Its version is independent of the Go module, of
`@mustardseednetworks/auth-ui` and of `@mustardseednetworks/topology-map`.

## Using it

Install the release tarball by URL; the lockfile pins its integrity:

```json
"@mustardseednetworks/ui-shared": "https://github.com/MustardSeedNetworks/roots/releases/download/ui-shared-vX.Y.Z/mustardseednetworks-ui-shared-X.Y.Z.tgz"
```

Import each component from its own entry point (the fleet's Biome config bans
barrel files):

```ts
import { PageHeader } from '@mustardseednetworks/ui-shared/PageHeader';
```

Import the theme after Tailwind, and point Tailwind at the package so the
classes the components use are generated:

```css
@import "tailwindcss";
@import "@mustardseednetworks/ui-shared/theme.css";
@import "@mustardseednetworks/ui-shared/scale.css";
@import "./theme/product-<name>.css";
@source "../node_modules/@mustardseednetworks/ui-shared/dist";
```

`dist` ships already run through the React Compiler, because a product's
compiler skips `node_modules`. `npm run test:package` fails if a module that
uses React ships uncompiled.

`react`, `react-dom` and `lucide-react` are peer dependencies. The test helpers
under `@mustardseednetworks/ui-shared/test/*` also need `vitest` and
`@testing-library/react`, which a product has as dev dependencies.

`scale.css` is the type and spacing scale (`.heading-1` to `.heading-4`,
`.body`, `.caption`, `.label`, `.stack-*`, `.gap-*`, `.pad-*` and the row and
margin helpers). A product deletes its own copy of those classes when it
imports it.

The theme is documented in [`theme/README.md`](theme/README.md);
`scripts/check-theme-contrast.py` measures it and runs in roots CI.

## Changing it

```sh
cd ui/shared && npm ci && npm run lint && npm run typecheck && npm run test:coverage
npm run test:contrast && npm run test:package
```

A merged change ships in the next `ui-shared-v*` release, and each product takes
it by bumping the URL. `test/vocabulary.test.ts` fails on a class name that one
product does not define, which stands in for compiling Tailwind.

### Pictures

`pictures/` draws every component in its states, with long Spanish text, light
and dark, at desktop and phone width. CI compares them with the pictures in
`pictures/__screenshots__`. A new exported component needs a scene in
`pictures/scenes/`; `test/pictures.test.ts` fails without one. None of it is in
the published package. `npm run pictures:dev` opens the page.

Only CI's container draws the pictures, because a Mac draws text differently.
After a change that is meant to show, run

```sh
gh workflow run ci.yml --ref <branch> -f update-pictures=true
```

and commit the `ui-visual-snapshots` artifact, after looking at it.

## What each component is for

Strings arrive already translated (no i18n dependency). Colours are tokens from
`msn-shared.css`. Nothing imports a router, a store or a product module; the one
router seam is `renderLink`, which a product points at its own `Link`.

| Component | Use it for | Based on |
| --- | --- | --- |
| `PageHeader` | The one title block every page opens with: breadcrumbs, kicker, title, optional subtitle, readout, actions, inline help button. | seed `PageHeader` |
| `Breadcrumbs` | The trail above a header. `PageHeader` renders it; use directly only outside a page. | seed `PageHeader` (inner crumbs), a11y of seed `Breadcrumbs` |
| `CopyButton` | Copies a text and says whether it worked: the outcome replaces the label for two seconds and a status region announces it. A missing or refusing clipboard says so. `ActionError` uses it. | seed `CopyButton`, and each product's copy handlers that stay silent |
| `HostCommand` | One command to run on the product's host: where to run it, the command, a `CopyButton`. The product says why above it. | seed `HostStepCommand`, niac `HostCommand` |
| `EmptyState` | Nothing to show: icon, title, hint, one action. Neutral. | stem `ModuleEmptyState` |
| `DataTable` | Every table: sort (natural collation, configurable cycle), search, pagination, select-all (page or every row), row detail, row actions, row click, per-row test id and tone, skeleton loading, optional sticky header and virtualization, contained and keyboard-reachable scroll. | niac `DataTable`, `useVirtualScroll` |
| `Card`, `CardRow`, `CardValue`, `CardDivider` | A block of page content: header (title, subtitle, icon, action, status indicator), status bar, loading, error and empty bodies, rows, dividers, padding variants. Flat, one radius, one border. | the shared `.panel` class; seed `Card`, niac `Card`, `StatusCard`, `BaseCard` |
| `RightDrawer` | The one side panel. Help and Settings render inside it. | stem and niac drawers' focus handling |
| `SettingsTabs` | Settings and Help sections inside a `RightDrawer`; wraps, never scrolls. | niac `SettingsDrawer` tabs, niac `HelpTabs` |
| `Toggle` | An on/off setting. | stem `Toggle`, track reworked |
| `RadioGroup` | One choice from a few, as native radios in a labelled fieldset with a hint and a group error. | new, from stem's setup wizard and reflector profile |
| `AppRail`, `MobileNav`, `SkipLink` | The navigation: the left rail from `lg` up, the top bar with its menu below that, and the link past both. A product passes one `AppNavProps` (its groups, texts, current path and `renderLink`) to the first two; see `AppRail.tsx` for the layout. | the four products' `Sidebar`s |
| `productIcons` | The icon of a thing that several products have (alerts, dashboard, devices, help, reports, settings, topology). Never pick another icon for one of these. | new |
| `RailFooter` | The bottom of the left rail, identical in all four products: status, one product control, Help, Settings, theme, sign-out, version, mark, collapse. | niac's `SidebarFooter` (see below) |
| `Select` | A choice from a short list, from an `options` array or JSX `<option>` children. Native, themed; `onValueChange(value)`. | seed `Select` |
| `Button`, `ButtonLink` | `primary`, `secondary`, `ghost`, `destructive`, `link` (an action that reads as text: seed's caption-styled and stem's text-link buttons); `xs`, `sm`, `md`; `loading`; `disabledReason` (disabled but focusable, with the reason in a tooltip); icon-only (needs an `aria-label`); the same control as an `<a>` or a router link. | niac `Button`, `IconButton`, `LinkButton`; trellis `LinkButton` |
| `StatusPill`, `StatusIndicator` | A verdict in the status colours (`StatusPill`, optional glyph); the label-less round badge for a card header (`StatusIndicator`, with `loading`). | niac `StatusBadge` (pill), seed and niac `StatusBadge` (indicator) |
| `CategoryChip` | A neutral category label (device type, protocol, role). | new, from the audit |
| `FormField`, `FormSection`, `HelpIcon` | A label (any node, with an inline help accessory), one control, hint and error, capped width (`group`: a fieldset and legend with one group error); a titled group of fields; the "?" with a tooltip. | niac `FormField`, stem `FormSection`, `HelpIcon`, `FieldError` |
| `Input`, `Textarea`, `Checkbox` | Text, multi-line and tick controls, themed, inside a `FormField`. all pass `id`, `name`, `data-testid`, `aria-*` and `ref` through. | seed, stem, niac `Input`, `Textarea`, `Checkbox` |
| `SearchInput` | A filter box for a list or table. | seed, stem, niac `SearchInput` |
| `SegmentedControl` | One of two to five options that change a view in place. | niac and trellis `aria-pressed` groups |
| `CollapsibleSection` | A foldable block: any title, count, status, read-only reason; uncontrolled or controlled. | seed, stem, niac `CollapsibleSection` |
| `Alert` | An inline message in a status tone, `md` or in-card `sm`, with an optional `action` (a retry Button) and `live="polite"` for a warning that is part of the page as it loads. | seed, stem, niac `Alert`; stem's RoleGuard and DaemonUnreachableBanner |
| `ActionError`, `useActionError` | Why a failed action failed, inline next to it: message, hint (backtick spans as code), always-visible request id with a Copy button, optional Retry; the hook keeps it until the action's inputs change. Takes a structural `{ message, hint?, requestId?, code? }`, so roots' `ApiError` fits as it is. | new (the wire contract is roots' `ApiError`) |
| `TrustCertificate` | Trust this certificate: the product's certificate downloaded for the browser's own computer (macOS profile or `.crt`, its own form first) with the three OS steps. The product fetches the file (`{ blob, filename }`) and renders a failure. | seed, stem, niac, trellis `TrustCertificate` |
| `UndoneUpdateNotice` | A release whose update failed here and was undone: why (by cause), and what happens next (held until a date, a newer release or enough room on the disk, tried again, or only on request; nothing with updates off). The server decides `held`; the product passes every text and, only for a role that may install updates, `loadLog` for the service's last log lines, shown as text. | new (each product had one sentence of its own) |
| `Tooltip` | Short text on hover and focus; hoverable, persistent and dismissable (WCAG 1.4.13); optional text; element or render-prop child. Portalled to `document.body`, flips and follows scroll. | all four `Tooltip`s |
| `Modal`, `ConfirmDialog`, `InputModal` | A blocking task of any size, the confirmation every destructive action gets, a one-field prompt. | seed, stem, niac `Modal`, `ConfirmModal`, `InputModal` |
| `Skeleton` | A loading placeholder: line, paragraph, block or circle. | seed and niac `Skeleton` |
| `Spinner` | The one busy indicator, `sm` 16px, `md` 24px, `lg` 32px; takes the text colour; announces `label` as a status when given. Button `loading` and PageLoader render it. | niac's five and stem's hand-rolled spinners |
| `documentTitle` | The one `<title>` format, "Label · Product". | the four products' own formats |

`Help` and `Settings` content stay in the products; only the frame and the tabs
are shared. The theme store (OS default, persisted 3-way toggle in Settings plus
the rail-footer quick toggle, one store) is a product adoption item, not a
component here.

## Do and don't

**Page header.** Every page has exactly one, with a breadcrumb trail and a
kicker. The title equals the page's navigation label. The header measures
**104px** with its breadcrumb row (trellis measured it; the 2026-09-17 density
pass's 76px is the three title lines alone, without the trail). Those three
lines are a 10px kicker, a 24px title at `leading-tight` and a one-line 14px
subtitle, 4px apart, so do not add padding, a `min-height` or a fourth line;
density ratchets should assert 104, not 76. The help button sits on the title's line at 390px; do not move it into the
actions group, where it drops to its own row. A page with no help content passes
no `help`. `data-testid="page-header-title"` is what the phone-width gate looks
for; leave it.

**Cards.** Never nest a `Card` in a `Card`: it draws a grid of boxes and the
radii disagree. Inside a card, use a heading, a `border-t border-hairline`
divider or space. No shadows, no gradients, no per-card radius. A `DataTable` or
`EmptyState` goes inside a `Card` or stands alone; neither is a card.

**Failed actions.** Show the error inline, next to the control that failed, with
`ActionError`; never a toast for a failed primary action (it vanishes before it
is read, cannot be copied from and is not where the user is looking). Always
show the hint when the server sent one: it is the part that says what to do. The
request id stays visible whenever there is one, because it is what support asks
for. Keep the error until the inputs change (`useActionError`), not on a timer.
Never `String(err)` or `` `${err}` `` for display: normalise the thrown value
(roots' `toApiError`) and pass the result.

**Empty states.** Say what is missing and what to do. Never green, never "All
clear" or "no problems": no data is not a verdict. One action at most. Do not
leave a blank 800px panel (trellis Coverage) or a strip that reads "No tests
running" (stem) where an `EmptyState` belongs; if a region has nothing to show
and nothing to do, drop the region.

**Tables.** One `DataTable`, not a CSS-grid list or a stack of buttons. Never let
a table widen the page: the scroll lives inside the frame at 390px. Show
`loading` with skeleton rows, not a bare "Loading". Use `virtualize` only for
hundreds of rows (rows then must stay one height). Do not fake server paging by
passing one page of rows; that is a different component.

**Buttons.** At most one `primary` per page. Every destructive action is the
filled `destructive` variant, never an outlined or text-only red, and goes
through a `ConfirmDialog`. An icon-only button needs an `aria-label` (the type
enforces it); put a `Tooltip` on it. Use `loading` for an action in flight. An action that navigates is a
`ButtonLink` (an `<a>`, or a router `Link` through `renderLink`), not a `Button`
wrapped in a link. Disabled is visibly disabled; say why with
`disabledReason`, which keeps the button focusable (`aria-disabled`) and shows the
reason in a `Tooltip`, or in the copy around it.

**Status versus category.** The status hues mean success, warning, error, info
or unknown, and only a `StatusPill` wears them. A device type, protocol or role
is a `CategoryChip`; niac's device-type pills used status colours for categories
(2026-11-22 audit), which makes a category read as a verdict.

**Forms.** Wrap every control in a `FormField`: it generates the id and wires the
label, hint and error. Fields are capped at 28rem (`lg` is 42rem); there is no
full-width option. Use `Select` (it reports `onValueChange(value)`, one way to
listen), not a bare `<select>`, so the face and chevron are themed; `Input`,
`Textarea` and `Checkbox` likewise. Use `Toggle`, not a bare checkbox, for on/off settings. A label that needs
explaining gets a `HelpIcon` in `labelAccessory`, never inside the `<label>`.
With react-hook-form, `{...register('name')}` spreads onto `Input`, `Select` and
`Textarea` (they pass `ref`, `name`, `onChange` and `onBlur` through); `Checkbox`
and `Toggle` go through `Controller`, whose `onChange` takes the boolean. Put the
message from `formState.errors` in the field's `error`.

**Drawers.** Help and Settings are a right-hand `RightDrawer` in all four
products (owner, 2026-11-22), full width at 390px. Settings is `SettingsTabs`
inside it, with niac's sections as the reference; trellis gains Settings.

**Titles.** The browser tab reads `Label · Product`, one format fleet-wide: the
page's navigation label (the same translated string as the `PageHeader` title and
the rail), a middle dot (U+00B7), the bare product name. "Devices · NIAC",
"History · Stem", "Surveys · Trellis", "Dashboard · Seed"; a page with no label of
its own (sign-in) is the product alone. Not `Label | Product` (screen readers
read the pipe aloud) and not Title Case drift between products. Build it with
`documentTitle(label, product)` so the format has one definition; the products'
current "Label · Seed", "Label | Stem", "page | NIAC" and "Page | Trellis" all
move to it.

**Tooltips.** The text must also be reachable without hover (the control's
`aria-label`, a hint, the surrounding copy): touch has no hover, and iOS taps do
not focus a button. The bubble is for explanation, not the only home of required
information. WCAG 1.4.13 is met by the component (hoverable, persistent,
dismissable with Escape); do not wrap one around something that opens a menu.

**Wrapping versus scrolling tabs.** `SettingsTabs` wraps. At 390px an 8-tab Help
drawer is three rows and every tab is on screen; a sideways scroller hides tabs
behind an affordance a person has to notice (niac review D1). Do not add a
scroll strip or an overflow menu for more tabs; fewer, shorter labels first.

## Rail footer

The rail footer is one component, `RailFooter`, fed props by each product. Owner
rule (2026-09-15): the shell is the rail and the page header; the status pill,
the theme toggle and the account live in the rail; Help opens the current page's
section; theme is the Settings 3-way control plus a rail-footer quick toggle on
one store. The 2026-11-25 review found four different footers; this is the one.

```text
 expanded (224px, and the 390px drawer)      collapsed (64px)
+-----------------------------------+       +------+
| (a) [* Online]                    |       |  *   |   status: a dot, tooltip
| (b) [icon  Profile        ⌄ ]     |       | icon |   ONE product control
| (c)  ?     ⚙     ☾     ⎋          |       |  ?   |   Help, Settings, Theme,
|                                   |       |  ⚙   |   Sign out (icons only,
|                                   |       |  ☾   |   aria-label + tooltip;
|                                   |       |  ⎋   |   sign-out only with auth)
| (d) v0.285.3                      |       |v0.285|   "v<semver>"
| (e) ◆ Mustard Seed Net…   (f) ‹   |       |  ◆   |   mark, then collapse
|                                   |       |  ›   |
+-----------------------------------+       +------+
```

Slots, in this order, always:

| Slot | Prop | Rule |
| --- | --- | --- |
| (a) status | `status: { state, label, detail }` | Optional. A `StatusPill` for the connection or daemon verdict; `state` is one of four (vocabulary below) and picks the tone, `label` and `detail` arrive translated. Collapsed it is a dot with a tooltip. Replaces the dot that sat on the product mark at the top of the rail. |
| (b) product control | `productSlot` | Optional, ONE. `{ label, value, icon }` plus either `onClick` (a plain button) or `options` + `selected` + `onSelect` (a menu button: `role="menu"` of `menuitemradio`, arrow keys, Escape, opens upward or beside the collapsed rail). stem's role switch, seed's profile, niac's session. It cannot be drawn any other way. |
| (c) actions | `help`, `settings`, `theme`, `signOut` | Icon-only buttons, fixed order, `{ label, onClick }`. `theme` also takes `isDark` (sun or moon) and its `label` names what a click does. `signOut` is passed only by a product with auth. No text links, no per-product icon rows. |
| (d) version | `version: { value, label }` | `formatVersion(value)`: "v<semver>". |
| (e) mark | `mark: { src, name }` | The vendored company glyph's URL and the wordmark; the wordmark goes when collapsed. |
| (f) collapse | `collapse` | Same row as the mark, right-aligned; a chevron that is the expand control when collapsed. Absent in the drawer. |

**Status vocabulary.** `state` is `connected`, `reconnecting`, `disconnected`
or `degraded`; a product maps its own condition onto one of them and does not
coin a fifth word ("Online", "Daemon connected" and the like are gone). The
tone comes from the state (`railStateTone`), never from the product. One English
set; a translation keeps the meaning and the ellipsis on "Reconnecting".

| `state` | Tone | Label | Tooltip detail (English) |
| --- | --- | --- | --- |
| `connected` | success | Connected | The product's service is reachable and healthy. |
| `reconnecting` | info | Reconnecting… | Connection lost; trying again. |
| `disconnected` | error | Disconnected | The product's service cannot be reached. |
| `degraded` | warning | Degraded | Reachable, but part of it is failing or slow. |

A product may name its service in the detail ("The seed daemon is reachable"),
never in the label. `status` is omitted only when the product has no verdict.

**Version format.** The visible line is `v<semver>`, never a commit or `-dirty`.
`git describe` output ("v0.285.3-31-gf4194afb-dirty") shows as "v0.285.3"; the
whole string is the tooltip (and the line is keyboard-focusable when there is a
tooltip). A prerelease tag (`-rc.1`) is part of the version and stays; a value
that is not semver ("dev") shows as it is. `formatVersion` lives in
`railVersion.ts`; import it from there if a product shows a version elsewhere.

`variant="drawer"` is the same footer in the 390px mobile drawer: always
expanded, same order, no collapse control. Strings arrive translated. Test ids
are fixed: `rail-footer`, `rail-status`, `rail-product-slot` (and `-menu`),
`rail-help`, `rail-settings`, `rail-theme`, `rail-sign-out`, `rail-version`,
`rail-mark`, `rail-collapse`. The footer does not own the rail's width,
scrolling or the product mark at the top; the rail must not clip it
(`overflow-hidden`), because the product menu opens beside the collapsed rail.

Every action is an icon button at least 40px square in all three renderings
(collapsed, expanded, drawer); the floor is WCAG 2.5.8's 24px. Five of them fit
the 215px row of a 224px rail, equally spaced. The buttons carry `min-h-10 shrink-0`
themselves, so a product does not wrap the footer in `shrink-0`. The `status`
region is a live region (`role="status"`), deliberately not a tab stop: it has
no `tabIndex`, a screen reader announces a change, and the version line is the
only non-action element a keyboard can reach.

Based on niac's `SidebarFooter`: the one footer that was already a single
component with a collapsed mode, a version line, the company mark and an expand
control. seed's and stem's were the same shape with more rows; trellis's lacked
Help.

### Per-product footer migration

| Product | Passes | Deletes |
| --- | --- | --- |
| seed | `status` from `SidebarLayout`'s `status` (and drop the header dot); `productSlot` = the active profile (`options` = profiles, `onSelect` = `onProfileSwitch`); `help`, `settings`, `theme` (`toggleTheme`, `isDark`), `signOut` = `logout`; `version`; `mark`; `collapse`. | The local `SidebarFooter` and `FooterIconButton` in `Sidebar.tsx`, `RailControls.tsx`, `MsnMark.tsx`. "Manage Profiles" moves into Settings, and the Ethernet/Wi-Fi interface switch has no rail slot: it goes to the page that uses it (decision for the adoption PR). |
| stem | `status` from `RailStatus` (drop the header dot); `productSlot` = the Reflector / Test Master switch (`options`, `onSelect`); `help`, `settings`, `theme`, `signOut` = logout; `version`; `mark`; `collapse`. | `SidebarFooter` and `FooterIconButton` in `SidebarChrome.tsx`, `roleControl` on `SidebarLayout`, `MsnMark.tsx`. The refresh icon is not a rail action: it moves to the pages that have data to refresh. |
| niac | `status` = the connection state mapped to a `RailState`; `productSlot` = the session (`options` from `SessionSwitcher`'s list, or `onClick` opening it); `help`, `settings`, `theme`, `signOut` = `disconnectRuntimeAPI` (niac's disconnect is its sign-out); `version`; `mark`; `collapse`. | `RailControls.tsx`, `SidebarFooter` and `FooterIconButton` in `Sidebar.tsx`, the collapse chevron in `SidebarHeader`, `MsnMark.tsx`. |
| trellis | `status` from `useConnectionStatus`; no `productSlot`; `help` (new: opens the page's help), `settings`, `theme` (`useTheme`), `signOut` only when `useAuth().required`; `version`; `mark`; `collapse`; the `MobileNav` drawer renders `variant="drawer"`. | The inline version block, `SettingsButton`, `ThemeToggle`, `SignOutButton` and the collapse button in `Sidebar.tsx`, `MsnMark.tsx`. The "Theme: System" text goes: the 3-way control is in Settings. |

Specs that used `sidebar-help-button`, `sidebar-settings-button`, `theme-toggle`,
`rail-theme-toggle`, `rail-logout`, `disconnect`, `sidebar-expand` and
`sidebar-collapse` move to the `rail-*` ids above.

## Density specs and the help button's hit area

The `PageHeader` help button is 28px, with an `after:-inset-2` pseudo-element
that extends the touch target to 44px (WCAG 2.5.8). Because the pseudo-element is
absolutely positioned it reaches past the button's box, and a spec that walks
every element's bounding box, or `::after` geometry, and fails on anything that
leaves its parent, reports it. The button carries `data-touch-target-overflow`
for this. In a product's density or overflow spec, skip such elements and their
pseudo-elements:

```ts
const overflowing = elements.filter((el) => !el.closest('[data-touch-target-overflow]'));
// and when probing ::after, skip an element that carries the attribute
```

Only the hit area is exempt: the 28px button itself is still measured, and
`data-phone-width-exempt` (tables and nothing else) stays the marker for a
deliberate scroller. Do not add the attribute to anything else; if a new control
needs a larger target than its box, make the box larger.

## Class vocabulary

jsdom never compiles Tailwind, so a class a product does not define renders as
nothing and every test still passes. These files therefore use only:

- raw Tailwind utilities;
- the shared theme's component classes `.kicker`, `.figure`, `.panel`,
  `.target` (never with a variant: Tailwind generates none for
  `@layer components`);
- colours from the token set every product maps. Trellis's `@theme` is the
  floor: `surface-*`, `text-*`, `status-*` (and `-strong`), `brand-primary`
  (and `-strong`), `brand-accent`, `on-brand`, `on-danger`, `hairline` (and
  `-strong`), `scrim`, `knob`.

Not allowed: product-local aliases (`bg-bg-surface`, `border-border-muted`),
spacing helpers and type classes from a product's own `index.css` (`gap-tight`,
`py-row-lg`, `mb-content`, `flex-between`, `heading-1`, `body-small`), and a bare
status-hue text colour on a status-hue wash (use `-strong`).
`tests/vocabulary.test.ts` enforces this on every component.

## What it does not cover

Not here, so a product keeps its own until two products need it:

- `Combobox` (seed only), `Slider` (seed only), `InfoPopover` (niac only).
- niac's permission `action` on `Button`, `RequireScope` and the other gates:
  a product decides at the call site whether to render or disable a button.
- seed's and niac's `Tag`: use `StatusPill` when it states a verdict and
  `CategoryChip` when it names a category. Tag's colour schemes are what the
  audit found misused.
- `Toast`, `CommandPalette`, `Sidebar`, `StatusRollup`: the shell, already
  matched.
- A variable-height virtualised table (seed's discovery list measures each row
  and expands in place). `DataTable.virtualize` is fixed-height and refuses
  `expandable`. Use paging with `search`, `expandable` and `scope: 'all'` selection
  instead.
- A coloured solid button for success or info (seed's `tone="green"`/`"blue"`
  solid): the fleet has one primary, one secondary, one destructive.
- Gradients, blur and elevated card variants (niac's `elevated`, `outlined`): the
  fleet's cards are flat.

## Migration from the first set (1b2763fa)

Each change below is a re-copy and, where a prop moved, a mechanical edit. The
product adoption PRs (seed#3887, stem#2123, niac-go#3117, trellis#1083) need the
re-copy plus the items marked **edit**; everything else is additive.

| Component | Change | Action |
| --- | --- | --- |
| `Tooltip` | Hoverable bubble (no `pointer-events-none`), close delay, Escape swallowed; `text` optional; render-prop child; the wrapper is `display: contents`, no `inline-flex` span. | Delete seed's and niac's local `Tooltip`; calls are unchanged (`text`, `side`, render-prop `{aria-describedby, onClick}`). The `className` niac passes (`w-full`, `flex-1`) never applied to a `display: contents` wrapper: drop it. |
| `useDialog` | Focus in a layout effect; opener recovered, when focus is on the body (Safari, Firefox), from the last click or Enter/Space target, which one module-level capture listener records at import, so a dialog that mounts inside the click handler still returns focus; `returnFocusRef`; `tabindex="-1"` is not tabbable; an empty panel traps. | None. Delete the products' own "focus the opener" code (trellis) and un-`fixme` seed's "holds focus from the commit" e2e. `RightDrawer` and `Modal` accept `returnFocusRef`. |
| `PageHeader` | Help button takes focus on click; carries `data-touch-target-overflow`. | Honour the attribute in density specs (above); remove niac's `::after` special case. |
| `SettingsTabs` | Wraps instead of scrolling; no `-mb-px`; no `data-phone-width-exempt="tab-scroll"`; sticky from `sm` up. | Delete niac's `HelpTabs` (same props); remove the `tab-scroll` exemption from specs. |
| `DataTable` | Frame is `relative` and, while it scrolls, a focusable labelled group; sort buttons 24px; checkboxes 24px; `getRowProps`, `search`, `toolbar`, `expandable`, `sortCycle`, `onSortChange`, `collation`; `selection.scope: 'all'`. | Delete niac's `ContainedTable` and the `tabindex` patch. `labels.selectAll` is unchanged for page scope. Nullish sort values now sort last. |
| `Checkbox` | 24px box; `id`, `name`, `data-testid`, `aria-*`, `ref` reach the input; `label` is a ReactNode. | None. |
| `Toggle` | `id`, `name`, `data-testid`, `aria-*` reach the switch button; `label` is a ReactNode. | None. |
| `Card` | `children` optional; adds `subtitle`, `icon`, `status` + `statusLabel`, `tone`, `padding`, `loading`, `error`, `empty`, `onClick`, `liveRegion`, `headingLevel`; new `CardRow`, `CardValue`, `CardDivider`. | **edit** seed: `status`, `statusLabel` (the StatusBadge's `accessibility.status.*` string), `enableLiveRegion` becomes `liveRegion`, `ariaLabel` becomes `aria-label`, `Status` becomes `CardStatus`; `CardRow` and `CardValue` keep their props (`value` may now be a node). **edit** niac: `StatusCard` is `Card` with `status`; `Card variant="elevated"`, `outlined` and `ghost` all become the one flat card (no variants, no gradients), `hover` is implied by `onClick`; `CardContent` is the card itself (move its `className` to the `Card`, and stack children with `space-y-*`), `CardHeader` is `title` and `headerAction`; `BaseCard` is `Card loading error empty` plus a three-line `getStatus` mapping at the call site. |
| `Modal` | `closeOnBackdrop`, `closeOnEscape`, `showCloseButton`, `size` (`sm` to `full`, and `wide`), `header`, `footer`, `labelledBy`, `ariaLabel`, `returnFocusRef`; default size `lg`; body is focusable when it scrolls and holds nothing tabbable. | **edit** seed and niac: `isOpen` becomes `open`, `closeOnBackdropClick` becomes `closeOnBackdrop`, size `xl` becomes `lg` or `3xl`, `ModalHeader`, `ModalBody` and `ModalFooter` become `header`, children and `footer`; pass `size="md"` where the call relied on the old default; `closeLabel` is required. |
| `FormField` | `label` and `hint` accept nodes; `labelAccessory`; optional `id`; `children` may be a plain node. | **edit** niac: `htmlFor` becomes `id` (the control keeps the same id), `helpText` becomes `labelAccessory={<HelpIcon ... />}`. |
| `Input` | Documented `register()` use; every native attribute and `ref` pass through. | **edit** seed and niac: `label`, `error` and `hint` move to a wrapping `FormField`; `containerClassName` becomes the field's `className`. |
| `Select` | Native `onChange` passes through next to `onValueChange`. | **edit** niac: `onChange(value)` becomes `onValueChange(value)`. |
| `Button` | `xs` size; `buttonClass`; new `ButtonLink`. | **edit** seed: `variant="solid" tone="violet"` is `primary`, `tone="red"` is `destructive`, `outline` and `gray` are `secondary`, `leftIcon` is `icon`. niac and trellis: `LinkButton` is `ButtonLink` with `renderLink={(p) => <Link to={...} {...p} />}`. |
| `CollapsibleSection` | `title` is a node; `count`, `status` + `statusLabel`, `readOnlyReason`, `variant`, `open` + `onOpenChange`, `id`, `data-testid`. Default variant is now bordered (the old look is `compact`). | **edit** niac: `isExpanded` and `onToggle` become `open` and `onOpenChange`; its `required` chip is a `StatusPill` inside `title`. |
| `StatusPill` | `icon` prop; new `StatusIndicator`, `StatusIcon`, `statusText`, `IndicatorTone`. | seed and niac `StatusBadge` becomes `StatusIndicator` with a translated `label`. |
| `Skeleton` | `variant`, `width`, `height`, `lines`. | niac's `CardSkeleton`, `TableRowSkeleton`, `StatCardSkeleton` were unused outside stories: delete them. |
| `Alert` | `size="sm"`, `data-testid`. | seed's local `Alert` (`status`) is imported only by stories and one test now that the pages use the shared one: delete it. Its hand-rolled `role="alert"` blocks inside the dashboard cards become `<Alert tone="error" size="sm">`. `dismissLabel` is required with `onDismiss`. |
| New | `HelpIcon`, `FormSection`, `ButtonLink`, `StatusIndicator`, `documentTitle`. | Replace stem's `HelpIcon`, `FormSection`, `FieldError`; niac's `HelpTip`. |

## Migration from v2 (986e485c) to v3

A re-copy plus the **edit** items; the rest is additive. After the re-copy a
product can drop the `ui/src/shared/` skip in its file-size gate: no file under
it is over 600 lines any more (the longest is 435), so the products' own limit
now holds for the copies.

| Component | Change | Action |
| --- | --- | --- |
| `RailFooter`, `RailProductSlot`, `railVersion` | New. | See "Rail footer" above; delete each product's own footer. |
| `RadioGroup` | New: native radios in a fieldset, 24px targets, hint, group error, `name` required. | Use for stem's setup wizard and reflector profile instead of hand-built radios. |
| `FormField` | `group` renders a fieldset and legend; the error and hint attach to the fieldset (`aria-describedby`) and are announced. `labelAccessory` is ignored in a group. | Wrap a checkbox or radio group in `<FormField group label=...>`. |
| `Select` | `options` is optional and JSX `<option>` / `<optgroup>` children render after it; `children` is now allowed. | niac can build options in JSX: pass them as children. |
| `Tooltip` | Escape no longer races the render (below). | None. |
| `Card` | A clickable card is a plain `div` with a real `<button>` laid over it, not `<section role="button">`; passes axe's aria-allowed-role. The button is named by `aria-label`, else the title (one is required). `headerAction` stays clickable. | **edit** specs that focused the card via `tabindex` or sent Enter or Space to it: the overlay is a native button (`getByRole('button', { name })`). A clickable card with neither title nor `aria-label` needs one. |
| `Checkbox`, `Toggle` | `onClick` reaches the control (`Toggle` runs it before `onChange`); `hideLabel` keeps the label as the accessible name and hides it visually. | None. |
| `Modal` | `size="full"` is `h-full max-w-4xl`: as tall as the viewport allows, the body scrolls inside. | **edit** a call that used `full` for width only: use `3xl`. |
| `Button` | `disabledReason`: with `disabled`, the button is `aria-disabled` (focusable, click and Enter swallowed, so no form submit) and a Tooltip carries the reason. | Replace seed's `GatedButton` with `<Button disabled={!allowed} disabledReason={t(...)}>`; delete `GatedButton.tsx`. |
| `DataTable` | Split into `DataTable.tsx`, `DataTableTypes.ts`, `DataTableModel.ts`, `DataTableSort.ts`, `DataTableHead.tsx`, `DataTableRow.tsx`, `DataTableParts.tsx`, `DataTableStyles.ts`; tests into five files plus the helper `test/DataTableTestUtils.tsx` (copied to `src/shared/test/`, a path the i18n copy gates skip like a test file). No API change: import `DataTable` and its types from `./shared/DataTable` as before. | Re-copy; drop the file-size skip. |

**The Tooltip Escape flake.** niac's "Escape dismisses tooltip" failed
intermittently under parallel workers. The cause was in the shared Tooltip, two
ways, both fixed:

1. The 120ms close timer reset `dismissed` when the pointer's grace period ended,
   even if focus was still on the trigger. A pointer that left within 120ms of an
   Escape brought the bubble back. `dismissed` now clears only when pointer and
   focus have both left.
2. The Escape listener was attached in an effect that ran after React rendered
   `open`. React renders a hover later than the pointer, so an Escape that
   arrived first found no listener. Hover and focus state now live in refs, and
   the listener is attached and removed by the same native events that set them,
   so it exists the moment the pointer or focus arrives.

`Tooltip.test.tsx` reproduces the first with fake timers (it fails on the old
code). The second is covered by a test that dispatches the events outside
`act()`; that one passes on the old code in jsdom, whose scheduler is too eager
to show the gap, so it is a guard, not a reproduction.

## Control sizes (UI-C-ROOTS-2)

Button, Input, Select and SearchInput share one height scale, so a toolbar
or form row lines up: `sm` is 32px and `md` (the default) 40px, both at 14px
type. Button also has `xs` (24px, 12px type) for dense table rows. Before
this, Input, Select and SearchInput came only at 40px, so products
hand-rolled 30-37px toolbar controls, and Button `sm` set 12px type, so
switching a button's size changed its font too. The audit counted seven
rendered button heights in one product.

| Component | Change | Action |
| --- | --- | --- |
| `Input`, `Select`, `SearchInput` | `size?: 'sm' \| 'md'`. It replaces the native `size` attribute (character width, or visible rows on a select), which no product used. | Replace hand-rolled 30-37px toolbar controls with `size="sm"`. |
| `Button` | `sm` is 14px type, not 12px. | None: check density and phone-width ratchets after the bump. |
| `Modal`, `RightDrawer` | The close button is a ghost `Button` at `sm`, 32px instead of 36px. | None. |
| `SearchInput` | The clear button is a ghost `Button`, one step under the box: 32px at `md`, 24px at `sm`. | None. |
| `ErrorBoundary` | Its actions are `Button` and `ButtonLink` (40px, `rounded-lg`) instead of hand-rolled 44px buttons. | None. |
| `CollapsibleSection` | The header row is 40px, not 36px. | None. |
| `controlClass` | Now `controlClass(size)`. | Only the package used it. |

## Tests

The component tests live in `test/` and run in roots CI. They import from
`vitest` explicitly, use `fireEvent` and clean up after themselves, and they
write nothing to the console: `test/strict-console.ts` fails any test that logs
(.github#288). The 390px layout is asserted as classes (`flex-wrap`, `min-w-0`,
`overflow-x-auto`, `data-phone-width-exempt`), because jsdom has no layout; the
phone-width gate measures the real thing in each product.

The package pins its own toolchain in `package.json`; read the file for the
current versions. It is a lockfile install with `min-release-age=7`, so Renovate
can see and bump every pin.

## Shell hooks and helpers (roots-ui-sweep, F-63)

Mechanism lives here; the product supplies its storage key, logger, fetch
wrapper and translations.

| Module | Use | Product keeps |
| --- | --- | --- |
| `accessibleName` | `accessibleNameIncluding(description, visible)` for WCAG 2.5.3 label-in-name. | Nothing: delete `lib/accessibleName.ts`. |
| `storage` | `createSafeStorage(onRefused)` returns `{ getItem, setItem }` that never throw. | A two-line `utils/storage.ts` that wires its logger. |
| `themeStore` | `createThemeStore({ storageKey, onStorageRefused })` and `useTheme(store)`. Defaults to `system`, follows other tabs, and keeps the choice for the page when storage refuses. `store.applyStoredTheme()` runs before `createRoot`. | `export const useTheme = () => useSharedTheme(store)`. |
| `useBuildVersion` | `useBuildVersion(request?)` asks `/__version` once. It starts at `dev`, and a refusal or no answer reads `unknown`. | An optional module-level `request` for its fetch wrapper. |
| `useConnectionStatus` | `useConnectionStatus(probe?)` returns `{ status, error, recheck }`. A healthy daemon is checked every 15 s and a failing one every 5 s; a check over 5 s fails with a `TimeoutError` DOMException. | An optional module-level `probe`. Maps `error` to its own error UI. |
| `useEventStream` | `useEventStream({ url, open, enabled, onEvent, onConnect })` returns `{ status, refusal, reconnect }` and keeps one server-sent event stream open. It reconnects after 1 s, doubling to 30 s, at once when the computer wakes or the network returns, and after 90 s without a byte, so the server must send a keep-alive at least every 30 s. A 204 or a 4xx other than 408, 425 and 429 is `refused` and not tried again. | `open` (its client's request, session renewal included), `enabled` (signed in and licensed), the JSON and its schemas, and `onConnect`, which loads the state missed while the stream was down. |
| `useLocale` | `useLocale()` and `localeFor(language)` give the BCP-47 tag for `Intl.*`. | Nothing. |
| `useTableLabels` | `useTableLabels({ loading?, selectRow? })` returns the DataTable's fixed strings from `common:table.*`, with `pageStatus` taking `{{page}}`, `{{pageCount}}` and `{{total}}`. | The `common:table.*` keys. |

`useLocale` and `useTableLabels` need `react-i18next` (an optional peer, major 18).

## Shell components (roots-ui-sweep, F-65)

| Module | Use | Product keeps |
| --- | --- | --- |
| `Toast`, `toastContext` | `ToastProvider({ labels: { region, dismiss } })` and `useToast().addToast({ type?, title?, message, details?, duration? })`. A toast is an Alert on a raised surface. It clears after 5 s by default, or stays when `duration <= 0`. The testids are `toast` and `toast-viewport`. | A provider wrapper that passes translated labels. niac keeps `showError` on top. Calls change from `addToast(message, type)` to `addToast({ message, type })`. |
| `test/renderWithToasts` | `renderWithToasts(ui, options)` wraps the render in the provider, inside any given `wrapper`. | Nothing. |
| `CommandPalette` | cmdk palette (`cmdk` is an optional peer). Props: `groups` (each with a unique `id`; labels may repeat or be empty), `labels`, `navigate`, `onNavigateError`, the shell actions and `extraActions`. Cmd/Ctrl+K toggles it unless `bindShortcut={false}`. | A wrapper that passes its router's `navigate`, its labels and its logger. |
| `ErrorBoundary` | A class with `variant: 'app' \| 'page'`. Labels are nodes, so `<Trans>` still follows the language. Also takes `onError`, `fallback` (render prop; return null for the standard fallback), `homeHref` and `showDetails` (development only). | The labels, the logger, and the stale-build `fallback` for `lazyPage`'s `PageLoadError`. Key the page boundary by path. |
| `lazyPage` | `lazyPage(() => import('./pages/X').then((m) => m.X))` in place of `React.lazy` for each route. A page file that will not load (a tab open over an update) reloads the document once; a second failure within 30s, or no session storage, rejects with `PageLoadError` instead of looping. No reload while the page is unloading, and a `beforeunload` guard on unsaved input still prompts. | Its page boundary's `fallback`: `error instanceof PageLoadError` → its "updated, reload" notice. |
| `PageLoader` | `PageLoader({ label })`, which is `role="status"` with a motion-safe spinner. | The translated label. |
| `StatusRollup` | `state` is ok, warn, crit, unknown or idle. Also takes `stateLabels`, `headline`, `body`, up to four `figures` (shown as dashes while the state is unknown) and `actions`. The testid is `status-rollup`. | `stateLabels` from `common:rollup.*`. |
| `NotFound` | `NotFound({ title, hint, action, header? })` renders a region with testid `not-found`. | The header and the home `ButtonLink`. |
| `AppSwitcher` | The "Mustard Seed apps" menu, drawn by `RailFooter` as its first action when the product passes `apps={{ label, load }}` (no product has a header bar). It opens upward in the expanded rail and beside the collapsed one. `load` is the product's authenticated GET of `SIBLINGS_PATH` (`/api/v1/fleet/siblings`, served by roots `pkg/fleet`). Each sibling links to `https://<page host>:<port>/` in a new tab, with its display name and icon. The browser remembers the answer, and the menu starts with the last one. A new answer shows as soon as the menu is closed and neither the pointer, a touch nor the focus is where something would move: on the footer's row of buttons, or, in a collapsed rail, on the footer and the page links. With no sibling it draws nothing. In the footer the testids are `rail-apps`, `rail-apps-menu` and `rail-apps-<product>`. `parseSiblings` and `siblingURL` are exported. | The translated label and the `load` call through its own API client. |

## Vitest test kit (roots-ui-sweep, F-69)

For a product's Vitest setup and theme tests. `axe-core` is an optional peer, needed only for `test/a11y`.

| Module | Use | Product keeps |
| --- | --- | --- |
| `test/browserStubs` | `installBrowserStubs()` puts in matchMedia, ResizeObserver, IntersectionObserver, EventSource and `scrollIntoView`, and makes canvas `getContext` return null. They are plain classes, so `vi.restoreAllMocks()` and `vi.unstubAllGlobals()` leave them alone. `setSystemColorScheme(scheme)` and `setMediaMatches(query, matches)` change an answer and notify its listeners. `installMemoryStorage()` swaps in a fresh `MemoryStorage`. | Its fetch and WebSocket mocks. |
| `test/processGuard` | `installProcessGuard()`, called once in the Vitest setup, fails a file that leaves `process` or `process.env` changed, and undoes it. For a suite on Vitest's `vmThreads` pool, where files share Node's process. | Nothing. |
| `test/renderSettled` | `await renderSettled(ui)` renders and returns once mocked reads and on-demand imports have been drawn, so a test reads the page instead of polling for a second of real time. | With React Query, `notifyManager.setScheduler(queueMicrotask)` in its Vitest setup. |
| `test/a11y` | `expectNoAxeViolations(el, { disabledRules?, allowedIncomplete? })` fails on a violation and on any rule axe could not decide. region, color-contrast and label-content-name-mismatch are always off, because jsdom cannot evaluate them. `runAxe` returns the raw results. | A reason beside every extra disabled or allowed rule. |
| `test/palette` | `loadPalette(mode, productCssPaths)` returns the `--color-*` hex tokens after the shared theme, then the product sheets, `:root` before `.dark`. Also exports `SURFACES`, `rgb`, `linear` and `contrast`. | The paths of its own stylesheets. |
| `test/i18nMissingKeyGate` | `installMissingKeyGate(i18next, { ignore? })` fails the test that renders a key which does not resolve. A lookup with a `defaultValue` is treated as optional. `createMissingKeyGate` is the same without the hooks. | `ignore` entries, as `namespace:key`, each with a reason. |
| `test/i18nParity` | `describeI18nParity({ reference, translations, namespaces, doNotTranslate? })` registers the locale parity suite: each translation ships the reference's namespace files and key paths, every loaded namespace is covered, and each do-not-translate term in a reference value appears in the translation (case-insensitive, whole word). Pass each locale as `import.meta.glob('<dir>/<lang>/*.json', { eager: true, import: 'default' })`. `keyDifferences` and `untranslatedTermViolations` are the checks without the suite. | Its locale globs, namespace list and do-not-translate terms. |
| `test/classNames` | `describeClassNames({ root, css?, source?, unstyled? })` fails on a class the source uses and the product's CSS does not define, such as a misspelt `mb-default`. It reads `className` attributes, the arguments of `cn()` and `cx()`, and constants of the same file they use; a class put together from parts, or imported, is not read. The CSS comes from Vite and the product's own PostCSS setup (optional peer `vite`, major 8), so no build is needed. Tailwind does not load in the `vmThreads` pool, nor most products' setup file outside jsdom, so give the test a Vitest project of its own with `environment: 'node'`, `pool: 'threads'` and no `setupFiles`. | `root`, and in `unstyled` a handful at most of classes that a script finds and no CSS styles. |
| `test/uiConformance` | `assertUiConformance({ root, dirs, rules? })` fails on any of these in `.ts`, `.tsx` and `.css` (not tests, stories, `.d.ts` or comments): a raw `<button>`, `<input>`, `<select>`, `<textarea>` or `<table>` (file, hidden, range and colour inputs pass); `text-[…]` type sizes; palette or literal colours in a utility; inline `fontSize`; an h1–h4 sized by bare `text-*`; a date or number formatted with no locale or a literal one instead of `useLocale()`; and product CSS that redefines a class theme.css or scale.css ships (`.dark` excepted). A raw control, colour or `fontSize` the design needs says why in a comment above it, `// raw-control: <reason>`, which covers that one line. An exemption that covers nothing fails too. The check prints how many exemptions there are, and adds the count to a GitHub job's summary. `findUiConformance` returns both. (UI-C-GATE-1) | The folders to scan. |
| `test/storybookStall` | `storybookStallReporter({ stallMs? })` is a Vitest reporter for the Storybook project in CI. It announces each story as it starts, and fails a run that reports nothing for 60 s, naming the files that never started and those that did not finish. (F-128) | `reporters: process.env.CI ? ['default', storybookStallReporter()] : ['default']`. |
| `test/storybookPage` | `steadyPage(playwright)` is the browser provider for the Storybook project. The page keeps one size, 1440 by 1100, and only the iframe with the story changes: on a busy machine Chromium at times stopped drawing after the page's resize, and the story timed out. A story larger than the page fails. | `browser: { provider: steadyPage(playwright), … }`, with `playwright` from `@vitest/browser-playwright`. |
| `test/storybookRun` | Runs Vitest with the arguments given: `node node_modules/@mustardseednetworks/ui-shared/dist/test/storybookRun.js run --config vitest.storybook.config.ts --project=storybook`. A workaround for [vitest#11243](https://github.com/vitest-dev/vitest/issues/11243): files whose page never loaded run once more, if nothing else failed or was left half done, and the job summary says so. A second stall fails. Remove it once Vitest bounds the wait. (F-128) | `test:storybook:run` in `package.json` calls it in place of Vitest. |

## Playwright helpers (roots-ui-sweep, F-70)

`@playwright/test` is an optional peer. Only `e2e/languageLayout` loads it at run time (for `expect`); the rest import it for types, so the phone-width setup runs under plain node. Route lists and ceilings stay in each product.

| Module | Use | Product keeps |
| --- | --- | --- |
| `e2e/a11y` | `axeViolations(page, { within? })` runs axe for WCAG 2.2 A and AA with contrast on and names each failing element. `keyboardReport(page, { limit? })` tabs through the page and returns how many controls it reached, those `withoutRing` when focused, and visible ones left `unreached`; run it in chromium, because Safari tabs to buttons only by setting. `tabTo(page, control, { limit? })` tabs until the control has focus. (FR-A11Y) | Its routes, `page.addInitScript({ content: axe.source })` and `disableAnimations`. |
| `e2e/density` | `findHorizontalOverflow(page, { tolerancePx? })` lists elements wider than their box, skipping `[data-phone-width-exempt]`, `<select>`, `[data-touch-target-overflow]`, ellipsis cells and visually-hidden boxes. `measureHeaderFootprint(page, { trailSelector?, trailGapPx? })` returns the page header's rounded height, less the trail when one is named, or -1 when there is no header. | Its routes and ceilings. |
| `e2e/controlScale` | `findOffScaleControls(page, { heights?, tolerancePx? })` lists visible buttons, selects and text-like inputs whose height is not 24, 32, 40 or 44 px, skipping native inputs, `[data-control-scale-exempt]` and `[data-touch-target-overflow]`. `findOffScaleTitles(page)` lists visible h1s whose size or weight differ from `.heading-1` at the current viewport, and throws when scale.css is not loaded. (UI-C-GATE-1) | Its routes or stories and ceilings. |
| `e2e/screenshots` | `SCREENSHOT_MATCH`, for `expect: { toHaveScreenshot: SCREENSHOT_MATCH }` in the visual gate's Playwright config: at most 10 changed pixels, with animations off. Redrawing a page in the pinned container changes none; one changed digit is about 32. (UI-C-GATE-3) | Its stories and baselines, redrawn by CI with `--update-snapshots=all`. |
| `e2e/languageLayout` | `setLanguage(page, storageKey, lang)`, `expectNoHorizontalScroll(page)` and `expectNoClippedText(page, selector)`. | Its storage key and routes. |
| `e2e/phoneWidth` | `runPhoneWidthSetup(signIn)` checks `BASE_URL`, `STORAGE_STATE` and `NODE_PATH`, launches the gate's own Playwright from `NODE_PATH`, calls `signIn(context)`, saves the session and always closes the browser. | A `phone-width-sign-in.ts` that passes its sign-in. |
| `e2e/auth` | `AUTH_STORAGE_STATE`, `disableAnimations(page)`, `skipSetupWizard(page)` and `loginViaApi(request, credentials)`, which throws with the status and body on a refusal. | Its credentials and UI sign-in flow. |
