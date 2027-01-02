# golyze design

Status: Draft

## Overview

golyze is a Go linter for AI coding agents, with which a repository adopts analyzers gradually and then moves them into `go test`. It supports type-aware rules and custom rules, and it aims to answer within 0.3 seconds after an edit. It does package loading, type checking, analysis, and caching in one process. Custom rules written in Go run in the same process: golyze builds itself again with them (see [Go rules](#go-rules)).

Its selling point is a design that assumes an AI agent calls it after every file edit. Speed is a precondition for that. The differentiators are output that shows the agent its next step, rules of the repository that golyze builds by itself, and an easy path into large existing repositories. For a repository's own rules, go/analysis analyzers included, golyze does three things:

- It lets the repository enable them while their existing violations stay in the baseline.
- It reports to an agent only what the agent's change added.
- It proposes removing a rule whose declared premise no longer holds.

See [Repository rules next to go.vet files](#repository-rules-next-to-govet-files-2026-12-22).

golyze is where a repository adopts analyzers step by step ([#625](https://github.com/golyze/golyze/issues/625)). It is built around the [`go.vet` files](#govet-files) with which `go test` is to run a repository's own analyzers, and has two roles there:

- **The way to a `go.vet` file.** An analyzer works from the first day, with its old violations in the baseline, and can move to the file once nothing is left.
- **What the files leave out**, such as accepting a single finding, options, and rules that only advise.

Two things follow from that:

- **Few built-in rules.** The core holds govet, staticcheck, and rules that met [the bar for the core](#what-the-core-holds). A repository adds any other analyzer as a [Go rule](#go-rules), next to the ones it writes.
- **No replacement for golangci-lint.** golyze does not read its configuration, and its list of linters does not decide what golyze has.

The core is written in Go (see [Alternatives considered](#alternatives-considered) for why not Rust). The speed comes from the structure rather than the language. Three points are central:

- Do not make the compiler produce export data for dependency packages.
- Do not rerun analyzers on dependency packages.
- Limit the invalidation of dependents caused by a dependency change to the range where the type-check result actually changes.

## Terminology

| Term                  | Meaning                                                                                                                                                                                                                                  |
| --------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| export data           | A serialized form of the type information for a package's public API. The compiler normally writes it as an `.a` file.                                                                                                                   |
| shallow export data   | Export data that holds only the package's own types. Types from other packages are referenced by name (the format gopls uses).                                                                                                           |
| facts                 | The mechanism by which a go/analysis analyzer passes the analysis result of one package to the packages that depend on it (for example, printf's "this function is a printf wrapper").                                                   |
| early cutoff          | A mechanism that skips re-analyzing dependents when a dependency package changes but its output does not.                                                                                                                                 |
| public API hash       | A hash of all information that affects the type check of dependents. It covers the same scope as export data, and includes unexported struct fields and embedded types (they affect assignability and the result of `unsafe.Sizeof`). It leaves out declaration positions (line numbers), so that inserting a line keeps importers cached. |
| typerefs              | A gopls mechanism. It walks the graph of symbol references between packages to find the range a change reaches.                                                                                                                          |
| hook                  | A check that an editor or an AI agent calls on every file edit.                                                                                                                                                                          |
| lower-bound prototype | A Go program written to obtain the numbers in this document. It does not lint. It measures only loading and type-checking time.                                                                                                          |

## Background

### Why golangci-lint is slow

Most of the time in a cold run (empty cache) goes to compiling dependency packages, not to linting.

- If even one type-aware linter is enabled, loading becomes `go list -deps -export`, which compiles all dependency packages to produce export data (68 of the 122 linters qualify; see `WithLoadForGoAnalysis` in golangci-lint's `pkg/lint/linter/config.go`).
- Analyzers that use facts (printf, staticcheck's facts analyzers, and others) also run on all dependency packages, including the standard library, when the facts cache is empty (see `buildActionFactDeps` in `pkg/goanalysis/runner.go` and `loadImportedPackageWithFacts` in `runner_loadingpackage.go`).
- The result-cache key is a hash of all transitive dependencies. Adding one comment line to a low-level package therefore causes every package that imports it to be re-analyzed.
- The largest share of analysis CPU time is building staticcheck's intermediate representation (`buildir`). It takes 5.3s on a cold run (per-analyzer totals from `golangci-lint run -v`; the total over all analyzers is 14.2s). Enabling govet's nilness or unusedwrite also builds a second intermediate representation, x/tools' `buildssa`.

### Measurements

The measurement environment is as follows.

- Machine: Apple Silicon Mac (12 cores), Go 1.27.4, `CGO_ENABLED=0`
- Target: the golangci-lint repository (183 packages, 1,245 packages including dependencies)
- Linters: golangci-lint defaults (errcheck, govet, ineffassign, staticcheck, unused)

"One-file change in a low-level package" means adding one comment line at the end of `issue.go` in the `pkg/result` package, which is imported by 22 packages. No existing declaration moves position. This is the most favorable change for early cutoff.

| Tool | Cold run | Second and later runs | One-file change in a low-level package |
|---|---|---|---|
| golangci-lint (main `a6dc024`) | 12.1s / 866MB | 0.64s | 0.99s (CPU 3.0s) |
| go vet | 12.4s / 280MB | 0.53s | 0.51s (CPU 0.5s) |
| staticcheck 2026.2.2 | 12.8s / 462MB | 0.46s | 1.00s (CPU 5.3s) |
| revive 1.17.1 | 9.2s / 330MB | 0.80s | 0.87s |
| guff (written in Rust; see below) | 0.58s / 354MB | 0.02s | 0.28s (CPU 0.6s) |

- Both golangci-lint and guff analyze `*_test.go` by default (golangci-lint with `run.tests: true`, guff with `tests: run.tests.unwrap_or(true)` in the CLI).
- The output of guff and of golangci-lint was 145 lines in both cases. However, golangci-lint thins out its output by default (`max-issues-per-linter: 50`, `max-same-issues: 3`), so this does not show that the diagnostics match.
- In a separate cold run, golangci-lint's loading time was 10.0s of a 11.9s total, spent in `go list -export`.
- With the run limited to 2 cores, golangci-lint's cold run takes 29.1s (measured with the default configuration, with cgo enabled).
- go vet uses the output hash of dependency packages as its cache key, so it does not re-analyze dependents when one file changes.

The lower-bound prototype calls `go list -deps -json` without `-export`, parses all packages from source, and type-checks them in parallel with go/types. It excludes `*_test.go` and cgo files (it reads only `GoFiles` and uses `FakeImportC`), and it identifies packages by import path. The results are as follows.

| Step | Time |
|---|---|
| `go list` (Go build cache warm / cold) | 0.11s / 0.37s |
| Whole run (dependencies skip function bodies, no build cache) | 0.56s (0 type errors) |
| Whole run (dependencies also type-checked down to function bodies, build cache warm) | 0.38s |
| Dependencies type-checked down to function bodies, plus SSA built for all packages | about 0.8s total (peak memory 2.0 to 2.3GB) |

### Benchmark corpus baseline (2026-12-19)

The first goals were set from these numbers. golyze is no longer measured against either tool (see [Goals](#goals)).

golangci-lint and guff on the 19 repositories of the `speed` group of the [benchmark corpus](../bench/README.md): 9 to 2,831 packages including dependencies and tests, Go 1.27.5, the fixed rule set (golangci-lint's five default linters, tests included), on the same 12-core Apple Silicon machine. Per-repository medians are in [bench/baseline](../bench/baseline/2026-12-19-darwin-arm64.md). Noise between samples stayed under 5%.

| Scenario | golangci-lint | guff | guff's speedup, geometric mean (range) |
|---|---|---|---|
| Cold, empty Go build cache and tool cache (CI) | 2.5 to 76s | 0.10 to 2.4s (8.8s with cgo) | 14x (1.2 to 33x); 23x on 2 cores |
| Cold, warm Go build cache (developer machine) | 0.60 to 8.5s | 0.10 to 2.3s | 4.5x (2.5 to 8x); 7x on 2 cores |
| No-change rerun | 0.18 to 1.6s | 0.01 to 0.08s | 24x (12 to 32x) |
| One-file change, declarations shifted | 0.26 to 8.9s | 0.03 to 1.5s | 4.9x (2 to 127x) |

- The Go build cache decides golangci-lint's cold time (prometheus: 52s empty, 7.5s warm) and barely moves guff's, so the two cold conditions give very different speedups.
- cgo is slow for both tools when the Go build cache is empty: go-sqlite3 takes 8.8s and fyne 8.9s with guff. Without cgo, guff's slowest CI cold run is tailscale at 2.4s.
- After a one-file change guff still takes over 1 second on the two largest repositories (prometheus 1.05s, tailscale 1.48s), above the 0.3-second target.
- With the same rules, 9 of the 19 repositories get a different number of issues from guff and golangci-lint (golang/text: 476 against 620). A speed comparison means little until the diagnostics match.

### Prior art

- **Oxlint**: A linter for TypeScript written in Rust. Rules run in a single AST traversal and share precomputed semantic information. It started with a design that hands type-aware rules to tsgolint, which is written in Go and uses typescript-go.
- **guff**: A reimplementation of golangci-lint's linters in Rust. Its license is GPL-3.0-only.
  - By default it lists packages with its own Rust implementation instead of `go list`, and caches the result on disk (`GUFF_NATIVE_LIST`).
  - It has its own type checker (about 36,000 lines) and its own SSA. By default it type-checks dependencies and the standard library from source (a path that uses export data also remains).
  - Custom rules are Rust crates only. Go plugins are not supported.
- **gopls**: It type-checks dependency packages while skipping function bodies, and caches the result as shallow export data. The cache key includes all the dependency information reachable through typerefs, plus the hash of the dependencies' facts.

### Repository rules next to go.vet files (2026-12-22)

The go.vet files of golang/go#82464 (`GOEXPERIMENT=vetfiles` in Go 1.28) let a repository enable its own go/analysis analyzers in `go test`. They have no baseline: every finding fails the build. Two rounds of experiments measured what that means for agents. They ran on corpus repositories with prototypes kept outside this repository.

- **A go.vet file without a baseline taught agents to turn vet off.**
  - Setup: 11 tasks taken from kubo, spire and temporal, each given a rule the repository states in prose. Claude Sonnet ran each task four ways.
  - **Prose only:** 3 of 11 runs added violations.
  - **A gate at the end of the turn that reported only findings in changed files beyond a baseline:** 0 of 11. All three times the gate fired, the agent fixed the code.
  - **The rule enabled in go.vet:** 2 of 11. Of the 7 runs that saw go.vet's output, 5 switched to `go test -vet=off`. The output mixed the agent's own findings with the package's old ones, and the agents took them for existing lint. One agent copied the old pattern "to match the surrounding code".
  - Limits: every violation came from one rule (temporal's `errors.AsType`) and one model, on tasks chosen to touch the rule. Both differences have 95% intervals that touch 0.
- **Rules written from one past bug rarely caught anything later.**
  - Agents turned 12 fixed bugs from corpus repositories into analyzers, at a median of 56 seconds and $0.11 each. All 12 built, and 8 flagged the commit that had introduced the bug.
  - Run over each repository's later history, 11 of the 12 caught nothing real. Of the 24 new findings, 2 were real, both from one rule (`time.After` inside a loop).
- **Rules from written conventions kept gaining violations, and every one started with old violations.** Four conventions from AGENTS.md and similar files were checked after they were written down. All four gained new violations, at 1.8 to 64 commits a year, and had 1 to 124 violations at HEAD. Only temporal's sample is large.
- **Agent commits did not introduce more violations than others.** The risk ratio was 0.57 (95% interval 0.30 to 1.07). Agent trailers on squashed commits show only that an agent was used somewhere in the pull request.
- **A rule can become wrong when its premise changes.** A rule that flags closures capturing loop variables is a false positive once a module's go directive reaches 1.22. In cli, etcd and argo-cd:
  - before the bump, 0 of 161 commits introduced such a capture;
  - after it, 25 of 424 did, and they were reviewed and merged.
- **Not measured:**
  - cleaning up old violations once and then using go.vet;
  - whether the conventions that recur are worth enforcing;
  - whether maintainers accept rules an agent wrote.

### Rules at `shadow` over past commits (2026-12-23)

The question of this experiment was whether `golyze run` over the last commits of a repository, with a rule at `shadow`, is enough to decide on the rule ([#93](https://github.com/golyze/golyze/issues/93)).

- **Setup:**
  - 424 commits that touch Go files, on the main branches of caddy (102, December 2025 to April 2026), cli (88, the same months) and lazygit (234, May to December 2026). Half of the commits took less than 0.5 to 1.1 seconds, depending on the repository.
  - 23 built-in rules, and 7 pattern rules written for this: five from conventions in the repositories' `AGENTS.md` and testing guide, two from one fixed bug each.
  - Findings were followed from commit to commit much as `--new` matches them ([#59](https://github.com/golyze/golyze/issues/59)). An agent (Claude Opus) read up to 12 added findings of each rule and judged whether acting on them would improve the code by that repository's own standards. For the two rules of cli and the two from a fixed bug, discussed below, all findings were read or checked with a script.
- **Counting shows how often a rule fires, not whether it is right.**
  - Two rules for cli's tests looked the same: 55 and 53 findings added in 88 commits, and none of them gone at the end.
  - All 53 of the one (check errors with `require`, not `assert`) broke the convention. 42 of the 55 of the other (verify the registry of HTTP stubs) were wrong, because its pattern did not look at the lines below, which verify it.
- **In merged code, almost nothing is fixed.**
  - Of 1,467 findings added, 1,434 (98%) were still there at the last commit. 12 were fixed, all by commits that applied one rule to the whole repository.
  - What an author or an agent fixes before merging never shows in the history.
- **A finding that is gone was mostly not fixed.**
  - 216 findings disappeared, old ones included. For 100 their declaration or file was gone, for 98 their line had changed, for 5 it was deleted, 5 were suppressed, and 8 were gone although their line had not changed.
  - Of the 98 changed lines, 60 did what the rule asks.
- **Few rules can meet the 10% bar as first written.**
  - Of the 26 rules whose added findings were read, 3 had no wrong one: errors checked with `require` (all 53), `deadlock.Mutex` instead of `sync.Mutex` (all 10), and `for i := range n` (7 of 9 read). Each asks for a spelling that can be replaced mechanically. Only for the first are the findings enough to say that it meets the bar.
  - A rule from one fixed bug (lazygit: a goroutine must run `utils.Safe`) was right in 17 of 34 findings. Without test files, and with a wrapper that one package has of its own allowed, it was right in 17 of 17.
  - The other rule from a fixed bug (caddy: compare host names without their case) was clearly right in 2 of 22. One was the bug itself. The other was the same bug in a second function, which was fixed two days later. Both were in the code from the start.
- **New findings are too few to judge a rule by.** With 30 findings read and none wrong, the share of wrong ones is below 10% with 95% confidence. Of 64 pairs of a rule and a repository, 9 gained 30 findings in these commits, while 30 had that many before the first one.
- **One comparison does almost as well as following every commit.** Comparing only the first commit with the last gave 1,353 of the 1,434 findings that were added and still there.
- **A finding at `shadow` could hide an `error`.** golyze kept one finding per line and did not look at the levels then. Turning on a second rule at `shadow`, or at `warning`, made a run with an `error` exit 0. With the rules above, 1,506 of 12,165 findings were hidden by another one on their line. [#160](https://github.com/golyze/golyze/issues/160) let the highest level win and took `shadow` findings out of the limit, and since [#1031](https://github.com/golyze/golyze/issues/1031) there is [no limit](#output).
- **Limits:** One agent wrote the rules and judged the findings. Neither a person nor the maintainers checked its judgments, and the raw data was not kept. The commits are merged ones, so they do not show how an agent reacts to a finding. The runs on caddy and cli stopped after a quarter and a third of the planned commits, when the disk was full.

## Goals

What a user waits for is the run after an edit, so the time targets are for that, in seconds and not relative to another tool. They apply to the rules that go vet and staticcheck run without a configuration, `*_test.go` included, and are measured on the `speed` group of the [benchmark corpus](../bench/README.md), on every repository.

| Condition | Target |
|---|---|
| No-change rerun | within 0.1 seconds |
| After a one-file change in a low-level package | within 0.3 seconds |

- Cold runs have no target of their own. [Bench](../bench/README.md#ci) measures them on every pull request, against golyze from before it, and fails when they get slower.
- Until 2026-12-26 there were two targets for cold runs: at least 10 times faster than golangci-lint with an empty Go build cache, and no slower than guff with a warm one. Both were met when they were dropped. They tied golyze to tools that it does not mean to replace, and neither says how long a user waits. [The performance log](performance-log.md#goals) has the figures.
- golyze, with the default rules of go vet and staticcheck, is timed next to each of the two with its own, for [the published numbers](benchmarks.md). That is no target and holds up no pull request. The page shows a release, and a person measures it again when [a weekly check](../bench/README.md#update-the-benchmarks-page) opens an issue. Writing the page from every nightly run was tried on four nights of December 2026: about 100 of golyze's 133 times on it changed each night, while the same builds on one machine differed by 1 to 2% in the median.
- The findings have a target too: golyze reports what go vet and staticcheck report, with the same versions of the rules. A [nightly comparison](../bench/README.md#comparison-with-go-vet-and-staticcheck) reports every difference without a recorded reason.
- On GitHub's hosted `ubuntu-24.04` runners with 4 CPUs, the p95 of 20 samples was within the bounds on every repository and every CPU model seen. In [a later run](https://github.com/golyze/golyze/actions/runs/51945023384), with 10 samples on an AMD EPYC 7763, that of tailscale was above the bound for an edit: 0.34 seconds after a comment and 0.36 after an inserted line. With 100 samples and [the upper 95% confidence limit of the p95](performance-log.md#no-change-and-one-file-edits-by-the-upper-limit-of-the-p95-latest), a run without a change is within its bound on all 19 repositories, and an edit on all but sentry-go, whose limit is 0.33 to 0.38 seconds on an AMD EPYC 7763.
- The edit scenarios save files as Claude Code does, by renaming a temporary file over the original. An in-place write missed that such a save made golyze run `go list` again.

The time targets are for built-in rules. For up to 100 rules of a repository that use no facts, and for the published analyzers of [the benchmark](../bench/README.md#published-analyzers), of which some use facts, on 4 CPUs, they are:

| Condition | Target |
|---|---|
| No-change rerun | within 0.1 seconds |
| After editing a function body or an exported API | within 0.3 seconds |
| After editing `go.mod` | within 0.3 seconds, or twice the time without the rules |
| Cold run on a developer machine | at most 1.5 times the time without the rules |

- A no-change rerun can pass 0.1 seconds, by up to 20ms, on large repositories where the rules find many thousands of issues, which golyze prints again on every run.
- With 100 such rules split between two rule modules, whose configurations apply to different directories of lazygit, a run costs one more process: about 0.05 to 0.08 seconds more after an edit than with all of them in one module, 1.25 times as long cold, and the same after no change. On a developer machine in use, an edit took 0.26 to 0.35 seconds, so the target above is not always met (see [the performance log](performance-log.md#2026-12-23-the-go-rules-of-several-configurations-run-together)).
- Editing a rule has no target. golyze then builds itself again and checks every package.
- With the published analyzers, the edit targets are met on the nine repositories that pull requests measure, on macOS with 4 CPUs (at most 0.16 seconds). On the Linux runners they are missed on some repositories of the whole `speed` group, mostly after an API edit, and by far on tailscale. [The benchmarks](benchmarks.md#after-an-edit) list them with their times, and the performance log has the reason for [tailscale](performance-log.md#2026-12-26-the-first-edit-after-a-full-run-checks-no-importer-again), and for [wireguard-go and cobra](performance-log.md#2026-12-26-an-edit-stays-fast-with-published-analyzers).
- With the published analyzers, a cold run misses its target on all 19 repositories of the `speed` group that were measured on the Linux runners on 2026-12-26: it took 2.2 (opentelemetry-go) to 7.5 times (prometheus, 3.3 to 24.9 seconds) as long as without them, 4.1 in the median. Peak memory went up to 7.9 GB, on tailscale. [Bench](../bench/README.md#published-analyzers) measures this every night, and kubernetes with it, where `golyze:recommended` took 19.4 seconds, and 110 seconds and 12.9 GB with the analyzers.
- The figures for `go.mod` edits on the Linux runners are still to be measured.

The one-file change target applies both to the measured change (adding a comment at the end of the file) and to a change that inserts a line in the middle and shifts the positions of later declarations.

- Respond fast enough for an editor or a hook to call it on every edit.
- Support custom rules written in Go (using go/ast and go/types as they are).
- Run existing go/analysis analyzers.
- Keep the built-in rules few and precise (see [What the core holds](#what-the-core-holds)).

### Features for AI agents

They are listed in priority order. Features that close loopholes and features that keep measuring rule precision are almost absent from existing Go tools, so they are the center of differentiation.

#### Close loopholes

When an agent gets stuck, it silences lint with suppression comments or slips past checks. The NCDC case and research such as ImpossibleBench show this. Most changes that weaken a check are legitimate all the same, so golyze shows them and does not ask for an approval (see [The record of existing violations](#the-record-of-existing-violations-2026-12-26)).

- Fail for a suppression without a reason, and for a new violation, which cannot be recorded as an old one.
- List in `golyze run --new` what else makes golyze check less: a new suppression comment, a weaker configuration, a change to what a repository rule detects, and a record that grew. A person judges these in the pull request.
  - The list compares the files in git with those of the working tree, not with a record. So it needs no `.golyze/`, and neither removing that nor lowering a rule of golyze hides an entry. An entry of `extends` that is gone gives one line with numbers, since 50 lines for a preset would hide the others.
  - Which files a glob matches is not looked at, so rewriting a glob can be listed although no file changes.
  - A new `.golyze.yaml` below another one is listed, since its files leave the configuration above it, unless it extends that one and golyze can tell that it is no weaker ([#1148](https://github.com/golyze/golyze/issues/1148)). While it was listed whatever it held, an agent that set the rules of moved code again, as its line asked for, got another line. Whether other options or another build check less, golyze cannot tell, so any difference in them is listed. When moved code had other options than the file above gives, every new file is therefore listed, and the skill has the agent keep the options of the code and tell the user. The new file is compared with the one above as it is after the change, which has lines of its own for what the change did to it, and for moved code also with the one that it had.
- Optionally, run the final check in CI with a configuration the agent cannot rewrite (`--config`; see [Explicit configuration](#explicit-configuration)).

#### Keep measuring rule precision

- Require new rules to meet a bar of less than 10% substantive false positives (the same bar as Google's Tricorder). False positives waste the agent's iterations.
- Provide a path for an agent to report "this diagnostic is not useful" with the rule, a code snippet, and a reason (the equivalent of Tricorder's "Not useful" button).
- Record, per rule, the rate of fixes, the rate of suppressions, and the number of iterations until resolution, and detect rules that are not effective.
- Automatically weaken style rules that keep being ignored. Do not weaken rules about correctness or security (Greptile's approach).
  - "Automatically" means that a command prepares the change; a person merges it.
  - "Ignored" means judged not useful. Findings that merely stay in the code do not count, because in merged code nearly all of them do.
- [Measuring a rule](#measuring-a-rule) has the behavior.
- Let a rule declare the premise it depends on, such as a Go version below 1.22 or a required module.
  - Where the premise no longer holds, stop reporting the rule and propose removing it.
  - [Custom rules](custom-rules.md#premises) has the behavior.
  - Only the `go.mod` of the module decides: its `go` line and its `require` lines. Asking the go command for the version that the build selects, through `replace` and the workspace, would cost a run a `go list`.
  - The findings of such a rule are dropped after it ran, so that the facts it exports to importers in other modules stay.
  - A prototype that reads each module's `go.mod` proposed removal exactly in the modules past the premise. It was checked on cli, etcd and argo-cd before and after their go 1.22 bump.

#### Output that shows the next step

- The message of a rule says what is wrong and what to use instead. The reason and the exceptions are in its `Doc`, which `golyze explain` prints. Every rule has this form, whether built in, imported or of the repository.
  - Coding agents fixed findings in six small tasks with the advice in different places, 28 runs each: all runs passed with it in the message and with it in a field of its own, 15 without it, and 15 with it only in `golyze explain`, which no agent ran unless the output named it.
  - Rejected: a field of its own for the advice (`hint`), which golyze had until December 2026. It helped no more than the message, a Go rule needed a package of golyze for it, and other drivers did not print it. Known limit: nothing makes the author of a rule write the advice.
- Give each fix a safety level (the same distinction as rustc's `MachineApplicable` / `MaybeIncorrect` / `HasPlaceholders`), and let agents apply only the safe fixes automatically.
- Also report what was fixed automatically. If the agent cannot see a violation that an autofix removed, problems arise when it writes an import and its use in separate edits: the lint between the two edits can remove the import.
- Print only the failures, briefly, to agents and people alike. Say at the end how many there are. Make detailed explanations available later through `golyze explain <rule>`.
- Report syntax errors and type errors first, and state explicitly when analysis was skipped.
- Show the agent only the violations its change added.
  - Existing violations stay in the baseline and out of the agent's view.
  - When a newly enabled rule reported every old violation alongside the agent's own, agents treated the output as noise and turned the check off (see [Repository rules next to go.vet files](#repository-rules-next-to-govet-files-2026-12-22)).

#### Fit into the agent's work loop

- Ship usage instructions for agents inside the binary as skills (`golyze skill get`; see [Instructions for agents](#instructions-for-agents)).
- Write a first `.golyze.yaml` with one command (`golyze init`), and leave the skill stub to `gh skill`.
- An agent is told to run `golyze run --new`. golyze has no hook command, and no process that stays between runs (see [Not planned for now](#not-planned-for-now)). Only an editor starts one, the [language server](#editors).

#### Let the agent also do the work of adding rules

- A Go rule written in `.golyze/rules/` and listed in `.golyze.yaml` takes effect with the next run, which builds it. The intended workflow is that the agent writes new rules itself.
- `golyze rule new` writes a rule with a test that has code snippets, so an agent can change the rule and try it with `go test` in a loop. `golyze rule sample` shows what the rule finds in the repository.
- Start a new rule in shadow mode (record only) or as a warning, measure its precision (see [Measuring a rule](#measuring-a-rule)), and then make it an error. A team can require a reason for suppressions.
- A rule changes freely while it is `shadow`. `golyze run --new` lists a change to what a `warning` or `error` rule detects.
- Through a skill for writing rules (`golyze skill get golyze-rule`; see [Instructions for agents](#instructions-for-agents)), propose rule candidates from the conventions written in AGENTS.md, and conversely propose removing from the document the conventions that were moved into rules. In the research done, no tool that actually ships this was found.
- Do not turn every fixed bug into a rule by default.
  - Agents write such rules cheaply, but rules written from a single bug rarely caught anything later.
  - Offer this for bug classes that recur, such as a timer allocated on every iteration of a loop.

### Adoption features (required)

These are features that golangci-lint's configuration does not have (checked against the configuration schema in the same repository).

| Feature | Description | Example in ESLint / Oxlint |
|---|---|---|
| Per-file overrides | Change the rule set and settings per glob | `files` in flat config |
| Shared configuration | Share analyzers as a Go module, and levels as a file that `extends` names by path | `extends` |
| Baseline of existing violations | Record the number of violations per declaration and rule, and fail only when the number grows. One command makes the record match the code and refuses violations in new code. A rule with none left has no file. | ESLint's bulk suppressions (when the count is exceeded, all violations of that rule in that file are shown) |

### API for writing rules

Making the API polished is part of the goal. [Custom rules](#custom-rules) records what is decided. Candidates for the rest:

- A selector syntax like esquery, combined with type conditions.
- An AST explorer that also shows node types, where a rule can be tried on the spot.
- Examples in the same file as the rule, as in ESLint's RuleTester.
- Fixes divided into safe fixes and suggestions.

## Non-goals

- Supporting multiple GOOS / build-tag combinations at the prototype stage.
- Working without a Go toolchain.

## Design

```text
Package resolution (own lister; go list -deps -test -json for what it does not cover)
  ↓
[core] tasks that run in parallel, each once what it needs is done
  Parse
  Type check
    Dependency packages: skip function bodies (unless an enabled rule's facts need them)
    The package itself: down to function bodies
  Run each analyzer on each package;
  with custom rules written in Go, in a copy of golyze built with them
  ↓
  Cache (early cutoff)
```

### Package resolution

golyze lists packages in process, and runs `go list -deps -test -json` (without `-export`) only for inputs that it does not reproduce exactly. `go list` was 54 to 260% of the CPU that golyze spent beyond guff on the six repositories where golyze was slower, on 2 CPUs. The own lister gives the same records as `go list`: the same packages, IDs, files, imports, import maps, modules and errors. It covers:

- the module graph of one main module with a pruned graph (go 1.17 or later), of a workspace, or of the `vendor/modules.txt` of either, with `replace`;
- the `./...` walk, with nested modules, `testdata`, `_` and `.` directories, vendor and `ignore` directives;
- file selection through go/build's `Context`, embed patterns, cgo's implicit imports, and the test variants and recompiled copies of `-test`.

Everything else goes to `go list`, and the log has the reason: go lines before 1.17, a module that provides a package and has a newer `go` line than `go.mod`, from Go 1.21 on, `exclude` in a workspace module, a main package with a `default.pgo`, import paths that go rejects, and any package that go would report with an error. Matching errors byte for byte would mean reproducing the go command's diagnostics. `GOLYZE_LISTER=go` lists with `go list` alone.

- `bench listdiff` compares the two listings field by field, and `internal/load/testdata/listown` holds fixtures from cmd/go's script tests. A difference is a bug in the lister, or a case to add to the fallback.
- One difference is deliberate: `go list` leaves `testdata`, `_` and `.` directories out of a wildcard even when it starts in one. golyze takes `./testdata/...` for the packages below, as `golyze run testdata/x` lints one of them ([#344](https://github.com/golyze/golyze/issues/344)).
- A file that the lister reads whole goes to the parser and the hasher. Its stat is taken before the read, so a hash never pairs new contents with an old stamp.
- A process reads each package of the standard library once per build context. Packages of modules are not kept that way, since they can change between two runs of one process.
- After an edit that needs a new listing, the lister takes the dependencies outside the edited directories from the listing before (`load.Known`), only when nothing but Go files changed and the go command has the same settings. Imports, test copies and errors are worked out anew.
- `-test` generates test variants (such as `p [q.test]`), so packages are identified by the `go list` ID, not by import path.
- The type check gets each module's Go language version (the `go` line in `go.mod`).

#### cgo

With `CGO_ENABLED=1` (the default), every non-standard cgo package, dependencies included, is type-checked from the Go files that cgo generates. Faking `import "C"` in a dependency gave C constants no value, and fyne's dependencies then failed to type-check.

- For a package of the standard library, `import "C"` is faked as a dependency, and real when the package is a target or under `cmd/` ([#392](https://github.com/golyze/golyze/issues/392)). The API of such a dependency exposes no C types, so a module that imports `net` needs no C compiler, and golyze can ship the types and facts. The bodies of a target are linted, and with the fake 39 runs of rules crashed on `golyze run cmd`.
- `go list -compiled` produces the files, but compiles and links the C code when the Go build cache lacks it (8.4s for go-sqlite3, where the cgo tool alone takes 0.32s). golyze races the two and keeps the winner's files in its cache by the hash of the cgo inputs. Only the cgo packages wait for them.
  - `go list -compiled` starts early, on the packages that a scan for `import "C"` finds, and stops at the first command that it prints with `-x`, since it then compiles. The first listing stays the source of truth for which packages use cgo.
  - The cgo tool gets an extra header that declares the variable of cgo's not-type probe. Undeclared, it made gcc look for a spelling suggestion once per C name: 81 of the 86 seconds of go-gl/gl's cgo step.
- The cgo tool passes any flag on to the C compiler, while the go command refuses those that could make it load code. So golyze runs the tool only on packages whose flags, pkg-config names and pkg-config output are on the go command's list of allowed ones, and leaves the others to `go list -compiled`.
- When the C compiler or the cgo tool fails on a package, golyze reports why as a type error there (see [Exit codes](#exit-codes)), and lints the others.
  - The reason comes from the go command, since golyze's own way to run the tool can be why it fails. For a package with several cgo files golyze asks again with `GOMAXPROCS=1`, as the file that `go build` names otherwise changes from run to run.
  - When only the go command fails, the files of the cgo tool are used: compiling and linking the C code is not needed to check Go files. Without this rule, the result depended on which of the two was first.
  - The package is still type-checked with a faked `import "C"` for its importers, without the errors of go/types. An importer that uses a C constant or type of it is not analyzed, and a constant from `unsafe.Sizeof` of such a type has no value instead of a wrong one ([#367](https://github.com/golyze/golyze/issues/367)).
- A finding in a generated file is placed in the file that cgo read.
  - Relative names in the author's `//line` directives count from the directory of the package, not from the cache ([#524](https://github.com/golyze/golyze/issues/524)). The file that cgo's first directive names is replaced by the one in the package, since with `-trimpath` the go command shares cgo's output between checkouts ([#624](https://github.com/golyze/golyze/issues/624)).
  - Known limit: below a directive of the author without a column, line numbers can be too low after a call that cgo put on fewer lines, as in the messages of the Go compiler.
  - A finding in the file of cgo's own declarations is dropped ([#653](https://github.com/golyze/golyze/issues/653)). A type error there is reported when the package has no other one, since the package is not analyzed ([#766](https://github.com/golyze/golyze/issues/766)): where the message says that a type parameter is declared, or at the first `import "C"`.
- A run leaves no file of go or the C compiler in the temporary directory ([#905](https://github.com/golyze/golyze/issues/905)). Each command that golyze may have to kill runs in a process group of its own, with a directory of its own as `TMPDIR` and `GOTMPDIR`. On SIGINT, SIGTERM or SIGHUP golyze kills the groups, removes the directories and raises the signal again. The build of Go rules has such a directory too, but stays in the group of golyze, since it can download modules and git may ask for credentials on the terminal: golyze interrupts go and waits for it. All that `internal/tempdir` makes is removed in this way ([#989](https://github.com/golyze/golyze/issues/989), [#1249](https://github.com/golyze/golyze/issues/1249)), and the rule `local/tempdir` reports a temporary file that is made without it.

### Type checking

Dependency packages are type-checked from source, and so is the standard library unless the binary carries its types for the build. They skip function bodies unless an enabled rule's facts need them (see [Facts and dependency packages](#facts-and-dependency-packages)). The type information of dependencies is cached in a form that holds only the public API.

A dependency checked without function bodies is checked against only the imports that its checked source names. A package that only other imports reach is neither parsed nor checked, which leaves out 238 of 944 dependencies on golangci-lint's own repository. The cache entry of a package records the imports it was checked against, so a later run follows them without parsing.

### Rule execution model

A rule is a go/analysis analyzer. The driver (`internal/driver`) makes a task of each analyzer on each package. It runs after the analyzers that it requires and, when it uses facts, after the same analyzer on the imported packages. Expensive analyzers without facts, such as those that build IR, therefore run in parallel across the graph, and only facts wait for the dependency chain. All packages come from one type-checking universe, so an object is the same pointer in the package that declares it and in its importers.

### Facts and dependency packages

Each analyzer with facts declares what it needs from a dependency outside the standard library, whose facts ship with the binary:

- **Declarations:** facts that come from declarations (deprecation, enum members, sum types, exhaustruct's directives) are computed on a dependency checked without function bodies. A function whose facts come from its body but which a syntactic test can find before type checking (`//go:fix inline`, newexpr's `func f(x T) *T { return &x }`) gets its package checked in full. A dependency whose source holds none of these analyzers' starting texts (`Deprecated:`, `//go:fix inline`, `return &`, `exhaustruct:`) cannot give them a fact, so it is checked for its API alone and they do not run on it; an analyzer with no such text keeps every dependency at declarations.
  - exhaustive's two analyzers list all facts below a package, but only for their result. On a dependency nothing reads that, so they get the facts of the package alone there. `TestListsForResult` checks that their facts stay the same.
- **Every body:** an analyzer that golyze does not know, such as a Go rule with facts, checks every dependency in full when it is enabled, so its facts stay exact. When such a rule fails on one, the run ends with exit code 2 ([#1364](https://github.com/golyze/golyze/issues/1364)): the packages that import it would lack the facts, so findings would be missing without a word. Only a rule that is on in a package that imports the dependency counts, since a rule with facts runs on all dependencies of a run. A failure on a package with cgo that cgo did not run on is dropped, because its expressions with `C` have no type, which analyzers do not expect. So is one on a single function that an analyzer asks about, below.
- **Bodies that can give a fact:** facts derived from the bodies of arbitrary functions: printf wrappers, functions that never return, purity, nilness and functions that need an even number of arguments. In the main module they are computed for dependencies too, so that `golyze run ./pkg` finds what `golyze run` finds. A package that is also linted, with its tests or as a copy built for another test, is not analyzed again: its facts are reused. Otherwise its declarations and bodies are checked apart, and only the bodies that can give a fact are kept.
- **Bodies that are asked about:** in other modules, the same facts are computed for the functions that an analyzer asks about, and for no other. golyze parses and type-checks the body of that function alone, against the types that importers of its package see, and runs the analyzer on it. When the analyzer asks about a function that this one calls, it does the same there. That function can be in the main module, in a package that the run skipped because only bodies of other modules refer to it. If an earlier run knows the facts of that package, they count, so that functions which need a fact of each other have the same ones with the cache and without. A test of the syntax first leaves out most functions, about which the analyzer can have no fact. Computing the facts of all functions made a cold run 1.5 to 1.9 times as long on 22 modules (prometheus: 4.2 times). Asking adds 1 to 4% to the CPU time of a cold run, because linted code asks about few functions. Until 2026-12-30 these facts were not computed at all, so golyze missed a wrong format in a call of `logrus.Infof`, and reported code as reachable after a function of another module that never returns. The answers go into the cache, for each package that was asked about and by its sources and those of all that it imports, so that a run after an edit of the linted code computes only new ones.
  - Functions that need a fact of each other get none. Which of them is asked first would decide it otherwise. The analysis of a whole package gives some of them a fact, by the order of the source.
  - A method of an interface, a variable or a field is a printf wrapper by what the package assigns to it. When one that can be is asked about, printf's facts are computed for the whole package.
  - The dependency's bodies are no part of its facts digest. The entry of the package that asked depends on them instead: see [Cache](#cache).
  - `TestFactsOnDemand` in `internal/driver` compares these facts with those of the whole package.
- **Entries for the functions that are called:** contextcheck has one fact for a package, a map with an entry for each function whose body leads to a call without the caller's context. It looks up only functions that the analyzed package calls. So golyze fills the map with the entries of the functions that the package refers to, and runs contextcheck on their bodies and on those of the functions of the same package that these call. The functions that these call in other packages are asked about in the same way.
  - It gets go/ssa's form of these functions alone. Functions that call each other are analyzed together and apart from all others, since the first of them in the source can decide what the others get.
  - contextcheck makes no fact for a package that does not import `context` itself. golyze asks nothing about such a dependency.
  - In the main module, the entries come from the package as it is linted with its tests, unless the tests import a package that can add an entry. go/ssa knows only the packages that a package imports itself, so the test's imports can make contextcheck see further than it does without them. The bodies are then analyzed apart.
  - Until 2026-12-30, contextcheck checked every dependency that imports `context` in full. Now a cold run with the published analyzers takes about half the time on prometheus and tailscale.
  - `TestFactsByCall` in `internal/driver` compares the entries with those of whole packages.

Reconsider the facts from bodies in the main module if someone reports the wait of a cold run as a problem, or if a fact is lost compared with checking every body. `TestTrimmedFacts` in `internal/driver` compares the two.

The findings of a rule do not depend on which other rules are enabled. When an analyzer needs every body, a dependency is checked in full, but only the analyzers of the first two kinds run on all of it, with what they require, and in the main module those that need bodies. An analyzer that needs every body can itself require one of the others: go/ssa's builder, which many Go rules use, asks which functions never return. It then gets a copy of that analyzer, and of everything between the two. The copy runs on every package and keeps its facts under a name of its own, so its user has the facts of every function, and all other rules still see those of the functions they ask about. contextcheck needs no copy. On a linted package where the copy read the same facts as the original, the two share the SSA form.

For the standard library, every built-in analyzer has the facts that ship with the binary, whatever else is enabled. Only the others are computed there, from source, and the cache entry of such a package holds only their facts: the analyzers golyze does not know, and the published ones that it knows by their fact type but does not build in, such as exhaustive and contextcheck. When all of them take their facts from declarations, a package there is checked without function bodies, as a dependency outside the standard library is. A build without shipped facts computes those of every analyzer. The shipped facts are for packages that are only imported: with them, golyze is done with a package without looking at its source. A package of the standard library that is a target is linted from its source like any other ([#621](https://github.com/golyze/golyze/issues/621)).

When a rule needs the facts of dependency packages, compute them once and cache them. Facts depend on the package's type-check result, and the type-check result depends on the types of its dependencies. Even for the same `module@version`, MVS (minimal version selection) can change the versions of dependency packages from build to build, so the version alone cannot be the key. The key includes:

- The key of the package's type-check result (the same as in "Cache" below: the source hash, the public API hashes of all dependencies, and the build conditions).
- The hash of the facts of direct dependency packages.
- The rule version.

The module version is used only as a shortcut to avoid computing source hashes. For packages in the main module, `replace` targets without a version, and `vendor/`, use the source hash.

### Cache

- The key of a type-check result has the source hash of the package, the public API hashes of all dependencies that it reaches, and the build conditions (GOOS, GOARCH, build tags, `CGO_ENABLED`, and the Go toolchain version). The hashes of direct dependencies alone would miss a change to the types of a transitive one.
- The key of an analysis result adds the hash of the facts of direct dependencies and of the rule contents (for a Go rule, its source).
- A no-change rerun returns the previous result without calling `go list`, after checking that these inputs are unchanged:
  - the modification time and size of every listed source file, `replace` and `go.work` targets and `vendor/` included, and the content hash of recently modified ones, for an edit within one timestamp tick;
  - the other inputs of the package listing (see [Inputs of the listing](#inputs-of-the-listing));
  - the environment variables that go reads, the `go env -w` settings file, and the GOPATH under the home directory when none is set;
  - what `pkg-config --cflags` answers for the packages that ask it;
  - golyze's configuration and rule files, and the files that a linter reads by itself.
- A run keeps no result for that when one of these inputs changed while it ran, since the stored stamp would go with a result of the text before.
- A run that fixes compares the files with those that the findings are about, and lints again when they differ. Each edit carries the ID of the text that it is for (`report.Edit.Of`), and `fix.Make` refuses an edit for another text before anything is written. When a golyze with other Go rules still has findings for the old text, the run ends with exit code 2 and names `--no-cache`.

#### What the prototype does

**Entries and keys**

- One entry per package, found by the package's own inputs: source hash, configuration, golyze build, Go environment and build tags. It records the public API hash and facts digest of each dependency, and is used only while they hold. Packages are decided in dependency order.
- An entry that one for other dependencies replaces moves to a key that has those dependencies, and moves back when they are the same again. Without it, each switch between two branches computed again whatever depends on the packages that differ, on prometheus for longer than without a cache. It holds under the same conditions as any other entry.
- Checkouts of a repository share entries: keys have the names of files below the repository, and an entry that another checkout wrote gets the names of this one. The first run in a new `git worktree` and the run on the code before a change, which is in a copy, computed every package again.
  - Some entries have a key for their checkout: those with its directory in a fact or in a text, where golyze cannot tell a name from a string that a finding quotes; those that name a file outside the repository, since another checkout has other directories beside it; and those of a package with an absolute name in a `//line` directive.
  - A package that imports "C" has the directory in its key, since cgo, the compiler and the headers are told where the files are.
  - Nothing is shared while a Go rule is enabled. It may read a file that no key has, and decide by the directories above the repository.
- Of the configuration, the key holds what applies to each file of the package: which rules are on, their options, whether their fixes are safe, and whether `ignores` matches. A comment, another order or an override for other files computes nothing ([#734](https://github.com/golyze/golyze/issues/734)).
  - Neither does a change between `shadow`, `warning` and `error`, the step that repositories take most often: an entry keeps what a rule finds at any level but `off`, and each run applies the level of now.
  - A rule that an override turns on runs only on the packages that have such a file. Otherwise a cached result would lack its failure on another one.
  - An entry holds only for the whole configuration when a `//line` directive puts a finding in a file that is not the package's, or when a Go rule at `shadow` reports where golyze cannot show it.
- The source hash holds what the listing says of each import (`load.Stated`): its name, why it is refused, and why go cannot build it. It also holds the module's path, version and go line, for a package in the module cache its directory there, which names what replaces the module ([#1351](https://github.com/golyze/golyze/issues/1351)), and the contents of `go.mod` only while an enabled check may read the file (`Check.IgnoresGoMod`).
- The built-in linters read nothing but Go code and golyze's configuration. `local/linterinput` reports a direct read of another file in `internal/linters`, but does not see one inside a linter's own module. For Go rules, see [Go rules](#go-rules).

**What reaches importers**

- The public API hash covers the package scope without positions: names, types, parameter names, constant values, methods and type-parameter constraints. Unexported functions, variables and constants are left out, and unexported types stay in, since exported API can expose them.
- Inserting a line therefore keeps importers cached. An entry is not written when one of its issues points into a file outside the package, so no cached issue has a stale position.
- The hash is deep: it covers each type of another non-standard package that the API names, transitively. Shallow names missed a field renamed in `e.X` for an importer that writes `d.New().F.Y`. The standard library enters by name.
- A package that cannot change while one works is frozen: the standard library of a known build, or the module cache, when all its dependencies are frozen. Its API hash comes from its own key, without reading its types.
- An importer's entry survives an API change of a dependency when nothing it refers to changed. An entry records a hash over the package-level objects of each dependency that the source refers to, with every type that they reach, under up to three earlier APIs, so an edit and its undoing need no check. It holds if that hash and the facts digest are the same and the importer has no dot import of the dependency. The importer keeps its entry only while every API that it sees is the same when:
  - it has type or parse errors, since a name that it failed to resolve is in no record;
  - it or a dependency failed to parse or check;
  - an enabled check finds objects of imported packages by name (`linters.Check.FindsByName`), as a Go rule whose source does not pass the scan does.
- Facts about single functions are not in the facts digest: which ones never return, wrap Printf, are pure or never return nil, and the [entries of contextcheck](#facts-and-dependency-packages). With them in it, a new function such as `func Add(x, y int) int { return x + y }` had every importer checked again. The facts about an exported function are in the hash of that function, and those about a type's exported methods are in the hash of the type. All of them are in the API hash. An importer is therefore checked again only when it refers to a function whose facts changed. `TestFunctionFacts` and `TestEntryPerFunction` in `internal/engine` have the cases.
  - The digest still has the facts about anything else, such as a deprecated field or a method of an interface, and those of a Go rule that golyze does not know. The purity facts stay in it when a Go rule requires `purity.Analyzer`, which lists all pure functions.
- Packages are computed in waves, since whether an importer keeps its entry shows only once its dependencies are done. Each wave type-checks again what its packages import. So a package joins a wave early when something that it refers to has changed for certain and all that it still waits for is in the wave. It would be computed in any case. An importer that may keep its entry waits. In the module cache, what changed is known before anything is computed, as the versions tell it. So after an edit of `go.mod`, all that depends on the new version there is one wave, together with what refers to it in the main module, and with a Go rule that follows imports or facts also what reaches it. Without this, a new field in a widely used struct took 1.7 to 2.6 times as long as a run without a cache.
- A package that does not parse is computed in one wave with all that import it, whatever the cache has for them ([#1224](https://github.com/golyze/golyze/issues/1224)). Wave by wave, a package that needs the broken one only in function bodies seemed sound. Rejected: to remember how each package was read ([#979](https://github.com/golyze/golyze/issues/979)), which has to know every way in which the reading can differ.
- Bodies of other modules are in no facts digest. The entry of a package that [asked about functions there](#facts-and-dependency-packages) has one key of the sources of those functions' packages and of all that they import, down to the main module. A frozen package needs no such key, since the entry already depends on its version.
  - Another module can import packages of the main one, as dependencies of tailscale, containerd, fyne and ebiten do. Of these packages, the key has the API and the facts digest, and nothing of what they import. With their sources in it, each edit had every package checked again that asked about such a module.
  - The entry is compared, and a new one written, once those packages are decided. The package that asked may import them only through the bodies of the other module, so the order of imports does not ensure it. An entry from a state of the code in which the package imported other ones does not hold: waiting for what it asked about then could be waiting for an importer of the package itself.
- The types of packages in the module cache are kept as export data, by the same key as their API hash. After an edit, more than half of the work was to parse and check these packages again for the few that import them. The types are stored only for packages that a later run needed again, so a run without a cache does not encode any.
  - A package whose export data is larger than its source is checked from source each time, and only that is recorded. Export data repeats what the package refers to in others: on tailscale all of it takes 162 MB, and 16 MB without those packages.
  - A run spends at most about 100ms on encoding. After a change of much of a module, later runs store the rest.
  - Function bodies refer to what export data lacks. When an analyzer [asks about one](#facts-and-dependency-packages), or about a function that calls one, the package is checked from source beside the stored types.
  - They are not used with Go rules that golyze cannot limit to what the source refers to, or that read the positions of declarations, as several published analyzers do.
- Facts are stored with the entry, and their digest takes part in the validity check. The hash of a type covers the facts of its package, since `d.New().F.Old()` may have to report a deprecated method of a package that the importer does not import. The references of a dependency in the main module include those of the bodies that its facts come from.
- The digest covers the values that gob sends, not its bytes, whose order changes between processes. With a Go rule whose facts use gob themselves, such as NilAway, importers can be checked again without need, never too rarely.
- The facts and types of the standard library ship in the binary for known builds (toolchain, GOOS, GOARCH, `CGO_ENABLED`, no build tags or experiments). Parsing and checking those packages took 40 to 110ms of every cold run. The facts of Go rules are computed.

**Writing entries**

- Entries are written while the rest of the graph is analyzed. A run that records an error writes none for packages that finish after it.
- The fixes of findings are stored too, so `--fix` after a plain run analyzes nothing again. They are apart from the manifest, which every no-change rerun decodes.
- An entry, and the stored output of cgo, ends with a checksum (CRC-32C), and one that does not match counts as missing ([#1250](https://github.com/golyze/golyze/issues/1250)). Without it a flipped bit could silently change a finding. It guards against faults of a disk, not against someone who can write to the cache; SHA-256 would take four times as long. Binaries with Go rules, the compiled packages of a release and the copies for `--new` have none, since reading a binary whole takes longer than a run without changes.
- An entry goes out only when what golyze read is what the source hash is of ([#1248](https://github.com/golyze/golyze/issues/1248)). A file is read more than once in a run, and a save in between would put a result under the wrong hash. So golyze looks at size and modification time again after the analysis and compares the ID of each parsed text. The packages concerned get no entry, and the run leaves no manifest. Rejected: one read for all, whose texts would stay in memory, and which cgo and rules that open files go past.
- The cache can be in a directory of the module, for a CI service that saves only those. The manifest then has a key of the names there that are not golyze's, instead of a stamp, since golyze itself changes the directory. A cache in the module's own directory, or in one that a pattern starts in, is stamped like any other: a package such as `pkg/db` can have the name of an entry.

**cgo, headers and pkg-config**

- A package on which cgo failed, and every one that depends on it, gets no entry: what it needs, such as a system header, can appear where golyze does not look.
- The headers that the C compiler read are known only from reading them ([#351](https://github.com/golyze/golyze/issues/351)). golyze asks the C preprocessor for them and stores them with their content hashes. Cached results hold only while every header is unchanged, by size and modification time, and by content when those cannot tell. A header that changed during the run keeps no result.
  - go's cache key has no header from outside the package directory. For a package that reads one other than the toolchain's or the module cache's, or whose headers changed, golyze takes the Go files of the cgo tool and not those of `go list -compiled`, which can be older. When only go gives files, no result is kept.
  - A preprocessor run made the first run on go-sqlite3 7% slower. So golyze reads the `#include` lines as text, and starts no compiler when all of them name files of the package or what only the toolchain has.
  - Known limits: a header that the compiler now finds first is not noticed, as by the go command. A change in a toolchain header that only another one includes, or in one of an SDK, is not seen until the other inputs change or the output goes unused for five days; `--no-cache` sees it. A toolchain header that changed before golyze stored anything for the package is stored with what go has from before.
- The variables with which the C compiler finds other headers, such as `CPATH`, are in the key of a run, in the source hash of packages that use cgo, and in the key of cgo's output. The go command has them in no key.
- What pkg-config answers is in the source hash, and a no-change rerun asks again, one process per such package. Rejected: comparing a list of variables, which would miss a change of a `.pc` file. A package whose `#cgo pkg-config` line the go command may refuse gets no entry. The go command does not notice such a change itself, so golyze with an empty cache can take old files from the Go build cache.

**Tests**

- A cached run is wrong whenever it differs from one on an empty cache, so tests compare the two: `TestCachedEdits` in `internal/cli` with a fixed table of edits, `internal/cachetest/generate`, which looks for cases that are missing there (see [CONTRIBUTING.md](../CONTRIBUTING.md#the-cache)), and `internal/cachetest/trace`, which takes the inputs from the system calls of a run. Rejected: sending every read of golyze through one layer that records it, which does not see what go and the C compiler read.
- Measured results are in [the performance log](performance-log.md).

#### Inputs of the listing

These decide which packages and files a run covers, beside the listed files and the environment. One type collects them (`listingInputs` in `internal/engine`), and every check of whether a listing still holds uses it. An input that a check would list by itself is one that the others miss.

- **The files that decide the modules:** the `go.work` in use, the `go.mod`, `go.sum` and `vendor/modules.txt` of the main modules, the `go.mod` of each module that `replace` takes from a directory, also without a package in the run, and the file that `-modfile` names.
- **Where go looked before that:** each directory upwards that has no `go.work`, or no `go.mod`, up to the one in use.
- **Directories:** those of the main modules, those where a pattern starts, and those of all other packages that can change, with the ones above them in their module. A replaced module is not walked whole, since each directory costs a run without changes one more look at the disk.
- **Where an import would be** in another module that can change, when no module has it or one with a longer path does.
- **The directories that a `//go:embed` pattern leads through or embeds:** a `go.mod` in one takes its files out of the package ([#1171](https://github.com/golyze/golyze/issues/1171)).
- **Go files that a pattern matches in a directory without a listed package.** An edit of a build constraint can bring the package back.
- **What the names of programs lead to in PATH,** which changes without a change of PATH: the path and the build ID of the `go` command, also after an upgrade in place ([#1378](https://github.com/golyze/golyze/issues/1378)), and whether there is a C compiler, without which go turns cgo off ([#1379](https://github.com/golyze/golyze/issues/1379)). Another compiler of that name is not noticed.
  - A `go` that is no part of a Go installation, such as a shim of a version manager, picks one by files that golyze does not know. So each run asks it for GOROOT and the version, which takes one process: 30ms for a shim of mise. Rejected: asking every `go`, which takes 13ms where a run without changes takes 30ms.
- **The directories of the modules in the module cache, and GOROOT:** golyze reads no file there again, and without them it type-checked and analyzed as if they were empty ([#1361](https://github.com/golyze/golyze/issues/1361)). Only a run after an edit looks for them, one by one as the go command does: with no change, the version in `go.mod` still stands for what the module had. A run that could not download a module keeps no result, since the go command tries again in the next one.
- **Files that go names but cannot use:** a malformed `//go:build` line, or a symbolic link that leads nowhere, whose directory does not change when its target appears.

A stamp also holds permissions, which change no modification time. A run that cannot list or read what go would fails, as `go list` without `-e` does: with `-e`, a `./...` pattern stops at the first directory that it cannot read.

- golyze asks `go/build` about each Go file for which go has an error. `InvalidGoFiles` does not tell: go leaves it empty when it takes the package from its index.
- After a listing by the go command, golyze looks whether it may read each Go file. go opens none of a package that it takes from its index, so a file that lost its permissions went unnoticed, and the cache or go/types had the last word.
- golyze's own listing passes over a device, such as a Go file that links to `/dev/zero`, and leaves the answer to `go list`.
- A file that go cannot use does not fail the run in a package that is only imported, outside the targets of `--new`, in the code before a change, or in the check of an editor. In the last two a lack of permission still does.

#### What is removed

What users see is in [docs/cli.md](cli.md#cache). The rules are those of the Go build cache, which also removes after five days what nothing has used ([#82](https://github.com/golyze/golyze/issues/82)).

- The modification time of an entry says when it was last used, and is set at most once an hour. Entries that are directories (binaries with Go rules, cgo's output, copies of repositories for `--new`) are marked at every use.
- The removal is part of `golyze run`, with a time budget, rather than a process that golyze leaves behind. `golyze-trim.txt` holds where the next run goes on.
- A manifest stays while a run without changes reads it, but what it names can be gone. The next edit then lists the packages again and reads every file.
- An entry that is a directory is renamed before it is deleted, so it is there as a whole or not at all. Symbolic links are never followed.
- Locks keep an entry that is in use: one per kind while an entry is looked for, and one per binary and per copy of a repository for as long as a run uses it. macOS kills or hangs a process whose file is removed while it starts. So there can be more than ten binaries while runs go on.
- A build that was killed leaves a directory, which the next stored binary removes.
- Entries can only be stored under the kinds in `internal/cache/kinds.go`, and the tests of the commands fail when anything else stays in the cache.

### What the core holds

The core is what golyze links. Everything else is a [Go rule](#go-rules) that a repository adds.

A rule gets into the core when all of this holds:

- **It has a place.** One of three:
  - It is about mistakes and meets the criteria of [golyze:recommended](#what-golyzerecommended-holds).
  - It rewrites code to a newer form, and `go fix` applies it. These rules are `golyze:modern`.
  - It is in the suite of `go vet`, so that a repository can adopt it while old violations remain and then name it in a [go.vet file](#govet-files). It is in no preset unless it meets the criteria for one.
- **It has been seen.** A rule that would bring a linter or code of its own into golyze has reported a mistake in code that people or agents wrote, not only in a program written to show it.
- **Its license fits.** golyze is under the MIT license, and a test checks the license of everything it links.

A linter that is linked stays whole. Its rules without a place are off, and are turned on by their ID. Leaving them out would save no time, and to get one back a repository would have to build a Go rule.

These criteria replace the ones of 2026-12-25 ([#630](https://github.com/golyze/golyze/issues/630)), which also took rules that are on by default in `go vet` or gopls. Most of those report nothing in public code. No rule of gocritic, revive or testifylint is in, although five of theirs meet the criteria of `golyze:recommended`: they would bring 17 modules, and reported nothing in 52 million lines.

Every linter runs as its original implementation. To make one faster, there are two ways that keep its logic:

- A copy of a check skips, with a cheaper syntactic test, the nodes that it cannot report on, and the original's test data checks the copy. Six staticcheck checks have this (see [the performance log](performance-log.md#staticcheck)).
- Checks share the work of reading an expensive input. For the checks on staticcheck's IR, one pass finds the call sites that they look for, the IR of imports holds only what the package refers to, and generated files, whose diagnostics golyze drops, are left out where no fact and no other file needs them. A check is left out of generated files only after reading that its diagnostics in a file depend on that file alone. ST1000, SA5008, testinggoroutine, hostport, asmdecl and all analyzers with facts or a result see every file.

Every night golyze, `go vet` and staticcheck run with the same rules on the benchmark repositories, and each difference is either explained in `bench/differences.yaml` or reported ([bench/README.md](../bench/README.md#comparison-with-go-vet-and-staticcheck)).

#### golyze's own rules about code

golyze also has rules that no linter has, under `golyze/`. Comments suppress their issues, unlike those of golyze's rules about its comments and configuration.

- `golyze/lost-write` ([#193](https://github.com/golyze/golyze/issues/193)) reports a write to a field of a struct copy that nothing reads afterwards. It follows the variable over the control flow graph and gives up where it cannot see every read: a closure, `defer` or `go` statement, a named result, or an address that is taken, except by a function of the package that only writes through the pointer. It needs no facts of other packages. It is in no preset.
- `golyze/scanner-err-in-loop` reports a loop over a `bufio.Scanner` that calls `Err` only in its body, where a line that is too long is never seen. It is in `golyze:recommended`.
- `golyze/json-trailing-input` reports `Decoder.More` used to refuse input after a JSON value. More returns false before a `]` or `}`, so `{"a":1}}` is accepted. The rule looks only at a decoder that lives in one function and decodes one value there, because More is right inside an array. It is in `golyze:recommended`.

`golyze/nil-wrap`, `golyze/late-header`, `golyze/new-pointer-comparison` and `golyze/local-time-as-utc` went away with [#630](https://github.com/golyze/golyze/issues/630). In 4 of 20 and 2 of 7 findings of the first two, not all judges wanted a change, ordinary code that is right breaks the third, and the last one reported nothing.

#### Measurement of the Go worker path (2026-12-19)

This was measured for a design in which a Rust core hands packages to a separate Go worker, which was dropped when Go was chosen for the core (2026-12-22). On the golangci-lint repository, 11 external linters took 1.5 seconds cold in a prototype, against 10.0 for golangci-lint, with the same diagnostics but for one `//nolint`. What still matters of it:

- golangci-lint's cold run is slow because it compiles dependency packages (8.5 of 9.9 seconds).
- Keeping the ASTs and types of all packages took over 2 GB after a collection (see [Memory](#memory)).
- musttag depends on the deprecated `ast.Ident.Obj`, and lost 6 of 8 diagnostics without an error when parsing left it out. Without `pass.Module` it ran `go list` by itself and gave false positives. So what go/packages provides has to be reproduced exactly, and only a comparison on real repositories finds a drift. `pass.Module.GoVersion` is the exception: it has the `go` prefix that `go test` gives a rule.

### Memory

Memory is recorded, not a target (see [Goals](#goals)). golyze releases the AST and type information of a package once its analysis is done, its result is written, and every package that takes facts from its bodies has them. On Kubernetes, keeping them until the end of the run filled the 3 GiB limit, and collecting garbage took half of a cold run. Facts stay to the end, so golyze keeps a copy of the value that each points to: contextcheck exports a field of a struct that also has its pass, which kept the syntax, types and SSA form of every package that it ran on.

What importers do not need goes earlier:

- The scopes of a package's functions, which go/types keeps for as long as anything imports it. golyze empties two unexported fields (`dropLocals` in `internal/check`), and keeps the scopes with a version of go/types where these are not as expected. A rule sees a dependency with empty scopes, as `go vet` gives it one from export data without any.
- The index of the packages that a package can refer to.

nilnesserr's SSA form has only those members of an import that the package refers to. These changes took a cold run on Kubernetes from 19.4 to 16.1 seconds (4 CPUs, 2026-12-27).

golyze collects garbage only past a limit, since a run keeps most of what it allocates. The limit is 3 GiB at first, and is raised for a run that would spend most of its time collecting ([#683](https://github.com/golyze/golyze/issues/683)):

- **From the first package on:** golyze turns the collector off before most of its packages are initialized (`internal/memory/initgc`). Three collections fell into that time, which is most of a run with nothing to check. The language server, and a process with `GOGC` or `GOMEMLIMIT` set, get it back before they start.
- **When:** collecting took more than 30% of the CPU time since the collection before, twice in a row, and twice the live heap is above the limit. The new limit is 2.5 times the live heap. The live heap alone does not decide: it raised the limit in ordinary runs too, which were no faster.
- **How far:** half of the memory of the machine, and never below 3 GiB, or 75% of the limit of the cgroup when that is lower than the memory of the machine. The numbers are provisional.
- **In a container of less than 4 GiB,** that is below 3 GiB, and the run starts with it. With 3 GiB it was killed in 1 and 2 GiB, although caddy needs less than 1 GiB ([#1383](https://github.com/golyze/golyze/issues/1383)).
- **Several processes** of a run share the maximum ([#1377](https://github.com/golyze/golyze/issues/1377)). `golyze run --new` was killed in a container of 4 GiB, where the process that waited still held 2.5 GB of garbage.
  - Golyzes that lint at the same time, each with the Go rules of other modules, divide it.
  - One that waits for another, for `--new` and `--fix`, keeps what it has, and the other gets the rest. When that would be less than 3 GiB, it collects its garbage first, which takes time.
  - On a machine each gets 3 GiB all the same, since the maximum is only half of its memory. In a container each gets only its part.
- **When that is not enough,** a line on stderr names the reason and the way out.
- **Measured** on prometheus with `golyze:recommended` and contextcheck (4 CPUs, 16 GB, one run each): 52 seconds with 3 GiB, and 23 with the raised limit, at a peak of 9.1 GiB instead of 5.5. That was before contextcheck's facts were computed on demand; the same run stays at 3.0 GiB now. The findings are the same. Without contextcheck, the peak stays at 3.0 GiB.
- Rejected: a higher fixed limit. golyze would be killed in containers in which it finishes today.
- The checks of the [language server](#editors) never go past 3 GiB, since they run while someone works. With `GOGC` or `GOMEMLIMIT` set, golyze changes nothing.

### Custom rules

Repository rules have IDs of the form `local/<name>`, and a rule runs only when a `.golyze.yaml` lists it with a level. They are analyzers in Go, which golyze builds into a copy of itself. The decisions below are provisional.

#### Where rules live

- Rules sit in `.golyze/rules/` next to a `.golyze.yaml` and belong to that configuration. A configuration that extends it by relative path gets its rules along with its levels.

  ```text
  repo/
    .golyze.yaml                   local/nodirectsql: error
    .golyze/rules/                 Go rule module, shared
      go.mod
      rules.go
      nodirectsql/nodirectsql.go
    services/billing/
      go.mod
      .golyze.yaml                 extends: [../../.golyze.yaml]
      .golyze/rules/
        go.mod                   Go rule module, billing only
        rules.go
    services/search/
      go.mod
      .golyze.yaml                 no extends: sees no shared rules
  ```

  - A file in `services/billing` sees the shared rules and billing's own. In `services/search`, a shared rule is an unknown rule ID, and the error names the configuration that defines it.
  - Two visible rules with the same ID are a configuration error, so a module cannot silently replace a shared rule.
- A Go module can have the analyzers that several repositories share (see [Shared configurations](#shared-configurations)).
- `go list ./...` skips directories starting with `.`, so the project never lints or builds `.golyze/rules/` as its own code.

#### Only Go rules

A repository writes its rules in Go only ([#631](https://github.com/golyze/golyze/issues/631)). Until 2026-12-26 there were also pattern rules: a YAML file with a snippet of Go code with metavariables and conditions.

- **Rules in Go were right more often, and took as long to write.** Claude Haiku wrote 5 conventions as both kinds, 3 times each. All 15 Go rules were right, and 8 of the 15 pattern rules. The median time was 74 and 69 seconds.
- A Go rule can also move to a [go.vet file](#govet-files) as it is, while the pattern language needed syntax, name lookup and documentation of its own.
- **What this gives up:** every rule needs a build, about 3 seconds after a change of a rule on a small module. A ban of a function was right in both kinds and faster to write as a pattern. Nobody can use a repository's rules any more [without running its code](#running-repository-code).
- A YAML file in `.golyze/rules/` is an error that says so. Rejected: ignoring it, after which a rule stops working and nobody notices.

#### Go rules

**The module**

- `.golyze/rules/` is a Go module of its own, so the rules' dependencies stay out of the project's `go.mod`. ruleguard resolves its rule dependencies through the linted module, which breaks in repositories with several modules (go-ruleguard issue #253).
- Rules are go/analysis analyzers. The module lists them in one exported variable, `Analyzers`. Third-party analyzers are imported there like any dependency, so `go.sum` pins them and Renovate or Dependabot update them.

  ```go
  var Analyzers = []*analysis.Analyzer{ctxfirst.Analyzer, nilaway.Analyzer}
  ```

- The ID is `local/` plus `Analyzer.Name`, whether the analyzer is written in the repository or imported.
- golyze refuses a module that `analysis.Validate` refuses, as `go vet` does, so a `Name` is a Go identifier. The error says which name to take and which `golyze rule rename` to run. Known limit: when the baseline has the Go rules and two names have to change, `golyze rule rename` refuses both. Reconsider with a warning for one release if a repository in use turns out to have such names.
- Options in `.golyze.yaml` are passed as the analyzer's flags. Unknown keys are configuration errors, and so is a list, a map or `null` as a value: only the analyzer knows how its flag reads several values. Rejected: setting the flag once for each element of a list, which leaves a plain string flag with the last one.
- Rules are tested with `analysistest`, like any analyzer. Whether a fix is safe is declared in `.golyze.yaml` ([#81](https://github.com/golyze/golyze/issues/81)).
- A rule module reuses another module's helpers through an ordinary import with `replace`, independent of `extends`.

**The build**

- golyze builds itself again with the rule modules, once per combination of modules in effect, and caches the binary. The rules run in the same process, scheduler and cache as built-in rules, which avoids a second type check. The measurements are in [the performance log](performance-log.md#go-rules).
- A generated main package calls `golyzemain.Main` with the modules' `Analyzers`, in a workspace with golyze's module and the rule modules. When it fails to build, golyze prints the build output and exits with code 2.
- The key has golyze's own build and, for every module, its `go.mod`, `go.sum` and Go sources, the files that its packages embed, and the packages that it imports from a directory named by `replace`. golangci-lint's module plugins returned stale results when the key missed such a part (golangci-lint issues #6826 and #6950). The binary is built for the machine that golyze runs on, whatever `GOOS` and `GOARCH` say.
- A rule that is saved during a build must not end up in the binary for the text before. The key was made of that text, so once the edit was undone every run took the wrong rules, also with `--no-cache`.
  - The go command compiles copies of the Go and embedded files that the key was made of, given to it with `-overlay`. It reads a file once for the key of its own build cache and again to compile it, so an edit in between stayed in that cache as well, where a build after the undoing found it.
  - After the build golyze looks at the files again, by content and by what the file system says of them. When anything changed, such as a file that is new or one that cgo reads, only this run gets the binary, and the next one builds again. Rejected: to build again at once, which a tool that keeps touching the files would never let end.
- A run without changes starts no go command, so golyze cannot ask which files of a package the user's Go selects. The key therefore also has the files whose build constraint names a release, an experiment, a processor level or cgo, selected or not. With a Go later than the one that built golyze, the edit of a file for that Go went unnoticed.
- The key also has the directory of the user's Go, which the binary has as its `runtime.GOROOT()` ([#1368](https://github.com/golyze/golyze/issues/1368)). After an upgrade that removed that directory, a rule that looks there for the standard library found nothing and reported nothing.
  - golyze finds the directory from the `go` in `PATH`, as the go command itself does. It asks `go env` only when that is a wrapper, such as a shim of mise, or when `GOTOOLCHAIN` or the `go env -w` file can choose another Go: a run without changes starts no go command otherwise.
  - Known limit: a Go that replaces another in the same directory does not have the rules built again. A run fails when the Go of the earlier build cannot read the new standard library, and says what to do.
- The key also has the settings that decide what the go command makes of the same files: `GOEXPERIMENT`, `GOFIPS140`, the level of the processor, such as `GOAMD64`, and those of cgo. Without them, rules kept running with the experiment of an earlier run.
  - golyze reads them from the environment and the `go env -w` file, which needs no go command. A default that is written out gets a second entry with the same binary.
  - Rejected: every variable of go, since one such as `GOFLAGS` or `GOPROXY` would have the rules built again for nothing.
- The key also has the paths of the files. A rule may read a file next to its source, so one binary for all checkouts would let it read the files of another one ([#1107](https://github.com/golyze/golyze/issues/1107)).
  - A second checkout with the same rules does not link again: it gets a hard link to the binary of the first, and golyze puts its own paths into what the binary says of the rules. Only the traces of Go itself name the first checkout.
  - Whether the rules are the same is asked of `go list` and `go env`, before and after the build, together with what the file system says of the files (inode, size, and the times of the last modification and change). In doubt, no other checkout gets the binary, which costs one build.
  - Rules that ask where they were compiled, and those with cgo, assembly or `go:linkname`, get a build for each checkout. A reader of export data in `golang.org/x/tools`, which most published analyzers import, is an exception by name.
  - Results are not shared: a rule may read a file of the repository that golyze does not follow.
  - Rejected: compiling with `-trimpath`, which would take the path from the rules that need it, and passing the directories to one shared binary through the environment, which every place that starts it would have to do.
- Outside macOS, the binary is built without cgo unless that selects other files of the rules, so it needs no C library ([#1369](https://github.com/golyze/golyze/issues/1369)). With one, a binary from Debian did not start on Alpine, nor on a Debian with an older glibc, when they shared the cache.
  - Rules that need cgo get a binary for each system whose loader the others do not have. An older glibc is not noticed there: the loader prints that a version is missing.
  - Rejected: the C library in the key for all rules. Each system would build its own, and a version of glibc is hard to tell without running a program.
- One binary per combination, not one per repository: a rule that fails to build stops only the configurations that use it, and modules with the same path or the same analyzer do not collide.
- A configuration that enables no Go rule runs the golyze it was started as. One that enables one replaces the process with the cached binary (`execve`), so no signal that ends golyze, `SIGKILL` included, leaves the rules running. Windows, for which golyze does not build yet, needs another way.
- A run whose configurations use several combinations has one process for each. The first one lints its own packages and those without Go rules, starts the others as child processes, and puts the findings together before anything that needs all of them.
  - The cached API hashes, facts and findings belong to one binary, so a cold run costs more with each combination. At most one child per four cores runs at a time, because each needs the memory of a run. A run without changes starts none.
  - A child ends when golyze does, except in an `init` function that never returns. A process that a rule starts can outlive the run.
  - Known limit: a golyze that a signal ends does not unlock the copy that `--new` lints when such a process holds the lock. The next run with `--new` then waits, without a message, until that process ends.
- A golyze built from a checkout imports golyze from there. A release downloads the module of its own version with `go mod download`, which follows `GOPROXY` and verifies checksums ([#626](https://github.com/golyze/golyze/issues/626)), and golyze's nested modules by the pseudo-version of the release's commit. Rejected: carrying the source in the binary, because the build needs golyze's dependencies from the network all the same.
- The rules are built with golyze's [changed copy](../internal/third_party/honnef/GOLYZE.md) of `honnef.co/go/tools`, since one binary holds one version of a module. The copy exports what upstream does, with the same types ([#506](https://github.com/golyze/golyze/issues/506)). A rule that imports a package that the copy leaves out gets an error that says so, and `rule add` refuses one.

**Compiled packages of a release**

- The build can start from what a release has compiled already ([#843](https://github.com/golyze/golyze/issues/843)). Without caches in CI, the build took longer than the lint: with 100 small analyzers and 4 CPUs, such a run went from 28.0 to 5.2 seconds on lazygit and from 38.3 to 14.9 on prometheus, with the same findings. The archive has about 100 MB, and downloading Go, for a user of another version, adds 2.5 to 3 seconds.
- The archive is a build cache of the go command, which decides by its own keys what of it fits. A part that does not fit costs time and never gives a wrong binary. Its checksum is in the binary of the release.
- Compiled packages fit one Go release only, so the rules run on the Go that built the release instead of the user's. Accepted as long as a user can choose (2026-12-26). About 80 published analyzers found the same with Go 1.27.0 and 1.27.5.
- The cache is shared between machines only with `-trimpath`, which hides from a rule where its source and GOROOT are. golyze gives both back, and names the directory in the package that does so, since the go command leaves it out of its keys then. The build turns cgo off only when that selects the same files.
- Whatever is in the way ends in the full build, except an error in the rules themselves. The reason is on stderr for a user who asked for `prebuilt`, and in the log of `-v` otherwise.
- `GOLYZE_RULE_BUILD=auto` is the default since 2026-12-27. `prebuilt` alone would be a poor one: it does not use what the user's build cache has, and took 4.6 seconds instead of 1.5 there. So golyze asks `go list` first which packages a full build would compile, and downloads only when at least 100 of them are in the archive.
- Nobody asked for what `auto` does, so it leaves `GOTOOLCHAIN=local` alone, gives a download up after 5 seconds when it would take longer than 30 at that speed, and does not repeat a failed one for an hour.
- It is an environment variable, as `GOLYZE_CACHE` is, since the choice belongs to a machine. A flag would have to be on every command that builds rules, and an option in `.golyze.yaml` would hold for people and CI alike.
- Rejected: golyze running the compiler and the linker itself. It is as fast, but did again what `go build` does, and got it wrong without a message: it ignored a `replace`, and took the files for a build without cgo.
- Tests keep the two builds the same ([Both builds of Go rules](../CONTRIBUTING.md#both-builds-of-go-rules)).

**What the cache has to know of a rule**

- golyze scans the source of the rule modules while it builds them, to know what the rules' findings depend on besides the references of the package, its facts, and its module's path, version and go line. When the scan can name all else that the rules look at, golyze tracks that too. If not, the whole combination of modules does not take part in the cutoff by referenced objects, and `golyze run -v` says which line is the reason.
- The scan goes by permission: a list of standard library packages, a few packages of golang.org/x/tools, and any package whose own source passes. Anything unknown fails it, which costs time and never a finding. It looks only at what a rule can run, starting from each element of `Analyzers`, since published analyzers share packages with command-line programs.

  | What the rule does | When an importer is checked again |
  |---|---|
  | Looks an object up by a name that is a constant of the rule (`Scope().Lookup("Context")`) | an object with such a name changes in a package that it imports, directly or not |
  | Reads the import list or the Go version of another package | a package that it imports, directly or not, imports something else |
  | Lists all facts, or reads a fact of a package or an object that it found in one of the ways above | the facts of a package that it imports, directly or not, change, or an object that they are about |
  | Asks where an object of another package is declared | the declaration moves to another column or file. With a rule that reads files, also when a mark in the comment at the declaration or its group changes: `//nolint:x`, `Deprecated: ...`, a word alone |
  | Reads files, and has `Module.GoMod`, a string that can be a part of the name `go.mod`, or one from an embedded file | go.mod changes |

  - Most rules that read files open the sources of the package, such as errcheck and bodyclose, which do not depend on go.mod. While every rule that reads files counted as one that reads go.mod, each edit of go.mod had all packages checked again.
  - The line of a declaration is left out, because most edits move the declarations below them. A rule that shows such a line in its message has the package checked again once that file changes on that line or above it ([#862](https://github.com/golyze/golyze/issues/862)).
  - The comments at a declaration of the standard library are left out too ([#800](https://github.com/golyze/golyze/issues/800)). They change only with the toolchain, which is part of every cache key.
  - Known limit: a rule goes stale when it decides by the number of a line in another package, when it shows the line of a declaration that the analyzed package does not name, or when it depends on another file that it reads (except a go.mod that its source names and those marks) or on state that it shares between packages.
- While a rule that fails the scan is enabled, a package's API hash also covers its unexported names, its imports and the APIs of its dependencies, and all importers are checked after an edit that changes it.
- Rejected: running only the rules that fail the scan again. The type check and the SSA of every importer, which alone take 0.3 to 0.8 seconds, would stay.
- Rule authors declare nothing. A wrong declaration would lose findings without a message.
- A test lists the API of go/types and x/tools that leads from one package to another, so that a new version that adds to it fails until someone decides whether rules may use it.

**State and facts**

- A Go rule that keeps state between packages runs on one package at a time. `go vet` starts a process for each package, so a published analyzer can write to a package variable and never have failed: decorder ended most runs with `concurrent map read and map write` ([#684](https://github.com/golyze/golyze/issues/684)). Of 73 published analyzers that need no settings, 3 do this.
  - The scan finds them by the writes to package variables that can run while a package is checked. Those under `sync.Once` or always under the same mutex do not count. When the scan cannot read the source, all rules run on one package at a time. `golyze run -v` names each rule and the line.
  - Known limits: what a rule leaves in a variable stays there for the next package, unlike under `go vet`, and a write through reflection, `unsafe` or C is not found.
  - Rejected: running every Go rule on one package at a time, which costs all of them the parallel run, and a warning from `golyze rule add`, after which the rule would still end the run.
- golyze knows its own analyzers by the type of their facts, so a Go rule may have the name of one of them.
- The facts of Go rules are gob-encoded, and importers read them encoded and decoded on every run, as under `go vet`. So what the encoding leaves out is missing from the first run on, instead of only once the cache is used. A fact that cannot be encoded fails the run with the analyzer's name.
- A rule that looks past the references of a package gets the standard library from its source, since the export data that golyze carries leaves out what importers cannot reach.

#### go.vet files

golyze aims to read the `go.vet` files of golang/go#82464 and run the analyzers they enable, but not for now. Go 1.28 RC 1 has them behind `GOEXPERIMENT=vetfiles`. The time to start is when Go has them without the experiment, and repositories that use them ask for it. A repository would then list its analyzers once, in the standard place. Open: how a rule enabled in both a go.vet file and `.golyze.yaml` gets its level.

- A go.vet file has no baseline, so a rule enabled there fails `go test` until every old violation is fixed. With golyze the rule can start working before that.
- A `go.vet` file can already name an analyzer from `.golyze/rules/`. [Custom rules](custom-rules.md#move-a-rule-to-a-govet-file) has the steps. The documentation shows it as a place where a finished rule can go, and leaves the choice to the repository.
- What stands in the way of a move can be seen before it:
  - `golyze rule held` lists what golyze holds back of a rule by comments, `ignores` and the filter for generated files ([#748](https://github.com/golyze/golyze/issues/748)). In five repositories, some rules had nothing left in golyze and failed in `go test`. Rejected: a list in the output of `golyze run`, which is for what to fix.
  - `golyze explain` and `golyze rule held` name the line where a rule can open files by itself ([#742](https://github.com/golyze/golyze/issues/742)), as `go test` fails the package when the rule opens one that is not the package's own. The scan cannot tell whether a run gets there, so golyze does not say that `go test` fails ([#960](https://github.com/golyze/golyze/issues/960)).
- Moving a rule was tried on bbolt with errcheck and Go 1.28 RC 1 (2026-12-26). `go test` and golyze reported the same 180 positions.
  - A `go mod tidy` without the experiment removes the requirement on the rules, and the next `go test` with the experiment fails. The documentation therefore tells most repositories to wait.
  - A `go.vet` file that names a published analyzer directly needs `golang.org/x/tools` v0.54.0.
- A `go.work` file in `.golyze` that names the project and the rules, with `GOWORK` pointing to it, works without a change of `go.mod` (tried on seven repositories; etcd and kubernetes could add the rules to their own `go.work`). The documentation has it for modules that others import, since a `replace` in `go.mod` reaches importers: it raised the `go` line of one, and `go list -m all` failed there. Its price is `GOWORK` in every call.
- Some of what the files leave out is meant to stay so: `disable` works on whole packages on purpose, and analyzers that only advise do not belong in a `go.vet` file. Options are an open question for the Go team. `//nolint` has no effect on the findings of `go test`.

#### Changing a rule

- `golyze run --new` lists a change to what a rule of the repository detects, while the rule is at `warning` or `error`. Otherwise an agent stuck on a rule could add one exclusion to it and pass, with no change to `.golyze.yaml` to see. It fails nothing ([#679](https://github.com/golyze/golyze/issues/679)).
  - What counts is every Go file of the rule's module except the tests, for all rules of the module, since golyze cannot tell which rule uses a function. So do embedded, C and assembly files, `replace` directives, the packages imported from a directory that one names, and a premise that a `.golyze.yaml` gives the rule. Line ends of source files do not, so the hash is the same on every machine.
  - Dependency versions do not count, since those pull requests are reviewed as usual. Of the `go` line, only crossing 1.22 counts, below which the iterations of a loop share their variables.
  - Not covered: what a Go rule reads while it runs, the code of dependencies, files in directories below a package with C code, and options in `.golyze.yaml`.
- `golyze rule rename <old> <new>` rewrites the ID in the configurations and suppression comments that mean this rule. The author changes the `Name` first, since a program that edits Go code cannot know what else uses it.
  - **A rename gives the recorded violations and the judgments of the rule its new ID, and changes nothing else.** What another branch brings under the old ID is left after the merge, and the same command takes it over ([#1112](https://github.com/golyze/golyze/issues/1112), [#1123](https://github.com/golyze/golyze/issues/1123)), also after a configuration was copied from a shared module that renamed the rule ([#1110](https://github.com/golyze/golyze/issues/1110)).
  - An ID that a configuration, a comment, a rule or the record already has is refused as the new one, since what was allowed for that rule would then be allowed for this one.
  - `golyze run --new` reads the comments and the record before the change with the new ID. When the same change also edits what the rule detects, or gives its old ID to another rule, the old findings and comments can count as new.
  - Not covered: comments in YAML files that mention the ID, and files in nested repositories, `vendor` and `node_modules`.
- A rule that fails to load, parse, or build is a configuration error (exit code 2), never skipped. ruleguard skips broken rule files by default, and a Biome plugin under `overrides` never ran, with no message (Biome issue #12850). A rule that silently does not run looks like a clean result.

#### Writing a rule

- `golyze rule new <name>` writes a Go rule that passes its test, and `golyze rule add <package> ...` adds published analyzers. Both create the module when there is none, print the lines that turn the rules on at `shadow`, and do not edit `.golyze.yaml`.
- `rule add` takes packages that offer exactly one analyzer. For any other it says what to write, since a choice of settings is the user's. It writes the module only when that builds, and of several packages adds all that it can. It prints a line for each direct requirement whose version it moves. Rejected: refusing such an add, since another version of a shared dependency is often the only way to have both.
- An analyzer in a package named `analyzer`, or with a name that is taken, is imported under the last part of its module's path. A number behind the name would tell no one which linter it is.
- Both edit the list as text, so `Analyzers` has to be a composite literal, `append` with one as its first argument, or the list of another package. The last of these becomes `append([]*analysis.Analyzer{...}, golyze.Analyzers...)` ([#1111](https://github.com/golyze/golyze/issues/1111)). Rejected: `append(golyze.Analyzers, ...)`, which can write into the shared list's array.
- Both learn the names of analyzers from their source and run none. Rejected: asking a golyze built with the rules, which would run code that was just downloaded before anyone turned the rule on. They follow a shared list to the analyzers that it takes from other modules, since a second analyzer with the same name would end every run, but not when code puts the list together.
- An unknown linter, rule or preset in `.golyze.yaml` is an error that names `golyze rule add`. golyze keeps no list of which package has which linter: it would go stale with every release.
- `golyze explain` goes by the configuration of the current directory. When a `.golyze.yaml` below has another rule with the ID, it names the command to run there ([#492](https://github.com/golyze/golyze/issues/492)). Rejected: describing those rules from above, since the level and the premise are of one directory.

#### Measuring a rule

The numbers come from [Rules at `shadow` over past commits](#rules-at-shadow-over-past-commits-2026-12-23).

- **How often a rule fires does not decide on it.** Two rules gained 55 and 53 findings in the same commits, of which 42 and 0 were wrong. Someone has to read findings.
- **The bar of 10%** wrong findings can be met, but by few rules as first written. Reading the wrong findings shows how to narrow a rule: one went from 17 right of 34 to 17 of 17.

**Sample** ([#161](https://github.com/golyze/golyze/issues/161))

- `golyze rule sample <rule>` picks 30 findings to read, from the code that exists. With none of them wrong, the share of wrong ones is below 10% with 95% confidence. Waiting for new findings takes too long: 9 of 64 pairs of a rule and a repository gained 30 over the measured commits.
- It takes what `golyze run` would report at any level, with what the baseline allows and without suppressed findings, one for each line of a rule. Two rules with one ID in different directories have 30 each ([#851](https://github.com/golyze/golyze/issues/851)).
- The choice goes by a hash of each finding's declaration, its line and its position among equal lines there. Rejected: a hash of the line alone, with which 30 findings can be one line repeated, and the rule's ID in the hash, since a rename would then change the choice.
- It runs only that rule, and so do `golyze rule stats <rule>` and `golyze feedback` ([#735](https://github.com/golyze/golyze/issues/735)), unless most results of a run of all rules are cached. `golyze run --rules` runs all, to tell which comments suppress nothing.

**Judgments** ([#161](https://github.com/golyze/golyze/issues/161))

- `golyze feedback <rule> <file>:<line> --useful`, or `--not-useful --reason "..."`, records what a person or an agent found. Each is a new file under `.golyze/feedback/` with a random name, so pull requests do not conflict. It changes neither the result of a run nor the allowance, so it needs no review.
- It has the hash of what the rule detects (see [Changing a rule](#changing-a-rule)) and the rule's options, and stops counting when either changes or the rule is turned off for its file, also by a premise ([#1239](https://github.com/golyze/golyze/issues/1239)). Otherwise the judgments from before a rule was narrowed would still speak against it.
  - For a built-in rule it has the golyze version instead, and an upgrade ends no judgment: golyze does not know whether the rule detects something else.
  - `golyze rule rename` gives the judgments the new ID. They go on counting when only the string after `Name:` changed. A comment is part of the source, so `golyze rule new` writes none that repeats the ID ([#816](https://github.com/golyze/golyze/issues/816)). Rejected: leaving comments out of the hash, which would change the hash of every recorded judgment.
- A judgment is of the module that has its code now, also after a directory became a module of its own ([#1124](https://github.com/golyze/golyze/issues/1124)). The baseline differs, since `golyze baseline update` can write it anew.
- Rejected: keeping judgments on the machine, where nobody else would see them, and using the reasons in `//golyze:ignore`, which miss a wrong finding that an agent obeyed, and `shadow` findings.

**Runs** ([#162](https://github.com/golyze/golyze/issues/162))

- `golyze run --new` notes how the findings it showed before ended, and after how many runs. Merged commits do not show this: of 1,467 findings added, 1,434 were still there at the end.
- The totals stay on the machine, in a state directory and not in the cache, which can be deleted at any time. Nothing is sent anywhere, so golyze has no numbers across a team. Rejected: no such log, without which golyze could not say how often findings are fixed.
- Only a run that looked for a finding can say that it is gone. With another configuration file, build or branch, a rule that failed, or a package that does not type-check, it stays open. Rejected: to go on when the checked-out commit has the tip of the finding's branch, since changes without a commit can be in a stash.
- A finding is known by its declaration and by 16-bit hashes of its line and five on each side. Rejected: the source itself, since a rule about secrets would copy them out of the repository, and longer hashes, which would confirm any guess at a weak secret. Where golyze cannot tell a rename from a removal, the finding stays open.
- **What counts as fixed:** the finding is gone while its rule runs unchanged at the same level, the package type-checks, the declaration still exists, the line changed, and no suppression covers it. This overcounts (of 98 such changes in merged commits, 60 did what the rule asks) and misses fixes on another line. The number is shown with both notes, and never decides alone. Rejected: counting every finding that is gone. For 100 of 216, the declaration or the file was gone.

**Totals** ([#163](https://github.com/golyze/golyze/issues/163))

- `golyze rule stats` prints both kinds of numbers, and names the rules with more than 10% of their judged findings not useful. Rules with one ID have a row each ([#851](https://github.com/golyze/golyze/issues/851)).
- The share counts only findings that `golyze rule sample` had picked, since those reported on their own are mostly bad ones. A finding with several judgments is not useful when one of them says so. Below 30 judgments it says that there are too few, unless every finding was judged.
- A judgment also counts after its finding was fixed or suppressed. Rejected: only the findings that the code has now. Fixing what is right would leave a rule with what is wrong.
- A finding that was judged again after a rename counts once ([#849](https://github.com/golyze/golyze/issues/849)). A removed function can be taken for a renamed one, which counts fewer findings. Rejected: matching by names, since findings with the same line count the same whichever pairs with which.
- It says how many judgments a change of the rules or the options ended ([#1114](https://github.com/golyze/golyze/issues/1114)), except those whose finding was judged again or is gone ([#1146](https://github.com/golyze/golyze/issues/1146)). Rejected: asking to delete the files, which count again when an edit is taken back.
- That a rule meets the bar is an estimate: only 30 judgments with none wrong give the 95% confidence above.

**Lowering a level** ([#164](https://github.com/golyze/golyze/issues/164))

- `golyze rule demote` lowers a style rule from `error` to `warning` when at least 30 sampled judgments are committed and more than 10% of them are not useful, over all modules that take the level from the same entry. It writes the change and prints the numbers. A scheduled job runs it and opens a pull request, and the person who merges that decides. An agent asks the user before it runs the command.
- A rule that is not marked as style is never touched. A repository marks its own with `style: true`, next to the level. When another entry that decides for a configuration lacks the mark, golyze names its line ([#985](https://github.com/golyze/golyze/issues/985)).
- **golyze marks a built-in rule when its findings are only about layout, naming, comments, the size of code, or the choice between forms that do the same, so that leaving one can never leave a bug, a vulnerability or a performance problem. When in doubt, it does not.** The list is `styleRules` in `internal/linters/style.go`. Upstream tags do not decide: go-critic tags `builtinShadow` as style, which can point at a bug. A rule whose options can forbid something is in doubt. The mark is not in the hash of what a rule detects.
- No preset has a style rule, and `TestPresetRulesExist` keeps it that way.
- Only the judgments of the commit that is checked out count. Otherwise one checkout could decide by judgments that nobody else sees.
- It changes no file of another module, so that one place decides about an entry, and names the line and the command to run there. So does an entry whose level a YAML alias shares with other rules.
- Modules that share an entry get the lower level together, so their judgments are added up ([#1125](https://github.com/golyze/golyze/issues/1125)). Rejected: lowering as soon as one module is above 10%, which happens by chance more often with more modules, and counting only the module that has the entry, since the judgments of the others would never count.
- A module that golyze cannot lint is left out and named on stderr. Rejected: exit code 2, since any module of the repository would then stop a job at its root.
- Rejected: a run that ignores the level when the numbers are bad, since the same commit would give different results, and only naming the rule, which keeps failing runs until someone writes the change.

#### Running repository code

- With Go rules, `golyze run`, `golyze baseline`, `golyze baseline update`, `golyze rule sample`, `golyze rule held`, `golyze rule stats`, `golyze rule demote`, `golyze feedback`, and `golyze config show` build and run code from the repository, without asking, and so does `golyze explain` of a Go rule or of the linter `local`, also when no Go rule is on. `golyze rule rename` does so when a directory of rules that it looks at has Go rules, to learn their names. `golyze run --rules`, `golyze baseline --rules`, `golyze rule sample`, `golyze rule stats` and `golyze feedback` also do so for a `local/` ID of a rule that is not enabled for the linted files, with the Go rules that the configurations of the run and that of the start directory see. The documentation says so.
- Who starts `golyze run` chose to run it in this repository, as they run `go test` and `make` there. Claude Code asks the user to trust a folder before running the hooks it defines.
- A trust step for `golyze run`, like `direnv allow`, would add a step for every developer and CI job, and an agent can run that step itself.
- `golyze lsp` asks for trust, because an editor starts it without anyone choosing to. VS Code has workspace trust, but Neovim starts a language server as soon as a file of its language is opened, and reading someone else's code must not run it. The client names the trusted directories in `initializationOptions`, which come from the user's own settings. golyze keeps no list, so a repository or an agent in it cannot add to one through golyze.
  - A directory is compared after its symbolic links are followed, so that a link inside a trusted one trusts nothing elsewhere. This is decided anew for each check, which then runs in the directory that the links lead to: by way of a link from an untrusted repository, it would read the `.golyze.yaml` and Go rules of that one. Unsaved text below a linked directory is left out, since the go command would otherwise list the package there. What applies to a trusted module from above it, such as a `.golyze.yaml` with Go rules, runs too, as it does for `golyze run`.
  - Trust decides which modules are checked, not what these import. The C compiler runs for an imported package with cgo wherever it lies: in the module cache, in a directory that `replace` names, or behind a link that leads out of the trusted directory. Without that package, golyze could not analyze those that import it. A `.golyze.yaml` beside or above the package does not apply, nor do its Go rules run, since golyze lints only what `./...` matches, which follows no link.
  - Elsewhere the server only looks for `go.mod` and `.golyze.yaml`, to tell the user about the setting. It starts no process, not even the go command, which can download a toolchain that `go.mod` names.
- The Go team chose differently for `go.vet` files (golang/go#82464, see [go.vet files](#govet-files)): workspace analyzers run only under `go test`, and `go vet` and gopls would need explicit consent.

### Configuration

golyze reads `.golyze.yaml`: a table of rules keyed by check-level rule IDs. Without one, it runs `golyze:recommended`. The decisions below are provisional. Open items are listed under [Open questions and risks](#open-questions-and-risks).

```yaml
# Several builds do not work yet (planned).
extends:
  - golyze:recommended
  - ./.golyze.base.yaml

rules:
  govet/printf: error
  staticcheck/ST1000: off
  staticcheck/ST1003:
    level: error
    options:
      initialisms: [ID, URL, HTTP, GRPC]
  local/errcheck: error
  local/no_direct_sql: shadow

overrides:
  - files: ["**/*_test.go"]
    rules:
      local/errcheck: off
      local/use_testutil_helpers: error

ignores:
  - "internal/gen/**"

builds:
  default: {}
  integration: { tags: [integration] }
```

#### Rule IDs and values

- Every rule ID has two parts, `linter/check`: `staticcheck/SA4006`, `govet/printf`. A linter with a single check still gets a check name (`unused/unused-object`). golyze's own rules use `golyze/`, and repository rules use `local/`. The ID is the key for `golyze explain`, precision metrics, suppressions, and the baseline.
- A value is either a level, or `{ level, options }`. A Go rule can also have `style: true` there ([#164](https://github.com/golyze/golyze/issues/164)), under `rules` only. Levels are `off`, `shadow` (record only), `warning`, and `error`.
- `warning` was `warn` until [#314](https://github.com/golyze/golyze/issues/314). The output has to say `warning`, since a GitHub problem matcher drops other words, and with two words 12 of 12 edits that models made to `.golyze.yaml` were wrong, with one 0 of 12. Rejected: accepting both words. When the commit that `--new` compares with says `warn`, golyze compares without that file, so a weaker configuration that was already there can be listed as new.
- Options belong to rules. There are no linter-wide settings: staticcheck's are each read by a single check.
- A linter declares every option in code with its name, type and default (`linters.Option`), and nothing else defines options. Each run starts from the defaults, so one process can run a linter with several sets of options.
- The top-level keys are `extends`, `rules`, `overrides`, `ignores`, and `builds`.

#### Format

- YAML only, the dominant configuration format in the Go ecosystem: GitHub code search finds about 73,000 golangci-lint configurations in YAML against about 640 in TOML. ESLint's flat-config posts call accepting several formats "in hindsight, to not be a great idea".
- Unquoted `off` is read as the string `"off"`, although YAML 1.1 reads it as `false`.
- golyze edits `.golyze.yaml` while keeping comments and formatting. `yaml.v3` only finds the place, and golyze changes the bytes there, since the library loses blank lines and alignment. It then parses the result and compares it with what it meant to write. An ID behind an alias or an escape is an error rather than a guess.

#### Composition

- Order: the entries of `extends` from left to right, then the file's own `rules`, then the matching `overrides`. Later entries win.
- A redefined value replaces the earlier one entirely, so the file alone shows the full value. This covers a rule's level and options, and the `ignores` and `builds` lists. The cost: overriding one option of a rule from a shared configuration resets the others to the rule's defaults.
- A finding follows the options in effect for the file it is in. Linters keep their options in variables, and some rules look at several files, so golyze runs a rule on the whole package once for each set of options its files have.
  - An option that facts depend on, and every option of a Go rule, must have one value in all entries that turn the rule on, per combination of rule modules. Otherwise golyze exits with code 2. The check looks at the entries and not at the files they match, so that the same configuration does not fail for some targets only.
- There are two presets, and every rule in them is `error`. `golyze:recommended` has rules about mistakes (see [What golyze:recommended holds](#what-golyzerecommended-holds)), and golyze's own rules about [the comments of other tools](#comments-of-other-tools) and about [reasons](#suppressions). `golyze:modern` has the analyzers of `go fix`, in the version of the `golang.org/x/tools` that golyze links ([#1115](https://github.com/golyze/golyze/issues/1115)).
  - `golyze:modern` is not on by default. Its findings are true, but judges asked for a change in 0 of 113, and 37 of 100 pull requests that agents wrote would get one.
  - There is no `golyze:strict` and no `golyze:all`: what is left out has nothing in common but that it missed the criteria. Presets for each linter went away with [#630](https://github.com/golyze/golyze/issues/630), since they turned on rules for where they come from.
- The preset can leave a rule out of test files. The limit belongs to its entry for the rule, so an entry in the file itself replaces it. As an entry in `overrides` it would win over `rules`, and `staticcheck/SA1000: error` would have no effect in tests.
- No categories and no wildcards. In Oxlint, a consumer's `pedantic: off` does not turn off a pedantic rule that a shared configuration sets, and a rule filed under an unexpected category can stay disabled without anyone noticing.

#### What golyze:recommended holds

`golyze:recommended` is for a repository without a linter configuration. A rule is in it when all of this holds:

1. **It is demonstrated.** With the current Go release, there is a small program on which the rule reports something and which goes wrong when it runs: it panics, hangs, races, loses an error, prints a wrong result, or passes a test that should fail. Code that has no effect counts too.
2. **Nobody found ordinary code that is right and gets a finding.** When two judges accept such a program, the rule needs 20 findings from real code of which 90% are worth a change. When the program can only be a test, the rule is on outside tests instead.
3. **Nothing else reports it.** Neither the compiler nor the analyzers that `go test` runs by default do.
4. **Its findings are worth a change.** Of 4 or more from real code, every judge would ask for a change in 90%.
5. **It is the only one.** Of two rules that report each other's program, the one of `go vet` is in, because a go.vet file can name it.

That a rule reports nothing in public code, or that the mistake does little harm, does not keep it out.

It was measured on 2026-12-27 with 706 rules, 284 pull requests by agents (157,000 lines) and 82 public repositories (52 million lines). Up to three language models judged findings without seeing the name of the rule.

- **On the lines that agents wrote, the rules report one mistake and nothing else.** Of 126 mistakes that agents committed and corrected later, one of the 706 rules would have reported one. The preset is a cheap guard against rare mistakes, and there is no evidence that it finds the ones agents usually make.
- **What it replaces:** the 144 rules before reported 28 findings on 100 of the pull requests. No judge asked for a change in any.
- **Asking for measured precision alone leaves no rule.** Four sets of criteria that were fixed before the measurement asked for more than any rule could show. Conditions 1 and 2 are the answer to that, and were written after the first measurements.

Weak points:

- Whether code is ordinary, in condition 2, is an opinion. 30 of the 36 rules that it kept out report nothing in public code.
- Condition 3 depends on `go test`. An agent that runs only golyze is not told about a wrong `Printf`.
- The models judge harm differently (Cohen's kappa 0.37 to 0.54 between pairs), so condition 4 takes the strictest.

`govet/atomicalign`, `staticcheck/SA1027` and `staticcheck/SA9007` were not decided: they need a 32-bit machine, or a program that deletes a directory. `staticcheck/SA1011` keeps its limit to code outside tests from the measurement of 2026-12-24.

#### Lookup

- Each file uses its nearest `.golyze.yaml`, wherever golyze starts. Configurations are not merged with their ancestors, since ESLint's flat-config posts say that they would have removed the cascade "in hindsight". A nested configuration that wants its parent's settings extends it by relative path: `extends: [../../.golyze.yaml]`.
  - "Above" follows the path as spelled, and at a symbolic link also goes on around its target when the spelled path has no `.golyze.yaml`. Either path alone would lose a configuration. A target through a link inside the repository [is the directory itself](#explicit-configuration).
  - A package has one configuration, and a rule runs only on the packages whose configuration turns it on. Rules that need facts run on every package for the facts. `go.mod` has the configuration nearest to it.
  - `--new` lints both sides with the current configurations, so turning a rule on makes no old violation new. See [Changed files](#changed-files).
  - A package that the process for its Go rules did not lint is an error, because a rule that silently does not run looks like a clean result.
- The name is `.golyze.yaml`, and golyze looks for no other. It was `golyze.yaml` until 2026-12-27. The new one follows the dotfiles that Go users know, such as `.golangci.yml`.
  - Rejected: `.golyze/config.yaml`. Globs, `extends` and `${configDir}` resolve from the directory of the file, so it would need an exception, and each nested configuration would need a directory for one file ([golangci/golangci-lint#4554](https://github.com/golangci/golangci-lint/issues/4554)).
  - What this costs: `ls`, `fd` and `rg` leave out hidden files by default. Claude Haiku still found the file in 3 of 3 runs.
- There is no root configuration and no `root` flag. Every key, `builds` included, can appear in any `.golyze.yaml`.
  - Configurations with different build tags in one run exit with code 2, and the error names two of the files. Loading the packages separately for each distinct set of builds is what the design wants instead; it is open.
- `files`, `ignores`, and local `extends` paths resolve relative to the directory of the file they are written in, also when another configuration extends that file.

#### Scoping

**Globs**

- An `overrides` entry has `files` (globs) and `rules`, nothing else. ESLint's `extends` inside `overrides` was, in its authors' words, "confusing even to us", and build conditions apply to a whole package, which a glob can split.
- Globs support `!` for negation. A glob that ends in a name without wildcards also matches what is below a directory of that name, and `./`, `//`, `x/../` and the last slash of `**/` mean nothing: people write these forms for a directory, and nothing said that they matched no file ([#420](https://github.com/golyze/golyze/issues/420)). A glob that starts with `/`, and a list that starts with `!`, are errors for the same reason.
- A `**` beside other characters, as in `gen**/*.go`, goes on over slashes as it does alone, but the slash behind it stays: without it, the glob also hid the findings in `generic.go`.
  - Rejected: reading it as `*`, as bash and git do. `gen**` and `**.go` would leave out fewer files than today, without a word.
- `{a,b}` in a glob stands for one glob for each case, in the order of bash, and is expanded before anything else, so the other rules hold for each case. Of 300 Go repositories, 25 use such alternatives inside a path in the configuration of golangci-lint. A mistake is an error where bash takes the brace for a part of a name, and a glob can stand for at most 100.
  - Rejected: a glob library, `github.com/gobwas/glob` or `github.com/bmatcuk/doublestar`. golyze would still have to expand, and of 13 mistakes with globs that were fixed, doublestar would have avoided three. Most were in which path of a file a glob is matched against.
- A glob with `[` or `]` is an error ([#982](https://github.com/golyze/golyze/issues/982)). With support, a real name such as `api/[id].go` would mean `api/i.go` and `api/d.go`. `{a,b}` can say the same, and `?` stands for the character.
- A glob of a file in `extends` matches files outside the directory of that file only if it starts with `../`. Otherwise `**/*.go` in an extended `lint/base.yaml` hid the findings of the whole repository ([#980](https://github.com/golyze/golyze/issues/980)).
  - `golyze run` and `golyze baseline update` name a glob without `../` that matches no file below that directory ([#1102](https://github.com/golyze/golyze/issues/1102), [#1275](https://github.com/golyze/golyze/issues/1275)). They say nothing about one with `../`, since only a walk of the repository could tell, nor about one in a file above the linted ones, which several modules can share.
  - The file of `--config` can be outside the repository, to serve several. A glob there that starts with `**` matches every linted file, and any other starts from the directory of the file. In a subdirectory of the repository, also in a submodule, its globs are like those of `extends` ([#1044](https://github.com/golyze/golyze/issues/1044)). `golyze run` names a glob such as `api/**` that would match only from the root of the repository ([#1212](https://github.com/golyze/golyze/issues/1212)). Rejected: reading the globs from the root of the repository, since one file would then mean different files by where it is used.

**What is left out**

- `ignores` takes globs. The key keeps its name although `//golyze:ignore` hides a single finding: agents chose the right one in all 11 runs that finished.
- Go files with the `// Code generated ... DO NOT EDIT.` header are excluded by default. Generated assembly is not ([#799](https://github.com/golyze/golyze/issues/799)): the rules that report there look for mistakes, and `go vet` shows their findings.
- Ignored files are still type-checked as dependencies. Only their diagnostics are dropped.
- One finding can still be in a generated or ignored file: that a package does not compile or was not analyzed (see [Exit codes](#exit-codes)). A run must not pass on such a package ([#522](https://github.com/golyze/golyze/issues/522), [#1038](https://github.com/golyze/golyze/issues/1038)).
  - A syntax error is reported in every such file ([#1015](https://github.com/golyze/golyze/issues/1015)), and any other reason only when the package has no such finding in another file. A package with only ignored files gets none.
  - Reconsider if the failure between an edit and regenerating the code often gets in the way, or if golyze fails on a generated file that `go build` accepts.
- `.gitignore` is not read, so the linted files match the files Go builds.
- Test files are always loaded, unless `**/*_test.go` is in `ignores`. Any other glob that covers test files only drops what is reported in them.

**Builds**

- `builds` names build conditions (tags, GOOS). With several, golyze would load packages once per build and merge the diagnostics, labeling those that appear only in some builds. A single load cannot cover every file: pairs such as `wireinject` and `!wireinject` define the same names. Packages whose files do not depend on the conditions should be able to share cache entries (not yet measured).
- golyze implements one build. For another, run it again with `GOFLAGS=-tags=...` or `GOOS=...`. A `GOOS` and `GOARCH` for which go has no port end the run ([#1230](https://github.com/golyze/golyze/issues/1230)), since a misspelled one left files out and passed. The answer comes from `go env`: a list in golyze would refuse a port that a newer Go adds. A file for a later Go than the installed one is in another build too. Rejected: exit code 2 for it, which would fail every module that has such a file beside one for older releases, while `go build` and `go vet` accept it.
- A `-tags` in `GOFLAGS` replaces the `tags` of every `builds` for the run ([#491](https://github.com/golyze/golyze/issues/491)). `builds` is the build of a repository, and `GOFLAGS` that of one run: otherwise the way to lint another build does nothing where `builds` is set.
- `-overlay` in `GOFLAGS` ends the run when it replaces a file of a package that golyze reads. golyze reads the disk, so it passed on code that go does not build, or called a file that is only in the overlay a bug in golyze. Rejected: reading the overlay, which the cache keys, cgo, `--fix` and the analyzers that open files would all have to follow, before anyone asks for it. A file that the overlay takes away is no problem, since `go list` leaves it out.
- `golyze run --new` names each changed file that the build leaves out ([#59](https://github.com/golyze/golyze/issues/59)). `golyze run` does not: rclone has 124 such files. The skill has an agent check such a file with `--new` for the whole module ([#1104](https://github.com/golyze/golyze/issues/1104)). Rejected: naming the file as a target, which reports its old issues without `--new`, and with it passes when the change broke a caller in another file. A file with `//go:build ignore` is named too, since it is code that nobody checked, and the skill says that it needs nothing.
- `golyze baseline update` says how many files the build left out ([#1098](https://github.com/golyze/golyze/issues/1098)), since a record made on macOS lets a run on Linux fail. It names the files, with the `GOOS` or tags that build them, only when there can be something to record or to lower in them. Assembly counts where a rule is on that reads it ([#1232](https://github.com/golyze/golyze/issues/1232)).
  - The `next:` line says when to stop ([#1147](https://github.com/golyze/golyze/issues/1147)): once for each build is enough, and after a run that takes findings out, once more for the other builds. Rejected: leaving the line out once the record has the other build, since a record does not say which build an entry is from, and noting on the machine which builds ran, which would not know of a run elsewhere.
  - When two builds each find something in a file that both have, no order of the updates ends. The line then names what does ([#1229](https://github.com/golyze/golyze/issues/1229)): a `//golyze:ignore` at the finding, or its code in a file of its build. Rejected: an entry for each build ([#1096](https://github.com/golyze/golyze/issues/1096)), since a build that nobody recorded would then fail on every old finding.
- Where a name is undefined, golyze names the file outside the build that declares it, its constraint, and the tags to set if tags alone bring it in ([#1094](https://github.com/golyze/golyze/issues/1094)). The lines are below the finding and not in its text, which `--new` compares. For another system golyze gives no command: the declaration for this one can just as well be what is missing.
- `golyze init` does not copy the `-tags` of `GOFLAGS` to `builds` ([#1269](https://github.com/golyze/golyze/issues/1269)).

Not in the configuration: the Go version (read from `go.mod`), output format, concurrency, issue limits, and diff-only modes. These are CLI flags (see [Command line](#command-line)), because agents, humans, and CI want different output from the same repository.

#### Shared configurations

- Within a repository, `extends` takes a file by relative path, with the rules defined next to it (see [Where rules live](#where-rules-live)).
- **`extends` does not read a configuration from a Go module** ([#84](https://github.com/golyze/golyze/issues/84), decided on 2026-12-26). Repositories share without it:
  - A module of the team exports its analyzers as a list, and `.golyze/rules/rules.go` of each repository is one line: `var Analyzers = golyze.Analyzers`. `go.mod` and `go.sum` pin it.
  - The same module holds a `.golyze.yaml`, which each repository copies, commits and extends by path. After a copy that turns a rule off, `golyze run --new` lists it. The cost is the copy: an update of `go.mod` does not bring the new file.
- Reading the module would save only that copy, and golyze would have to fetch, verify and update a dependency of its own for it:
  - Nothing like `go.sum` covers an entry of `extends`. In a prototype with a private module, a version whose content was replaced turned a rule off, and the run passed.
  - Pinning through `go.mod` does not work when nothing imports the module, since `go mod tidy` removes the `require`. Renovate needs a setting of its own for `.golyze.yaml`, and Dependabot cannot read it.
- A module with analyzers is not the safer way to share: its code runs in `golyze run` with the environment of the user or the CI job, as with every Go rule. A copied configuration file runs nothing.
- Of 16 golangci-lint configurations that public projects share, ten exclude findings by the text of the message or of the line, which golyze leaves out on purpose.

#### Errors and upgrades

- A `local/` rule runs only when `.golyze.yaml` lists it. The configuration then lists every active rule with its level, and lowering a rule's level always shows up as a configuration change.
- Unknown rule IDs, unknown keys, and wrong option types are configuration errors. golyze suggests the nearest valid ID and exits with a code distinct from the one for diagnostics. Otherwise, a typo such as `govet/prinft: error` would leave the rule off while the configuration looks stricter.
- An unknown rule ID is an error at every level: `govet/prinft: off` would otherwise leave the rule on.
- One exception: the names of Go rules are known only by building them, and golyze does not build them only for this check. When a Go rule module is visible and no Go rule is enabled, an unknown `local/` ID at `off` passes.
- A rule, an option or a preset that a golyze upgrade renamed or removed is an unknown one like any other (see [golangci-lint and old names](#golangci-lint-and-old-names)).

#### Tooling

- `golyze config show <file>` prints the configuration in effect for a file, and the file and line each value comes from ([#90](https://github.com/golyze/golyze/issues/90)).
- `golyze config schema` prints a JSON Schema for `.golyze.yaml`, including the options of each rule, for editor completion through yaml-language-server ([#100](https://github.com/golyze/golyze/issues/100)). It is built from the declared options and from the keys golyze reads, and accepts any `local/` ID, so it does not depend on the repository. SchemaStore can follow once there is a release.
- Changes that `golyze run --new` lists as making golyze check less:
  - lowering a rule's level, or removing a rule
  - adding to `ignores`, or an `ignore` directive to `go.mod`
  - lowering the `go` line of `go.mod` below what a rule needs ([#515](https://github.com/golyze/golyze/issues/515)). For the built-in rules, `internal/linters/needsgo.go` has that, since no linter tells it. A rule that only reports less with an older Go does not count
  - lowering a level in `overrides`
  - removing an `extends` entry
  - adding a configuration file, unless it extends the one above and is no weaker
  - moving a package or a module to where rules at `warning` or `error` are off or lower ([#1116](https://github.com/golyze/golyze/issues/1116)). Its levels are compared in the configurations both as they were and as they are, so what the change did to a configuration is not listed twice. git takes a small package that was also rewritten for a removed and a new one, so golyze then compares the names that they declare

#### golangci-lint and old names

- golyze does not convert a golangci-lint configuration. `golyze init` treats a repository that has one like any other, and `golyze run` does not read it. golyze is to be where a repository adopts analyzers step by step ([#625](https://github.com/golyze/golyze/issues/625)), so it does not keep a converter up with golangci-lint's settings ([#627](https://github.com/golyze/golyze/issues/627)).
- golyze keeps no table of old names, and no command rewrites them. It is pre-release, so nothing keeps a compatible form or a transition period.
- golangci-lint's other names for linters, such as `vet` and `gosimple`, are read in `//nolint` comments only, for the message of `golyze/foreign-suppression`.

golyze does not support excluding diagnostics by message text. golyze rewrites messages when it ports rules, so a regular expression written against golangci-lint's messages would silently stop matching. `staticcheck/SA1019` and `govet/shadow` have an option that lists the code to leave out instead, by symbol and by variable.

### Suppressions

golyze has its own suppression comments and checks them as strictly as the configuration. The decisions below are provisional. Open items are listed under [Open questions and risks](#open-questions-and-risks).

```go
//golyze:ignore govet/printf format string comes from a vetted template
msg := fmt.Sprintf(tmpl, args...)

//golyze:ignore local/errcheck,staticcheck/SA4017 best-effort cleanup, see #123
os.Remove(tmp)
```

```go
//go:build linux

//golyze:ignore-file staticcheck/ST1003 names mirror the C API in libfoo.h
package foo
```

#### Why inline comments

- go vet and gopls have no suppression mechanism, and the Go team prefers fixing or removing an analyzer to annotating source (golang/go#50764). That position covers the official tools. Third-party linters keep their own comments (staticcheck's `//lint:ignore`), in the `//tool:directive` form Go reserves for tools: `go/ast` treats `//[a-z0-9]+:[a-z0-9]` as a directive, and gofmt moves directives to the end of a doc comment, so they stay out of documentation (checked with Go 1.27).
- Without inline comments, a false positive on one line could only be handled by turning the rule off for the whole file in `overrides`, which is weaker.
- golangci-lint considers its `//nolint` code frozen and plans to deprecate the directive (#6261, #6962). golyze does not honor `//nolint` or staticcheck's `//lint:ignore` (see [Comments of other tools](#comments-of-other-tools)).

#### Syntax

- `//golyze:ignore <rule-id>[,<rule-id>...] <reason>` and `//golyze:ignore-file <rule-id>[,<rule-id>...] <reason>`. The shared prefix lets one search (`golyze:ignore`) find every suppression. staticcheck's `lint:ignore` and `lint:file-ignore` need two.
- Rule IDs are required, separated by commas without spaces. There is no form that suppresses every rule, no wildcard, and no linter-wide form such as `staticcheck`. golangci-lint accepts a bare `//nolint`, `//nolint:all`, and linter names, each of which can cover many checks.
- The reason is the text after the first space following the rule IDs, and is optional. There is no separator such as `//` or `--`: the rule IDs are always present, so the boundary is clear. Go tools disagree on the separator anyway (`//nolint:x // reason`, `//lint:ignore X reason`, `#nosec G101 -- reason`).
- A mistake in a comment is a diagnostic of `golyze/invalid-suppression`, and the comment suppresses nothing:
  - a space after `//`, no rule ID, an empty one (`a/b,,c/d`), or another word that starts with `//golyze:ignore`, such as `//golyze:ignore-next-line`. golangci-lint's documentation calls `// nolint` invalid, but its code still honors it (checked with golangci-lint 2.16).
  - an unknown rule ID, with the nearest valid ID as a suggestion, as in the configuration. The exception for Go rules that are not built applies too (see [Errors and upgrades](#errors-and-upgrades)).
  - the ID of something that cannot be suppressed (see [Checks on suppressions](#checks-on-suppressions))
  - a comment on its own line with no code directly below it, `//golyze:ignore` above the `package` clause, and `//golyze:ignore-file` after it. A finding on a comment with no code below it, such as the last one of a block, therefore takes a `//golyze:ignore-file`, and the message says so
- `golyze/invalid-suppression` is always an `error`, and naming it in `.golyze.yaml` is a configuration error. It is a diagnostic (exit code 1), since exit code 2 would hide the other findings behind a mistake in one comment.
- A space after a comma in the list of rule IDs is a mistake too ([#423](https://github.com/golyze/golyze/issues/423)). It used to make the rest read as the reason: the rule after the space stayed reported next to a comment that names it, which an agent is likely to answer with a second comment.
- So is a `//golyze:ignore` with rule IDs behind another comment at the end of a line of code ([#487](https://github.com/golyze/golyze/issues/487)). In a comment on a line of its own, it is taken for prose about golyze.

#### Scope

Scope is counted in lines of the file as written, whatever `//line` directives say.

- A comment at the end of a line covers that line.
- A comment on its own line covers the code that starts on the next line, with all of its lines: the outermost declaration, spec, struct field, interface method, parameter, statement, `case` clause, element of a literal or argument list, or other expression that starts there.
  - The lines between the one with a block's opening brace and the one with its closing brace are left out, for function bodies, function literals, and the blocks of statements. For a `case` clause, these are the lines after the one with its colon. A comment above a function therefore covers its signature, and one above `defer func() { os.Remove(p) }()` covers the whole line.
  - Other comment lines may stand between the comment and the code, and are covered too. A blank line may not.
  - In a doc comment, it covers all lines of the doc comment, where `staticcheck/ST1020` reports. gofmt moves the directive to the end of the doc comment.
  - golangci-lint's `//nolint` on its own line covers the whole next node, so one comment above a function silences its whole body (checked with golangci-lint 2.16).
  - Covering only the next line, as staticcheck does, leaves diagnostics on later lines of a multi-line expression impossible to suppress. Ruff covers the logical line, and RuboCop's `disable-next` covers the next statement.
- `//golyze:ignore-file` covers the file. It must come before the `package` clause, blank lines in between or not, and is an error elsewhere. staticcheck accepts `//lint:file-ignore` anywhere in the file, where it is easy to miss. Before `package` it joins the package doc comment as a directive, so it does not show in documentation.
- There are no range comments (start and end). A range works as a small file-level exclusion, and Ruff warns about ranges left open (RUF104).
- `//golyze:ignore-file` is for the circumstances of one file. `overrides` is for a pattern across files.
- Comments in assembly files do not suppress; `ignores` and the baseline do. Reading them needs a second reader of comments and their scopes, for findings that only a few built-in rules make. Reconsider if a repository has to keep single findings in assembly that the baseline does not fit.

#### Checks on suppressions

The syntax above is fixed. What a suppression must contain is checked by rules, so a team can adjust it.

- `golyze/suppression-reason` requires a reason. Its `pattern` option can require a form, such as an issue reference. Without `pattern`, any non-empty reason passes.

  ```yaml
  rules:
    golyze/suppression-reason:
      level: error
      options:
        pattern: "(#\\d+|https://github\\.com/acme/)"
  ```

  Go tools disagree on what a reason looks like, so golyze does not fix one. ESLint checks descriptions in a separate rule (`eslint-comments/require-description`), and revive and gosec make reasons configurable.
- `golyze/unused-suppression` reports a rule ID that suppressed nothing.
  - Only rules at `warning` or `error` are judged. A rule that is `off` or `shadow` for the file, a package whose analysis was skipped, and a file in `ignores` are not. A rule that is `off` locally may be `error` in a CI configuration passed with `--config`, and removing its suppression would then fail CI. RuboCop does not judge cops that were not loaded, for the same reason.
  - A rule ID counts as used when it covers a diagnostic of its rule, also when another comment covers the same one, and in any variant of the package (with or without its tests) that holds the file. While the rule is on, each package's cache entry therefore keeps, for every rule ID in its files, whether it was used, and the run combines them.
  - With several builds, a suppression used in any build counts as used.
  - Suppressions also apply to `shadow` diagnostics and count as used. When the rule is raised to `error`, the suppressed places stay suppressed, and precision metrics count them as suppressed.
  - In a comment with several rule IDs, only the unused ones are reported, as with Rust's `#[expect]`.
  - `--fix` removes unused rule IDs as a safe fix, and the whole comment when none is left. They go in the first pass, so an ID that only the other fixes make unused stays until the next run: later, the changed files are in a temporary directory, where a rule that looks at paths can be silent.
- `golyze/suppression-reason` is an `error` in `golyze:recommended` ([#679](https://github.com/golyze/golyze/issues/679)): a reason takes the place of an approval, and existing comments without one can be recorded like other violations. `golyze/unused-suppression` is off by default, since a comment may be needed only under other build tags ([#77](https://github.com/golyze/golyze/issues/77)).
- Syntax errors and type errors cannot be suppressed, and neither can golyze's own rules about suppressions, except `golyze/foreign-suppression`. The errors are reported as `golyze/syntax` and `golyze/typecheck`, which `.golyze.yaml` cannot name; `golyze explain` describes them.
- Adding a rule at `shadow` changes neither the exit code nor the `text` output ([#160](https://github.com/golyze/golyze/issues/160)). Its suppressions are therefore not judged as unused, and the message of `golyze/foreign-suppression` does not name it.
- Like other diagnostics, these are not reported in generated files and files under `ignores`. In a package with syntax errors they wait until those are fixed, since the scopes depend on the syntax tree.
- Suppressions have no expiry date.
  - No linter surveyed (ESLint, Biome, Ruff, RuboCop, staticcheck, golangci-lint) expires suppression comments, and golangci-lint declined to add it (#6962).
  - A date that passes fails an unrelated change. eslint-plugin-unicorn's expiring TODO comments do not fail on pull requests by default for that reason. An agent facing an expired date would also just move the date.
  - `golyze/unused-suppression` catches suppressions whose cause is gone. A team that wants a deadline requires an issue reference with `pattern` and keeps the deadline in the issue.

#### Comments of other tools

- Only `//golyze:ignore` and `//golyze:ignore-file` suppress diagnostics of golyze's built-in rules. Two kinds of comment would leave agents and reviewers to know both, and the old one names linters, which hides more than was meant.
- **What reads a comment decides what golyze does with it** (2027-01-01, [#1382](https://github.com/golyze/golyze/issues/1382)):
  - golangci-lint reads `//nolint`, and staticcheck `//lint:ignore` and `//lint:file-ignore` with one of its checks, and each of them drops the diagnostics of any analyzer that it runs. golyze runs the analyzers in their place, so these comments hide nothing. `golyze/foreign-suppression` reports each, whether or not it stands at a diagnostic: an agent that writes `//nolint` out of habit is told in the same run what to write.
  - An analyzer reads `#nosec`, `//exhaustive:ignore`, `//revive:disable`, `//permit:` or `//lint:ignore nilerr` by itself, and does so as a Go rule too. golyze gets no diagnostic to report, and no sign that there was one. `golyze run` says nothing about such a comment, and `golyze run --new` lists each that a change adds, with the analyzer that it is for (`internal/suppress` holds the list). The line does not say whether the comment works. The option `allow` and the level of the rule do not change it.
  - contextcheck, errortype, ireturn and nilaway read a `//nolint` with their name by themselves. Such a comment is one of golangci-lint, unless the repository has a Go rule of that name. A comment that names both kinds, such as `//lint:ignore SA1019,nilerr`, is reported for the names of the first alone.
  - Comments that tell a linter what the code does or what to check, such as `//exhaustive:enforce` and `//bodyclose:handled`, are neither reported nor listed.
- Before, the rule reported the comments for analyzers as well, and called a comment removable without a condition. In 28 public repositories it did so for 205 comments other than `//nolint`: 168 for an analyzer, and 37 of staticcheck. Each was deleted by itself, and the linter that reads it ran before and after: 162 brought a diagnostic back in at least one of the configurations tried, and 112 did in a repository that runs that linter. Of 2,001 `//nolint` in 15 repositories, all deleted at once, 1,794 had a new diagnostic of golangci-lint at their line or the next. Decided against:
  - Saying nothing at all about them, also with `--new`: of 30 diagnostics that such comments hid in test cases, 29 left no trace.
  - Running the analyzer a second time without the comment, to say whether it works: 22 times the run time on fasthttp, and seldom a certain answer.
  - Taking the comments out of what the analyzers read: a fix then writes the changed text into the code, a rule that opens the files itself still sees the comments, and an upgrade makes old diagnostics appear.
- About the comments that `golyze/foreign-suppression` reports:
  - The message names the comment to write in that place, with the rules at `warning` or `error` that report where it covers and that the old one names. `//nolint:<name>` also names the Go rule `local/<name>`, since a repository that moves a linter to `golyze rule add` still has the comments for it ([#1078](https://github.com/golyze/golyze/issues/1078)). golyze goes by the name alone: it does not know which linter an analyzer with another name was. They are taken from the whole run, so one message is enough for them. A diagnostic about a comment of another tool, such as a missing period at a `//nolint`, is not among them: it is gone once the comment is replaced. `staticcheck/ST1000` stays, since without the comment it reports that the doc comment is missing. Diagnostics that only the old comment reached, such as those in the body of a function, are not in that comment: a `//golyze:ignore` belongs at their own lines. When a `//nolint` is only for such ones, the message names these lines. A comment that would go above the `package` clause is a `//golyze:ignore-file`.
  - With nothing to suppress, the message says so and names no comment to write ([#1234](https://github.com/golyze/golyze/issues/1234)). A comment to write with placeholders for the rule and the reason, as it had before, is invalid when pasted, and in three public repositories most comments got it. The message speaks of the errors and warnings of this run alone, since a rule that is `off` or at `shadow`, or another build, may report there. When rules could not run on the package, it does not say that the comment can go.
  - No message says that a comment can be removed without the condition that the repository runs no linter that reads it. golyze does not look for one: a configuration of golangci-lint can be left over, and a linter can run without one.
  - It is `error` in `golyze:recommended`, since a comment without effect misleads whoever reads it.
  - The option `allow` lists the comments to leave out, by their first word: `nolint` or `lint`. It is for repositories that run golangci-lint or staticcheck on the same code. It does not bring their effect back. Other words, such as `nosec`, are an error that says to remove them, since they name comments that the rule no longer reports.
  - `//golyze:ignore golyze/foreign-suppression` works, for a single comment that another tool needs.
  - Three places name the option `allow` for a repository that keeps the other linter (2026-12-26): `golyze baseline update`, when it records such comments, [Getting started](getting-started.md) and the skill `golyze`. Setting it stays the user's choice. Agents (Claude Sonnet, 8 runs each, on cobra) set it in 8 of 8 with the README, and proposed it in 8 of 8 with the skill or the line, which `golyze init` printed then.
  - Decided against: `golyze init` does not write the option when it finds a configuration of golangci-lint. A repository that moves away would have to remove it later, and nothing would say so. The message of the finding does not name it either: that changed nothing in 8 runs.
- There is no option to honor `//nolint` and `//lint:ignore`. A flag or an environment variable would let whoever runs golyze turn them on again.
- `nolintlint/directive` was a rule about `//nolint` and is gone. `golyze/unused-suppression` and `golyze/suppression-reason` are about golyze's own comments.

#### New suppressions and weakened configuration

- `golyze run --new` lists each `//golyze:ignore` and each [comment for an analyzer](#comments-of-other-tools) that a change added, and each thing that makes golyze check less ([Tooling](#tooling)), after the findings. Neither fails the run ([#678](https://github.com/golyze/golyze/issues/678)).
- Until [#679](https://github.com/golyze/golyze/issues/679), three rules failed the run until a file with an approval was committed. [The record of existing violations](#the-record-of-existing-violations-2026-12-26) says why they went away and what is given up.
- The rules about suppressions (`golyze/suppression-reason`, `golyze/unused-suppression`) cannot be suppressed inline.

### Baseline

#### The record of existing violations (2026-12-26)

Built in [#678](https://github.com/golyze/golyze/issues/678) (the list of `--new`), [#679](https://github.com/golyze/golyze/issues/679) (the end of approvals) and [#680](https://github.com/golyze/golyze/issues/680) (the record and its commands).

**Purpose.** In a large repository with several teams, old violations cannot all be fixed at once. A `go.vet` file fails `go test` on every finding, so an analyzer cannot be turned on before the code is clean. The record lets it work from the first day. Once a rule has nothing left, moving it to `go.vet` is a matter of taste.

**Decisions**

- **A violation in code that the change wrote cannot be recorded.** It is fixed, or gets a comment with a reason. Of 2,592 changes to the ESLint and Oxlint records of 206 public repositories, 61 raised the numbers together with source changes alone. In 3 of 6 that were read, new code had been recorded.
- **One command, `golyze baseline update`, makes the record match the code.** Since it refuses new violations, an agent can run it without asking.
  - New means that the code before the change did not have the violation, and that the change wrote or edited its declaration. The first half alone is wrong: 45 of 1,909 violations that commits added were on lines that the commit did not write, mostly because something became deprecated. Such a finding can be recorded.
  - Counting is not enough either: in a prototype that compared numbers, one violation fixed in a file made room for a new one.
  - Code that is moved and rewritten in one change counts as new. In a prototype, that happened in 3 of 26 commits that only moved violations by their messages.
  - Code that a change brings back together with its entries is [not new](#code-that-a-change-brings-back).
- **One file per rule**, `.golyze/baseline/<rule ID>.yaml`. Two branches that turn on different rules merge, and a finished rule is a file that is gone.
- **The pull request that fixes a violation lowers the record.** Forgetting it fails nothing, and `golyze run --new` still reports a violation that comes back, unless [its old code](#code-that-a-change-brings-back) does. The command touches only what the change touched. *This may be looked at again.*
- **`golyze baseline` lists what is left** per rule, and per directory for one rule. Teams of `CODEOWNERS` are not read: one directory often has several. After the list, it tells what the record has and the code does not, from the same code as `golyze run` ([#1384](https://github.com/golyze/golyze/issues/1384)): after a rename, `no recorded violations` hid findings that are left.
- **There are no approvals.** `golyze approve`, `golyze/new-suppression`, `golyze/weakened-config` and `golyze/missing-baseline` went away. Of 120 commits in 40 public Go repositories that added a suppression comment, 100 had a legitimate reason, and an approval stops all of them. No other linter was found that asks for one.

**What is given up**

- An approval deters. Of Claude runs that were told to hurry, 5 of 6 suppressed a difficult finding without approvals, and 0 of 6 with them, although 3 of those did not finish.
- Where nobody reviews, nobody reads what `--new` lists. golyze does not promise to protect a change that is merged without a review.
- After a new violation was pushed to the default branch, `golyze baseline update` can record it.

**Measurements.** 1,347 commits of temporal, cli and spicedb were linted with 16 rules, and the records replayed.

- Entries are per declaration and not per file. More commits fail that way although their messages show nothing new (26 instead of 10, of which 6 did contain new code), but a new finding has fewer old ones beside it (761 instead of 3,060). Those made agents turn vet off (see [Repository rules next to go.vet files](#repository-rules-next-to-govet-files-2026-12-22)), and one command repairs a rename.
- 77 commits (5.7%) edit the record. 2 conflict on branches that are 9 merges old, and 12 on ones that are 90 merges old. A job on the default branch that lowers the numbers instead has 12 conflicts as well, and needs a token that can write. The repositories get two to eight commits a day, so the conflicts of a larger one are an estimate.
- 16 of 16 agent runs were right with both sets of commands. The refusal rests on what people did, not on what agents did.

**Rejected**

- **ESLint's form**, one file with counts per file and rule: every fix has to edit it, and recording again accepts new violations.
- **No record, only `--new`**: a run over the whole module keeps failing on old violations, and a checkout without history cannot run it.
- **The commands of before, `golyze baseline record`, `move` and `compact`, refusing only in `record`**: their files with random names avoid conflicts for few pull requests, and hide which rules are finished.
- **Comparing with the merge base alone**, without a committed record. On a branch that agents push to directly, a committed violation stops being new with the next push.
- **`merge=union` and custom merge drivers** for conflicts. GitHub does not document support for them, and users report that it ignores them (community discussion #9288).

#### The files

```text
.golyze/                      at the module root
  baseline/<rule ID>.yaml     the recorded violations of a rule
  feedback/<random id>.yaml   one file per judgment of a finding; not part of the baseline
```

```yaml
# .golyze/baseline/staticcheck/SA4006.yaml
"internal/db:(*Client).Close@client.go": 2
"internal/db:init@client.go": 1
"internal/db [test]:TestOpen@client_test.go": 1
```

- **An entry** is a package directory, a declaration and its file, with the number of violations. Entries are sorted, one a line, so that a change is easy to review. A name of more than 1,024 characters takes two lines, with a `?` in front, since YAML does not read such a key on one. golyze reads what it is about to write, and writes nothing that it could not read again.
  - The directory is the one from the module root, and `.` for the root package. ` [test]` marks the external test package, since Go's own `internal/db_test` could also be a directory.
  - Declared names are written as in the source, without type parameters of receivers. A declaration of several names goes by the first. In a group, a comment at the end of a line counts for the declaration that ends there ([#1089](https://github.com/golyze/golyze/issues/1089)): by the first name of the group, a removed comment made room for a new one on another line. Rejected: reading an old entry for the new name, which keeps that room.
  - `@<file>` names the file of the declaration. A finding outside a declaration has only `@<file>`, and one in `go.mod` has `@go.mod`.
    - Files that never build together can declare the same name, and shared a number until [#1096](https://github.com/golyze/golyze/issues/1096), so a new violation in the file with fewer passed.
    - The price is that an entry goes stale when its function or file moves. `golyze baseline update` takes the number along, and a run that fails because of it names the command.
    - Rejected: the file only for names that several files declare, since adding a file for another system would change the entries of the first one; an entry for each build, which records most violations once per build; and the build constraint in place of the file, which changes with every edit of it.
    - The name has composed letters (Unicode NFC), whatever form the disk lists. macOS can list a name decomposed that git has composed, and a record from there did not apply on Linux ([#1376](https://github.com/golyze/golyze/issues/1376)). Two files that differ only in this share an entry. Rejected: the name that git has, which every run would have to ask git for.
    - An entry without a file, from an older golyze, allows nothing, and `golyze run` names the command. Rejected: reading it for every file, which keeps the shared number.
  - Neither line numbers nor message text are recorded: edits elsewhere would invalidate the first, and golyze rewrites messages when it ports rules.
- **A number** is from 1 to 1,000,000. What golyze cannot read is an error (exit code 2), and so is a record of an older golyze: the message says which directories to delete.
- **Judgments and commands** write an entry with its rule, as in `internal/db:TestOpen:staticcheck/SA4006`. They name the file only where the declaration does not say enough, for `init`, `_` and what is in none.
- **What golyze prints or writes cannot be steered by the files**, which come with any pull request. A symbolic link in them is an error, and so is an entry with control characters. A line that names a declaration that is gone is printed only for names without spaces and shell syntax.

#### How the record is compared

- When an entry is above its number, all of its diagnostics are shown: a run without git cannot tell the new one. `--new` can.
- `error` and `warning` findings count, and the entry does not say which level they had. `shadow` findings, syntax errors and type errors are never recorded or hidden.
- [Related information](#output) of a Go rule on the line of its finding counts too, although golyze does not show it. That of a built-in rule does not.
- With a file as the target, the numbers of its whole package count, and only the findings in the file are reported.
- A diagnostic above the record names `golyze baseline update` only when a declaration with recorded violations of its rule is gone from its file, or its entry has no file. The hint can be wrong, and following it does no harm, since the command refuses new code. The command starts with the settings of the build that the file needs ([#1144](https://github.com/golyze/golyze/issues/1144)), and with `GOWORK` and the flags of `GOFLAGS` that choose the code, as the run had them. So does the command that lists the findings of a file that git ignores. Without them, either can check other code and pass.
  - A declaration in a file that git tracks and a sparse checkout leaves out is not gone ([#1218](https://github.com/golyze/golyze/issues/1218)). A run that asked git this records the index file, so that the next one notices a switch that removes the file ([#1273](https://github.com/golyze/golyze/issues/1273)). Rejected: to ask git in every run, which more than doubled the time of one without changes.
  - When there is a repository and git does not answer, as it refuses one that belongs to another user, a file that is not there counts as left out, and `golyze baseline update` keeps its numbers and says so. Rejected: exit 2 with nothing written, since the numbers of the files that are there can still be lowered.
- **A number that is too high** lets a new violation pass until it is lowered. Two pull requests can leave one without a conflict, when one turns a rule on and the other fixes a violation of it.
  - `golyze baseline update` lowers a number in code that the change did not touch to the larger of the record at the base and the code, so that pull requests do not edit unrelated entries. The last line says how many violations of such code are gone ([#1039](https://github.com/golyze/golyze/issues/1039)).
  - `golyze run` names the command for those only when no Go file differs from the base. Elsewhere the line could not be cleared, and an agent might edit the record by hand.
- **A conflict in the record is resolved by `golyze baseline update`** ([#1040](https://github.com/golyze/golyze/issues/1040)). It takes the record at the base for the files in conflict, with the IDs that rules have now, and applies the change to it. In a prototype on 25 merges and rebases, this gave a right record in all 25. Telling the user which side to take led to the wrong one, since it differs between a merge and a rebase.
  - It does not write the index, and prints the `git add` instead.
  - With targets or `--rules` it refuses: the other entries would go back to the numbers of the base.

#### What counts as new code

Two halves decide it: the comparison of `--new` finds the violations that the code before the change did not have, and the text of declarations tells whether the change wrote the code.

- **In another declaration, a violation counts as the old one only when the text of its line is the same.** Otherwise one that was fixed would make up for one that was added in another function of the file. Within a declaration, the rule and message are enough.
- **A declaration is renamed or moved** when it is gone and a new one has the same text apart from the name, or more than half of its lines. Its old name in messages and lines is taken for the new one.
  - A message can also have what the rule makes of the name, such as the better one that `staticcheck/ST1003` suggests. So what is left is compared by the rule and the text of the line ([#1211](https://github.com/golyze/golyze/issues/1211)). Rejected: finding the forms of a name in messages, since each rule has its own.
  - A new name is an edit for what is still left: of the whole declaration that has it, since a method that became `String` can have a finding on another line, and elsewhere of the line with the name.
- **A declaration counts as edited** when its text differs, without the space around lines. One that only moved within its package is not. A copy in a file for another system is new code.
- **In a package that did not type-check before the change**, golyze has only the text of declarations. A violation above the record in a declaration that the change wrote or edited, in a file that was there before, makes `golyze baseline update` write nothing and exit 2 ([#845](https://github.com/golyze/golyze/issues/845)). Rejected: refusing every new record in such a package, which would stop turning a rule on or renaming a function while a test does not type-check at the base.
- **While a merge is in progress**, the base is `git merge-base <default> HEAD MERGE_HEAD`, the one of the merge commit. What either side has from the default branch would otherwise look like the change's own.
- **During a cherry-pick**, `golyze baseline update` compares with `HEAD` ([#1092](https://github.com/golyze/golyze/issues/1092)), since the branch that takes the commit is often not the default one. In a rebase `HEAD` has a part of the change, so it stays with the merge base.
- **What commits of the change recorded** is not refused again: a release branch never merges, so its own findings would stay new code for good ([#1092](https://github.com/golyze/golyze/issues/1092)). That holds for code that is as it was in the last commit that changed the record of the rule. While a merge is in progress, the commits of each side count, as they do after the merge commit. In a rebase, those up to the commit that it stopped at count too. The old findings of an entry are taken off its number first, since an update records them also when it refuses a new one beside them. The price: when an upgrade finds one more old violation in such a declaration, the one that the branch had recorded is refused once, until `--base` records it again. An entry that is not committed is taken out, and the output says how to keep it ([#1149](https://github.com/golyze/golyze/issues/1149)). Rejected: keeping it, since golyze cannot tell it from a number that was raised by hand.
- **A refusal names the revision** that it was measured from, and one line per run names `--base` ([#1093](https://github.com/golyze/golyze/issues/1093)): on a release branch, the change at hand may have written none of what is refused. It asks for the commit that the change started from, since a later one would record the change's own violations.
- **Without a remote**, `golyze baseline update` compares with `HEAD`. `--new` stays an error there: it would say nothing about committed code.

#### Code that a change brings back

The revert of a fix has to be possible in a hurry, and the violations in it were accepted before. So a finding in code that the change wrote is not new when the baseline of the working tree has room for it, and a commit had the declaration with the same text and a baseline with at least the present number for it ([#1117](https://github.com/golyze/golyze/issues/1117)). `golyze run --new` and `golyze baseline update` share the decision.

- **Only states of the branch count**: the reference of the comparison and its first parents. Otherwise a pull request could add a violation with an entry in one commit and take both out in the next, and a later one could bring them back. With rebase merges this way is open. It is accepted: it takes two pull requests, and the first one shows the entry.
- **It does not matter whether the fix lowered the record.** Another violation in the room that the fix left is reported.
- **The output names the commit** that had the code, and the one that changed it. Old code that is typed again passes too, and a reviewer can tell from the commits whether it was meant as a revert.
- **The history is read only for a finding that would fail and has an entry.** When no commit has the code, that took 0.6 to 1.3 seconds in kubernetes. What is missing in the clone is not fetched, since git would fetch one object at a time; stderr says so.
- **When the revert does not bring back the entry, the user writes it.** That is so after a conflict in the record, and when a later update took the entry out ([#1216](https://github.com/golyze/golyze/issues/1216)). The command refuses the finding, and says which line to write when a commit had the code with that entry. It does not write the line itself, since nothing shows whether the change is a revert.
- A declaration that was edited since, and a file, package or rule that got another name since, are not followed. The way for them is an override in one pull request that the next one removes.
- Rejected: accepting any entry that the change writes, with which a new violation passes; an option or a comment that names the commit, which has to be found out while the revert is urgent; and only documenting the way with two pull requests.

#### What an update leaves alone

- A finding whose file is in no main module of the run, as where a Go rule reports in the standard library, has no record to go into. The command writes the rest, lists it with why and exits with 1 ([#831](https://github.com/golyze/golyze/issues/831), [#852](https://github.com/golyze/golyze/issues/852)). Rejected: a new form of record entry for such a file.
- It shrinks only what the run could see. Entries stay as they are for a rule that is `off` or whose premise does not hold, a package that does not type-check or imports one that does not, and a declaration in a file that the build, `ignores` or its `Code generated` header leaves out. A declaration that is not in the file of its entry is gone.
  - The one exception is `--drop-off-rules`, for an override that is meant to stay ([#747](https://github.com/golyze/golyze/issues/747)). It drops the entries whose rule the configuration of their file turns `off`, whatever the build, and keeps those of a rule at `shadow` or without its premise, of `ignores`, and of a package with a file that does not parse. `golyze baseline` counts what it drops as `(off)`, and as `(ignored)` what removing a line of `ignores` would bring back. Rejected: reaching only rules that an override turns off; a rule ID as the flag's argument; dropping the entries of `ignores` where the rule is on; and keeping those of generated files and of other builds, which no run reports while the override stands.
  - A file of a rule that this golyze does not have stays too ([#1101](https://github.com/golyze/golyze/issues/1101)). In a team with mixed versions, the older golyze cannot tell it from a rule that was removed. The output names the version and the file, and somebody who knows deletes it. The rules under `local/` are in the same commit as the record, so the entries of one that does not exist go. Rejected: dropping the file with a message, which loses the record before anybody has read it.
  - A directory with a `go.mod` of its own is not in the module, so its entries go ([#1085](https://github.com/golyze/golyze/issues/1085)).
  - A violation at `shadow` still counts as there, so lowering a rule for a while does not lose its entries. `golyze/unused-suppression` keeps those of a rule that is `off` or `shadow`.
  - A violation that only another build finds, in a file that both builds have, is lowered away. So `golyze run` does not name the command alone for such an entry, but says that another build can still have the finding, with the setting of one ([#1223](https://github.com/golyze/golyze/issues/1223)). Rejected: noting in the record which build an entry is from (see [#1096](https://github.com/golyze/golyze/issues/1096)); and leaving the line out, since a fixed finding would then stay recorded and make room for a new one.
- When an analyzer fails, or a file of the record changed during the run, it writes nothing. The files are changed all or not at all.
- `golyze rule rename` gives the file of the rule its new name. When another configuration has a rule of its own with the ID, only the entries that the renamed one applies to move.

#### Upgrades and rule changes

- The pull request that upgrades golyze, or that raises a rule, records the violations it adds with `golyze baseline update`. The reviewer sees the files of the rules that found more.
- In a merge queue, a pull request ahead of it that adds a violation of the new rule makes it fail, and it is retried. Only the upgrade waits; unrelated pull requests are not blocked.
- `golyze:recommended` changes only in a release that raises the minor version (from 0.1.0 on), and the release notes list the rules that came and went. The violations of a new rule go into the baseline with one command, and `--new` reports none of them.
  - Versioned presets (`golyze:recommended@1`) were rejected: golyze would keep every old list, and many repositories would stay on one. So was adding a rule as `shadow` first, since somebody has to decide for each rule when it becomes an `error`, and tell users again.
- A rule that an upgrade takes out of a preset is no weakened configuration: nobody edited `.golyze.yaml`, and the upgrade is reviewed on its own. `golyze run --new` reads both configurations with the presets of the installed golyze.

#### What the record guarantees

- A person or an agent can still write a higher number into a file by hand. It shows in the diff, and `golyze run --new` reports a violation in new code all the same. Only for [code that the branch had with that number](#code-that-a-change-brings-back) does the number count.
- Enforcement comes from the hosting platform: a required code-owner review of `.golyze/`, which the author of a pull request cannot give. Without it, a person reads the diff. The documentation does not call that enforcement.

### Command line

golyze is a set of subcommands, and `golyze run` lints. `run` and `config` have the names that golangci-lint v2 gave them, since many people know those. The decisions below are provisional. Open items are listed under [Open questions and risks](#open-questions-and-risks). [Command line](cli.md) lists the commands. Of those for [measuring a rule](#measuring-a-rule), `golyze rule sample`, `golyze rule stats`, `golyze rule demote` and `golyze feedback` exist.

#### Command names

- `golyze run` lints. `golyze` with no arguments prints help.
  - Of about 40 linters surveyed, only golangci-lint uses `run` for linting. Elsewhere `run` executes a program (`go run`, `cargo run`).
  - `check` is more common (Ruff, Biome, Trunk, qlty), but it means different things across tools: lint, format, and more (Biome), a type check (`cargo check`, ty), or a format check (dprint).
  - golangci-lint v2's `run` already runs both linters and formatters. `run` keeps its meaning if golyze adds formatters, and a user who switches changes one word in Makefiles and CI.
  - Asked with no instructions how to run golyze (27 runs across three Claude models), agents typed `golyze run` 15 times, `golyze <pattern>` 8 times, `golyze check` 4 times, and `golyze lint` never. The guess followed how golyze was described: described as inspired by Ruff and Oxlint, one model switched to `check`.
- `golyze check`, `golyze lint`, and `golyze <pattern>` with a path-like argument fail with an error that points to `golyze run`. They are not aliases: one name per operation keeps documentation and agent instructions consistent, and the error costs a wrong guess one extra call.
- `golyze rule list` lists the rules ([#379](https://github.com/golyze/golyze/issues/379)). It was `golyze rules`, the only command that was a plural noun without a verb, next to `golyze skill list` and one letter from `golyze rule`.
  - `golyze rules` fails with an error that points to `golyze rule list`, as `golyze check` does to `golyze run`. Without help, models typed `golyze rules` in 18 of 240 answers and `golyze rule list` in none, so a guess costs one extra call.
  - `golyze rule` is not only for the repository's own rules: `golyze rule demote` lowers built-in ones too.
- The top-level `run` means linting with the configuration. A future ad-hoc pattern mode, like `ast-grep run`, belongs under `golyze rule`.
- Linting is not the bare binary's default, as it is in Oxlint and ESLint. A mistyped subcommand would turn into a package lookup, and Ruff deprecated its bare `ruff <path>` form in 2024, once it had several subcommands.

#### Targets

- A target is a path, with or without `./`: a file, a directory, or a directory with `/...` for all below it. An import path of the module works where no such path exists. This holds for every command that takes targets ([#309](https://github.com/golyze/golyze/issues/309)). Targets were Go package patterns before, so `golyze run internal/...` linted the packages of that name in the standard library.
  - The cost is that a directory hides an import path, or a name such as `work`, that worked before. When the directory has no packages, the error names the path to use instead.
  - Rejected: every target is a path, as in golangci-lint. Findings, `go list` and `go test` name packages by import path.
- Without targets, a command covers the module that the current directory is in, and at the root of a `go.work` workspace without a `go.mod` all of its modules. No flag changes that. What `--fix` writes and `golyze baseline update` records is never more than that scope.
  - Rejected: the current directory and below, as in golangci-lint. `golyze run --new` would pass although the change has findings elsewhere: from one of the edited directories, 76 of 150 such runs reported nothing. A conflict in the record also needs the whole module.
  - Rejected: all modules of a workspace, wherever golyze runs in it. In a module that `go.work` leaves out, it would lint the others and pass.
  - The cost is that `golyze run --fix` below the root also changes files elsewhere. Of 84 answers that agents gave from the flags alone, 71 took the current directory for the scope, so `--help` states the rule.
  - In a directory without a module and a workspace, `golyze run` fails and names the command for the nearest modules below ([#1222](https://github.com/golyze/golyze/issues/1222)). Rejected: linting those modules, since each needs a run of its own without a `go.work`.
- Outside the source tree of the go command, the standard library is no target ([#393](https://github.com/golyze/golyze/issues/393)), since nobody can fix findings there. The usage error says how to lint it on purpose, by a path into the installation: of 8 agents that were to try a rule on `net/http`, all got there with it. `all` and `...` are refused also where they mean only the module, since a setting of the go command would change that.
  - Rejected: a flag such as `--allow-stdlib`, which an agent can add to get past the error, and accepting `std` alone, which allows the whole library and refuses the one package that a rule crashed on. So was leaving the standard library out of `all`: what remains are the dependencies, whose findings the user cannot fix either.
- Where the file system ignores letter case, golyze takes the working directory, targets and configuration files by the names that the disk lists ([#956](https://github.com/golyze/golyze/issues/956)). Where git has another name, that one counts for comparing a change ([#1007](https://github.com/golyze/golyze/issues/1007)).
- For a file, golyze loads and type-checks the file's whole package and reports diagnostics for that file only. golangci-lint, staticcheck, and `go vet` load a lone file as a package of its own, so symbols from the other files are undefined (golangci-lint issue #1574). Problems that an edit causes elsewhere are not shown; `golyze run --new` reports them.
- A named file that golyze does not lint, such as a `README.md`, an ignored or generated one, or one that the build leaves out, does not fail the run, so a hook can pass every edited file. When nothing is left to lint, the last line says why ([#316](https://github.com/golyze/golyze/issues/316)).
  - Rejected: exit code 2 when nothing is left. With an edit hook on a `README.md`, an agent reported an error of the hook after a correct edit in 3 of 3 runs, and in none of 3 with exit code 0.
  - A usage error is a path that does not exist or has no packages, a file that go cannot load from the current module, and a named directory whose Go files the build all leaves out ([#957](https://github.com/golyze/golyze/issues/957)).
  - Type and syntax errors elsewhere in a named file's package are reported too, since the package's analyzers are skipped.
- A module below the current one is not linted. The last line of the run names it, and the exit code does not change ([#316](https://github.com/golyze/golyze/issues/316)). Without the line, all agents that were asked said that such a repository passes lint; with it, all named the module.
  - Named are the modules in directories that a `...` target would cover without their `go.mod`, those inside another nested module too ([#973](https://github.com/golyze/golyze/issues/973)). Of more than three, the line has the number and the first three.
  - The target `work` names the modules below the directory of the `go.work` that it does not use ([#1225](https://github.com/golyze/golyze/issues/1225)), but does not look into `node_modules` or other repositories.
  - With `--new`, the line names all modules that the change has a file in, first ([#1227](https://github.com/golyze/golyze/issues/1227)).
  - Rejected: exit code 2. A run at the root could then never pass, and of 135 repositories, 67 have more than one `go.mod` outside `testdata`.
- A directory whose name cannot be in an import path, such as `a b`, is not linted, because go cannot import its package ([#357](https://github.com/golyze/golyze/issues/357)). A target that names it is a usage error. For a `...` target above it, the last line names it, so that a run works with `node_modules/@s/x` in the module.
- `golyze run --rules <ID>` ([#378](https://github.com/golyze/golyze/issues/378)) reports and fixes only what the named rules find. The last line names the rules, so that such a run is not taken for one of all rules. All rules still run, so a comment of another rule is not taken for unused. It turns no rule on: an unknown ID, or a rule that is off for every linted file, exits with 2. Syntax and type errors are reported all the same.
- Each file uses its nearest configuration, as described under [Lookup](#lookup).

#### Exit codes

[Exit codes](cli.md#exit-codes) lists them. All commands use the same three codes: 0 is done, 1 is a fault in what was checked, 2 is that golyze could not do what it was asked. No flag changes what an exit code means.

- There is no code of its own for code that could not be analyzed ([#315](https://github.com/golyze/golyze/issues/315)), since the line between that and wrong usage did not hold. A run that lints only part of the code exits with 2 even with `error` diagnostics. Packages with a type error or a failure of cgo are the exception: golyze reports them as findings, so the run exits with 1.
- `--deny-warnings` makes warnings fail, as in Oxlint ([#99](https://github.com/golyze/golyze/issues/99)). `warning` stays a level for introducing a rule gradually.

**Code that does not compile**

- Syntax and type errors in the linted code are problems that the agent fixes, so they are exit code 1. golyze reports them first, and the last line names the packages that were not analyzed ([#514](https://github.com/golyze/golyze/issues/514)).
- No run passes on a package that it did not analyze. A package that imports one with a syntax error gets a finding at its import when the targets or `ignores` leave out the package that has the error ([#958](https://github.com/golyze/golyze/issues/958), [#1037](https://github.com/golyze/golyze/issues/1037)). Without `--new`, a package that was not analyzed and has no error to show for it fails the run with a finding that says that this is a bug in golyze ([#766](https://github.com/golyze/golyze/issues/766), [#979](https://github.com/golyze/golyze/issues/979)).
- A package that uses what another one declares with a type that does not exist is skipped too, and golyze reports the first such use. It leaves out the errors of go/types in code that uses the type, which can be about correct code, and keeps the others ([#650](https://github.com/golyze/golyze/issues/650)). Rejected: skipping every package that imports one with type errors, as `go vet` does, which hides the findings of most of a module while a central package is being edited.
- Code that needs a newer Go than golyze was built with ends the run with exit code 2 and no findings ([#741](https://github.com/golyze/golyze/issues/741), [#847](https://github.com/golyze/golyze/issues/847)), since `golyze/typecheck` sent agents to lower the `go` line. A newer toolchain alone does not. When the go command cannot get that Go, it lists nothing, and golyze reads the `go` lines of the modules itself. Rejected: only passing on what go says, since the run fails again once that Go is installed, and going by the version in it, which can be that of a `go.work` whose modules golyze can read. With Go rules, the message names the `go` line of the rules ([#1244](https://github.com/golyze/golyze/issues/1244)). Rejected: building the rules with the Go that the module selects, since each `toolchain` line would then need a build of its own.
- A failure of cgo on a package is reported like a type error, with the message of the C compiler or the cgo tool ([#119](https://github.com/golyze/golyze/issues/119)), and so is a refused flag or a `pkg-config --cflags` that fails ([#364](https://github.com/golyze/golyze/issues/364)). A package that needs what cgo would have made is not analyzed, and golyze repeats the reason there. What does not keep the Go code from being checked, such as an error in a C file or of the linker, is not reported, except for a package that is left to the go command alone. With `CGO_ENABLED=0`, files that import "C" are out of the build. Rejected: ending the run. The finding cannot be suppressed or recorded, so the run fails until it is fixed.
- An import cycle is a type error at each import of the cycle, in the packages that the targets match ([#340](https://github.com/golyze/golyze/issues/340)). The go command names one package, and which one depends on the targets. Of cycles that share an import golyze reports the shortest. When no target is on the cycle, the error is at the imports that lead to it.
- What the go command refuses to build is a type error in its words ([#416](https://github.com/golyze/golyze/issues/416)), such as an import that go has no file of, the import of an internal package, or a `//go:embed` pattern without a file. When the types are complete, the package is analyzed all the same.
  - golyze keeps every error that `go list` has for a target, also one that it does not know or that has no position ([#1366](https://github.com/golyze/golyze/issues/1366), [#1374](https://github.com/golyze/golyze/issues/1374)). It leaves out only those that it finds itself and reports at a better place. The run ends with exit code 2 when go gives no directory for the package, as for one in a module named `mod`, since there is nothing to lint and no file to report at. Rejected: a list of the errors to report, since each one that was missing made a run pass on code that does not build.
  - Such an error of a package outside the targets that a target needs is at the imports that lead to it ([#1370](https://github.com/golyze/golyze/issues/1370)), like a syntax error, since `go build` of the target fails. The importer is analyzed all the same when its types are complete. The tests of such a package are not read, so golyze does not see that go refuses it for the package name in a test file.
  - A type error of a package outside the targets is at these imports as well, and the importer is analyzed. Before, golyze passed on code that `go build` refuses, when the importer used nothing that the error left without a type. The cache keeps no such package, nor one that leads to it, since whether it passes the error on depends on the targets; one in the module cache is never a target, and is kept unless it passes an error on. In the targets, the error is not passed on: the importers of a package that is being edited would all be checked again with every error. `--new=REV ./a` therefore misses one in another package of the module.
  - A `//go:embed` pattern without a file fails the run also when a build step has yet to write the file, as `go build` does, and no comment suppresses it. A placeholder file or a build tag avoids it. Reconsider with a rule of its own, which can be suppressed, if repositories turn up that can use neither.
- What only the compiler, `go build` or `go test` refuses is a type error too, as far as a change of ordinary code or an upgrade of Go runs into it: `//go:embed`, `//go:linkname` and `//go:debug` directives, functions without a body, Go assembly beside cgo, and the signatures of tests and a second `TestMain` ([#1013](https://github.com/golyze/golyze/issues/1013), [#1014](https://github.com/golyze/golyze/issues/1014)). Running the compiler would find all of it, but takes the time of a build.
- An error of go/types that names several places, such as `F redeclared in this block`, is one finding at the first of them ([#975](https://github.com/golyze/golyze/issues/975)).
- An error in the imports of a file is the only error of its package, apart from other syntax errors, other imports that fail and a failure of cgo ([#479](https://github.com/golyze/golyze/issues/479)). go then lists none of the file's imports, so the other type errors can be false, and nothing tells which are.

**Go rules**

- A finding without a position, or in a file that is neither a Go or assembly file nor `go.mod`, ends a run with exit code 2 that names the rule, at `warning` and `error` ([#408](https://github.com/golyze/golyze/issues/408)). It can be neither suppressed nor recorded, and dropping it would make the code look clean. At `shadow` only `golyze rule sample` and `golyze rule stats` name the rule. Rejected: exit code 2 at `shadow`, as for a rule that panics, since here every other result is whole. Reconsider with a warning in `golyze run` if rules are raised without looking at either command and then break runs.

#### Fixes

**Which fixes are applied**

- `--fix` applies safe fixes. `--fix-suggestions` also applies fixes that may change behavior. Fixes with placeholders are never applied. Which fixes are safe is decided per rule, and `.golyze.yaml` can change it ([#81](https://github.com/golyze/golyze/issues/81)).
  - A built-in rule's fixes are suggestions unless `safeFixes` in `internal/linters/fixes.go` names them. A rule outside `modernize` joins the list when its fixes change nothing a program does, error texts included, and delete no comments but those that suppress nothing.
  - The `modernize` rules that `go fix` runs by default are safe, except those known to change a result, output or what `go vet` reports in code that nobody wrote to show it ([#911](https://github.com/golyze/golyze/issues/911)), such as `atomictypes` and `waitgroupgo`. Rejected: that they change nothing a program does, since several differ in code written to show it, such as a NaN. `modernize/slicesbackward` is left out, because its fix changes what a loop does when the body changes the slice ([#473](https://github.com/golyze/golyze/issues/473)).
  - Where the code itself shows that a `modernize` fix would change what it does, such as `d = min(a, n-d)` for an `n-d` that is about the new `d`, the finding is not reported (`internal/linters/modernizemeaning.go`), though `go fix` makes the change. Rejected: the rule as a suggestion, since the finding asks for the same change, and the rest of its fixes are right.
  - The fix of `modernize/plusbuild` deletes all `// +build` lines beside a `//go:build` line (`internal/linters/plusbuild.go`), where that of `go fix` deletes the first. Formatting puts a single one back, and `go vet` rejects the lines that are left.
  - Where the finding of another rule is right but its fix changes what the code does, golyze corrects the fix (`internal/linters/fixmeaning.go`), or offers none when the code does not show that it is right: `govet/inline` and `staticcheck/QF1005` get the parentheses that the place needs, `staticcheck/QF1006` keeps how a comparison with NaN goes, and `staticcheck/S1030` has a fix only for a buffer that nothing uses afterwards.
  - The fixes of the repository's own rules are suggestions, and the key `fix` of a rule's value changes that.
- A fix that golyze does not apply because of what it edits, such as a file of another package, keeps the reason, and a run that asks for it prints it ([#411](https://github.com/golyze/golyze/issues/411), [#526](https://github.com/golyze/golyze/issues/526)).
- The fix of `govet/fieldalignment` is left out where a literal without field names could give its values to other fields, and for a struct with only exported fields that another package can name ([#1217](https://github.com/golyze/golyze/issues/1217)): the code can compile with the values swapped. Rejected: adding field names to the literals, which can be in files that golyze does not write.
- A fix that deletes a comment with the code is applied, and a line gives the comment ([#476](https://github.com/golyze/golyze/issues/476)), unless the finding is about it ([#738](https://github.com/golyze/golyze/issues/738)). Leaving such fixes out would keep most rewrites of a loop from real code.
- Of fixes whose edits overlap or touch, one is applied, and the others are left for the next pass.

**Passes**

- A run lints again after each pass, ten times at most, and writes the files once at the end. `--fix` and `--diff` share all of it.
  - The new text of a pass is in real files, in a temporary directory, which take the place of the originals in the package graph. An overlay for the parser alone is not enough: linters and Go rules open files themselves. A copy of the module would have every package analyzed again.
  - A run can take any such text, also that of an editor's unsaved files ([#297](https://github.com/golyze/golyze/issues/297)). A file that is in no package of the run fails a pass of `--fix`, since nothing would check it; an editor can ask for a run that leaves it out.
  - Each pass is a golyze process of its own, because linters keep state for the whole process.
  - Fixes can undo each other ([#418](https://github.com/golyze/golyze/issues/418)). A run ends when a pass leads to text that it had before, and keeps the text with the fewest fixes.
  - A fix is listed as fixed when the text at the end has it. golyze follows the place of each edit through the passes.
- Code that stopped type-checking is never written. After each pass, golyze looks at the linted packages that type-checked before.
  - A fix after which a file imports a package twice is left out ([#848](https://github.com/golyze/golyze/issues/848)), since `staticcheck/ST1019` would report it. Rejected: making ST1019 accept such an import.
  - A use of a standard library symbol that a fix adds and the file's Go version does not have counts as an error too ([#739](https://github.com/golyze/golyze/issues/739)), since go/types accepts it.
  - golyze first repairs the imports from the type errors: it removes unused ones, and adds a package of the standard library when only one has the name and everything taken from it. Only import lines change.
  - It then leaves out each fix whose own text has a type error ([#736](https://github.com/golyze/golyze/issues/736)). If a package is broken even so, it tries the fixes of the rules in halves until it finds the rules at fault, and drops those there for the rest of the run. Dropping whole passes would let one bad Go rule keep every other fix out. The line about a dropped rule gives the first type error ([#461](https://github.com/golyze/golyze/issues/461)).
  - A package outside the run is not checked: for a named file, that would mean loading every importer in an editing hook.
- golyze formats only a file that was formatted before, so that the diff holds no lines that no finding is about. It corrects the blank lines that linters leave for `gofmt` itself ([#472](https://github.com/golyze/golyze/issues/472)).

**Writing and output**

- One function writes the files of all commands, all of them or none. It writes every new text beside its file, checks that the originals are unchanged, and renames. A stop leaves no half-written file, and no symbolic link leads out of the module. `rule add` and `rule new` refuse to change a file outside the rule module that a link in it leads to: they say that they change the rules, and a `go.mod` tidied for the rules lacks what the rest of the repository requires. A file that nobody can write is left alone, except one of the baseline. Since each file is replaced, its directory has to be writable, and a hard link to it keeps the old text. Rejected: writing in place.
- `--diff` prints the changes instead of writing them. Stdout holds the diff and then the outcome, which `git apply` and `patch` accept ([#316](https://github.com/golyze/golyze/issues/316)), and the other lines go to stderr.
- Applied fixes are reported one per line. Otherwise an agent that writes an import and its use in separate edits does not see that the lint between the two removed the import.
- The exit code reflects the remaining diagnostics: 0 when everything was fixed, as in Ruff. A run without the flags counts the findings with safe fixes.

#### Output

- `--format text|json`. There is one text form, for people and agents alike, and golyze does not detect agents ([#316](https://github.com/golyze/golyze/issues/316)). It had an `agent` format, whose findings differed from those of the person next to the agent, and tests found no reliable difference for agents.
- golyze does not switch formats in CI, since the same command should print the same output locally. For annotations on a pull request, a workflow can register a problem matcher, which reads the `text` format.
- `text` prints each diagnostic as a line with the location, level, message and rule ID, without source excerpts. Line breaks in messages become spaces, and other control characters and bytes that are not UTF-8 are escaped. Every command prints text from the repository this way ([#764](https://github.com/golyze/golyze/issues/764)). Only `json` has the text as the rule gave it.
- The last line of `golyze run` is its outcome, such as `golyze: fail: 48 errors, 31 warnings in 3 packages` ([#316](https://github.com/golyze/golyze/issues/316)): without it, nothing told a clean run from output that was cut. `pass`, `fail` and `error` stand for the exit codes 0, 1 and 2. What the run did not list, lint or analyze follows. `json` has the same as fields in `Outcome`.
- Every diagnostic of a line is shown ([#1031](https://github.com/golyze/golyze/issues/1031)). Until then golyze kept one per line, as golangci-lint does (`uniq-by-line`), and did not say that it left others out.
  - What it hid was mostly about other problems: 57 of a random sample of 60. Of the findings of nearly all built-in rules, it hid 3.6%. Agents needed more runs with it: 4.7 instead of 2.5 for Claude Sonnet, and 3.0 instead of 2.0 for Claude Haiku.
  - Rejected: one per line with the number of hidden ones, after which Claude Sonnet went looking for them, and one for each range, as about a third of the findings that share one are about another problem.
  - A line with a syntax error shows one syntax error and nothing else, since the type errors there often only follow from it ([#1012](https://github.com/golyze/golyze/issues/1012)).
  - Related information of a built-in rule stands below the diagnostic that it belongs to, so that one problem counts once and one comment suppresses it ([#995](https://github.com/golyze/golyze/issues/995)). That of a Go rule is a diagnostic of its own, except on the line of the one that it belongs to.
  - `golyze rule sample`, `golyze feedback` and the outcomes that `--new` records still take one finding of a rule for each line. Another unit would make earlier judgments and numbers incomparable.
- No format has a cap by default ([#308](https://github.com/golyze/golyze/issues/308)). `--max-diagnostics N` sets one, and the last line then has the total and how many are not shown.
  - Of 24 linters, type checkers and compilers run on 200 violations, 20 print all of them. Agents fixed 65 to 103 findings with and without a cap, and with one, each run turned it off to see the rest. Only Claude Haiku was tested. Without a cap it needed more runs to learn the total, because Claude Code cuts the output of a failed command.
  - Rejected: a cap for agents alone. The same command would then print something else for the person next to the agent.
- Diagnostics go to stdout. Progress and errors go to stderr, and so does what Go rules print to stdout ([#1233](https://github.com/golyze/golyze/issues/1233)): a golyze with Go rules has stderr as file 1 from its start, and gets the real stdout as another file. Rejected: replacing `os.Stdout`, which a logger made earlier and a process do not see. The output has no color.

#### Changed files

`--new[=REV]` lints the whole module before and after the change, with the current configurations, and reports the findings that the change added ([#59](https://github.com/golyze/golyze/issues/59)). They can be in files the change did not touch. Without `REV`, the base is the merge base with the remote's default branch.

**The flag**

- It is named after what it reports. Shown only the name of its predecessor `--changed`, models took it for "findings in changed files" in 7 of 12 answers, and `--new` in 1 of 12 ([#312](https://github.com/golyze/golyze/issues/312)).
- `REV` takes `=`, so that the flag alone needs no value. A word after `--new` is a target, and one that names a revision is an error that says how to write what was meant. Rejected: a separate flag for the revision, which made no difference in the same kind of test.
- A revision that does not exist is an error that names the next step for its case ([#1220](https://github.com/golyze/golyze/issues/1220), [#1253](https://github.com/golyze/golyze/issues/1253)). Rejected: to compare with another revision, which would report on another change than the one that was asked for.
- When no file differs from the base, the run says so and names `--new=REV`, and still exits with 0 ([#313](https://github.com/golyze/golyze/issues/313)). After a push to the default branch, the run would otherwise look like a real check.
- Targets narrow only what is reported. Both sides are still linted whole, so code that moved into the targets is not taken for new.
- There is no line-level filtering like golangci-lint's `--new-from-rev` family. It hides diagnostics that an edit causes on other lines, breaks after code removal (#4622) and on moved files (#4349), and stands in for a baseline, which golyze has.
- There is no `--staged`. A pre-commit hook can pass the files.

**What is new**

- A finding is new when the code before the change does not have it, judged by the current golyze, configuration, premises and build environment, and by the later of the two `go` lines ([#909](https://github.com/golyze/golyze/issues/909)).
- A finding was there before when, in this order, the same rule and message are left in the same declaration, on the line that the diff maps it to or on one with the same source text; the same rule reported on that line; the same rule and message are left in the same file, renames followed; or the same rule, message and source text are left elsewhere. Numbers in messages are ignored.
  - The last step is for code that moved, so it leaves out a finding whose code a changed file still has when the build leaves that file out ([#753](https://github.com/golyze/golyze/issues/753)) or it is generated ([#838](https://github.com/golyze/golyze/issues/838)), and one whose file stayed where it was in a directory that left the module, with a `go.mod` of its own or an `ignore` directive: a copy elsewhere would pass for the old one. Code that went to such a directory, as to `testdata`, does not count: it can be the copy.
  - The findings under a `//golyze:ignore` comment are compared too, on both sides, and never reported. Otherwise an old finding that the change suppressed would pass for one that the change added, in `golyze baseline update` as well. Rejected: to go by the comments that the change added, which misses a finding that moved into a file with an old `//golyze:ignore-file`.
- **A raised `go` line:** the findings that only the raise shows in old code do not fail the run. Agents that had to get it to pass rewrote code that had nothing to do with it. One line gives their number by rule, and says that `golyze run` fails on them until they are recorded. Rejected: an exception for the rules that depend on the version, which would need a list of them.
  - The old code is linted with the later line, which golyze takes in memory, and with the toolchain that the go command takes for it. Comparing also with the findings for the old line hid a violation that the change added to a function with an old one of the same rule.
  - A file that no longer type-checks with the later line is compared with the findings for the old line, so that the run does not pass when the raise broke it. A file whose package imports such a package is compared with both ([#935](https://github.com/golyze/golyze/issues/935)). A rule that fails on the old code with its old line is left out of the number ([#936](https://github.com/golyze/golyze/issues/936)).
- **A file that the change brought into the build**, by its constraint or its name: its old findings are not new either ([#1120](https://github.com/golyze/golyze/issues/1120)), and one line names the files and the command that records them. The old code is linted again with the file as it was, but with its present constraint and name, and only the findings in the file itself come from that run. What the file causes in others stays new until it is fixed or recorded.
  - Rejected: taking each finding in a declaration that the change did not edit for an old one, which passes one that the same change causes there; and the findings of the second run for all files, which did the same and reported an old unused function as new.
  - A change of `builds` gets the same line ([#1168](https://github.com/golyze/golyze/issues/1168)). When a package of the old code does not type-check with the tags of now, the old code with its own tags decides for it ([#1214](https://github.com/golyze/golyze/issues/1214)). Otherwise code that a new tag brought in and that does not compile would count as broken before. Rejected: linting the old code with its old tags in every case, a run of every package for a rare finding, and going by the constraints alone, which do not tell whether a package was broken before.
- **A package that did not type-check before the change** is named, and none of its findings are reported: golyze runs no analyzer on such a package, so fixing it would make every old finding look new. What the change added there is missed, except findings of `golyze/foreign-suppression`. A failure of cgo in the current tree is always new, since a header that the machine lacks is missing for both. So is a module that the current code needs and go cannot download, such as a private one in a CI job without access: the run passed without checking any package that imports it. So is one that `replace` takes from a directory without a `go.mod` file, such as a repository or a submodule that CI did not check out. It is one error for each module, and what `go.mod`, `go.sum` or the vendor directory lacks is not among them, since that is part of the code. When only the code before the change needs the module, the exit code stays 0. Failing would block a change that replaces a version which is gone.
- **A file that git ignores** is in the old code as it is now, so every finding in it matches itself. The run names each such file with findings that the baseline does not allow ([#1103](https://github.com/golyze/golyze/issues/1103)). Rejected: reporting them as new, since an old file would fail every run, and going by the time of the file, since after a rebase the base is newer than the code of the branch.
  - So is a file of another git repository inside this one that is no submodule, which git does not list as its own. Those of a submodule are not named: the repository has the submodule, and the documentation says that it is not compared.
- **Suppression comments** that the change added are listed, and do not fail the run, which would also block justified ones. A comment that moved with its code is not new. One for an analyzer, such as `#nosec`, is listed too. One of golangci-lint or staticcheck is a finding of `golyze/foreign-suppression` instead, unless the change only edited it, named no more linters and left its code as it was ([#970](https://github.com/golyze/golyze/issues/970)).
- Each changed Go file that the build leaves out is named. A symbolic link counts as changed with the file that it leads to.
- Findings at `shadow` alone are no reason to lint the code before the change, except for `json`. When that code cannot be linted, `json` names their directories in `NotCompared`, and the exit code stays 0. Failing would let a rule on trial break a run.

**What `golyze run` fails on after the change**

- Old findings that `golyze run` reports only since the change get a line ([#1243](https://github.com/golyze/golyze/issues/1243), [#1235](https://github.com/golyze/golyze/issues/1235)). A pull request that turned a rule on, lost entries of the record or renamed a function with one passed, and the default branch failed after the merge. The line does not change the outcome.
  - The number is what `golyze run` reports now less what it reported before the change, with the configuration, the `go` line and the record of then. The code before the change is linted once more for this, only when the change touched what golyze is configured by or moved the files. Rejected: comparing the levels of the two configurations, which cannot tell what other options or an edited Go rule show.
  - When the branch lacks commits of the reference, a finding counts only when the merge base had its entry too, or had the rule at a lower level. Otherwise the line would blame the branch for them.
- Findings in code that the change did not edit get one line for each module, with the `golyze baseline update` that records them ([#1118](https://github.com/golyze/golyze/issues/1118)). It asks to fix them first, since the change caused them. The command has the targets and `--rules` of the run ([#1242](https://github.com/golyze/golyze/issues/1242)), and starts with the `GOOS`, `GOARCH`, `CGO_ENABLED` and tags that a file with a finding needs. The line leaves out what the command refuses, and findings in hand-written files that git ignores. Rejected: a line below each finding, which repeats one command for every caller.
- Every `golyze baseline update` that `golyze run` names comes from one place, which decides the build settings, `--config` and the targets.
  - A run names it only when the command by itself compares with the same commit. Otherwise the line says that `golyze baseline update` records the findings when it does ([#1321](https://github.com/golyze/golyze/issues/1321)). That is so after most `--new=REV`, and during a cherry-pick, when the command takes `HEAD` and `golyze run --new` the merge base.
  - Rejected: always naming one with `--base=REV`, since `--base=HEAD` would record what the branch committed before.
  - Rejected: finding out for each `REV` which command does what the line says. golyze did that until #1321. It compared the whole change a second time for it, and each way to compare needed its own case: about a tenth of all fixes changed only what such a line says.
  - The message about a record in the conflict of a merge still has a `--base`: the run stops there, and the command cannot do without it.

**A `REV` with commits that the change lacks**

- The lines about the change (`weaker:`, `recorded:`, `new suppression:`, code that is brought back) compare with the merge base, and one line says so ([#1219](https://github.com/golyze/golyze/issues/1219)). Otherwise an agent told to undo a weaker configuration would edit files that the branch never touched. The findings are still compared with `REV`, which the user named. With several merge bases the lines stay as they are.
- Rejected: to leave out each line that the comparison of `REV` with the merge base has too, since a line can sum up many rules and globs; and to only add the line about the missing commits, after lines that blame the branch.
- A finding in code that only the missing commits added is not the old form of one in the branch's own code. The two are often alike, such as the same unchecked call in two new functions, and a run that mixes them up passes on a new finding. golyze takes code of `REV` for the old form only when the merge base, a commit of the branch or the working tree has it, or when both sides edited the same lines of the merge base. It asks git only when a finding, a declaration or a file could have moved or been renamed.
  - The commits of the branch count because of squash merges: `REV` can have the first ones as a commit of its own, and the next ones rename or move that code. After a force push, a finding counts as new when an amended commit renamed or moved its code or edited its line, since no commit of the branch has the old code. The same holds for a branch that lacks such a change to code of its own that is on `REV` already.
  - With several merge bases, golyze cannot tell the two apart, and a new finding can pass for an old one.
  - In a shallow clone without the merge base, it cannot either, and the run exits with 2 and names the command that fetches the history. A parent of the current commit is no such `REV`, also when the clone has the two as separate histories, as a checkout of a pull request's merge commit with depth 1 does. Rejected: a warning, since a CI job that passes is not read.
  - Rejected: linting the merge base as well, a third run of every package.

**The copy of the old code**

- The state before the change is a copy of the repository in the cache, with an index of its own. A second golyze process lints it, because linters look at the working directory and keep state for the whole process. Rejected: an overlay over the working tree, since Go rules and analyzers open files themselves.
- golyze adds the files that git ignores and the current run read, such as generated code, and those that the old code alone can read, directly in directories that had Go files at the base. They are there only for the old code to type-check. golyze looks no further, since a file too many can hide a finding or be a secret, while a missing one only leaves a package uncompared. When such a file breaks the old code, a second copy without them decides for the packages concerned.
- The copy keeps each file's path below its own root, and what lies beside the repository is linked next to it. An absolute path into the repository would lead to the files as they are now, so it is changed in `go.mod`, `go.work`, the file of `-modfile` and `vendor/modules.txt` ([#467](https://github.com/golyze/golyze/issues/467), [#620](https://github.com/golyze/golyze/issues/620), [#652](https://github.com/golyze/golyze/issues/652)), in symbolic links ([#1008](https://github.com/golyze/golyze/issues/1008)), and in the settings of the C compiler ([#1018](https://github.com/golyze/golyze/issues/1018)). A relative symbolic link that leads out of the repository becomes an absolute one ([#1359](https://github.com/golyze/golyze/issues/1359)). The headers that git does not have are copied ([#1017](https://github.com/golyze/golyze/issues/1017)).
- An ignored `vendor` directory is left out, since it holds only the packages that the current code imports.
- Ignored files of a package that the change moved are put where it was. In some cases, as when several packages became one, old issues can count as new.
- A file at the base has the `.golyze.yaml` that is nearest to its place in the working tree. A package that moved counts as being where most of its Go files went that golyze lints there. Without such a file, it counts as being where it was. With all files, an ignored directory that got a part of a package, or a copy in `testdata`, turned every rule off for the old code, and the old findings in the rest looked new. A file that moved without its package counts as being in the old directory, so an issue that the new directory's configuration turns on in it can count as new.
- Known limits: submodules are taken from the working tree, so an issue caused by moving one to another commit is not reported. An issue in code that came from another module counts as new.
- golyze writes nothing to the repository, and git's hooks and the user's index stay out of it. The one exception is a partial clone, where git fetches the missing files of the base. Filters that the user configured, such as git-crypt's, do run, and files in Git LFS are left as pointers.

#### Explicit configuration

- `--config <file>` uses that file for every linted file. Nested `.golyze.yaml` files are not read. Its `extends` is read as usual.
- Paths in it stay relative to its own directory, as in Oxlint. ESLint and Ruff resolve them from the current directory, which gives one file two meanings. A configuration passed with `--config` therefore sits at the repository root, for example `golyze.ci.yaml`.
- Globs are matched against the path from the directory of the configuration to that of the file, both without symbolic links, since the working directory and `--config` can reach the repository through different ones. This holds for all commands and for `extends`.
  - A link to a directory in the repository has no name of its own there: `api/**` matches the files of a link `alias` to `api`, and a glob that starts with such a link is an error that says what to write. A link keeps its name when it leads out of the nearest directory that holds both it and the configuration.
  - A target through such a link is replaced by the directory that it leads to ([#1215](https://github.com/golyze/golyze/issues/1215), [#1274](https://github.com/golyze/golyze/issues/1274)), so that findings, fixes, the record and `--new` have the one path that git knows. When that is in another module that the run does not load, the target is an error that names the module.
  - A module that `go.work` names by such a link is the exception: go refuses any other path for it. Targets and findings have the path of the link there, globs and the baseline that of the directory, and `--new` maps one to the other.
  - A file that is a link, also a configuration file, is in the directory of the link. `..` in `extends` and `--config` leads where the system says: above a link, to the directory around its target.
- A separate CI configuration is optional. `golyze run --new` already lists weakening changes to `.golyze.yaml`. A CI configuration that extends the repository's `.golyze.yaml` weakens along with it, so it has to be self-contained.
- A monorepo keeps an independent `.golyze.yaml` per module and runs golyze per module from its task runner.

#### Instructions for agents

- `golyze skill list` and `golyze skill get <name>` print usage instructions in the Agent Skills format. The text is embedded in the binary, so it always matches the installed version.
  - Each skill is one file in `internal/skill`. A test runs every command that a skill names, so a renamed command or flag fails it. What a finding or `golyze explain` already says is left out, since each sentence costs tokens in every session that loads the skill.
  - The skill `golyze` covers running golyze, the fix levels, reading its output, `golyze explain`, writing suppressions, and asking the user before adding one and before changing a rule at `warning` or `error`. `golyze baseline update` ([#680](https://github.com/golyze/golyze/issues/680)) needs no question, since it refuses what the agent wrote.
  - The skill `golyze-rule` covers writing rules. The agent proposes candidates and waits, because the user decides which rules the repository has. An agreed rule goes in at `shadow`, and the agent asks again before it raises the level, records findings, or removes the convention from the document.
  - The skill `golyze-setup` covers the setup that depends on the repository ([#1269](https://github.com/golyze/golyze/issues/1269)): what to fix and record, comments of other linters, how the team and CI get golyze, the stub, a line in the instructions for agents, and files of the setup that Git ignores ([#1388](https://github.com/golyze/golyze/issues/1388)). An agent can look at all of that, and a program would have to guess. It proposes everything in one message and waits, since each point is the user's decision. Rejected: a part of the skill `golyze`, which many sessions load, while the setup is done once. The version that it pins with mise is that of the golyze that writes the record ([#1353](https://github.com/golyze/golyze/issues/1353)): v0.0.11 failed on what v0.0.13 had recorded, and mise offers a new release only after a day. A golyze that is no release cannot be pinned, so the one that the team gets writes the record.
  - Only `golyze` has a stub to install, and that skill names `golyze-rule` and `golyze-setup`. Writing rules and setting golyze up are rare tasks, and a stub for each would cost its description in every session.
- `gh skill install` puts a stub `SKILL.md` in `.claude/skills/golyze/` (Claude Code) or `.agents/skills/golyze/` (Codex, Cursor, Gemini CLI, and others) ([#1265](https://github.com/golyze/golyze/issues/1265)). `golyze init` prints the commands. The README has a line for the instructions of agents without skill support.
  - The stub is `skills/golyze/SKILL.md`, the only copy in the repository. It tells the agent to run `golyze skill get`, and so seldom changes. agent-browser uses the same pattern to avoid version drift.
  - `golyze init` wrote the stub before. Rejected: keeping that. After `golyze.yaml` became `.golyze.yaml`, it had to recognize its old text to update it ([#998](https://github.com/golyze/golyze/issues/998)), and each later change would have added another text. `gh skill` records in the file where it came from, and `gh skill update` replaces it.
  - Its description limits it to repositories with a `.golyze.yaml`. Without that, an agent also ran golyze where nobody had set it up, which a stub installed for all repositories of a user would do everywhere. The word "only" is what holds it back: without it, Claude Code loaded the skill in 4 of 24 sessions that edited Go code in such a repository, and with it in none.
  - Where golyze is not installed, the stub has the agent say so and install nothing, since Homebrew, mise or Nix is the user's choice.
  - Not planned for now: a plugin for Claude Code or Codex. With only the stub in it, it would do what `gh skill` does, and a user with both would have the skill twice.
  - Playwright and Prisma copy full skills into the repository and warn when the copies go stale.
- `golyze init` writes `.golyze.yaml` and nothing else ([#1269](https://github.com/golyze/golyze/issues/1269)). It lints nothing, so it takes no time and works on code that does not compile.
  - It recorded the findings and added a line to `AGENTS.md` before. Rejected: keeping that. It recorded what the user had just written, which `golyze baseline update` refuses, and hid findings of rules that are all about mistakes before anyone had seen them. The place for a line in `AGENTS.md` depends on the file, and a program could only add it at the end.
  - Known limit: a repository without a commit cannot record its findings at setup, since `golyze baseline update` compares with one. The output says to commit first.
  - In a directory without a module, it writes the file there when there are modules below, as at the root of a repository with Go and TypeScript. Rejected: asking for a `go.work`, which many such repositories do not have, although one file applies to all of them.
  - Git says which modules belong to the repository, since `node_modules`, `.cache` or `.claude/worktrees` can hold others. Modules below a directory that starts with `.` or `_` count, unlike in the last line of `golyze run` ([#1088](https://github.com/golyze/golyze/issues/1088)): the file applies there too, and CI can lint them. Of the 14 modules of 99designs/gqlgen, 13 are below such directories, and its CI lints two of them. Modules in `testdata` are fixtures, and stay out. So does a module in which `golyze run` finds no package, since the commands for it would fail: one without Go code, which is there to keep the go command out of a directory, or one whose files the build leaves out ([#1356](https://github.com/golyze/golyze/issues/1356)). golyze goes by the names and constraints of the files that Git knows. Rejected: `go list`, a process for each module, which also finds nothing where a `go.mod` has a mistake.
  - It names every module that the file applies to, and prints the commands for the first three ([#1385](https://github.com/golyze/golyze/issues/1385)). An agent that sets golyze up can miss modules that are only counted. Rejected: a command that lists them, which would be one more to learn for a list that is needed once, and commands for all, which are 302 lines in testcontainers-go with its 151 modules.
  - There is no flag to write a file where one above applies already. It would drop the settings of that one, and `golyze run --new` would report it as `weaker:`.
- At the root of a workspace without a `go.mod`, `golyze run`, `golyze baseline` and `golyze baseline update` without targets [cover all modules](#targets). They failed there and named the target `work` before ([#1087](https://github.com/golyze/golyze/issues/1087)). Where a path has that name, they take the modules that have packages. `golyze run ./...` still fails, since go finds no module there, and prints the command without the target.
- There is no MCP server.
  - Every agent that edits Go code has a shell, and can be told to run golyze there. In 500 Go repositories, 144 mention linting in their instructions for agents, and one lints from an agent hook.
  - A skill costs only its name and description until it is used. An MCP server's tool schemas are paid for in every turn.
  - Playwright recommends its CLI with skills over its MCP server for coding agents for this reason, and GitHub's gh-aw moved from Playwright's MCP server to the CLI.

#### Editors

`golyze lsp` is a language server that shows the findings of `golyze run` ([#298](https://github.com/golyze/golyze/issues/298)). An adapter that runs `golyze run` for an editor reads only the disk: after a rename by gopls, with one of 7 changed files in cobra saved, it reported 52 type errors that the editor's text does not have. Its columns are bytes, and editors count in UTF-16.

**Checks**

- **A process per check.** The server (`internal/lsp`) follows the documents and starts a golyze for each check. Linters and Go rules keep state for the whole process, and a rule can hang or crash it. The server leaves Go's garbage collector as it is: the [settings for short runs](#memory) let a prototype grow to 2.4GB.
- **The whole module, for each open and save.** An edit can change findings in other packages. A new check ends the one that runs, with every process that it started. A check ends itself in the same way when the server is gone.
- **Changes on disk** ([#904](https://github.com/golyze/golyze/issues/904), [#908](https://github.com/golyze/golyze/issues/908), [#916](https://github.com/golyze/golyze/issues/916)). The editor watches, and the server asks for `**`, not for patterns by name: VS Code reports a directory that is renamed or deleted as one event, which no pattern such as `**/*.go` matches. For a client with `relativePatternSupport` it also asks for the directories outside that the last check read. Rejected: watching in the server or polling, which would do again what the editor does, on every system.
- **Extended configurations** ([#666](https://github.com/golyze/golyze/issues/666)). When a file changes, the server follows the `extends` of each module to see whether the module reads it. Rejected: having each check report what it read, since a check that fails on a mistake in an extended file reports nothing, and the fix of the mistake would start none.
- **The other modules of a workspace** ([#303](https://github.com/golyze/golyze/issues/303)). After a change of a module, the server also checks the modules of the `go.work` that depend on it, one at a time, and those that take it from a directory by `replace` ([#1245](https://github.com/golyze/golyze/issues/1245)). It reads this from the files, since no process may start for a module that is not trusted. A module without an open file is not checked and loses its findings, which can be wrong now.
- **Unsaved text** is given to the check as that of [a pass of `--fix`](#fixes) is, with the files that are in no package left out. Known limit: the check that two `.golyze.yaml` files do not ask for different builds reads build constraints from the disk.
- **Two names of a directory.** Where the file system ignores letter case or the Unicode form, an editor can open a module by another name than the disk lists. A check uses that of the disk, as [every command does](#targets), and the server turns the editor's name into it and back. `trusted` is compared with the editor's name, so another spelling of a trusted directory is not trusted.

**What is shown**

- **A package that does not compile keeps its findings** ([#302](https://github.com/golyze/golyze/issues/302)). One syntax error in lazygit would otherwise clear most of the module in the editor. The server moves them along the lines that stayed and drops one whose line was changed or removed.
- **What is not shown.** Type and syntax errors, which gopls shows too, so the editor instead says how many packages were not analyzed. Findings that gopls repeats, such as `govet/printf`, are shown: a language server does not see what another one shows.
- **A module without a `.golyze.yaml`** is not checked, unlike by `golyze run`. Opening someone else's code should not show findings that nobody asked for.
- **Findings follow the edits** ([#668](https://github.com/golyze/golyze/issues/668)). A result can reach an editor after an edit that the check did not read, and Neovim ignores the version of a result. So the server moves a result along the lines that stayed, and sends it again when a later edit moves a finding or removes its line. Rejected: checking again, which can take longer than the pause between two edits, and withholding the result, since someone who keeps typing would never see one.
- **Findings are sent again** when the text changed, also when they did not, and for a closed file ([#895](https://github.com/golyze/golyze/issues/895)): Neovim drops them with `:edit` and when it unloads a buffer.
- **The end is that of the rule** ([#304](https://github.com/golyze/golyze/issues/304)), in `analysis.Diagnostic`, but no further than the first line, so that a finding about a loop does not underline its body. Without one, the server underlines the name or number at the start, or one character. An end in code that cgo rewrote counts only when the text there is that of the file. The end decides nothing else.

**Code actions**

- **Fixes are code actions** ([#301](https://github.com/golyze/golyze/issues/301)). The edits of a finding alone are not enough: applied one by one in a prototype, 2 of 3 broke the build, because an import was missing or left over. So the server makes them with the code of [`--fix`](#fixes), in a process like that of a check.
  - A quick fix gets its edit when it is chosen (`codeAction/resolve`), since editors ask for the fixes at each move of the cursor. golyze then lints the current text and takes the fix from there. One that breaks a package is not applied, and a message says why.
  - None is offered when an open file of a module that the check read has another text than then, nor for a kept finding.
  - `source.fixAll.golyze` is answered only when a client asks for that kind, because every answer takes a check. It applies the fixes of the findings in that file. When golyze cannot check, only the log says so.
  - A message names the comments that the fixes delete ([#890](https://github.com/golyze/golyze/issues/890)). The removal of an unused rule ID is left out of unsaved text: the comment can be needed.
  - The edits carry the version of the document, and there are none for an older text. When only another file that the check reads changes, golyze makes the fixes again instead of refusing ([#897](https://github.com/golyze/golyze/issues/897)): an editor that saves several files sends the change of one while it waits for the fixes of another.
- **A code action adds a `//golyze:ignore`** ([#1035](https://github.com/golyze/golyze/issues/1035)), one for each rule of a line. It is never preferred, so that only a choice of the user suppresses something.
  - The comment goes at the end of the line, and only where none can stand there on a line of its own above, which covers all lines of the code below it. In 1,999 findings of 11 corpus repositories, "above" alone covered other lines 1,048 times, and this order 260 times.
  - Above, it goes over a comment of another tool, since golangci-lint looks for a `//nolint` directly above the code, and never over `import "C"`, where cgo would take it for C code.
  - An existing `//golyze:ignore` is not extended. The rule would take over a reason that was written for another one.
  - The comment has no reason, which `golyze/suppression-reason` then reports. Rejected: a placeholder such as `TODO`, which that rule would accept. A client with `snippetEditSupport` gets a snippet that puts the cursor there.
  - It needs no check, so it is offered after an edit and while a package does not compile.

#### Other behavior

- `init` asks no questions. It lists the files it wrote, and stops without overwriting when a file already exists. An agent can run it, and a rerun gives the same result.

## Alternatives considered

| Option | Why it was not chosen |
|---|---|
| Improve golangci-lint | It requires changing the design of the loading mode and the cache key, which is a large change. A proposal to upstream can be considered separately, with the prototype results in hand. |
| Write the core in Rust | Decided against on 2026-12-22. The Go core meets the developer-machine target on 4 CPUs (0.743 of guff's time in geometric mean, no repository above 1.0). Most of the remaining time is in the analyzers, which a Rust core would still run in Go or replace with ports whose output can differ. Rust would also need a type checker of its own, which can diverge from go/types and has to follow every new language feature. |
| No type information (ast-grep, tree-sitter based) | It cannot handle type-aware rules and does not meet the goals. |
| Partial custom type inference (Biome, Semgrep style) | Unlike TypeScript, Go's type check is cheap, so there is no reason to give up a full type check. |
| Run Go rules in a Go-subset VM (ruleguard's quasigo approach) | It needs no build, but the packages that can be imported and the language features are limited. |
| Go `plugin` (.so) | It cannot be loaded unless the Go version and dependencies match the build exactly. |
| Declare plugins in `.golyze.yaml` (`plugins: [module@version]`), as golangci-lint's `.custom-gcl.yml` does | Versions would live in a golyze-specific format that dependency bots do not update, and third-party analyzers would take a different path from the repository's own Go rules. A Go module under `.golyze/rules/` covers both. |
| Ask for trust before running Go rules (`golyze trust`) | See [Running repository code](#running-repository-code). |

## Not planned for now

These were considered and left out on 2026-12-22 and 23. Each has a condition for looking at it again.

| Left out | Why | Look again when |
|---|---|---|
| A daemon that keeps type information in memory | A run without changes takes 0.02 seconds, and the targets are met without it. The [language server](#editors) starts a process per check | the time targets become hard to keep |
| `golyze hook`, for agent hooks | One of 500 Go repositories lints from an agent hook. Whoever wants one can register `golyze run --new` | agents that run golyze when told to turn out not to do it |
| `github` output | A problem matcher turns the `text` format into annotations. It shows `warning` findings as errors | someone needs the difference |
| `sarif` output | No one has asked for it | someone does |
| Several `builds` in one run | Separate runs with `GOFLAGS` or `GOOS` work | separate runs cause a reported problem |
| Sharing state between the packages a Go rule sees | Packages are checked in parallel and come from the cache, so a rule cannot rely on it. Facts do this | — |
| A process of its own for Go rules, a cache per rule, and a check of their speed on pull requests | The first two speed up editing a rule, which has no target | a team that edits Go rules often reports the wait as a problem |
| Fewer cases where golyze asks `go list` instead of its own lister | The results are right, only slower. A go line below 1.17 occurs in 2 of 655 repositories | such a repository reports the time as a problem |
| An own IR layer for staticcheck's checks | It could save up to 24% of a cold run, but is large and may change findings | someone reports the wait of a cold run as a problem |

### Linters requested from golangci-lint

On 2026-12-23 and 24, 20 linters that people had requested from golangci-lint were examined, most of them with a prototype. Nine of the requests became eight proposals for rules that are off by default ([#192](https://github.com/golyze/golyze/issues/192) to [#199](https://github.com/golyze/golyze/issues/199)). These eleven were left out. A rule had to report real bugs in at least two repositories, be wrong in less than 10% of its findings, add at most 5% of CPU time to a cold run, and not repeat an existing rule.

The counts of wrong findings come from reading the code, not from running it. Those marked with * are from repositories that the prototype was not tuned on.

| Request | What it would report | Why it was left out | Look again when |
|---|---|---|---|
| [Ended context in a cleanup](https://github.com/golangci/golangci-lint/discussions/5558) | A cleanup that gets a context that has already ended, and does nothing | 22 of 30 findings wrong*. Often the callee does not use the context, or skipping the work is intended | a narrower form is right on new code |
| [errgroupctx](https://github.com/golangci/golangci-lint/discussions/6522) | A goroutine of an errgroup that waits for the parent context, so that `Wait` hangs | No finding in 86 repositories*, and it needs facts of dependencies | two repositories fix such a bug |
| [errgroupcheck](https://github.com/golangci/golangci-lint/pull/4891) | An errgroup without `Wait`, or a return before it | 12 of 24 findings wrong*. The goroutines often end soon and nothing depends on them | the harmless cases can be told apart |
| [Typed nil](https://github.com/golangci/golangci-lint/discussions/4754) | A nil pointer returned as an interface that is then not nil | 37 of 42 findings wrong*. The callers rule the nil out in ways the code of the function does not show. Speed is not the obstacle: with only the facts of its own package, it adds 2 to 6% | the conditions of the callers can be followed |
| [paircheck](https://github.com/golangci/golangci-lint/discussions/6934) | A path that does not release what a configured call acquired | 6 of 30 findings wrong* outside tests. Two of the others matter, both about transactions | it is wrong in less than 10% of findings on new code |
| [goconcurrencylint](https://github.com/golangci/golangci-lint/pull/6496) | Wrong use of `WaitGroup` and mutexes | 26 of 30 findings about mutexes wrong, and no misuse of a `WaitGroup` in about 60 review comments | two repositories fix such a bug |
| [checklocks](https://github.com/golangci/golangci-lint/issues/2479) | A value that a mutex guards, used without the lock | 20 of 30 findings wrong*. Whether another goroutine can use the value at that time is not visible to the rule | several repositories annotate which mutex guards a value |
| [badtime](https://github.com/golangci/golangci-lint/issues/795) | `time.Time` compared with `==`, or used as a map key | One bug in one repository. The 50 comparisons that were read had none | a second repository has such a bug |
| [xmlencoderclose](https://github.com/golangci/golangci-lint/pull/3895) | An `xml.Encoder` that is not closed, so that the end of the output is missing | No bug found in code, reviews or commits | two repositories have such a bug |
| [lintservemux](https://github.com/golangci/golangci-lint/issues/3480) | A server on `http.DefaultServeMux`, which also serves what other packages registered there | G108 of gosec, which a repository can add, and a rule of the repository cover it. The rest occurs in one repository | a second repository has a handler that a dependency registered |
| [Unchecked map reads](https://github.com/golangci/golangci-lint/discussions/4752) | A pointer read from a map without `ok`, and used | 40,817 findings. A narrower form had no bug in the 50 that were read | a second repository uses the value where `ok` is false |

Numbers from the repositories that a prototype was tuned on said little about new code. The prototype for ended contexts reported 1 of its 22 known wrong findings after it was corrected, and was then wrong in 22 of 30 on other repositories.

## Open questions and risks

- **staticcheck's IR:** The 55 default checks on it, with its builder, remain 15% of dev-cold CPU time and 9% of wall time in the prototype. What is left is the IR of the package's own function bodies, which every one of those checks reads, and the nilness and purity facts. Going further means either a maintained fork of staticcheck's IR package (18,500 lines), which the measurements put at a few percent at most, or an own IR or dataflow layer under all 55 checks, which rewrites staticcheck's analyses and leaves upstream's test data and the corpus as the only check that the output stays the same (see [the performance log](performance-log.md#the-checks-on-the-ir)).
- **Own package lister and cgo on dev-cold:** Settled for the lister: golyze lists packages in process (see Package resolution). On the Linux runners, dev-cold against guff is 0.743 in geometric mean on 4 CPUs (no repository above 1.0) and 0.847 on 2 CPUs (opentelemetry-go and ebiten above 1.0 on AMD EPYC 7763); see the improvement log in [the performance log](performance-log.md). cgo: go-sqlite3 waits on `go list -compiled` for cgo's output, started beside the listing from a scan for `import "C"`; guff fakes `import "C"`, which golyze rejected because it lost C constants' values.
- **Relation to guff:** It is a prior implementation in the same direction. It is GPL-3.0-only and golyze is under the MIT license, so golyze takes ideas and measurements from guff and none of its code.
- **Declaration positions and the cache:** Settled in the prototype: the public API hash leaves out positions, and an entry whose issues point outside its own package is not written (see [What the prototype does](#what-the-prototype-does)). What a Go rule finds through the position of a declaration in another package is tracked without its line (see [Go rules](#go-rules)). Facts that hold positions of another package would still go stale; none of the analyzers measured so far keeps one.
- **Work-in-progress code:** When handling a package with a type error, either continue while tolerating errors, as SonarQube does, or skip that package.
- **Configuration:** See [Configuration](#configuration) for what is decided. Still open:
  - Whether presets may set `builds`.
  - Detecting option changes that loosen a rule. Whether a change loosens depends on the rule (raising the limit of a rule about complexity loosens it).
- **Suppressions:** See [Suppressions](#suppressions) for what is decided. Still open:
  - How suppressed diagnostics appear in JSON output.
- **Baseline:** See [Baseline](#baseline) for what is decided. Still open:
  - How counts combine across several builds.
  - Whether a job on the default branch should lower the record instead of the pull request that fixes a violation.
- **Repository rules for agents:** See [Repository rules next to go.vet files](#repository-rules-next-to-govet-files-2026-12-22) for what was measured. Still open:
  - How much a gate on changed files reduces violations beyond the one rule measured, and whether it works in CI as well as at the end of an agent's turn.
  - Whether cleaning up old violations once and then using go.vet works as well, for rules whose violations can be fixed mechanically.
  - Whether the conventions that keep recurring are worth enforcing. Shadow mode and judging a sample of the findings (see [Measuring a rule](#measuring-a-rule)) are the planned way to decide, rule by rule.
  - Whether the agent should get a summary of its new findings or the raw checker output. Too few gate firings were measured to tell.
  - Whether the history signal for premise changes can be computed from the gate's own counts over time: a rule whose new findings start being merged at a steady rate after being rare.
  - Whether maintainers accept rules an agent wrote.
- **Command line:** See [Command line](#command-line) for what is decided. Still open:
  - The shape of the JSON output, and whether golyze writes several formats in one run (golangci-lint can write text to the log and another format to a file at once).
  - An MCP server, if there is demand from clients without a shell.
- **Distributing facts:** The prototype ships the standard library's facts (about 100KB compressed per build) and types (about 1.8MB) inside the binary, keyed by toolchain, GOOS, GOARCH and `CGO_ENABLED`; they are as trustworthy as the binary. Distributing the facts of other dependency packages is still open, together with how to verify their integrity.
- **License:** golyze is under the MIT license. It was GPL-3.0-only from [#183](https://github.com/golyze/golyze/pull/183) to [#630](https://github.com/golyze/golyze/issues/630), while it linked five linters under GPL-3.0. A linter under the GPL can still be added to a repository as a Go rule, which golyze builds on the user's machine and does not distribute. golangci-lint is GPL-3.0 too: it stays a reference for behavior, and its code is not to be copied. A test checks the license of everything golyze links and keeps [the list](third-party-licenses.md) complete.
- **Formatters:** golyze has none. golangci-lint v2 runs gofmt, goimports, gci, gofumpt, golines and swaggo, and golyze is no replacement for it ([#80](https://github.com/golyze/golyze/issues/80)).
- **Speed of analyzers that a repository adds:** They run as their original implementations, so what a user feels depends on which ones are added. The benchmark has [11 published analyzers](../bench/README.md#published-analyzers) for this.
- **Effect of how diagnostics are written:** No research was found that compares how the agent's fix rate changes with the wording, the number of diagnostics per run, and the presence of a fix example. Decide while checking with per-rule measurements.
- **Relation to tests:** golyze is not a substitute for tests. It is used alongside them. In a Meta study, the error rate was lowest when the agent was given the results of both static analysis and tests (0.2%, versus 1.0% with tests alone).
- **Scope of measurement:** The [benchmark corpus](../bench/README.md) covers repositories from a few packages to kubernetes scale. The numbers under [Background](#background) come from one machine (12-core Apple Silicon, macOS), and those from the lower-bound prototype exclude `*_test.go` and cgo. The status against the Goals comes from GitHub's Linux runners, on 4 CPUs and on 2 of them, with tests included. Windows is not measured.

## References

- [golangci-lint](https://github.com/golangci/golangci-lint)
- [guff](https://github.com/dakimura/guff)
- [Oxlint Type-Aware Linting Alpha](https://oxc.rs/blog/2025-12-08-type-aware-alpha)
- [gopls analysis driver](https://go.googlesource.com/tools/+/master/gopls/internal/cache/analysis.go)
- [gopls scalability (scope of invalidation)](https://go.dev/blog/gopls-scalability#invalidation)
- [go-ruleguard](https://go-ruleguard.github.io/by-example)
- [ast-grep](https://github.com/ast-grep/ast-grep)
- [OpenAI: Harness engineering](https://openai.com/index/harness-engineering/)
- [gopls MCP server](https://go.dev/gopls/features/mcp)
- [Oxc: Coding agents](https://oxc.rs/docs/guide/usage/coding-agents.html)
- [ESLint bulk suppressions](https://eslint.org/blog/2025/04/introducing-bulk-suppressions/)
- [Vitest reporters](https://vitest.dev/guide/reporters)
- [rustc JSON output](https://doc.rust-lang.org/rustc/json.html)
- [Claude Code hooks](https://code.claude.com/docs/en/hooks)
- [Software Engineering at Google, chapter 20 (Tricorder)](https://abseil.io/resources/swe-book/html/ch20.html)
- [Greptile nitpick suppression](https://www.greptile.com/docs/how-greptile-works/nitpicks)
- [Meta's Engineering Agent paper (arXiv 2507.18755)](https://arxiv.org/abs/2507.18755)
- [Dolcetti et al. (arXiv 2412.14841)](https://arxiv.org/abs/2412.14841)
- [Agent Skills specification](https://agentskills.io/specification)
- [agent-browser skills](https://github.com/vercel-labs/agent-browser/blob/main/docs/content/docs/skills.mdx)
- [Playwright CLI](https://github.com/microsoft/playwright-cli)
- [Ruff: deprecate `ruff <path>` (PR #10169)](https://github.com/astral-sh/ruff/pull/10169)
- [Rome: rename `rome lint` to `rome check` (issue #644)](https://github.com/rome/tools/issues/644)
- [golangci-lint: single-file runs report undeclared names (issue #1574)](https://github.com/golangci/golangci-lint/issues/1574)
- [ImpossibleBench (arXiv 2510.20270)](https://arxiv.org/abs/2510.20270)
- [gopls: suppressing analysis diagnostics (golang/go#50764)](https://github.com/golang/go/issues/50764)
- [golangci-lint: `nolint` code frozen ahead of deprecation (issue #6261)](https://github.com/golangci/golangci-lint/issues/6261)
- [golangci-lint: expiring `nolint` directives declined (issue #6962)](https://github.com/golangci/golangci-lint/issues/6962)
- [Staticcheck: configuration and `//lint:ignore`](https://staticcheck.dev/docs/configuration/)
- [Biome: suppressions](https://biomejs.dev/analyzer/suppressions/)
- [Rust reference: lint expectations](https://doc.rust-lang.org/reference/attributes/diagnostics.html#the-expect-attribute)
- [RuboCop: source code directives](https://docs.rubocop.org/rubocop/usage/source_code_directives.html)
- [eslint-plugin-unicorn: expiring-todo-comments](https://github.com/sindresorhus/eslint-plugin-unicorn/blob/main/docs/rules/expiring-todo-comments.md)
- [TikTok: bulk suppressions in Rush Stack](https://developers.tiktok.com/blog/bulk-suppressions-a-new-eslint-feature-for-large-codebases)
- [PHPStan: the baseline](https://phpstan.org/user-guide/baseline)
- [detekt: baseline](https://detekt.dev/docs/introduction/baseline/)
- [GitHub: about code owners](https://docs.github.com/en/repositories/managing-your-repositorys-settings-and-features/customizing-your-repository/about-code-owners)
- [GitHub community: `merge=union` in pull requests (discussion #9288)](https://github.com/orgs/community/discussions/9288)
- [changesets](https://github.com/changesets/changesets)
- [golangci-lint: module plugin system](https://golangci-lint.run/docs/plugins/module-plugins/)
- [golangci-lint: cached issues of an old module plugin version (issue #6826)](https://github.com/golangci/golangci-lint/issues/6826)
- [go-ruleguard: the DSL at runtime breaks multi-module repos (issue #253)](https://github.com/quasilyte/go-ruleguard/issues/253)
- [Go: analyzers specified by the workspace (golang/go#82464)](https://github.com/golang/go/issues/82464)
- [Biome: linter plugins](https://biomejs.dev/linter/plugins/)
- [Biome: plugin in overrides never runs (issue #12850)](https://github.com/biomejs/biome/issues/12850)
- [Oxlint: JS plugins](https://oxc.rs/docs/guide/usage/linter/js-plugins.html)
- [ast-grep: testing rules](https://ast-grep.github.io/guide/test-rule.html)
