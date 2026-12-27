# golyze brand

The golyze logo is a lowercase *g* whose lower loop runs a full turn back into the bowl: one closed loop, for the edit, lint, and fix cycle that golyze runs in on every edit an agent makes. In the wordmark, the symbol stands in for the first letter.

| | Light background | Dark background |
| --- | --- | --- |
| Wordmark | [golyze-wordmark.svg](golyze-wordmark.svg) | [golyze-wordmark-white.svg](golyze-wordmark-white.svg) |
| Symbol | [golyze-symbol.svg](golyze-symbol.svg) | [golyze-symbol-white.svg](golyze-symbol-white.svg) |
| Icon (round) | [golyze-icon.svg](golyze-icon.svg) | [golyze-icon-dark.svg](golyze-icon-dark.svg) |
| Avatar (square) | [golyze-avatar.svg](golyze-avatar.svg), [512 px PNG](golyze-avatar-512.png) | [golyze-avatar-dark.svg](golyze-avatar-dark.svg), [512 px PNG](golyze-avatar-dark-512.png) |

- [golyze-symbol-square.svg](golyze-symbol-square.svg): the symbol centered in a 48 × 48 square, the source for icons.
- [favicon.svg](favicon.svg): the square symbol; it turns white when the system is in dark mode, so it does not belong in a README, where GitHub's theme can differ from the system's.
- [golyze-avatar-dark-512.png](golyze-avatar-dark-512.png): the picture for the golyze organization on GitHub.
- [golyze-social-preview.png](golyze-social-preview.png) (1280 × 640, [SVG](golyze-social-preview.svg)): the repository's social preview.

All strokes are converted to filled outlines, so every tool draws the same shape.

## Usage

```html
<img alt="" src="docs/brand/golyze-icon.svg#gh-light-mode-only" width="112" height="112">
<img alt="" src="docs/brand/golyze-icon-dark.svg#gh-dark-mode-only" width="112" height="112">
```

The README opens with the round icon above its title; the `alt` is empty because the title already says the name. On GitHub, the `#gh-light-mode-only` and `#gh-dark-mode-only` suffixes show each image under the matching GitHub theme. A `<picture>` with `prefers-color-scheme` follows the operating system instead, so with GitHub set to light and the system set to dark it shows the icon meant for the dark theme. Sites that ignore the suffixes, such as pkg.go.dev, show both icons side by side. The wordmark takes the same suffixes; on those sites the one matching the background is invisible, so one wordmark stays readable.

- **Colors:** ink `#15171a` on light backgrounds (17.96:1 on white) and white `#ffffff` on dark backgrounds (18.92:1 on GitHub's `#0d1117`). The logo takes no other colors. Go Blue `#00ADD8` reaches only 2.64:1 on white, below the 3:1 that WCAG 1.4.11 asks of graphics.
- **Dark pictures:** the social preview and the README's picture of an agent's loop use the ground `#0b0d10` (19.46:1 for white) and a texture of `#3b434d` dots. Their secondary text is gray: `#a3abb5` (8.38:1) in the preview and `#98a1ab` in the README's picture, 6.94:1 on the agent's window (`#12161b`). There, red `#ff9d94` (9.08:1) marks a failure or a removed line, and green `#7ee2a0` (11.48:1) a pass or an added one. The text of the README's picture, in Figtree and Geist Mono, is converted to outlines.
- **Clear space:** at least half the bowl's outer diameter on every side; in the wordmark, about a quarter of the letter height.
- **Minimum size:** 16 px tall for the symbol and 20 px tall for the wordmark, checked at 1× pixel density. There is no separate small-size version: one fitted to a 16 px pixel grid looked heavier than the scaled symbol.
- **Don't** retype the wordmark in Figtree (the font's *g* differs from the symbol), recolor part of it, stretch, rotate, or add effects, or combine it with the Go logo, a stylized "Go", or the Go gopher, which [Go's brand guidelines](https://go.dev/brand) restrict.

## Construction

The symbol is drawn on a 48 × 48 grid with a stroke of 5 and round ends:

- **Bowl:** a circle centered at (22, 19) with radius 10.
- **Stem:** x = 32 from y = 9 to y = 33, with a round top.
- **Lower loop:** a circle centered at (22, 33) with radius 10, drawn clockwise from the stem's foot until it meets the bowl's circle at (14.859, 26). Ending there keeps the round end inside the bowl's stroke.
- **Bounding box:** x 9.5–34.5, y 6.5–45.5.

In the square avatar, the symbol is 55% as tall as the square. In the social preview, the wordmark is 520 px wide, and the tagline below it, in Figtree at weight 400, is exactly as wide.

The wordmark sets "olyze" in [Figtree](https://github.com/erikdkennedy/figtree) at weight 600, converted to outlines, with the font's kerning and −10/1000 em tracking. Figtree is licensed under the SIL Open Font License 1.1. In the wordmark the symbol's stroke matches the stem of Figtree's *l* (112/1000 em), and the bowl's outer diameter matches the height of the *o*. The lower loop drops below the *y*'s descender (−305 against −212). A loop squeezed to the descender closed its counter, so it keeps the symbol's depth.
