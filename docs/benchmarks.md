# Benchmarks

Times on 19 open source Go repositories, from 9 to about 2,800 packages with dependencies and tests. All of them ran in [one workflow run](https://github.com/golyze/golyze/actions/runs/51032102421) on 2026-12-22.

- **CI with empty caches:** 16 to 76 times faster than golangci-lint, 38 times in geometric mean.
- **After an edit to one file:** 0.03 to 0.29 seconds.
- **With nothing changed:** 0.02 to 0.06 seconds.

## CI with empty caches

The first lint on a fresh machine, with module downloads already done. Seconds, median of 3 runs:

| Repository | golangci-lint | golyze | |
|---|---|---|---|
| tailscale | 609.1 | 8.18 | 74× |
| prometheus | 374.2 | 4.92 | 76× |
| fyne | 139.3 | 8.78 | 16× |
| containerd | 102.0 | 2.57 | 40× |
| opentelemetry-go | 61.3 | 1.90 | 32× |
| golangci-lint | 52.1 | 0.72 | 72× |
| go-sqlite3 | 46.0 | 1.05 | 44× |
| sentry-go | 44.7 | 0.71 | 63× |
| text | 42.0 | 2.68 | 16× |
| ebiten | 40.6 | 1.38 | 30× |
| ent | 37.4 | 0.67 | 56× |
| lazygit | 36.8 | 1.14 | 32× |
| tools | 34.3 | 1.20 | 29× |
| protobuf-go | 27.9 | 1.13 | 25× |
| lo | 17.8 | 0.48 | 37× |
| sys | 16.2 | 0.45 | 36× |
| zap | 12.9 | 0.28 | 47× |
| cobra | 12.5 | 0.39 | 32× |
| wireguard-go | 11.7 | 0.27 | 43× |

Both tools report the same issues on all 19 repositories when golyze [honors comments such as `//nolint`](../bench/README.md#comments-of-other-tools), which it does only for the comparison. Most of golangci-lint's time here goes into compiling dependencies, so it is much closer when a CI job restores the Go build cache.

## After an edit

golyze keeps results between runs and checks again only what an edit can affect. Each edit changes one file in the package that the most other packages import: a comment or a line added, or a new exported function. Seconds, median of 20 runs:

| Repository | No change | Comment or line | New exported function |
|---|---|---|---|
| tailscale | 0.06 | 0.27 | 0.29 |
| prometheus | 0.03 | 0.17 | 0.18 |
| fyne | 0.03 | 0.10 | 0.11 |
| containerd | 0.06 | 0.17 | 0.17 |
| opentelemetry-go | 0.03 | 0.09 | 0.10 |
| golangci-lint | 0.02 | 0.15 | 0.15 |
| go-sqlite3 | 0.02 | 0.19 | 0.19 |
| sentry-go | 0.02 | 0.21 | 0.22 |
| text | 0.03 | 0.12 | 0.13 |
| ebiten | 0.03 | 0.15 | 0.16 |
| ent | 0.03 | 0.11 | 0.11 |
| lazygit | 0.03 | 0.16 | 0.17 |
| tools | 0.03 | 0.08 | 0.08 |
| protobuf-go | 0.03 | 0.08 | 0.09 |
| lo | 0.02 | 0.04 | 0.03 |
| sys | 0.03 | 0.07 | 0.07 |
| zap | 0.02 | 0.09 | 0.15 |
| cobra | 0.03 | 0.18 | 0.18 |
| wireguard-go | 0.02 | 0.07 | 0.07 |

These edits are small. An edit that changes an API other packages use takes longer, because those packages are checked again. For a picture closer to daily work, 234 recent commits that touch a single file were replayed on the same repositories:

| Edit | Share of edits | Median | 95th percentile |
|---|---|---|---|
| Comment | 16% | 0.07 | 0.10 |
| Function body | 29% | 0.07 | 0.17 |
| Test file | 32% | 0.10 | 0.27 |
| Unexported declaration | 15% | 0.07 | 0.30 |
| Exported API | 8% | 0.12 | 0.50 |

The [performance log](performance-log.md#where-users-wait) has the details.

## guff

[guff](https://github.com/dakimura/guff) is another fast Go linter, written in Rust, that runs golangci-lint's linters. This compares the first run of each tool on a machine where the Go build cache is warm. Seconds, median of 7 runs:

| Repository | guff | golyze |
|---|---|---|
| tailscale | 8.72 | 7.97 |
| prometheus | 5.19 | 4.72 |
| fyne | 1.52 | 1.18 |
| containerd | 2.75 | 2.43 |
| opentelemetry-go | 2.06 | 1.76 |
| golangci-lint | 1.12 | 0.62 |
| go-sqlite3 | 0.28 | 0.23 |
| sentry-go | 0.97 | 0.56 |
| text | 3.78 | 2.60 |
| ebiten | 1.43 | 1.20 |
| ent | 0.81 | 0.56 |
| lazygit | 1.19 | 1.06 |
| tools | 1.21 | 1.06 |
| protobuf-go | 1.22 | 1.02 |
| lo | 0.53 | 0.39 |
| sys | 0.71 | 0.34 |
| zap | 0.30 | 0.19 |
| cobra | 0.28 | 0.24 |
| wireguard-go | 0.23 | 0.17 |

The two are close: golyze took 0.76 of guff's time in geometric mean, between 0.47 and 0.91. On other CPUs the order can change on some repositories. The number of issues they report also differs on some, so the work is not exactly the same.

## Conditions

- **Machine:** GitHub's hosted `ubuntu-24.04` runners with 4 CPUs. Each repository ran on one runner with the tools taking turns. CPU models differ between runners, so compare tools within a row, not times between rows.
- **Rules:** golangci-lint's five default linters (errcheck, govet, ineffassign, staticcheck and unused), with tests included. golyze had all five built in then. It no longer has errcheck and ineffassign.
- **Versions:** golyze [`90e046c`](https://github.com/golyze/golyze/commit/90e046c99493cac48bedc89733713809cd39c9e5), golangci-lint [`a6dc024`](https://github.com/golangci/golangci-lint/commit/a6dc024d78db02da42e6ded2fe2ec910e88322c4), guff [`e41112e`](https://github.com/dakimura/guff/commit/e41112eac6d207690728bf0f5d432d58bf52a89c), Go 1.27.5 with `CGO_ENABLED=0`.

To run it yourself, see the [benchmark corpus and harness](../bench/README.md). The history of measurements is in the [performance log](performance-log.md).
