# golt (Go prototype), 2026-12-20

golt at commit `7472df4` on the `speed` group, 3 samples per scenario, on the
machine of [the golangci-lint and guff baseline](2026-12-19-darwin-arm64.md),
whose numbers are the targets below and were not measured again. Produced by
`go run ./bench measure -group speed -tools golt -samples 3`, then `bench
goals` and `bench report` on the run.

## Goals

Each cell: golt median / target (ratio, ✓ when ≤ 1). The targets come from
the baseline: a tenth of golangci-lint's CI cold time, guff's dev-cold time.

| Repo | CI cold (≥10x golangci-lint) | Dev cold (≤ guff) | No change (≤0.1s) | Edit, append (≤0.3s) | Edit, shift (≤0.3s) |
|---|---|---|---|---|---|
| text | 1.03s / 656ms (1.57 ✗) | 883ms / 961ms (0.92 ✓) | 14ms / 100ms (0.14 ✓) | 55ms / 300ms (0.18 ✓) | 55ms / 300ms (0.18 ✓) |
| sys | 242ms / 258ms (0.94 ✓) | 154ms / 97ms (1.58 ✗) | 14ms / 100ms (0.14 ✓) | 28ms / 300ms (0.09 ✓) | 28ms / 300ms (0.09 ✓) |
| tools | 691ms / 735ms (0.94 ✓) | 555ms / 490ms (1.13 ✗) | 16ms / 100ms (0.16 ✓) | 201ms / 300ms (0.67 ✓) | 199ms / 300ms (0.66 ✓) |
| containerd | 1.02s / 1.23s (0.83 ✓) | 842ms / 684ms (1.23 ✗) | 24ms / 100ms (0.24 ✓) | 74ms / 300ms (0.25 ✓) | 73ms / 300ms (0.24 ✓) |
| prometheus | 2.94s / 5.22s (0.56 ✓) | 1.86s / 1.60s (1.17 ✗) | 15ms / 100ms (0.15 ✓) | 67ms / 300ms (0.22 ✓) | 66ms / 300ms (0.22 ✓) |
| lo | 310ms / 531ms (0.58 ✓) | 223ms / 252ms (0.89 ✓) | 13ms / 100ms (0.13 ✓) | 63ms / 300ms (0.21 ✓) | 64ms / 300ms (0.21 ✓) |
| cobra | 181ms / 246ms (0.73 ✓) | 99ms / 122ms (0.81 ✓) | 13ms / 100ms (0.13 ✓) | 65ms / 300ms (0.22 ✓) | 63ms / 300ms (0.21 ✓) |
| tailscale | 3.12s / 7.57s (0.41 ✓) | 2.55s / 2.34s (1.09 ✗) | 24ms / 100ms (0.24 ✓) | 104ms / 300ms (0.35 ✓) | 103ms / 300ms (0.34 ✓) |
| protobuf-go | 598ms / 586ms (1.02 ✗) | 500ms / 446ms (1.12 ✗) | 16ms / 100ms (0.16 ✓) | 41ms / 300ms (0.14 ✓) | 42ms / 300ms (0.14 ✓) |
| opentelemetry-go | 1.06s / 1.22s (0.87 ✓) | 912ms / 650ms (1.40 ✗) | 16ms / 100ms (0.16 ✓) | 52ms / 300ms (0.17 ✓) | 51ms / 300ms (0.17 ✓) |
| golangci-lint | 886ms / 1.25s (0.71 ✓) | 469ms / 540ms (0.87 ✓) | 16ms / 100ms (0.16 ✓) | 87ms / 300ms (0.29 ✓) | 88ms / 300ms (0.29 ✓) |
| ent | 452ms / 695ms (0.65 ✓) | 262ms / 282ms (0.93 ✓) | 15ms / 100ms (0.15 ✓) | 54ms / 300ms (0.18 ✓) | 53ms / 300ms (0.18 ✓) |
| go-sqlite3 | 650ms / 1.09s (0.60 ✓) | 214ms / 158ms (1.36 ✗) | 14ms / 100ms (0.14 ✓) | 127ms / 300ms (0.42 ✓) | 126ms / 300ms (0.42 ✓) |
| lazygit | 804ms / 932ms (0.86 ✓) | 666ms / 511ms (1.30 ✗) | 23ms / 100ms (0.23 ✓) | 104ms / 300ms (0.35 ✓) | 101ms / 300ms (0.34 ✓) |
| fyne | 6.65s / 1.71s (3.90 ✗) | 995ms / 643ms (1.55 ✗) | 17ms / 100ms (0.17 ✓) | 56ms / 300ms (0.19 ✓) | 57ms / 300ms (0.19 ✓) |
| ebiten | 823ms / 788ms (1.04 ✗) | 564ms / 555ms (1.02 ✗) | 15ms / 100ms (0.15 ✓) | 62ms / 300ms (0.21 ✓) | 62ms / 300ms (0.21 ✓) |
| wireguard-go | 263ms / 365ms (0.72 ✓) | 108ms / 132ms (0.82 ✓) | 13ms / 100ms (0.13 ✓) | 31ms / 300ms (0.10 ✓) | 32ms / 300ms (0.11 ✓) |
| zap | 204ms / 415ms (0.49 ✓) | 119ms / 162ms (0.73 ✓) | 13ms / 100ms (0.13 ✓) | 54ms / 300ms (0.18 ✓) | 52ms / 300ms (0.17 ✓) |
| sentry-go | 660ms / 999ms (0.66 ✓) | 381ms / 418ms (0.91 ✓) | 13ms / 100ms (0.13 ✓) | 101ms / 300ms (0.34 ✓) | 102ms / 300ms (0.34 ✓) |
| **pass, geomean ratio** | 15/19, 0.82 | 8/19, 1.07 | 19/19, 0.16 | 19/19, 0.22 | 19/19, 0.22 |

## Measurements


### ci-cold, all cores

| Repo | Tool | Wall median (95% CI) | Noise | CPU (user+sys) | Peak RSS | Issues | Failed |
|---|---|---|---|---|---|---|---|
| text | golt | 1.03s (1.02s–1.09s) | – | 8.60s | 3438 MB | 620 | 0 |
| sys | golt | 242ms (238ms–246ms) | – | 940ms | 416 MB | 88 | 0 |
| tools | golt | 691ms (690ms–716ms) | – | 4.91s | 2538 MB | 873 | 0 |
| containerd | golt | 1.02s (1.02s–1.02s) | – | 7.54s | 2875 MB | 1182 | 0 |
| prometheus | golt | 2.94s (2.91s–4.29s) | – | 21.31s | 3211 MB | 945 | 0 |
| lo | golt | 310ms (309ms–327ms) | – | 1.72s | 786 MB | 0 | 0 |
| cobra | golt | 181ms (180ms–184ms) | – | 743ms | 266 MB | 65 | 0 |
| tailscale | golt | 3.12s (3.11s–3.38s) | – | 25.48s | 3091 MB | 5636 | 0 |
| protobuf-go | golt | 598ms (588ms–675ms) | – | 4.31s | 2739 MB | 2027 | 0 |
| opentelemetry-go | golt | 1.06s (1.05s–1.10s) | – | 8.57s | 3040 MB | 0 | 0 |
| golangci-lint | golt | 886ms (815ms–1.02s) | – | 4.77s | 1638 MB | 56 | 0 |
| ent | golt | 452ms (430ms–523ms) | – | 2.75s | 1164 MB | 116 | 0 |
| go-sqlite3 | golt | 650ms (629ms–661ms) | – | 2.99s | 378 MB | 317 | 0 |
| lazygit | golt | 804ms (796ms–814ms) | – | 5.87s | 2916 MB | 4302 | 0 |
| fyne | golt | 6.65s (6.44s–6.73s) | – | 46.61s | 2865 MB | 275 | 0 |
| ebiten | golt | 823ms (818ms–850ms) | – | 5.51s | 2914 MB | 200 | 0 |
| wireguard-go | golt | 263ms (253ms–385ms) | – | 1.17s | 354 MB | 77 | 0 |
| zap | golt | 204ms (203ms–205ms) | – | 1.14s | 348 MB | 30 | 0 |
| sentry-go | golt | 660ms (654ms–830ms) | – | 3.95s | 1626 MB | 31 | 0 |

### ci-cold, 2 cores

| Repo | Tool | Wall median (95% CI) | Noise | CPU (user+sys) | Peak RSS | Issues | Failed |
|---|---|---|---|---|---|---|---|
| text | golt | 2.40s (2.37s–2.41s) | – | 4.69s | 3042 MB | 620 | 0 |
| sys | golt | 294ms (293ms–296ms) | – | 579ms | 409 MB | 88 | 0 |
| tools | golt | 1.38s (1.38s–1.38s) | – | 2.59s | 2529 MB | 873 | 0 |
| containerd | golt | 2.07s (2.07s–2.08s) | – | 3.90s | 2931 MB | 1182 | 0 |
| prometheus | golt | 6.12s (6.11s–6.14s) | – | 11.04s | 3135 MB | 945 | 0 |
| lo | golt | 478ms (478ms–479ms) | – | 965ms | 779 MB | 0 | 0 |
| cobra | golt | 234ms (232ms–235ms) | – | 469ms | 258 MB | 65 | 0 |
| tailscale | golt | 8.12s (7.78s–8.31s) | – | 15.17s | 3140 MB | 5636 | 0 |
| protobuf-go | golt | 1.36s (1.36s–1.37s) | – | 2.53s | 2729 MB | 2027 | 0 |
| opentelemetry-go | golt | 2.61s (2.55s–2.62s) | – | 4.94s | 3034 MB | 0 | 0 |
| golangci-lint | golt | 1.48s (1.45s–2.21s) | – | 2.54s | 1626 MB | 56 | 0 |
| ent | golt | 780ms (774ms–800ms) | – | 1.49s | 1154 MB | 116 | 0 |
| go-sqlite3 | golt | 932ms (931ms–934ms) | – | 2.17s | 371 MB | 317 | 0 |
| lazygit | golt | 1.82s (1.72s–1.85s) | – | 3.40s | 2951 MB | 4302 | 0 |
| fyne | golt | 6.75s (6.67s–6.79s) | – | 30.06s | 2881 MB | 275 | 0 |
| ebiten | golt | 1.55s (1.55s–1.75s) | – | 2.97s | 2954 MB | 200 | 0 |
| wireguard-go | golt | 351ms (350ms–358ms) | – | 632ms | 346 MB | 77 | 0 |
| zap | golt | 280ms (278ms–283ms) | – | 572ms | 339 MB | 30 | 0 |
| sentry-go | golt | 1.08s (1.08s–1.08s) | – | 2.02s | 1615 MB | 31 | 0 |

### dev-cold, all cores

| Repo | Tool | Wall median (95% CI) | Noise | CPU (user+sys) | Peak RSS | Issues | Failed |
|---|---|---|---|---|---|---|---|
| text | golt | 883ms (880ms–890ms) | – | 8.03s | 3412 MB | 620 | 0 |
| sys | golt | 154ms (153ms–157ms) | – | 503ms | 416 MB | 88 | 0 |
| tools | golt | 555ms (550ms–556ms) | – | 4.12s | 2538 MB | 873 | 0 |
| containerd | golt | 842ms (839ms–843ms) | – | 6.43s | 2881 MB | 1182 | 0 |
| prometheus | golt | 1.86s (1.85s–1.90s) | – | 16.90s | 3226 MB | 945 | 0 |
| lo | golt | 223ms (222ms–225ms) | – | 1.08s | 787 MB | 0 | 0 |
| cobra | golt | 99ms (97ms–101ms) | – | 360ms | 266 MB | 65 | 0 |
| tailscale | golt | 2.55s (2.55s–2.56s) | – | 22.19s | 3137 MB | 5636 | 0 |
| protobuf-go | golt | 500ms (498ms–503ms) | – | 3.75s | 2738 MB | 2027 | 0 |
| opentelemetry-go | golt | 912ms (906ms–930ms) | – | 7.75s | 3011 MB | 0 | 0 |
| golangci-lint | golt | 469ms (467ms–483ms) | – | 3.05s | 1636 MB | 56 | 0 |
| ent | golt | 262ms (259ms–265ms) | – | 1.71s | 1165 MB | 116 | 0 |
| go-sqlite3 | golt | 214ms (214ms–224ms) | – | 1.15s | 378 MB | 317 | 0 |
| lazygit | golt | 666ms (664ms–670ms) | – | 5.10s | 2928 MB | 4302 | 0 |
| fyne | golt | 995ms (990ms–1.03s) | – | 7.17s | 2866 MB | 275 | 0 |
| ebiten | golt | 564ms (561ms–571ms) | – | 4.56s | 2905 MB | 200 | 0 |
| wireguard-go | golt | 108ms (107ms–111ms) | – | 531ms | 354 MB | 77 | 0 |
| zap | golt | 119ms (117ms–120ms) | – | 568ms | 348 MB | 30 | 0 |
| sentry-go | golt | 381ms (377ms–386ms) | – | 2.41s | 1625 MB | 31 | 0 |

### dev-cold, 2 cores

| Repo | Tool | Wall median (95% CI) | Noise | CPU (user+sys) | Peak RSS | Issues | Failed |
|---|---|---|---|---|---|---|---|
| text | golt | 2.24s (2.21s–2.25s) | – | 4.39s | 3087 MB | 620 | 0 |
| sys | golt | 199ms (198ms–199ms) | – | 348ms | 409 MB | 88 | 0 |
| tools | golt | 1.22s (1.22s–1.22s) | – | 2.28s | 2529 MB | 873 | 0 |
| containerd | golt | 1.85s (1.84s–1.86s) | – | 3.47s | 2918 MB | 1182 | 0 |
| prometheus | golt | 4.57s (4.55s–4.63s) | – | 8.88s | 3217 MB | 945 | 0 |
| lo | golt | 373ms (371ms–374ms) | – | 693ms | 779 MB | 0 | 0 |
| cobra | golt | 145ms (142ms–145ms) | – | 246ms | 259 MB | 65 | 0 |
| tailscale | golt | 6.96s (6.92s–7.04s) | – | 13.33s | 3180 MB | 5636 | 0 |
| protobuf-go | golt | 1.21s (1.19s–1.22s) | – | 2.24s | 2729 MB | 2027 | 0 |
| opentelemetry-go | golt | 2.45s (2.38s–2.46s) | – | 4.66s | 3042 MB | 0 | 0 |
| golangci-lint | golt | 1.67s (930ms–1.72s) | – | 5.32s | 1669 MB | 56 | 0 |
| ent | golt | 569ms (569ms–572ms) | – | 1.05s | 1154 MB | 116 | 0 |
| go-sqlite3 | golt | 268ms (262ms–274ms) | – | 494ms | 371 MB | 317 | 0 |
| lazygit | golt | 1.63s (1.62s–1.64s) | – | 3.06s | 2946 MB | 4302 | 0 |
| fyne | golt | 1.85s (1.82s–1.89s) | – | 4.88s | 2882 MB | 275 | 0 |
| ebiten | golt | 1.35s (1.35s–1.36s) | – | 2.56s | 2957 MB | 200 | 0 |
| wireguard-go | golt | 174ms (172ms–174ms) | – | 310ms | 345 MB | 77 | 0 |
| zap | golt | 183ms (182ms–184ms) | – | 320ms | 340 MB | 30 | 0 |
| sentry-go | golt | 715ms (713ms–716ms) | – | 1.36s | 1614 MB | 31 | 0 |

### warm, all cores

| Repo | Tool | Wall median (95% CI) | Noise | CPU (user+sys) | Peak RSS | Issues | Failed |
|---|---|---|---|---|---|---|---|
| text | golt | 14ms (14ms–15ms) | – | 17ms | 37 MB | 620 | 0 |
| sys | golt | 14ms (13ms–14ms) | – | 16ms | 35 MB | 88 | 0 |
| tools | golt | 16ms (15ms–17ms) | – | 18ms | 38 MB | 873 | 0 |
| containerd | golt | 24ms (23ms–25ms) | – | 26ms | 42 MB | 1182 | 0 |
| prometheus | golt | 15ms (15ms–16ms) | – | 18ms | 38 MB | 945 | 0 |
| lo | golt | 13ms (13ms–14ms) | – | 15ms | 35 MB | 0 | 0 |
| cobra | golt | 13ms (13ms–14ms) | – | 15ms | 35 MB | 65 | 0 |
| tailscale | golt | 24ms (24ms–24ms) | – | 26ms | 54 MB | 5636 | 0 |
| protobuf-go | golt | 16ms (16ms–17ms) | – | 18ms | 41 MB | 2027 | 0 |
| opentelemetry-go | golt | 16ms (16ms–16ms) | – | 18ms | 36 MB | 0 | 0 |
| golangci-lint | golt | 16ms (15ms–16ms) | – | 18ms | 35 MB | 56 | 0 |
| ent | golt | 15ms (15ms–15ms) | – | 17ms | 35 MB | 116 | 0 |
| go-sqlite3 | golt | 14ms (14ms–15ms) | – | 16ms | 36 MB | 317 | 0 |
| lazygit | golt | 23ms (22ms–23ms) | – | 24ms | 52 MB | 4302 | 0 |
| fyne | golt | 17ms (17ms–17ms) | – | 19ms | 37 MB | 275 | 0 |
| ebiten | golt | 15ms (15ms–16ms) | – | 18ms | 36 MB | 200 | 0 |
| wireguard-go | golt | 13ms (13ms–14ms) | – | 15ms | 35 MB | 77 | 0 |
| zap | golt | 13ms (13ms–14ms) | – | 16ms | 35 MB | 30 | 0 |
| sentry-go | golt | 13ms (13ms–14ms) | – | 16ms | 35 MB | 31 | 0 |

### warm, 2 cores

| Repo | Tool | Wall median (95% CI) | Noise | CPU (user+sys) | Peak RSS | Issues | Failed |
|---|---|---|---|---|---|---|---|
| text | golt | 14ms (14ms–16ms) | – | 15ms | 36 MB | 620 | 0 |
| sys | golt | 14ms (14ms–15ms) | – | 15ms | 34 MB | 88 | 0 |
| tools | golt | 16ms (16ms–17ms) | – | 17ms | 37 MB | 873 | 0 |
| containerd | golt | 25ms (24ms–25ms) | – | 25ms | 42 MB | 1182 | 0 |
| prometheus | golt | 16ms (16ms–17ms) | – | 16ms | 37 MB | 945 | 0 |
| lo | golt | 14ms (13ms–14ms) | – | 14ms | 34 MB | 0 | 0 |
| cobra | golt | 13ms (13ms–14ms) | – | 14ms | 34 MB | 65 | 0 |
| tailscale | golt | 25ms (25ms–26ms) | – | 25ms | 53 MB | 5636 | 0 |
| protobuf-go | golt | 17ms (16ms–17ms) | – | 17ms | 41 MB | 2027 | 0 |
| opentelemetry-go | golt | 16ms (15ms–16ms) | – | 16ms | 35 MB | 0 | 0 |
| golangci-lint | golt | 16ms (15ms–16ms) | – | 16ms | 35 MB | 56 | 0 |
| ent | golt | 15ms (15ms–16ms) | – | 15ms | 35 MB | 116 | 0 |
| go-sqlite3 | golt | 14ms (14ms–15ms) | – | 15ms | 35 MB | 317 | 0 |
| lazygit | golt | 22ms (22ms–23ms) | – | 22ms | 51 MB | 4302 | 0 |
| fyne | golt | 17ms (16ms–18ms) | – | 17ms | 35 MB | 275 | 0 |
| ebiten | golt | 15ms (15ms–16ms) | – | 16ms | 35 MB | 200 | 0 |
| wireguard-go | golt | 13ms (13ms–14ms) | – | 14ms | 34 MB | 77 | 0 |
| zap | golt | 14ms (13ms–14ms) | – | 14ms | 34 MB | 30 | 0 |
| sentry-go | golt | 14ms (14ms–15ms) | – | 14ms | 34 MB | 31 | 0 |

### edit-append, all cores

| Repo | Tool | Wall median (95% CI) | Noise | CPU (user+sys) | Peak RSS | Issues | Failed |
|---|---|---|---|---|---|---|---|
| text | golt | 55ms (54ms–55ms) | – | 116ms | 149 MB | 620 | 0 |
| sys | golt | 28ms (28ms–28ms) | – | 43ms | 73 MB | 88 | 0 |
| tools | golt | 201ms (198ms–203ms) | – | 518ms | 107 MB | 873 | 0 |
| containerd | golt | 74ms (73ms–75ms) | – | 163ms | 124 MB | 1182 | 0 |
| prometheus | golt | 67ms (67ms–67ms) | – | 225ms | 189 MB | 945 | 0 |
| lo | golt | 63ms (63ms–63ms) | – | 204ms | 56 MB | 0 | 0 |
| cobra | golt | 65ms (64ms–80ms) | – | 214ms | 223 MB | 65 | 0 |
| tailscale | golt | 104ms (104ms–104ms) | – | 368ms | 251 MB | 5636 | 0 |
| protobuf-go | golt | 41ms (41ms–42ms) | – | 86ms | 117 MB | 2027 | 0 |
| opentelemetry-go | golt | 52ms (52ms–57ms) | – | 127ms | 129 MB | 0 | 0 |
| golangci-lint | golt | 87ms (87ms–90ms) | – | 313ms | 260 MB | 56 | 0 |
| ent | golt | 54ms (53ms–54ms) | – | 105ms | 124 MB | 116 | 0 |
| go-sqlite3 | golt | 127ms (126ms–127ms) | – | 448ms | 375 MB | 317 | 0 |
| lazygit | golt | 104ms (99ms–113ms) | – | 304ms | 308 MB | 4302 | 0 |
| fyne | golt | 56ms (55ms–56ms) | – | 119ms | 140 MB | 275 | 0 |
| ebiten | golt | 62ms (61ms–63ms) | – | 209ms | 215 MB | 200 | 0 |
| wireguard-go | golt | 31ms (31ms–31ms) | – | 55ms | 89 MB | 77 | 0 |
| zap | golt | 54ms (53ms–54ms) | – | 125ms | 158 MB | 30 | 0 |
| sentry-go | golt | 101ms (100ms–102ms) | – | 358ms | 328 MB | 31 | 0 |

### edit-append, 2 cores

| Repo | Tool | Wall median (95% CI) | Noise | CPU (user+sys) | Peak RSS | Issues | Failed |
|---|---|---|---|---|---|---|---|
| text | golt | 68ms (67ms–68ms) | – | 90ms | 142 MB | 620 | 0 |
| sys | golt | 30ms (30ms–30ms) | – | 36ms | 69 MB | 88 | 0 |
| tools | golt | 218ms (216ms–218ms) | – | 299ms | 100 MB | 873 | 0 |
| containerd | golt | 84ms (84ms–85ms) | – | 105ms | 117 MB | 1182 | 0 |
| prometheus | golt | 91ms (90ms–91ms) | – | 134ms | 181 MB | 945 | 0 |
| lo | golt | 68ms (67ms–68ms) | – | 109ms | 53 MB | 0 | 0 |
| cobra | golt | 100ms (99ms–101ms) | – | 156ms | 217 MB | 65 | 0 |
| tailscale | golt | 146ms (145ms–147ms) | – | 216ms | 243 MB | 5636 | 0 |
| protobuf-go | golt | 51ms (50ms–51ms) | – | 65ms | 111 MB | 2027 | 0 |
| opentelemetry-go | golt | 69ms (68ms–72ms) | – | 93ms | 122 MB | 0 | 0 |
| golangci-lint | golt | 135ms (135ms–137ms) | – | 215ms | 251 MB | 56 | 0 |
| ent | golt | 65ms (64ms–67ms) | – | 83ms | 118 MB | 116 | 0 |
| go-sqlite3 | golt | 197ms (194ms–206ms) | – | 316ms | 370 MB | 317 | 0 |
| lazygit | golt | 148ms (144ms–148ms) | – | 226ms | 300 MB | 4302 | 0 |
| fyne | golt | 68ms (68ms–69ms) | – | 89ms | 133 MB | 275 | 0 |
| ebiten | golt | 93ms (92ms–95ms) | – | 146ms | 207 MB | 200 | 0 |
| wireguard-go | golt | 36ms (36ms–37ms) | – | 45ms | 83 MB | 77 | 0 |
| zap | golt | 69ms (68ms–69ms) | – | 95ms | 152 MB | 30 | 0 |
| sentry-go | golt | 161ms (160ms–162ms) | – | 253ms | 320 MB | 31 | 0 |

### edit-shift, all cores

| Repo | Tool | Wall median (95% CI) | Noise | CPU (user+sys) | Peak RSS | Issues | Failed |
|---|---|---|---|---|---|---|---|
| text | golt | 55ms (54ms–55ms) | – | 118ms | 149 MB | 620 | 0 |
| sys | golt | 28ms (28ms–28ms) | – | 44ms | 73 MB | 88 | 0 |
| tools | golt | 199ms (198ms–203ms) | – | 519ms | 107 MB | 873 | 0 |
| containerd | golt | 73ms (73ms–74ms) | – | 160ms | 124 MB | 1182 | 0 |
| prometheus | golt | 66ms (66ms–67ms) | – | 223ms | 189 MB | 945 | 0 |
| lo | golt | 64ms (63ms–65ms) | – | 205ms | 57 MB | 0 | 0 |
| cobra | golt | 63ms (63ms–64ms) | – | 212ms | 223 MB | 65 | 0 |
| tailscale | golt | 103ms (103ms–105ms) | – | 369ms | 252 MB | 5636 | 0 |
| protobuf-go | golt | 42ms (42ms–43ms) | – | 87ms | 117 MB | 2027 | 0 |
| opentelemetry-go | golt | 51ms (51ms–52ms) | – | 129ms | 128 MB | 0 | 0 |
| golangci-lint | golt | 88ms (87ms–89ms) | – | 308ms | 260 MB | 56 | 0 |
| ent | golt | 53ms (53ms–60ms) | – | 105ms | 125 MB | 116 | 0 |
| go-sqlite3 | golt | 126ms (126ms–127ms) | – | 446ms | 376 MB | 317 | 0 |
| lazygit | golt | 101ms (100ms–112ms) | – | 299ms | 308 MB | 4302 | 0 |
| fyne | golt | 57ms (56ms–63ms) | – | 118ms | 140 MB | 275 | 0 |
| ebiten | golt | 62ms (62ms–62ms) | – | 210ms | 215 MB | 200 | 0 |
| wireguard-go | golt | 32ms (31ms–32ms) | – | 58ms | 89 MB | 77 | 0 |
| zap | golt | 52ms (52ms–53ms) | – | 122ms | 158 MB | 30 | 0 |
| sentry-go | golt | 102ms (102ms–104ms) | – | 356ms | 328 MB | 31 | 0 |

### edit-shift, 2 cores

| Repo | Tool | Wall median (95% CI) | Noise | CPU (user+sys) | Peak RSS | Issues | Failed |
|---|---|---|---|---|---|---|---|
| text | golt | 67ms (67ms–67ms) | – | 90ms | 142 MB | 620 | 0 |
| sys | golt | 30ms (30ms–30ms) | – | 36ms | 68 MB | 88 | 0 |
| tools | golt | 219ms (216ms–221ms) | – | 301ms | 100 MB | 873 | 0 |
| containerd | golt | 84ms (84ms–86ms) | – | 106ms | 117 MB | 1182 | 0 |
| prometheus | golt | 90ms (90ms–90ms) | – | 135ms | 181 MB | 945 | 0 |
| lo | golt | 68ms (67ms–68ms) | – | 110ms | 53 MB | 0 | 0 |
| cobra | golt | 100ms (98ms–100ms) | – | 155ms | 218 MB | 65 | 0 |
| tailscale | golt | 151ms (147ms–161ms) | – | 221ms | 243 MB | 5636 | 0 |
| protobuf-go | golt | 50ms (50ms–52ms) | – | 66ms | 111 MB | 2027 | 0 |
| opentelemetry-go | golt | 69ms (69ms–70ms) | – | 93ms | 122 MB | 0 | 0 |
| golangci-lint | golt | 134ms (134ms–135ms) | – | 216ms | 252 MB | 56 | 0 |
| ent | golt | 65ms (65ms–67ms) | – | 83ms | 118 MB | 116 | 0 |
| go-sqlite3 | golt | 196ms (195ms–196ms) | – | 313ms | 370 MB | 317 | 0 |
| lazygit | golt | 151ms (150ms–152ms) | – | 230ms | 300 MB | 4302 | 0 |
| fyne | golt | 67ms (67ms–68ms) | – | 89ms | 133 MB | 275 | 0 |
| ebiten | golt | 93ms (91ms–93ms) | – | 146ms | 207 MB | 200 | 0 |
| wireguard-go | golt | 37ms (36ms–37ms) | – | 45ms | 83 MB | 77 | 0 |
| zap | golt | 69ms (69ms–70ms) | – | 96ms | 152 MB | 30 | 0 |
| sentry-go | golt | 160ms (160ms–161ms) | – | 251ms | 320 MB | 31 | 0 |
