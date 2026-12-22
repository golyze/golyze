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
- [golyze-social-preview.png](golyze-social-preview.png) (1280 × 640, [SVG](golyze-social-preview.svg)): the repository's social preview.

All strokes are converted to filled outlines, so every tool draws the same shape.

## Usage

```html
<img alt="golyze" src="docs/brand/golyze-wordmark.svg#gh-light-mode-only" height="64">
<img alt="golyze" src="docs/brand/golyze-wordmark-white.svg#gh-dark-mode-only" height="64">
```

On GitHub, the `#gh-light-mode-only` and `#gh-dark-mode-only` suffixes show each image under the matching GitHub theme. A `<picture>` with `prefers-color-scheme` follows the operating system instead, so with GitHub set to light and the system set to dark it shows the white wordmark on a white page. Sites that ignore the suffixes, such as pkg.go.dev, show both images side by side; the one matching the background is invisible, so one wordmark stays readable. The README's round icon has a filled background, so both show there.

- **Colors:** ink `#15171a` on light backgrounds (17.96:1 on white) and white `#ffffff` on dark backgrounds (18.92:1 on GitHub's `#0d1117`). No other colors. Go Blue `#00ADD8` reaches only 2.64:1 on white, below the 3:1 that WCAG 1.4.11 asks of graphics.
- **Clear space:** at least half the bowl's outer diameter on every side; in the wordmark, about a quarter of the letter height.
- **Minimum size:** 16 px tall for the symbol and 20 px tall for the wordmark, checked at 1× pixel density. There is no separate small-size version: one fitted to a 16 px pixel grid looked heavier than the scaled symbol.
- **Don't** retype the wordmark in Figtree (the font's *g* differs from the symbol), recolor part of it, stretch, rotate, or add effects, or combine it with the Go logo, a stylized "Go", or the Go gopher, which [Go's brand guidelines](https://go.dev/brand) restrict.

## Construction

The symbol is drawn on a 48 × 48 grid with a stroke of 5 and round ends:

- **Bowl:** a circle centered at (22, 19) with radius 10.
- **Stem:** x = 32 from y = 9 to y = 33, with a round top.
- **Lower loop:** a circle centered at (22, 33) with radius 10, drawn clockwise from the stem's foot for 225° until it meets the bowl at (14.93, 25.93).
- **Bounding box:** x 9.5–34.5, y 6.5–45.5.

The wordmark sets "olyze" in [Figtree](https://github.com/erikdkennedy/figtree) at weight 600, converted to outlines, with the font's kerning and −10/1000 em tracking. Figtree is licensed under the SIL Open Font License 1.1. In the wordmark the symbol's stroke matches the stem of Figtree's *l* (112/1000 em), and the bowl's outer diameter matches the height of the *o*. The lower loop drops below the *y*'s descender (−305 against −212). A loop squeezed to the descender closed its counter, so it keeps the symbol's depth.
