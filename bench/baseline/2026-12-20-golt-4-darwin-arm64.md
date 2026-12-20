# golt (Go prototype), 2026-12-20, fourth run

golt at commit `fa03109` on the `speed` group, 3 samples per scenario, on the
machine of [the golangci-lint and guff baseline](2026-12-19-darwin-arm64.md),
whose numbers are the targets below and were not measured again. Produced by
`go run ./bench measure -group speed -tools golt -samples 3`, then `bench
goals` and `bench report` on the run (`golt-speed-11`).

The bench now warms the Go build cache with `go list -deps -test -export`
for every tool set; before, a golt-only run warmed it without `-export`,
which left cgo's output out of the cache and made go-sqlite3 and fyne slow
in [the third run](2026-12-20-golt-3-darwin-arm64.md). An earlier run of the
same build, `golt-speed-10`, overlapped another session's browser tests on
the machine and is not used.

As before, only the interleaved comparisons compare builds. golt-base is
the build at the start of this round (`1998092`).

## Interleaved dev-cold comparison

`go run ./bench measure -group speed -tools golt,golt-base -scenario dev-cold
-procs 0 -samples 5`. Medians; ratio is against guff.

| Repo | golt-base wall | golt wall | golt-base CPU | golt CPU | golt-base / guff | golt / guff |
|---|---|---|---|---|---|---|
| text | 848ms | 821ms | 7.33s | 7.28s | 0.88 ✓ | 0.85 ✓ |
| sys | 161ms | 113ms | 0.47s | 0.45s | 1.66 ✗ | 1.16 ✗ |
| tools | 476ms | 477ms | 3.24s | 3.26s | 0.97 ✓ | 0.97 ✓ |
| containerd | 753ms | 773ms | 5.16s | 5.37s | 1.10 ✗ | 1.13 ✗ |
| prometheus | 1.59s | 1.46s | 12.88s | 13.33s | 0.99 ✓ | 0.92 ✓ |
| lo | 212ms | 211ms | 0.87s | 0.89s | 0.84 ✓ | 0.84 ✓ |
| cobra | 112ms | 110ms | 0.33s | 0.34s | 0.91 ✓ | 0.90 ✓ |
| tailscale | 2.14s | 2.09s | 16.64s | 17.03s | 0.91 ✓ | 0.89 ✓ |
| protobuf-go | 427ms | 427ms | 2.92s | 3.01s | 0.96 ✓ | 0.96 ✓ |
| opentelemetry-go | 681ms | 663ms | 5.34s | 5.53s | 1.05 ✗ | 1.02 ✗ |
| golangci-lint | 461ms | 463ms | 2.81s | 2.83s | 0.85 ✓ | 0.86 ✓ |
| ent | 229ms | 242ms | 1.41s | 1.51s | 0.81 ✓ | 0.86 ✓ |
| go-sqlite3 | 290ms | 277ms | 1.38s | 1.33s | 1.84 ✗ | 1.75 ✗ |
| lazygit | 502ms | 489ms | 3.46s | 3.53s | 0.98 ✓ | 0.96 ✓ |
| fyne | 1.03s | 610ms | 6.36s | 4.35s | 1.61 ✗ | 0.95 ✓ |
| ebiten | 536ms | 515ms | 3.73s | 3.75s | 0.97 ✓ | 0.93 ✓ |
| wireguard-go | 135ms | 124ms | 0.54s | 0.54s | 1.02 ✗ | 0.94 ✓ |
| zap | 133ms | 130ms | 0.54s | 0.56s | 0.82 ✓ | 0.80 ✓ |
| sentry-go | 368ms | 370ms | 2.10s | 2.19s | 0.88 ✓ | 0.89 ✓ |
| **pass, geomean** | | | | | 13/19, 1.02 | 15/19, 0.96 |

Geomean golt / golt-base: wall 0.939, CPU 0.996. Issue counts are the same
for both builds on all 19.

## Interleaved ci-cold comparison

The same with `-scenario ci-cold`. Ratio is against the target, a tenth of
golangci-lint's ci-cold.

| Repo | golt-base wall | golt wall | golt-base CPU | golt CPU | golt-base / target | golt / target |
|---|---|---|---|---|---|---|
| text | 1.09s | 1.08s | 8.20s | 8.17s | 1.66 ✗ | 1.65 ✗ |
| sys | 423ms | 379ms | 1.07s | 1.05s | 1.64 ✗ | 1.47 ✗ |
| tools | 668ms | 677ms | 4.31s | 4.34s | 0.91 ✓ | 0.92 ✓ |
| containerd | 930ms | 922ms | 6.65s | 6.80s | 0.76 ✓ | 0.75 ✓ |
| prometheus | 2.58s | 2.47s | 17.56s | 17.85s | 0.49 ✓ | 0.47 ✓ |
| lo | 492ms | 490ms | 1.69s | 1.70s | 0.93 ✓ | 0.92 ✓ |
| cobra | 375ms | 378ms | 0.89s | 0.89s | 1.53 ✗ | 1.54 ✗ |
| tailscale | 2.67s | 2.66s | 20.59s | 20.34s | 0.35 ✓ | 0.35 ✓ |
| protobuf-go | 635ms | 626ms | 3.65s | 3.73s | 1.08 ✗ | 1.07 ✗ |
| opentelemetry-go | 888ms | 875ms | 6.29s | 6.44s | 0.73 ✓ | 0.72 ✓ |
| golangci-lint | 747ms | 757ms | 4.61s | 4.61s | 0.60 ✓ | 0.61 ✓ |
| ent | 507ms | 511ms | 2.64s | 2.67s | 0.73 ✓ | 0.73 ✓ |
| go-sqlite3 | 942ms | 949ms | 5.12s | 5.14s | 0.86 ✓ | 0.87 ✓ |
| lazygit | 715ms | 697ms | 4.52s | 4.55s | 0.77 ✓ | 0.75 ✓ |
| fyne | 7.55s | 7.50s | 60.31s | 60.27s | 4.41 ✗ | 4.38 ✗ |
| ebiten | 696ms | 691ms | 4.67s | 4.72s | 0.88 ✓ | 0.88 ✓ |
| wireguard-go | 395ms | 407ms | 1.32s | 1.36s | 1.08 ✗ | 1.12 ✗ |
| zap | 394ms | 397ms | 1.26s | 1.27s | 0.95 ✓ | 0.96 ✓ |
| sentry-go | 640ms | 644ms | 3.88s | 4.01s | 0.64 ✓ | 0.64 ✓ |
| **pass, geomean** | | | | | 13/19, 0.93 | 13/19, 0.93 |

Geomean golt / golt-base: wall 0.992, CPU 1.009.

## Goals

Each cell: golt median / target (ratio, ✓ when ≤ 1).

| Repo | CI cold (≥10x golangci-lint) | Dev cold (≤ guff) | No change (≤0.1s) | Edit, append (≤0.3s) | Edit, shift (≤0.3s) |
|---|---|---|---|---|---|
| text | 1.15s / 656ms (1.75 ✗) | 896ms / 961ms (0.93 ✓) | 14ms / 100ms (0.14 ✓) | 55ms / 300ms (0.18 ✓) | 55ms / 300ms (0.18 ✓) |
| sys | 382ms / 258ms (1.48 ✗) | 113ms / 97ms (1.16 ✗) | 15ms / 100ms (0.15 ✓) | 36ms / 300ms (0.12 ✓) | 28ms / 300ms (0.09 ✓) |
| tools | 746ms / 735ms (1.01 ✗) | 538ms / 490ms (1.10 ✗) | 16ms / 100ms (0.16 ✓) | 205ms / 300ms (0.68 ✓) | 207ms / 300ms (0.69 ✓) |
| containerd | 927ms / 1.23s (0.75 ✓) | 725ms / 684ms (1.06 ✗) | 27ms / 100ms (0.27 ✓) | 84ms / 300ms (0.28 ✓) | 76ms / 300ms (0.25 ✓) |
| prometheus | 2.48s / 5.22s (0.47 ✓) | 1.53s / 1.60s (0.95 ✓) | 15ms / 100ms (0.15 ✓) | 70ms / 300ms (0.23 ✓) | 72ms / 300ms (0.24 ✓) |
| lo | 499ms / 531ms (0.94 ✓) | 212ms / 252ms (0.84 ✓) | 13ms / 100ms (0.13 ✓) | 69ms / 300ms (0.23 ✓) | 92ms / 300ms (0.31 ✓) |
| cobra | 399ms / 246ms (1.62 ✗) | 111ms / 122ms (0.91 ✓) | 14ms / 100ms (0.14 ✓) | 60ms / 300ms (0.20 ✓) | 65ms / 300ms (0.22 ✓) |
| tailscale | 2.62s / 7.57s (0.35 ✓) | 2.14s / 2.34s (0.92 ✓) | 24ms / 100ms (0.24 ✓) | 104ms / 300ms (0.35 ✓) | 104ms / 300ms (0.35 ✓) |
| protobuf-go | 620ms / 586ms (1.06 ✗) | 379ms / 446ms (0.85 ✓) | 16ms / 100ms (0.16 ✓) | 44ms / 300ms (0.15 ✓) | 41ms / 300ms (0.14 ✓) |
| opentelemetry-go | 872ms / 1.22s (0.71 ✓) | 672ms / 650ms (1.03 ✗) | 16ms / 100ms (0.16 ✓) | 50ms / 300ms (0.17 ✓) | 49ms / 300ms (0.16 ✓) |
| golangci-lint | 768ms / 1.25s (0.62 ✓) | 431ms / 540ms (0.80 ✓) | 16ms / 100ms (0.16 ✓) | 89ms / 300ms (0.30 ✓) | 89ms / 300ms (0.30 ✓) |
| ent | 513ms / 695ms (0.74 ✓) | 245ms / 282ms (0.87 ✓) | 16ms / 100ms (0.16 ✓) | 52ms / 300ms (0.17 ✓) | 51ms / 300ms (0.17 ✓) |
| go-sqlite3 | 917ms / 1.09s (0.84 ✓) | 249ms / 158ms (1.58 ✗) | 13ms / 100ms (0.13 ✓) | 122ms / 300ms (0.41 ✓) | 122ms / 300ms (0.41 ✓) |
| lazygit | 731ms / 932ms (0.78 ✓) | 491ms / 511ms (0.96 ✓) | 21ms / 100ms (0.21 ✓) | 96ms / 300ms (0.32 ✓) | 97ms / 300ms (0.32 ✓) |
| fyne | 7.70s / 1.71s (4.51 ✗) | 620ms / 643ms (0.96 ✓) | 17ms / 100ms (0.17 ✓) | 54ms / 300ms (0.18 ✓) | 53ms / 300ms (0.18 ✓) |
| ebiten | 696ms / 788ms (0.88 ✓) | 477ms / 555ms (0.86 ✓) | 16ms / 100ms (0.16 ✓) | 62ms / 300ms (0.21 ✓) | 62ms / 300ms (0.21 ✓) |
| wireguard-go | 419ms / 365ms (1.15 ✗) | 117ms / 132ms (0.89 ✓) | 13ms / 100ms (0.13 ✓) | 33ms / 300ms (0.11 ✓) | 30ms / 300ms (0.10 ✓) |
| zap | 396ms / 415ms (0.95 ✓) | 117ms / 162ms (0.72 ✓) | 14ms / 100ms (0.14 ✓) | 52ms / 300ms (0.17 ✓) | 52ms / 300ms (0.17 ✓) |
| sentry-go | 661ms / 999ms (0.66 ✓) | 372ms / 418ms (0.89 ✓) | 14ms / 100ms (0.14 ✓) | 97ms / 300ms (0.32 ✓) | 99ms / 300ms (0.33 ✓) |
| **pass, geomean ratio** | 12/19, 0.94 | 14/19, 0.95 | 19/19, 0.16 | 19/19, 0.23 | 19/19, 0.23 |

## Measurements

### ci-cold, all cores

| Repo | Tool | Wall median (95% CI) | Noise | CPU (user+sys) | Peak RSS | Issues | Failed |
|---|---|---|---|---|---|---|---|
| text | golt | 1.15s (1.14s–1.16s) | – | 8.31s | 3252 MB | 620 | 0 |
| sys | golt | 382ms (380ms–382ms) | – | 1.05s | 277 MB | 88 | 0 |
| tools | golt | 746ms (729ms–773ms) | – | 4.49s | 1695 MB | 873 | 0 |
| containerd | golt | 927ms (924ms–934ms) | – | 6.81s | 2514 MB | 1182 | 0 |
| prometheus | golt | 2.48s (2.48s–4.35s) | – | 18.16s | 3172 MB | 945 | 0 |
| lo | golt | 499ms (494ms–503ms) | – | 1.70s | 583 MB | 0 | 0 |
| cobra | golt | 399ms (387ms–434ms) | – | 907ms | 194 MB | 65 | 0 |
| tailscale | golt | 2.62s (2.62s–2.84s) | – | 20.64s | 3184 MB | 5636 | 0 |
| protobuf-go | golt | 620ms (617ms–625ms) | – | 3.70s | 1787 MB | 2027 | 0 |
| opentelemetry-go | golt | 872ms (872ms–918ms) | – | 6.49s | 2907 MB | 0 | 0 |
| golangci-lint | golt | 768ms (744ms–857ms) | – | 4.59s | 1303 MB | 56 | 0 |
| ent | golt | 513ms (504ms–528ms) | – | 2.69s | 819 MB | 116 | 0 |
| go-sqlite3 | golt | 917ms (917ms–922ms) | – | 5.06s | 302 MB | 317 | 0 |
| lazygit | golt | 731ms (700ms–786ms) | – | 4.55s | 1800 MB | 4302 | 0 |
| fyne | golt | 7.70s (7.42s–7.72s) | – | 60.62s | 2263 MB | 275 | 0 |
| ebiten | golt | 696ms (690ms–719ms) | – | 4.73s | 2082 MB | 200 | 0 |
| wireguard-go | golt | 419ms (403ms–421ms) | – | 1.39s | 270 MB | 77 | 0 |
| zap | golt | 396ms (394ms–398ms) | – | 1.27s | 256 MB | 30 | 0 |
| sentry-go | golt | 661ms (637ms–806ms) | – | 3.90s | 1241 MB | 31 | 0 |

### ci-cold, 2 cores

| Repo | Tool | Wall median (95% CI) | Noise | CPU (user+sys) | Peak RSS | Issues | Failed |
|---|---|---|---|---|---|---|---|
| text | golt | 2.46s (2.39s–2.50s) | – | 4.82s | 3116 MB | 620 | 0 |
| sys | golt | 424ms (423ms–428ms) | – | 690ms | 269 MB | 88 | 0 |
| tools | golt | 1.24s (1.21s–1.29s) | – | 2.51s | 1685 MB | 873 | 0 |
| containerd | golt | 1.72s (1.70s–1.72s) | – | 3.45s | 2503 MB | 1182 | 0 |
| prometheus | golt | 5.47s (5.20s–5.55s) | – | 9.98s | 3065 MB | 945 | 0 |
| lo | golt | 571ms (566ms–574ms) | – | 1.05s | 575 MB | 0 | 0 |
| cobra | golt | 418ms (408ms–446ms) | – | 663ms | 187 MB | 65 | 0 |
| tailscale | golt | 5.73s (5.73s–5.83s) | – | 10.95s | 3118 MB | 5636 | 0 |
| protobuf-go | golt | 1.13s (1.07s–1.17s) | – | 2.21s | 1777 MB | 2027 | 0 |
| opentelemetry-go | golt | 1.80s (1.78s–1.95s) | – | 3.64s | 2979 MB | 0 | 0 |
| golangci-lint | golt | 1.20s (1.19s–1.21s) | – | 2.39s | 1293 MB | 56 | 0 |
| ent | golt | 734ms (700ms–792ms) | – | 1.57s | 809 MB | 116 | 0 |
| go-sqlite3 | golt | 1.62s (1.61s–1.63s) | – | 3.74s | 295 MB | 317 | 0 |
| lazygit | golt | 1.23s (1.20s–1.26s) | – | 2.56s | 1790 MB | 4302 | 0 |
| fyne | golt | 6.72s (6.60s–6.73s) | – | 38.24s | 2252 MB | 275 | 0 |
| ebiten | golt | 1.27s (1.26s–1.27s) | – | 2.64s | 2072 MB | 200 | 0 |
| wireguard-go | golt | 430ms (427ms–432ms) | – | 818ms | 262 MB | 77 | 0 |
| zap | golt | 423ms (422ms–426ms) | – | 733ms | 248 MB | 30 | 0 |
| sentry-go | golt | 1.01s (1.01s–1.01s) | – | 2.11s | 1231 MB | 31 | 0 |

### dev-cold, all cores

| Repo | Tool | Wall median (95% CI) | Noise | CPU (user+sys) | Peak RSS | Issues | Failed |
|---|---|---|---|---|---|---|---|
| text | golt | 896ms (829ms–901ms) | – | 7.39s | 3231 MB | 620 | 0 |
| sys | golt | 113ms (113ms–114ms) | – | 444ms | 277 MB | 88 | 0 |
| tools | golt | 538ms (527ms–557ms) | – | 3.42s | 1694 MB | 873 | 0 |
| containerd | golt | 725ms (724ms–730ms) | – | 5.29s | 2514 MB | 1182 | 0 |
| prometheus | golt | 1.53s (1.45s–1.61s) | – | 13.40s | 3178 MB | 945 | 0 |
| lo | golt | 212ms (210ms–222ms) | – | 890ms | 583 MB | 0 | 0 |
| cobra | golt | 111ms (110ms–111ms) | – | 331ms | 194 MB | 65 | 0 |
| tailscale | golt | 2.14s (2.01s–2.15s) | – | 16.79s | 3112 MB | 5636 | 0 |
| protobuf-go | golt | 379ms (378ms–380ms) | – | 2.89s | 1787 MB | 2027 | 0 |
| opentelemetry-go | golt | 672ms (667ms–678ms) | – | 5.58s | 2912 MB | 0 | 0 |
| golangci-lint | golt | 431ms (431ms–432ms) | – | 2.75s | 1304 MB | 56 | 0 |
| ent | golt | 245ms (245ms–247ms) | – | 1.51s | 818 MB | 116 | 0 |
| go-sqlite3 | golt | 249ms (243ms–253ms) | – | 1.34s | 302 MB | 317 | 0 |
| lazygit | golt | 491ms (490ms–495ms) | – | 3.51s | 1800 MB | 4302 | 0 |
| fyne | golt | 620ms (617ms–633ms) | – | 4.45s | 2266 MB | 275 | 0 |
| ebiten | golt | 477ms (476ms–480ms) | – | 3.57s | 2081 MB | 200 | 0 |
| wireguard-go | golt | 117ms (113ms–130ms) | – | 515ms | 270 MB | 77 | 0 |
| zap | golt | 117ms (117ms–119ms) | – | 516ms | 256 MB | 30 | 0 |
| sentry-go | golt | 372ms (363ms–402ms) | – | 2.21s | 1242 MB | 31 | 0 |

### dev-cold, 2 cores

| Repo | Tool | Wall median (95% CI) | Noise | CPU (user+sys) | Peak RSS | Issues | Failed |
|---|---|---|---|---|---|---|---|
| text | golt | 2.15s (2.06s–2.19s) | – | 4.17s | 3074 MB | 620 | 0 |
| sys | golt | 169ms (167ms–170ms) | – | 318ms | 269 MB | 88 | 0 |
| tools | golt | 1.11s (1.05s–1.13s) | – | 2.03s | 1685 MB | 873 | 0 |
| containerd | golt | 1.50s (1.49s–1.65s) | – | 2.82s | 2503 MB | 1182 | 0 |
| prometheus | golt | 3.95s (3.83s–4.07s) | – | 7.69s | 3094 MB | 945 | 0 |
| lo | golt | 306ms (305ms–312ms) | – | 601ms | 575 MB | 0 | 0 |
| cobra | golt | 137ms (135ms–137ms) | – | 236ms | 187 MB | 65 | 0 |
| tailscale | golt | 4.98s (4.82s–5.07s) | – | 9.56s | 3103 MB | 5636 | 0 |
| protobuf-go | golt | 863ms (859ms–864ms) | – | 1.65s | 1777 MB | 2027 | 0 |
| opentelemetry-go | golt | 1.61s (1.60s–1.63s) | – | 3.08s | 2961 MB | 0 | 0 |
| golangci-lint | golt | 763ms (761ms–763ms) | – | 1.41s | 1294 MB | 56 | 0 |
| ent | golt | 457ms (427ms–464ms) | – | 876ms | 810 MB | 116 | 0 |
| go-sqlite3 | golt | 253ms (246ms–261ms) | – | 499ms | 295 MB | 317 | 0 |
| lazygit | golt | 1.02s (1.02s–1.03s) | – | 1.93s | 1790 MB | 4302 | 0 |
| fyne | golt | 1.33s (1.32s–1.34s) | – | 3.02s | 2256 MB | 275 | 0 |
| ebiten | golt | 1.05s (1.05s–1.05s) | – | 1.99s | 2071 MB | 200 | 0 |
| wireguard-go | golt | 159ms (159ms–160ms) | – | 302ms | 262 MB | 77 | 0 |
| zap | golt | 159ms (158ms–159ms) | – | 306ms | 248 MB | 30 | 0 |
| sentry-go | golt | 632ms (626ms–633ms) | – | 1.22s | 1232 MB | 31 | 0 |

### warm, all cores

| Repo | Tool | Wall median (95% CI) | Noise | CPU (user+sys) | Peak RSS | Issues | Failed |
|---|---|---|---|---|---|---|---|
| text | golt | 14ms (14ms–15ms) | – | 17ms | 37 MB | 620 | 0 |
| sys | golt | 15ms (15ms–18ms) | – | 18ms | 36 MB | 88 | 0 |
| tools | golt | 16ms (16ms–17ms) | – | 19ms | 38 MB | 873 | 0 |
| containerd | golt | 27ms (27ms–28ms) | – | 29ms | 43 MB | 1182 | 0 |
| prometheus | golt | 15ms (15ms–16ms) | – | 18ms | 38 MB | 945 | 0 |
| lo | golt | 13ms (13ms–15ms) | – | 16ms | 35 MB | 0 | 0 |
| cobra | golt | 14ms (13ms–14ms) | – | 16ms | 36 MB | 65 | 0 |
| tailscale | golt | 24ms (24ms–24ms) | – | 26ms | 54 MB | 5636 | 0 |
| protobuf-go | golt | 16ms (16ms–16ms) | – | 18ms | 42 MB | 2027 | 0 |
| opentelemetry-go | golt | 16ms (15ms–16ms) | – | 18ms | 35 MB | 0 | 0 |
| golangci-lint | golt | 16ms (15ms–16ms) | – | 18ms | 36 MB | 56 | 0 |
| ent | golt | 16ms (16ms–16ms) | – | 19ms | 36 MB | 116 | 0 |
| go-sqlite3 | golt | 13ms (13ms–14ms) | – | 16ms | 36 MB | 317 | 0 |
| lazygit | golt | 21ms (21ms–22ms) | – | 23ms | 52 MB | 4302 | 0 |
| fyne | golt | 17ms (16ms–17ms) | – | 20ms | 37 MB | 275 | 0 |
| ebiten | golt | 16ms (16ms–16ms) | – | 18ms | 36 MB | 200 | 0 |
| wireguard-go | golt | 13ms (13ms–14ms) | – | 16ms | 35 MB | 77 | 0 |
| zap | golt | 14ms (13ms–14ms) | – | 16ms | 35 MB | 30 | 0 |
| sentry-go | golt | 14ms (13ms–14ms) | – | 16ms | 36 MB | 31 | 0 |

### warm, 2 cores

| Repo | Tool | Wall median (95% CI) | Noise | CPU (user+sys) | Peak RSS | Issues | Failed |
|---|---|---|---|---|---|---|---|
| text | golt | 15ms (14ms–16ms) | – | 16ms | 37 MB | 620 | 0 |
| sys | golt | 16ms (15ms–17ms) | – | 17ms | 35 MB | 88 | 0 |
| tools | golt | 17ms (17ms–20ms) | – | 18ms | 37 MB | 873 | 0 |
| containerd | golt | 25ms (25ms–25ms) | – | 26ms | 42 MB | 1182 | 0 |
| prometheus | golt | 15ms (15ms–16ms) | – | 16ms | 38 MB | 945 | 0 |
| lo | golt | 14ms (14ms–14ms) | – | 14ms | 35 MB | 0 | 0 |
| cobra | golt | 13ms (13ms–14ms) | – | 14ms | 35 MB | 65 | 0 |
| tailscale | golt | 25ms (25ms–26ms) | – | 25ms | 54 MB | 5636 | 0 |
| protobuf-go | golt | 17ms (17ms–18ms) | – | 17ms | 41 MB | 2027 | 0 |
| opentelemetry-go | golt | 15ms (15ms–16ms) | – | 16ms | 35 MB | 0 | 0 |
| golangci-lint | golt | 14ms (14ms–16ms) | – | 15ms | 35 MB | 56 | 0 |
| ent | golt | 16ms (16ms–17ms) | – | 17ms | 35 MB | 116 | 0 |
| go-sqlite3 | golt | 14ms (14ms–14ms) | – | 14ms | 35 MB | 317 | 0 |
| lazygit | golt | 23ms (22ms–23ms) | – | 22ms | 51 MB | 4302 | 0 |
| fyne | golt | 16ms (15ms–17ms) | – | 16ms | 36 MB | 275 | 0 |
| ebiten | golt | 16ms (16ms–16ms) | – | 17ms | 36 MB | 200 | 0 |
| wireguard-go | golt | 13ms (13ms–14ms) | – | 14ms | 35 MB | 77 | 0 |
| zap | golt | 14ms (13ms–14ms) | – | 14ms | 35 MB | 30 | 0 |
| sentry-go | golt | 15ms (13ms–15ms) | – | 15ms | 35 MB | 31 | 0 |

### edit-append, all cores

| Repo | Tool | Wall median (95% CI) | Noise | CPU (user+sys) | Peak RSS | Issues | Failed |
|---|---|---|---|---|---|---|---|
| text | golt | 55ms (54ms–55ms) | – | 102ms | 137 MB | 620 | 0 |
| sys | golt | 36ms (32ms–38ms) | – | 53ms | 72 MB | 88 | 0 |
| tools | golt | 205ms (203ms–208ms) | – | 563ms | 109 MB | 873 | 0 |
| containerd | golt | 84ms (82ms–85ms) | – | 172ms | 128 MB | 1182 | 0 |
| prometheus | golt | 70ms (69ms–71ms) | – | 227ms | 194 MB | 945 | 0 |
| lo | golt | 69ms (69ms–71ms) | – | 248ms | 59 MB | 0 | 0 |
| cobra | golt | 60ms (60ms–62ms) | – | 154ms | 165 MB | 65 | 0 |
| tailscale | golt | 104ms (104ms–104ms) | – | 366ms | 255 MB | 5636 | 0 |
| protobuf-go | golt | 44ms (43ms–55ms) | – | 83ms | 109 MB | 2027 | 0 |
| opentelemetry-go | golt | 50ms (49ms–50ms) | – | 109ms | 111 MB | 0 | 0 |
| golangci-lint | golt | 89ms (85ms–90ms) | – | 297ms | 252 MB | 56 | 0 |
| ent | golt | 52ms (51ms–52ms) | – | 91ms | 112 MB | 116 | 0 |
| go-sqlite3 | golt | 122ms (122ms–123ms) | – | 391ms | 302 MB | 317 | 0 |
| lazygit | golt | 96ms (95ms–97ms) | – | 274ms | 288 MB | 4302 | 0 |
| fyne | golt | 54ms (54ms–55ms) | – | 113ms | 135 MB | 275 | 0 |
| ebiten | golt | 62ms (61ms–62ms) | – | 188ms | 190 MB | 200 | 0 |
| wireguard-go | golt | 33ms (31ms–33ms) | – | 57ms | 83 MB | 77 | 0 |
| zap | golt | 52ms (52ms–56ms) | – | 102ms | 137 MB | 30 | 0 |
| sentry-go | golt | 97ms (95ms–98ms) | – | 277ms | 251 MB | 31 | 0 |

### edit-append, 2 cores

| Repo | Tool | Wall median (95% CI) | Noise | CPU (user+sys) | Peak RSS | Issues | Failed |
|---|---|---|---|---|---|---|---|
| text | golt | 63ms (63ms–64ms) | – | 82ms | 131 MB | 620 | 0 |
| sys | golt | 30ms (29ms–30ms) | – | 35ms | 67 MB | 88 | 0 |
| tools | golt | 220ms (220ms–225ms) | – | 336ms | 102 MB | 873 | 0 |
| containerd | golt | 85ms (85ms–86ms) | – | 107ms | 120 MB | 1182 | 0 |
| prometheus | golt | 113ms (106ms–114ms) | – | 158ms | 186 MB | 945 | 0 |
| lo | golt | 78ms (76ms–83ms) | – | 163ms | 55 MB | 0 | 0 |
| cobra | golt | 86ms (83ms–89ms) | – | 127ms | 159 MB | 65 | 0 |
| tailscale | golt | 144ms (139ms–150ms) | – | 211ms | 247 MB | 5636 | 0 |
| protobuf-go | golt | 47ms (45ms–51ms) | – | 59ms | 102 MB | 2027 | 0 |
| opentelemetry-go | golt | 57ms (57ms–57ms) | – | 75ms | 104 MB | 0 | 0 |
| golangci-lint | golt | 124ms (122ms–125ms) | – | 198ms | 244 MB | 56 | 0 |
| ent | golt | 64ms (63ms–65ms) | – | 78ms | 105 MB | 116 | 0 |
| go-sqlite3 | golt | 160ms (160ms–162ms) | – | 270ms | 295 MB | 317 | 0 |
| lazygit | golt | 132ms (131ms–134ms) | – | 202ms | 280 MB | 4302 | 0 |
| fyne | golt | 61ms (61ms–63ms) | – | 82ms | 128 MB | 275 | 0 |
| ebiten | golt | 85ms (83ms–87ms) | – | 133ms | 182 MB | 200 | 0 |
| wireguard-go | golt | 34ms (34ms–34ms) | – | 41ms | 77 MB | 77 | 0 |
| zap | golt | 61ms (61ms–67ms) | – | 82ms | 131 MB | 30 | 0 |
| sentry-go | golt | 132ms (132ms–133ms) | – | 197ms | 243 MB | 31 | 0 |

### edit-shift, all cores

| Repo | Tool | Wall median (95% CI) | Noise | CPU (user+sys) | Peak RSS | Issues | Failed |
|---|---|---|---|---|---|---|---|
| text | golt | 55ms (53ms–55ms) | – | 104ms | 138 MB | 620 | 0 |
| sys | golt | 28ms (28ms–29ms) | – | 42ms | 72 MB | 88 | 0 |
| tools | golt | 207ms (207ms–208ms) | – | 561ms | 109 MB | 873 | 0 |
| containerd | golt | 76ms (75ms–76ms) | – | 163ms | 128 MB | 1182 | 0 |
| prometheus | golt | 72ms (71ms–76ms) | – | 231ms | 193 MB | 945 | 0 |
| lo | golt | 92ms (83ms–93ms) | – | 269ms | 59 MB | 0 | 0 |
| cobra | golt | 65ms (64ms–67ms) | – | 164ms | 165 MB | 65 | 0 |
| tailscale | golt | 104ms (103ms–104ms) | – | 366ms | 256 MB | 5636 | 0 |
| protobuf-go | golt | 41ms (40ms–41ms) | – | 77ms | 109 MB | 2027 | 0 |
| opentelemetry-go | golt | 49ms (49ms–50ms) | – | 107ms | 111 MB | 0 | 0 |
| golangci-lint | golt | 89ms (87ms–90ms) | – | 296ms | 252 MB | 56 | 0 |
| ent | golt | 51ms (51ms–52ms) | – | 90ms | 112 MB | 116 | 0 |
| go-sqlite3 | golt | 122ms (121ms–123ms) | – | 389ms | 302 MB | 317 | 0 |
| lazygit | golt | 97ms (95ms–98ms) | – | 271ms | 287 MB | 4302 | 0 |
| fyne | golt | 53ms (53ms–54ms) | – | 111ms | 136 MB | 275 | 0 |
| ebiten | golt | 62ms (61ms–62ms) | – | 190ms | 190 MB | 200 | 0 |
| wireguard-go | golt | 30ms (30ms–31ms) | – | 53ms | 83 MB | 77 | 0 |
| zap | golt | 52ms (51ms–52ms) | – | 100ms | 137 MB | 30 | 0 |
| sentry-go | golt | 99ms (98ms–99ms) | – | 282ms | 251 MB | 31 | 0 |

### edit-shift, 2 cores

| Repo | Tool | Wall median (95% CI) | Noise | CPU (user+sys) | Peak RSS | Issues | Failed |
|---|---|---|---|---|---|---|---|
| text | golt | 63ms (63ms–64ms) | – | 82ms | 131 MB | 620 | 0 |
| sys | golt | 36ms (36ms–36ms) | – | 41ms | 67 MB | 88 | 0 |
| tools | golt | 220ms (218ms–222ms) | – | 335ms | 102 MB | 873 | 0 |
| containerd | golt | 86ms (85ms–86ms) | – | 107ms | 120 MB | 1182 | 0 |
| prometheus | golt | 94ms (93ms–99ms) | – | 139ms | 185 MB | 945 | 0 |
| lo | golt | 73ms (72ms–78ms) | – | 154ms | 55 MB | 0 | 0 |
| cobra | golt | 95ms (91ms–100ms) | – | 135ms | 159 MB | 65 | 0 |
| tailscale | golt | 140ms (140ms–141ms) | – | 206ms | 247 MB | 5636 | 0 |
| protobuf-go | golt | 45ms (45ms–46ms) | – | 57ms | 102 MB | 2027 | 0 |
| opentelemetry-go | golt | 57ms (57ms–57ms) | – | 75ms | 104 MB | 0 | 0 |
| golangci-lint | golt | 123ms (122ms–123ms) | – | 195ms | 244 MB | 56 | 0 |
| ent | golt | 56ms (56ms–56ms) | – | 69ms | 105 MB | 116 | 0 |
| go-sqlite3 | golt | 159ms (156ms–161ms) | – | 269ms | 296 MB | 317 | 0 |
| lazygit | golt | 132ms (132ms–134ms) | – | 201ms | 279 MB | 4302 | 0 |
| fyne | golt | 61ms (61ms–62ms) | – | 82ms | 128 MB | 275 | 0 |
| ebiten | golt | 86ms (86ms–94ms) | – | 132ms | 182 MB | 200 | 0 |
| wireguard-go | golt | 34ms (34ms–34ms) | – | 41ms | 77 MB | 77 | 0 |
| zap | golt | 61ms (60ms–62ms) | – | 82ms | 131 MB | 30 | 0 |
| sentry-go | golt | 150ms (146ms–205ms) | – | 221ms | 243 MB | 31 | 0 |
