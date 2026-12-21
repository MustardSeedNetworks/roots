# Shared interface theme

`msn-shared.css` here is the colour half of every product's UI. It ships in
`@mustardseednetworks/ui-shared` as `@mustardseednetworks/ui-shared/theme.css`,
and each UI repo (`seed`, `stem`, `niac-go`, `trellis`) imports it from there.

## Why one file

On 2026-09-15 the four copies were three different files
([.github#69](https://github.com/MustardSeedNetworks/.github/issues/69)):
`seed` and `niac-go` identical, `stem` carrying its own darker success green,
`trellis` carrying an extra typography block. Every repo was green the whole
time — a per-repo check cannot see a fleet-wide divergence — and all four
shipped a light-mode `--color-surface-border` at 1.45:1 against WCAG 1.4.11's
3:1 for a UI edge.

The products used to keep byte-identical copies, compared by sha256. The
package replaces the copies: there is one file, and the comments explaining
*why* a value is what it is travel with it. Those comments are the only record
of the measurements behind them.

The measurements themselves are no longer only comments. `scripts/check-theme-contrast.py`
(in this package) enumerates every text-token × surface-token pair in both modes and fails under
4.5:1 for text (1.4.3) or 3:1 for a UI edge (1.4.11); roots CI runs it on
every change. It exists because of
[.github#74](https://github.com/MustardSeedNetworks/.github/issues/74): each
token's comment recorded its ratio "on base, on raised", so `surface-hover`,
`surface-sunken`, `surface-deep` and the rail were never measured, and **eleven
tokens sat under their floor on a surface nobody had looked at** — including
`--color-surface-border`, which #69 had just darkened *for* its 3:1 and which
measured 2.63:1 on hover in dark mode. A palette is only as measured as its
worst pair.

## Changing a colour

1. Edit `theme/msn-shared.css` here and run the contrast check.
2. Release the package (release-please cuts `ui-shared-v*`), then bump the
   pin in each product.

## Scope

Colour tokens, including the status pill text tokens, plus the small
component layer built on them (`.kicker`, `.figure`, `.panel`, `.target`).

The type and spacing scale is `msn-scale.css`, exported as
`@mustardseednetworks/ui-shared/scale.css` and imported right after
`theme.css`. Until 2026-12-21 `seed`, `stem` and `niac-go` each kept the same
84 classes in their own `index.css`, copied by hand and already drifting
(stem's `.heading-1` was extrabold), and `trellis` defined ten of them. The
shared file keeps the classes two or more products use; a product deletes its
own copies when it imports it, because a later definition of the same class
wins.

## Product hues (set C, owner 2026-09-15)

These are **not** in the shared file: each repo sets them in its own
`ui/src/theme/product-<name>.css`, because the brand anchor is the one thing
the products do not share. They are published here so the four stay one
family.

| Product | Light | worst light | Dark | worst dark |
| --- | --- | --- | --- | --- |
| `seed` | `#2f7d3a` | 3.97 on sunken | `#34b244` | 4.91 on hover |
| `stem` | `#1565c0` | 4.47 on sunken | `#2d81e1` | 3.45 on hover |
| `niac` | `#6a3fa8` | 5.66 on sunken | `#9569d3` | 3.38 on hover |
| `trellis` | `#b94689` | 3.80 on sunken | `#cd5199` | 3.38 on hover |

**Six of those eight are under 4.5:1 as text on their worst surface.** This
table used to claim "each dark value is at least 4.5:1 on the dark page
ground", which was true and beside the point: the page ground is the *easiest*
surface, and the same token on a hovered row is a full point worse. The owner
kept the hues (2026-09-22) and asked for separate high-contrast pill text
instead (below). A product hue is safe as a fill, an icon or large text, not
as small text on `surface-hover` or `surface-sunken`. Measure a product's
file from a roots checkout:

```sh
python3 ui/shared/scripts/check-theme-contrast.py --product <repo>/ui/src/theme/product-<name>.css
```

## Pill text

A status pill paints its hue as a 5–20 % wash and labels it in the same hue.
That fails at every usable alpha, because the wash pulls the ground toward the
text: the bare status hues measure 3.45–3.71:1 on their own /20 wash. So a
pill's label takes a `-strong` token, the smallest same-hue lightness step
that reaches 4.6:1 on a /20 wash over every panel surface (UI-FLEET-3,
[.github#74](https://github.com/MustardSeedNetworks/.github/issues/74)).

The rule, gated in each product by `ui/src/theme/pillText.test.ts`: an
element carrying `bg-<hue>/N` (N under 50, any variant prefix) and
`text-<hue>` takes `text-<hue>-strong`. Icons keep the bare hue. A wash above
/20 is refused, because /20 is the darkest ground the tokens are measured on.

The status four are in `msn-shared.css`:

| Token | Light | Dark |
| --- | --- | --- |
| `--color-status-success-strong` | `#235e3a` | `#56c785` |
| `--color-status-warning-strong` | `#6d4e07` | `#deab34` |
| `--color-status-error-strong` | `#932e2e` | `#e5a2a2` |
| `--color-status-info-strong` | `#0f548f` | `#7eb8ea` |

`--color-brand-primary-strong` is per product, derived from the set C hue the
same way, in each `product-<name>.css`:

| Product | Light | Dark |
| --- | --- | --- |
| `seed` | `#24602d` | `#45c956` |
| `stem` | `#11529d` | `#76adeb` |
| `niac` | `#633b9e` | `#ba9de2` |
| `trellis` | `#8a3466` | `#df90be` |

`check-theme-contrast.py` measures every `-strong` token on its hue's wash at
/5, /10, /15 and /20 over each panel surface; pass `--table` to print the
worst ratio per alpha. Derive a new value with an HSL-lightness step of 0.002
or finer: a coarser step lands on different hex values than the ones above.

## Dark mode

Dark is the night version of the light theme, not a second palette (owner,
2026-09-15). It used to sit at 195–208° cold steel against a 44–50° warm-cream
light theme and shared only the status hues. Every surface and text token is
now derived at hue 43–51°, and every pair is measured by the script above:
text 4.5:1 or better, UI edges 3:1 or better. Four dark tokens moved in #74 to
hold that on `surface-hover` — `text-muted`, `log-fatal`, `accent-gold` and
`surface-border` — each by the smallest same-hue lightness step that clears the
floor, so the approved character of the palette is unchanged.
