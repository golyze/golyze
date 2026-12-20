# golt (Go prototype), 2026-12-20, second run

golt at commit `cdac4ed` on the `speed` group, 3 samples per scenario, on the
machine of [the golangci-lint and guff baseline](2026-12-19-darwin-arm64.md),
whose numbers are the targets below and were not measured again. Produced by
`go run ./bench measure -group speed -tools golt -samples 3`, then `bench
goals` and `bench report` on the run.

This run is not comparable with [the first run of the day](2026-12-20-golt-darwin-arm64.md):
the machine was slower (the no-change scenario took 7% more CPU time with
no change to its path). The comparison that holds is the interleaved one
below.

## Interleaved dev-cold comparison

`go run ./bench measure -group speed -tools golt,golt-base -scenario dev-cold
-procs 0 -samples 3`, with golt at `cdac4ed` and golt-base at `c5d4b0b` (the
build of the first run). Medians; ratio is golt-base / guff and golt / guff.

| Repo | golt-base wall | golt wall | golt-base CPU | golt CPU | golt-base / guff | golt / guff |
|---|---|---|---|---|---|---|
| text | 995ms | 860ms | 8.31s | 7.55s | 1.04 ✗ | 0.90 ✓ |
| sys | 187ms | 180ms | 0.57s | 0.51s | 1.93 ✗ | 1.86 ✗ |
| tools | 727ms | 607ms | 4.35s | 3.85s | 1.48 ✗ | 1.24 ✗ |
| containerd | 1.01s | 909ms | 6.81s | 6.11s | 1.48 ✗ | 1.33 ✗ |
| prometheus | 2.10s | 1.74s | 17.69s | 14.79s | 1.31 ✗ | 1.09 ✗ |
| lo | 238ms | 227ms | 1.13s | 0.95s | 0.94 ✓ | 0.90 ✓ |
| cobra | 112ms | 110ms | 0.40s | 0.35s | 0.92 ✓ | 0.90 ✓ |
| tailscale | 2.68s | 2.38s | 22.72s | 19.45s | 1.15 ✗ | 1.02 ✗ |
| protobuf-go | 567ms | 475ms | 3.99s | 3.34s | 1.27 ✗ | 1.07 ✗ |
| opentelemetry-go | 998ms | 844ms | 8.21s | 6.53s | 1.54 ✗ | 1.30 ✗ |
| golangci-lint | 474ms | 448ms | 3.03s | 2.86s | 0.88 ✓ | 0.83 ✓ |
| ent | 266ms | 239ms | 1.72s | 1.50s | 0.94 ✓ | 0.85 ✓ |
| go-sqlite3 | 208ms | 202ms | 1.09s | 1.00s | 1.31 ✗ | 1.28 ✗ |
| lazygit | 675ms | 573ms | 5.22s | 4.13s | 1.32 ✗ | 1.12 ✗ |
| fyne | 1.01s | 945ms | 7.32s | 6.48s | 1.57 ✗ | 1.47 ✗ |
| ebiten | 612ms | 538ms | 4.84s | 4.01s | 1.10 ✗ | 0.97 ✓ |
| wireguard-go | 115ms | 108ms | 0.55s | 0.49s | 0.87 ✓ | 0.82 ✓ |
| zap | 123ms | 119ms | 0.59s | 0.52s | 0.76 ✓ | 0.73 ✓ |
| sentry-go | 469ms | 420ms | 2.61s | 2.30s | 1.12 ✗ | 1.00 ✗ |
| **pass, geomean** | | | | | 6/19, 1.17 | 8/19, 1.06 |

## Goals

Each cell: golt median / target (ratio, ✓ when ≤ 1).

| Repo | CI cold (≥10x golangci-lint) | Dev cold (≤ guff) | No change (≤0.1s) | Edit, append (≤0.3s) | Edit, shift (≤0.3s) |
|---|---|---|---|---|---|
| text | 1.28s / 656ms (1.95 ✗) | 1.10s / 961ms (1.15 ✗) | 16ms / 100ms (0.16 ✓) | 62ms / 300ms (0.21 ✓) | 63ms / 300ms (0.21 ✓) |
| sys | 263ms / 258ms (1.02 ✗) | 167ms / 97ms (1.72 ✗) | 15ms / 100ms (0.15 ✓) | 39ms / 300ms (0.13 ✓) | 29ms / 300ms (0.10 ✓) |
| tools | 710ms / 735ms (0.97 ✓) | 520ms / 490ms (1.06 ✗) | 16ms / 100ms (0.16 ✓) | 201ms / 300ms (0.67 ✓) | 202ms / 300ms (0.67 ✓) |
| containerd | 1.00s / 1.23s (0.81 ✓) | 870ms / 684ms (1.27 ✗) | 26ms / 100ms (0.26 ✓) | 142ms / 300ms (0.47 ✓) | 108ms / 300ms (0.36 ✓) |
| prometheus | 3.80s / 5.22s (0.73 ✓) | 1.90s / 1.60s (1.19 ✗) | 17ms / 100ms (0.17 ✓) | 110ms / 300ms (0.37 ✓) | 71ms / 300ms (0.24 ✓) |
| lo | 335ms / 531ms (0.63 ✓) | 222ms / 252ms (0.88 ✓) | 13ms / 100ms (0.13 ✓) | 63ms / 300ms (0.21 ✓) | 64ms / 300ms (0.21 ✓) |
| cobra | 180ms / 246ms (0.73 ✓) | 97ms / 122ms (0.79 ✓) | 14ms / 100ms (0.14 ✓) | 61ms / 300ms (0.20 ✓) | 60ms / 300ms (0.20 ✓) |
| tailscale | 3.95s / 7.57s (0.52 ✓) | 2.89s / 2.34s (1.23 ✗) | 27ms / 100ms (0.27 ✓) | 116ms / 300ms (0.39 ✓) | 136ms / 300ms (0.45 ✓) |
| protobuf-go | 641ms / 586ms (1.09 ✗) | 442ms / 446ms (0.99 ✓) | 16ms / 100ms (0.16 ✓) | 40ms / 300ms (0.13 ✓) | 47ms / 300ms (0.16 ✓) |
| opentelemetry-go | 1.77s / 1.22s (1.44 ✗) | 814ms / 650ms (1.25 ✗) | 15ms / 100ms (0.15 ✓) | 54ms / 300ms (0.18 ✓) | 55ms / 300ms (0.18 ✓) |
| golangci-lint | 772ms / 1.25s (0.62 ✓) | 447ms / 540ms (0.83 ✓) | 17ms / 100ms (0.17 ✓) | 93ms / 300ms (0.31 ✓) | 83ms / 300ms (0.28 ✓) |
| ent | 424ms / 695ms (0.61 ✓) | 237ms / 282ms (0.84 ✓) | 16ms / 100ms (0.16 ✓) | 56ms / 300ms (0.19 ✓) | 51ms / 300ms (0.17 ✓) |
| go-sqlite3 | 628ms / 1.09s (0.58 ✓) | 198ms / 158ms (1.25 ✗) | 13ms / 100ms (0.13 ✓) | 120ms / 300ms (0.40 ✓) | 118ms / 300ms (0.39 ✓) |
| lazygit | 688ms / 932ms (0.74 ✓) | 752ms / 511ms (1.47 ✗) | 23ms / 100ms (0.23 ✓) | 105ms / 300ms (0.35 ✓) | 112ms / 300ms (0.37 ✓) |
| fyne | 7.40s / 1.71s (4.33 ✗) | 994ms / 643ms (1.55 ✗) | 18ms / 100ms (0.18 ✓) | 54ms / 300ms (0.18 ✓) | 54ms / 300ms (0.18 ✓) |
| ebiten | 697ms / 788ms (0.88 ✓) | 590ms / 555ms (1.06 ✗) | 17ms / 100ms (0.17 ✓) | 66ms / 300ms (0.22 ✓) | 65ms / 300ms (0.22 ✓) |
| wireguard-go | 310ms / 365ms (0.85 ✓) | 106ms / 132ms (0.80 ✓) | 14ms / 100ms (0.14 ✓) | 31ms / 300ms (0.10 ✓) | 32ms / 300ms (0.11 ✓) |
| zap | 201ms / 415ms (0.49 ✓) | 116ms / 162ms (0.71 ✓) | 18ms / 100ms (0.18 ✓) | 110ms / 300ms (0.37 ✓) | 107ms / 300ms (0.36 ✓) |
| sentry-go | 998ms / 999ms (1.00 ✓) | 413ms / 418ms (0.99 ✓) | 15ms / 100ms (0.15 ✓) | 110ms / 300ms (0.37 ✓) | 99ms / 300ms (0.33 ✓) |
| **pass, geomean ratio** | 14/19, 0.89 | 8/19, 1.08 | 19/19, 0.17 | 19/19, 0.26 | 19/19, 0.24 |

## Measurements


### ci-cold, all cores

| Repo | Tool | Wall median (95% CI) | Noise | CPU (user+sys) | Peak RSS | Issues | Failed |
|---|---|---|---|---|---|---|---|
| text | golt | 1.28s (1.26s–1.35s) | – | 8.56s | 3293 MB | 620 | 0 |
| sys | golt | 263ms (248ms–263ms) | – | 932ms | 383 MB | 88 | 0 |
| tools | golt | 710ms (702ms–810ms) | – | 4.44s | 2114 MB | 873 | 0 |
| containerd | golt | 1.00s (993ms–1.01s) | – | 7.01s | 2922 MB | 1182 | 0 |
| prometheus | golt | 3.80s (3.08s–4.60s) | – | 19.58s | 3166 MB | 945 | 0 |
| lo | golt | 335ms (311ms–384ms) | – | 1.57s | 640 MB | 0 | 0 |
| cobra | golt | 180ms (179ms–181ms) | – | 716ms | 220 MB | 65 | 0 |
| tailscale | golt | 3.95s (3.63s–4.32s) | – | 23.64s | 3237 MB | 5636 | 0 |
| protobuf-go | golt | 641ms (622ms–681ms) | – | 3.90s | 2228 MB | 2027 | 0 |
| opentelemetry-go | golt | 1.77s (1.76s–2.04s) | – | 7.05s | 2967 MB | 0 | 0 |
| golangci-lint | golt | 772ms (739ms–894ms) | – | 4.30s | 1438 MB | 56 | 0 |
| ent | golt | 424ms (423ms–486ms) | – | 2.58s | 935 MB | 116 | 0 |
| go-sqlite3 | golt | 628ms (618ms–628ms) | – | 2.94s | 327 MB | 317 | 0 |
| lazygit | golt | 688ms (681ms–696ms) | – | 4.78s | 2483 MB | 4302 | 0 |
| fyne | golt | 7.40s (7.16s–7.75s) | – | 46.84s | 2611 MB | 275 | 0 |
| ebiten | golt | 697ms (691ms–720ms) | – | 4.79s | 2480 MB | 200 | 0 |
| wireguard-go | golt | 310ms (273ms–426ms) | – | 1.20s | 306 MB | 77 | 0 |
| zap | golt | 201ms (200ms–203ms) | – | 1.07s | 295 MB | 30 | 0 |
| sentry-go | golt | 998ms (964ms–1.17s) | – | 4.06s | 1367 MB | 31 | 0 |

### ci-cold, 2 cores

| Repo | Tool | Wall median (95% CI) | Noise | CPU (user+sys) | Peak RSS | Issues | Failed |
|---|---|---|---|---|---|---|---|
| text | golt | 2.75s (2.67s–2.77s) | – | 5.10s | 3091 MB | 620 | 0 |
| sys | golt | 313ms (297ms–329ms) | – | 615ms | 376 MB | 88 | 0 |
| tools | golt | 1.41s (1.24s–1.44s) | – | 2.64s | 2106 MB | 873 | 0 |
| containerd | golt | 2.06s (1.97s–2.10s) | – | 3.88s | 2986 MB | 1182 | 0 |
| prometheus | golt | 5.94s (5.93s–6.06s) | – | 10.49s | 3096 MB | 945 | 0 |
| lo | golt | 478ms (468ms–488ms) | – | 955ms | 632 MB | 0 | 0 |
| cobra | golt | 221ms (217ms–222ms) | – | 445ms | 213 MB | 65 | 0 |
| tailscale | golt | 9.11s (8.76s–9.15s) | – | 16.37s | 3209 MB | 5636 | 0 |
| protobuf-go | golt | 1.30s (1.29s–1.30s) | – | 2.48s | 2218 MB | 2027 | 0 |
| opentelemetry-go | golt | 2.61s (2.20s–3.09s) | – | 4.95s | 2978 MB | 0 | 0 |
| golangci-lint | golt | 1.28s (1.25s–1.31s) | – | 2.34s | 1430 MB | 56 | 0 |
| ent | golt | 736ms (705ms–747ms) | – | 1.44s | 925 MB | 116 | 0 |
| go-sqlite3 | golt | 840ms (831ms–844ms) | – | 2.03s | 321 MB | 317 | 0 |
| lazygit | golt | 1.33s (1.33s–1.34s) | – | 2.50s | 2473 MB | 4302 | 0 |
| fyne | golt | 6.95s (6.69s–7.02s) | – | 30.50s | 2597 MB | 275 | 0 |
| ebiten | golt | 1.36s (1.35s–1.39s) | – | 2.59s | 2472 MB | 200 | 0 |
| wireguard-go | golt | 365ms (341ms–415ms) | – | 659ms | 298 MB | 77 | 0 |
| zap | golt | 274ms (273ms–276ms) | – | 558ms | 286 MB | 30 | 0 |
| sentry-go | golt | 1.27s (1.14s–1.48s) | – | 2.37s | 1360 MB | 31 | 0 |

### dev-cold, all cores

| Repo | Tool | Wall median (95% CI) | Noise | CPU (user+sys) | Peak RSS | Issues | Failed |
|---|---|---|---|---|---|---|---|
| text | golt | 1.10s (940ms–1.16s) | – | 7.97s | 3262 MB | 620 | 0 |
| sys | golt | 167ms (166ms–264ms) | – | 484ms | 383 MB | 88 | 0 |
| tools | golt | 520ms (516ms–523ms) | – | 3.64s | 2114 MB | 873 | 0 |
| containerd | golt | 870ms (870ms–908ms) | – | 5.97s | 2909 MB | 1182 | 0 |
| prometheus | golt | 1.90s (1.88s–1.99s) | – | 14.97s | 3201 MB | 945 | 0 |
| lo | golt | 222ms (218ms–235ms) | – | 956ms | 640 MB | 0 | 0 |
| cobra | golt | 97ms (96ms–97ms) | – | 317ms | 220 MB | 65 | 0 |
| tailscale | golt | 2.89s (2.81s–3.09s) | – | 20.04s | 3207 MB | 5636 | 0 |
| protobuf-go | golt | 442ms (436ms–469ms) | – | 3.20s | 2228 MB | 2027 | 0 |
| opentelemetry-go | golt | 814ms (791ms–897ms) | – | 6.33s | 2957 MB | 0 | 0 |
| golangci-lint | golt | 447ms (436ms–502ms) | – | 2.83s | 1438 MB | 56 | 0 |
| ent | golt | 237ms (235ms–241ms) | – | 1.47s | 934 MB | 116 | 0 |
| go-sqlite3 | golt | 198ms (195ms–201ms) | – | 997ms | 328 MB | 317 | 0 |
| lazygit | golt | 752ms (627ms–761ms) | – | 4.25s | 2482 MB | 4302 | 0 |
| fyne | golt | 994ms (972ms–999ms) | – | 6.54s | 2613 MB | 275 | 0 |
| ebiten | golt | 590ms (577ms–616ms) | – | 3.98s | 2481 MB | 200 | 0 |
| wireguard-go | golt | 106ms (104ms–108ms) | – | 481ms | 306 MB | 77 | 0 |
| zap | golt | 116ms (115ms–117ms) | – | 509ms | 294 MB | 30 | 0 |
| sentry-go | golt | 413ms (410ms–491ms) | – | 2.29s | 1369 MB | 31 | 0 |

### dev-cold, 2 cores

| Repo | Tool | Wall median (95% CI) | Noise | CPU (user+sys) | Peak RSS | Issues | Failed |
|---|---|---|---|---|---|---|---|
| text | golt | 2.54s (2.54s–3.26s) | – | 4.86s | 3073 MB | 620 | 0 |
| sys | golt | 196ms (195ms–202ms) | – | 339ms | 377 MB | 88 | 0 |
| tools | golt | 1.10s (1.09s–1.11s) | – | 2.04s | 2106 MB | 873 | 0 |
| containerd | golt | 1.75s (1.74s–1.98s) | – | 3.23s | 2988 MB | 1182 | 0 |
| prometheus | golt | 4.55s (4.29s–4.56s) | – | 8.72s | 3082 MB | 945 | 0 |
| lo | golt | 333ms (326ms–333ms) | – | 609ms | 632 MB | 0 | 0 |
| cobra | golt | 129ms (128ms–132ms) | – | 216ms | 213 MB | 65 | 0 |
| tailscale | golt | 6.09s (5.88s–6.54s) | – | 11.66s | 3104 MB | 5636 | 0 |
| protobuf-go | golt | 985ms (985ms–1.05s) | – | 1.85s | 2218 MB | 2027 | 0 |
| opentelemetry-go | golt | 2.02s (1.99s–2.10s) | – | 3.84s | 2954 MB | 0 | 0 |
| golangci-lint | golt | 782ms (780ms–877ms) | – | 1.42s | 1428 MB | 56 | 0 |
| ent | golt | 451ms (443ms–456ms) | – | 830ms | 926 MB | 116 | 0 |
| go-sqlite3 | golt | 227ms (223ms–227ms) | – | 420ms | 321 MB | 317 | 0 |
| lazygit | golt | 1.28s (1.28s–1.34s) | – | 2.38s | 2472 MB | 4302 | 0 |
| fyne | golt | 1.53s (1.50s–1.57s) | – | 3.90s | 2603 MB | 275 | 0 |
| ebiten | golt | 1.25s (1.24s–1.30s) | – | 2.34s | 2471 MB | 200 | 0 |
| wireguard-go | golt | 161ms (160ms–162ms) | – | 288ms | 298 MB | 77 | 0 |
| zap | golt | 216ms (179ms–442ms) | – | 346ms | 287 MB | 30 | 0 |
| sentry-go | golt | 727ms (725ms–781ms) | – | 1.37s | 1359 MB | 31 | 0 |

### warm, all cores

| Repo | Tool | Wall median (95% CI) | Noise | CPU (user+sys) | Peak RSS | Issues | Failed |
|---|---|---|---|---|---|---|---|
| text | golt | 16ms (16ms–17ms) | – | 18ms | 37 MB | 620 | 0 |
| sys | golt | 15ms (14ms–16ms) | – | 17ms | 35 MB | 88 | 0 |
| tools | golt | 16ms (16ms–17ms) | – | 18ms | 38 MB | 873 | 0 |
| containerd | golt | 26ms (25ms–26ms) | – | 27ms | 42 MB | 1182 | 0 |
| prometheus | golt | 17ms (17ms–17ms) | – | 20ms | 38 MB | 945 | 0 |
| lo | golt | 13ms (13ms–15ms) | – | 16ms | 35 MB | 0 | 0 |
| cobra | golt | 14ms (13ms–16ms) | – | 16ms | 35 MB | 65 | 0 |
| tailscale | golt | 27ms (26ms–28ms) | – | 29ms | 54 MB | 5636 | 0 |
| protobuf-go | golt | 16ms (16ms–17ms) | – | 18ms | 41 MB | 2027 | 0 |
| opentelemetry-go | golt | 15ms (15ms–16ms) | – | 18ms | 35 MB | 0 | 0 |
| golangci-lint | golt | 17ms (16ms–17ms) | – | 20ms | 35 MB | 56 | 0 |
| ent | golt | 16ms (15ms–18ms) | – | 18ms | 35 MB | 116 | 0 |
| go-sqlite3 | golt | 13ms (13ms–14ms) | – | 16ms | 35 MB | 317 | 0 |
| lazygit | golt | 23ms (23ms–24ms) | – | 25ms | 52 MB | 4302 | 0 |
| fyne | golt | 18ms (17ms–18ms) | – | 20ms | 36 MB | 275 | 0 |
| ebiten | golt | 17ms (16ms–17ms) | – | 19ms | 36 MB | 200 | 0 |
| wireguard-go | golt | 14ms (13ms–14ms) | – | 16ms | 35 MB | 77 | 0 |
| zap | golt | 18ms (18ms–20ms) | – | 21ms | 35 MB | 30 | 0 |
| sentry-go | golt | 15ms (15ms–16ms) | – | 18ms | 35 MB | 31 | 0 |

### warm, 2 cores

| Repo | Tool | Wall median (95% CI) | Noise | CPU (user+sys) | Peak RSS | Issues | Failed |
|---|---|---|---|---|---|---|---|
| text | golt | 20ms (18ms–21ms) | – | 20ms | 36 MB | 620 | 0 |
| sys | golt | 15ms (14ms–16ms) | – | 15ms | 35 MB | 88 | 0 |
| tools | golt | 16ms (16ms–17ms) | – | 17ms | 37 MB | 873 | 0 |
| containerd | golt | 27ms (26ms–27ms) | – | 27ms | 42 MB | 1182 | 0 |
| prometheus | golt | 35ms (32ms–37ms) | – | 36ms | 37 MB | 945 | 0 |
| lo | golt | 13ms (13ms–14ms) | – | 14ms | 35 MB | 0 | 0 |
| cobra | golt | 13ms (13ms–14ms) | – | 14ms | 34 MB | 65 | 0 |
| tailscale | golt | 25ms (24ms–27ms) | – | 25ms | 54 MB | 5636 | 0 |
| protobuf-go | golt | 16ms (16ms–17ms) | – | 17ms | 41 MB | 2027 | 0 |
| opentelemetry-go | golt | 16ms (16ms–17ms) | – | 17ms | 35 MB | 0 | 0 |
| golangci-lint | golt | 16ms (16ms–17ms) | – | 17ms | 35 MB | 56 | 0 |
| ent | golt | 17ms (16ms–17ms) | – | 17ms | 35 MB | 116 | 0 |
| go-sqlite3 | golt | 14ms (13ms–14ms) | – | 14ms | 35 MB | 317 | 0 |
| lazygit | golt | 24ms (23ms–24ms) | – | 23ms | 51 MB | 4302 | 0 |
| fyne | golt | 16ms (16ms–17ms) | – | 16ms | 35 MB | 275 | 0 |
| ebiten | golt | 17ms (16ms–17ms) | – | 17ms | 35 MB | 200 | 0 |
| wireguard-go | golt | 14ms (14ms–15ms) | – | 14ms | 35 MB | 77 | 0 |
| zap | golt | 50ms (18ms–91ms) | – | 26ms | 34 MB | 30 | 0 |
| sentry-go | golt | 15ms (15ms–19ms) | – | 16ms | 34 MB | 31 | 0 |

### edit-append, all cores

| Repo | Tool | Wall median (95% CI) | Noise | CPU (user+sys) | Peak RSS | Issues | Failed |
|---|---|---|---|---|---|---|---|
| text | golt | 62ms (59ms–69ms) | – | 121ms | 140 MB | 620 | 0 |
| sys | golt | 39ms (38ms–46ms) | – | 58ms | 72 MB | 88 | 0 |
| tools | golt | 201ms (200ms–202ms) | – | 525ms | 106 MB | 873 | 0 |
| containerd | golt | 142ms (136ms–162ms) | – | 232ms | 124 MB | 1182 | 0 |
| prometheus | golt | 110ms (107ms–136ms) | – | 257ms | 189 MB | 945 | 0 |
| lo | golt | 63ms (63ms–64ms) | – | 206ms | 57 MB | 0 | 0 |
| cobra | golt | 61ms (61ms–61ms) | – | 178ms | 186 MB | 65 | 0 |
| tailscale | golt | 116ms (115ms–128ms) | – | 379ms | 249 MB | 5636 | 0 |
| protobuf-go | golt | 40ms (40ms–41ms) | – | 80ms | 111 MB | 2027 | 0 |
| opentelemetry-go | golt | 54ms (52ms–57ms) | – | 123ms | 115 MB | 0 | 0 |
| golangci-lint | golt | 93ms (92ms–96ms) | – | 315ms | 253 MB | 56 | 0 |
| ent | golt | 56ms (50ms–61ms) | – | 97ms | 112 MB | 116 | 0 |
| go-sqlite3 | golt | 120ms (118ms–120ms) | – | 384ms | 326 MB | 317 | 0 |
| lazygit | golt | 105ms (103ms–106ms) | – | 301ms | 295 MB | 4302 | 0 |
| fyne | golt | 54ms (54ms–58ms) | – | 111ms | 136 MB | 275 | 0 |
| ebiten | golt | 66ms (63ms–67ms) | – | 204ms | 196 MB | 200 | 0 |
| wireguard-go | golt | 31ms (31ms–32ms) | – | 55ms | 86 MB | 77 | 0 |
| zap | golt | 110ms (110ms–116ms) | – | 182ms | 143 MB | 30 | 0 |
| sentry-go | golt | 110ms (107ms–110ms) | – | 333ms | 273 MB | 31 | 0 |

### edit-append, 2 cores

| Repo | Tool | Wall median (95% CI) | Noise | CPU (user+sys) | Peak RSS | Issues | Failed |
|---|---|---|---|---|---|---|---|
| text | golt | 68ms (66ms–86ms) | – | 88ms | 133 MB | 620 | 0 |
| sys | golt | 32ms (31ms–33ms) | – | 37ms | 68 MB | 88 | 0 |
| tools | golt | 217ms (216ms–219ms) | – | 300ms | 99 MB | 873 | 0 |
| containerd | golt | 140ms (138ms–157ms) | – | 173ms | 117 MB | 1182 | 0 |
| prometheus | golt | 147ms (140ms–165ms) | – | 202ms | 181 MB | 945 | 0 |
| lo | golt | 68ms (68ms–69ms) | – | 110ms | 53 MB | 0 | 0 |
| cobra | golt | 85ms (85ms–88ms) | – | 130ms | 180 MB | 65 | 0 |
| tailscale | golt | 166ms (155ms–169ms) | – | 247ms | 240 MB | 5636 | 0 |
| protobuf-go | golt | 51ms (50ms–51ms) | – | 65ms | 104 MB | 2027 | 0 |
| opentelemetry-go | golt | 65ms (61ms–70ms) | – | 87ms | 109 MB | 0 | 0 |
| golangci-lint | golt | 123ms (122ms–123ms) | – | 196ms | 245 MB | 56 | 0 |
| ent | golt | 57ms (57ms–59ms) | – | 70ms | 106 MB | 116 | 0 |
| go-sqlite3 | golt | 162ms (162ms–162ms) | – | 253ms | 320 MB | 317 | 0 |
| lazygit | golt | 166ms (166ms–171ms) | – | 248ms | 287 MB | 4302 | 0 |
| fyne | golt | 63ms (63ms–64ms) | – | 83ms | 129 MB | 275 | 0 |
| ebiten | golt | 94ms (91ms–95ms) | – | 146ms | 189 MB | 200 | 0 |
| wireguard-go | golt | 36ms (36ms–37ms) | – | 44ms | 81 MB | 77 | 0 |
| zap | golt | 114ms (114ms–132ms) | – | 148ms | 137 MB | 30 | 0 |
| sentry-go | golt | 179ms (151ms–191ms) | – | 278ms | 265 MB | 31 | 0 |

### edit-shift, all cores

| Repo | Tool | Wall median (95% CI) | Noise | CPU (user+sys) | Peak RSS | Issues | Failed |
|---|---|---|---|---|---|---|---|
| text | golt | 63ms (57ms–73ms) | – | 125ms | 141 MB | 620 | 0 |
| sys | golt | 29ms (28ms–30ms) | – | 45ms | 73 MB | 88 | 0 |
| tools | golt | 202ms (202ms–211ms) | – | 525ms | 106 MB | 873 | 0 |
| containerd | golt | 108ms (106ms–124ms) | – | 197ms | 125 MB | 1182 | 0 |
| prometheus | golt | 71ms (71ms–110ms) | – | 231ms | 189 MB | 945 | 0 |
| lo | golt | 64ms (64ms–65ms) | – | 205ms | 57 MB | 0 | 0 |
| cobra | golt | 60ms (60ms–61ms) | – | 176ms | 185 MB | 65 | 0 |
| tailscale | golt | 136ms (136ms–148ms) | – | 465ms | 250 MB | 5636 | 0 |
| protobuf-go | golt | 47ms (41ms–48ms) | – | 90ms | 110 MB | 2027 | 0 |
| opentelemetry-go | golt | 55ms (54ms–60ms) | – | 120ms | 115 MB | 0 | 0 |
| golangci-lint | golt | 83ms (83ms–88ms) | – | 297ms | 252 MB | 56 | 0 |
| ent | golt | 51ms (50ms–51ms) | – | 91ms | 112 MB | 116 | 0 |
| go-sqlite3 | golt | 118ms (116ms–118ms) | – | 386ms | 326 MB | 317 | 0 |
| lazygit | golt | 112ms (112ms–114ms) | – | 314ms | 294 MB | 4302 | 0 |
| fyne | golt | 54ms (53ms–55ms) | – | 114ms | 137 MB | 275 | 0 |
| ebiten | golt | 65ms (65ms–66ms) | – | 206ms | 197 MB | 200 | 0 |
| wireguard-go | golt | 32ms (32ms–32ms) | – | 56ms | 87 MB | 77 | 0 |
| zap | golt | 107ms (103ms–177ms) | – | 173ms | 142 MB | 30 | 0 |
| sentry-go | golt | 99ms (99ms–100ms) | – | 309ms | 273 MB | 31 | 0 |

### edit-shift, 2 cores

| Repo | Tool | Wall median (95% CI) | Noise | CPU (user+sys) | Peak RSS | Issues | Failed |
|---|---|---|---|---|---|---|---|
| text | golt | 71ms (69ms–72ms) | – | 92ms | 133 MB | 620 | 0 |
| sys | golt | 31ms (31ms–32ms) | – | 36ms | 68 MB | 88 | 0 |
| tools | golt | 222ms (221ms–223ms) | – | 305ms | 99 MB | 873 | 0 |
| containerd | golt | 100ms (100ms–101ms) | – | 125ms | 117 MB | 1182 | 0 |
| prometheus | golt | 92ms (92ms–93ms) | – | 137ms | 181 MB | 945 | 0 |
| lo | golt | 70ms (68ms–76ms) | – | 113ms | 53 MB | 0 | 0 |
| cobra | golt | 86ms (86ms–87ms) | – | 129ms | 180 MB | 65 | 0 |
| tailscale | golt | 174ms (151ms–188ms) | – | 265ms | 241 MB | 5636 | 0 |
| protobuf-go | golt | 50ms (46ms–51ms) | – | 63ms | 104 MB | 2027 | 0 |
| opentelemetry-go | golt | 59ms (59ms–59ms) | – | 79ms | 109 MB | 0 | 0 |
| golangci-lint | golt | 123ms (122ms–135ms) | – | 197ms | 245 MB | 56 | 0 |
| ent | golt | 60ms (59ms–62ms) | – | 75ms | 105 MB | 116 | 0 |
| go-sqlite3 | golt | 162ms (162ms–186ms) | – | 253ms | 320 MB | 317 | 0 |
| lazygit | golt | 148ms (146ms–153ms) | – | 222ms | 287 MB | 4302 | 0 |
| fyne | golt | 63ms (62ms–63ms) | – | 83ms | 129 MB | 275 | 0 |
| ebiten | golt | 94ms (93ms–95ms) | – | 145ms | 188 MB | 200 | 0 |
| wireguard-go | golt | 37ms (36ms–37ms) | – | 44ms | 81 MB | 77 | 0 |
| zap | golt | 116ms (110ms–128ms) | – | 141ms | 136 MB | 30 | 0 |
| sentry-go | golt | 145ms (144ms–145ms) | – | 220ms | 266 MB | 31 | 0 |
