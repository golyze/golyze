# golt (Go prototype), 2026-12-20, third run

golt at commit `3a01167` on the `speed` group, 3 samples per scenario, on the
machine of [the golangci-lint and guff baseline](2026-12-19-darwin-arm64.md),
whose numbers are the targets below and were not measured again. Produced by
`go run ./bench measure -group speed -tools golt -samples 3`, then `bench
goals` and `bench report` on the run.

As with [the second run](2026-12-20-golt-2-darwin-arm64.md), only the
interleaved comparisons below compare builds. Two scenarios moved for both
builds alike on this day: ci-cold of the small repositories (cobra 180ms in
the second run, 389ms for the second run's build here and 382ms for this
one, interleaved), where `go list` with an empty Go build cache took 236ms
on cobra, and dev-cold of go-sqlite3 and fyne (722ms and 734ms for
go-sqlite3, interleaved). The cause was not investigated.

## Interleaved dev-cold comparison

`go run ./bench measure -group speed -tools golt,golt-base -scenario dev-cold
-procs 0 -samples 5`, with golt at `3a01167` and golt-base at `43d10cf` (the
build of the second run). Medians; ratio is golt-base / guff and golt / guff.

| Repo | golt-base wall | golt wall | golt-base CPU | golt CPU | golt-base / guff | golt / guff |
|---|---|---|---|---|---|---|
| text | 903ms | 877ms | 7.64s | 7.42s | 0.94 ✓ | 0.91 ✓ |
| sys | 167ms | 168ms | 0.50s | 0.48s | 1.73 ✗ | 1.73 ✗ |
| tools | 525ms | 490ms | 3.69s | 3.31s | 1.07 ✗ | 1.00 ✗ |
| containerd | 809ms | 753ms | 5.91s | 5.23s | 1.18 ✗ | 1.10 ✗ |
| prometheus | 1.69s | 1.58s | 14.66s | 13.27s | 1.06 ✗ | 0.99 ✓ |
| lo | 224ms | 217ms | 0.98s | 0.89s | 0.89 ✓ | 0.86 ✓ |
| cobra | 113ms | 112ms | 0.36s | 0.32s | 0.93 ✓ | 0.92 ✓ |
| tailscale | 2.28s | 2.07s | 19.31s | 17.04s | 0.97 ✓ | 0.88 ✓ |
| protobuf-go | 454ms | 419ms | 3.34s | 2.92s | 1.02 ✗ | 0.94 ✓ |
| opentelemetry-go | 790ms | 702ms | 6.40s | 5.43s | 1.22 ✗ | 1.08 ✗ |
| golangci-lint | 455ms | 440ms | 2.87s | 2.75s | 0.84 ✓ | 0.82 ✓ |
| ent | 271ms | 252ms | 1.57s | 1.48s | 0.96 ✓ | 0.89 ✓ |
| go-sqlite3 | 866ms | 767ms | 3.65s | 3.66s | 5.48 ✗ | 4.85 ✗ |
| lazygit | 574ms | 513ms | 4.17s | 3.50s | 1.12 ✗ | 1.00 ✗ |
| fyne | 6.05s | 5.97s | 31.06s | 30.65s | 9.41 ✗ | 9.28 ✗ |
| ebiten | 534ms | 497ms | 3.97s | 3.61s | 0.96 ✓ | 0.90 ✓ |
| wireguard-go | 119ms | 119ms | 0.52s | 0.49s | 0.90 ✓ | 0.90 ✓ |
| zap | 125ms | 118ms | 0.55s | 0.51s | 0.77 ✓ | 0.73 ✓ |
| sentry-go | 384ms | 380ms | 2.25s | 2.11s | 0.92 ✓ | 0.91 ✓ |
| **pass, geomean** | | | | | 10/19, 1.24 | 12/19, 1.18 |

Geomean golt / golt-base: wall 0.946, CPU 0.919.

## The checks on staticcheck's IR, off

The same command with golt-base at this commit and golt the same build with
the 55 default staticcheck checks that use the IR turned off in the
configuration (`staticcheck/<check>: off`), so that buildir does not run:
the bound on what replacing the IR could give. Medians.

| Repo | full wall | IR-off wall | full CPU | IR-off CPU |
|---|---|---|---|---|
| text | 848ms | 683ms | 7.32s | 5.74s |
| sys | 162ms | 162ms | 0.47s | 0.43s |
| tools | 494ms | 402ms | 3.26s | 2.39s |
| containerd | 753ms | 685ms | 5.19s | 4.36s |
| prometheus | 1.83s | 2.05s | 13.39s | 11.53s |
| lo | 226ms | 182ms | 0.91s | 0.74s |
| cobra | 110ms | 99ms | 0.32s | 0.29s |
| tailscale | 2.04s | 1.87s | 16.74s | 12.97s |
| protobuf-go | 437ms | 341ms | 2.87s | 2.17s |
| opentelemetry-go | 691ms | 584ms | 5.34s | 4.10s |
| golangci-lint | 429ms | 408ms | 2.75s | 2.53s |
| ent | 224ms | 203ms | 1.40s | 1.19s |
| go-sqlite3 | 778ms | 757ms | 3.55s | 3.49s |
| lazygit | 512ms | 436ms | 3.46s | 2.76s |
| fyne | 5.98s | 5.95s | 30.91s | 30.20s |
| ebiten | 497ms | 425ms | 3.59s | 2.85s |
| wireguard-go | 116ms | 111ms | 0.49s | 0.45s |
| zap | 120ms | 112ms | 0.51s | 0.45s |
| sentry-go | 375ms | 366ms | 2.12s | 1.92s |

Geomean IR-off / full: wall 0.907, CPU 0.849.

## Goals

Each cell: golt median / target (ratio, ✓ when ≤ 1).

| Repo | CI cold (≥10x golangci-lint) | Dev cold (≤ guff) | No change (≤0.1s) | Edit, append (≤0.3s) | Edit, shift (≤0.3s) |
|---|---|---|---|---|---|
| text | 1.13s / 656ms (1.73 ✗) | 895ms / 961ms (0.93 ✓) | 14ms / 100ms (0.14 ✓) | 55ms / 300ms (0.18 ✓) | 54ms / 300ms (0.18 ✓) |
| sys | 439ms / 258ms (1.70 ✗) | 166ms / 97ms (1.71 ✗) | 15ms / 100ms (0.15 ✓) | 28ms / 300ms (0.09 ✓) | 28ms / 300ms (0.09 ✓) |
| tools | 704ms / 735ms (0.96 ✓) | 492ms / 490ms (1.00 ✗) | 16ms / 100ms (0.16 ✓) | 206ms / 300ms (0.69 ✓) | 205ms / 300ms (0.68 ✓) |
| containerd | 967ms / 1.23s (0.78 ✓) | 771ms / 684ms (1.13 ✗) | 24ms / 100ms (0.24 ✓) | 75ms / 300ms (0.25 ✓) | 75ms / 300ms (0.25 ✓) |
| prometheus | 2.66s / 5.22s (0.51 ✓) | 1.59s / 1.60s (1.00 ✓) | 16ms / 100ms (0.16 ✓) | 67ms / 300ms (0.22 ✓) | 67ms / 300ms (0.22 ✓) |
| lo | 502ms / 531ms (0.95 ✓) | 214ms / 252ms (0.85 ✓) | 13ms / 100ms (0.13 ✓) | 70ms / 300ms (0.23 ✓) | 69ms / 300ms (0.23 ✓) |
| cobra | 382ms / 246ms (1.55 ✗) | 111ms / 122ms (0.91 ✓) | 13ms / 100ms (0.13 ✓) | 59ms / 300ms (0.20 ✓) | 60ms / 300ms (0.20 ✓) |
| tailscale | 2.74s / 7.57s (0.36 ✓) | 2.01s / 2.34s (0.86 ✓) | 24ms / 100ms (0.24 ✓) | 100ms / 300ms (0.33 ✓) | 100ms / 300ms (0.33 ✓) |
| protobuf-go | 643ms / 586ms (1.10 ✗) | 406ms / 446ms (0.91 ✓) | 17ms / 100ms (0.17 ✓) | 42ms / 300ms (0.14 ✓) | 43ms / 300ms (0.14 ✓) |
| opentelemetry-go | 953ms / 1.22s (0.78 ✓) | 770ms / 650ms (1.18 ✗) | 15ms / 100ms (0.15 ✓) | 48ms / 300ms (0.16 ✓) | 49ms / 300ms (0.16 ✓) |
| golangci-lint | 760ms / 1.25s (0.61 ✓) | 440ms / 540ms (0.82 ✓) | 15ms / 100ms (0.15 ✓) | 85ms / 300ms (0.28 ✓) | 89ms / 300ms (0.30 ✓) |
| ent | 536ms / 695ms (0.77 ✓) | 238ms / 282ms (0.84 ✓) | 14ms / 100ms (0.14 ✓) | 55ms / 300ms (0.18 ✓) | 51ms / 300ms (0.17 ✓) |
| go-sqlite3 | 990ms / 1.09s (0.91 ✓) | 794ms / 158ms (5.04 ✗) | 14ms / 100ms (0.14 ✓) | 135ms / 300ms (0.45 ✓) | 131ms / 300ms (0.44 ✓) |
| lazygit | 724ms / 932ms (0.78 ✓) | 500ms / 511ms (0.98 ✓) | 23ms / 100ms (0.23 ✓) | 97ms / 300ms (0.32 ✓) | 97ms / 300ms (0.32 ✓) |
| fyne | 7.31s / 1.71s (4.28 ✗) | 5.73s / 643ms (8.92 ✗) | 15ms / 100ms (0.15 ✓) | 53ms / 300ms (0.18 ✓) | 53ms / 300ms (0.18 ✓) |
| ebiten | 695ms / 788ms (0.88 ✓) | 476ms / 555ms (0.86 ✓) | 15ms / 100ms (0.15 ✓) | 60ms / 300ms (0.20 ✓) | 60ms / 300ms (0.20 ✓) |
| wireguard-go | 395ms / 365ms (1.08 ✗) | 115ms / 132ms (0.87 ✓) | 14ms / 100ms (0.14 ✓) | 30ms / 300ms (0.10 ✓) | 30ms / 300ms (0.10 ✓) |
| zap | 393ms / 415ms (0.95 ✓) | 118ms / 162ms (0.72 ✓) | 13ms / 100ms (0.13 ✓) | 51ms / 300ms (0.17 ✓) | 51ms / 300ms (0.17 ✓) |
| sentry-go | 660ms / 999ms (0.66 ✓) | 365ms / 418ms (0.87 ✓) | 14ms / 100ms (0.14 ✓) | 96ms / 300ms (0.32 ✓) | 95ms / 300ms (0.32 ✓) |
| **pass, geomean ratio** | 13/19, 0.96 | 13/19, 1.17 | 19/19, 0.16 | 19/19, 0.22 | 19/19, 0.22 |

## Measurements

### ci-cold, all cores

| Repo | Tool | Wall median (95% CI) | Noise | CPU (user+sys) | Peak RSS | Issues | Failed |
|---|---|---|---|---|---|---|---|
| text | golt | 1.13s (1.10s–1.17s) | – | 8.33s | 3278 MB | 620 | 0 |
| sys | golt | 439ms (438ms–458ms) | – | 1.09s | 367 MB | 88 | 0 |
| tools | golt | 704ms (687ms–741ms) | – | 4.36s | 1692 MB | 873 | 0 |
| containerd | golt | 967ms (962ms–982ms) | – | 6.72s | 2524 MB | 1182 | 0 |
| prometheus | golt | 2.66s (2.62s–4.27s) | – | 18.05s | 3152 MB | 945 | 0 |
| lo | golt | 502ms (494ms–507ms) | – | 1.68s | 581 MB | 0 | 0 |
| cobra | golt | 382ms (379ms–384ms) | – | 890ms | 193 MB | 65 | 0 |
| tailscale | golt | 2.74s (2.72s–2.97s) | – | 20.72s | 3194 MB | 5636 | 0 |
| protobuf-go | golt | 643ms (634ms–645ms) | – | 3.62s | 1792 MB | 2027 | 0 |
| opentelemetry-go | golt | 953ms (944ms–995ms) | – | 6.30s | 2872 MB | 0 | 0 |
| golangci-lint | golt | 760ms (748ms–867ms) | – | 4.61s | 1297 MB | 56 | 0 |
| ent | golt | 536ms (522ms–542ms) | – | 2.60s | 816 MB | 116 | 0 |
| go-sqlite3 | golt | 990ms (941ms–1.01s) | – | 5.07s | 301 MB | 317 | 0 |
| lazygit | golt | 724ms (705ms–740ms) | – | 4.50s | 1798 MB | 4302 | 0 |
| fyne | golt | 7.31s (7.21s–7.31s) | – | 59.38s | 2279 MB | 275 | 0 |
| ebiten | golt | 695ms (692ms–703ms) | – | 4.67s | 2092 MB | 200 | 0 |
| wireguard-go | golt | 395ms (389ms–422ms) | – | 1.35s | 271 MB | 77 | 0 |
| zap | golt | 393ms (392ms–395ms) | – | 1.23s | 255 MB | 30 | 0 |
| sentry-go | golt | 660ms (647ms–807ms) | – | 3.88s | 1237 MB | 31 | 0 |

### ci-cold, 2 cores

| Repo | Tool | Wall median (95% CI) | Noise | CPU (user+sys) | Peak RSS | Issues | Failed |
|---|---|---|---|---|---|---|---|
| text | golt | 2.29s (2.28s–2.31s) | – | 4.56s | 3106 MB | 620 | 0 |
| sys | golt | 464ms (462ms–473ms) | – | 766ms | 360 MB | 88 | 0 |
| tools | golt | 1.19s (1.18s–1.22s) | – | 2.45s | 1683 MB | 873 | 0 |
| containerd | golt | 1.77s (1.77s–1.86s) | – | 3.54s | 2514 MB | 1182 | 0 |
| prometheus | golt | 5.33s (5.30s–5.38s) | – | 9.72s | 3074 MB | 945 | 0 |
| lo | golt | 573ms (571ms–577ms) | – | 1.04s | 573 MB | 0 | 0 |
| cobra | golt | 403ms (402ms–407ms) | – | 640ms | 186 MB | 65 | 0 |
| tailscale | golt | 5.91s (5.79s–6.04s) | – | 11.28s | 3118 MB | 5636 | 0 |
| protobuf-go | golt | 1.06s (1.06s–1.07s) | – | 2.09s | 1782 MB | 2027 | 0 |
| opentelemetry-go | golt | 2.00s (1.98s–2.02s) | – | 3.95s | 2910 MB | 0 | 0 |
| golangci-lint | golt | 1.23s (1.21s–1.24s) | – | 2.50s | 1291 MB | 56 | 0 |
| ent | golt | 696ms (691ms–705ms) | – | 1.46s | 808 MB | 116 | 0 |
| go-sqlite3 | golt | 1.70s (1.67s–1.70s) | – | 3.86s | 295 MB | 317 | 0 |
| lazygit | golt | 1.20s (1.19s–1.21s) | – | 2.48s | 1788 MB | 4302 | 0 |
| fyne | golt | 6.63s (6.59s–6.82s) | – | 37.12s | 2252 MB | 275 | 0 |
| ebiten | golt | 1.26s (1.26s–1.27s) | – | 2.61s | 2083 MB | 200 | 0 |
| wireguard-go | golt | 427ms (425ms–427ms) | – | 811ms | 263 MB | 77 | 0 |
| zap | golt | 426ms (424ms–427ms) | – | 736ms | 247 MB | 30 | 0 |
| sentry-go | golt | 1.01s (1.01s–1.01s) | – | 2.11s | 1230 MB | 31 | 0 |

### dev-cold, all cores

| Repo | Tool | Wall median (95% CI) | Noise | CPU (user+sys) | Peak RSS | Issues | Failed |
|---|---|---|---|---|---|---|---|
| text | golt | 895ms (892ms–898ms) | – | 7.57s | 3262 MB | 620 | 0 |
| sys | golt | 166ms (164ms–166ms) | – | 476ms | 367 MB | 88 | 0 |
| tools | golt | 492ms (490ms–492ms) | – | 3.33s | 1691 MB | 873 | 0 |
| containerd | golt | 771ms (768ms–796ms) | – | 5.28s | 2524 MB | 1182 | 0 |
| prometheus | golt | 1.59s (1.57s–1.61s) | – | 13.34s | 3127 MB | 945 | 0 |
| lo | golt | 214ms (213ms–216ms) | – | 883ms | 582 MB | 0 | 0 |
| cobra | golt | 111ms (110ms–112ms) | – | 321ms | 193 MB | 65 | 0 |
| tailscale | golt | 2.01s (1.97s–2.01s) | – | 16.27s | 3096 MB | 5636 | 0 |
| protobuf-go | golt | 406ms (391ms–437ms) | – | 2.82s | 1791 MB | 2027 | 0 |
| opentelemetry-go | golt | 770ms (764ms–776ms) | – | 5.45s | 2815 MB | 0 | 0 |
| golangci-lint | golt | 440ms (440ms–468ms) | – | 2.72s | 1297 MB | 56 | 0 |
| ent | golt | 238ms (234ms–240ms) | – | 1.39s | 817 MB | 116 | 0 |
| go-sqlite3 | golt | 794ms (733ms–823ms) | – | 3.57s | 301 MB | 317 | 0 |
| lazygit | golt | 500ms (497ms–517ms) | – | 3.45s | 1797 MB | 4302 | 0 |
| fyne | golt | 5.73s (5.65s–5.78s) | – | 29.67s | 2268 MB | 275 | 0 |
| ebiten | golt | 476ms (474ms–481ms) | – | 3.52s | 2092 MB | 200 | 0 |
| wireguard-go | golt | 115ms (114ms–117ms) | – | 493ms | 271 MB | 77 | 0 |
| zap | golt | 118ms (117ms–118ms) | – | 505ms | 255 MB | 30 | 0 |
| sentry-go | golt | 365ms (359ms–369ms) | – | 2.07s | 1237 MB | 31 | 0 |

### dev-cold, 2 cores

| Repo | Tool | Wall median (95% CI) | Noise | CPU (user+sys) | Peak RSS | Issues | Failed |
|---|---|---|---|---|---|---|---|
| text | golt | 2.07s (2.07s–2.08s) | – | 4.06s | 3057 MB | 620 | 0 |
| sys | golt | 205ms (198ms–208ms) | – | 381ms | 360 MB | 88 | 0 |
| tools | golt | 1.02s (1.02s–1.03s) | – | 1.93s | 1683 MB | 873 | 0 |
| containerd | golt | 1.56s (1.55s–1.57s) | – | 2.87s | 2513 MB | 1182 | 0 |
| prometheus | golt | 3.77s (3.71s–3.81s) | – | 7.37s | 3065 MB | 945 | 0 |
| lo | golt | 308ms (306ms–309ms) | – | 603ms | 573 MB | 0 | 0 |
| cobra | golt | 137ms (135ms–137ms) | – | 235ms | 187 MB | 65 | 0 |
| tailscale | golt | 4.76s (4.72s–4.83s) | – | 9.15s | 3085 MB | 5636 | 0 |
| protobuf-go | golt | 947ms (944ms–948ms) | – | 1.80s | 1783 MB | 2027 | 0 |
| opentelemetry-go | golt | 1.65s (1.59s–1.69s) | – | 3.13s | 2912 MB | 0 | 0 |
| golangci-lint | golt | 768ms (764ms–783ms) | – | 1.45s | 1290 MB | 56 | 0 |
| ent | golt | 435ms (432ms–437ms) | – | 836ms | 807 MB | 116 | 0 |
| go-sqlite3 | golt | 1.41s (1.41s–1.42s) | – | 2.67s | 295 MB | 317 | 0 |
| lazygit | golt | 1.04s (1.04s–1.07s) | – | 1.95s | 1788 MB | 4302 | 0 |
| fyne | golt | 6.20s (6.18s–6.25s) | – | 27.33s | 2253 MB | 275 | 0 |
| ebiten | golt | 1.05s (1.05s–1.05s) | – | 2.00s | 2083 MB | 200 | 0 |
| wireguard-go | golt | 160ms (159ms–160ms) | – | 304ms | 263 MB | 77 | 0 |
| zap | golt | 158ms (158ms–158ms) | – | 305ms | 247 MB | 30 | 0 |
| sentry-go | golt | 627ms (627ms–629ms) | – | 1.21s | 1229 MB | 31 | 0 |

### warm, all cores

| Repo | Tool | Wall median (95% CI) | Noise | CPU (user+sys) | Peak RSS | Issues | Failed |
|---|---|---|---|---|---|---|---|
| text | golt | 14ms (14ms–15ms) | – | 17ms | 37 MB | 620 | 0 |
| sys | golt | 15ms (14ms–15ms) | – | 17ms | 36 MB | 88 | 0 |
| tools | golt | 16ms (16ms–17ms) | – | 19ms | 38 MB | 873 | 0 |
| containerd | golt | 24ms (24ms–26ms) | – | 27ms | 43 MB | 1182 | 0 |
| prometheus | golt | 16ms (16ms–17ms) | – | 18ms | 38 MB | 945 | 0 |
| lo | golt | 13ms (13ms–14ms) | – | 16ms | 35 MB | 0 | 0 |
| cobra | golt | 13ms (13ms–14ms) | – | 16ms | 35 MB | 65 | 0 |
| tailscale | golt | 24ms (24ms–24ms) | – | 26ms | 54 MB | 5636 | 0 |
| protobuf-go | golt | 17ms (16ms–17ms) | – | 19ms | 42 MB | 2027 | 0 |
| opentelemetry-go | golt | 15ms (15ms–16ms) | – | 18ms | 35 MB | 0 | 0 |
| golangci-lint | golt | 15ms (15ms–16ms) | – | 17ms | 36 MB | 56 | 0 |
| ent | golt | 14ms (14ms–16ms) | – | 17ms | 35 MB | 116 | 0 |
| go-sqlite3 | golt | 14ms (14ms–15ms) | – | 17ms | 36 MB | 317 | 0 |
| lazygit | golt | 23ms (22ms–23ms) | – | 24ms | 52 MB | 4302 | 0 |
| fyne | golt | 15ms (15ms–16ms) | – | 18ms | 36 MB | 275 | 0 |
| ebiten | golt | 15ms (15ms–16ms) | – | 18ms | 36 MB | 200 | 0 |
| wireguard-go | golt | 14ms (13ms–14ms) | – | 17ms | 35 MB | 77 | 0 |
| zap | golt | 13ms (13ms–14ms) | – | 16ms | 35 MB | 30 | 0 |
| sentry-go | golt | 14ms (14ms–14ms) | – | 16ms | 35 MB | 31 | 0 |

### warm, 2 cores

| Repo | Tool | Wall median (95% CI) | Noise | CPU (user+sys) | Peak RSS | Issues | Failed |
|---|---|---|---|---|---|---|---|
| text | golt | 16ms (16ms–16ms) | – | 16ms | 36 MB | 620 | 0 |
| sys | golt | 15ms (14ms–15ms) | – | 15ms | 35 MB | 88 | 0 |
| tools | golt | 17ms (16ms–17ms) | – | 17ms | 37 MB | 873 | 0 |
| containerd | golt | 25ms (24ms–25ms) | – | 25ms | 42 MB | 1182 | 0 |
| prometheus | golt | 16ms (16ms–18ms) | – | 16ms | 38 MB | 945 | 0 |
| lo | golt | 14ms (14ms–15ms) | – | 14ms | 35 MB | 0 | 0 |
| cobra | golt | 13ms (13ms–14ms) | – | 14ms | 35 MB | 65 | 0 |
| tailscale | golt | 24ms (24ms–25ms) | – | 24ms | 54 MB | 5636 | 0 |
| protobuf-go | golt | 17ms (17ms–17ms) | – | 17ms | 41 MB | 2027 | 0 |
| opentelemetry-go | golt | 15ms (15ms–16ms) | – | 16ms | 35 MB | 0 | 0 |
| golangci-lint | golt | 15ms (15ms–16ms) | – | 15ms | 35 MB | 56 | 0 |
| ent | golt | 16ms (15ms–16ms) | – | 16ms | 35 MB | 116 | 0 |
| go-sqlite3 | golt | 14ms (14ms–15ms) | – | 14ms | 35 MB | 317 | 0 |
| lazygit | golt | 25ms (24ms–28ms) | – | 24ms | 51 MB | 4302 | 0 |
| fyne | golt | 16ms (15ms–17ms) | – | 16ms | 36 MB | 275 | 0 |
| ebiten | golt | 15ms (15ms–16ms) | – | 16ms | 35 MB | 200 | 0 |
| wireguard-go | golt | 13ms (13ms–14ms) | – | 14ms | 35 MB | 77 | 0 |
| zap | golt | 13ms (13ms–15ms) | – | 14ms | 34 MB | 30 | 0 |
| sentry-go | golt | 14ms (14ms–15ms) | – | 15ms | 35 MB | 31 | 0 |

### edit-append, all cores

| Repo | Tool | Wall median (95% CI) | Noise | CPU (user+sys) | Peak RSS | Issues | Failed |
|---|---|---|---|---|---|---|---|
| text | golt | 55ms (54ms–55ms) | – | 104ms | 136 MB | 620 | 0 |
| sys | golt | 28ms (28ms–29ms) | – | 42ms | 71 MB | 88 | 0 |
| tools | golt | 206ms (206ms–209ms) | – | 568ms | 105 MB | 873 | 0 |
| containerd | golt | 75ms (75ms–78ms) | – | 163ms | 124 MB | 1182 | 0 |
| prometheus | golt | 67ms (66ms–67ms) | – | 226ms | 188 MB | 945 | 0 |
| lo | golt | 70ms (68ms–70ms) | – | 247ms | 57 MB | 0 | 0 |
| cobra | golt | 59ms (59ms–62ms) | – | 149ms | 164 MB | 65 | 0 |
| tailscale | golt | 100ms (99ms–100ms) | – | 364ms | 247 MB | 5636 | 0 |
| protobuf-go | golt | 42ms (42ms–42ms) | – | 80ms | 107 MB | 2027 | 0 |
| opentelemetry-go | golt | 48ms (48ms–51ms) | – | 108ms | 109 MB | 0 | 0 |
| golangci-lint | golt | 85ms (84ms–89ms) | – | 289ms | 248 MB | 56 | 0 |
| ent | golt | 55ms (50ms–59ms) | – | 95ms | 110 MB | 116 | 0 |
| go-sqlite3 | golt | 135ms (131ms–137ms) | – | 402ms | 301 MB | 317 | 0 |
| lazygit | golt | 97ms (95ms–98ms) | – | 275ms | 285 MB | 4302 | 0 |
| fyne | golt | 53ms (53ms–53ms) | – | 110ms | 133 MB | 275 | 0 |
| ebiten | golt | 60ms (59ms–61ms) | – | 184ms | 188 MB | 200 | 0 |
| wireguard-go | golt | 30ms (30ms–30ms) | – | 54ms | 83 MB | 77 | 0 |
| zap | golt | 51ms (50ms–51ms) | – | 100ms | 136 MB | 30 | 0 |
| sentry-go | golt | 96ms (94ms–103ms) | – | 271ms | 249 MB | 31 | 0 |

### edit-append, 2 cores

| Repo | Tool | Wall median (95% CI) | Noise | CPU (user+sys) | Peak RSS | Issues | Failed |
|---|---|---|---|---|---|---|---|
| text | golt | 64ms (63ms–65ms) | – | 83ms | 129 MB | 620 | 0 |
| sys | golt | 30ms (30ms–31ms) | – | 36ms | 67 MB | 88 | 0 |
| tools | golt | 220ms (220ms–222ms) | – | 337ms | 98 MB | 873 | 0 |
| containerd | golt | 87ms (85ms–89ms) | – | 110ms | 117 MB | 1182 | 0 |
| prometheus | golt | 92ms (91ms–94ms) | – | 138ms | 180 MB | 945 | 0 |
| lo | golt | 72ms (70ms–72ms) | – | 150ms | 53 MB | 0 | 0 |
| cobra | golt | 81ms (78ms–81ms) | – | 118ms | 158 MB | 65 | 0 |
| tailscale | golt | 136ms (136ms–137ms) | – | 202ms | 238 MB | 5636 | 0 |
| protobuf-go | golt | 49ms (48ms–49ms) | – | 62ms | 100 MB | 2027 | 0 |
| opentelemetry-go | golt | 57ms (57ms–58ms) | – | 75ms | 103 MB | 0 | 0 |
| golangci-lint | golt | 124ms (124ms–126ms) | – | 198ms | 240 MB | 56 | 0 |
| ent | golt | 57ms (57ms–58ms) | – | 70ms | 104 MB | 116 | 0 |
| go-sqlite3 | golt | 168ms (166ms–169ms) | – | 275ms | 295 MB | 317 | 0 |
| lazygit | golt | 134ms (133ms–134ms) | – | 203ms | 277 MB | 4302 | 0 |
| fyne | golt | 65ms (62ms–66ms) | – | 85ms | 126 MB | 275 | 0 |
| ebiten | golt | 85ms (84ms–85ms) | – | 130ms | 180 MB | 200 | 0 |
| wireguard-go | golt | 35ms (34ms–35ms) | – | 42ms | 77 MB | 77 | 0 |
| zap | golt | 60ms (59ms–61ms) | – | 81ms | 130 MB | 30 | 0 |
| sentry-go | golt | 131ms (131ms–133ms) | – | 196ms | 241 MB | 31 | 0 |

### edit-shift, all cores

| Repo | Tool | Wall median (95% CI) | Noise | CPU (user+sys) | Peak RSS | Issues | Failed |
|---|---|---|---|---|---|---|---|
| text | golt | 54ms (53ms–56ms) | – | 103ms | 136 MB | 620 | 0 |
| sys | golt | 28ms (28ms–28ms) | – | 42ms | 71 MB | 88 | 0 |
| tools | golt | 205ms (205ms–206ms) | – | 552ms | 105 MB | 873 | 0 |
| containerd | golt | 75ms (74ms–76ms) | – | 163ms | 124 MB | 1182 | 0 |
| prometheus | golt | 67ms (67ms–67ms) | – | 222ms | 188 MB | 945 | 0 |
| lo | golt | 69ms (69ms–71ms) | – | 246ms | 57 MB | 0 | 0 |
| cobra | golt | 60ms (60ms–62ms) | – | 149ms | 165 MB | 65 | 0 |
| tailscale | golt | 100ms (99ms–100ms) | – | 362ms | 247 MB | 5636 | 0 |
| protobuf-go | golt | 43ms (42ms–45ms) | – | 82ms | 107 MB | 2027 | 0 |
| opentelemetry-go | golt | 49ms (48ms–49ms) | – | 107ms | 109 MB | 0 | 0 |
| golangci-lint | golt | 89ms (84ms–90ms) | – | 290ms | 248 MB | 56 | 0 |
| ent | golt | 51ms (50ms–52ms) | – | 89ms | 111 MB | 116 | 0 |
| go-sqlite3 | golt | 131ms (130ms–134ms) | – | 392ms | 301 MB | 317 | 0 |
| lazygit | golt | 97ms (96ms–99ms) | – | 275ms | 285 MB | 4302 | 0 |
| fyne | golt | 53ms (53ms–54ms) | – | 110ms | 133 MB | 275 | 0 |
| ebiten | golt | 60ms (60ms–61ms) | – | 184ms | 188 MB | 200 | 0 |
| wireguard-go | golt | 30ms (30ms–31ms) | – | 54ms | 83 MB | 77 | 0 |
| zap | golt | 51ms (50ms–51ms) | – | 99ms | 136 MB | 30 | 0 |
| sentry-go | golt | 95ms (95ms–97ms) | – | 272ms | 249 MB | 31 | 0 |

### edit-shift, 2 cores

| Repo | Tool | Wall median (95% CI) | Noise | CPU (user+sys) | Peak RSS | Issues | Failed |
|---|---|---|---|---|---|---|---|
| text | golt | 64ms (63ms–64ms) | – | 83ms | 129 MB | 620 | 0 |
| sys | golt | 30ms (30ms–31ms) | – | 36ms | 67 MB | 88 | 0 |
| tools | golt | 223ms (222ms–224ms) | – | 341ms | 98 MB | 873 | 0 |
| containerd | golt | 85ms (85ms–86ms) | – | 106ms | 117 MB | 1182 | 0 |
| prometheus | golt | 91ms (91ms–91ms) | – | 135ms | 180 MB | 945 | 0 |
| lo | golt | 71ms (71ms–72ms) | – | 150ms | 53 MB | 0 | 0 |
| cobra | golt | 80ms (79ms–81ms) | – | 117ms | 158 MB | 65 | 0 |
| tailscale | golt | 136ms (136ms–136ms) | – | 201ms | 239 MB | 5636 | 0 |
| protobuf-go | golt | 50ms (48ms–50ms) | – | 63ms | 100 MB | 2027 | 0 |
| opentelemetry-go | golt | 59ms (58ms–59ms) | – | 76ms | 103 MB | 0 | 0 |
| golangci-lint | golt | 128ms (124ms–139ms) | – | 203ms | 240 MB | 56 | 0 |
| ent | golt | 57ms (57ms–57ms) | – | 70ms | 104 MB | 116 | 0 |
| go-sqlite3 | golt | 166ms (166ms–167ms) | – | 273ms | 295 MB | 317 | 0 |
| lazygit | golt | 134ms (133ms–135ms) | – | 204ms | 277 MB | 4302 | 0 |
| fyne | golt | 62ms (60ms–62ms) | – | 81ms | 126 MB | 275 | 0 |
| ebiten | golt | 85ms (84ms–87ms) | – | 129ms | 180 MB | 200 | 0 |
| wireguard-go | golt | 35ms (35ms–35ms) | – | 42ms | 77 MB | 77 | 0 |
| zap | golt | 61ms (60ms–61ms) | – | 81ms | 130 MB | 30 | 0 |
| sentry-go | golt | 132ms (132ms–147ms) | – | 196ms | 241 MB | 31 | 0 |
