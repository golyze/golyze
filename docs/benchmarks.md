<!-- Generated, do not edit: go test ./internal/doctest -run TestBenchmarksPage -update -->

# Benchmarks

How long golyze v0.0.11 takes on 19 open source Go repositories, from 9 to about 2,800 packages with dependencies and tests. Measured on 2026-12-29 ([run 1](https://github.com/golyze/golyze/actions/runs/52470049538), [run 2](https://github.com/golyze/golyze/actions/runs/52470053138) and [run 3](https://github.com/golyze/golyze/actions/runs/52470681654)).

- **After an edit to one file:** 0.04 to 0.36 seconds.
- **After the same edits, with 11 published analyzers added:** 0.20 seconds in the median repository after a comment, and 0.26 after a new exported function. The slowest took 19.2.
- **With nothing changed:** 0.01 to 0.08 seconds, with or without them.

## What the columns run

| Column | Rules |
|---|---|
| golyze | The 35 rules that go vet runs by default and the 141 that staticcheck runs by default |
| golyze with published analyzers | The same, and [11 published analyzers](../bench/README.md#published-analyzers) such as errcheck, bodyclose and exhaustive, added as Go rules |
| go vet | The 35 of go vet |
| staticcheck | The 141 of staticcheck |

A run of golyze does the work of go vet and staticcheck together, so compare it with both of them, one after the other. No other tool ran the published analyzers.

The number in parentheses is how many times as long as golyze the tool took, computed before rounding. It is the better one to go by: on another CPU all tools get faster or slower together, so the seconds change much more than it does.

## After an edit

Each edit changes one file in the package that the most other packages import. Every tool has checked the repository before the edit and then checks all of it again. Seconds, median of 20 runs.

A comment at the end of the file:

| Repository | golyze | golyze with published analyzers | go vet | staticcheck |
|---|---|---|---|---|
| tailscale | 0.33 | 0.44 | 2.37 (7.2×) | 28.6 (87×) |
| prometheus | 0.16 | 0.21 | 0.79 (4.9×) | 7.90 (49×) |
| containerd | 0.20 | 0.25 | 1.00 (4.9×) | 7.54 (37×) |
| fyne | 0.16 | 0.20 | 0.74 (4.5×) | 7.57 (46×) |
| golangci-lint | 0.20 | 0.25 | 0.85 (4.3×) | 3.70 (19×) |
| sentry-go | 0.35 | 0.50 | 2.04 (5.8×) | 3.58 (10×) |
| text | 0.11 | 0.15 | 0.46 (4.0×) | 5.14 (46×) |
| ebiten | 0.23 | 0.28 | 1.43 (6.3×) | 3.94 (17×) |
| lazygit | 0.24 | 0.32 | 0.73 (3.0×) | 6.37 (26×) |
| tools | 0.11 | 0.13 | 0.43 (4.1×) | 2.13 (20×) |
| opentelemetry-go | 0.10 | 0.12 | 0.58 (5.6×) | 5.71 (55×) |
| protobuf-go | 0.09 | 0.11 | 0.31 (3.4×) | 3.73 (42×) |
| ent | 0.09 | 0.12 | 0.30 (3.1×) | 1.08 (11×) |
| lo | 0.05 | 0.05 | 0.11 (2.4×) | 2.00 (44×) |
| sys | 0.05 | 0.06 | 0.10 (2.0×) | 0.18 (3.5×) |
| zap | 0.12 | 0.15 | 0.56 (4.5×) | 1.01 (8.1×) |
| wireguard-go | 0.10 | 0.12 | 0.21 (2.0×) | 0.73 (7.0×) |
| go-sqlite3 | 0.26 | 0.32 | 36.6 (138×) | 38.7 (146×) |
| cobra | 0.14 | 0.24 | 0.28 (2.0×) | 0.92 (6.6×) |
| **median** | 0.14 | 0.20 | 0.58 (4.2×) | 3.73 (27×) |

A new exported function at the end of the file, which changes what other packages can use:

| Repository | golyze | golyze with published analyzers | go vet | staticcheck |
|---|---|---|---|---|
| tailscale | 0.36 | 19.2 | 151.1 (415×) | 350.0 (961×) |
| prometheus | 0.17 | 0.22 | 13.0 (75×) | 34.9 (199×) |
| containerd | 0.21 | 0.26 | 10.3 (50×) | 21.0 (101×) |
| fyne | 0.18 | 0.22 | 22.3 (127×) | 31.4 (179×) |
| golangci-lint | 0.22 | 2.31 | 8.58 (39×) | 16.3 (74×) |
| sentry-go | 0.36 | 1.58 | 3.46 (9.7×) | 6.08 (17×) |
| text | 0.11 | 0.15 | 4.88 (42×) | 9.35 (81×) |
| ebiten | 0.23 | 0.29 | 5.87 (25×) | 13.0 (56×) |
| lazygit | 0.25 | 0.33 | 16.2 (65×) | 28.4 (113×) |
| tools | 0.11 | 0.13 | 4.30 (39×) | 6.79 (62×) |
| opentelemetry-go | 0.12 | 0.14 | 8.30 (71×) | 39.1 (335×) |
| protobuf-go | 0.09 | 0.12 | 7.33 (79×) | 11.7 (126×) |
| ent | 0.10 | 0.94 | 1.72 (18×) | 3.34 (35×) |
| lo | 0.04 | 0.06 | 0.52 (12×) | 6.21 (140×) |
| sys | 0.05 | 0.06 | 0.11 (2.2×) | 0.20 (4.0×) |
| zap | 0.18 | 0.21 | 1.59 (8.9×) | 2.18 (12×) |
| wireguard-go | 0.10 | 0.43 | 0.66 (6.3×) | 1.43 (14×) |
| go-sqlite3 | 0.26 | 0.36 | 36.3 (137×) | 38.2 (145×) |
| cobra | 0.13 | 0.28 | 0.33 (2.5×) | 0.95 (7.2×) |
| **median** | 0.17 | 0.26 | 5.87 (34×) | 11.7 (67×) |

- On tailscale, the times after an edit and with nothing changed are the median of 10 runs. After 14 new exported functions, what go vet and staticcheck have the compiler write fills the disk of the runner.
- go vet and staticcheck read what the compiler writes about each package, so their time includes compiling the edited package and those that depend on it. golyze reads the source.
- The file edited in go-sqlite3 is in a package with SQLite's C code. The go command compiles that again after each edit, and go vet and staticcheck wait for it.
- A line inserted in the middle of the file takes golyze about as long as a comment at its end, except on fyne with the published analyzers (1.53).
- The target of golyze is [0.3 seconds](design.md#goals).
  - With the rules of go vet and staticcheck, these miss it after a new exported function: tailscale (0.36) and sentry-go (0.36).
  - With the published analyzers, these do: tailscale (19.2), golangci-lint (2.31), sentry-go (1.58), lazygit (0.33), ent (0.94), wireguard-go (0.43) and go-sqlite3 (0.36). The edited package of tailscale imports `context`, so contextcheck tells the packages that import it about each of its functions, and a new one has all of them checked again.

golyze's own time also depends on the edit. [The performance log](performance-log.md#where-users-wait) has the times for 234 commits, replayed as edits.

## With nothing changed

Seconds, median of 20 runs:

| Repository | golyze | golyze with published analyzers | go vet | staticcheck |
|---|---|---|---|---|
| tailscale | 0.04 | 0.08 | 2.16 (57×) | 2.57 (68×) |
| prometheus | 0.02 | 0.03 | 0.77 (42×) | 0.91 (50×) |
| containerd | 0.05 | 0.06 | 0.99 (22×) | 1.14 (25×) |
| fyne | 0.03 | 0.04 | 0.43 (15×) | 0.55 (19×) |
| golangci-lint | 0.02 | 0.02 | 0.62 (28×) | 0.69 (31×) |
| sentry-go | 0.02 | 0.03 | 0.37 (16×) | 0.43 (18×) |
| text | 0.02 | 0.02 | 0.21 (10×) | 0.28 (14×) |
| ebiten | 0.03 | 0.03 | 0.51 (18×) | 0.62 (22×) |
| lazygit | 0.04 | 0.04 | 0.33 (8.3×) | 0.47 (12×) |
| tools | 0.02 | 0.03 | 0.39 (17×) | 0.51 (23×) |
| opentelemetry-go | 0.02 | 0.02 | 0.24 (14×) | 0.46 (26×) |
| protobuf-go | 0.02 | 0.02 | 0.19 (9.1×) | 0.30 (15×) |
| ent | 0.02 | 0.02 | 0.14 (8.5×) | 0.19 (12×) |
| lo | 0.02 | 0.02 | 0.10 (6.0×) | 0.15 (8.8×) |
| sys | 0.02 | 0.01 | 0.06 (4.0×) | 0.11 (7.2×) |
| zap | 0.02 | 0.02 | 0.12 (6.3×) | 0.16 (8.6×) |
| wireguard-go | 0.02 | 0.02 | 0.09 (4.9×) | 0.13 (7.2×) |
| go-sqlite3 | 0.02 | 0.02 | 0.10 (4.6×) | 0.15 (6.8×) |
| cobra | 0.02 | 0.02 | 0.06 (3.8×) | 0.10 (6.2×) |
| **median** | 0.02 | 0.02 | 0.24 (12×) | 0.43 (21×) |

## The first run

Nothing is cached except the compiled dependencies, as on a machine that has built the repository but not checked it yet. Seconds, median of 5 runs:

| Repository | golyze | go vet | staticcheck |
|---|---|---|---|
| tailscale | 6.59 | 58.2 (8.8×) | 78.3 (12×) |
| prometheus | 3.47 | 23.0 (6.6×) | 34.2 (9.9×) |
| containerd | 2.31 | 20.2 (8.7×) | 25.1 (11×) |
| fyne | 1.87 | 10.2 (5.5×) | 13.9 (7.5×) |
| golangci-lint | 0.70 | 12.8 (18×) | 12.3 (17×) |
| sentry-go | 0.78 | 10.1 (13×) | 12.0 (15×) |
| text | 1.77 | 6.20 (3.5×) | 10.9 (6.2×) |
| ebiten | 1.46 | 8.46 (5.8×) | 10.9 (7.4×) |
| lazygit | 1.37 | 6.24 (4.6×) | 10.3 (7.5×) |
| tools | 1.05 | 6.02 (5.8×) | 8.20 (7.8×) |
| opentelemetry-go | 1.86 | 4.37 (2.4×) | 7.50 (4.0×) |
| protobuf-go | 1.02 | 3.60 (3.5×) | 5.60 (5.5×) |
| ent | 0.40 | 3.39 (8.4×) | 4.67 (12×) |
| lo | 0.44 | 2.14 (4.9×) | 4.40 (10×) |
| sys | 0.19 | 1.11 (5.8×) | 4.37 (23×) |
| zap | 0.22 | 2.61 (12×) | 3.09 (14×) |
| wireguard-go | 0.23 | 2.30 (10×) | 2.84 (13×) |
| go-sqlite3 | 0.33 | 1.53 (4.6×) | 2.31 (7.0×) |
| cobra | 0.17 | 1.00 (5.9×) | 1.62 (9.6×) |
| **median** | 1.02 | 6.02 (5.9×) | 8.20 (8.0×) |

The first run after an analyzer is added or changed takes longer, because golyze then builds itself again with it. These tables do not include that. The time is [recorded every night](../bench/README.md#published-analyzers).

## Conditions

- **Machine:** GitHub's hosted `ubuntu-24.04` runners with 4 CPUs. Each repository ran on one runner with the tools taking turns. CPU models differ between runners, so compare tools within a row, not times between rows.
- **Code:** All packages of each repository, tests included.
- **Findings:** For the rules they share, golyze reports what go vet and staticcheck report. [A nightly comparison](../bench/README.md#comparison-with-go-vet-and-staticcheck) checks that, and [the known differences](../bench/differences.yaml) have their reasons.
- **Versions:** golyze [v0.0.11](https://github.com/golyze/golyze/releases/tag/v0.0.11), the go vet of Go 1.27.5, staticcheck v0.8.2. `CGO_ENABLED=0` except where a repository needs cgo.
- **Every time that was measured:** [benchmarks.json](../internal/benchpage/benchmarks.json), with the CPU model of each repository's runner.
- **Up to date:** Once a week, that release and the code on `main` are timed on the same machine. When a time has moved by 10% or more, [this page is due for a new measurement](../bench/README.md#update-the-benchmarks-page).

To run it yourself, see the [benchmark corpus and harness](../bench/README.md). The history of measurements is in the [performance log](performance-log.md).
