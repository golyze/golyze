# Benchmarks

How long golyze takes on 19 open source Go repositories, from 9 to about 2,800 packages with dependencies and tests. They ran in [one workflow run](https://github.com/golyze/golyze/actions/runs/51877311728) on 2026-12-26. tailscale was measured again in [a second one](https://github.com/golyze/golyze/actions/runs/51945023384) after [a fix](https://github.com/golyze/golyze/issues/800) that made most of its edits faster with the published analyzers. That runner had a slower CPU than tailscale's first one: an AMD EPYC 7763 instead of a 9V45.

- **After an edit to one file:** 0.04 to 0.35 seconds.
- **After the same edits, with 11 published analyzers added:** 0.16 seconds in the median repository after a comment, and 0.21 after a new exported function. The slowest took 22.3.
- **With nothing changed:** 0.01 to 0.07 seconds, with or without them.

## What the columns run

| Column | Rules |
|---|---|
| golyze | The 35 rules that go vet runs by default and the 141 that staticcheck runs by default |
| golyze with published analyzers | The same, and [11 published analyzers](../bench/README.md#published-analyzers) such as errcheck, bodyclose and exhaustive, added as Go rules |
| go vet | The 35 of go vet |
| staticcheck | The 141 of staticcheck |

A run of golyze does the work of go vet and staticcheck together, so compare it with both of them, one after the other. No other tool ran the published analyzers.

## After an edit

Each edit changes one file in the package that the most other packages import. Every tool has checked the repository before the edit and then checks all of it again. Seconds, median of 20 runs.

A comment at the end of the file:

| Repository | golyze | golyze with published analyzers | go vet | staticcheck |
|---|---|---|---|---|
| tailscale | 0.32 | 0.42 | 2.38 | 28.8 |
| prometheus | 0.15 | 0.21 | 0.76 | 7.55 |
| containerd | 0.13 | 0.16 | 0.58 | 4.86 |
| golangci-lint | 0.15 | 0.22 | 0.66 | 2.90 |
| ebiten | 0.23 | 0.29 | 1.46 | 4.11 |
| lazygit | 0.25 | 0.32 | 0.87 | 6.93 |
| text | 0.11 | 0.14 | 0.45 | 5.13 |
| fyne | 0.13 | 0.16 | 0.51 | 5.73 |
| sentry-go | 0.23 | 0.30 | 1.40 | 2.45 |
| opentelemetry-go | 0.10 | 0.12 | 0.57 | 5.55 |
| tools | 0.08 | 0.10 | 0.32 | 1.76 |
| sys | 0.08 | 0.09 | 0.17 | 0.30 |
| protobuf-go | 0.08 | 0.11 | 0.29 | 3.57 |
| lo | 0.04 | 0.05 | 0.11 | 1.94 |
| ent | 0.08 | 0.10 | 0.28 | 0.97 |
| wireguard-go | 0.12 | 0.14 | 0.24 | 0.84 |
| zap | 0.12 | 0.14 | 0.54 | 0.99 |
| cobra | 0.15 | 0.28 | 0.31 | 1.01 |
| go-sqlite3 | 0.20 | 0.26 | 28.6 | 30.1 |
| **median** | 0.13 | 0.16 | 0.54 | 3.57 |

A new exported function at the end of the file, which changes what other packages can use:

| Repository | golyze | golyze with published analyzers | go vet | staticcheck |
|---|---|---|---|---|
| tailscale | 0.35 | 22.3 | 152.5 | 353.4 |
| prometheus | 0.17 | 0.21 | 12.8 | 34.2 |
| containerd | 0.14 | 0.17 | 6.49 | 13.6 |
| golangci-lint | 0.17 | 1.87 | 6.54 | 12.5 |
| ebiten | 0.24 | 0.30 | 6.05 | 13.5 |
| lazygit | 0.25 | 0.33 | 17.9 | 30.8 |
| text | 0.11 | 0.14 | 4.81 | 9.26 |
| fyne | 0.14 | 0.17 | 15.9 | 22.6 |
| sentry-go | 0.23 | 0.93 | 2.33 | 4.01 |
| opentelemetry-go | 0.11 | 0.13 | 8.45 | 39.7 |
| tools | 0.09 | 0.11 | 3.47 | 5.56 |
| sys | 0.08 | 0.09 | 0.18 | 0.33 |
| protobuf-go | 0.09 | 0.11 | 7.24 | 11.6 |
| lo | 0.04 | 0.05 | 0.50 | 6.15 |
| ent | 0.08 | 0.73 | 1.57 | 3.00 |
| wireguard-go | 0.12 | 0.48 | 0.76 | 1.65 |
| zap | 0.18 | 0.20 | 1.52 | 2.10 |
| cobra | 0.15 | 0.33 | 0.38 | 1.09 |
| go-sqlite3 | 0.20 | 0.28 | 29.7 | 31.0 |
| **median** | 0.14 | 0.21 | 6.05 | 11.6 |

- On tailscale, the times after an edit and with nothing changed are the median of 10 runs. After 14 new exported functions, what go vet and staticcheck have the compiler write fills the disk of the runner.
- go vet and staticcheck read what the compiler writes about each package, so their time includes compiling the edited package and those that depend on it. golyze reads the source.
- The file edited in go-sqlite3 is in a package with SQLite's C code. The go command compiles that again after each edit, and go vet and staticcheck wait for it.
- A line inserted in the middle of the file takes as long as a comment at its end, with one exception: with the published analyzers, fyne takes 1.17 seconds.
- The target of golyze is [0.3 seconds](design.md#goals). The rules of go vet and staticcheck meet it in every repository here but tailscale, which met it with 0.20 and 0.23 seconds on the faster CPU of the first run. The published analyzers miss it in some, mostly after a new exported function. tailscale is far above it then: the edited package imports `context`, so contextcheck tells the packages that import it about each of its functions, and a new one has all of them checked again.

golyze's own time also depends on the edit. [The performance log](performance-log.md#where-users-wait) has the times for 234 commits, replayed as edits.

## With nothing changed

Seconds, median of 20 runs:

| Repository | golyze | golyze with published analyzers | go vet | staticcheck |
|---|---|---|---|---|
| tailscale | 0.04 | 0.07 | 2.18 | 2.61 |
| prometheus | 0.02 | 0.03 | 0.77 | 0.91 |
| containerd | 0.03 | 0.03 | 0.59 | 0.72 |
| golangci-lint | 0.02 | 0.02 | 0.49 | 0.53 |
| ebiten | 0.03 | 0.03 | 0.50 | 0.60 |
| lazygit | 0.05 | 0.05 | 0.42 | 0.57 |
| text | 0.02 | 0.02 | 0.22 | 0.29 |
| fyne | 0.02 | 0.03 | 0.28 | 0.37 |
| sentry-go | 0.02 | 0.02 | 0.25 | 0.30 |
| opentelemetry-go | 0.02 | 0.02 | 0.24 | 0.45 |
| tools | 0.02 | 0.02 | 0.28 | 0.39 |
| sys | 0.02 | 0.02 | 0.10 | 0.18 |
| protobuf-go | 0.02 | 0.02 | 0.18 | 0.29 |
| lo | 0.02 | 0.02 | 0.10 | 0.15 |
| ent | 0.02 | 0.01 | 0.14 | 0.18 |
| wireguard-go | 0.02 | 0.02 | 0.10 | 0.14 |
| zap | 0.02 | 0.02 | 0.12 | 0.16 |
| cobra | 0.02 | 0.02 | 0.07 | 0.11 |
| go-sqlite3 | 0.02 | 0.02 | 0.08 | 0.12 |
| **median** | 0.02 | 0.02 | 0.24 | 0.30 |

## The first run

Nothing is cached except the compiled dependencies, as on a machine that has built the repository but not checked it yet. Seconds, median of 5 runs:

| Repository | golyze | go vet | staticcheck |
|---|---|---|---|
| tailscale | 6.88 | 59.9 | 79.8 |
| prometheus | 3.47 | 22.6 | 33.7 |
| containerd | 1.73 | 12.1 | 16.4 |
| golangci-lint | 0.67 | 11.3 | 11.5 |
| ebiten | 1.59 | 8.74 | 11.4 |
| lazygit | 1.43 | 7.45 | 11.2 |
| text | 1.83 | 6.12 | 10.7 |
| fyne | 1.35 | 7.11 | 10.3 |
| sentry-go | 0.51 | 6.67 | 7.91 |
| opentelemetry-go | 1.89 | 4.31 | 7.35 |
| tools | 1.04 | 4.62 | 6.98 |
| sys | 0.33 | 1.91 | 6.87 |
| protobuf-go | 1.03 | 3.52 | 5.41 |
| lo | 0.47 | 2.20 | 4.48 |
| ent | 0.33 | 3.34 | 4.25 |
| wireguard-go | 0.26 | 2.67 | 3.32 |
| zap | 0.21 | 2.44 | 3.04 |
| cobra | 0.19 | 1.14 | 1.85 |
| go-sqlite3 | 0.25 | 1.12 | 1.73 |
| **median** | 1.03 | 4.62 | 7.35 |

The first run after an analyzer is added or changed takes longer, because golyze then builds itself again with it. These tables do not include that. The time is [recorded every night](../bench/README.md#published-analyzers).

## Conditions

- **Machine:** GitHub's hosted `ubuntu-24.04` runners with 4 CPUs. Each repository ran on one runner with the tools taking turns. CPU models differ between runners, so compare tools within a row, not times between rows.
- **Code:** All packages of each repository, tests included.
- **Findings:** For the rules they share, golyze reports what go vet and staticcheck report. [A nightly comparison](../bench/README.md#comparison-with-go-vet-and-staticcheck) checks that, and [the known differences](../bench/differences.yaml) have their reasons.
- **Versions:** golyze [`d6936d5`](https://github.com/golyze/golyze/commit/d6936d5), and [`bfb17f9`](https://github.com/golyze/golyze/commit/bfb17f9) for tailscale, the go vet of Go 1.27.5, staticcheck v0.8.2. `CGO_ENABLED=0` except where a repository needs cgo.

To run it yourself, see the [benchmark corpus and harness](../bench/README.md). The history of measurements is in the [performance log](performance-log.md).
