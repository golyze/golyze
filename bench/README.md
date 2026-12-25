# Benchmark corpus

Real Go repositories, pinned to commits, that golyze is measured against during development. [`corpus.json`](corpus.json) pins everything a run depends on: each repository with its commit, groups, and the reason it is in the corpus; the Go version and environment; the golangci-lint and guff revisions; and the input shapes the corpus must cover.

```sh
go run ./bench tools                          # build golangci-lint and guff at the pinned revisions
go run ./bench fetch  -group speed-short      # clone and download modules
go run ./bench admit  -group speed,diag       # check the admission rules
go run ./bench shapes                         # check shape coverage
go run ./bench measure -group speed-short     # time the tools; prints Markdown tables
go run ./bench report -run .bench/results/measure-<timestamp>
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
| `diag` | What golyze finds on `main` before and after an update of a linter | Every night by the Nightly findings workflow |
| `updates` | What golyze finds before and after an update of a linter | By the Linter updates check, or by hand with `go run ./bench findings` |

Speed groups use the fixed rule set in [`golangci-default.yaml`](golangci-default.yaml) (`govet`, `staticcheck` and `unused` with golangci-lint's default checks, tests included), the set the time targets in [docs/design.md](../docs/design.md#goals) are stated for. [`golyze-default.yaml`](golyze-default.yaml) lists the same rules by ID, so that golyze-base, which reads it too, runs the same ones. Until 2026-12-26 the set had `errcheck` and `ineffassign` too, which golyze no longer has built in: baselines from before then are not comparable.

## Admission

A repository stays in a group only while `admit` shows that:

- `go list -deps -test` reports no package errors under the pinned toolchain and environment;
- golangci-lint with the fixed rule set exits cleanly and reports no type errors, so the run is not a single type-check failure that measures nothing.

A repository that fails moves to `excluded` in `corpus.json` with the reason `admit` reported.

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
| `edit-shift` | warm | warm | a line inserted mid-file in that file, shifting later declarations |
| `edit-api` | warm | warm | a documented exported function appended to that file: the package's API changes, so its importers are checked again (no Goals bound) |
| `published-warm`, `published-edit-append`, `published-edit-shift`, `published-edit-api` | warm | warm | as without `published-`, with [published analyzers](#published-analyzers) as Go rules |

- The edits are saved as Claude Code and many editors save: written to a temporary file in the same directory and renamed over the original. The rename changes the directory's modification time, which an in-place write does not. Before golyze checked a changed directory's names, such a save made golyze run `go list` again (lazygit: 239ms against 80ms locally).

- Cold is split in two because golangci-lint asks `go list` for export data, which compiles every dependency when the Go build cache is empty. The two differ by an order of magnitude for golangci-lint and hardly at all for a tool that type-checks from source.
- A warm Go build cache holds what `go list -deps -test -export` leaves in it: export data, and the output of cgo's step for the C compiler of the environment. Warming without `-export` left cgo's output out, and golyze then ran the cgo tool in every dev-cold sample (go-sqlite3 0.73s instead of 0.27s, fyne 6.0s instead of 1.0s).
- `-export` is left out when only golyze is measured on a repository without cgo, because golyze reads no export data. That saves 10 to 45 seconds per repository on GitHub's runners. In 426 A/A comparisons of `edit-append` each way, on the eight `speed-short` repositories without cgo, 14 rows were flagged with `-export` and 10 without (Fisher's exact test, p = 0.54).
- Module downloads are never timed: `fetch` downloads them and measurements run with `GOPROXY=off`.
- The OS page cache is not dropped between samples (that needs root on macOS). Every scenario reads source files from memory.
- `-procs 2` limits both tools to two cores (`GOMAXPROCS`, `-j`, and `RAYON_NUM_THREADS` for guff). It approximates a small CI runner; it does not reproduce one.
- Each table shows the median with a 95% bootstrap interval and a noise figure: the difference between the medians of odd and even samples, as a fraction of the median (an A/A' estimate). A difference smaller than the noise is not a result.
- The speedup over golangci-lint is a result to report, not a pass/fail gate.

## Published analyzers

[`published`](published) is a configuration with 11 published analyzers as Go rules on top of the fixed rule set, as a repository that adopts them has it. What decides how fast an edit is differs between them: some use facts, some build SSA, and some look further than the source of the package they check. The scenarios `published-*` run it. The time after an edit there has a target in [docs/design.md](../docs/design.md#goals).

- golyze builds itself again with such rules, and `go run ./bench published` keeps the result in a directory. Without `GOLYZE_BENCH_GOLYZE_PUBLISHED` and `GOLYZE_BENCH_GOLYZE_BASE_PUBLISHED`, which name such directories, a measurement makes them first. The scenarios start the built golyze directly, which leaves out one process start.
- golyze and golyze-base are built with the same analyzers, those of the checkout that runs the harness.
- `cachecheck` and `replay` take `-published` to compare cached results with uncached ones under these rules.
- `go run ./bench buildtime` times the build itself for golyze and golyze-base, with an empty Go build cache and again with a warm one. It fails when golyze takes over 1.25 times as long. The Bench workflow runs it every night and by hand, not on pull requests: the wait comes once, not after every edit.

## Replaying history

`go run ./bench replay` replays the newest `-replay-commits` (default 20) real commits of each repository that changed exactly one own `.go` file (status `M`, not generated) to the file's content at HEAD, so the edit applies to today's tree. A shallow clone is deepened by 300 commits at a time, up to 3000, until there are enough; HEAD does not move.

- Each edit is classified by parsing both versions: `test` (a `_test.go` file), `comment` (the tokens without comments are equal), `api` (an exported name was added or removed, or a declaration that introduces one changed as printed without its doc comment and body; an exported type counts whole, unexported fields included), `unexported` (any other declaration or import changed), and `body` (only function bodies changed).
- Per repository, one golyze cache persists across the edits. For each edit the harness saves the file as it was before the commit and runs golyze (not timed), saves the file after it and runs golyze again (timed: the latency an agent would see), then runs golyze on an empty cache and compares the issues. The before state may not compile; its issues must still match.
- The output is `replay/samples.jsonl` in the run directory (`-run`) and Markdown on stdout: p50, p95 and maximum of the cached run's wall time per kind, the share of each kind, the same per repository, and the mismatches. The command fails on any mismatch. The file is restored to HEAD afterwards.
- With `-replay-base`, golyze-base (`GOLYZE_BENCH_GOLYZE_BASE`) is timed on the same edits with a cache of its own, the two alternating which goes first, and the tables add its p50 and p95 and golyze's over them. Only one machine's times compare: runners of separate jobs differ in CPU model. In the Bench tools workflow, the `base` input builds golyze-base.
- The Bench tools workflow runs it with `mode: replay`.

## Pattern rules

`go run ./bench rules -repo lazygit` checks the target for pattern rules in [docs/design.md](../docs/design.md#goals): with 100 of them, dev-cold on lazygit takes at most 1.5 times as long as without rules on 4 CPUs, and a run without changes stays within 0.1s. Each shape of rule is measured on its own, next to the default linters:

| Shape | Its 100 rules, cycling through 5 or 10 functions or statements |
|---|---|
| `call` | name the function in the pattern: `time.Now($*x)` |
| `where` | name it in `where`: `$x($*_)` with `object: { in: [time.Now] }` |
| `statements` | two calls with any statements between: `$x.Lock()`, `$*_`, `$x.Unlock()` |
| `unnamed` | several statements that name no function: `$x = $_`, `$*_`, `$x = $_` |

- The runs with rules and the run without take turns, `-samples` times each, and the ratio is the median over the runs of one turn. A miss is marked in the table and does not fail the command.
- With `-rules-base`, each different rule of a shape also runs once alone, without the default linters, with golyze and with golyze-base (`GOLYZE_BENCH_GOLYZE_BASE`), and the command fails when the two find something else. Alone, because golyze reports one issue per line and another rule's could hide the difference.
- In the Bench tools workflow, `mode: rules` runs it, and the `base` input builds golyze-base.

## Versions of the linters

The versions of the linters move with updates of `go.mod` in golyze, and with the pin in golangci-lint. A change between two versions of a linter would look like a bug in golyze. `diff` therefore builds golangci-lint at the pinned revision with the versions in golyze's `go.mod`, before every comparison. For a linter that golyze copies, that is the upstream release the copy was made from, without golyze's changes.

The commands that time golangci-lint, and `admit`, use the pinned one as it is. When the pinned golangci-lint does not build with golyze's versions, its pin has to move first; `go run ./bench aligned -out error.txt` checks that, as the [daily check of golangci-lint](../CONTRIBUTING.md#the-daily-check-of-golangci-lint) does. To use a binary of your own for the comparisons, set `GOLYZE_BENCH_GOLANGCI_LINT_ALIGNED`.

`versions` shows what a new version of a linter changes, before golyze has it. It builds golangci-lint twice, with the linter's module at `-from` and at `-to`, and writes the findings that only one of the two has. The linters run with every rule on, as [`golangci-all.yaml`](golangci-all.yaml) says:

```sh
go run ./bench versions -group speed-short -module honnef.co/go/tools \
  -from v0.8.1 -to v0.8.2 -linters staticcheck,unused -out findings.json
```

The [daily check of the copies](../CONTRIBUTING.md#the-daily-check-of-the-copies) uses it.

## Comments of other tools

golangci-lint honors comments such as `//nolint` and `#nosec`, and golyze does not. To compare what the analyzers find, `diff` builds golyze with the tag `golyze_honor_foreign`. That golyze honors them as golangci-lint does and leaves out `golyze/foreign-suppression`, also when it is built again with a repository's Go rules. The tag is for these comparisons only: the commands that time golyze build it without, as it is released. To use a binary of your own for the comparisons, set `GOLYZE_BENCH_GOLYZE_HONORING`.

The condition that golyze agrees with golangci-lint holds with the comments honored, for `diff` with the default configuration.

## CI

The Bench workflow ([`.github/workflows/bench.yaml`](../.github/workflows/bench.yaml)) times golyze at a head commit against golyze at a base commit, `golyze` against `golyze-base`, on GitHub's standard runners. On a pull request, [`pull-request.yaml`](../.github/workflows/pull-request.yaml) calls it, and its jobs belong to that run.

| Trigger | Group | Head and base |
|---|---|---|
| Pull request | `speed-short` | the merge commit against the base branch |
| Nightly | `speed` | main against main a day earlier (an A/A run when nothing merged) |
| Manual | any, or chosen repositories | any two commits |

- The first job builds both golyze binaries, `bench` and `benchstat`, and the other jobs download them. `JOBS` in `bench.yaml` says which job measures what: short measurements share a job, and a long repository has `ci-cold` in another one. A repository that `JOBS` does not name runs in its own job. All samples of a row come from one runner, with both builds interleaved; the last job runs `benchstat` over all of them and `bench judge` on its CSV output. Absolute times are never compared: three runs of the same job got three CPU models (AMD EPYC 9V74, Intel Xeon Platinum 8573C, AMD EPYC 7763), and the same scenarios' geometric mean moved from 232ms to 293ms between them.
- A pull request whose golyze is the same file at the head and at the base is not measured, since it cannot be slower. That holds for changes of tests, documents and other workflows: 18 of the last 40 commits on `main` before this rule. A change of `bench.yaml` or of anything in `bench` but Markdown is measured all the same, as are nightly and manual runs.
- Pull requests measure `dev-cold`, `warm`, `edit-append`, `edit-api`, the `published-*` scenarios and `ci-cold`. The figures below are from before `edit-api` and `published-*` were added, when a run had 36 wall rows instead of 81, so a run without a slowdown now fails about twice as often as they say.
- A row counts as changed when benchstat finds it significant (p < 0.05) and it moved by at least 3% (`-threshold`). In A/A runs benchstat finds about one row in 27 significant (8 of 216), each by at most 2.2%, so significance alone would flag a row in most pull requests.
- A job measures a repository again at once, with as many samples, in the scenarios where its row is slower in wall time. The row fails the run when its median is still at least 1.5% slower then. CPU-time rows are reported only. The rows flagged without a cause so far were all CPU time (+3.3% on protobuf-go twice, once under a change that only slept), and some changes spend CPU time to cut wall time.
- The error rates of the first measurement alone, measured on 2026-12-21 (`speed-short`, four scenarios, 10 samples, 36 wall rows a run):
  - **False failures.** 21 runs where golyze's code was the same on both sides failed once:
    - 8 runs were dispatched with head = base.
    - 12 were pull requests that changed only docs, `bench` or workflows, judged again from their samples.
    - 1 was #41, the run that failed: go-sqlite3 dev-cold, +4.55%, p = 0.009.

    That is about one run in 20, and one row in 756.
  - **Detection.** The `head_delay` input adds a fraction of every head run's wall time to it. Each delay failed every run it was given:

    | Delay | Runs failed | Wall rows flagged |
    |---|---|---|
    | 2% | 2 of 2 | 7 and 14 |
    | 3% | 2 of 2 | 24 and 20 |
    | 5% | 1 of 1 | 32 |

    Multiplying golyze's wall times in the 12 pull request runs' samples gives the chance that one row is flagged: 11% at 2%, 42% at 3%, 75% at 4%, 91% at 5%. Every one of those runs failed from 2% on.
  - **Conclusion.** A slowdown spread over every row fails the run from 2%. A slowdown confined to one row needs about 5% to be caught 9 times in 10.
  - **Duration.** At the time a pull request's run took 7 minutes (median of 24), so the gate was not shortened. Since the binaries are built once per run, the first job, the longest measurement and the comparison take about 3.5 minutes together instead of 5.5, without the wait for runners. Since `JOBS` spreads the measurements, they take about 3 (median of 10 attempts, 2026-12-24).
- Why slower rows are measured again (pull request runs of 2026-12-22 and 2026-12-23):
  - The first measurement failed 25 of 108 runs, more than the A/A runs above suggest. 16 of them were run again in full, and none showed the same row slower.
  - Noise does not carry over within a job: the change in the first five samples of a row and in the last five are uncorrelated (r from -0.02 to 0.15 by scenario).
  - Replaying the samples of 103 runs, with a second measurement taken from another run and golyze's times multiplied, gives these rates:

    | Slowdown | One row flagged, first measurement | Confirmed by the second |
    |---|---|---|
    | 3% | 39% | 34% |
    | 4% | 69% | 66% |
    | 5% | 84% | 82% |
    | 7% | 94% | 93% |

    Runs without a slowdown fail in 1.2% of cases instead of 6.8%. A slowdown of 3% in every row still fails every run, and one of 2% fails 91% instead of 97%. Asking for the full 3% and p < 0.05 again would confirm only 71% at 5%.
  - On 2026-12-24, 2 of 29 runs without a slowdown failed, both on `edit-append` (zap and lo, about +2% the second time). That is more than 1.2%, but too few runs to tell.
- A failed sample fails its repository's job, and the run fails unless every repository was measured; the `bench-accept` label does not change that. Re-running the failed jobs measures those repositories again.
- When only the comparison failed, re-running the failed jobs judges the same samples again. To measure everything again, re-run the job `plan`, which the others depend on.
- To accept a slower row, add the `bench-accept` label to the pull request and then re-run the failed jobs, which judges the same samples again. The first attempt of a run ignores the label, and a label from before the run was created does not count, because it accepted an earlier commit; remove it and add it again.
- On a pull request, the `automerge-gate/all-passed` check, which sums up every check, runs again after any of these re-runs.
- A manual run needs at least 6 samples: with 5, benchstat gives no interval (`± ∞`) and finds nothing significant.

A/A runs on 2026-12-20, `speed-short`, all four scenarios, 10 samples, three runs per runner. The minimum detectable effect is 3.96 × CV / √n (two-sided α = 0.05, power 0.8), with a robust CV from the median absolute deviation.

| Runner | Minimum detectable effect, wall time (median over cells, by scenario) | Same, CPU time | Ratio golyze / golyze-base across three runs |
|---|---|---|---|
| ubuntu-24.04 (4 cores) | 1.5% (dev-cold) to 2.3% (warm); worst cell 4.3% (go-sqlite3 ci-cold) | 1.0% to 2.1%; worst 5.2% (go-sqlite3 dev-cold) | geomean within ±0.5% |
| macos-15 (3 cores) | 11.5% to 16.3%; worst 27.1% | | geomean within +1.5% |

Hardware counters (`perf stat -e instructions:u`) are not available on the Linux runners ("event is not supported"), so CI measures wall and CPU time only.

### golyze against guff and golangci-lint

The Bench tools workflow ([`.github/workflows/bench-tools.yaml`](../.github/workflows/bench-tools.yaml)) times golyze against guff and golangci-lint, a series separate from the darwin-arm64 baselines in [baseline](baseline). It runs on manual dispatch and on pull requests that change it.

- Only the pairs the Goals compare: ci-cold with golyze and golangci-lint (3 samples), dev-cold with golyze and guff (7 samples). Each repository runs in its own job with the tools interleaved; the summary prints `bench goals` and `bench ratios`, the median of golyze / tool over samples that ran next to each other, with the runner's CPU model.
- golyze alone on `warm`, `edit-append`, `edit-shift` and `edit-api` (20 samples), since the Goals bound its own time there; the summary prints `bench latency`, the p50, p95 and maximum per repository with the p95 judged against the bound, and per CPU model the worst p95 over its bound. Each job also keeps the runner's `lscpu` and `lscpu -e`.
- The `cpus` input runs every measured process under `taskset -c`, as a smaller machine would. The runners have four logical CPUs on two cores, so `0,1` is one core with both of its threads if `lscpu -e` lists them on one core.
- Time: the longest job, tailscale, spends 24 minutes on golangci-lint's three ci-cold samples. With every pair and 7 samples it took 72 minutes.
- Issue counts: golyze and golangci-lint report the same count on all 19 `speed` repositories. Six repositories report more on linux than on darwin, for all three tools alike (sys 88 to 135, containerd 1182 to 1599): files that build only for linux.

The ratio depends on the runner's CPU model. Three runs of the same commit on `speed-short` (2026-12-20):

| Pair | Spread of the ratio across three runs (median over 9 repositories, worst) |
|---|---|
| ci-cold, golangci-lint | 7.7%, 12.7% |
| dev-cold, guff | 15.7%, 26.3% |

The two cells that ran twice on one model agreed within 2% (sys on AMD EPYC 7763: 0.847 and 0.840 against guff; text on AMD EPYC 9V74: 1.332 and 1.349). Intel Xeon Platinum 8573C gave golyze its best ratios against guff and AMD EPYC 7763 and 9V74 its worst; seven models turned up in four runs. A ratio is therefore compared only with ratios from the same model. A 100ms delay added to golyze moved the ratio by the expected amount on the same model (cobra +37% for +35% expected, lazygit +4% for +5%, text 0% for +3%, protobuf-go −1% for +6%) and not across models (lo: +11%, 0% and −1% for +18%).

The runner's 4 cores also move the dev-cold ratio against guff, which spends less CPU time than golyze (golyze / guff CPU time 1.2 to 2.2). On the darwin-arm64 machine, limiting both tools to 4 cores raised golyze / guff from 1.04 to 1.30 on containerd, 0.94 to 1.23 on lazygit and 0.99 to 1.30 on opentelemetry-go, about half of the gap between that machine's ratios and the runners'.

### Profiles and PGO

Bench tools in profile mode (`gh workflow run bench-tools.yaml -f mode=profile`, with `-f profile_scenario=ci-cold` for ci-cold) runs `bench profile` on each repository: golyze's phase timings and what each rule costs (`-v -timing`), a CPU profile and an execution trace, each from its own run, with golyze and guff timed alternately at all of the runner's cores. The summary job merges the CPU profiles and prints their top functions; the artifacts keep each repository's files.

`cmd/golyze/default.pgo` is that merged profile, which `go build` reads for profile-guided optimization. To refresh it after golyze's hot paths change, dispatch profile mode on dev-cold, download the `tools-*` artifacts and merge their profiles:

```sh
go tool pprof -proto tools-*/*.pprof > cmd/golyze/default.pgo
```

then compare the build against the one before it with `bench measure -tools golyze,golyze-base`.
