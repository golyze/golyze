# Performance log

Status of the Go prototype against the Goals in [design.md](design.md),
measured on the corpus in [bench](../bench/README.md). Machine: Apple M-series
(darwin/arm64), the same one as
[the baseline](../bench/baseline/2026-12-19-darwin-arm64.md).

## Status

All four parts of the prototype work: the package graph from `go list`
with parallel type checking and an analysis driver; every golangci-lint
linter except the formatters and gomodguard_v2 (added later), in-process, with golangci-lint's processors;
local Go rules, and pattern rules until 2026-12-26; and the per-package cache with early
cutoff and facts. The differential tests, the type-check differential and
the Goals measurements below are the judgment results. Three of the fifteen
advisor consultations allowed were used.

### Goals

#### No change and one-file edits, by the upper limit of the p95 (latest)

[52520943092](https://github.com/golyze/golyze/actions/runs/52520943092), main at
9a9dd0c7 with [cache entries without gob](#2026-12-29-cache-entries-without-gob),
100 samples per scenario on each of the 19 repositories, on Linux runners with 4
CPUs. Each repository ran on one runner, so no figure mixes CPU models. The p95 of a
sample can be below that of all runs, so its upper 95% confidence limit, from order
statistics, is held against the bound. That takes 59 samples or more.

| Scenario | Bound | Worst p95 | Worst upper limit | Repositories above the bound |
|---|---|---|---|---|
| No change | 0.1s | 0.053s | 0.053s | none |
| edit-append | 0.3s | 0.336s | 0.383s | sentry-go |
| edit-shift | 0.3s | 0.330s | 0.333s | sentry-go |
| edit-api | none | 0.332s | 0.343s | |

sentry-go ran on an AMD EPYC 7763, and its median is
0.32s already. The next highest limit is lazygit's, 0.277s on the same model.

#### No change and one-file edits, Linux runners, 4 cores, 20 samples

[50753733832](https://github.com/golyze/golyze/actions/runs/50753733832),
main at ce53748, 20 samples per scenario on each of the 19 repositories.
The edits save as Claude Code does, by renaming a temporary file over
the original (`bench latency` gives the full table).

| CPU model | Repositories | Worst p95 / bound: no change | edit-append | edit-shift |
|---|---|---|---|---|
| AMD EPYC 7763 | 2 | 0.31 | 0.60 | 0.60 |
| AMD EPYC 9V45 | 4 | 0.24 | 0.54 | 0.54 |
| AMD EPYC 9V74 | 2 | 0.38 | 0.59 | 0.60 |
| Xeon Platinum 8573C | 3 | 0.48 | 0.77 | 0.76 |
| Xeon 6973P-C | 4 | 0.40 | 0.74 | 0.74 |
| Xeon 6975P-C | 4 | 0.40 | 0.67 | 0.68 |

- **Met on every repository and every CPU model.** The bounds are 0.1s
  with no change and 0.3s after a one-file edit. The edited file is in
  the most-imported package of the repository's own code.
  - The slowest edits are lazygit (p95 232ms) and go-sqlite3 (223ms).
  - The p95 of fyne's edit-shift is 129ms; one of its 20 samples took
    1.51s.
- **The edit-api scenario has no bound.** It adds an exported function,
  so every importer is checked again. It takes 0.24s (cobra) to 2.6s
  (lazygit).
- **CI cold.** The same run gives golyze / golangci-lint a geometric
  mean of 0.030; the worst is text at 0.072, against a target of 0.1.
- **A real agent's edits.** `claude -p` made 15 edits in lazygit, with a
  PostToolUse hook running golyze after each one (macOS, 4 cores).
  - Main at 71068b0: p50 239ms, p95 334ms.
  - With the rename fix below: p50 83ms, p95 264ms.
  - The slowest run in the second loop was the first edit.

#### Linux runners, 4 cores, main at 71068b0

Three Bench tools runs of main at 71068b0, 7 dev-cold samples each. The
runner's four CPUs are two cores with two threads each, on every model
seen (`lscpu`).

| Run | dev-cold / guff, geomean (max) | Per CPU model, geomean | CPU time / guff, geomean | go-sqlite3 |
|---|---|---|---|---|
| [50746288857](https://github.com/golyze/golyze/actions/runs/50746288857) | 0.809 (tools 1.049, EPYC 7763) | EPYC 7763 0.973, EPYC 9V45 0.822, EPYC 9V74 0.795, Xeon 8573C 0.685, Xeon 6973P-C 0.606, Xeon 6975P-C 0.775 | 1.096 | 0.976 |
| [50746298573](https://github.com/golyze/golyze/actions/runs/50746298573) | 0.789 (tools 1.006, EPYC 9V74) | EPYC 7763 0.826, EPYC 9V45 0.848, EPYC 9V74 0.785, Xeon 8573C 0.876, Xeon 6975P-C 0.750 | 1.069 | 0.876 |
| [50746309047](https://github.com/golyze/golyze/actions/runs/50746309047) | 0.805 (opentelemetry-go 1.005, EPYC 9V74) | EPYC 7763 0.795, EPYC 9V45 0.657, EPYC 9V74 0.789, Xeon 8573C 0.885, Xeon 6973P-C 0.936, Xeon 6975P-C 0.829, Xeon 8370C 0.734 | 1.089 | 0.911 |

- **Margin.** The provisional thresholds were a geometric mean of at most
  0.95 for every CPU model and at most 1.05 for every repository.
  - Every repository stayed at or below 1.05 in all three runs; the
    worst was 1.049.
  - Two runs kept every model at or below 0.95. The first did not:
    EPYC 7763 came out at 0.973. Five of the hardest repositories ran on
    it in that run (tools 1.049, lazygit 0.988, go-sqlite3 0.976,
    protobuf-go 0.963, cobra 0.895). In the third run, EPYC 7763 drew
    sentry-go, prometheus, ebiten, tailscale and golangci-lint, and came
    out at 0.795.
  - A model's mean depends on which repositories land on it, so a
    threshold on it is decided by chance as much as by golyze's speed.
  - On EPYC 7763, golyze takes 1.27 to 1.30 times guff's CPU time on
    tools, lazygit, go-sqlite3 and ebiten. Its lower wall time comes from
    running on more threads, which two cores with two threads each give
    the least room for.
- **CPU time.** Over the 19 repositories, golyze's CPU time was 1.12 of
  guff's in the last runs before this round. It is 1.07 to 1.10 now.

#### Linux runners, one core (2 CPUs), main at 71068b0

[50746319178](https://github.com/golyze/golyze/actions/runs/50746319178)
ran with `cpus: 0,1`: the two threads of one core, as on a 2-CPU machine
(`lscpu -e` shows CPUs 0 and 1 on core 0 on every runner).

- dev-cold / guff: geometric mean 0.909, CPU time 1.010.
- golyze is slower than guff on 7 of 19 repositories: opentelemetry-go
  1.171, go-sqlite3 1.080, containerd 1.077, ebiten 1.074, tools 1.071,
  fyne 1.024, lazygit 1.019.
- With four CPUs the geometric mean is about 0.80. golyze gains its
  margin by running on more threads, and one core leaves it only the
  margin of its CPU time, which is about guff's.

#### Linux runners, 4 cores, main at 7d3b7a2

The Goals pairs measured by the Bench tools workflow on GitHub's hosted
`ubuntu-24.04` runners, each repository on its own 4-core runner, golyze
built from main at 7d3b7a2. The ratio is the median wall time of golyze
over the other tool's; runners differ in CPU model from job to job, so the
geometric means are also taken per model, over the repositories that ran
on it.

| Run | dev-cold / guff, geomean (max) | Per CPU model, geomean | go-sqlite3 dev-cold / guff | ci-cold / golangci-lint, geomean (max; fyne) |
|---|---|---|---|---|
| [50717271407](https://github.com/golyze/golyze/actions/runs/50717271407), 5 samples | 0.826 (lazygit 1.039) | EPYC 7763 0.861, EPYC 9V74 0.801, Xeon 8573C 0.659, Xeon 6973P-C 0.922, Xeon 6975P-C 0.916 | 0.948 | 0.030 (text 0.076; fyne 0.063) |
| [50722107100](https://github.com/golyze/golyze/actions/runs/50722107100), 7 samples | 0.820 (tools 1.078) | EPYC 7763 0.984, EPYC 9V45 0.817, EPYC 9V74 0.789, Xeon 8573C 0.740, Xeon 6975P-C 0.784, Xeon 8370C 0.651 | 0.976 | not run |

- **dev-cold (≤ guff): met.** The geometric mean is 0.82 in both runs,
  every repository is at most 1.08, and every CPU model is at most 0.98.
  The margin is smallest on AMD EPYC 7763: tools came out at 1.08 and
  ebiten at 1.01 there in the second run, and ebiten at 1.08 on 109a0ad. Before this round's last changes
  (main at 109a0ad), the Xeon 8573C runners of one run averaged 1.031
  over tools (1.058) and lazygit (1.005).
- **cgo: met.** go-sqlite3's dev-cold is 0.95 and 0.98 of guff's, and
  fyne's ci-cold 0.063 of golangci-lint's (0.054 on 109a0ad; the target
  is 0.1).
- **Same diagnostics as golangci-lint: met.** On 7d3b7a2 the 19
  repositories give the same 16,840 issues as golangci-lint
  (`bench diff -group speed`), the type-check differential finds no API
  difference over 13,904 packages, `go test -race ./...` passes, and the
  hold-out diff of 69 repositories is unchanged by every change of the
  round.

#### macOS, earlier rounds

golyze with golangci-lint's five default linters on the `speed` group, 3
samples, against [the baseline](../bench/baseline/2026-12-19-darwin-arm64.md)
(not measured again). Pass count and geometric mean of golyze / target; the
full tables are in the golyze results of
[`golt-speed-7`](../bench/baseline/2026-12-20-golt-darwin-arm64.md) and
[`golt-speed-8`](../bench/baseline/2026-12-20-golt-2-darwin-arm64.md) and
[`golt-speed-9`](../bench/baseline/2026-12-20-golt-3-darwin-arm64.md) and
[`golt-speed-11`](../bench/baseline/2026-12-20-golt-4-darwin-arm64.md), with the interleaved comparisons.

| Run | CI cold (≥10x golangci-lint) | dev-cold (≤ guff) | No change (≤0.1s) | Edit, append (≤0.3s) | Edit, shift (≤0.3s) |
|---|---|---|---|---|---|
| `golt-speed-1`, before this round | 7/19, 1.12 | 0/19, 1.68 | 19/19, 0.08 | 16/19, 0.61 | 15/19, 0.72 |
| `golt-speed-4`, listing reuse | 9/19, 1.12 | 0/19, 1.69 | 19/19, 0.15 | 19/19, 0.33 | 19/19, 0.32 |
| `golt-speed-5`, declaration-only dependencies | 12/19, 0.87 | 2/19, 1.22 | 19/19, 0.15 | 19/19, 0.32 | 19/19, 0.32 |
| `golt-speed-7`, standard library types bundled | 15/19, 0.82 | 8/19, 1.07 | 19/19, 0.16 | 19/19, 0.22 | 19/19, 0.22 |
| `golt-speed-8`, staticcheck copies, lighter dependencies | 14/19, 0.89 | 8/19, 1.08 | 19/19, 0.17 | 19/19, 0.26 | 19/19, 0.24 |
| `golt-speed-9`, staticcheck's IR checks lighter | 13/19, 0.96 | 13/19, 1.17 | 19/19, 0.16 | 19/19, 0.22 | 19/19, 0.22 |
| `golt-speed-11`, compatibility fixes, the cgo race, bench warm fix (latest) | 12/19, 0.94 | 14/19, 0.95 | 19/19, 0.16 | 19/19, 0.23 | 19/19, 0.23 |

`golt-speed-6`, the same code as `golt-speed-7` without the musttag fix,
gave CI cold 17/19 (0.80); protobuf-go and ebiten sit at 0.94 to 1.04 of
their target between the two runs.

`golt-speed-8` ran on a slower day of the same machine, so it cannot be
read against `golt-speed-7`: the no-change scenario, which no change since
touched, took 7% more CPU time. Timed in the same rotation
(`golyze-base`, see the bench README), the `golt-speed-7` build gave dev-cold
6/19 (1.17) and the latest 8/19 (1.06): wall time geomean 0.902, CPU time
0.869, better on all 19 repositories (see "staticcheck" under Linters).

`golt-speed-9` cannot be read against `golt-speed-8` either. On its day
two scenarios moved for the previous build as much as for the new one, in
interleaved runs: ci-cold of the small repositories (cobra 389ms for the
`golt-speed-8` build, 382ms for the latest, against 180ms in
`golt-speed-8`; `go list` with an empty Go build cache took 236ms on
cobra), which accounts for the lower ci-cold count, and dev-cold of
go-sqlite3 and fyne (go-sqlite3 722ms and 734ms, against 198ms), which
accounts for the dev-cold geomean. The cause was not investigated. Timed in
the same rotation, the `golt-speed-8` build gave dev-cold 10/19 (1.24) and
the latest 12/19 (1.18): wall time geomean 0.946, CPU time 0.919, better or
equal on all 19 repositories (see "staticcheck" under Linters).

`golt-speed-10`, the same build, overlapped another session's browser
tests on the machine (load average 5 to 7 with golyze idle) and is not
used: dev-cold 4/19 (1.09), no change 0.18. `golt-speed-11` ran once
that session had stopped; it may have overlapped its restart in the last
minutes (sentry-go, the last repository).

Timed in the same rotation against the build at the start of this round
(`golyze-base`, 5 samples), dev-cold is met on 15 of 19 (geomean 0.96)
against 13 of 19 (1.02): wall time geomean 0.939, CPU time 0.996, issue
counts identical on all 19. fyne went from 1.03s to 610ms, sys from
161ms to 113ms. No change and the edits are where `golt-speed-9` had them.

- **No change, one-file edits: met** on every repository. No change takes
  13 to 27ms; it was 8ms before linters were added, and the extra time is
  process start-up (package initialization of 114 linters).
- **CI cold: met on 12 of 19** (geomean 0.94). fyne (4.51) runs the cgo
  tool, which runs the C preprocessor over go-gl's OpenGL headers when the
  Go build cache is empty (4.6s); golangci-lint pays the same, guff fakes
  `import "C"`. text (1.75) spends most of its time on a few packages of
  large generated tables, each type-checked by one goroutine. The small
  repositories (sys 1.48, cobra 1.62, wireguard-go 1.15) wait on `go
  list` with an empty Go build cache (236ms on cobra), which moved by a
  factor of two between days for every build (see `golt-speed-9`).
  tools, protobuf-go and ebiten are within 10% of the target either way
  between runs. Timed in the same rotation against `golyze-base`, ci-cold
  did not move: 13 of 19 for both (geomean 0.93), wall time 0.992, CPU
  time 1.009; tools passed there at 0.92.
- **dev-cold: met on 14 of 19** (geomean 0.95; 15 of 19 in the
  interleaved run, where tools passed at 0.97). What remains, per
  repository, with the floor measured and the lever left:

| Repo | golyze / guff | Where the time goes | Floor | Why not cut further |
|---|---|---|---|---|
| sys (97ms) | 1.16 | start-up 8ms, `go list` 38ms with the cores idle, cache key lookup 10ms (6ms since the parallel reads), check and analysis 37ms, exit and cache writes 15ms (3ms since entries are written during the analysis) | `go list` and start-up, 46ms, before any work; guff's whole run is 97ms | only overlapping work with `go list` (an own lister) remains; the lookup reads files in parallel since (11ms to 6ms), and hashing the bytes the parser read would save at most 1ms |
| containerd (684ms) | 1.06 to 1.13 | `go list` 260ms with the cores idle (`go list -e ./...` alone), then 12 cores saturated by the analyzers | an own lister's directory walk and header parse, 23 to 28ms | the 230ms difference is reachable only by starting the pipeline from an own lister and validating it against `go list`, which changes how golyze loads packages (design.md, "Package resolution") |
| opentelemetry-go (650ms) | 1.02 to 1.03 | `go list` 125 to 145ms with the cores idle; analyzers 3.8s of task time (staticcheck 1.27s, unused 0.57s, the IR builder 0.47s, govet 0.38s) | as containerd: 23 to 28ms for the lister; the analyzers at full parallelism | the own lister (about 100ms by the advisor's estimate), or an own IR layer under staticcheck's checks; both are design decisions |
| go-sqlite3 (158ms) | 1.58 to 1.75 | `go list` 48ms, then `go list -compiled` reading cgo's output from the build cache, about 70ms, before the cgo package can be parsed | `go list` plus `go list -compiled`, about 110ms, for type checking from cgo's real output | guff fakes `import "C"`, which skips the second listing; golyze type-checks cgo packages from cgo's output because faking lost C constants' values (fyne's dependencies failed to type-check). Since this table, `go list -compiled` starts beside the first listing from a scan for `import "C"` (golyze-base 0.741, guff not measured again; see the improvement log) |
| tools (490ms) | 0.97 to 1.10 | within its noise (11% between samples) | | |

### Limits

- **What stands between golyze and dev-cold is the analyzers, not the Go
  language.** The analyzers golyze is measured against are Go code that
  runs the same in any host; a core in Rust would still run them in a Go
  worker, or would replace them with ports whose output differs from
  golangci-lint's. The measurements gave no reason to change the language,
  and the core stays in Go (decided on 2026-12-22).
- **Facts from bodies in other modules are not computed** (design.md, "Facts
  and dependency packages"): printf wrappers, functions that never return and
  staticcheck's IR facts of other modules are not seen. On the corpus this
  changed no diagnostic of any linter; in principle it can lose an issue
  or add one.
- **`go list` is a fixed cost** of a cold run that needs it, and the cores
  sit idle while it runs (125 to 260ms on the larger repositories). Since
  2026-12-22 golyze lists packages itself and needs it only for what its
  lister does not cover (see the improvement log).
- **cgo**: in a cold Go build cache it costs what the C preprocessor
  costs; in a warm one, the second listing with `-compiled` is what keeps
  go-sqlite3 above guff, which fakes `import "C"`. It now runs beside the
  first listing when a scan finds the cgo packages in the patterns'
  directories, but not for cgo that comes only from a dependency.
- **No known golyze bug from the hold-out**: every difference left is a
  formatter or the order of exclusions and uniq_by_line (see "Repositories'
  own configurations"). The hold-out was run once after the fixes;
  differences that only a new hold-out would show are not known.

### Next steps

- gocritic and gosec, past the work they repeated (see the improvement
  log): gocritic's native checkers each walk the file on their own, about
  100 walks per file with all of them enabled; gosec still builds its own
  SSA of the package and, where a taint analysis reads it, the call graph
  over the whole program.
- staticcheck's IR: the 55 default checks that use it, with the builder,
  are 15% of dev-cold CPU time and 9% of wall time; what remains is the
  IR of the package's own function bodies, which every one of them reads,
  so the rest needs an own IR or dataflow layer under all 55 (see
  "staticcheck" under Linters). A decision for the project.
- Allocation: golyze runs without proportional GC, so every allocated byte
  is new memory (3.3GB on opentelemetry-go). Turning off the runtime's
  `madvise` reuse gained 2 to 4% of wall time; the CPU profile, which
  put far more there, over-attributes system calls on macOS.
- cgo: what remains on go-sqlite3 is the `-compiled` listing itself,
  started at once from a scan for `import "C"`; faking `import "C"` like
  guff would skip it, which golyze rejected for its lost constants.

## What to speed up next (2026-12-22)

Measured on main at 7ad3dbb. Nothing here is adopted: the prototypes are
the branches `exp/match-speed`, `exp/parallel-std`, `exp/gomod-key`
and `exp/combined`.

### Where users wait

The history of coding sessions at hand is thin: 139 Go edits in 8 sessions,
mostly on golyze itself, 1 direct edit of a go.mod, and 14 `go get` or
`go mod tidy` commands. The mix of edits below is therefore from the replay
of 234 single-file commits of the corpus (Linux runners, 4 CPUs).

The times are of main at 9a9dd0c7 on 2026-12-29
([run](https://github.com/golyze/golyze/actions/runs/52518682601)), with 95%
confidence intervals. The runners differ in CPU model.

| Edit | Edits | p50 | p95 | Mean | Share of the wait on edits |
|---|---|---|---|---|---|
| comment | 37 | 0.137s (0.124 to 0.161) | 0.393s (from 0.266) | 0.201s | 11% |
| body | 68 | 0.194s (0.163 to 0.234) | 0.613s (from 0.400) | 0.272s | 26% |
| test file | 76 | 0.195s (0.166 to 0.308) | 0.784s (0.488 to 0.959) | 0.281s | 30% |
| unexported declaration | 34 | 0.186s (0.143 to 0.238) | 1.219s (from 0.396) | 0.274s | 13% |
| exported API | 19 | 0.187s (0.143 to 0.618) | 4.588s (from 0.957) | 0.710s | 19% |
| all | 234 | 0.187s (0.170 to 0.199) | 0.932s (0.571 to 1.322) | 0.300s | 100% |

Until 2026-12-29 this table had a p50 of 0.066 to 0.120s and a p95 of 0.100 to
0.497s. The replay then kept one cache for all edits of a repository, which had the
results of the state after each edit from the second one on, so most runs had nothing
to compute (#1180). What this log says of earlier replays has the same mistake.

Of the wait, 15% is listing the packages, 14% reading the cache, and 62% computing.
The 234 edits had 1,098 packages computed. 745 of them had an entry in the cache that
no longer held, and for 282 computing again changed neither the API, the facts nor the
issues ([run](https://github.com/golyze/golyze/actions/runs/52515163109)).

A run without changes takes 0.02s and dev-cold 0.94s (median repository).
The bench has no scenario that edits go.mod, and such an edit costs most of
a cold run (below).

### Where the time goes on dev-cold

[Profiles on 4 CPUs](https://github.com/golyze/golyze/actions/runs/50995920164)
and [on 2](https://github.com/golyze/golyze/actions/runs/50996181889), mean
share over the 19 repositories:

| CPU time | 4 CPUs | 2 CPUs |
|---|---|---|
| staticcheck's checks | 21.9% | 22.0% |
| Type checking | 17.5% | 16.8% |
| IR build | 13.9% | 14.2% |
| Parsing | 10.0% | 10.2% |
| govet and facts | 8.5% | 8.7% |
| Package listing | 7.5% | 7.0% |
| unused | 3.9% | 4.0% |
| GC | 1.6% | 1.4% |

On 4 CPUs the listing is 16% of wall time, with 2 to 3 CPUs busy because
files are parsed ahead meanwhile. The analysis is 82% and keeps 90% of the
CPUs busy.

Against guff on 2 CPUs, CPU time is 0.961 in geometric mean and maximum RSS
1.9. Which of guff's stages the difference comes from was not measured. The
memory follows from running without proportional GC. opentelemetry-go is
above 1.0 in wall time on every CPU model it met (1.045 to 1.126), so that
is the code. ebiten is 0.98 to 1.02 except on AMD EPYC 7763 (1.06 and 1.07),
so that is mostly the CPU model.

### Candidates

Changes are against main on the same runner, 4 CPUs, dev-cold, 10 samples,
unless noted. An A/A run gave +0.4% wall and CPU time, neither significant.
The prototypes report the same issues as main on the 19 repositories.

| Order | Candidate | Helps | Upper bound | Prototype | Risk and size |
|---|---|---|---|---|---|
| 1 | Leave go.mod's bytes out of the package keys unless a check reads the file | go.mod edits | about the time of an ordinary edit plus a listing | 0.60 to 0.62s became 0.18 to 0.21s on three repositories, 0.18 to 0.10s on zap (macOS, loaded machine) | Small. A stale result if a check that reads go.mod is missed |
| 2 | Reject pattern nodes by type in staticcheck's matcher, and reuse the matcher | dev-cold, edits | 8.8% of CPU time (profile share, six repositories) | [wall -1.4%, CPU -1.6%](https://github.com/golyze/golyze/actions/runs/50997858410) (six repositories) | Small, in the honnef copy |
| 3 | Decompress the standard library's types in the parallel tasks | dev-cold on small repositories | about 4% of wall time (estimate from idle CPUs) | [wall -0.6%, CPU +0.25%](https://github.com/golyze/golyze/actions/runs/51001268839) (19 repositories); zap -3.5% | Small |
| 4 | An own IR or dataflow layer under staticcheck's checks | dev-cold, edits | [wall -24%, CPU -25%](https://github.com/golyze/golyze/actions/runs/51001327788) without the checks that use IR (six repositories) | none | Large: all those checks change, and their issues may |

Without staticcheck at all, [wall time is 43% and CPU time 44%
lower](https://github.com/golyze/golyze/actions/runs/50997989353) on the
six repositories. No other linter comes near that, but the only way found to
a large part of it is candidate 4.

The estimate for candidate 3 was several times the result: it counted the
whole stretch after the listing in which one or two CPUs work, and most of
that is building the task graph and reading types under one lock, which the
prototype leaves as they are.

Not worth doing now:

- One index of nodes by type for staticcheck's checks: [no gain over
  candidate 2](https://github.com/golyze/golyze/actions/runs/50997872408),
  and 1.3 to 1.6% more CPU time on opentelemetry-go and prometheus. (Lists of the nodes
  themselves, without an inspector, [do help](#2026-12-30-the-staticcheck-copy-shares-lists-of-nodes).)
- A higher memory limit: GC is under 2% of CPU time.
- Fewer allocations: about 20% of CPU time, spread over many callers, none
  above 1%.
- A daemon: a run without changes already takes 0.02s, which bounds what it
  saves on startup.
- gocritic's and gosec's repeated walks: neither is on by default.
- Embedding the standard library's listing: the whole listing is about 7% of
  CPU time.
- Rust: not measured, and it would replace every check in the table above.

Stopping here is close to candidates 2 and 3: they save about 0.02s of a
1s run. Candidate 1 saves about 0.4s on each go.mod edit.

### A target for 2 CPUs

Six runs of the same commit gave a geometric mean of golyze / guff (wall
time, dev-cold) of 0.847 to 0.868, mean 0.862, standard deviation 0.008.
Resampling each repository's ratio over the six runs puts 95% of runs
between 0.844 and 0.880, and gives the chance that main misses a target:

| Geometric mean at most | Missed | Every repository at most | Missed |
|---|---|---|---|
| 0.85 | 91% | 1.05 | 94% |
| 0.86 | 58% | 1.10 | 17% |
| 0.87 | 20% | 1.15 | 0% |
| 0.88 | 3% | | |

The worst ratio seen is 1.126. Six runs say little about rarer ones, so the
0% is an estimate.

With candidates 1 to 3 together, two runs gave 0.854 and 0.839
([1](https://github.com/golyze/golyze/actions/runs/51002514399),
[2](https://github.com/golyze/golyze/actions/runs/51002518660)), CPU time
0.960 and 0.944. That is lower than main on average, but one of main's runs
is as low.

As targets, CPU time at most guff's in geometric mean would hold in all six
runs (0.947 to 0.970), though 9 to 11 of the 19 repositories are above 1.0.
Maximum RSS is 1.89 to 1.92 times guff's.

## Custom rules at scale (2026-12-22)

How golyze behaves as a repository adds its own rules, measured on main at
90e046c. Nothing here is adopted: the prototypes and the scripts are the
branch `exp/go-rules`.

Up to 200 Go rules, the number of rules is not what hurts. The first one is:
it switches off two cutoffs, so an API edit on lazygit goes from 0.17 to
2.0s. Editing a rule costs a build and a full cold run. A rule with facts
and a CI job without a Go build cache cost most.

### Rules repositories write

A survey of 39 public repositories with their own `go/analysis` analyzers
found 296. One repository holds 108, so the numbers leave it out: 188
analyzers, a median of 2 per repository and a maximum of 27.

- Kinds: 34% syntax only, 60% types, 6% facts, 1% SSA or CFG. The kind comes
  from a text search of the analyzer's package.
- 54% use the shared inspector and 44% walk the files themselves.
- Commits to rules in the last 12 months: a median of 5.5 per repository. 44
  commits added an analyzer.

The synthetic rules below are 40% syntax, 50% types and 10% SSA, one package
each. The collected analyzers ran only on a local machine and are not in
this repository.

### Time against the number of rules

Linux runners with 4 CPUs, five default linters plus N synthetic Go rules,
median of 3, warm Go build cache
([run](https://github.com/golyze/golyze/actions/runs/51023308294)). Each
repository ran on its own runner.

| Repo | Scenario | 0 | 1 | 10 | 50 | 100 | 200 |
|---|---|---|---|---|---|---|---|
| zap | no change | 0.02s | 0.05s | 0.05s | 0.05s | 0.05s | 0.05s |
| | body edit | 0.10s | 0.13s | 0.13s | 0.14s | 0.14s | 0.15s |
| | API edit | 0.16s | 0.35s | 0.36s | 0.37s | 0.39s | 0.42s |
| | go.mod edit | 0.08s | 0.23s | 0.26s | 0.27s | 0.28s | 0.32s |
| | rule edit | | 1.46s | 1.49s | 1.51s | 1.57s | 1.64s |
| | dev-cold | 0.20s | 0.23s | 0.24s | 0.26s | 0.28s | 0.32s |
| lazygit | no change | 0.04s | 0.06s | 0.05s | 0.06s | 0.06s | 0.06s |
| | body edit | 0.17s | 0.19s | 0.19s | 0.20s | 0.21s | 0.22s |
| | API edit | 0.17s | 2.00s | 2.08s | 2.20s | 2.40s | 2.71s |
| | go.mod edit | 0.14s | 1.10s | 1.27s | 1.42s | 1.62s | 2.00s |
| | rule edit | | 2.25s | 2.39s | 2.57s | 2.80s | 3.15s |
| | dev-cold | 1.16s | 1.13s | 1.27s | 1.43s | 1.63s | 2.04s |
| tailscale | no change | 0.04s | 0.06s | 0.06s | 0.07s | 0.07s | 0.07s |
| | body edit | 0.17s | 0.19s | 0.18s | 0.19s | 0.19s | 0.20s |
| | API edit | 0.17s | 4.28s | 5.00s | 5.27s | 5.52s | 6.10s |
| | go.mod edit | 0.42s | 4.81s | 6.01s | 6.50s | 6.86s | 8.27s |
| | rule edit | | 6.04s | 6.98s | 7.68s | 8.36s | 8.98s |
| | dev-cold | 4.67s | 4.80s | 5.81s | 6.26s | 6.69s | 8.14s |

The API edit adds an exported function to the package most packages import.

The chart shows lazygit; at every N the lines are, from the top, rule edit,
API edit, dev-cold and body edit. The steps on the x-axis are not to scale.

```mermaid
xychart-beta
    title "lazygit: time against the number of Go rules"
    x-axis "Go rules" [1, 10, 50, 100, 200]
    y-axis "seconds" 0 --> 3.5
    line [2.25, 2.39, 2.57, 2.80, 3.15]
    line [2.00, 2.08, 2.20, 2.40, 2.71]
    line [1.13, 1.27, 1.43, 1.63, 2.04]
    line [0.19, 0.19, 0.20, 0.21, 0.22]
```

Split into the time without rules, the step at the first rule, and the slope
from 1 to 200 rules:

| Scenario | zap | lazygit | tailscale |
|---|---|---|---|
| body edit | 0.10s + 0.03s + 0.1ms per rule | 0.17s + 0.02s + 0.2ms | 0.17s + 0.02s + 0.1ms |
| API edit | 0.16s + 0.19s + 0.4ms | 0.17s + 1.83s + 3.6ms | 0.17s + 4.11s + 9.1ms |
| go.mod edit | 0.08s + 0.15s + 0.5ms | 0.14s + 0.96s + 4.5ms | 0.42s + 4.39s + 17ms |
| dev-cold | 0.20s + 0.03s + 0.5ms | 1.16s + 0 + 4.6ms | 4.67s + 0.13s + 17ms |

Maximum RSS on lazygit's dev-cold grows from 1.55GB to 2.85GB at 200 rules;
100 syntax rules add nothing to it. The binary is 62MB whatever N is, and golyze never removes old ones (since 2026-12-23 it keeps ten).

### Where it breaks

| What | Observed | Cause |
|---|---|---|
| API edit with any Go rule | 0.17s to 2.0s (lazygit), to 4.3s (tailscale) | Go rules count as `FindsByName`, which turns off the cutoff by referenced objects. The packages are then recomputed one import level at a time (over 12 waves on lazygit), each wave checking the same dependencies again, which is why it can exceed dev-cold |
| go.mod edit with any Go rule | 0.14s to 1.1s, 0.42s to 4.8s | `IgnoresGoMod` is unset, so go.mod's bytes are in every key |
| Adding or editing a rule | 1.5s, 2.3s, 6.0s | A new binary, whose identity is in every key, so the built-in checks run again too. On macOS the build takes 0.5 to 1.1s and the first start of the new binary another 0.33s |
| CI with an empty Go build cache | 0.3s to 37s (zap), 0.9s to 29s (lazygit), 7.5s to 53s (tailscale) at 10 rules | The binary links every built-in linter, so all of them are compiled |
| One rule with facts | dev-cold 1.13s to 2.61s and 1.5GB to 3.1GB (lazygit); 28s on tailscale, on a runner where 100 rules without facts take 9.7s | The standard library's facts are dropped when one analyzer is unknown, and every dependency is checked with its function bodies. The memory limit is not the main cause: 8GiB gave 9.9s against 11.1s (macOS). Since then only the rule and what it takes run on dependencies |
| Many pattern rules | dev-cold 0.65s, 1.0s, 4.9s and 8.9s at 1, 10, 100 and 200 rules on lazygit; the same conventions as Go rules take 1.7s at 200 | Each rule matches every call, and each attempt allocates a map. Fixed since |
| A rule that never returns | The run hangs and names nothing. kuma's `apilinter` recurses forever on lazygit | No limit and no progress output. Since then the run names the rule and the package after 10s; there is still no limit |
| A rule with unsynchronized package state | The whole process dies, built-in results included. gVisor's `checklinkname` did | Packages are analyzed in parallel. The stack trace names the rule |
| A rule with facts named like a built-in analyzer | No findings and no error for `ctrlflow` and `nilness`; 29 under another name | `depTiers` was looked up by name. Fixed since |

A panic or an error in a rule is reported with the rule and the package. A
slow rule showed only with `-v -timing`; since then, one that takes 10s on a
package is also named while it runs.

### Other runners

The same synthetic rules without built-in linters
([run](https://github.com/golyze/golyze/actions/runs/51025229819)).
multichecker keeps no cache of findings, and golangci-lint v2.16.0 runs the
rules as a module plugin.

| lazygit | multichecker, 1 to 200 rules | golangci-lint, 1 to 200 rules |
|---|---|---|
| body edit | 1.9s to 7.0s | 1.9s to 3.7s |
| API edit | not measured | 26s to 28s |
| rule edit, build included | 1.5s to 7.5s | 12s to 16s |

golangci-lint reads compiled export data, so an API edit recompiles the
packages that import the edited one.

Findings: every difference from multichecker is by design. golyze leaves out
generated files, keeps one issue per line, and reads a package only together
with its tests. That was checked with 1 to 200 synthetic rules on zap and
lazygit, 37 collected analyzers without facts on lazygit and tailscale, and
5 with facts on lazygit.

### Candidates

Three prototypes ran interleaved with main on the same runner, 5 to 7
samples, with the same output in every sample
([run](https://github.com/golyze/golyze/actions/runs/51025229819)). Two
copies of main differ by 0.9% (median) and 3.2% (maximum).

| Repo, rules | Scenario | main | cutoffs | + per-rule cache | cutoffs + small worker | all three |
|---|---|---|---|---|---|---|
| lazygit, 100 | API edit | 2.00s | 0.19s | 0.19s | 0.21s | 0.22s |
| | go.mod edit | 1.39s | 0.16s | 0.16s | 0.18s | 0.18s |
| | rule edit | 2.48s | 2.58s | 1.24s | 1.17s | 0.66s |
| | body edit | 0.19s | 0.18s | 0.19s | 0.21s | 0.22s |
| | dev-cold | 1.40s | 1.41s | 1.40s | 1.82s | 1.85s |
| tailscale, 10 | API edit | 7.65s | 0.29s | 0.31s | 0.36s | 0.37s |
| | go.mod edit | 8.93s | 0.63s | 0.64s | 0.92s | 0.93s |
| | rule edit | 10.85s | 10.90s | 5.78s | 4.79s | 5.14s |
| | body edit | 0.27s | 0.27s | 0.29s | 0.33s | 0.34s |
| | dev-cold | 8.83s | 8.92s | 8.86s | 11.50s | 11.45s |

The columns with the cache or the small worker also link without DWARF, which
alone made rule edits 11 to 23% faster
([run](https://github.com/golyze/golyze/actions/runs/51023308294)). The
tailscale rule edited here uses SSA, for which the per-rule cache computes
the standard library's control flow facts again; on zap with 10 rules that
made it no faster than main. The 37 collected analyzers agree on macOS: an
API edit on tailscale went from 2.10s to 0.14 to 0.17s, and a rule edit from
3.65s to 1.32s with all three.

| Order | Candidate | Helps | Upper bound | Prototype | Risk of stale results | Asked of rule authors | Size |
|---|---|---|---|---|---|---|---|
| 1 | Keep the cutoffs for Go rules whose source never looks objects up by name or reads files, found by scanning it | API and go.mod edits | the time without Go rules | lazygit 2.00s to 0.19s and 1.39s to 0.16s | A lookup the scan misses loses findings, as a rule wrongly treated this way did. 84% of the surveyed analyzers show no such lookup in a text search; the scan itself is not written | nothing | Small to medium |
| 2 | Bind pattern variables without maps | many pattern rules | not known | lazygit at 200 rules 6.5s to 3.0s (macOS, loaded machine) | none | nothing | Small |
| 3 | Link the binary without DWARF | rule edits | the link's share of the build | rule edits 11 to 23% faster | none | nothing | One flag |
| 4 | Run Go rules in a small worker process without the built-in linters | rule edits, CI, crashes of rules | on macOS, build and first start 0.85s to 0.29s | lazygit 2.48s to 1.17s; [CI with an empty Go cache](https://github.com/golyze/golyze/actions/runs/51025241124) 31s to 11s (zap), 50s to 17s (lazygit) | Low | nothing | Medium. Type checks twice: dev-cold 22 to 35% slower, and up to about 3GB more memory (estimate) |
| 5 | Cache results per rule, by the hash of the rule's packages | rule edits | one rule alone: 0.27s of analysis on lazygit (macOS) | lazygit 2.48s to 1.24s | Medium: the key must hold options, levels, shared packages and dependencies | nothing | Medium |
| 6 | Keep the standard library's built-in facts when a rule has its own, and run only that rule on dependency bodies | rules with facts | not known | none | Medium | nothing | Medium |

Candidates 1, 2 and 6 are adopted (see the [improvement
log](#improvement-log)). Candidate 1 came first: it has the largest effect on what happens most, Go
edits, and changes neither the process layout nor what authors write.

Not worth doing now:

- Sharing one walk among rules, with a helper API: a rule costs 0.5 to 17ms
  on a cold run, and most repositories have a few.
- A daemon: body edits meet the 0.3s target without one, and it would still
  have to build an edited rule.
- Declarations by authors: a wrong one loses findings silently. They could
  add to the scan for the analyzers it rejects.
- Doing nothing: every API edit in a repository with one Go rule costs about
  a cold run.

Correctness of the prototypes: random sequences of 40 edits on zap (rules
added, edited and removed, a shared rule package, options, levels, Go files,
and go.mod for the cutoffs) matched an uncached run after every step, 18
sequences in all. Four variants broken on purpose were all caught. The first
version of the sequences missed one of them, because the rules using the
shared package reported nothing on zap; they do now, and one sequence each
of the three prototype combinations and three of the cutoffs alone ran
after that change.

### Targets to decide

Proposed for up to 100 Go rules without facts, on 4 CPUs. That is about four
times the largest rule set surveyed. Status is main at 100 rules on zap,
lazygit and tailscale.

| Scenario | Proposed | Main | Prototypes |
|---|---|---|---|
| no change | 0.1s | met: 0.05s, 0.06s, 0.07s | met |
| body edit | 0.3s | met: 0.14s, 0.21s, 0.19s | met without the small worker; 0.33s on tailscale with it |
| API edit | 0.3s | missed: 0.39s, 2.40s, 5.52s | met: 0.27s, 0.19s, 0.29s (tailscale at 10 rules) |
| go.mod edit | 0.3s, or twice the time without rules | met on zap, missed on the others: 0.28s, 1.62s, 6.86s | met: 0.13s, 0.16s, 0.63s (tailscale at 10 rules) |
| rule edit | 1s on repositories the size of lazygit | missed: 1.57s, 2.80s, 8.36s | met with all three: 0.63s, 0.66s; tailscale 4.8s at best |
| dev-cold | 1.5 times the time without rules | met: 1.40, 1.41, 1.43 | met by candidates 1 and 5, missed with the small worker |

The present goal gives Go rules 0.3s after a one-file change in daemon mode.
Body edits meet it without a daemon, and with candidate 1 API edits would
too, so the condition can go.

### A check on pull requests

Proposed: one more job in the bench, on lazygit with synthetic rules. It
times API, go.mod and rule edits at 10 rules and dev-cold at 10 and at 100,
base and head interleaved, 5 samples, and fails when a median is over 10%
slower. It would take about 6 minutes next to the existing jobs (estimate
from the times above). Resampling the A/A runs gives a false alarm in 0 to
0.5% of the scenarios at 5 samples, so about 1% of the runs. A 5% limit would
raise that to 0.3 to 1.6% per scenario.

## Improvement log

Each entry is one adopted change with numbers from the CPU profiler
(`golyze run -cpuprofile`, pprof `Duration` is wall time of the profiled run,
`Total samples` is CPU time).

### 2027-01-02: checkouts of a repository share what golyze found

The keys of cached packages had absolute file names, so a new `git worktree` started without
a cache, and `golyze run --new` computed each package for the working tree and again for the
copy of the code before the change. Keys now have the names below the repository, and an
entry from another checkout gets the names of this one. Runs with Go rules share nothing, as
before.

4 CPUs on darwin/arm64, recommended rules, medians of 5 interleaved runs of each binary on a
machine with other work:

| Repository | situation | wall | CPU | packages | memory |
|---|---|---|---|---|---|
| zap | first run in a second checkout | 0.32 to 0.16s | 0.39 to 0.24s | 39 to 0 | 175 to 82 MB |
| lazygit | first run in a second checkout | 1.08 to 0.38s | 1.63 to 0.66s | 198 to 0 | 907 to 219 MB |
| caddy | first run in a second checkout | 1.38 to 0.66s | 1.94 to 0.78s | 432 to 0 | 897 to 261 MB |
| lazygit | `--new` without a cache | 4.91 to 4.52s | 4.99 to 4.03s | 396 to 200 | the same |
| caddy | `--new` without a cache | 3.84 to 3.81s | 4.67 to 3.81s | 864 to 434 | the same |

Runs without a cache and after an edit cost the same as before, within 2%.

Rejected: sharing with Go rules too. On lazygit with published analyzers, the first run in a
second checkout took 0.70 instead of 4.31s of CPU time. But a rule may read files that no key
has, or decide by the directories above the repository.

### 2027-01-02: an edit no longer has every package checked again that uses a module which imports this one

Facts from the bodies of other modules (2026-12-30, below) made an entry depend on the
sources of the module that it asked about and of all below that. Some modules import the one
that uses them: `debugui` imports ebiten, `imgcrypt` containerd, `setec` tailscale and
`fancyfs` fyne. So an edit of any file there had each package checked again that asked about
such a module, 21 on ebiten, with the same result every time. The API and facts of the main
module's packages now stand for their sources ([Cache](design.md#cache)).

CPU time of a run after a comment was appended to the most-imported package, 4 CPUs on
darwin/arm64, medians of four edits that alternate between the builds. "Before the facts" is
main at 214d83cc:

| Repository | rules | before the facts | before | after |
|---|---|---|---|---|
| ebiten | default | 0.10s | 0.31s | 0.11s |
| fyne | default | 0.36s | 0.50s | 0.36s |
| fyne | with published analyzers | 0.41s | 0.92s | 0.42s |
| containerd | with published analyzers | 0.30s | 0.81s | 0.29s |

The nightly Bench run of 2026-12-30 showed it. Pull requests did not, since none of the
repositories that they measure is imported by its own dependencies.
`TestEditBelowAnotherModule` in `internal/engine` counts the packages that such an edit
computes.

### 2027-01-02: an edit of go.mod checks less, in fewer waves

With Go rules that read files, each edit of go.mod had every package checked again, since such a
rule can read go.mod. Of the published analyzers, errcheck and bodyclose read files, but only
the sources of the package or one that an option names. Go rules now depend on go.mod when
their source has a string that can be a part of its name.

That alone made another version of a dependency slower: what imports it was then computed one
import level at a time, and each wave type-checks again what its packages import. But which
packages of the module cache change is known from their versions, before anything is computed. They are
now in one wave, with what has to be computed after them for certain.

CPU instructions in billions (the wall time on the machine was noise) and peak memory, 3 CPUs on
darwin/arm64. A comment in go.mod, with the published analyzers, medians of 4 runs:

| Repository | before | after | packages | memory |
|---|---|---|---|---|
| lazygit | 28.2 | 3.5 | 132 to 0 | 1878 to 162 MB |
| lo | 9.3 | 1.5 | 13 to 0 | 669 to 78 MB |
| sentry-go | 7.4 | 1.8 | 36 to 0 | 436 to 83 MB |
| zap | 4.7 | 1.5 | 32 to 0 | 296 to 75 MB |
| cobra | 3.9 | 0.3 | 4 to 0 | 200 to 44 MB |

Another version of a dependency, one run each. "Rules alone" has the first change without the
second:

| Repository, module | rules | no cache | before | rules alone | after | waves |
|---|---|---|---|---|---|---|
| helm, x/text | published | 47.8 | 38.6 | 224.2 | 37.9 | 1, 33, 1 |
| caddy, x/crypto | published | 47.6 | 34.0 | | 33.9 | 1, -, 1 |
| zap, goleak | published | 10.7 | 4.9 | | 4.4 | 1, -, 1 |
| helm, x/text | recommended | 17.7 | 25.8 | | 17.7 | 5, -, 2 |
| caddy, otel/sdk | recommended | 14.8 | 22.8 | | 21.2 | 6, -, 4 |
| prometheus, miekg/dns | recommended | 54.4 | 18.8 | | 18.1 | 2, -, 1 |
| golangci-lint, color | recommended | 10.0 | 8.9 | | 8.8 | 4, -, 3 |

The findings were those of a run without the cache each time.

### 2026-12-30: an edit reads the types of other modules from the cache

A run after an edit parsed and checked again the packages of other modules that the edited
package imports. On gitea and others that was more than half of the work. Their types are now
in the cache ([Cache](design.md#cache)).

Runs after an edit, with the rules that `go vet` and staticcheck run by default, 4 CPUs on
linux/amd64, medians over random
files. Each file was edited twice: the first time, the cache mostly lacks the types that it
needs, and the run stores them.

| Repository | files | first edit, before | after | second edit, before | after |
|---|---|---|---|---|---|
| prometheus | 11 | 0.33s | 0.32s | 0.34s | 0.22s |
| gitea | 14 | 0.36s | 0.33s | 0.39s | 0.31s |
| gh-cli | 12 | 0.23s | 0.18s | 0.23s | 0.18s |
| lazygit | 9 | 0.27s | 0.27s | 0.29s | 0.27s |
| tailscale | 4 | 0.27s | 0.27s | 0.27s | 0.25s |

- Storing takes up to about 100ms of a first edit: the slowest one on gitea went from 0.53s to
  0.62s, in one run each.
- Cold runs store nothing.
- After an edit of every file, the types take 23 MB on prometheus and 16 MB on tailscale. With
  export data larger than the source kept as well, it was 57 and 162 MB, and the second edit
  took 0.21s on prometheus and 0.23s on tailscale.
- With the published analyzers nothing changes, since some of them read positions.

### 2026-12-30: a change of a widely used type takes fewer waves

A package waited until all that it imports was decided, even when it refers to something
that has changed. So a new field in a struct had its importers computed one import level at a
time, and each wave type-checks again what its packages import. A package now joins the
wave of the packages that it waits for when it has to be computed in any case.

A run after a new field, with `golyze:recommended`, 4 CPUs on linux/amd64, one run each. The
packages computed are the same:

| Repository, struct | cold | before | after | waves | packages |
|---|---|---|---|---|---|
| gitea, `repo.Repository` | 3.2s | 8.5s | 3.8s | 21 to 7 | 382 |
| tailscale, `tailcfg.Node` | 3.4s | 6.0s | 3.6s | 17 to 8 | 328 |
| prometheus, `labels.Label` | 2.3s | 4.1s | 2.4s | 11 to 5 | 79 |
| gh-cli, `iostreams.IOStreams` | 1.3s | 2.3s | 1.2s | 12 to 5 | 466 |

52 random edits of helm, gh-cli, caddy and lazygit, about half of them of a struct or an interface, gave
the same output with the cache as with `--no-cache` each time, with all built-in rules.

### 2026-12-30: a new pure function no longer has every importer checked again

The digest of a package's facts also covered which functions never return, wrap Printf,
are pure or never return nil. So with the built-in rules alone, a new function without side
effects had all packages checked again that import its package, directly or not. That took
longer than a run without a cache. The facts are now with the function that they are about,
as contextcheck's entries are since the entry below.

A run after a new exported function, with `golyze:recommended`, 4 CPUs on linux/amd64, one
run each. The function is `func AddedXyz(x int) int { return x + 1 }`, or one that panics:

| Repository | pure, before | after | panics, before | after |
|---|---|---|---|---|
| tailscale | 7.3s | 0.36s | 7.0s | 0.37s |
| prometheus | 4.8s | 0.26s | 4.7s | 0.29s |
| gh-cli | 2.2s | 0.28s | 2.3s | 0.30s |
| helm | 2.1s | 0.27s | 1.9s | 0.27s |

The edit that the benchmarks make added an empty function, which has none of these facts, so
they did not show it. It now adds a pure one. 54 random edits of helm, lazygit, caddy and quic-go, which make functions panic
or add such ones, gave the same output with the cache as with `--no-cache` each time, with
all built-in rules.

### 2026-12-30: a new function no longer has every importer checked again

contextcheck has one fact for a package, with an entry for each function. The digest of a
package's facts covered it, so with contextcheck as a Go rule, a new function in a package
that imports `context` had all packages checked again that import it, and those that
import them, one level at a time. That took longer than a run without a cache. Now an importer
depends on the entries of the functions and types that it refers to
([design.md](design.md#cache)).

A run after a new exported function, with `golyze:recommended` and the 11 published
analyzers, 4 CPUs on linux/amd64. One run before, the median of 3 after. The function is
added to a package that imports `context` and that many others import:

| Repository | before | after |
|---|---|---|
| tailscale | 15.3s | 0.64s |
| prometheus | 11.4s | 0.36s |
| rclone | 11.2s | 0.73s |
| containerd | 4.8s | 0.62s |
| gh-cli | 4.7s | 0.43s |
| helm | 4.5s | 0.56s |
| coredns | 3.6s | 0.28s |
| golangci-lint | 2.7s | 0.31s |
| lazygit | 1.9s | 0.29s |
| ent | 1.3s | 0.12s |

Cold runs take as long as before. 54 random edits of helm, coredns, ent and golangci-lint,
most of which put a call with a new context into a function, gave the same output with the
cache as with `--no-cache` each time.

### 2026-12-30: contextcheck reads the bodies of called functions only

With contextcheck as a Go rule, golyze type-checked the bodies of every dependency that
imports `context`, built their SSA forms and ran contextcheck on them. contextcheck has one
fact for a package, a map with an entry for each function, but looks up only the functions
that the analyzed package calls. So golyze now computes the entries of those, and of the
functions that these call, as it does since #1323 for the facts about single functions.

Cold runs with `golyze:recommended` and the 11 published analyzers, 4 CPUs on
linux/amd64, one or two runs that take turns with the previous commit:

| Repository | Time before | after | CPU time before | after | Peak memory before | after |
|---|---|---|---|---|---|---|
| prometheus | 13.6s | 6.1s | 49.3s | 21.8s | 3.9 GB | 3.0 GB |
| tailscale | 13.3s | 7.3s | 43.0s | 26.5s | 3.0 GB | 3.0 GB |
| gitea | 9.5s | 6.7s | 34.5s | 23.8s | 3.0 GB | 3.0 GB |
| rclone | 6.3s | 4.3s | 23.4s | 15.9s | 3.0 GB | 3.0 GB |
| goreleaser | 4.4s | 2.6s | 16.2s | 9.0s | 3.0 GB | 2.9 GB |
| xtext | 3.5s | 3.0s | 12.2s | 11.0s | 3.0 GB | 3.0 GB |
| gh-cli | 3.5s | 2.9s | 12.7s | 10.3s | 2.9 GB | 2.9 GB |
| helm | 3.2s | 2.4s | 10.9s | 7.2s | 2.9 GB | 2.6 GB |
| containerd | 3.2s | 2.7s | 11.9s | 9.6s | 2.9 GB | 2.9 GB |
| coredns | 3.0s | 2.3s | 10.7s | 8.0s | 2.9 GB | 2.9 GB |
| otel | 2.6s | 2.7s | 9.9s | 10.0s | 2.9 GB | 3.0 GB |
| caddy | 2.6s | 1.8s | 9.6s | 6.3s | 2.9 GB | 2.5 GB |
| controller-runtime | 2.4s | 1.9s | 9.0s | 7.0s | 2.9 GB | 2.9 GB |
| lazygit | 1.9s | 1.6s | 6.9s | 5.8s | 2.7 GB | 2.2 GB |

The findings are the same on these and on seven smaller repositories, whose times differ by
0.2s at most. Runs without contextcheck do not change.

The comparison found a mistake in the facts on demand of #1323: golyze could not check a
function apart when a parameter has the name of a type or package in the signature, as in
`func f(url *url.URL)`. It then had no fact.

### 2026-12-30: a fact no longer keeps the package that it is about

contextcheck exports its fact as a pointer to a field of the struct that it works with.
That struct has the analyzer's pass, so each fact kept the syntax, the types and the SSA
form of its package until the end of the run. On prometheus with the published analyzers,
no more than five SSA forms were in use at any time, while the live heap grew to 4.2 GB
and collecting garbage took 30% of the CPU time. golyze now keeps a copy of the value
that a fact points to, once the analyzer is done with the package.

Cold runs with `golyze:recommended` and the 11 published analyzers, 4 CPUs on
linux/amd64, medians of 1 or 2 that take turns with the previous commit:

| Repository | Time before | after | Peak memory before | after |
|---|---|---|---|---|
| tailscale | 24.7s | 15.9s | 7.3 GB | 3.0 GB |
| prometheus | 19.7s | 15.1s | 6.6 GB | 3.9 GB |
| rclone | 10.6s | 6.5s | 5.6 GB | 3.0 GB |
| goreleaser | 7.8s | 5.0s | 3.4 GB | 3.0 GB |
| gh-cli | 4.4s | 3.6s | 3.1 GB | 2.9 GB |
| helm | 4.0s | 3.5s | 2.9 GB | 2.9 GB |
| coredns | 4.0s | 3.1s | 3.1 GB | 2.9 GB |
| caddy | 3.0s | 2.9s | 3.0 GB | 3.0 GB |

The findings are the same on all eight. Runs without contextcheck do not change.

### 2026-12-30: less runs alone between the listing and the analysis

An execution trace shows one busy CPU of four between the end of the listing and the
start of the analysis, for about 0.1s on helm. Two parts of it now use all CPUs, and one
does less:

- The types of the standard library that golyze carries were decompressed one after the
  other while the work was planned (23ms on helm). Each is now decompressed in the task
  that would parse the package, and not at all when the package is not needed. The
  decompressors are used again.
- The packages of the graph are made from the listing in parallel.
- Copies of packages that only a test needs are merged by a hash of all that is in them.
  A package whose import path occurs once has no copy and is no longer hashed.

Cold runs with `golyze:recommended` that take turns with the previous commit, 4 CPUs on
linux/amd64, medians of 9 to 15:

| Repository | before | after |
|---|---|---|
| zap | 188ms | 172ms |
| echo | 360ms | 339ms |
| river | 472ms | 443ms |
| caddy | 717ms | 696ms |
| rclone | 1.87s | 1.78s |
| gh-cli | 1.31s | 1.25s |
| helm | 855ms | 859ms |
| coredns | 951ms | 949ms |

The findings are the same on the 10 modules compared.

Not adopted: starting to parse a dependency as soon as one needed importer refers to it,
where it waits for all its importers now. The CPUs are busy by then anyway, and the times
did not change.

### 2026-12-30: packages are listed with more of the work at the same time

On an empty cache golyze's own lister takes 20 to 30% of a run with
`golyze:recommended`, and less of it ran in parallel than it seemed:

- The directories that the patterns match were read one after the other: 37ms on helm,
  70ms on rclone. They are now read together.
- A package read its imports one after the other, and two importers of the same package
  each read it: 5 to 10% of all reads. An import is now read once, and the imports of a
  package at the same time. A package holds no place for reading while it waits.
- For each package with tests, a walk through all that the test imports looked for
  packages to list again, 45ms in all on gh-cli. It now marks the nodes, where it had
  filled a map, and stops at the standard library.
- go/build resolved the symbolic links of each directory to find the root that it is
  below, which nothing here reads.

Cold runs with `golyze:recommended` that take turns with the previous commit, 4 CPUs on
linux/amd64, medians of 5 to 9:

| Repository | Listed, before | after | Whole run, before | after |
|---|---|---|---|---|
| rclone | 342ms | 245ms | 1.70s | 1.63s |
| gh-cli | 263ms | 167ms | 1.17s | 1.09s |
| coredns | 220ms | 197ms | 0.93s | 0.87s |
| helm | 203ms | 182ms | 0.77s | 0.73s |
| caddy | 183ms | 159ms | 0.74s | 0.72s |
| prometheus | 394ms | 349ms | 2.43s | 2.38s |
| echo | 57ms | 54ms | 0.33s | 0.33s |

Up to 16 directories are read at a time on 4 CPUs, as more help while files are not in
memory yet: after dropping the page cache, helm is listed in 516ms with 16 places and in
561ms with 4 (before this change: 571ms).

The listings equal those of `go list` on the 17 of 22 modules that golyze lists itself
here, for three platforms and with cgo.

### 2026-12-30: exhaustive lists the facts of dependencies only where they are read

`exhaustive` requires two analyzers that end each run by listing every fact about the
package and all that it imports, to make their result. On a dependency nothing takes that
result, only the facts, and the lists grow with the depth of the import graph. For these
two, known by the types of their facts, `AllObjectFacts` now returns only the package's
own facts where the result has no reader. The list that is made is allocated once, in its
final size, for any analyzer.

Cold runs with `golyze:recommended` and the 11 published analyzers of `bench/published`,
taking turns with the previous commit, 4 CPUs on linux/amd64, medians of 3 to 5 (two
runs of tailscale):

| Repository | before | after | CPU time | Peak memory |
|---|---|---|---|---|
| coredns | 5.04s | 4.01s | -22% | 3.2 to 3.1GB |
| helm | 4.88s | 4.02s | -21% | 3.2 to 2.9GB |
| gh-cli | 5.22s | 4.57s | -15% | 3.1 to 3.0GB |
| goreleaser | 7.76s | 7.16s | -7% | 3.9 to 3.4GB |
| caddy | 3.26s | 3.04s | -8% | 3.0 to 3.0GB |
| containerd | 5.57s | 5.24s | -8% | 3.1 to 3.1GB |
| lazygit | 2.12s | 2.05s | -3% | 2.8 to 2.7GB |
| zap | 0.63s | 0.63s | 0% | 0.8 to 0.7GB |
| tailscale | 22.3s | 23.0s | -2% | 8.3 to 7.2GB |

The findings are the same on all nine.

### 2026-12-30: the IR of a function is built only when a check can report in it

In a cold run with `golyze:recommended`, building staticcheck's IR took about 70% of the
time of all analyzers (prometheus: 2.3 of 3.2s CPU). 21 checks read it, and most look for
something that the syntax shows: a call of `regexp.MustCompile`, an assignment to an
element of a map, a call of the function itself. Each of these checks now says which
functions it can report in (`internal/third_party/staticcheck/needs.go`), and the others
get no body in the IR. One check in the run that has not said so, such as SA4006, has
all functions built as before. So this helps `golyze:recommended`, and not a
configuration with every check of staticcheck.

On prometheus the IR of 18% of the functions is left, with 24% of the source. Cold runs
that take turns with main on 22 modules, 3 to 6 each, 4 CPUs on linux/amd64: wall time
0.903 in the geometric mean, CPU time 0.883. A selection:

| Repository | before | after | CPU time |
|---|---|---|---|
| prometheus | 3.18s | 2.57s | -21% |
| coredns | 1.46s | 1.18s | -18% |
| gh-cli | 1.97s | 1.65s | -15% |
| rclone | 2.59s | 2.32s | -11% |
| tailscale | 4.28s | 3.99s | -8% |
| golangci-lint | 0.82s | 0.82s | -2% |

The findings are the same on all 22. Few of these checks report anything there, so two
other tests look for a condition that is too narrow: upstream's test data of each check
runs with only the functions that it asked for, and with SA4017 changed to report every
function that could be pure by its signature, its 1,009 findings on the 22 modules stay the
same.

### 2026-12-30: contextcheck runs only where a package imports context

With contextcheck as a Go rule, golyze type-checked the bodies of every dependency and
of the standard library, and built their SSA forms. But contextcheck returns at once
on a package that does not import `context` itself: on caddy, on 545 of 745
dependencies and 226 of 242 packages of the standard library. Such a package is now
checked as if contextcheck were off. What golyze's copy of ctrlflow told about its
functions is computed when a package that contextcheck runs on asks.

Cold runs with `golyze:recommended` and the 11 published analyzers of
`bench/published`, 4 CPUs on linux/amd64. Medians of 3 for the first four, which take
turns with main, and one run of each for the others:

| Repository | before | after | CPU time | Peak memory |
|---|---|---|---|---|
| zap | 1.32s | 0.70s | -48% | 1.8 to 0.8GB |
| lazygit | 3.22s | 2.41s | -25% | 3.0 to 2.9GB |
| caddy | 6.53s | 3.61s | -45% | 3.2 to 3.0GB |
| helm | 8.62s | 5.04s | -41% | 3.2 to 3.2GB |
| golangci-lint | 3.59s | 2.01s | -52% | 2.9 to 2.6GB |
| containerd | 8.59s | 5.38s | -39% | 3.1 to 3.1GB |
| gitea | 21.62s | 17.98s | -20% | 6.5 to 5.6GB |
| prometheus | 23.95s | 20.95s | -18% | 9.0 to 7.5GB |
| tailscale | 31.76s | 23.86s | -30% | 7.7 to 7.9GB |

The findings are the same on all nine. Without contextcheck nothing changes.

Not done: contextcheck reads facts of directly imported packages only, so it could also
skip those that no chain of packages with `context` leads to from a linted one. That is
3% of the source of such dependencies on prometheus, 12% on tailscale and 20% on helm.
The facts in a cache entry would then depend on which packages the run lints.

### 2026-12-30: staticcheck's IR of a large package is built on several CPUs

The `server` package of nats-server has 14MB of source with its tests. Building its IR
took 2.5s of a cold run of 9s on one CPU, for which a third of the checks wait, while
the other three CPUs had nothing left to do. The functions of a package are now built on several
goroutines when there are 512 or more. Medians of cold runs that alternate with main, 4
CPUs on linux/amd64:

| Repository | before | after | CPU time |
|---|---|---|---|
| nats | 9.17s | 8.02s | +3% |
| tailscale | 6.39s | 6.13s | -2% |
| prometheus | 4.55s | 4.58s | +1% |
| containerd | 2.27s | 2.25s | +1% |
| lazygit | 1.59s | 1.56s | -1% |

Elsewhere other packages keep the CPUs busy, so the time stays about the same. The
findings are the same.

### 2026-12-30: the staticcheck copy shares lists of nodes

A CPU profile over cold runs on 22 modules showed that about 60 checks of the
staticcheck copy each go past every node of a package. The copy now makes lists of the
nodes by type once for each package, and the checks go over those they need. The
profile also showed work for nothing, which is gone:

- S1032 looked at every function of a package that never calls `sort.Sort`, and patterns
  for functions that a package imports but does not use were tried on all its calls.
- SA1019 collected the deprecations of all dependencies for each package.
- SA4031 went over all method sets of the package for each `if` with a comparison to nil.
- printf asked for the fact of every called function, also of those without an `...any`.
- Patterns compared the operands of an expression before the operator.

Together with facts on demand (the next entry), against the main before both, with 4 CPUs
on linux/amd64, medians of 7 or 9 cold runs that alternate with main:

| Repository | main | Both changes | CPU time |
|---|---|---|---|
| golangci-lint | 1.01s | 1.00s | -1% |
| caddy | 1.40s | 1.33s | -5% |
| helm | 1.44s | 1.42s | -4% |
| prometheus | 4.30s | 4.20s | -4% |

With all 208 rules of staticcheck, govet and unused, one cold run on each of the 22
modules: 10% less wall time and 7% less CPU time in the geometric mean, and 20% less on
nats (11.4s to 9.2s). The findings, up to 7,759 in one module, are the same in all of
them.

Facts on demand also cost an edit up to 4% more CPU time: each run after an edit analyzed
the same functions of other modules again. The answers are now in the cache. An edit of
`pkg/i18n` in lazygit takes 1% less CPU time than on main, and one of `zapcore` in zap 3%
less. Keeping only the answers that took 200µs or more to find made no difference to a
cold run, so all are kept.

A new profile for PGO, from runs of the current code, brought nothing that 22 alternating
runs could tell from noise.

### 2026-12-30: facts from the bodies of other modules, for the functions that are asked about

This one buys findings, not time. A call of a printf wrapper in another module is now
checked, and code after a call that never returns is no longer taken as reachable
([Facts and dependency packages](design.md#facts-and-dependency-packages)). Until now
these facts were left out, because computing them for whole packages makes a cold run
1.5 to 1.9 times as long, and 4.2 times on prometheus.

Cold runs of the recommended rules, 4 CPUs on linux/amd64, medians of 5 to 20 runs that
alternate with main:

| Repository | main | Facts on demand | CPU time |
|---|---|---|---|
| golangci-lint | 0.96s | 0.99s | +1 to +4% |
| caddy | 1.11s | 1.16s | +3 to +4% |
| helm | 1.25s | 1.30s | +4% |
| prometheus | 3.68s | 3.75s | +1% |

The first version took 7 to 12% more CPU time. Most of that was nilness, which SA4023
reads: it followed every call that a returned value depends on, through as many
modules as it leads. It now asks first whether a result is never nil. A function that
returns a literal nil answers that by its syntax, which ends most of these chains, and
only a comparison that SA4023 would report is looked at in full. Functions that are not
exported wait until a check of their package asks.

The 24, 19, 2 and 220 findings in these repositories stay the same: a released project
has fixed what the facts find.

### 2026-12-30: a new listing after an edit reads only what can have changed

An edit that changes the imports needs a new listing, and golyze read the directory
of every package again for it, most of them dependencies. That was 214 of the 273ms
of the listing on prometheus, and 234 of 393ms on tailscale. It now takes the
dependencies from the listing before, except those in the directory of an edited
file. Imports, test copies and errors are still worked out for every listing.

The 234 edits of `bench replay` on Linux runners with 4 CPUs, against main at
611576ce on the same runner, with 95% confidence intervals from resampling the edits
([run](https://github.com/golyze/golyze/actions/runs/52555630869)). The 25 edits are
those that need a new listing, without the 4 of go-sqlite3, whose time is cgo's:

| Sum | before | after | after / before |
|---|---|---|---|
| Listing, 25 edits | 5.1s | 3.2s | 0.637 (0.589 to 0.697) |
| Wall time, 25 edits | 8.9s | 7.1s | 0.797 (0.749 to 0.852) |
| Wall time, the 205 other edits | 56.0s | 56.1s | 1.002 (0.989 to 1.018) |
| Wall time, all 234 edits | 70.2s | 68.2s | 0.970 (0.949 to 0.989) |

The findings of all 234 edits equal those of a run on an empty cache. With 120
random additions and removals of an import in fyne, prometheus and tailscale, every
field of the listing equals that of one that reads all directories. golyze leaves 22
of them to `go list` either way, such as an import cycle.

Taking the settings of the go command from the listing before too would save about
20ms more of each of these listings. An update of Go behind the same path would then
go unnoticed until go.mod changes, so they are still read.

### 2026-12-29: an edit of a file that go leaves out keeps the package listing

go lists a file that its constraint or its name leaves out of the build, and reads
nothing of it below the package clause. golyze listed all packages again after an
edit of one. It now does so only when the text before the package clause changed, or
the file would be in the build.

`util/linuxfw/nftables_runner_test.go` of tailscale, which is for Linux only, edited
on macOS with `GOMAXPROCS=4` and `CGO_ENABLED=0`, medians of 6: 487ms before, 107ms
after, with the same findings. Of the 234 edits of `bench replay`, at least 13 are in files
that macOS leaves out and none in one that Linux does, so the replay on Linux shows
no difference
([run](https://github.com/golyze/golyze/actions/runs/52518682601)).

### 2026-12-29: cache entries without gob

A run after an edit reads the entry of every package. On tailscale these are
2,219 entries, and gob prepares to read the types anew for each: 36us for an empty
one, of which 1,557 bytes describe types. It also writes a hash as 32 numbers. An
entry now has a form of its own, and gob only for what few packages have, such as
suppressions.

The 234 edits of `bench replay` on Linux runners with 4 CPUs, against main at
9a9dd0c7 on the same runner, with 95% confidence intervals from resampling the
edits ([run](https://github.com/golyze/golyze/actions/runs/52518682601)). The
right column compares main with itself
([run](https://github.com/golyze/golyze/actions/runs/52515163109)):

| Sum over the edits | before | after | after / before | main / main |
|---|---|---|---|---|
| Reading the entries | 9.8s | 4.4s | 0.450 (0.436 to 0.465) | 0.989 (0.977 to 1.000) |
| Wall time | 70.1s | 64.5s | 0.920 (0.906 to 0.933) | 1.007 (0.996 to 1.019) |
| CPU time | 161.9s | 143.8s | 0.888 (0.860 to 0.910) | 1.007 (0.994 to 1.023) |

- **The findings** of all 234 edits equal those of a run on an empty cache, and as
  many packages are computed as before.
- **The cache** is smaller: tailscale 15.1 to 13.8 MiB, prometheus 7.6 to 7.0 MiB,
  lazygit 4.3 to 2.9 MiB.
- **Where the rest is**, as the most that each could save of the wait before this
  change. The phases of a run follow each other, so the time of one is its bound.
  The second is by the number of packages, not their time. The last two are the mean
  of 7 edits on macOS, whose task graphs were played again with the tasks in
  question costing nothing or a fourth, applied to the edits that compute one or two
  packages.

| Candidate | Most it could save |
|---|---|
| Read no entries at all | 14% |
| Compute no package again whose result stays the same | 7% |
| List the packages again only when an edit changes the list | 6% |
| Take the types of dependencies from the cache | 6%, but 47% of the computation on prometheus and 2% on lo |
| Build the IR of one package on 4 CPUs | 5% |

### 2026-12-26: the first run with Go rules on an empty cache

What a CI job without caches waits for when the repository has Go rules, and
what shortens it. Measured in a Linux container with 4 CPUs and Go 1.27.5, not
on the runners, so only the ratios carry over. The rules are the 11 analyzers
of `bench/published`; "empty" means that the Go build cache and golyze's cache
are both empty, and the module cache is filled.

Where the time goes, lazygit, main at 981d938:

| Part | Wall time |
|---|---|
| Whole run, everything empty | 30.5s (2 CPUs: 47.6s) |
| of it, `go build` of golyze with the rules | 25.9s, 82s of CPU time |
| of it, the lint | 3.1s |
| The same run without the rules | 1.1s |

The build is 43% standard library (238 packages, 38s of CPU time), 17%
golyze's own packages, 19% staticcheck, 13% golang.org/x/tools, 6% the rules'
dependencies and 1.5% the link. An empty module cache adds 1.5 seconds. With
100 generated rules without facts in place of the published analyzers the
build takes as long (24.5s), and the lint 1.55s instead of 1.14s.

Adopted:

- **The shipped facts of the standard library stay with a published analyzer
  that is not built in.** `stdfacts.Load` gave no bundle when it lacked an
  analyzer that golyze knows by its fact type (exhaustive, contextcheck), so
  printf, ctrlflow, purity, nilness and SA5012 ran on the whole standard
  library too. Only the analyzers without shipped facts run there now.
- **Such an analyzer with facts from declarations has the standard library
  checked without bodies.** Without contextcheck, a cold run with the other
  ten analyzers takes 0.67s instead of 1.15s on zap, 0.63s instead of 1.04s on
  cobra and 2.13s instead of 2.43s on lazygit.

- **A golyze that is installed again is the same build.** `engine.BinaryID`
  was the path, size and modification time of the executable. After `touch`
  of an unchanged golyze, a run with every cache in place built the rules
  again and linted every package (cobra: 2.0s instead of 0.04s), as it would
  in a CI job that restores golyze's cache and installs golyze anew. It is now
  the build ID that the go command gives the executable, which ends in a hash
  of its content, and the old form for an executable without one or with one
  that the build set itself. A job that restores golyze's cache, installs
  golyze anew, checks the repository out afresh and has an empty Go build
  cache takes 0.22s on zap with the 11 analyzers; before, 28.1s unless the
  installed file kept its modification time.

The findings are the same before and after on the nine repositories of
`speed-short`, and `bench cachecheck -published` finds cached runs equal to
fresh ones there.

`bench measure` with main as `golyze-base`, medians of 6 interleaved samples,
main → this change:

| Repository | published-dev-cold | published-warm | published-edit-append | published-edit-api |
|---|---|---|---|---|
| cobra | 992 → 854ms | 24 → 25ms | 458 → 356ms | 456 → 492ms |
| go-sqlite3 | 879 → 717ms | 25 → 24ms | 284 → 269ms | 310 → 336ms |
| lazygit | 3150 → 2657ms | 41 → 45ms | 272 → 271ms | 278 → 272ms |
| lo | 1768 → 1474ms | 26 → 28ms | 55 → 55ms | 60 → 61ms |
| protobuf-go | 2638 → 2362ms | 29 → 30ms | 132 → 130ms | 126 → 130ms |
| sys | 1018 → 785ms | 27 → 27ms | 79 → 80ms | 73 → 78ms |
| text | 5153 → 5031ms | 26 → 25ms | 163 → 177ms | 160 → 163ms |
| wireguard-go | 1196 → 967ms | 21 → 21ms | 114 → 112ms | 433 → 436ms |
| zap | 1338 → 1013ms | 21 → 21ms | 157 → 159ms | 248 → 257ms |
| Geometric mean of the ratios | 0.84 | 1.02 | 0.98 | 1.04 |

Scenarios whose golyze is the same on both sides moved by up to 4% in the
geometric mean in this container (dev-cold 1.01, edit-append 0.96), so the
last three columns show no change that it can tell from noise. Peak memory
of the cold run went from 2.5 to 1.9 GB on zap and from 1.3 to 0.9 GB on
cobra, and stayed at the 3 GB limit on lazygit, text and protobuf-go.

These samples include two changes to the build that were withdrawn:

- **A build without the profile.** `-pgo` applies to every package, so the
  standard library that the user's own builds left in the Go build cache is
  compiled again: after `go build ./... && go vet ./...` in lazygit the build
  takes 14.7s without the profile instead of 23.3s. Bench on the runners then
  found a run without a change 3.5 to 5.8% slower on six repositories, and an
  edit 4% slower on zap. With 30 samples here, the branch against main is
  +5.0% on zap and +4.5% on sys for `published-edit-shift`, and with the
  profile back +0.0% and +0.3%; the identity of the build makes no such
  difference. A build happens once per change of the rules, and a run after
  an edit is what golyze has a target for, so the profile stays.
- **SA1008 without net/http.** It was the only importer of the 67 packages,
  for 25.9s to 23.2s of build. `internal/worker` imports net/http since it
  fetches the packages that a release has compiled, so the change removes
  nothing any more.

With both, a whole run with everything empty took 25.6s instead of 30.5s on
lazygit and 19.0s instead of 31.0s after the user's `go build` and `go vet`.
Without them, and after the merge of main, it takes as long as on main (33.4s
and 33.3s in the same container on a slower day).

An earlier form of the change to the shipped facts made every edit 40% slower
with the analyzers (lo: 48 to 93ms): it turned on the flag for rules of
unknown source, which also keeps the standard library's types from the export
data. The flag for facts that are not shipped is now a separate one.

Measured and not adopted:

| Candidate | Result | Why not |
|---|---|---|
| `-gcflags=all=-N -l` for the build | build 18.2s instead of 25.9s | the lint of lazygit takes 6.5s instead of 3.1s; `-l` alone 4.9s |
| `-gcflags=all=-dwarf=false`, `-ldflags=-s -w` | build 23.4s instead of 25.9s | `-gcflags=all=` compiles the standard library again where the user's builds left it (18.8s instead of 13.7s) |
| `-trimpath` alone | no faster | the same loss (21.6s instead of 13.7s); see the seed below |
| `CGO_ENABLED=0`, `GOGC=400` for the compiler, `-p 8` | within 0.5s | |
| `GOGC=off` with `GOMEMLIMIT=12GiB` for the lint | 0 to 5% of wall time | twice the memory (lazygit 3.0 to 5.5 GB, text 3.1 to 8.6 GB) |

Open, each with what was measured. The first was measured without knowing
that `GOLYZE_RULE_BUILD=prebuilt` was being built at the same time
([#843](https://github.com/golyze/golyze/issues/843)); the numbers agree with
those in the design, and a review against the users' environments and Go's
releases adds what follows. It shelved the third as it is:

- The seed serves only a job without any cache, the first job after a change
  of the rules or of golyze, and a first run on a developer's machine, since a
  job that restores golyze's cache builds nothing. The go command does not
  check the content of a cache entry that it reads (a changed entry ended up
  in the binary), so the seed needs a directory of its own and a sum inside
  golyze, as `prebuilt` has. A seed of go1.27.5 gives a build by go1.27.4
  nothing (23.6s instead of 3.2s on zap), and neither does one for Go from
  Nix, whose `time` package differs (18.5s of compiling the standard library
  again), so the build has to run the Go that made the seed, as `prebuilt`
  does through `GOTOOLCHAIN`.
- Facts on demand need the cache entry of a package of the standard library
  to say whose facts it holds, and the eager form for a pass that lists all
  facts. They gain only where no fact is read: on 2 CPUs cobra takes 1.36s
  instead of 1.21s and lazygit the same.


- **A seed for the Go build cache.** A Go build cache made with `-trimpath`
  serves the build at other paths and for other rule modules. A prototype
  has a script make it per platform with the flags of the build in
  `internal/worker` (`CGO_ENABLED=0 -trimpath -pgo=off`, and a rule module
  without rules), and the build use it, with a golyze whose source is at
  another path and the 11 analyzers. The findings are the same.

  | Everything empty, lazygit | 4 CPUs | 2 CPUs |
  |---|---|---|
  | The whole run without the seed | 25.2s | 43.9s |
  | The whole run with the seed unpacked | 4.5s | 7.7s |
  | Unpacking it before (gzip, 91 MB, 314 MB unpacked) | 2.1s | 2.1s |

  zap takes 3.0s with it on 4 CPUs, and 4.2s instead of 40.1s on 2. The seed
  works as a Go build cache of its own and unpacked into the user's, where a
  later build after an edit of a rule finds it too. Making one takes 35s, for
  darwin/arm64 on Linux as well, though whether a Mac finds the entries of
  that one was not tried. Fetching 83 MB took 1.8s here. Limits: it serves
  one Go release, and with `-trimpath` a build that misses it also misses the
  standard library of the user's own builds (21.6s instead of 14.7s), so the
  flag belongs only to a build that has the seed of its Go release; `GOAMD64`
  and `GOEXPERIMENT` other than the defaults miss it; a rule module that
  requires a later golang.org/x/tools than golyze compiles everything but the
  standard library again. Open, and a product decision: where a run gets it
  from (a file of the release that golyze fetches and checks against a sum,
  or a step of a setup action), for which Go releases it is made, as the
  bundles of the standard library's facts are each night, and 91 MB per
  platform and Go release.
- **A build of the rules without the built-in linters, for the first run.**
  A program with only the 11 analyzers and the driver of golang.org/x/tools
  builds in 9.9s with an empty Go build cache and in 2.8s after the user's
  `go build` and `go vet`, where golyze with the rules takes 23s and 14.7s. By
  the action graph, golyze without the built-in linters and with the rules is
  49.6s of CPU time instead of 75s. The design rejects a process of its own
  for Go rules because dev-cold gets slower and types are checked twice; in a
  CI job without caches the build is most of the wait.
- **The rules as a vet tool, for the first run.** Of the build's 76.7s of CPU
  time, 27.7s are the standard library, 15.8s golyze, 13.8s honnef.co/go/tools
  (201 packages, 191 of them under 0.1s), 10.0s golang.org/x/tools, 4.3s
  golyze's copies and 5.1s the rules with what they import. What another
  import could still be dropped for is `net`, `html/template` and
  `runtime/pprof`, 3 to 4s of it. A program of the rule module alone with
  `unitchecker.Main` builds in 2.9s after the user's `go build` and `go vet`,
  and `go vet -vettool` with it takes 6.5s on lazygit and 0.38s again: 9.4s
  where golyze takes 19.0s. It reports the same number of findings, 1212.
  golyze would have to take them from `go vet -json` into its own levels,
  suppressions and baseline, and run its built-in linters itself. The review
  shelved it as a path for the first run: it is a second driver (rules that
  hold state, test variants and the user's `GOFLAGS` behave as under `go
  vet`), and it leaves neither a cache nor a binary for the second run. The
  numbers belong to the design of the `go.vet` files. A golyze with the rules
  and without the built-in linters keeps the driver, and the run with several
  combinations already puts findings of child processes together. By the
  action graph it compiles 273 of 584 packages, 25.7s of the 49.0s outside
  the standard library: about 7.7s instead of 14.7s after the user's build,
  and about 16s instead of 23s with an empty cache, before the types are
  checked a second time. It was not built. That is near the 8s that the
  review asked of it, for a second binary whose cache serves no later run.
- **The build waits for a chain, not for CPUs.** The longest chain of
  compilations up to the link is 10.7s of the 14.7s build with the standard
  library in the cache (`golang.org/x/tools/internal/stdlib`, honnef's `go/ir`
  2.1s, `internal/linters`, `internal/engine` 2.2s, `internal/cli` 1.7s, the
  main package, the link) and 21.4s of 23 to 25s with an empty cache, where
  `runtime` and `go/types` come first. Without the built-in linters it is
  still 9.3s and 19.5s, since `internal/load`, `config`, `fix`, `baseline`,
  `engine` and `cli` follow one another, so that build saves less than the
  second check of the types costs. A program with only `internal/driver`,
  `internal/load`, `internal/cache` and the 11 analyzers (211 packages)
  builds in 5.2s after the user's build and in 11.5s with an empty cache.
  That is what a process of its own for Go rules would wait for, if the
  released golyze kept the configuration, the suppressions, the baseline and
  the built-in linters and asked that process for the findings and facts of
  the rules: about 8s instead of 19.0s for the first run on lazygit, and about
  14.5s instead of 25.6s with everything empty, by adding the 3s of the lint.
  Only the build was measured; nothing runs in that program. The review
  shelved it as well: it would check the types twice in every run with Go
  rules, after an edit too, where the targets are, to save a wait that a
  saved cache already removes. It asks for a prototype that keeps an edit
  within 0.3s and passes `cachecheck` over both caches, and for evidence that
  first runs without a cache are common.
- **Facts of the standard library on demand.** contextcheck has every package
  of the standard library checked in full and built to SSA: 2.7s of zap's 3.0s
  of CPU time, 3.4s of lazygit's 10s. It reads the facts of 0 packages there
  in zap and protobuf-go, 30 in cobra and text, and 106 in lazygit. Three
  prototypes compute them when a pass first asks for a fact about a package,
  with the same findings on six repositories (time of the lint, 4 CPUs):

  | | zap | protobuf-go | text | lazygit | cobra | wireguard-go |
  |---|---|---|---|---|---|---|
  | All of them before the passes, as now | 1.11s | 2.29s | 4.71s | 2.80s | 0.85s | 1.02s |
  | The package asked for, in a run of its own | 0.65s | 1.75s | 4.3s | 3.6s | 1.5s | 1.2s |
  | All of them in the background, stopped at the end | 0.95s | 2.6s | 5.4s | 3.8s | 0.9 to 1.4s | 1.1s |
  | The package asked for and all it imports, in one run | 0.54s | 1.64s | 4.07s | 2.92s | 0.98s | 1.21s |

  One package at a time is a chain on one CPU: cobra's passes ask for
  `testing`, whose pass asks for `runtime`, and so on for 0.64s, and the 30
  packages are the heavy ones, so the CPU time is that of all of them. The
  run in the background competes with the packages of the repository. The
  last form is the one to build: half the time and 0.7 instead of 1.8 GB
  where no fact is read, on two CPUs 0.83s instead of 1.8s on zap, and 0.1 to
  0.2s more where one is, because the work starts after the types of the
  first package are checked. A Go rule of unknown source with facts would gain
  the same. What the prototype leaves out: the cache entry of a package of the
  standard library has to say which analyzers' facts it holds, as a run after
  an edit takes the entry and would give contextcheck no facts; and the
  driver runs one such request at a time. Without contextcheck and exhaustive
  the published analyzers take 0.36s on zap and 1.68s on lazygit.

### 2026-12-24: golyze lsp shows findings about as fast as golyze run

`golyze lsp` starts a golyze for each check ([design.md](design.md#editors)). The
time from the save to the last findings, next to `golyze run ./...` on a copy of
the repository with the same edit. 20 saves of each kind that take turns, with
the rules of golangci-lint's five default linters and `golyze:recommended`, on a
Linux VM with 4 cores and other work running (load 5 to 8), so the times are
higher than those under [Goals](#goals):

| Save | lazygit, `golyze lsp` p50 / p95 | `golyze run` p50 / p95 | prometheus, `golyze lsp` p50 / p95 | `golyze run` p50 / p95 |
|---|---|---|---|---|
| the same text | 161ms / 191ms | 148ms / 174ms | 202ms / 307ms | 165ms / 299ms |
| a comment added at the end | 309ms / 444ms | 303ms / 597ms | 406ms / 791ms | 400ms / 733ms |
| an exported function added | 459ms / 651ms | 447ms / 576ms | 409ms / 505ms | 386ms / 448ms |

- The first check, with an empty cache, took 2.3s on lazygit (`golyze run`: 2.2s)
  and 7.0s on prometheus (7.2s), in the median of 5 that take turns.
- The server itself held at most 69MB in 100 edits of five files in tailscale,
  which has 6,119 findings with these rules. It keeps Go's garbage collection
  settings, unlike a run.
- After the edits, the editor had the findings of `golyze run --no-cache` in all
  three.

### 2026-12-25: facts from bodies in the main module

Not a speed-up. `golyze run ./pkg` missed findings that need a fact from a
function body in another package of the module (#407), so those facts are now
computed ([design.md](design.md#facts-and-dependency-packages)).

Runs of one package, median of 9 that take turns, `GOMAXPROCS=4` on macOS with
other work running (load 5):

| Run | main | with the facts |
|---|---|---|
| lazygit `./pkg/gui`, cold | 181ms | 279ms |
| prometheus `./cmd/prometheus`, cold | 386ms | 534ms |
| tailscale `./cmd/tailscaled`, cold | 206ms | 364ms |
| golangci-lint `./pkg/commands`, cold | 206ms | 228ms |
| lazygit `./pkg/gui`, no change | 20ms | 20ms |
| lazygit `./pkg/gui`, after an edit of `pkg/gui/gui.go` | 124ms | 127ms |
| lazygit `./pkg/gui`, after an edit of `pkg/utils/utils.go` | 50ms | 72ms |

Whole modules, on Linux runners with 4 cores:

- **Against main**
  ([51748320976](https://github.com/golyze/golyze/actions/runs/51748320976)):
  wall time +0.62% and CPU time +0.39% in the geometric mean. The CPU time of
  a cold run of protobuf-go is 3.4% higher: its tests import 13 generated
  packages that `./...` leaves out.
- **Against guff**
  ([51746108257](https://github.com/golyze/golyze/actions/runs/51746108257),
  7 dev-cold samples each on 19 repositories): geometric mean 0.809. One
  repository is above 1.05, opentelemetry-go at 1.089 on an EPYC 7763.
- **opentelemetry-go again**, two runs each: main 1.050 and 1.048, with the
  facts 1.052 and 1.042. It is at the bound without this change too. None of
  the four ran on an EPYC 7763.

What kept whole modules from getting slower:

- Reusing the facts of linted packages. Where tests import each other, the
  largest packages give theirs, since the others are checked again.
- Starting early what others wait for, with the size of the linted packages
  counted. Without the size, text was 4 to 8% slower.
- Dropping, before the type check, the bodies that cannot give a fact.

### 2026-12-26: the first edit after a full run checks no importer again

With a Go rule that uses facts, the first run type-checks the standard library
from source, and later runs read the types that golyze ships, whose positions
name files of the machine that built them. With a rule that also reads files, the
comments at a declaration count for the API of a package. Those of the standard
library were found only in the first run, so the first edit changed the API of
each package that has a method of a standard library interface in it (#800).

tailscale with the 11 analyzers of `bench/published`, `CGO_ENABLED=0` and
`GOMAXPROCS=4` on macOS with other work running, one run each. The edits are in
`types/logger/logger.go`, in this order after a full run:

| Edit | before | after |
|---|---|---|
| a comment | 7.4s, 407 packages checked | 0.24s, 4 packages |
| another comment | 0.13s, 4 packages | 0.17s, 4 packages |
| both undone | 8.5s, 403 packages | 0.15s, none |

- **The findings** are the same in all of them, 11,729.
- **On a Linux runner** with 4 cores (AMD EPYC 7763), a comment takes 0.42s and an
  inserted line 0.43s, medians of 10
  ([run](https://github.com/golyze/golyze/actions/runs/51945023384)). Before the
  fix, a comment took 14.2s, on a faster EPYC 9V45.
- **An exported function added** still has 407 packages checked. The package
  imports `context`, and contextcheck then exports a fact that lists each
  function, so the importers have to be checked, as those of wireguard-go and
  cobra are.
- **The benchmark** restores the file before each sample, so it measured only
  the slow case.

### 2026-12-26: an edit stays fast with published analyzers

With a Go rule that the scan did not pass, each change of an API checked every
importer again, one import at a time. 10 of the 11 analyzers of `bench/published`
did not pass. golyze now tracks what they look at
([design.md](design.md#go-rules)), and all 11 pass.

Linux runners with 4 cores, medians of 10 samples
([run](https://github.com/golyze/golyze/actions/runs/51808180287)), with the 11
analyzers:

| Repository | body, main | body | API, main | API |
|---|---|---|---|---|
| lazygit | 247ms | 256ms | 3071ms | 260ms |
| text | 132ms | 134ms | 2694ms | 136ms |
| protobuf-go | 118ms | 123ms | 1978ms | 128ms |
| lo | 67ms | 66ms | 978ms | 68ms |
| zap | 147ms | 147ms | 418ms | 206ms |
| sys | 90ms | 90ms | 115ms | 91ms |
| go-sqlite3 | 260ms | 271ms | 292ms | 294ms |
| wireguard-go | 121ms | 119ms | 376ms | 376ms |
| cobra | 290ms | 296ms | 344ms | 352ms |

"body" is a comment added at the end of the most imported file, and "API" an
exported function added there.

- **On macOS** with `GOMAXPROCS=4`, the medians of all nine are below 0.3
  seconds, the highest 160ms after an API edit of cobra.
- **Above 0.3 seconds on the runners:** wireguard-go and cobra after an API edit.
  They take as long as on main: a package fact changes with each new function,
  so the importers have to be checked. Runners differ by up to 1.7 times, and on
  [a slower one](https://github.com/golyze/golyze/actions/runs/51806299235)
  lazygit took 330ms too.
- **The cost:** golyze now records the references and the places of declarations
  for these analyzers. An edit that changes no API takes 1 to 3ms longer for it on
  macOS. On the runners the wall time of lazygit rose by 3.8%, and by 2.3% when
  measured again. Edits with built-in rules only did not get slower.

What did not work:

- Running only the rules that do not pass again. The type check and the SSA of
  every importer remain, 0.3 to 0.8 seconds on lazygit, protobuf-go and text.
- The line of a declaration in what importers depend on. An inserted line then
  took about a second on lazygit and protobuf-go.
- All comments above a declaration instead of the marks in them. An edit of a doc
  comment took 0.8 seconds on lo.
- Checking again whatever shows a number. `nilerr` shows lines of the package
  itself, and each edit of lazygit took 0.8 seconds.

### 2026-12-25: a rule that needs exact facts no longer changes other rules

A correction. With contextcheck or a Go rule with facts, every analyzer with
facts ran on every dependency in full, so `govet/printf`, `govet/nilness`,
`govet/lostcancel`, SA4017, SA4023 and SA5012 gave other findings than without
that rule. Now only the analyzers that need every body run there, on copies of
what they require ([design.md](design.md#facts-and-dependency-packages)), and
the standard library's shipped facts stay in use next to a Go rule.

Median of 5 runs that take turns, `golyze:recommended` alone and with one more
rule, on macOS with `GOMAXPROCS=4` and other work running (load 15 to 25).
The Go rule has a fact type and does nothing. Before is main at 0a21aa8:

| Cold run | CPU, before | after | Wall, before | after | Peak memory, before | after |
|---|---|---|---|---|---|---|
| zap | 0.38s | 0.36s | 0.18s | 0.17s | 229MB | 230MB |
| zap, contextcheck | 0.48s | 0.44s | 0.20s | 0.19s | 402MB | 358MB |
| zap, Go rule | 1.82s | 1.18s | 0.67s | 0.59s | 1641MB | 862MB |
| lazygit | 1.77s | 1.78s | 0.56s | 0.57s | 1300MB | 1302MB |
| lazygit, contextcheck | 3.43s | 3.02s | 1.07s | 1.01s | 2904MB | 2506MB |
| lazygit, Go rule | 4.41s | 2.92s | 1.38s | 0.89s | 2999MB | 2355MB |
| caddy | 1.88s | 1.92s | 0.59s | 0.62s | 1280MB | 1279MB |
| caddy, contextcheck | 8.25s | 6.00s | 3.91s | 1.72s | 3074MB | 3133MB |
| caddy, Go rule | 7.63s | 4.81s | 2.13s | 1.54s | 3054MB | 3045MB |
| prometheus | 6.10s | 6.20s | 1.92s | 1.73s | 3046MB | 3059MB |
| prometheus, contextcheck | 62.35s | 33.73s | 19.00s | 11.79s | 3893MB | 3961MB |
| prometheus, Go rule | 39.52s | 17.99s | 15.10s | 7.02s | 3700MB | 3260MB |

- After an edit of one file, the CPU time is within 0.1s of main's in all
  twelve cases.
- With every built-in rule, the findings are the same as main's on zap, cobra,
  river, lazygit, caddy, quic-go, traefik and prometheus, with and without
  contextcheck. None of them has code that the wrong facts reached; the test
  `TestFindingsWithoutOtherRules` does.
- Two Go rules with a fact on every function, one of them on go/ssa, read the
  same facts on zap and lazygit as with the driver of golang.org/x/tools.

### 2026-12-24: pattern rules can carry a fix

A rule without `fix` costs what it did, and one with it about 100µs of CPU time
for each finding. The matcher notes more about a match only for a rule that has
a `fix`. For each match golyze puts the source text together, parses it, and
looks at the comments of the file. Where the fix is statements outside a list of
them, such as a header or a body, or statements with a `//` comment, or has code
around which `gofmt` can drop parentheses, golyze also formats the statement or
declaration around it and compares the two.

100 pattern rules on lazygit with `golyze run --no-cache` and no other rules,
on macOS with 12 cores in use by other work (load 37). Median of 7, interleaved.
Before is main at d40b452:

| | Before, CPU | After, CPU | Before, wall | After, wall |
|---|---|---|---|---|
| No rules | – | 0.69s | – | 0.48s |
| 100 rules without `fix` | 0.90s | 0.89s | 0.58s | 0.57s |
| 100 rules with `fix`, 8,986 findings | – | 1.76s | – | 0.95s |

### 2026-12-23: entries that no run uses are removed from the cache

golyze removes what no run has used for five days, and keeps ten binaries with
Go rules (see design.md, "What is removed"). Medians on a generated module of
1,500 packages, macOS arm64, 25 runs without changes and 15 edits each:

| Run | main | This change |
|---|---|---|
| no change | 19.8ms | 19.5ms |
| edit of one file | 49.7ms | 49.8ms |
| edit of one file, every entry last marked as used over an hour ago | - | 54.9ms |

- Marking is an `os.Chtimes` of 26µs per entry, so an entry is marked at most
  once an hour: the third row is the first edit of an hour.
- The daily pass takes about 5.5µs for an entry that stays and 70µs for one that
  goes. Within its 10ms per run, 10,000 old entries among 35,000 went in 121 to
  141 calls, of 10.2ms each in the median.

### 2026-12-23: the Go rules of several configurations run together

Not a speed-up: a run now has one process for each combination of rule
modules that its configurations use. 100 Go rules without facts next to the
default linters on lazygit, in one module at the root, or 50 there and 50 in a
module below `pkg/gui`. Milliseconds, median, macOS with 12 cores on a machine in
use; 15 samples, 6 for the cold run. "Before" is main at dbecd01, and its
columns are interleaved with those of this change.

| | No Go rules, before | after | One module, before | after | Two modules |
|---|---|---|---|---|---|
| No change | 52 | 49 | 73 | 84 | 78 |
| Comment in `pkg/utils` | 167 | 177 | 204 | 207 | 262 |
| Comment in `pkg/gui` | 204 | 229 | 260 | 279 | 354 |
| Cold | 644 | 664 | 762 | 740 | 928 |

- The differences between before and after are within the spread of the samples.
  In an earlier run of the same comparison, six of the eight had the other sign.
  The findings are the same in all five.
- With two modules, an edit costs 55 to 75ms more than with one, for the start
  of the other golyze and its own listing. In `pkg/gui` it misses the target of
  0.3 seconds, on a load of 27 for 12 cores.

### 2026-12-23: pattern rules look only where the function they name is called

100 pattern rules that name a function in `where` made dev-cold on lazygit 2.7
times as long, and now make it 1.08 times as long (macOS). Each rule matched
every call, or every block, of every package. The rules now share an index of
the calls and blocks by the last name of the function called, built once per
package, and a rule that names a function looks only there. The name comes
from the pattern or from the `object` condition on the callee.

A sequence that names no function (`$x = $_`, `$*_`, `$x = $_`) still tries
every block. 100 of the assignments took 8.5s on lazygit, and 0.66s after
these changes to the matcher:

- The first statement is matched once, not again for every end.
- `$*x` takes only the lengths that leave the rest of the pattern a chance.
- Bindings are a list that a failed attempt cuts back, not a copied map.
- Names that differ are not printed to compare them. Printing allocates
  kilobytes each time, and the page faults that costs do not show as pattern
  matching in a CPU profile.

dev-cold with 100 rules next to the default linters, over the same run
without rules. macOS is main at 4e8d5be and this change in separate runs on a
machine in use, `GOMAXPROCS=4`, 5 samples; Linux is
[51209416827](https://github.com/golyze/golyze/actions/runs/51209416827), 4
CPUs, 10 samples per repository (`bench rules`):

| 100 rules that | lazygit, macOS, before | after | lazygit, Linux | Worst of the 19 `speed` repositories |
|---|---|---|---|---|
| name the function in the pattern | 1.39 | 1.05 | 1.05 | 1.12 (cobra) |
| name it in `where` | 2.70 | 1.08 | 1.06 | 1.09 (tools) |
| are two calls with `$*_` between | 2.14 | 1.05 | 1.02 | 1.06 (golangci-lint) |
| are sequences that name no function | – | – | 1.24 | 1.45 (ebiten) |

- Each different rule, run alone, finds the same as main's on all 77
  repositories of `speed` and `diag`
  ([51209434904](https://github.com/golyze/golyze/actions/runs/51209434904)).
  Compared together, the rules hid each other: golyze reports one issue per
  line.
- A run without changes has a p95 of 67ms on lazygit with the rules. It passes
  0.1s where they find many thousands of issues: 120ms on tailscale on an AMD
  EPYC 7763 (80ms on a Xeon 6975P-C), and 101 to 119ms on nomad, vault and
  grafana. That run matches no rule, so this change does not move it: 100 rule
  files add 7 to 9ms, and the rest is printing the issues.

### 2026-12-23: Go rules read the same facts with and without the cache

A correction. A Go rule read the facts of a package analyzed in the same run
as they were exported, and those of a cached package as gob had left them. An
importer also kept its entry when a fact changed only in what its type's
`GobEncode` writes. The facts of analyzers golyze does not know are now
encoded and decoded in every run, and the digest covers what gob sends.
golyze also no longer panics on a fact type whose empty value cannot be
encoded (NilAway), or on two fact types with the same package and type name.

- One rule with a fact on every function next to the default linters, on
  lazygit (macOS, `GOMAXPROCS=4`, median of 5, interleaved with main):
  dev-cold 1074ms to 1084ms, a comment edit 127ms to 127ms. With a rule that
  lists all facts, dev-cold 1085ms to 1082ms and the edit 105ms to 134ms,
  since the standard library is then checked from source.
- The findings of the default linters, and of every check of the 16 linters
  that use facts, are the same as main's on the nine `speed-short` repositories,
  and cached runs after an edit match uncached ones.
- NilAway on cobra and zap reports what its own driver does in the module's
  packages, cached or not. After the first edit of a package, its importers
  are checked again although its facts are the same (see design.md, "Cache").

### 2026-12-22: facts of indirect dependencies reach cached importers

A correction. With the cache, `staticcheck/SA1019` did not report a call of
`d.New().F.Old()` after `Old`, a method of `e.X`, was marked as deprecated,
until something else had the caller checked again: an entry recorded the
facts of direct dependencies only. The hash of a type now covers the facts
of its package, so the change reaches every importer that reaches the type.

Random edits on lazygit and zap, aimed at methods called where their package
is not imported, with the presets for staticcheck, exhaustive and govet: in
25 steps on lazygit, main lost two findings at one step, and the fix matched
an uncached run at every step, as it did in a second sequence and in two of
40 on zap.

The time does not change: dev-cold 0.49s on lazygit and 2.07s on tailscale,
an API edit 0.08s and 0.10s, as on main (macOS, interleaved, the same
findings).

### 2026-12-22: API and go.mod edits stay fast with Go rules

One Go rule used to switch off the cutoff by referenced objects and to put
go.mod into every key, since a rule may look objects up by name or read the
file. golyze now scans the source of the rules while it builds them and
keeps both cutoffs when it finds neither.

Main and this change interleaved, 3 samples, macOS, 4 CPUs, five default
linters plus the rules, the same findings in every sample:

| Repo, rules | API edit | go.mod edit |
|---|---|---|
| lazygit, 100 synthetic | 0.97s to 0.10s | 0.71s to 0.14s |
| lazygit, 27 collected | 0.84s to 0.10s | 0.55s to 0.14s |
| tailscale, 27 collected | 2.06s to 0.12s | 2.33s to 0.42s |

On lazygit with 100 rules a body edit (0.10s) and dev-cold (0.71s) stay as
they were. Editing a rule takes 1.94s against 1.91s and 9% more CPU time,
for the scan. A second copy of main differed by at most 0.01s.

With a rule the scan does not accept (one that lists the names of its
imports, among 11), an API edit on lazygit takes 1.17s against 0.85s. That is
the price of a correction: such a rule kept stale findings when a dependency
gained an unexported name or an import, or when the change was in an
indirect dependency, and could find a package it reached empty.

Of the 36 collected packages of rules, the scan accepts 28. The others look
through the scope of an object or a package, or read files. One of them in a
repository switches the cutoffs off for all its Go rules.

A review that tried to break the scan found rules it accepted wrongly: one
that printed the line of a dependency's function, and one that put another
package into a copy of its Pass. Both are refused now. It also found that no
hash held parameter names, which a message that prints a signature shows;
now the hashes do.

Checked with random sequences of edits on zap, two of 30 with rules the scan
accepts and two of 30 with a rule that lists the names of its imports and
of theirs: every step matched an uncached run.

Found on the way and not fixed, all on main before this change:

- A finding goes stale when a fact changes in an indirect dependency and the
  API does not (fixed since, see the entry above).
- The binary with the rules is not built again when a module that `replace`
  names by path changes, or an embedded file (fixed since).
- A run with `GOOS` set builds the binary for that system, and later runs
  fail to start it (fixed since).
- A fact type with unexported fields loses them in the cache (fixed since:
  they are lost on every run), and a rule that keeps state between packages
  reports from old state.

### 2026-12-22: an edit of go.mod keeps the results of packages it does not affect

Any edit of go.mod computed every package of the module again, as the key
of each held the file's contents. Few checks read the file. The key now
holds the module's path, version and go line, and the contents only while
an enabled check may read go.mod. Checks are taken to read it unless marked
otherwise; the five default linters and pattern rules are marked. With
`revive`, `gomodguard`, `gomoddirectives`, a Go rule or any other linter
enabled, go.mod edits cost what they did.

A comment added to go.mod (macOS, `GOMAXPROCS=4`, median of 3):

| Repository | Before | After |
|---|---|---|
| zap | 0.119s | 0.065s |
| lazygit | 0.510s | 0.128s |
| ebiten | 0.519s | 0.114s |
| tools | 0.506s | 0.118s |

What remains is mostly the listing, which a go.mod edit still runs again.
Runs through the cache gave the issues of uncached runs of main after the go
line was set to 1.21 and 1.18 (lazygit, ebiten, tools) and after four
dependencies were moved to another version (golangci-lint, ebiten).
`TestGoModEdit` covers a comment, the go line, a replaced dependency, and a
comment with `gomoddirectives` enabled.

### 2026-12-22: packages are listed in process; go list only where the lister declines

golyze resolves the package graph itself and runs `go list` only for
inputs the lister does not reproduce exactly (design.md, "Package
resolution"). Measured on b985985 against the runs of the previous entry
(dev-cold, golyze / guff, wall time, median of 7):

| CPUs | Run | Geometric mean | Above 1.0 | Highest |
|---|---|---|---|---|
| 2 | [before](https://github.com/golyze/golyze/actions/runs/50857914673) | 0.892 | 6 | tools 1.167 |
| 2 | [after](https://github.com/golyze/golyze/actions/runs/50968912482) | 0.847 | 2 | opentelemetry-go 1.126 |
| 4 | [before](https://github.com/golyze/golyze/actions/runs/50857902631) | 0.810 | 2 | opentelemetry-go 1.017 |
| 4 | [after](https://github.com/golyze/golyze/actions/runs/50968923821) | 0.743 | 0 | opentelemetry-go 0.971 |

- The two repositories above 1.0 on 2 CPUs, opentelemetry-go (1.126) and
  ebiten (1.057), ran on AMD EPYC 7763. ebiten on that model was 1.101
  before. opentelemetry-go's earlier run was on a Xeon 6975P-C (1.079),
  so the two values are not comparable.
- The A/B gate on 4 CPUs ([run
  50968909185](https://github.com/golyze/golyze/actions/runs/50968909185)),
  over 9 repositories and 4 scenarios: wall time −3.3% and CPU time −4.5%
  in geometric mean. ci-cold CPU time is down by up to 29% (wireguard-go),
  and no scenario is slower.
- Edits replayed against main ([run
  50952679709](https://github.com/golyze/golyze/actions/runs/50952679709)):
  p50 0.992 and p95 0.887 in geometric mean over 19 repositories. An edit
  that has to list again costs less (tools p95 0.54). The cached and fresh
  results agree on all 234 edits checked.
- The lister alone against `go list -deps -test` (`bench listcost`,
  macOS, GOMAXPROCS=2, median of 5) uses 0.25 (containerd) to 0.85
  (wireguard-go) of its CPU time on the 18 repositories it lists. Its wall
  time is longer on some (prometheus 0.33s against 0.22s), but the Go
  files it reads go to the parser and the hasher and are not read again.
- Correctness: `bench listdiff` compares the listings field by field on
  the 77 repositories of `speed` and `diag`, each under five
  configurations (linux/amd64 with cgo off, on, and with `-tags
  integration`, darwin/arm64, windows/amd64). Of 385 listings, 362 are
  identical and 23 fall back to `go list`; none differ.

  | Fallback | Repositories | Listings |
  |---|---|---|
  | go line before 1.17 | cobra, pflag | 10 |
  | `exclude` in a workspace module | grafana | 5 |
  | main package with `default.pgo` | go-ethereum | 5 |
  | a package go reports with an error | fyne with cgo off | 3 |

  `bench diff` gives golangci-lint's 16,840 issues on the 19 `speed`
  repositories, position for position. The hold-out diff of 69
  repositories is identical to main's, and `bench typediff` finds no API
  difference over 13,904 packages.

Two changes came out of the first gate run, which failed:

- cobra falls back, and the fallback waited for `go env` and the
  build-context call before `go list` started: +27% ci-cold and +4%
  dev-cold wall time. The go line is now checked from the go.mod alone
  before `go env`, and the build-context call runs beside `go env`.
  cobra is now level with main.
- go-sqlite3's dev-cold took +10% wall time and +15% CPU time. The cgo
  tool started its C compilers as soon as the listing ended, and they
  were cancelled when the early `go list -compiled` came back from the
  build cache. With `go list`, that listing had usually finished before
  the package listing did. The cgo tool now waits until the early
  listing either ends or starts building. go-sqlite3's dev-cold is now
  −5.4% wall time and −8.1% CPU time against main.

Tried and dropped: sharing the lister's file reads with the parser
without releasing them at parse time kept prometheus's heap near the 3GiB
limit and tripled its GC time (0.25s against 0.08s); each file's bytes
are now released on their first read.

### 2026-12-22: on 2 CPUs, go list is most of the CPU golyze spends beyond guff

On 2 CPUs (`cpus=0,1`), dev-cold against guff is 0.892 in geometric mean
([run 50857914673](https://github.com/golyze/golyze/actions/runs/50857914673)),
down from 0.909, with six repositories above 1.0: tools 1.17, ebiten
1.10, opentelemetry-go 1.08, containerd 1.06, lazygit 1.06 and
prometheus 1.05. The `-v` log now gives the CPU time of `go list` and `go
env`. Profiles of those six on 2 CPUs ([run
50868855717](https://github.com/golyze/golyze/actions/runs/50868855717)):

| Repository | golyze CPU | guff CPU | gap | go list CPU | golyze without go list / guff |
|---|---|---|---|---|---|
| containerd | 4.81s | 4.57s | +0.24s | 0.62s | 0.917 |
| prometheus | 18.63s | 17.00s | +1.62s | 1.28s | 1.020 |
| tools | 4.93s | 4.34s | +0.59s | 0.51s | 1.016 |
| lazygit | 2.99s | 2.69s | +0.30s | 0.26s | 1.015 |
| opentelemetry-go | 7.10s | 6.43s | +0.67s | 0.46s | 1.032 |
| ebiten | 3.17s | 2.85s | +0.31s | 0.29s | 1.006 |

- `go list` takes 0.26 to 1.28s of CPU, 54 to 260% of the gap. On 2
  CPUs it also holds the critical path: the listing ends at 217 to
  1,044ms, and the cores do little else meanwhile.
- GC is not part of it: golyze runs with GC off below its 3GiB limit,
  and the GC trace shows only the collections before the heap is set up.
- `perf stat` has no hardware counters on the hosted runners, so
  instructions and cache misses could not be compared.
- Locally, the standard library is 265 of containerd's 1,269 listed
  packages and 0.11s of `go list`'s 0.9s CPU; `-test` adds about 20%.
  `go list -debug-trace` spreads the rest over `load.loadPackageData`
  and `modload.loadImport`, one call per package, with no phase to drop.

Without `go list`, golyze would be within 1.03 of guff's CPU on all six.
The lever is a lister of golyze's own as the source of truth, which the
design leaves to the go command today.

### 2026-12-22: importers stay cached when the part of an API they use is unchanged

An edit that changed a package's exported API recomputed every importer:
edit-api took 0.19s on cobra and 5.0s on tailscale on the Linux runners.
Replaying 234 recent single-file commits of the 19 repositories (`bench
replay`) found such edits to be 8% of the edits (19), with a p95 of 1.8s. That
replay timed too little, see [Where users wait](#where-users-wait).

What changed:

- **Deep API hash.** A package's API hash now covers the types of other
  non-standard packages its API names, transitively. The shallow hash
  missed a field renamed in `e.X` for an importer writing
  `d.New().F.Y`: a stale cache result, now a test case.
- **References.** A computed package records, per dependency, the
  package-level objects its source refers to (`types.Info.Uses`, or the
  selectors of the import names when only the API was checked) and one
  hash over them. An object's hash covers its declaration and every
  defined type it reaches, by strongly connected component. When a
  dependency's API changes, the importer's entry holds if its facts
  digest is the same, it is not dot-imported, and the objects hash the
  same. Their hash is computed from the dependency's types when this run
  checked it, or else taken from the hash the entry recorded under that
  API. Each entry keeps hashes under up to three earlier APIs, which
  covers an edit undone.
- **Frozen packages.** Standard library and module cache packages whose
  dependencies are all frozen get their API hash from their keys, without
  describing their types (1,570 of prometheus's 1,786 packages), and
  record no references.
- **Driver roots.** A wave whose computed packages were all non-roots
  passed no roots to the driver, which then analyzed every root of the
  graph. The replay found it: a forced recompute of
  `tailscale.com/tstest/natlab/vnet` (a non-root; its test variant is the
  root) made an edit take 11.1s instead of 1.3s. `driver.Options.Roots` no
  longer falls back to the graph's roots.

A review found five ways an importer's issues depend on a dependency
outside its references; each is now a test case that failed before its
fix, and keeps the full API comparison: a name the importer failed to
resolve, a dependency that stops parsing (the driver then skips the
importer's analyzers), a blank import of one, a package name changed,
and a check that finds types by name (Go rules, pattern rules naming
another package's type in `implements` or `assignable-to`).

Measured on the Linux runners against main (6da09ce), 4 CPUs, 10 samples,
each repository on one runner ([run
50866700436](https://github.com/golyze/golyze/actions/runs/50866700436)):

| Scenario | geomean | Notable |
|---|---|---|
| edit-api | 0.162 | tailscale 6,416 → 267ms, text 2,460 → 126ms, prometheus 2,360 → 135ms, cobra 187 → 136ms, go-sqlite3 308 → 279ms |
| dev-cold | 1.007 | golangci-lint 1.029, containerd 1.027; an earlier run had containerd at 1.032 (p=0.004) |
| warm | 1.001 | |
| edit-append | 1.005 | |

The replay of the same 234 edits on one runner per repository ([run
50866716689](https://github.com/golyze/golyze/actions/runs/50866716689)),
golyze and main alternating:

| Kind | Share | golyze p50 / p95 | main p50 / p95 | geomean |
|---|---|---|---|---|
| API | 8% | 125 / 679ms | 277 / 2,259ms | 0.51 |
| unexported declaration | 15% | 114 / 542ms | 140 / 659ms | 0.93 |
| body | 29% | 71 / 312ms | 68 / 316ms | 1.02 |
| comment | 16% | 60 / 139ms | 62 / 142ms | 1.00 |
| test file | 32% | 87 / 1,136ms | 87 / 1,135ms | 0.99 |

The body and comment ratios moved by a few percent between runs, each
time driven by one repository. Every cached run gave the issues of an uncached
one (234 of 234). One API edit is slower: tailscale's
`util/backoff/backoff.go` (commit 019ab096f5, 1.4 → 3.2s) adds an
unexported field to `Backoff`. The deep hash of `ipnlocal.LocalBackend`
reaches it, so 82 packages are checked again in 7 waves, where main
checked 11. An unexported field of another package's type can change an
importer's issues (copylocks), so the hash keeps it.

Other checks at the same head: `bench diff` gives the 16,840 issues of
golangci-lint on the 19 repositories, position for position; `bench
typediff` finds no difference in 568,602 exported objects; dev-cold
against guff on 4 CPUs ([run
50857902631](https://github.com/golyze/golyze/actions/runs/50857902631))
is 0.810 in geometric mean, worst tools at 1.017.

Tried and dropped:

- Checking a cached dependency again for its types when an importer's
  references were recorded under another API. It saved fyne's undone
  edits (12 waves to 1), but cost a wave whenever the importer had
  changed anyway, and with the roots bug above, 11s on tailscale. The
  hashes kept under earlier APIs answer the same question without a
  check.
- Formatting types with `types.WriteType` for the hashes, and gob for the
  references: dev-cold was 11.4% slower on prometheus, 9.9% on tailscale
  and 6.4% on golangci-lint. A structural encoder and a binary encoding
  of the references brought that to 4.9 to 6.0%, and frozen packages to
  within noise but containerd.
- Building the frozen hashes and the cutoff's indexes up front: 2.8ms of
  every tailscale run, 4% of an edit. They are now built when first
  asked for.

Granularity: the candidates were a per-object API hash in the
dependency, the set of objects an importer uses, and typerefs-like
reachability. The change combines the first two: per-object hashes,
compared only for the objects the importer uses. Main's pruned
dependency lists were the third. On the replay it was up to 19 times
slower on API edits (fyne), as slow where the importers changed anyway,
and it missed the deep field rename.

### 2026-12-22: an edit in a package that embeds files keeps the package listing

Replaying tailscale's recent single-file commits showed edits to test files
taking about 1s each on the Linux runners. `prober` and
`cmd/k8s-operator/e2e` embed files, and any edit in a package with a
`//go:embed` directive ran `go list` again over all 3,540 packages. Only
the directive lines decide what a package embeds, and the embedded files
are already stamped like sources.

Each run now records every Go file's `//go:embed` lines beside its
constraint header, and an edit keeps the listing while they are the same.

On tailscale (macOS, `CGO_ENABLED=0`), saving `prober/http_test.go` before
and after commit daf82a50f0 took 0.56 to 0.74s with main and 0.07 to
0.12s with the change. `TestListingReuse` covers a body edit beside an
embed (listing kept) and a pattern edited, a line added and a line dropped
(listed again).

### 2026-12-21: a save that renames over a file keeps the package listing

A real agent edit loop timed golyze differently from the bench. In the
loop, `claude -p` made 15 edits in lazygit with a PostToolUse hook
running golyze. Each hook run took 209 to 334ms (p50 239ms), while the
bench's edits took about 80ms. The bench writes files in place. Claude
Code saves a file by writing a temporary file and renaming it over the
original, as many editors do. That changes the directory's modification
time, and golyze then ran `go list` again (about 175ms of each run).

Each run now records a hash of every module directory's entry names, in
a cache entry of its own like the constraint headers. A directory whose
modification time changed still counts as unchanged when its names are
the same. A file left beside the saved one, such as a backup, still
lists again.

The same loop with the change took 61 to 264ms, p50 83ms (macOS, 4
cores, 15 edits). Local A/B against main (19 repositories, 10 samples,
in-place edits): edits geomean 1.004, no change runs 1.003 over 20
samples on four repositories. The issues are the same, and `bench
cachecheck` gives the issues of an uncached run for every edit.

### 2026-12-21: dependencies checked for their API skip the elements of package-level literals

In the Linux runners' profile of 109a0ad, `go/types`' `compositeLit` was
7% of golyze's CPU time, and 37% on golang.org/x/text (its Unicode
tables). Packages checked for their API alone still checked the elements
of the composite literals that initialize package-level variables, such
as protobuf descriptors and Unicode tables in dependencies. Before such a
package is checked, the elements are now dropped: the literal's type is
the type it names. An array of `[...]` length keeps them, as they set its
length.

A test checks six standard library packages and a fixture with and
without the elements, and compares the type of every package-level
object and the value of every constant. It fails if `[...]` arrays lose
their elements. `bench typediff` with every package in API mode (a local
build) matched the compiler's export data on 7 repositories (7,787
packages, 297,174 objects).

Local A/B against main (dev-cold, 4 cores, 5 samples, 19 repositories):
geomean wall 0.978, CPU 0.981, with golang.org/x/text at 0.89 and
protobuf-go at 0.94; the same issues, and the hold-out (69
repositories) is unchanged.

### 2026-12-21: an edit below a build constraint keeps the package listing

An edit that changes only a Go file's contents reuses the previous `go
list` output unless the edited file had a build constraint line, whose old
value was unknown. On golang.org/x/tools the most imported package's first
file (`go/analysis/alias.go`) has one, and every edit there listed again:
of a 184ms edit run (macOS, 4 cores), 155ms was `go list`. On the Linux
runners these edits took 302 to 311ms, past the Goals' 0.3s.

Each run now records, apart from the manifest, a hash of the text before
the package clause of every Go file with a constraint line. The listing
stays when that text is unchanged, or when the file has no constraint line
any more (a listed file without one is always in). The hashes live in
their own cache entry, named by one key in the manifest: as a field of
each file's stamp they made runs with no change 2 to 4% slower, since
those runs decode every stamp.

Local A/B against main (4 cores, 10 samples, 19 repositories): edits
geomean wall 0.86 (append) and 0.88 (shift), with golang.org/x/tools at
0.21 and samber/lo at 0.32; no change runs geomean CPU 0.997. The issues
are the same, and `bench cachecheck` gives the issues of an uncached run
for every edit on the 19 repositories.

### 2026-12-21: not adopted while widening the margin over guff

Measured locally (macOS, 4 cores, 19 repositories, against main) and
left out:

- **Pre-sized `types.Info` maps.** Sizing `Types`, `Defs` and `Uses` from
  the source size before checking: dev-cold geomean CPU 1.004 (wall 0.971,
  within the run's noise), 5 samples.
- **S1032 skipped in packages that never use `sort.Sort`.** The check
  walks every function body for `sort.Sort` calls; the type index tells
  whether the package uses the function at all. It was 0.8% of CPU time
  in the Linux profile, but dev-cold geomean CPU was 0.999, 5 samples.
  No other check that walks bodies looks for a single function this way.
- **`GODEBUG=madvdontneed=1` on macOS.** `runtime.madvise` is 42% of CPU
  samples in macOS profiles and sys time is 25 to 40% of golyze's CPU
  time there. The setting skips `MADV_FREE_REUSE` but changed nothing:
  geomean CPU 1.005 over dev-cold and warm on six repositories.
- **Starting from golyze's own package listing.** `go list` is 25 to 35%
  of a local dev-cold run's wall time (172 of 550ms on
  golang.org/x/tools, 283 of 810ms on containerd) and 14 to 20% of its
  CPU time, about half of it in a second pass over every package's files
  (`load.loadPackageData`). A listing golyze makes itself still has to be
  checked against `go list`, which keeps the CPU time. While `go list`
  runs, the roots are already parsed on half the cores, so the wall time
  left to gain was estimated at 2 to 4% (see the entry below). That is
  less than the risk of reimplementing module resolution.
- **IR left unbuilt for generated files.** `buildir` is 12% of CPU time on
  Linux. Diagnostics in generated files are dropped, but facts computed
  from the IR are not. For example, the purity of protobuf getters lets
  SA4017 report an unused call in hand-written code, so skipping that IR
  would change diagnostics.

### 2026-12-21: not adopted after the Linux profile of 109a0ad

Measured or estimated from the Bench tools profile of main at 109a0ad
(95.8s of CPU samples over the 19 repositories), and left out:

- **Zeroing of reused heap memory.** `runtime.memclrNoHeapPointers` is
  4.4% of CPU time on Linux (43% of it from `initHeapBits`), against 1.4%
  on golang.org/x/tools on macOS, where golyze does not reserve the huge
  page block. The runtime zeroes memory below an arena's `zeroedBase`,
  which the block moves past its end; nothing short of the runtime's
  internals moves it back. At most 1 to 2%.
- **errcheck's exclusion names.** errcheck builds the names of every
  call's function to look them up in its exclusion list
  (`namesForExcludeCheck`, `types.WriteType`): 0.6% of CPU time, for a
  copy of the linter.
- **Parsing dependencies during `go list`.** About 200ms of `go list`
  leaves the cores mostly idle on lazygit and ebiten, while their
  dependencies take 140 to 230ms of parse time afterwards. Running the
  roots' parse beside `go list` slowed it by as much as it saved until
  dependencies cost less (1.5% then); parsing dependencies too would need
  golyze to resolve modules itself (vendor, replace, workspaces) for an
  estimated 2 to 4%.

### 2026-12-21: printf looks for interface implementations only when it needs them

printf finds the implementations of the package's interface methods with
a `satisfy.Finder` walk over every expression, and reads them only for an
interface method whose signature makes it a printf wrapper candidate, which
it considers in files at go1.26 or later. In the Linux runners' profile
the walk was 2.3% of CPU time. A copy of the analyzer
(`internal/third_party/xtools/printf`) walks only when such a method
exists. Upstream's test data passes, and fails when the walk never runs.
Its fact type keeps gob's name `*printf.isWrapper`, so the embedded
standard library facts still decode.

Local profiles (dev-cold, 4 cores): printf went from 6.0% of CPU time to
nothing measurable on golang.org/x/tools, 1.9% to 0.3% on tailscale and
1.6% to 0.2% on prometheus. Local A/B against the stdversion change
(dev-cold, 4 cores, 5 samples, 19 repositories): geomean CPU 0.995, wall
0.998; the same issues. The hold-out (69 repositories) is unchanged but
for one revive diagnostic on coredns that came from a race in golyze's
revive configuration, fixed apart.

### 2026-12-21: stdversion computes the standard library's new symbols once

govet's stdversion asks, in every package's pass, which symbols of each
imported standard library package are newer than the file's Go version
(x/tools' `typesinternal.TooNewStdSymbols`). The answer depends only on
the package and the version, and golyze type-checks the standard library
once for the whole run, so every pass computed the same maps again. In the
Linux runners' profile of golang.org/x/tools that was 5.6% of CPU time.
A copy of the analyzer (`internal/third_party/xtools/stdversion`) keeps
the answers for standard library packages for the run. It runs upstream's
test data, and fails it when the memo ignores the version.

Local A/B against main (dev-cold, 4 cores, 5 samples, 19 repositories):
geomean CPU 0.976, wall 1.000 (tools 0.910 wall, go-sqlite3 0.775 CPU;
the small repositories' wall moved by up to 11% both ways); the same
issues. The hold-out (69 repositories) is unchanged.

The copy of x/tools' symbol manifest is built on first use. Built at
start-up, next to upstream's copy that golyze also links, it added 0.8MB
and about 1ms to every run, which the Bench gate caught as warm runs 6 to
9% slower in CPU time (warm runs take 16ms); built lazily, a local warm
A/B on five repositories gives CPU 1.002.

### 2026-12-21: type sets of plain types skip NormalTerms

staticcheck's `typeutil.CoreType` and `NewTypeSet`, which the IR builder
and many checks call on every expression's type, went through
`typeparams.NormalTerms`, which makes a map and walks the type to find
that the type set of a type that is not an interface, a type parameter, a
union or invalid is the type alone. In the Linux runners' profile that was
1.4% of CPU time. They now answer for such types directly.
`TestPlainTypeSets` compares both with NormalTerms on every kind of type,
and fails if interfaces, unions or invalid types take the shortcut.

Local A/B against main (dev-cold, 4 cores, 5 samples, 19 repositories):
geomean wall 0.989, CPU 0.987 (opentelemetry-go 0.973, prometheus
0.978); the same issues. The hold-out (69 repositories) is unchanged.

### 2026-12-21: the heap asks for transparent huge pages

On the Linux runners golyze spent 1.4 to 2.8s of system time per dev-cold
run of a large repository (guff 0.45s on opentelemetry-go): GC is off below
the 3GiB memory limit, so every allocated byte is new memory, and the
kernel gives huge pages only to memory that asks for them (the "madvise"
mode), so the heap took a page fault for every 4KiB it first touched.
golyze now allocates a block of the memory limit's size, marks it
`MADV_HUGEPAGE`, frees it with one collection, and lets the runtime
allocate from it: the runtime keeps the mark on the mapping when it returns
pages to the kernel, and allocates from the lowest addresses first.
`TestHugePageHeap` (Linux) fails if the freed block loses the mark.

The block is allocated with `strings.Builder.Grow`, which does not zero
it. The runtime zeroes a whole span when any of its pages was used before,
so a `[]byte` block of 3GiB that began in freed memory was zeroed, and
brought into memory, whole: in the first Bench tools run with it, 6 of 133
golyze runs had a peak RSS of 3.1GB and 1.4 to 2.0s more system time
(go-sqlite3 at 2.0s instead of 0.36s). In a Linux container, with 64MiB
used and freed first, a 1GiB `[]byte` block raised RSS from 2MB to
1027MB; the test now checks that. 4MiB `[]byte` blocks kept it to 67MB,
but their 768 allocations made edit-append runs 3 to 12% slower.

It runs past the no-change check only: done at start-up, it made warm runs
of small repositories 12 to 14% slower (cobra, lo, go-sqlite3). A 2GiB
block left prometheus and tailscale, whose heaps pass 2GiB, 5.1% and 3.8%
slower than a block of the whole limit.

Bench A/B on the Linux runners against main, with a 2GiB block (dev-cold,
10 samples per build): wall time -19.7% on ebiten, -12.7% on
opentelemetry-go, -11.5% on lazygit, -9.5% on containerd, -9.0% on
prometheus, -9.0% on cobra; system time 1.59s to 0.55s on ebiten and
2.80s to 1.60s on prometheus, user time 1 to 5% lower (fewer TLB misses),
peak RSS 1 to 5% higher. Other scenarios on speed-short: ci-cold -5.6 to
-19.4%, edit-append -17 to -26%. macOS is unchanged: the call is a no-op
there.

### 2026-12-21: fact analyzers' results collect facts on first use

`fact_purity`, `fact_deprecated` and `nilness` each ended their run by
building maps of every fact of every package below the one analyzed, for
the checks that read their results (S1011, SA4017, SA4018, SA1019,
SA4023). Those checks run on root packages only, yet the maps were built
for each dependency too: in the Linux runners' profile, the fact
collection was a third of nilness's 2.3% of CPU time and most of the
other two analyzers' time. The results now collect the facts the pass
sees on first use, behind methods, so a dependency's results build
nothing. The checks' upstream test data passes, and fails when any of the
three results stops collecting.

Local A/B against main (dev-cold, 4 cores, 5 samples, 19 repositories):
geomean wall 0.997, CPU 0.992 (go-sqlite3 CPU 0.944, opentelemetry-go
0.973); the same issues. The hold-out (69 repositories) is unchanged.

### 2026-12-21: buildtag and directive read only the start of C files

On the Linux runners' profile of go-sqlite3, buildtag and directive took
33ms of task time each, in a run of 235ms: for each file of the package
that is not Go source they read the whole file, copied it into a string
and computed all its lines, though they stop at the first line that is
not a comment, and the package holds a 9.8MB C file. Their copies now read
such a file up to that line, through a `header` package and a `headerEnd`
in each that follows the analyzer's loops. `TestHeaderEnd` checks that the
start gets the diagnostics the whole file gets: on GOROOT, the bench's
module cache and repositories, the 45,781 C, C++, assembly and other such
files did, 503 of them read whole for having no such line.

Local A/B against main (dev-cold, 4 cores, 7 samples): go-sqlite3 wall
0.976, CPU 0.983; ebiten, fyne, sys, lo and cobra between 0.995 and
1.013; the same issues.

### 2026-12-21: staticcheck's checks use the type index govet's build

staticcheck's checks and govet's (inline, errorsas, hostport) each built
an index of a package's uses of objects, from two copies of the same x/tools
package: honnef.co/go/tools keeps one of its own, since the original is
internal to x/tools. The Linux runners' profile put the two at 2.4% of CPU
time. staticcheck's typeindex analyzer now requires x/tools' one, found
through inline's requirements, and returns an index whose methods forward
to it. Both are views (built again from the kept files for checks that
skip generated files), so the forwarding index of a view forwards to the
view of x/tools' one. `TestSharedTypeindex` fails if a method stops
forwarding or x/tools' index stops matching the methods it forwards to.

Local A/B against main (dev-cold, 4 cores, 5 samples, 19 repositories):
geomean wall 0.992, CPU 0.992, between 0.979 (opentelemetry-go) and
1.003; the same issues. The hold-out (69 repositories) is unchanged.

### 2026-12-21: root files are parsed while go list runs

The cores are mostly idle while `go list` runs (155ms on
opentelemetry-go, 885ms on tailscale, on the Linux runners). golyze now
walks the directories of the patterns, as the cgo scan does, and parses
the Go files the build context includes with half the cores, each
directory's files in the order go list gives a package them. `go list`
stays the source of truth: a parse task of a ModeFull unit takes a file
only if go list lists it under the same path, and only once, since a unit
below ModeFull removes function bodies from its syntax; any other file is
parsed by its unit as before. It runs only without a previous run's
manifest: after a run most packages are cached, and an edit that makes
golyze list again (lo's edit of a file with build constraints) took 31%
more CPU time with it.

On opentelemetry-go all 662 root files were taken, and the roots' parse
time went from 220ms to 7ms of task time, while `go list` took 155ms
instead of 131ms (one run).

Local A/B (dev-cold, 4 cores, 5 samples): wall geomean 0.985, CPU 1.014,
the same issues on all 19 repositories; lo 0.965, opentelemetry-go 0.974,
tools 0.975; sys 1.011, its listing being 69ms. With all four cores the
wall time was the same (0.990 on seven repositories) for more CPU time
(1.024). The hold-out diff is unchanged on all 69 repositories. An earlier
attempt, before dependencies were blanked and pruned, saved no wall time.

### 2026-12-21: the API hash writes into one buffer

Each computed package's API is hashed, so that a later run can tell
whether its importers' cache entries still hold. The hash took a
`types.ObjectString` per exported object, and that string per object made
the hash 2.2% of golyze's CPU time on the Linux runners' dev-cold profile,
4.4% on prometheus, and 12% of prometheus's allocated bytes. Each object is
now written with `types.WriteType` and `types.WriteSignature` into one
buffer that goes to the hash. `TestAPIHash` checks which edits change the
hash (signatures, receivers, constant values, unexported types, alias
targets, constraints) and which do not (moved declarations, bodies,
unexported functions and variables).

Local A/B (dev-cold, 4 cores, 5 samples): wall geomean 0.993, CPU 0.991,
the same issues on all 19 repositories; prometheus 0.957,
opentelemetry-go 0.958.

### 2026-12-21: dependency bodies are found without go/scanner

Blanking the function bodies of a dependency before parsing it was 2.7%
of golyze's CPU time on the Linux runners' dev-cold profile: it ran
go/scanner over the declarations, and made a token.File again after each
body. It now reads the bytes itself, as far as it looks: brackets,
semicolons (inserted ones included), and the keywords func, struct and
interface. A file with a byte that is not ASCII outside strings and
comments, or anything else it does not read the scanner's way, goes to
the scanner as before.

`TestBlankBodiesBytes` compares the two on edge cases and, with
`GOLYZE_SKIM_CORPUS`, on every Go file of a directory tree: on GOROOT's
source, the bench's module cache and its repositories, 979,587 files gave
the same bytes, and 1,194 (0.12%) went to the scanner.

Local A/B (dev-cold, 4 cores, 5 samples): wall geomean 0.991, CPU 0.990,
the same issues on all 19 repositories; prometheus 0.937.

### 2026-12-21: unused converts only the objects it reports

The unused check (U1000) was 4.8% of golyze's CPU time on the Linux
runners' dev-cold profile of the 19 repositories, 12% on
opentelemetry-go. Each node of its graph held an `Object` built when the
node was made: a formatted name with the receiver type, an object path,
and two resolved positions, for every object the package declares or uses,
though golyze reports only the unused ones and looks up used ones by name.
The copy in `internal/third_party/unused` now keeps the `types.Object` and
converts it when reporting; `Result.Used` holds only used objects that share
a name with an unused one, all golyze's wrapper looks up.

Local A/B (dev-cold, 4 cores, 5 samples): wall geomean 0.986, CPU 0.984,
the same issues on all 19 repositories; opentelemetry-go 0.954, tailscale
0.971. The hold-out diff is unchanged on all 69 repositories.

Not adopted alongside it, each against the build before it at 4 cores, 5
samples, issue counts identical:

- A lower memory limit, so that collections start earlier: 1.5GiB instead of
  3GiB gave wall 1.047 on the 19 repositories (prometheus 1.24, tailscale
  1.31), at half the peak memory (1.6GB instead of 3.1GB). Between 1GiB and
  2GiB the time hardly moves (single runs on opentelemetry-go, prometheus,
  text, ebiten, lazygit).
- A higher one: 6GiB gave wall 0.965 on the five largest repositories
  (prometheus 0.942, opentelemetry-go 0.943) at 5.5 to 5.9GB of peak
  memory. Left for a decision on memory, since the 3GiB limit is already
  above design.md's target.
- Presizing the maps of `types.Info` from the file sizes: wall 0.996.
- Parsing roots with `parser.SkipObjectResolution`: wall 0.980 on six
  repositories, but six issues changed, since ineffassign and others still
  read `ast.Object`.

### 2026-12-21: checks that look at one file at a time skip generated files

Diagnostics in generated files are always dropped, and on some
repositories most of the root code is generated (by bytes: ent 90%, text
80%, sys 77%, protobuf-go 62%). Analyzers whose diagnostics in a file
depend only on that file's syntax, the package's types and facts, and the
IR now run on a root without its generated files, with `inspect` and
staticcheck's type index built again from the files they see. Subagents
read every default check for state that crosses files; ST1000, SA5008,
testinggoroutine, hostport, and asmdecl do, and see every file, as do
analyzers with facts or a result. A generated file with a line directive is
kept (cgo's output points back to the user's files).

Local A/B (dev-cold, 4 cores, 5 samples): wall geomean 0.994, CPU 0.993,
the same issues on all 19 repositories; text 0.925, sys 0.981, the rest
within noise. The functions of generated files already got no IR body
unless a fact reads it, so the IR checks gained nothing more.

A first estimate filtered the files of every analyzer except buildir and
U1000 and gave opentelemetry-go 0.69; it was wrong, since analyzers whose
shared inputs (tokenfile) then lacked files failed early and skipped their
work. Also tried and dropped: errorsas and hostport on staticcheck's type
index instead of x/tools' copy, so that one index is built (0.997, issues
identical): inline still requires x/tools' index, so both were built.

### 2026-12-21: generated files' package-level initializers stay out of the init IR

The functions of generated files already got no IR body unless a fact
reads it, but the package's init function still held the initializer of
every package-level variable, and golang.org/x/text keeps its tables in
generated files: building that init function was 1.98s of text's 13.19s
of CPU on the Linux runners' profile, 15%. The initializers of variables
declared in generated files (without line directives) are now left out of
it, through a `SkipInit` hook added to the copy of honnef.co/go/tools' IR.
No fact is computed from the init function, and the checks on it report
where the initializer is, in the generated file.

Local A/B (dev-cold, 4 cores, 5 samples): wall geomean 0.991, CPU 0.990,
the same issues on all 19 repositories; text 0.879, tools 0.960.

### 2026-12-21: staticcheck's pattern matcher without per-node reflection lookups

staticcheck's pattern matcher was 9.4% of golyze's CPU time on the Linux
runners' dev-cold profile of the 19 repositories, 12% on
opentelemetry-go. A third of it was reflection done again for every node
tried: comparing the names of the pattern's and the AST node's types,
finding each field by name, and a new bindings map per node. `Symbol`
also built an `Or` pattern and the callee's qualified name for every call
it looked at. golyze now carries a copy of the packages it uses from
honnef.co/go/tools v0.8.2 (`internal/third_party/honnef`, as for revive),
whose matcher looks fields up in a table built once per pair of types,
makes the bindings map on the first binding, and rejects a callee whose
name is not the last element of the names a `Symbol` accepts before
building its qualified name.

The upstream test data of every check (150-odd, run from the module cache)
passes; before, only the copied checks and those on the IR ran theirs.
Local A/B (dev-cold, 4 cores, 7 samples, interleaved): wall geomean 0.981,
CPU 0.976, the same issues on all 19 repositories; staticcheck's analyzers
on opentelemetry-go went from 812ms to 715ms.

### 2026-12-21: dependencies are checked against the imports their declarations use

A dependency checked without function bodies still had every import
parsed and checked, though most imports of a package serve its bodies
alone: counted on the 19 repositories, pruning them would leave out 238 of
golangci-lint's 944 dependency packages and 430 of prometheus's 1,409.
The driver now lists, once it has parsed a dependency below ModeFull, the
imports whose names its blanked source selects from (`name.X`), plus dot
imports; the checker gets an empty package for the others, which is safe
since nothing it checks refers to them and it does not report unused
imports without bodies. A package that only such imports reach is not
parsed or checked: its parse waits for its importers' parses and is
skipped when none that is needed refers to it. A cache entry records the
imports its package was checked against, so a run after an edit skips the
same packages from the entries alone.

The first version parsed the dependencies in a pass before the run, which
made the checks wait for every parse: lo 1.25 and cobra 1.07 of the run
before, the roots' parse no longer overlapping the dependencies' work.
Waiting only for the importers' parses removed that. Walking every file
for selectors cost text 1.2% of CPU, with nothing to prune: the walk now
skips files without imports (tables) and stops once every import is found.

Local A/B against the previous build (dev-cold, 4 cores, 7 samples each,
interleaved): wall geomean 0.974, CPU 0.965, the same issues on all 19.
golangci-lint 0.908 (265 packages skipped of 1,129), sentry-go 0.893,
fyne 0.918, prometheus 0.950, containerd 0.956; no repository above 1.008.

### 2026-12-21: cgo's not-type probe no longer sends gcc looking for spelling suggestions

fyne's ci-cold took 131s on the Linux runners, as long as guff (130s),
against golangci-lint's 179s: 0.71 of golangci-lint where the goal is
0.1. A ci-cold profile (Bench tools, profile mode) showed the checks done
at 130.6s, all of it waiting for cgo. `go list -compiled -debug-trace`
put 80.7s of its 85.9s in one action, `cgo run github.com/go-gl/gl/v2.1/gl`.
In it, two of gcc's 16 runs took 44s each, both probes that cgo expects to
fail; `-O0` and `-g1` changed nothing, and `-ftime-report` put 99% in
"parser function body". The probe writes `name *__cgo_undefined__2;` for
each of go-gl/gl's names and reads an error on that line as "not a type".
For each of 2853 functions the variable was undeclared, and gcc looked
through every identifier and macro of the OpenGL headers for a spelling
suggestion. clang, darwin's compiler, limits those searches, which is why
darwin never showed it.

golyze's cgo tool runs now include a header that declares
`__cgo_undefined__2` as an extern of an incomplete struct type. A type
still declares a local variable; anything else multiplied by it is still
an error on that line, found without a search. The generated Go files are
the same: byte for byte on fyne's 43 and go-sqlite3's 11 on darwin, and
`TestProbeDecl` compares them for a type, a struct, a function, two
variables, an enum constant and four macros (declaring it as an `int`
fails that test: cgo can no longer tell the constants).

Bench tools on the three cgo repositories (run 50660401539, 3 samples):
fyne's ci-cold went to 8.1s against golangci-lint's 126.8s (0.065, was
0.707), issue counts equal (275). go-sqlite3 ci-cold 0.019, ebiten 0.055.

### 2026-12-21: profile-guided optimization from the Linux runners' profile

`cmd/golyze/default.pgo` is the merged CPU profile of golyze's dev-cold
runs on the 19 `speed` repositories from Bench tools in profile mode (run
50649687263, 4-core ubuntu runners), and `go build` now optimizes golyze
with it. A profile taken on darwin-arm64 had been unusable for this,
with half of its samples in `runtime.madvise`; built from it, golyze was
0.985 in wall time on 7 repositories.

Interleaved against the build without it at 4 cores (`-procs 4`, 9
samples, all 19 `speed` repositories on darwin-arm64): wall time geomean
0.977, CPU time 0.973, issue counts identical on all 19.

Rejected alongside it, each against the build before it at 4 cores, 19
repositories, issue counts identical:

- Parsing ModeDecl dependencies without object resolution: wall 1.000,
  CPU 1.001. After dependencies without facts moved to ModeAPI, too few
  remain at ModeDecl for it to show.
- Recording only `types.Info.Defs` for ModeDecl dependencies, which is all
  fact_deprecated reads: wall 0.996, CPU 0.996, within noise, for the same
  reason.

### 2026-12-21: dependencies with nothing to give facts are checked for their API alone

A dependency outside the standard library was checked at ModeDecl, with
types.Info, object resolution and comments, so that fact_deprecated,
inline and newexpr could run on it. Each of these starts from a text in
the source (`Deprecated:`, `//go:fix inline`, `return &`), so a
dependency whose files hold none of them can export no fact. Such a
dependency is now parsed and checked at ModeAPI and its analyzers are
skipped; a decl analyzer without a known text keeps the old behavior.

Interleaved against the build before it at 4 cores (`-procs 4`, 9
samples, all 19 `speed` repositories): wall time geomean 0.975, CPU time
0.974, issue counts identical on all 19. sentry-go 0.914, golangci-lint
0.943, prometheus 0.948, the repositories whose dependencies weigh most.

The Linux profile at 4 cores this followed from (Bench tools in profile
mode, run 50649687263, golyze before the change that blanks dependency
bodies): of 290s of samples over the 19 repositories, type checking took
21% (composite literals 9%, most of it in text's tables), parsing 15%,
IR construction 12%, and the other analyzers 41%. Task time on roots'
analysis was about two thirds of each run; dependencies' parsing and
checking took 37% of golyze's CPU time on prometheus, 51% on sentry-go
and 42% on golangci-lint, and under 5% on opentelemetry-go, protobuf-go
and tools.

### 2026-12-21: dependencies' function bodies are blanked before parsing

Dependencies are checked with `IgnoreFuncBodies`, and their bodies are
dropped after the check, yet the parser built every statement in them:
on containerd, parsing dependencies took 365ms of task time against
94ms for the roots (4 cores, `-v -timing`). Their files now have each
function declaration's body replaced by spaces before parsing, newlines
kept, so every position is unchanged. Function literals are left alone,
since a function type can open a composite literal whose elements set its
type (`[...]func(){f, g}`).

The driver checks a dependency in full when it finds a `//go:fix inline`
directive or a new-like function (`return &x`). A first version blanked
those bodies too and lost 67 issues on tailscale (30 govet inline, 37
SA1019): the dependency then failed its check on empty bodies and its
importers got no facts. Bodies that start with `return &` are kept, and a
package the driver checks in full is parsed again.

Interleaved against the build before it at 4 cores (`-procs 4`, 9
samples, all 19 `speed` repositories): wall time geomean 0.989, CPU time
0.975, issue counts identical on all 19. A smaller gain than the parse
time suggested; the parser's share of a dependency is mostly its
declarations.

### 2026-12-20: the cache lookup reads a package's files in parallel

The 10ms lookup on sys was not reading files twice. Of the 7.4MB it
hashes, the parser reads 0.45MB; the rest (6.8MB in `unix` alone) are
files excluded by build constraints for other systems, which only hashing
reads, one after another within the package. Timed on the lookup phase
(`-v`, 12 interleaved dev-cold runs on sys, median): 10ms as it was, 9ms
without hashing the parsed files (the most hashing the parser's bytes
could save), 1ms without the excluded files, 4.5ms reading a package's
files in parallel.

Adopted: the lookup reads the files the previous run did not record in
parallel, at most 16 at once across packages (the limit of the package
lookups), and a file shared by a package and its test variant is read
once. A recorded file is still hashed inline: it needs only a stat, and
sent through the shared limit those stats made edits on fyne and
containerd 2 to 8% slower in wall time and 5 to 17% in CPU time.

- Lookup phase (`-v`, 15 interleaved runs, median): sys dev-cold 11ms to
  6ms; containerd and cobra unchanged; edits unchanged (containerd 9ms,
  sys 1ms, 20 runs).
- Against `golyze-base` (5 samples, `speed`, ratio of medians with a 95%
  bootstrap interval): sys dev-cold 0.960 (0.950 to 0.973, half-split
  noise under 1%), 5ms; geomean over 19: dev-cold 0.988, edit-append
  1.004, edit-shift 0.999, warm 1.011. Warm returns before the lookup, so
  its 1.011 is the noise of a geomean here. CPU time on sys dev-cold rose
  9% (467 to 511ms), system time of the parallel reads.

Not adopted:

- Hashing the bytes the parser read: at most 1ms on sys (above), and dev
  edits and warm runs need the key before parsing.
- Four reads at once: sys's gain with 4ms of extra CPU time instead of
  44ms, but the lookup took 3ms longer on containerd and tailscale, whose
  many packages already read 16 files at once.

Correctness: issue counts identical on all 19 `speed` repositories in
every scenario. `TestSourceHash` fails on mutants that combine file
hashes in an order that loses which file holds which content, return
before the reads finish, reuse a hash from the previous run when only the
size matches, leave the excluded files out of the key, or share one
file's hash with another of the same name; `TestEditInvalidates` checks
edit-append, edit-shift and a same-size edit against a run without a
cache.

CI's bench (ubuntu-24.04, 4 cores, 10 samples) does not see it: sys
dev-cold 443.7ms against 441.7ms, not significant. The ~5ms saved is about
1% of sys's dev-cold on that runner, below what it detects (~2%), and the
extra CPU time does not show either.

### 2026-12-20: cache entries are written while the analysis runs

Timed with `-v` and log lines at each step of a dev-cold run's end, from
the last analyzer to the exit (medians of 2 to 4 runs): containerd spent
about 85ms there, opentelemetry-go about 38ms, sys 3ms. The serial fact
encoding (7ms on containerd), API hashes (9ms), issue filtering (7ms)
and the manifest's directory walk (62ms on containerd's 1,441
directories, 30ms on opentelemetry-go's 509) came after the analysis.
The walk hid the eight-at-a-time entry writes: moving it alone left
those writes as the end of the run (888 entries, 45 to 57ms on
containerd), and a dev-cold run without entry writes ended 50ms
(containerd) and 27ms (opentelemetry-go) earlier. sys's 15ms in the
dev-cold table is no longer there: its run ends 3ms after the analyzers.

Adopted:

- The driver hands each package to the engine as soon as its check and
  analyzers are done, with its facts encoded. The engine hashes its API
  then, and writes its entry once the computed packages it imports are
  written. Roots are filtered in the order the end-of-run loop used,
  since a `//nolint` directive in a file two variants share is judged
  unused by the first. A run that records an error stops writing entries
  for packages that finish after it (before, no entry of that wave was
  written).
- gob numbers types in the order a process first encodes them, and the
  number goes into the bytes; encoding facts in finishing order made 170
  of containerd's 300 fact-carrying entries differ between two runs. The
  fact types are now numbered up front, in a fixed order (0 differ in
  two runs each on sys, containerd and opentelemetry-go).
- The directory stamps are taken right after the listing, in the
  background.
- The end of a dev-cold run went from about 85ms to 8ms on containerd
  and from about 38ms to 15ms on opentelemetry-go (the last roots still
  write after the analyzers).

Interleaved against the build before it (`golyze-base`), 15 samples on
three repositories, golyze / golyze-base as the median of per-sample
ratios with a 95% bootstrap interval:

| Repo | golyze | golyze-base | Ratio (95% interval) |
|---|---|---|---|
| sys | 125ms, noise 0.8% | 126ms, noise 0.4% | 0.992 (0.971 to 0.995) |
| containerd | 751ms, noise 3.6% | 796ms, noise 0.4% | 0.946 (0.915 to 0.964) |
| opentelemetry-go | 700ms, noise 0.9% | 721ms, noise 2.7% | 0.976 (0.948 to 0.985) |

On all 19 `speed` repositories, 5 samples, the geometric mean of the
ratios was 0.973 for dev-cold, 0.946 for edit-append, where the walk no
longer ends the run (containerd 0.81, opentelemetry-go 0.85, ent 0.81),
and 1.009 for warm, which returns before any of the changed code. The
machine was shared with other sessions (load average 12 to 14) during the
19-repository run; per-repository intervals there are wide (containerd
dev-cold 0.925 to 1.068).

CI's bench (ubuntu-24.04, 4 cores, 10 samples) shows the same direction,
smaller: edit-append containerd -6.4%, ent -3.8%, opentelemetry-go -2.8%;
dev-cold within 1.2% (containerd's dev-cold takes 3.3s there, so the
~70ms saved is about 2%). The work moved off the end may cost more on
APFS than on Linux; not measured.

Not adopted: lower write concurrency. With the writes at the end, four
at a time ended containerd's run sooner than eight (72ms against 85ms
from the analyzers to the exit, 6 runs each; two: 88ms, one: 117ms,
sixteen: 87ms), but once the writes overlap the analysis that end is
gone, so eight was kept.

Correctness: issue counts are identical on all 19 repositories in every
scenario of the run above. The cache directories of dev-cold runs on sys,
containerd and opentelemetry-go, decoded (keys differ between builds,
since they include the binary), hold the same entries and manifest as
the base's: each entry's dependencies, API hash, facts digest and issues,
with issue order normalized. The base already writes an entry's issues
in finishing order, so two of its own runs differ in bytes there too
(3 of 7 entries on sys). After a dev-cold run, a warm run reports no
change and an edit-append run recomputes the same 2 packages as the base
on containerd and opentelemetry-go, with identical output. The race
detector finds nothing new in the engine and driver tests;
`TestPGOCopies` fails under it on the base as well (two goroutines set a
standard library package's imports from export data).

### 2026-12-20: the listing of cgo's files starts with the first listing

go-sqlite3's dev-cold ran two listings in a row before its one package
could be parsed: `go list -deps -test` (45ms), then `go list -compiled`
for the packages it reported with cgo files (130ms, with the cgo tool
racing it). Load now scans the patterns' directories for Go files that
import "C" (parsed up to the imports, under the build constraints of the
environment's GOOS, GOARCH, CGO_ENABLED and tags) and starts `go list
-compiled -deps` on them alongside the first listing. The first listing
stays the source of truth: compileCgo takes from the early listing only
the packages the first one reports with cgo files, and lists any the scan
missed, or that the early listing did not produce, on their own as
before. With CGO_ENABLED=0 or a pattern that is not a directory, nothing
is scanned; nor after a run of the same configuration with the cache, or
when the Go build cache directory does not exist yet (see below).

Adopted, timed against the build before it in interleaved runs (15
samples; golyze / golyze-base, wall-time medians, 95% bootstrap
interval):

| Repo | Before | After | Ratio | CPU ratio |
|---|---|---|---|---|
| go-sqlite3 | 297ms | 220ms | 0.741 (0.714–0.775) | 0.669 |
| fyne | 690ms | 664ms | 0.962 (0.822–1.060) | 1.047 |
| ebiten | 848ms | 871ms | 1.028 (0.916–1.232) | 1.015 |

fyne and ebiten are within noise. ebiten starts no early listing: none of
its files that import "C" build on darwin. CPU time also fell on
go-sqlite3 (1.38s to 0.92s); the cgo tool racing the listing now stops
sooner, but whether that accounts for all of it was not checked.

- `-deps`: without it, fyne's go-gl bindings, cgo packages of another
  module, waited for a listing of their own after the first, and fyne
  was slower (1.079, 1.014–1.096; go-sqlite3 0.738). The first listing
  itself slows when the early one runs beside it (fyne's `go list -deps
  -test` timed from the shell: 140ms alone, 180ms beside it); running the
  early one under `nice -n 15`, `taskpolicy -b` or GOMAXPROCS=2 did not
  remove that.
- The early listing stops at its first `-x` command: on an empty build
  cache it went on compiling all of the C code, a race the cgo tool wins
  anyway, and took cores from the rest of the run (go-sqlite3 ci-cold
  1.118, 0.990–1.197, CPU 1.113). Stopped there, ci-cold is within noise:
  go-sqlite3 1.009 (0.746–1.307, CPU 1.073), fyne 0.966 (0.903–1.063),
  ebiten 1.023 (0.994–1.044), 5 samples. The load average was 14 to 22
  from other sessions during the ci-cold runs.
- CI's bench (ubuntu-24.04, 4 cores) found what these runs had not
  measured: go-sqlite3 edit-append +7.56% wall and +18.48% CPU time, and
  ci-cold +5.78% CPU time. go-sqlite3 is a cgo package, so an edit never
  reuses the listing; the edit touched a plain Go file, the cgo cache
  already held the package's files, and the early listing only ran beside
  the first one (reproduced here: edit-append 1.059, CPU 1.506). On ci-cold
  it ran until its first command. It now starts only when the engine finds
  no manifest of the same configuration in the cache and the Go build
  cache directory exists. Timed again in one interleaved run (9 samples):

  | Scenario | go-sqlite3 | fyne |
  |---|---|---|
  | dev-cold | 0.756 (0.700–0.812), CPU 0.801 | 0.952 (0.906–0.981), CPU 1.027 |
  | edit-append | 0.985 (0.969–1.013), CPU 0.996 | 1.000 (0.918–1.018), CPU 0.992 |
  | edit-shift | 0.996 (0.952–1.049), CPU 0.998 | 0.989 (0.962–1.032), CPU 1.005 |
  | warm | 1.007 (0.996–1.027), CPU 0.986 | 1.004 (0.991–1.046), CPU 1.001 |
  | ci-cold | 1.008 (0.995–1.039), CPU 0.999 | 0.986 (0.934–1.017), CPU 0.998 |
- The scan costs 6ms (sys) to 12ms (containerd, opentelemetry-go) of
  wall time with CGO_ENABLED=1, and 60ms on kubernetes, in a goroutine
  beside `go list`. The corpus runs the repositories without cgo with
  CGO_ENABLED=0, where nothing is scanned, so the 19-repository run below
  does not see it; timed from the shell with CGO_ENABLED=1 (9 interleaved
  runs, medians), it is within noise: containerd 1.004, opentelemetry-go
  0.978, sys 0.979.
- A package whose cgo is only in a dependency (an application that
  imports go-sqlite3) is not found by the scan and waits for the first
  listing as before.

On all 19 `speed` repositories (dev-cold, 5 samples), golyze /
golyze-base is 0.980 in wall time and 0.978 in CPU time (geomean):
go-sqlite3 0.769 (0.735–0.783), fyne 0.948 (0.917–0.980), and the other
17 between 0.950 and 1.066, each interval containing 1.

Correctness: the full output is identical on go-sqlite3, fyne and
ebiten (dev-cold), and issue counts are identical in every interleaved
run, ci-cold included. `TestListMissing` fails on mutants that drop the
listing of packages the scan missed, use a failed early listing, or skip
packages the early listing did not produce; `TestSpeculationStopsWhenBuilding`
fails if the early listing is not stopped at its first command.

### 2026-12-20: the cgo race, the tail of the run, and the bench's warm cache

dev-cold of go-sqlite3 and fyne in `golt-speed-9` (0.73s and 6.0s) came
from the bench, not from golyze: the bench warmed the Go build cache with
`go list -deps -test` when it measured golyze alone, and with `-export`
only when golangci-lint was in the run. Without `-export` the cache
lacks the output of cgo's step for the dev shell's C compiler, so the cgo
tool won golyze's race in every sample, and since its output does not
reach the Go build cache, the next sample started without it again. The
warm step now always passes `-export` (go-sqlite3 0.73s to 0.27s, fyne
6.0s to 1.0s, golyze alone).

Adopted, each timed against the build before it in interleaved runs
(medians of 7 to 9):

- The packages' API hashes, which the cache keys of their importers
  need, were computed one after another once the analyzers were done;
  they are now computed in parallel. Unbounded, the cache writes that
  follow made the exit of a run wait up to 1.08s on golangci-lint (files created
  at once in one APFS directory contend), so writes run eight at a
  time.
- govet's directive and buildtag analyzers each parsed the package's
  ignored files (those another build would compile) on their own; copies
  of the two (x/tools v0.54.0, BSD-3) read one shared parse.
- With these two, sys went from 162ms to 115ms and the dev-cold
  geomean against the start of the round from 1.03 to 1.00 (golyze /
  golyze-base 0.972 over 19 repositories, 5 samples).
- On a warm Go build cache, `go list -compiled` reads cgo's output from
  it, but the cgo tool racing it ran the C compiler on every cgo package
  at once and slowed it threefold (fyne: 520 to 610ms of listing against
  220 to 240ms without the tool), and cancelling the tool left its
  compilers running. The tool's process group is now killed, and the tool
  runs one package at a time until `go list -x` prints a command, which
  it does only when it has to build: fyne 1.07s to 702ms, go-sqlite3
  295ms to 270ms, ci-cold unchanged (fyne 7.4s; go-sqlite3 has one cgo
  package).
- Load returned only once every cgo package had its files; the files now
  come in the background, and only cgo packages wait for them before
  parsing: fyne 655ms to 604ms, go-sqlite3 274ms to 258ms.
- A run of an analyzer with facts waited for its runs on direct imports
  only, but reads the facts of every package it can see; behind a
  dependency that runs no analyzers (a module dependency importing a
  root), it could read a root's facts while they were written. The race
  detector found it on ebiten (3 of 8 runs), and a concurrent map access
  crashed one dev-cold sample on ent. Runs now wait for the nearest runs
  on every import path; no time measurably changed.

Not adopted:

- Parsing the root packages speculatively from a directory walk while
  `go list` runs: their parse left the critical path (380ms of task time
  to 10ms on opentelemetry-go), but `go list` slowed by about as much, and
  the wall time stayed within noise.
- GOGC=100 (834ms on opentelemetry-go) or 400 (713ms) instead of GC off
  until the memory limit (690ms); presizing unused's node tables.
- Turning off the runtime's `MADV_FREE_REUSE` on macOS: 2 to 4% of wall
  time, though page faults and `madvise` took about 40% of a CPU
  profile. The profiler over-attributes system calls on macOS; the
  earlier "about 1s of CPU time per GB" was read from it.
- Initializing only the enabled linters' packages: package
  initialization takes about 8ms (`GODEBUG=inittrace=1`), which matters
  only on sys; not prototyped, since the linters register through package
  initialization and the saving is below sys's 16ms gap.
- Caching `go list`'s output for dev-cold: dev-cold starts with an empty
  tool cache by definition, so a cached listing cannot apply; edits already
  reuse it.
- Running packages on the critical path first: the driver already orders
  tasks by their height in the graph; on opentelemetry-go the cores sit
  idle only while `go list` runs, so there is no idle time left to fill
  after it.

Correctness: output is identical to the start of the round on all 19
`speed` repositories for the changes other than the compatibility fixes
(issue counts in the interleaved runs; the full output compared on all
19 for the govet copies and the fact-analyzer wait, and on go-sqlite3,
fyne and ebiten for the cgo changes, which touch only cgo packages). The copies of directive and buildtag were checked against
the originals on upstream's test data placed in temporary modules (same
output; a copy that dropped the parsed files differed), not by running
upstream's analysistest suites on them. `TestIgnoredFiles` and
`TestFactPrereqs` fail on a mutant that drops the parsed files or the
walk past a dependency without analyzers. The comparisons are medians of
interleaved samples, not benchstat.

### 2026-12-20: gocritic and gosec stop repeating work

Changes in copies of upstream code under `internal/third_party`
(go-critic MIT, gosec Apache-2.0, zxcvbn-go MIT), each measured on its
own:

- gocritic's embedded rules: each of the 40 rule groups has a ruleguard
  engine, and each engine whose rules name a `fmt` or `io` type, plus
  the engine that lists the groups, type-checked the package and its
  dependencies from GOROOT's source in every process. The groups are now
  listed from the precompiled rules, and every engine starts from `io`
  and `fmt` read from the standard library's export data that golyze
  bundles (from one shared source import without it). The rules use the
  packages only to look up interfaces whose methods use predeclared
  types.
- gocritic's embedded rules allocated a runner state, several MB of
  matcher buffers, for every file and group; a pool per group now reuses
  it, as ruleguard documents.
- gosec G101's entropy check decoded zxcvbn-go's qwerty graph from
  gzipped JSON for every spatial match (1GB of allocation in the five
  repositories below); its size and degree are now computed once. G116
  scans the file's bytes for the encodings of the bidirectional
  characters instead of decoding every rune.
- gosec's taint analyzers built the class hierarchy call graph of the
  package's whole program in every package that calls a sink, though a
  third of those never read it; the copy builds it on first read.

Not adopted: handing G116 the source golyze parsed instead of opening the
file again showed 1s of `open` in the profile and nothing in the
interleaved runs (wall time 1.001, CPU time 1.015).

- Correctness: go-critic's test data of every embedded checker passes,
  with and without the export data, and the test fails if a group imports
  a package from source; gosec's samples of G116 and of every taint
  analyzer pass on the copies, and the taint samples fail when the call
  graph is withheld; the byte scan matches upstream's decoding on random
  input; zxcvbn-go's entropy of 312,859 distinct string literals from
  four repositories matches upstream. Output on the 19 speed repositories
  is identical after each change, with gocritic's default checks, with all
  of them, and with gosec; gosec's G602 column on two lines of prometheus
  differs between runs of one build too, so gosec was also compared by
  line.
- CPU profile of five repositories (tools, containerd, prometheus,
  tailscale, opentelemetry-go), one dev-cold run each, against
  `d6adacb`: with all gocritic checks, CPU time 33.43s to 28.75s and the
  embedded checkers' labeled time 9.44s to 4.55s; with gosec, CPU
  time 48.08s to 42.31s and allocation 13.37GB to 11.45GB.
- Speed group, dev-cold, interleaved, 5 samples, against `d6adacb`
  (benchstat):

  | Configuration | Wall time | CPU time | Peak RSS |
  |---|---|---|---|
  | gocritic's default checks | 0.654 (18 of 19 better) | 0.845 (17 better) | 0.697 |
  | all gocritic checks | 0.511 (19 better) | 0.666 (18 better) | 0.465 |
  | gosec | 0.954 (14 better) | 0.945 (12 better) | 0.926 |

  No repository was worse. On small repositories the fixed cost was most
  of gocritic's: cobra 0.254s to 0.098s with the default checks, 0.427s to
  0.103s with all of them.

### 2026-12-20: staticcheck's checks on the IR share their work and build less

Three changes to the 55 default checks on staticcheck's IR and its builder
(buildir), in `internal/third_party/staticcheck` (MIT):

- buildir created, for every direct import, a member for each object in
  its scope and each method of its named types: 43% of its allocation.
  It now creates the objects the package refers to, and the rest on
  demand, as upstream does for an indirect import.
- The 24 checks on callcheck each walked every instruction and built the
  name of every callee. One pass now finds the call sites a rule names,
  and each check visits them in upstream's order. Seven more checks
  (SA1015, SA1025, SA2003, SA4012, SA5005, SA9007, ST1005) walk only the
  functions that call their target.
- golyze drops the diagnostics in generated files, so their functions get
  no IR body, except those whose body the nilness or purity facts read.

`-cpuprofile` now labels samples with the analyzer's name (`pprof
-tagfocus=analyzer=buildir`), which the numbers below are split by.

- Correctness: the upstream test data of every check on the IR passes,
  and fails under a mutation of each change (an empty call-site index, no
  callers, the facts' bodies dropped as well); output on the 19 speed
  repositories is identical after each change; the fact digests of eight
  repositories are identical, and a test compares the facts of a
  generated file with and without its bodies.
- CPU profile of five repositories (tools, containerd, prometheus,
  tailscale, opentelemetry-go), one dev-cold run each:

  | | Before (`43d10cf`) | After |
  |---|---|---|
  | CPU time | 40.98s | 36.57s |
  | buildir | 4.93s | 3.73s |
  | Checks on the IR | 3.68s | 1.22s |
  | nilness, purity and ctrlflow facts | 0.92s | 1.14s |
  | Allocation | 14.66GB | 11.75GB |
  | Allocation in buildir | 2.56GB | 1.21GB |

- Speed group, dev-cold, interleaved, 5 samples: wall time and CPU time
  geomean 0.988 and 0.988 for the imports, 0.955 and 0.956 for the call
  sites, 0.984 and 0.991 for the seven checks, 0.998 and 0.996 for the
  generated files (0.92 CPU time on opentelemetry-go, 0.97 on
  protobuf-go). All three against `43d10cf`: wall time 0.946, CPU time
  0.919, peak RSS 0.889 (benchstat, medians: wall time better on 11
  repositories at p≤0.032, CPU time on 15, none worse).

### 2026-12-20: copies of six staticcheck checks test nodes before matching

S1038, QF1010, QF1012 and SA1012 ran staticcheck's pattern matcher on
every call, whose `Symbol` builds the callee's full name as a string for
each; S1008 built an `ast.CommentMap` for every file; QF1008 called
`PathEnclosingInterval`, which walks the file from its root, for every
nested selector. Their `Run` functions are copied into
`internal/third_party/staticcheck` (MIT) with a syntactic test in front
that accepts every node the upstream code can report on; QF1008 takes the
same path from the inspector's cursor.

- Correctness: each check's upstream test data passes against the copy,
  and a mutation of each test fails it; output on the 19 speed
  repositories is identical; QF1008's path equals
  `PathEnclosingInterval`'s for all 2,246,411 nested selectors in 232,303
  corpus files.
- Seven repositories that fail dev-cold, CPU profile: 60.3s before,
  49.6s after; the pattern matcher 4.17s to 1.19s, the six checks 3.45s
  to 0.09s; allocation 20.1GB to 17.8GB.
- Speed group, dev-cold, against the build before both entries of this
  day, interleaved: wall time geomean 0.902, CPU time 0.869.

### 2026-12-20: declaration-only dependencies skip inline and newexpr

A dependency left at declarations only has no `//go:fix inline` directive
and no function shaped for newexpr, so these two analyzers find nothing in
it; they still ran, with the inspect and typeindex passes they require.
The inspector sizes its event slice by each file's extent, which still
spans the removed bodies, about ten times the source size.

- prometheus, dev-cold: allocation 8.37GB to 6.89GB, identical output.
- prometheus, tailscale, containerd, opentelemetry-go: CPU time geomean
  0.971; wall time within noise.

### 2026-12-20: the standard library's types ship inside the binary

With dependencies checked without bodies, the standard library's parse and
type check (40 to 110ms elapsed, `-v` "checks done at") sat on the critical
path of every cold run: zap spent 215ms of CPU parsing and 114ms checking
it. A prototype read the export data of the 222 standard library packages
zap needs in 7.5ms. The binary now carries the export data of every
standard library package per build (1.8MB, each package compressed alone)
and reads those a run needs, in dependency order.

| dev-cold, `/usr/bin/time`, 2 runs | Before | After |
|---|---|---|
| zap | 0.15s, 0.16s | 0.11s, 0.11s |
| lo | 0.25s, 0.25s | 0.21s, 0.21s |
| prometheus | 1.91s, 1.95s | 1.78s, 1.78s |

| Goals, speed group (3 samples) | Before (`golt-speed-5`) | After (`golt-speed-6`) |
|---|---|---|
| CI cold | 12/19, 0.87 | 17/19, 0.80 |
| dev-cold | 2/19, 1.22 | 8/19, 1.06 |
| edit-append | 19/19, 0.32 | 19/19, 0.22 |

Two differences surfaced and were fixed before the change was kept:
export data holds only what importers can reach, so facts about other
objects stopped the reading of a package's facts (sys lost an SA1019), and
a package read from export data lists as imports only the packages its API
mentions, so musttag missed `encoding.TextMarshaler` behind
`encoding/json` (one issue on tailscale). The all-linters differential is
back to the gomoddirectives differences alone, and cachecheck gives 38 of
38 runs equal.

### 2026-12-20: staticcheck's directives analyzer skips files without directives

`-timing` on opentelemetry-go showed staticcheck's `directives` analyzer at
3.9s of elapsed analysis time, more than any check: it builds an
`ast.CommentMap` for every file to find `//lint:` comments, and the
repository's generated files are large. Only files with such a comment
are passed to it now.

| opentelemetry-go, dev-cold, 2 runs | Before | After |
|---|---|---|
| user CPU | 9.65s, 9.51s | 7.35s, 7.35s |
| wall | 1.11s, 1.09s | 0.92s (one run 1.42s) |

The output is identical on opentelemetry-go and prometheus, and a test
checks that `//lint:ignore` still reaches unused.

### 2026-12-20: dependencies get declarations only, unless a rule's facts need bodies

A dev-cold run (warm Go build cache, empty golyze cache) type-checked every
non-standard dependency with function bodies and ran every facts analyzer
on it, staticcheck's IR builder included. On prometheus, with the phase
times `-timing` prints (elapsed time summed over workers): dependency
parse 4.6s, type check 9.6s, analysis 29.3s (buildir 19.7s, nilness 5.3s,
printf 2.6s), against 16.4s of analysis on the roots.

Dependencies are now checked without bodies and run only the analyzers
whose facts come from declarations; a package holding a function whose
facts come from its body, found by a syntactic test (`//go:fix inline`,
newexpr's `return &x`), is checked in full; contextcheck, when enabled,
checks every dependency in full (design.md, "Facts and dependency
packages").

| prometheus, dev-cold | Before | After |
|---|---|---|
| wall (`/usr/bin/time`, 2 runs) | 7.07s, 6.89s | 2.62s, 1.98s |
| user CPU | 65.0s, 63.6s | 16.1s, 16.7s |
| issues, default linters | 945 | 945, identical |

| Goals, speed group (3 samples) | Before (`golt-speed-4`) | After (`golt-speed-5`) |
|---|---|---|
| CI cold | 9/19, 1.12 | 12/19, 0.87 |
| dev-cold | 0/19, 1.69 | 2/19, 1.22 |

The differential with all 113 linters on the speed group is unchanged:
597,631 matched, the same 29 and 1 gomoddirectives differences as before,
no issue added or lost. Before bodies were removed after the declaration
check, exhaustive lost 77 issues: its `enumerated` analyzer walked
unchecked bodies and failed.

### 2026-12-20: reuse the package listing after a content-only edit

Every edit run called `go list` again (0.11 to 0.37s), the largest part of
an edit run on large repositories. The listing is now kept in the cache
and reused when only the contents of Go files changed and no edit touches
imports, package names, build constraints or embeds (an edited file's
imports are parsed alone and compared with the package's listed imports).

| Edit run, median of 3 | Before (`golt-speed-3`) | After (`golt-speed-4`) |
|---|---|---|
| containerd, edit-append | 340ms | 97ms |
| prometheus, edit-append | 330ms | 110ms |
| tailscale, edit-append | 582ms | 136ms |
| speed group, edit-append | 16/19, 0.63 | 19/19, 0.33 |
| speed group, edit-shift | 16/19, 0.63 | 19/19, 0.32 |

`bench cachecheck` on the speed group: 38 of 38 runs equal to a run on an
empty cache.

### 2026-12-20: revive gets golyze's standard library types

revive type-checks each package again with `importer.Default()`, which
reads export data for the standard library only, about 60ms per import per
package. A vendored copy of revive (MIT) takes an importer hook, and golyze
hands it the standard library packages it has already checked, failing
for others exactly as the default importer does. On lazygit with revive
alone, dev-cold went from 3.5–4.2s to 1.1–1.6s with the same 7,779 issues
(measured while other runs used the machine); the revive differential on
the speed group stays at 18,894 matched, none different. revive is not
among the default linters, so the Goals numbers do not change.

### 2026-12-20: fix: standard library facts for the bench's pinned Go

The bench runs with the Go version corpus.json pins (1.27.5), the dev shell
with 1.27.4; only the 1.27.4 bundles were in the binary, so every bench run
computed the standard library's facts (CI cold 1/19 instead of 7/19). `just
stdfacts` now writes bundles for both, and a test fails when the pinned
version has none.

### 2026-12-19: schedule analyzers, not packages; release memory early

Before, every package ran its analyzers in sequence on one goroutine, after
all of its imports had finished, and the whole program kept every package's
syntax, type information and analyzer results (IR above all) to the end.
With a fixed memory limit, the larger repositories spent the run collecting
garbage near the limit.

After, one task graph covers parse, type check and each analyzer per
package. Analyzers without facts on a package wait only for its type check;
analyzers with facts also wait for the same analyzer on its imports. Ready
tasks run by the length of the import chain below them. Results are dropped
by their last consumer, and a dependency's syntax and type information once
its last analyzer ran.

| Repo | Before: wall | Before: CPU | After: wall | After: CPU |
|---|---|---|---|---|
| cobra | 610ms | 0.99s | 407ms | 1.28s |
| lazygit | 2.81s | 18.82s | 1.09s | 7.54s |
| text | 3.99s | 32.15s | 1.50s | 12.11s |

Diagnostics on the speed group are unchanged (differential test: 16,840
matched, 0 mismatches).

### 2026-12-19: unused computes object paths with one encoder

Profiling samber/lo showed U1000 at 640ms of analysis time, nearly all in
`objectpath.For`, which traverses the whole package scope on every call.
`internal/third_party/unused` is a copy of honnef's `unused` that shares one
`objectpath.Encoder` per analysis; the output is unchanged (differential
test: 16,840 matched, 0 mismatches on the speed group).

| Repo | Before: wall | Before: CPU | After: wall | After: CPU |
|---|---|---|---|---|
| lo | 1.04s | 3.81s | 625ms | 3.16s |
| sys | 507ms | 1.65s | 406ms | 1.47s |
| lazygit | 1.07s | 7.53s | 1.07s | 7.28s |

The same fix belongs upstream; golyze keeps the copy until it lands.

### 2026-12-19: standard library facts ship inside the binary

On small modules the facts analyzers on the standard library were most of
a cold run: on cobra, 970ms of 1.2s CPU went to standard library packages
(full type check, IR, facts), the same work for every module built with one
toolchain. `just stdfacts` now computes the facts of every standard library
package for a toolchain, GOOS, GOARCH and CGO_ENABLED, and golyze embeds the
result (`internal/stdfacts/data`, 45KB per target, gzip). A run whose build
matches checks the standard library without function bodies and decodes
the facts by object path; build tags, GOEXPERIMENT, other analyzer flags or
another toolchain fall back to computing them. `GOLYZE_STDFACTS=off` turns it
off for comparison.

| Repo | Off: wall | Off: CPU | On: wall | On: CPU |
|---|---|---|---|---|
| cobra | 406ms | 1.25s | 304ms | 0.45s |
| zap | 512ms | 2.52s | 306ms | 0.76s |
| lazygit | 1.05s | 7.34s | 825ms | 5.70s |
| text | 1.61s | 12.95s | 1.27s | 9.98s |

Diagnostics are unchanged on the speed group (16,840 matched, 0
mismatches). Profiled runs are slower than unprofiled ones; the unprofiled
cobra run went from 262ms to 130ms.

### 2026-12-19: on-disk cache with early cutoff; cgo without compiling C

The cache keeps, per package, the public API hash, the facts, and for linted
packages the issues after per-package filtering. An entry is found by the
package's own inputs (source hash, configuration, golyze build, go
environment) and used when the dependencies it was computed with still have
the same API hash and facts digest. A run decides packages in dependency
order and computes only the misses, in as few driver runs ("waves") as
early cutoff allows: an edit that keeps a package's API and facts
recomputes that package alone.

- The API hash leaves out positions, so inserting a line keeps importers
  cached; their issues cannot point into another package (golyze checks
  this before writing an entry).
- It also leaves out unexported functions, variables and constants, which
  importers cannot name: cgo names its helpers after a hash of the files,
  and a comment in a cgo file changed the hash.
- A no-change rerun compares the size and modification time of every
  source file, module file, configuration file and main-module directory
  from the previous run and returns its result without calling go list.

`go list -compiled` compiled and linked all C code of a cgo package to
produce the Go files golyze type-checks (8.4s for go-sqlite3 with an empty
build cache). golyze now also runs the cgo tool alone, which writes only the
Go side (0.32s), keeps its output in the cache by the hash of its inputs,
and takes whichever finishes first.

`go run ./bench cachecheck` applies the measured edits and compares a run on
the cache from before the edit with a run on an empty cache: all 18 runs on
speed-short are the same.

### 2026-12-19: keep cgo output from whichever way finishes first

When `go list -compiled` won the race, the cgo tool runs were cancelled and
nothing was kept, so the next run raced again. With a Go build cache that no
longer held the cgo step, `go list -compiled` recompiled the C code and the
cgo tool alone took 4.6s on go-gl's OpenGL bindings (it runs the C compiler
over the headers). fyne's edit runs were bimodal: 207ms or 5.0s.

golyze now looks up every cgo package in its own cache first and races only
for the missing ones; when `go list -compiled` wins, its files are copied
into the cache under the same key.

| fyne, edit run | Before | After |
|---|---|---|
| `go list` + cgo step (`-v` phase log) | 4,697ms | 117ms |
| edit-shift median, 3 and 5 samples | 4.06s (207ms–5.01s) | 203ms (202ms–207ms) |

## Local rules

### Pattern rules

`.golyze/rules/<name>.yaml` defines `local/<name>`, with a format that
[design.md](design.md#only-go-rules) has since dropped: a Go snippet with `$x` (one node),
`$*x` (any number of list elements) and `$_`, a statement sequence, or a
declaration; `where` conditions on a metavariable (`type`, `implements`,
`assignable-to`, `object.in` with a list or `$options.<name>`, `text`,
`not`); `inside` and `not-inside`; typed options with defaults set from
`.golyze.yaml`; `{x}` in the message; a required hint carried into the JSON
output. A rule that fails to load is a configuration error. The rule files
are part of the cache key and of the no-change check.

`golyze rule test` runs each rule's examples and fails a rule without both an
invalid and a valid one; `golyze rule try <rule.yaml> <file.go>` prints what a
rule reports on one file. Examples are type-checked against the standard
library from source; a test of the shipped example takes 0.7s, most of it
importing `time` from source.

Not done: `has`, `fix`, running changed rules' examples during `golyze run`,
and the approval of changes to a rule.

### Go rules

The prototype tried the in-process form: golyze generates a main package that
calls `golyzemain.Main` with the rule module's `Analyzers`, builds it in a
workspace with golyze's module and the rule module, and keeps the binary by
the hash of golyze's build, the toolchain and the module's `go.mod`, `go.sum`
and Go sources. `golyze run` with a configuration that enables a Go rule runs
that binary in its place. A separate worker process was the alternative.

Measured with one Go rule (`ctxfirst`, a `FuncDecl` walk), dev-cold (empty
golyze cache, warm Go build cache), median of 5:

| Repo | golyze, no Go rule | with the Go rule, binary cached | with the Go rule, binary built in the run |
|---|---|---|---|
| cobra | 0.12s | 0.12s | 0.83s |
| lazygit | 0.78s | 0.76s | 1.48s |

- In-process, the rule costs nothing measurable: it shares the parse, type
  check, inspector and cache with the built-in rules.
- A separate worker would type-check again whatever missed the cache. The
  lower bound is golyze's own listing and type checking: 30ms + 53ms on
  cobra and 153ms + 370ms on lazygit (from the `-v` phase log), before any
  facts the rules need.
- Building the binary costs 0.7s with a warm Go build cache, once per
  change of golyze or the rule module. The binary sits in the golyze cache
  directory, so a CI job that does not keep that directory pays it on
  every run.

How this grows with the number of rules is in [Custom rules at
scale](#custom-rules-at-scale-2026-12-22).

Adopted: the in-process build. Open: how a released golyze, which has no
source tree to import, rebuilds itself.

## Linters

The prototype carried every linter golangci-lint had at the pinned revision
except its formatters (gci, gofmt, gofumpt, goimports, golines, swaggo) and
gomodguard_v2 (added later): 114 linters with 688 checks, 494 of them on by default. Each runs in-process
as the upstream analyzer, at the module version golangci-lint pins, behind
a golyze wrapper that maps golangci-lint's settings to rule options. The 17
linters that depend on golangci-lint's own mechanisms (contextcheck,
depguard, dupl, errcheck, gocognit, goconst, gocritic, gocyclo,
gomoddirectives, gomodguard, gosec, importas, nolintlint, promlinter,
revive, unconvert, unused) are among them; their reporter and context
roles are reproduced in the wrappers, and nolintlint's unused-directive
check in the report processor.

### Differential test, default settings

`go run ./bench diff -group speed -linters <all 113>` runs golangci-lint
with every linter enabled at its defaults, output thinning off, against
golyze with the same linters, and compares file, line, linter and message.

| Matched | Only golyze | Only golangci-lint | Same-line collisions |
|---|---|---|---|
| 597,596 | 29 | 1 | 4,148 |

Every linter agrees at 100% except gomoddirectives on sentry-go (5
matched, 29 only golyze, 1 only golangci-lint). Each difference is
classified:

| Difference | Kind | Reason |
|---|---|---|
| gomoddirectives on a go.work workspace | intended | golangci-lint checks one go.mod per run, the module of whichever package's pass reaches it first; golyze checks every workspace module, deterministically. |
| same-line collisions | intended, post-processing | golangci-lint keeps one issue per line (uniq_by_line); which one survives depends on map and goroutine order, so the harness counts a line where both tools report but keep different issues as a collision, not a mismatch. |

Linters with no issue on the speed group (gochecksumtype, grouper,
arangolint, clickhouselint, ginkgolinter, loggercheck, sloglint,
zerologlint, maintidx, bidichk, goheader, decorder, gomodguard, importas)
are only checked for wiring; their non-default options are covered by unit
tests, not by the differential.

Intended differences in options the default run does not reach, from the
wrappers:

- testifylint: golyze runs every checker and filters afterwards, so
  disabling a higher-priority checker also drops the lower-priority report
  on the same call, where upstream would report it.
- loggercheck: a function matched by a built-in library and by a custom
  rule is reported twice.
- paralleltest, gocritic, revive: the Go version comes from the `go` line
  of go.mod; golangci-lint prefers a `toolchain` line.
- gosec `severity` and `confidence` apply per check, not linter-wide.

### Processors

| golangci-lint processor | golyze |
|---|---|
| nolint (`//nolint`, unused-directive detection) | report processor; unused directives are resolved per package pass, not across the run |
| generated | strict detection (the `// Code generated ... DO NOT EDIT.` header), golangci-lint's default; files only lax mode treats as generated belong in `ignores`, and `golyze migrate` lists them there |
| uniq_by_line | report processor, keeping the issue golangci-lint's order would keep |
| exclusion rules, presets, paths | not in .golyze.yaml by design (they belong in the baseline); `bench diff -own` applies them the way golangci-lint does to compare the final output |

### Repositories' own configurations

`golyze migrate golangci-lint` converts a v2 configuration: `linters.default`
and enable/disable into explicit rule IDs, each linter's settings into
options (linters that select sub-checks, such as govet, staticcheck,
gocritic, revive, testifylint, gosec, modernize and mnd, translate their
own vocabulary), `run.build-tags` into `builds` and `run.tests: false`
into an ignore. Exclusions, presets, formatters and v1 configurations are
listed as not converted.

`go run ./bench diff -own` runs golangci-lint twice on each repository's
own configuration, with and without its exclusion rules, presets and
paths, and golyze with the migrated configuration. The analyzer stage
compares golyze with the run without exclusions; the final stage compares
golangci-lint's real output with golyze's after the bench applies the same
exclusions.

Tuning set (the diag repositories that are also in speed):

| Stage | Matched | Only golyze | Only golangci-lint |
|---|---|---|---|
| analyzers | 5,859 | 0 | 0 |
| final | 127 | 0 | 1 |

The one final difference (lo) is intended: golangci-lint applies exclusion
rules before nolint, so a `//nolint:revive` whose issue an exclusion rule
removed is reported as unused; in golyze the exclusion is a baseline entry
applied after inline suppressions, so the directive still suppresses an
issue.

Hold-out (the 58 diag repositories outside speed), measured without tuning
on it. The first run found the differences in the second table; they were
then reproduced and fixed on fixtures outside the hold-out, with
golangci-lint as the oracle (`go run ./bench compat`, one directory per
behavior under `bench/compat`), and the hold-out was run once more:

| Run | Stage | Matched | Only golyze | Only golangci-lint |
|---|---|---|---|---|
| first | analyzers | 37,812 | 564 | 49 |
| first | final | 5,150 | 544 | 36 |
| after the fixes | analyzers | 37,877 | 0 | 43 |
| after the fixes | final | 5,163 | 0 | 36 |

| Difference in the first run | Count (analyzers / final) | Kind | Now |
|---|---|---|---|
| issues in files golangci-lint's `generated: lax` treats as generated (vitess, circl, gitea, fasthttp, fiber, grafana, nats-server); buf's usetesting issues are in a file headed `// Generated. DO NOT EDIT.`, also lax | 537 + 1 only golyze / 522 + 1 | golyze bug | fixed: `golyze migrate` lists the files lax mode treats as generated in `ignores` (fixture `generated-lax`) |
| a test file of go-ethereum passing `*testing.T` to a package type-checked against another copy of it | 18 only golyze / 18 | golyze bug | fixed: go list lists a package again under a test or PGO variant when profile-guided optimization is on; golyze merges copies with the same files (fixture `pgo-copies`) |
| positions in Ragel output with `//line` directives naming the same .go file (hcl) | 5 only golyze, 6 only golangci-lint / 0 | golyze bug | fixed: positions follow golangci-lint's rule, the adjusted position unless it names another file, and the physical one for unused (fixture `line-directives`) |
| QF1001 in arrow-go | 3 only golyze / 3 | golyze bug, was "not explained" | fixed: arrow-go sets `issues.fix`, under which golangci-lint applies quick fixes and drops what it fixed; `golyze migrate` lists the setting as not converted (fixture `issues-fix`) |
| formatter issues (gofmt, gofumpt) | 43 only golangci-lint / 26 | intended | golyze does not format code; the formatters are listed as not converted. |
| S1023, SA5001 and QF1008 under a line whose other issue a preset excludes (vault) | 0 / 10 only golangci-lint | intended, post-processing | golangci-lint applies exclusions before keeping one issue per line, so these surface once the excluded issue is gone; golyze keeps one per line first and applies the baseline afterwards. |

The first run skipped three repositories, now converted: kubebuilder and
rclone, whose gocritic ruleguard setting uses golangci-lint's
`${config-path}` and `${base-path}` placeholders (fixture
`ruleguard-placeholders`), and opa, whose exclusion rule writes
`linters: revive` as a string (fixture `exclusion-linters-string`). In the
second run opa was skipped again: its forbidigo setting `message` is a key
golangci-lint ignores and golyze rejected. `golyze migrate` now drops keys a
linter does not read and lists them (fixture `unknown-setting-keys`); opa
was not run again, since the hold-out is run once after the fixes.

Without the intended differences, both stages now agree on every issue of
the hold-out: the analyzer stage matches 37,877 issues with 43 formatter
issues left (99.9%), the final stage 5,163 with 36 left (99.3%).

### Native ports

Every linter runs as its upstream analyzer. A linter was a candidate for a
native port by its analysis time, with all linters enabled on speed-short
(dev-cold, `-timing`, elapsed time summed over the 9 repositories), times
how many of the corpus's golangci-lint v2 configurations enable it:

| Linter | Analysis time | Configurations | Decision |
|---|---|---|---|
| revive | 275.9s | 40 | fixed without a port: it re-type-checked each package with `importer.Default()`; it now gets golyze's standard library types (see the improvement log) |
| unqueryvet | 115.0s | 6 | none: rarely enabled |
| dupl | 65.0s | 11 | none: rarely enabled |
| gocritic | 45.2s | 32 | its embedded rules fixed in a copy: they no longer type-check the standard library from source, and reuse their matcher state (improvement log); the native checkers not ported |
| gosec (shared) | 40.2s | 27 | three parts fixed in copies: G101's entropy check, G116, and the taint analyzers' call graph (improvement log); its own SSA not shared |
| wastedassign | 38.0s | 17 | none |
| staticcheck | 31.4s | 73 | the `directives` analyzer and six checks fixed in copies (improvement log); the IR builder and its 55 checks not ported (see below) |
| varnamelen | 26.2s | 2 | none |

### staticcheck

With golangci-lint's default linters, staticcheck is most of what stands
between golyze and guff on dev-cold: with it off, dev-cold is met on 16 of
19 (geomean 0.77, from 8 of 19). Its time on five failing repositories
(`-timing`, elapsed time summed over analyzers, dev-cold):

| Part | Time |
|---|---|
| Checks without the IR (99 of the 154 default checks) | 29.9s, of which S1038 6.7s, QF1008 3.0s, S1008 2.5s, QF1010 2.4s, SA1012 2.3s, QF1012 1.3s |
| The IR builder (buildir) | 15.4s |
| Checks on the IR (55) | 12.5s |

Elapsed time per analyzer is about twice its CPU time, since allocation
stalls are charged to it: golyze turns proportional GC off below 3GiB
(`golyzemain.tuneGC`), so every allocated byte is new memory and `madvise`
on heap growth took 35% of the CPU profile of seven failing repositories.
(Since then the heap asks for huge pages, which took most of that system
time away on Linux; see the improvement log.)
Turning GC back on was slower on speed-short (`GOGC=100`: CPU time 1.33x,
wall time 1.13x; `GOGC=400`: wall time 1.41x), so the lever is allocating
less.

How much each way out can give, from disabling the checks it would
replace (speed group, dev-cold, against a run of the same build with
them on):

| Checks disabled | CPU time | Wall time |
|---|---|---|
| S1038, S1008, SA1012, QF1008, QF1010, QF1012 | 0.886 | 0.955 |
| The 55 checks on the IR, and with them buildir | 0.797 | 0.884 |

The ways out compared, each tried on a prototype:

- **Copy the hot checks with a cheaper test in front**: adopted (see the
  improvement log). It keeps upstream's logic, so upstream's test data
  is the oracle.
- **Build the IR without debug information**: buildir 17 to 20% faster,
  but 8 diagnostics change on the speed group (SA4006 3, SA6003 4,
  SA9008 1), so not adopted.
- **Build the IR lazily**: creating the imported packages is 20% of
  buildir's CPU time and the body build the rest; every check on the IR
  walks every function, so only the first part could be deferred. Done
  without a fork, with the generated files' bodies (see the improvement
  log and below).
- **Cache the IR**: dev-cold starts with an empty cache, so it cannot
  help there; edits already meet their target.
- **Port the 55 checks on the IR**: at most a CPU time factor of 0.80 and
  a wall time factor of 0.88 on dev-cold, for an own IR or dataflow layer
  and checks such as SA4006 and SA5011 rewritten on it. Not attempted in
  the prototype.

#### The checks on the IR

Turning the 55 checks off, which also leaves buildir out, measured again
in the same rotation as each build (speed group, dev-cold, 5 samples):

| Build | IR-off / full, CPU time | IR-off / full, wall time |
|---|---|---|
| `43d10cf`, before | 0.778 | 0.847 |
| Latest | 0.849 | 0.907 |

So about a third of what the IR cost is gone (CPU time 22% to 15%, wall
time 15% to 9%), and the rest is not within noise of the bound. The 55
checks, by what they read (from the census of their uses of the IR):

| What they need | Checks |
|---|---|
| Declarations only: signatures, members, method sets | 3 (ST1006, ST1008, S1025) |
| Values and control flow inside a function | 47: the 24 on callcheck (constant arguments through phi nodes and conversions), the call checks above, SA4006, SA4031 and the other value-flow checks |
| Facts across packages | 5 (S1011, SA4017, SA4018 through purity; SA4023 through nilness; SA5012's own) |

On dependencies none of them runs: buildir is not computed there (the
dependency tier), so the IR of dev-cold is the linted packages' own.

What the latest build spends on the IR, in the CPU profile above (6.1s
of 36.6s), and why it stops there:

- **The bodies of the package's functions** (buildir, 3.7s and 1.2GB):
  every check on the IR walks every function, and the narrow tests that
  would let a function be skipped cover 87% of function bodies by size
  (assignments for SA4006 alone 72%), before the checks with no narrow
  test (SA9003 on every branch, SA4017 on every call to a pure
  function). Two thirds of buildir's CPU time is committing new memory
  (`madvise` and zeroing), so its cost follows the bytes; no allocation
  in the IR package stands out (the largest is the expression-to-value
  map of the debug information, 140MB, which SA4006, SA4031 and others
  read, and which cannot be dropped without changing 8 diagnostics).
- **Facts** (nilness 0.8s, purity 0.2s): computed for every function
  whose signature allows a fact, and exported to importers, so skipping
  any changes what a check in another package sees.
- **The checks themselves** (1.2s over 23 checks, none above 0.4s, much
  of it heap growth charged to whichever check grew the heap).

The ways out that remain, and what an experiment showed:

- **Build only the functions a check needs**: needs a fork of the IR
  package (18,500 lines), and saves at most the 13% of bodies no check
  touches, less once the broad checks count.
- **Trim allocation inside the IR package**: also a fork; no single
  allocation outside the debug information is above 1.2% of the total.
- **An own IR or dataflow layer under all 55 checks, with the facts**:
  the only way to the bound; it rewrites staticcheck's analyses, so
  upstream's test data and the corpus become the only check that the
  output stays the same.

## Type-check differential

`go run ./bench typediff -group speed` runs `golyze internal-typediff` in each
repository with `CGO_ENABLED=1`, whatever the corpus sets, so every cgo
package is type-checked from the files cgo generates. golyze type-checks
every package from source, `*_test.go` and test variants included, with
function bodies, and compares each package's exported API (object
declarations and the method sets of named types) with the compiler's
export data from `go list -export`.

| Packages | API compared | Exported objects | Type errors | API differences |
|---|---|---|---|---|
| 13,906 | 13,858 | 568,608 | 0 | 0 |

The first run showed 412 differences, all from the comparison itself: the
compiler records `interface{}` as `any`, and records methods promoted from
an embedded interface with the embedding type as receiver. Both are
normalized now. The 48 packages not compared have no export data (`unsafe`,
test mains).

## Consultations on design limits

Each advisor may be consulted at most five times; a sixth consultation
would mean the limit is reached.

| # | Date | Advisor | Question | Gist | Adopted |
|---|---|---|---|---|---|
| 1 | 2026-12-20 | Fable | dev-cold misses guff on every repository (geomean 1.69x) because non-standard dependencies are type-checked with bodies and run every facts analyzer; declaration-only dependencies bring prometheus from 7.0s to 1.9s with the default linters' output unchanged, but lose 261 of 597,512 issues with all linters. Change the "dependencies get bodies when facts are needed" decision? | Yes, on the condition that the change may lose issues but never add any: make the dependency tier a per-analyzer declaration (none, declaration facts, body facts); keep exact facts only where the analyzer's precondition is syntactic (`//go:fix inline`, newexpr, printf); document contextcheck and IR-derived facts as differences; reject converging-over-runs and distributed facts. Measure added issues separately, the zero-analyzer floor, and root analysis (test-variant duplication, two IR builders, std type-checked from source). | Partly: per-analyzer dependency tiers, exact facts kept for `//go:fix inline` and newexpr by a syntactic test, contextcheck checks dependencies in full; added issues counted separately (none). |
| 2 | 2026-12-20 | Codex (gpt-6.3-astra) | The same question as 1. | Keep exact facts as the default and offer declaration-only dependencies as an explicit fast mode until the differences are shown acceptable per check; if a narrower cut is wanted, drop only the facts that need staticcheck's IR. Selective bodies for newexpr and inline are sound; printf and noreturn have no exact syntactic test. The 77 lost exhaustive issues likely come from `enumerated` walking unchecked bodies and its error being dropped. The driver's per-phase times are summed elapsed time, not CPU; check with pprof. Stop on this architecture if a run with dependencies preloaded still misses guff. | Partly: the exhaustive diagnosis (bodies are now removed after a declaration-only check) and the syntactic tests. Not adopted: exact facts as the default, because on the corpus the facts dropped changed no diagnostic with the default linters, and a separate mode would split results between agents and CI. |
| 3 | 2026-12-20 | Fable | dev-cold misses guff on six repositories by 6 to 18% (sys, tools, containerd, opentelemetry-go) and on the two cgo repositories; with every core idle during `go list` and the analyzers saturating the cores afterwards, what would cut the rest, and are the measured floors real? | Ranked by expected gain: a speculative pipeline that starts parsing and checking from an own package lister while `go list` runs, validated against it (about 100ms on opentelemetry-go, 150ms on containerd); cgo as a per-package future instead of a barrier; tail work (the manifest's directory walk, serial fact encoding) moved earlier; one pack file per run. The floors are not floors under the first: sys's 38ms of `go list` is overlappable. Doubted the measurements: task time is not on-CPU time, n of 7 to 9 cannot resolve under 10ms. | Partly: cgo files come in the background and only cgo packages wait for them (a simpler form of the per-package future). Not adopted: the own lister and the pack file, recorded as next steps; moving tail work earlier was not tried. |
| 4 | 2026-12-21 | Fable | With dev-cold at a geomean of 1.07 to 1.09 against guff and opentelemetry-go and ebiten above 1.40, what closes the rest without changing diagnostics, and is 1.10 on every repository realistic in Go? | Geomean 1.00 is reachable; 1.10 on opentelemetry-go, ebiten and go-sqlite3 likely is not without faking `import "C"` or an own IR. Ranked: parse roots while `go list` runs, validated by its answer; `unused` on dense IDs instead of interface-keyed maps; cheaper IR construction in the owned copy (slices for per-function maps), checked by byte-equal IR dumps over the corpus; a node-kind index and one type index; measure memory, as span zeroing and the background mark worker show despite GC off. No own IR, no go/types fork, no single traversal for all checks. | Partly: unused converts only the objects it reports; memory limits measured (a higher limit is faster, left for a decision). |
