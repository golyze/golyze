# Benchmark corpus

Real Go repositories, pinned to commits, that golyze is measured against during development. [`corpus.json`](corpus.json) pins everything a run depends on: each repository with its commit, groups, and the reason it is in the corpus; the Go version and environment; and the input shapes the corpus must cover. The tools it is compared with, go vet and staticcheck, have the versions of the pinned Go release and of golyze's `go.mod`.

```sh
go run ./bench fetch  -group speed-short      # clone and download modules
go run ./bench admit  -group speed,diag       # check the admission rules
go run ./bench shapes                         # check shape coverage
go run ./bench measure -group speed-short     # time the tools; prints Markdown tables
go run ./bench report -run .bench/results/measure-<timestamp>
go run ./bench diff -group speed-short        # compare the findings with go vet's and staticcheck's
```

Clones, caches, tool builds, and results go to `.bench/` (or `$GOLYZE_BENCH_DIR`), which is not version-controlled. Every command builds the tools that it runs. `GOLYZE_BENCH_GOLYZE`, `GOLYZE_BENCH_STATICCHECK` and the like point at prebuilt binaries instead.

## Development loop

Fast iterations matter more than exhaustive ones, so checks are tiered by cost and nothing is repeated whose inputs did not change.

| When | What | Budget |
|---|---|---|
| Every change to the core | golyze only, `speed-short`, `dev-cold`, `warm`, and `edit-append`, all cores, 3 samples | about 1 minute |
| Before a design decision or a target change | golyze only, `speed`, every scenario, all cores and 2 cores | minutes |
| When a pin changes (corpus, Go) | `admit` and `shapes` | once per change |
| After a change to how golyze loads code or runs the linters | `diff` on `speed-short` | about 1 minute |

- `admit` remembers what each result depended on (the repository pin and settings, the Go version and environment) and rechecks only repositories where one of those changed. It checks repositories in parallel, since it judges correctness and not speed. `-force` rechecks everything.
- Timing runs stay serial: two timed runs at once would measure each other.
- To compare two golyze builds, add `golyze-base` to `-tools` and point `GOLYZE_BENCH_GOLYZE_BASE` at the other binary. Its samples are interleaved with golyze's, so drift in the machine's speed during a run, which separate runs minutes apart do not cancel, falls on both alike.

## Groups

| Group | Purpose | Run |
|---|---|---|
| `speed-short` | Speed, small enough to run on every change | Every change to the core |
| `speed` | Speed, the full set that decisions rest on | Before a design decision or a target change |
| `stretch` | Speed at kubernetes scale | Every night by the Bench workflow, cold only, and by hand |
| `diag` | What golyze finds, next to go vet and staticcheck, and on `main` before and after an update of a linter | Every night by the Nightly differences and Nightly findings workflows |
| `updates` | What golyze finds before and after an update of a linter | By the Linter updates check, or by hand with `go run ./bench findings` |

Speed groups use the fixed rule set in [`golyze-default.yaml`](golyze-default.yaml): the rules that go vet and staticcheck run without a configuration, tests included. It is the set the time targets in [docs/design.md](../docs/design.md#goals) are stated for. The set changed twice on 2026-12-26, so baselines from before then are not comparable: it had `errcheck` and `ineffassign`, which golyze no longer has built in, and rules that golangci-lint turns on.

## Admission

A repository stays in a group only while `admit` shows that:

- `go list -deps -test` reports no package errors under the pinned toolchain and environment;
- `go vet` type-checks every package, so the run is not a single type-check failure that measures nothing.

A repository that fails moves to `excluded` in `corpus.json` with the reason that `admit` or `diff` reported.

`without` of a repository names linters that `findings` leaves out there, because they fail in it, each with the reason.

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
| `edit-shift` | warm | warm | a comment inserted mid-file in that file, above a declaration and its doc comment, shifting later declarations |
| `edit-api` | warm | warm | a documented exported function appended to that file: the package's API changes, so its importers are checked again (no Goals bound) |
| `published-dev-cold`, `published-warm`, `published-edit-append`, `published-edit-shift`, `published-edit-api` | warm | as without `published-` | as without `published-`, with [published analyzers](#published-analyzers) as Go rules |

- The edits are saved as Claude Code and many editors save: written to a temporary file in the same directory and renamed over the original. The rename changes the directory's modification time, which an in-place write does not. Before golyze checked a changed directory's names, such a save made golyze run `go list` again (lazygit: 239ms against 80ms locally).

- Cold is split in two because go vet and staticcheck need export data, for which the go command compiles every dependency when the Go build cache is empty. golyze type-checks from source, so the two hardly differ for it.
- go vet keeps its results in the Go build cache, next to the compiled dependencies. To empty only its results, the harness gives `-printf.funcs` a name that no code has, another one each time. go vet then checks again and compiles nothing.
- A warm Go build cache holds what `go list -deps -test -export` leaves in it: export data, and the output of cgo's step for the C compiler of the environment. Warming without `-export` left cgo's output out, and golyze then ran the cgo tool in every dev-cold sample (go-sqlite3 0.73s instead of 0.27s, fyne 6.0s instead of 1.0s).
- `-export` is left out when only golyze is measured on a repository without cgo, because golyze reads no export data. That saves 10 to 45 seconds per repository on GitHub's runners. In 426 A/A comparisons of `edit-append` each way, on the eight `speed-short` repositories without cgo, 14 rows were flagged with `-export` and 10 without (Fisher's exact test, p = 0.54).
- A scenario with a warm tool cache takes over the cache that the scenario before it left, and runs each tool once, untimed, before its samples. Only a change of the configuration, a failed sample or `ci-cold` empties the cache first.
- Module downloads are never timed: `fetch` downloads them and measurements run with `GOPROXY=off`.
- The OS page cache is not dropped between samples (that needs root on macOS). Every scenario reads source files from memory.
- `-procs 2` limits the tools to two cores (`GOMAXPROCS`, `-j`, and `-p` for go vet). It approximates a small CI runner; it does not reproduce one.
- Each table shows the median with a 95% bootstrap interval and a noise figure: the difference between the medians of odd and even samples, as a fraction of the median (an A/A' estimate). A difference smaller than the noise is not a result.
- The time next to go vet and staticcheck is a result to report, not a pass/fail gate.

## Published analyzers

[`published`](published) is a configuration with 11 published analyzers as Go rules on top of the fixed rule set, as a repository that adopts them has it. What decides how fast an edit is differs between them: some use facts, some build SSA, and some look further than the source of the package they check. The scenarios `published-*` run it. The time after an edit there has a target in [docs/design.md](../docs/design.md#goals).

- golyze builds itself again with such rules, and `go run ./bench published` keeps the result in a directory. Without `GOLYZE_BENCH_GOLYZE_PUBLISHED` and `GOLYZE_BENCH_GOLYZE_BASE_PUBLISHED`, which name such directories, a measurement makes them first. The scenarios start the built golyze directly, which leaves out one process start.
- golyze and golyze-base are built with the same analyzers, those of the checkout that runs the harness.
- `go run ./bench cold -run <dir>` compares `published-dev-cold` with `dev-cold` in a run: the ratio, which has a target in the same place, and the peak memory. Only the nightly run of the Bench workflow measures it, not pull requests.
- `measure -recommended` takes `golyze:recommended` in place of the fixed rule set, with and without the analyzers.
- `cachecheck` and `replay` take `-published` to compare cached results with uncached ones under these rules.
- `diff -published` compares what they find in golyze with what the same analyzers find as a `go vet` tool. See [below](#comparison-with-go-vet-and-staticcheck).
- `go run ./bench buildtime` times the build itself for golyze and golyze-base, with an empty Go build cache and again with a warm one. It fails when golyze takes over 1.25 times as long. The Bench workflow runs it every night and by hand, not on pull requests: the wait comes once, not after every edit.

## Replaying history

`go run ./bench replay` replays the newest `-replay-commits` (default 20) real commits of each repository that changed exactly one own `.go` file (status `M`, not generated) to the file's content at HEAD, so the edit applies to today's tree. A shallow clone is deepened by 300 commits at a time, up to 3000, until there are enough; HEAD does not move.

- Each edit is classified by parsing both versions: `test` (a `_test.go` file), `comment` (the tokens without comments are equal), `api` (an exported name was added or removed, or a declaration that introduces one changed as printed without its doc comment and body; an exported type counts whole, unexported fields included), `unexported` (any other declaration or import changed), and `body` (only function bodies changed).
- For each edit the harness empties golyze's cache, saves the file as it was before the commit and runs golyze (not timed), saves the file after it and runs golyze again (timed: the latency an agent would see), then runs golyze on an empty cache and compares the issues. The before state may not compile; its issues must still match. The state after each edit is that of HEAD, so a cache kept from one edit to the next would have what the timed run is there to compute.
- The output is `replay/samples.jsonl` in the run directory (`-run`) and Markdown on stdout: p50, p95 and maximum of the cached run's wall time per kind, the share of each kind, the same per repository, and the mismatches. The command fails on any mismatch. The file is restored to HEAD afterwards.
- The report also counts the packages that golyze computed after the edits, those of them that had an entry in the cache which no longer held, and those for which computing again changed nothing: neither the API, the facts nor the issues. It splits the time of each run into its phases, and gives the reasons why golyze listed the packages again. It reads them from what golyze logs with `-v` and `GOLYZE_DEBUG_CACHE`, so a golyze from before that log counts none.
- With `-replay-base`, golyze-base (`GOLYZE_BENCH_GOLYZE_BASE`) is timed on the same edits with a cache of its own, the two alternating which goes first, and the tables add its p50 and p95 and golyze's over them. Only one machine's times compare: runners of separate jobs differ in CPU model. In the Bench tools workflow, the `base` input builds golyze-base.
- The Bench tools workflow runs it with `mode: replay`.

## Comparison with go vet and staticcheck

golyze runs the analyzers of go vet and staticcheck in its own way: it loads and type-checks the code itself, shares work between analyzers, and changes some of them for speed. `diff` checks that they still find the same. For every rule that golyze shares with one of the two, also those that are off by default, it compares:

- golyze's findings, with the related information in their notes
- those of staticcheck as released, at the version in `go.mod`
- those of go vet with [`vettool`](vettool), a program with the `golang.org/x/tools` analyzers at the version in `go.mod`. The ones that ship with Go can be older, and a difference between two versions would look like a bug in golyze.

A finding has to agree in rule, file, line and text. The comparison knows how the output of the tools differs:

- **Generated files:** golyze reports nothing in generated Go files, nor in a template that a `//line` directive names. `ST1000`, for one, differed only there. The table counts what the others find there.
- **`QF` rules:** the `staticcheck` command runs them only with `-debug.run-quickfix-analyzers`, a flag for its developers. `diff` sets it.
- **Related information:** `diff` takes a place that a finding refers to, such as the other import of `ST1019`, for a finding of its own. One in another file gets the line of the finding, and one on the line of its finding is left out, since golyze does not show it.
- **Comments:** staticcheck honors `//lint:ignore` and golyze does not. `diff` changes these comments in the clone while the tools run, since staticcheck has no option that shows all they hide.

With `-published`, `diff` compares the [published analyzers](#published-analyzers) instead: as Go rules in golyze, and built into a tool for `go vet`. This is for use by hand, before a change of how golyze computes the facts of Go rules. One difference is known: `go vet` has no facts about a package that the checked one does not import itself. So exhaustive misses there a `switch` over an alias of an enum from such a package, and golyze reports it. `differences.yaml` is not read.

Any other difference is a bug, or needs a reason in [`differences.yaml`](differences.yaml). The [nightly comparison](../CONTRIBUTING.md#the-comparison-with-go-vet-and-staticcheck) runs `diff` on the groups `speed` and `diag`.

`versions` shows what a new version of the rules changes, before golyze has it. It builds staticcheck or `vettool` twice, with the module at `-from` and at `-to`, and writes the findings that only one of the two has:

```sh
go run ./bench versions -group speed-short -module golang.org/x/tools \
  -from v0.53.0 -to v0.54.0 -out findings.json
```

The [daily check of the copies](../CONTRIBUTING.md#the-daily-check-of-the-copies) uses it. A version that cannot read what the pinned Go release compiles, such as staticcheck v0.8.1, gives an error instead.

## CI

The Bench workflow ([`.github/workflows/bench.yaml`](../.github/workflows/bench.yaml)) times golyze at a head commit against golyze at a base commit, `golyze` against `golyze-base`, on GitHub's standard runners. On a pull request, [`pull-request.yaml`](../.github/workflows/pull-request.yaml) calls it, and its jobs belong to that run.

| Trigger | Group | Head and base |
|---|---|---|
| Pull request | `speed-short` | the merge commit against the base branch |
| Nightly | `speed`, and `stretch` cold with `golyze:recommended` | main against main at the last night that measured everything (an A/A run when nothing merged) |
| Weekly, by [`benchmarks-page.yaml`](../.github/workflows/benchmarks-page.yaml) | `speed` | main against the release on [the benchmarks page](#update-the-benchmarks-page), without a verdict |
| Manual | any, or chosen repositories | any two commits |

- A pull request is measured by one job, which also builds both golyze binaries. A run that has more to measure uses a job for each part, which `JOBS` in `bench.yaml` lists, and one that puts them together; a repository that `JOBS` does not name is a part of its own. All pull requests share the 20 jobs that GitHub runs at once, so a job more is a job that another one waits for. All samples of a row come from one runner, with both builds interleaved. Absolute times are never compared: three runs of the same job got three CPU models (AMD EPYC 9V74, Intel Xeon Platinum 8573C, AMD EPYC 7763), and the same scenarios' geometric mean moved from 232ms to 293ms between them.
- A pull request whose golyze is the same file at the head and at the base is not measured, since it cannot be slower. That holds for changes of tests, documents and other workflows: 18 of the last 40 commits on `main` before this rule. A change of the workflow, its actions or of anything in `bench` but Markdown is measured all the same, as are nightly and manual runs.
- Pull requests measure `dev-cold`, `warm`, `edit-append`, `edit-api`, `published-warm`, `published-edit-append` and `published-edit-api`, 63 rows a run. A row is a scenario on a repository. The nightly run has two more, which pull requests measured until 2026-12-31, 81 rows a run. They took a third of the time of the samples and add little to the others:
  - `published-edit-shift` takes as long as `published-edit-append`: 0.94 to 1.07 times on every repository in seven runs, median 1.00.
  - `ci-cold` is `dev-cold` plus what `go list` and cgo do without the Go build cache. On text, lazygit and protobuf-go, the slowest repositories, that is 2 to 4%. On go-sqlite3 the C compiler makes it 2.7 times, so only the nightly run notices a slowdown of golyze's cgo step without that cache.
- `bench gate` goes over the rows again and again, each time only over those that still look slower in wall time:

  | Samples of either build | 4 | 8 | 16 | 32 | 64 | 128 |
  |---|---|---|---|---|---|---|
  | A row passes when golyze is slower by less than | 1% | 1.5% | 2% | 2% | 2% | 2% |
  | The run fails at once with this many rows left | 60 | 32 | 16 | 6 | 4 | |

  The slowdown is that of the median over all samples of the row so far. A row fails the run when it is still slower after 128 samples (64 in the cold scenarios, which take longest and have half the noise), or by 12% or more after 32. Then nothing further is measured. CPU time is only reported: some changes spend it to cut wall time.
- When golyze fails on a repository, the run fails, and the scenarios that it does not fail in are measured all the same. So are the other repositories.
- An edit scenario edits the file again for every sample, on top of the edit before, so a sample needs no run on the original file in between, as `bench measure` makes one.
- Why it is done this way (pull request runs of 2026-12-25 to 2026-12-30, their samples judged again):
  - Until 2026-12-30 every row got 10 samples, and one that was significantly slower 10 more. Of 336 runs that hardly changed golyze (the median of all rows moved by under 0.5%, and none by 12%), 28 failed, or 8%, nearly all on a single row. At least one of those had a real slowdown.
  - They failed on noise. The 170 rows that were measured again were 4.4% slower the first time and 0.0% (± 0.3) the second time. Two such failures, #1294 and #1301, were measured again on eight runners each, 60 samples of either binary per row and runner. The rows that had failed by 3 to 4% differed by -0.1% ± 0.8 (#1294, cobra `edit-api`), -0.1% ± 1.1 and +0.5% ± 0.5 (#1301, text `edit-append` and `edit-api`). Neither copies of a binary, nor the length of its path, nor another layout of its functions (`-ldflags=-randlayout`) moved the head against the base.
  - Up to four more rounds of 10 samples (#1309) settled that, on five runners. Most samples went to rows that a few would have cleared, so the looks above need fewer in all, and give more to the rows in doubt.
  - The looks were chosen on half of the runs without a slowdown, split by branch, and these rates are from the other half. A slowdown is golyze's wall times multiplied, and samples past those that a run took come from other runs of the same row:

    | | Up to four more rounds | Looks |
    |---|---|---|
    | Runs without a slowdown that fail | 0.9% | 0.2% |
    | The same with 0.35% of noise that lasts through a job | 2.0% | 1.2% |
    | One row 2% slower fails | 15% | 22% |
    | One row 3% slower fails | 52% | 68% |
    | One row 5% slower fails | 82% | 91% |
    | Every row 2% slower fails | 100% | 100% |
    | Time of the samples in all jobs, mean per run | 395s | 234s |

  - 60 samples of either copy in one job varied as if there were little or no noise that lasts through a job (0.2 to 0.4%, at most 0.6%).
  - The `head_delay` input adds a fraction of every head run's wall time to it, to check on the runners that a slowdown fails the run. On 2026-12-30 one with a delay of 3% failed after 4 samples, with 71 of 81 rows left. Two A/A runs passed, with 22 and 30 rows left after 4 samples, and none after 32.
- **Duration.** With 81 rows the job took 5.5 to 8 minutes, depending on the CPU of the runner; without the two scenarios it took 3.7 to 5.7 in five runs. It takes about a minute more until a run on `main` has saved the cache for a new `corpus.json`. Building golyze takes 45 seconds of that. Before, seven jobs took 9 minutes from the start of the run to the verdict (median of 53 runs of 2026-12-25 to 2026-12-30), most of it waiting for runners, and 14 minutes of runner time.
- When a sample fails, the run fails, and re-running the failed jobs measures again. The `bench-accept` label does not change that.
- To accept a slower row, add the `bench-accept` label to the pull request and then re-run the failed jobs, which accepts what the attempt before measured. The first attempt of a run ignores the label, and a label from before the run was created does not count, because it accepted an earlier commit; remove it and add it again.
- On a pull request, the `automerge-gate/all-passed` check, which sums up every check, runs again after any of these re-runs.

A/A runs on 2026-12-20, `speed-short`, all four scenarios, 10 samples, three runs per runner. The minimum detectable effect is 3.96 × CV / √n (two-sided α = 0.05, power 0.8), with a robust CV from the median absolute deviation.

| Runner | Minimum detectable effect, wall time (median over cells, by scenario) | Same, CPU time | Ratio golyze / golyze-base across three runs |
|---|---|---|---|
| ubuntu-24.04 (4 cores) | 1.5% (dev-cold) to 2.3% (warm); worst cell 4.3% (go-sqlite3 ci-cold) | 1.0% to 2.1%; worst 5.2% (go-sqlite3 dev-cold) | geomean within ±0.5% |
| macos-15 (3 cores) | 11.5% to 16.3%; worst 27.1% | | geomean within +1.5% |

Hardware counters (`perf stat -e instructions:u`) are not available on the Linux runners ("event is not supported"), so CI measures wall and CPU time only.

### golyze next to go vet and staticcheck

The Bench tools workflow ([`.github/workflows/bench-tools.yaml`](../.github/workflows/bench-tools.yaml)) times golyze, go vet and staticcheck for the numbers in [docs/benchmarks.md](../docs/benchmarks.md). go vet and staticcheck each run their own part of the fixed rule set, and golyze runs both parts at once. It runs on manual dispatch and on pull requests that change it. No other pull request waits for it.

- Each repository runs in its own job with the tools interleaved: `dev-cold` with 5 samples, and `warm`, `edit-append`, `edit-shift` and `edit-api` with 20. golyze alone runs the same with the [published analyzers](#published-analyzers), 20 samples. tailscale gets 10 instead of 20, because its edits fill the disk of the runner.
- The dependencies are compiled before every measurement, as they are where someone works on the code. `ci-cold` would measure mostly the compiler for go vet and staticcheck.
- The summary prints `bench times`, the median of each tool in seconds, and `bench latency`, golyze's p50, p95 and maximum with the p95 judged against [the Goals](../docs/design.md#goals), and per CPU model the worst p95 over its bound. Each job also keeps the runner's `lscpu` and `lscpu -e`.
- Jobs get runners with different CPU models, so compare the tools within a row and not the rows with each other.
- The `cpus` input runs every measured process under `taskset -c`, as a smaller machine would. The runners have four logical CPUs on two cores, so `0,1` is one core with both of its threads if `lscpu -e` lists them on one core.

Until 2026-12-26 the workflow timed golyze against guff and golangci-lint. [The performance log](../docs/performance-log.md) and [baseline](baseline) keep those results.

#### Update the benchmarks page

[docs/benchmarks.md](../docs/benchmarks.md) shows a release of golyze. It is written from [`internal/benchpage`](../internal/benchpage), which holds every time that was measured and the text around them. The times are updated by hand, because seconds differ with the CPU of the runner: between two of seven runs of the same commit, three quarters of the cold times differed by over 10%.

[A weekly workflow](../.github/workflows/benchmarks-page.yaml) says when it is time. It runs the release on the page and `main` on the same machine, and keeps an issue open while one of these holds:

- A time of golyze on the page has moved by 10% or more, the median of at least 16 samples of either build. One that looks slower gets more samples, as [on pull requests](#ci).
- The page has another version of Go than `corpus.json`, or of staticcheck than `go.mod`.

It does not notice when go vet or staticcheck got faster or slower with the same version, or when `corpus.json` pins another commit of a repository. A repository that could not be measured is listed in an issue of its own.

To measure again:

1. Run the workflow on a release. It takes about 3 hours, nearly all of it for tailscale, and 9 hours of runner time:

   ```sh
   gh workflow run bench-tools.yaml -f head=v0.1.0
   ```

2. Take the times from the run, and write the page:

   ```sh
   gh run download <run> -n summary -D /tmp/tools
   go run ./bench page -run /tmp/tools -url https://github.com/golyze/golyze/actions/runs/<run> -out internal/benchpage/benchmarks.json
   go test ./internal/doctest -run TestBenchmarksPage -update
   ```

3. Read the page. The times and the lists of repositories come from the data. The reasons next to them are in `page.md.tmpl`, and may no longer hold.

`page` keeps the repositories that the run did not measure if their versions are the same, so `-f repos=tailscale` measures one of them again.

### Profiles and PGO

Bench tools in profile mode (`gh workflow run bench-tools.yaml -f mode=profile`, with `-f profile_scenario=ci-cold` for ci-cold) runs `bench profile` on each repository: golyze's phase timings and what each rule costs (`-v -timing`), a CPU profile and an execution trace, each from its own run, and times golyze without a profiler, at all of the runner's cores. The summary job merges the CPU profiles and prints their top functions; the artifacts keep each repository's files.

`cmd/golyze/default.pgo` is that merged profile, which `go build` reads for profile-guided optimization. To refresh it after golyze's hot paths change, dispatch profile mode on dev-cold, download the `tools-*` artifacts and merge their profiles:

```sh
go tool pprof -proto tools-*/*.pprof > cmd/golyze/default.pgo
```

then compare the build against the one before it with `bench measure -tools golyze,golyze-base`.
