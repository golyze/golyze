# Benchmark corpus

Real Go repositories, pinned to commits, that golyze is measured against during development. [`corpus.json`](corpus.json) pins everything a run depends on: each repository with its commit, groups, and the reason it is in the corpus; the Go version and environment; the golangci-lint and guff revisions; and the input shapes the corpus must cover.

```sh
go run ./bench tools                          # build golangci-lint and guff at the pinned revisions
go run ./bench fetch  -group speed-short      # clone and download modules
go run ./bench admit  -group speed,diag       # check the admission rules
go run ./bench shapes                         # check shape coverage
go run ./bench measure -group speed-short     # time the tools; prints Markdown tables
go run ./bench report -run .bench/results/measure-<timestamp>
go run ./bench compat                         # compare golyze with golangci-lint on the fixtures
```

Clones, caches, tool builds, and results go to `.bench/` (or `$GOLYZE_BENCH_DIR`), which is not version-controlled. `GOLYZE_BENCH_GOLANGCI_LINT` and `GOLYZE_BENCH_GUFF` point at prebuilt binaries instead of the ones `tools` builds.

## Development loop

Fast iterations matter more than exhaustive ones, so checks are tiered by cost and nothing is repeated whose inputs did not change.

| When | What | Budget |
|---|---|---|
| Every change to the core | golyze only, `speed-short`, `dev-cold`, `warm`, and `edit-append`, all cores, 3 samples | about 1 minute |
| Before a design decision or a target change | golyze only, `speed`, every scenario, all cores and 2 cores | minutes |
| When a pin changes (corpus, Go, golangci-lint, guff) | `admit`, `shapes`, and the golangci-lint and guff baseline | once per change |

- golangci-lint and guff are measured once per pinned revision and machine, and their results are kept as the baseline. Re-measuring them on every change would spend most of the loop on numbers that cannot move.
- `admit` remembers what each result depended on (the repository pin and settings, the Go version and environment, the golangci-lint revision, the fixed rules) and rechecks only repositories where one of those changed. It checks repositories in parallel, since it judges correctness and not speed. `-force` rechecks everything.
- Timing runs stay serial: two timed runs at once would measure each other.
- To compare two golyze builds, add `golyze-base` to `-tools` and point `GOLYZE_BENCH_GOLYZE_BASE` at the other binary. Its samples are interleaved with golyze's, so drift in the machine's speed during a run, which separate runs minutes apart do not cancel, falls on both alike.

## Groups

| Group | Purpose | Run |
|---|---|---|
| `speed-short` | Speed, small enough to run on every change | Every change to the core |
| `speed` | Speed, the full set that decisions rest on | Before a design decision or a target change |
| `stretch` | Speed at kubernetes scale | By hand |
| `diag` | Diagnostics compared with golangci-lint under each repository's own configuration | By tier, once golyze produces diagnostics |

Speed groups use the fixed rule set in [`golangci-default.yml`](golangci-default.yml) (golangci-lint's five default linters, tests included), the set the time targets in [docs/design.md](../docs/design.md#goals) are stated for. The `diag` group uses each repository's own golangci-lint configuration, so it tests configurations people actually run.

## Admission

A repository stays in a group only while `admit` shows that:

- `go list -deps -test` reports no package errors under the pinned toolchain and environment;
- golangci-lint with the fixed rule set exits cleanly and reports no type errors, so the run is not a single type-check failure that measures nothing;
- for `diag`, golangci-lint also runs cleanly with the repository's own configuration.

A repository that fails moves to `excluded` in `corpus.json` with the reason `admit` reported.

## Shapes

`shapes` fails when a required input shape (generics, cgo, `vendor/`, `go.work`, generated code, very large files and packages, build constraints, external tests, assembly, `go:linkname`, embed, a large dependency closure) has no admitted repository in its group above the threshold. Dropping or re-pinning a repository cannot silently lose coverage.

## Measurement

The tool was called golt until 2026-12-20. The baselines recorded before then, and the run names they cite (`golt-speed-N`), keep that name; the tool names in the harness (`golyze`, `golyze-base`) and its environment variables (`GOLYZE_BENCH_*`) use the current one.

Each sample records wall time, CPU time (user and system, including the `go list` and compiler processes a tool waits for), and peak memory. Samples of the compared tools are interleaved and their order rotates, so drift does not favor one tool.

| Scenario | Go build cache | Tool cache | Change |
|---|---|---|---|
| `ci-cold` | empty | empty | none |
| `dev-cold` | warm | empty | none |
| `warm` | warm | warm | none |
| `edit-append` | warm | warm | a comment appended to the most-imported own file |
| `edit-shift` | warm | warm | a line inserted mid-file in that file, shifting later declarations |

- Cold is split in two because golangci-lint asks `go list` for export data, which compiles every dependency when the Go build cache is empty. The two differ by an order of magnitude for golangci-lint and hardly at all for a tool that type-checks from source.
- A warm Go build cache holds what `go list -deps -test -export` leaves in it, for every tool set: export data, and the output of cgo's step for the C compiler of the environment. Warming without `-export` left cgo's output out, and golyze then ran the cgo tool in every dev-cold sample (go-sqlite3 0.73s instead of 0.27s, fyne 6.0s instead of 1.0s).
- Module downloads are never timed: `fetch` downloads them and measurements run with `GOPROXY=off`.
- The OS page cache is not dropped between samples (that needs root on macOS). Every scenario reads source files from memory.
- `-procs 2` limits both tools to two cores (`GOMAXPROCS`, `-j`, and `RAYON_NUM_THREADS` for guff). It approximates a small CI runner; it does not reproduce one.
- Each table shows the median with a 95% bootstrap interval and a noise figure: the difference between the medians of odd and even samples, as a fraction of the median (an A/A' estimate). A difference smaller than the noise is not a result.
- The speedup over golangci-lint is a result to report, not a pass/fail gate.

## Compatibility fixtures

Each directory under [`compat`](compat) is a small module with its own golangci-lint configuration that reproduces a difference once found between golyze and golangci-lint, such as `generated: lax`, `//line` directives, or the copies go list makes for a PGO profile. `go run ./bench compat` runs both tools on every fixture the way `diff -own` runs a repository's own configuration, and fails unless they agree at both stages with at least one issue. Fixtures stand in for the repositories where a difference was found, so those repositories are not used to tune golyze; golyze's own tests read the same fixtures.

## CI

The Bench workflow ([`.github/workflows/bench.yaml`](../.github/workflows/bench.yaml)) times golyze at a head commit against golyze at a base commit, `golyze` against `golyze-base`, on GitHub's standard runners.

| Trigger | Group | Head and base |
|---|---|---|
| Pull request | `speed-short` | the merge commit against the base branch |
| Nightly | `speed` | main against main a day earlier (an A/A run when nothing merged) |
| Manual | any, or chosen repositories | any two commits |

- Each repository runs in its own job, both builds interleaved on that runner; the last job runs `benchstat` over all of them and `bench judge` on its CSV output. Absolute times are never compared: three runs of the same job got three CPU models (AMD EPYC 9V74, Intel Xeon Platinum 8573C, AMD EPYC 7763), and the same scenarios' geometric mean moved from 232ms to 293ms between them.
- A row counts as changed when benchstat finds it significant (p < 0.05) and it moved by at least 3% (`-threshold`). In A/A runs benchstat finds about one row in 27 significant (8 of 216), each by at most 2.2%, so significance alone would flag a row in most pull requests.
- A row slower in wall time fails the run; CPU-time rows are reported only. The rows flagged without a cause so far were all CPU time (+3.3% on protobuf-go twice, once under a change that only slept), and some changes spend CPU time to cut wall time.
- To accept a slower row, add the `bench-accept` label to the pull request and re-run the failed jobs: the judgment reads the label when it runs, so nothing is measured again.
- A manual run needs at least 6 samples: with 5, benchstat gives no interval (`± ∞`) and finds nothing significant.

A/A runs on 2026-12-20, `speed-short`, all four scenarios, 10 samples, three runs per runner. The minimum detectable effect is 3.96 × CV / √n (two-sided α = 0.05, power 0.8), with a robust CV from the median absolute deviation.

| Runner | Minimum detectable effect, wall time (median over cells, by scenario) | Same, CPU time | Ratio golyze / golyze-base across three runs |
|---|---|---|---|
| ubuntu-24.04 (4 cores) | 1.5% (dev-cold) to 2.3% (warm); worst cell 4.3% (go-sqlite3 ci-cold) | 1.0% to 2.1%; worst 5.2% (go-sqlite3 dev-cold) | geomean within ±0.5% |
| macos-15 (3 cores) | 11.5% to 16.3%; worst 27.1% | | geomean within +1.5% |

Hardware counters (`perf stat -e instructions:u`) are not available on the Linux runners ("event is not supported"), so CI measures wall and CPU time only.
