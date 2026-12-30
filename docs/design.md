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

- A pattern written in `.golyze/rules/` and listed in `.golyze.yaml` takes effect with no build. The intended workflow is that the agent writes new rules itself.
- Provide commands that run the AST dump, trying a rule on a code snippet, and fixing the rule as one loop (`golyze rule`).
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
[core]
  Parse (all packages in parallel)
  Type check (in parallel, in topological order)
    Dependency packages: skip function bodies (unless an enabled rule's facts need them)
    The package itself: down to function bodies
  ↓
  Run rules (one AST traversal per phase, dispatching to rules by node kind);
  with custom rules written in Go, in a copy of golyze built with them
    Phase 1: rules that need syntax only (run without waiting for type checking)
    Phase 2: rules that need types (after type checking)
    Rules that need SSA: build lazily, only for the requested functions (one kind of intermediate representation)
  ↓
  Cache (early cutoff)
```

### Package resolution

golyze lists packages in process, and runs `go list -deps -test -json` (without `-export`) only for inputs it does not reproduce exactly. The own lister produces the same records `go list -e -deps -test -json` would: the same packages, IDs, files, imports, import maps, modules and errors. It covers:

- the module graph of one main module with a pruned graph (go 1.17 or later), of a workspace, or of the `vendor/modules.txt` of either, with `replace` in go.mod and go.work;
- the `./...` walk: nested modules, `testdata`, `_` and `.` directories, vendor, and go.mod `ignore` directives;
- file selection through go/build's `Context`, given the go command's tool and release tags, so build constraints, file-name suffixes and `go1.N` tags match;
- embed patterns, cgo's implicit imports, and the test variants and recompiled copies of `-test`.

It falls back to `go list` for everything else, and the run logs the reason: go lines before 1.17 (an unpruned graph), `exclude` in a workspace module, a main package with a `default.pgo` (go lists copies built for the profile), import paths go rejects, and any package go would report with an error (a missing import, an `internal` violation, an import cycle, two packages in a directory, a case collision). Matching errors byte for byte would mean reproducing the go command's diagnostics; falling back keeps them exact. `GOLYZE_LISTER=go` lists with `go list` alone.

The files the lister reads whole (the Go files of non-standard packages) go to the parser and the hasher instead of being read again. The stat is taken before the read, so a hash never pairs new contents with an old stamp. Each file's bytes are released on their first read.

A process reads each package of the standard library once per build context, however often it lists packages. This keeps the tests fast, which run golyze many times in a process. Packages of modules are not kept that way, since they can change between two runs of one process.

After an edit that needs a new listing, such as an added import, golyze's own lister takes the dependencies outside the directories of the edited files from the listing before (`load.Known`). Reading those again was most of its time. It does so only when nothing but Go files changed since the previous run, and asks the go command for its settings each time: an update of Go can keep every path, and the packages of another version are not taken. Imports, test copies and errors are worked out anew, so the new listing cannot keep an answer that the edit changed.

`bench listdiff` compares the two listings field by field per repository and configuration, and `internal/load/testdata/listown` holds fixtures ported from cmd/go's script tests. Both must stay identical; a difference is a bug in the lister, or a case to add to the fallback.

One difference from `go list` is deliberate. `go list` leaves `testdata`, `_` and `.` directories out of a wildcard even when the wildcard starts in one, so `./testdata/...` matches nothing there. golyze takes it to hold the packages below `testdata`, as `golyze run testdata/x` already lints one of them: the lister walks such a pattern, and a run gives `go list` the directories of the walk in its place ([#344](https://github.com/golyze/golyze/issues/344)).

- `-test` generates test variants (such as `p [q.test]`), so identify packages by the `go list` ID, not by import path.
- Pass each module's Go language version (the `go` line in `go.mod`) to the type check.
- When `CGO_ENABLED=1` (the default), type-check every non-standard cgo package, dependencies included, from the Go files cgo generates. Faking `import "C"` in a dependency gave C constants no value, and fyne's dependencies then failed to type-check (map keys built from them collide). For a package of the standard library, `import "C"` is faked as a dependency, and real when the package is a target or under `cmd/` ([#392](https://github.com/golyze/golyze/issues/392)).
  - As a dependency, only its API counts, which exposes no C types. So a module that imports `net` needs no C compiler for it, and golyze can ship the types and facts.
  - The function bodies of a target are linted. With the fake, expressions there had no type, and 39 runs of rules crashed on `golyze run cmd`. A target that uses cgo is therefore never taken from the shipped types and facts, and what is read from them refers to its real types.
  - The packages under `cmd/` in `cmd/cgo/internal/test` import each other and expose C types in their API, so there the fake is wrong for a dependency too. Only packages under `cmd/` can import them, so no module pays for it.
  - `go list -compiled` produces these files, but compiles and links all of the package's C code when the Go build cache lacks it (8.4s for go-sqlite3). Running the cgo tool alone writes only the Go side (0.32s there, 4.6s for go-gl's OpenGL headers). The prototype races the two and keeps the winner's files in its cache by the hash of the cgo inputs, so a later run does neither while the headers are unchanged (see [Cache](#cache)). While `go list -x` prints no command, it is reading the build cache, and the cgo tool runs one package at a time so that its C compilers do not slow it down (threefold on fyne); the first command it prints lifts the limit. The cgo tool gets one extra header, which declares the variable of cgo's not-type probe (`name *__cgo_undefined__2;`) with an incomplete struct type: undeclared, it made gcc search every identifier for a spelling suggestion once per C function or variable, 81 of the 86 seconds of go-gl/gl's cgo step on a Linux runner. Declared, the line is still an error for anything but a type, and cgo writes the same files. The cgo files come in the background: only the cgo packages wait for them, and the rest of the graph is parsed and checked meanwhile.
  - The cgo tool passes any flag on to the C compiler, while the go command refuses those that could make the compiler load code. So golyze runs the tool only on packages whose `#cgo` flags, pkg-config names and pkg-config output are on the go command's list of allowed ones. It leaves the others to `go list -compiled` alone, which knows `CGO_CFLAGS_ALLOW` and the like. When that refuses a package, its message is a finding of the package, as is that of a pkg-config that fails (see [Exit codes](#exit-codes)).
  - When the C compiler or the cgo tool fails on a package, golyze reports why at that package, as a type error (see [Exit codes](#exit-codes)), and lints the others. The reason comes from the go command, since golyze's own way to run the cgo tool can be why the tool fails. When several files of a package fail, it is that of the first by name. The cgo tool takes `GOMAXPROCS` files at once and ends at the first that fails, so `go build` names another one from run to run, and golyze asks again with `GOMAXPROCS=1` for a package with several cgo files. When only the go command fails, the files of the cgo tool are used: the go command also checks the flags for the linker and the C++ compiler, and compiles and links the C code, which Go files do not need to be checked. Without this rule, the result depended on which of the two was first. golyze still type-checks the package with a faked `import "C"`, for its importers, but drops the errors of go/types: constants from C have no value then, so valid code has duplicate map keys. An importer that uses such a constant, or a C type, is not analyzed either. go/types would give a type with a field from C a size, so golyze checks the package again without the calls of `unsafe.Sizeof` and the like on such types. A constant from them then has no value, instead of a wrong one that causes false errors in importers ([#367](https://github.com/golyze/golyze/issues/367)).
  - A finding in these files is placed in the file that cgo read. cgo copies the author's `//line` directives, and go/scanner takes the relative names in them from the directory of the file that it reads, here a cache. golyze takes them from the directory of the package instead ([#524](https://github.com/golyze/golyze/issues/524)). The file that cgo's first directive names is replaced by the file of that name in the package: with `-trimpath`, the go command shares cgo's output between checkouts, and the directive names the checkout that was built first ([#624](https://github.com/golyze/golyze/issues/624)). cgo's own directives below one of the author count from it, so golyze matches the author's directives in the output with those in the source to find the line as written, which `//golyze:ignore` needs, and which is where a finding is reported when the directive names a file that is not Go. Below a directive without a column, cgo says nothing about the code after a call that it rewrote. When it put such a call on fewer lines, the line numbers up to the author's next directive are too low, as in the messages of the Go compiler. A finding in the file of cgo's own declarations is dropped: cgo places its check of an exported function's result at the function with a directive, under which the rest of that file would count as the author's ([#653](https://github.com/golyze/golyze/issues/653)). A type error there, such as from an exported generic function, is left out only when the package has another one. Otherwise golyze reports one, since the package does not compile and is not analyzed ([#766](https://github.com/golyze/golyze/issues/766)). It stands where the message says that a type parameter is declared, or else at the first `import "C"`, and never in cgo's file, whose path depends on whether the cgo tool or the go command made it.
  - The `-compiled` listing does not wait for the first: a scan of the patterns' directories for Go files that import "C" under the environment's build constraints starts `go list -compiled -deps` on them alongside `go list -deps -test`. The first listing stays the source of truth: only the packages it reports with cgo files are taken, and any the scan missed, or that the early listing did not produce, are listed after it as before. The early listing stops at its first `-x` command, since a build cache without cgo's output leaves the race to the cgo tool. When the early listing reaches every cgo package, the cgo tool waits until that listing ends or starts building: read from the build cache, the listing finishes first, and the C compilers' work would be thrown away (go-sqlite3's dev-cold CPU time, +15% once the package listing got faster). It starts only on the first run of a configuration with the cache and when the Go build cache directory exists: after that the cgo cache most likely holds the files, and without a build cache the listing would only stop at its first command.
  - A run leaves no file of go or the C compiler in the temporary directory, as the go command does ([#905](https://github.com/golyze/golyze/issues/905)). Killed, the go command and the C compiler leave their temporary files, and golyze kills the one that loses the race. So each command that golyze runs in a process group of its own, to kill it with what it starts (`go list -compiled`, the cgo tool, the C preprocessor), gets a directory of its own as `TMPDIR` and `GOTMPDIR`, made under `GOTMPDIR` or else `TMPDIR`, which golyze removes once the command has ended, and a load waits for those that it cancels. A signal to golyze does not reach those groups: on SIGINT, SIGTERM or SIGHUP, golyze kills them, removes their directories and raises the signal again. The copy of the repository that [`--new`](#changed-files) makes without a cache is removed in the same way ([#989](https://github.com/golyze/golyze/issues/989)), as is every directory that `internal/tempdir` makes, such as those for cgo's output without a cache and for the draft of `golyze rule add` ([#1249](https://github.com/golyze/golyze/issues/1249)). `local/tempdir`, a rule of golyze's own, reports a temporary file that is made without it. A signal that golyze ignores, as under `nohup`, stays ignored.

The own lister replaced `go list` because, on 2 CPUs, `go list` was 54 to 260% of the CPU golyze spent beyond guff on the six repositories where golyze was slower (see the improvement log in [the performance log](performance-log.md)).

### Type checking

Type-check dependency packages from source, and the standard library too unless the binary carries its types for the build. Dependency packages skip function bodies unless an enabled rule's facts need them (see [Facts and dependency packages](#facts-and-dependency-packages)). The package itself is type-checked down to function bodies. The type information of dependencies is cached in a form that holds only the public API.

A dependency checked without function bodies is checked against only the imports its checked source refers to by name; the others are given to the checker as empty packages, and a package that only such imports reach is neither parsed nor checked. The driver learns what a dependency refers to when it parses it, so a dependency that is needed only through other dependencies is parsed after all of them, and skipped if none that is needed refers to it. The cache entry of a package records the imports it was checked against, so a later run follows the same imports without parsing. On golangci-lint's own repository this leaves out 238 of 944 dependencies.

### Rule execution model

A rule declares:

- `needs`: which of syntax / types / ssa / facts / cross-package to use (cross-package collects results from multiple packages and decides at the end, as in detecting unused exported functions).
- `subscribe`: the node kinds it wants to see.

The engine decides which phases to run from `needs`, and builds a dispatch table for the AST traversal from `subscribe`. Adding more rules does not add traversals: one per phase is enough.

### Facts and dependency packages

Each analyzer with facts declares what it needs from a dependency outside the standard library, whose facts ship with the binary:

- **Declarations:** facts that come from declarations (deprecation, enum members, sum types, exhaustruct's directives) are computed on a dependency checked without function bodies. A function whose facts come from its body but which a syntactic test can find before type checking (`//go:fix inline`, newexpr's `func f(x T) *T { return &x }`) gets its package checked in full. A dependency whose source holds none of these analyzers' starting texts (`Deprecated:`, `//go:fix inline`, `return &`, `exhaustruct:`) cannot give them a fact, so it is checked for its API alone and they do not run on it; an analyzer with no such text keeps every dependency at declarations.
- **Every body:** an analyzer whose facts follow call chains through any function (contextcheck) checks every dependency in full when it is enabled. Analyzers golyze does not know, such as Go rules with facts, are treated the same way, so their facts stay exact.
- **Bodies that can give a fact:** in the main module, facts derived from function bodies are computed for dependencies too, so that `golyze run ./pkg` finds what `golyze run` finds. A package that is also linted, with its tests or as a copy built for another test, is not analyzed again: its facts are reused. Otherwise its declarations and bodies are checked apart, and only the bodies that can give a fact are kept. Dependencies in other modules still go without these facts.
- **None:** in other modules, facts derived from the bodies of arbitrary functions (printf wrappers, functions that never return, purity, nilness and the like, which staticcheck derives from its IR) are not computed for dependencies, so a check on the package itself sees no such fact about a dependency's function. Computing them made a cold run 3.6x slower on prometheus with golangci-lint's default linters, while on the 19 repositories of the speed group these facts changed no diagnostic of any linter. This is a deliberate difference from golangci-lint, which computes them: it can lose an issue (a call to a printf wrapper in another module is not checked) and, in principle, add one (a call to a dependency's function that never returns is not seen as ending the path).

Reconsider the facts from bodies in the main module if the cold targets are missed, or if a fact is lost compared with checking every body. `TestTrimmedFacts` in `internal/driver` compares the two.

The findings of a rule do not depend on which other rules are enabled. When an analyzer needs every body, a dependency is checked in full, but only the analyzers of the first two kinds run on it, with what they require, and in the main module those that need bodies. An analyzer that needs every body can itself require one of the others: go/ssa's builder, which contextcheck and many Go rules use, asks which functions never return. It then gets a copy of that analyzer, and of everything between the two. The copy runs on every package and keeps its facts under a name of its own, so its user has exact facts and all other rules still see none about a dependency in another module. On a linted package where the copy read the same facts as the original, the two share the SSA form.

For the standard library, every built-in analyzer has the facts that ship with the binary, whatever else is enabled. Only the others are computed there, from source, and the cache entry of such a package holds only their facts: the analyzers golyze does not know, and the published ones that it knows by their fact type but does not build in, such as exhaustive and contextcheck. When all of them take their facts from declarations, a package there is checked without function bodies, as a dependency outside the standard library is. A build without shipped facts computes those of every analyzer. The shipped facts are for packages that are only imported: with them, golyze is done with a package without looking at its source. A package of the standard library that is a target is linted from its source like any other ([#621](https://github.com/golyze/golyze/issues/621)).

When a rule needs the facts of dependency packages, compute them once and cache them. Facts depend on the package's type-check result, and the type-check result depends on the types of its dependencies. Even for the same `module@version`, MVS (minimal version selection) can change the versions of dependency packages from build to build, so the version alone cannot be the key. The key includes:

- The key of the package's type-check result (the same as in "Cache" below: the source hash, the public API hashes of all dependencies, and the build conditions).
- The hash of the facts of direct dependency packages.
- The rule version.

The module version is used only as a shortcut to avoid computing source hashes. For packages in the main module, `replace` targets without a version, and `vendor/`, use the source hash.

### Cache

- The key of a type-check result includes the source hash of the package itself, the public API hashes of all dependencies reachable the same way as in typerefs, and the build conditions (GOOS, GOARCH, build tags, `CGO_ENABLED`, and the Go toolchain version). Shallow export data refers to types of other packages only by name, so the output hashes of direct dependencies alone would miss a change to the types of a transitive dependency.
- The key of an analysis result includes the above, plus the hash of the facts of direct dependencies and the hash of the rule contents (the pattern string or the Go source).
- A no-change rerun returns the previous result without even calling `go list`, after checking that the following inputs are unchanged from the previous run.
  - The modification time and size of every source file in the previous `go list` result (including local `replace` targets, `go.work` `use` targets, and `vendor/`). To avoid missing an edit within the same timestamp tick, also compare the content hash of recently modified files.
  - The other inputs of the package listing (see [Inputs of the listing](#inputs-of-the-listing)).
  - Environment variables (`GOFLAGS`, `GOOS`, `GOARCH`, `CGO_ENABLED`, `GOEXPERIMENT`, `CC`, `PKG_CONFIG`, and others), what the `go env -w` settings file holds (the one `GOENV` or the home directory names), the GOPATH under the home directory when none is set (the module cache is there by default), the GOROOT path, and the Go toolchain version.
  - What `pkg-config --cflags` answers for the packages with a `#cgo pkg-config` line.
  - golyze's configuration and rule files.
  - The files that a linter reads by itself.
- A run keeps no result for that when one of these inputs changed while it ran: the change can have come after golyze or go had read the input, and the stored stamp would go with a result of the text before. Files and directories tell it by a modification time after the start of the run, and configuration files by their text. The result of the run before stays, and the next run compares with that one.
- A run that fixes compares the contents of the files that it would edit with those that the findings are about. When they differ, although the size and the modification time are the same, it lints again without what the runs before know of the files. Each edit carries the ID of the text that it is for (`report.Edit.Of`), from the analysis through the cache and other golyzes to `fix.Make`. That refuses an edit for another text, and one without an ID, before anything is written. A finding of a golyze with other Go rules can still be about the old text after the second lint, since that golyze keeps what it knows of the file. Such a run ends with exit code 2 and names `--no-cache`.

#### What the prototype does

- One entry per package, found by the package's own inputs: source hash, configuration (including rule files), golyze build, Go environment and build tags. An entry records, for each dependency, the public API hash and facts digest it was computed with, and is used only while they still hold. Packages are decided in dependency order, and the misses are computed in as few driver runs as early cutoff allows.
- Of the configuration, the key holds what applies to each file of the package: which rules are on, their options, whether their fixes are safe, and whether `ignores` matches. It does not hold the text of `.golyze.yaml`, so a comment, another order of the rules, or an override for other files computes nothing ([#734](https://github.com/golyze/golyze/issues/734)).
  - A change between `shadow`, `warning` and `error` computes nothing either. An entry keeps what a rule finds at any level that is not `off`, and each run gives the findings the level that applies now. Moving a rule from `shadow` to `error`, the step that repositories take most often, then needs no full run.
  - A rule that is turned on or off, or gets other options, computes the packages with a file to which that applies, with all their rules. A rule that an override turns on runs only on the packages that have such a file: otherwise a cached result would lack its failure on another one.
  - A `//line` directive can put a finding in a file that is not the package's, and the configuration can leave it out there. The entry then also names all that the configuration says, and holds only while that is the same. So does the entry of a package in which a Go rule at `shadow` reports where golyze cannot show it, which is an error from `warning` on.
- The source hash of a package outside the standard library holds what the listing says of each of its imports (`load.Stated`): the name of the package, why the import is refused, and why go cannot build the package. A dependency is checked against, and its entry lists, only the imports that its declarations refer to, found by those names. A package without files has no name, so without the names in the hash, the entry written after a file was deleted listed no such import and stayed in use when the file was back.
- The source hash of a package that can change holds its module's path, version and go line. It holds the contents of go.mod only while an enabled check may read the file (`Check.IgnoresGoMod` is unset, the default for a new check, and for a Go rule that reads files or whose source does not pass the scan under [Go rules](#go-rules)). The built-in rules do not read it, so with only those enabled an edit of go.mod computes only the packages whose dependencies or go line it changed.
- The built-in linters read nothing but Go code and golyze's configuration, so nothing else is in a package's entry for them. `local/linterinput` reports a direct read of another file in `internal/linters`, but does not see one inside a linter's own module. [Go rules](#go-rules) can read files, and their section says how the cache sees that.
- The public API hash covers the package scope without positions: names, types, parameter names, constant values, methods and type-parameter constraints. It leaves out unexported functions, variables and constants, which importers cannot name (cgo names its helpers after a hash of the files, so a comment in a cgo file changed the hash otherwise). Unexported types stay in, since exported API can expose them.
- Positions are therefore not in the hash, and inserting a line keeps importers cached. The guard: an entry is not written when one of its issues points into a file outside the package, so a cached issue never carries a stale position from another package.
- The API hash is deep: it also covers each type of another non-standard package that the package's API names, transitively. Shallow names alone missed a field renamed in `e.X` for an importer that writes `d.New().F.Y`, where `d.T` has a field of type `e.X`. The standard library enters by name, since it changes only with the toolchain.
- A package that cannot change while one works is frozen: a standard library package of a known build, or a package in the module cache, whose dependencies are all frozen. Its API hash is derived from its own key and its dependencies' frozen hashes, without reading its types, and other hashes refer to its types by that hash.
- An importer's entry also survives an API change of a dependency when nothing it refers to changed. A computed package records, for each non-standard dependency, the package-level objects its source refers to and one hash over them. An object's hash covers its declaration and every defined type it reaches, transitively, hashed by strongly connected component so the result does not depend on the order objects are asked for. When a dependency's API changes, the entry still holds if:
  - the dependency's facts digest is the same;
  - the importer does not import the dependency with a dot, since any name added there can collide with the importer's own;
  - the objects hash as recorded. The run computes the hash from the dependency's types when it checked the dependency, or takes the one the entry recorded under the dependency's current API. The entry keeps them under up to three earlier APIs of each dependency, so an edit and its undoing need no check.

  The entry is then written again with the dependency's current API. Edits that add a declaration, or change one the importer does not reach, check only the edited package and its dot importers.

  Records leave out what an importer finds without naming it, so in these cases the importer keeps its entry only while every API it sees is the same:
  - The importer has type or parse errors: a name it failed to resolve is in no record, and declaring that name later must clear the error.
  - The importer, or a dependency, failed to parse or check, or imports such a package: the driver then skips the analyzers that need sound dependencies, so that state is part of the package's API.
  - An enabled check finds objects of imported packages by name (`linters.Check.FindsByName`): a Go rule whose source does not pass the scan under [Go rules](#go-rules). No importer records references.

  A hash over objects includes their package's name, and a type of another package is described with its package's name, since messages print types with it.
- The references and imports in the entry of a dependency in the main module include those of the bodies that its facts come from, also when the facts are those of a linted package. The entry then holds or not by itself, whichever packages the next run lints.
- A package that does not parse is computed in one wave with all that import it, directly or not, whatever the cache has for them ([#1224](https://github.com/golyze/golyze/issues/1224)). golyze analyzes none of them, but a package that needs the broken one only in its function bodies passes that on only when they are read, which depends on what else the wave holds: the package itself or its variant with tests has to be linted in it. Computed wave by wave, or taken from the entry of a run with other targets, such a package seemed sound, and those above it kept their findings. An empty cache has them all in the first wave. Rejected: to remember how each package was read and to read it so again ([#979](https://github.com/golyze/golyze/issues/979)), which has to know every way in which the reading can differ.
- Facts are stored per package with the entry, and their digest takes part in the validity check, so a change that keeps the API but changes facts still recomputes importers. An importer can also read facts of a package it does not import: `d.New().F.Old()` calls a method of `e.X`, and may have to report that it is deprecated. The hash of a type of another package, in the API hash and in the hashes of referenced objects, therefore covers the facts of the type's package, so such a change reaches the importers that reach the type, and no others.
- The digest covers the values gob sends, not its bytes: gob writes a map in random order, and numbers types in the order a process first meets them. For a fact type with its own `GobEncode` it covers what that returns. Some use gob themselves (`govet/inline`'s, NilAway's), so golyze numbers the types of its own cache entries before any fact is encoded, which gives inline's types the same numbers in every process while only built-in rules are enabled. With a Go rule such as NilAway, the first fact encoded decides the order, so importers can be checked again without need, never too rarely.
- The fixes of a package's findings are stored in its entry, also by a run that does not ask for them, so `--fix` after a plain run analyzes nothing again. For a no-change rerun they are stored apart from the manifest, which every such rerun decodes, and only a run with `--fix` reads them.
- An entry ends with a checksum (CRC-32C) of its content, and the stored output of cgo has one of its Go files. An entry that does not match counts as missing, so the run computes it again and replaces it ([#1250](https://github.com/golyze/golyze/issues/1250)). Decoding alone notices a flipped bit only where it breaks the format. Elsewhere the run panicked, or a finding, a listing or a type was silently another one.
  - It guards against faults of a disk, not against someone who can write to the cache. SHA-256 would take four times as long. The checksum takes 0.5µs for an entry of the average size, 4.5KB, and reading the entry takes 18µs.
  - Binaries with Go rules, the compiled packages of a release and the copies of repositories for `--new` have none. A binary alone has about 60MB, and reading it whole would take longer than a run without changes.
- Entries are written while the rest of the graph is analyzed: a package's entry goes out once its analyzers and those of the computed packages it imports are done. Linted packages are filtered (`//golyze:ignore`, generated files) first. A run that records an error writes no entry for packages that finish after it. The manifest's directory stamps are taken right after the listing, before the analysis.
- The cache can be in a directory of the module, for a CI service that saves only those. golyze then changes the directories there itself, so their modification times tell nothing. Stamped by them, a run left no manifest when an entry came before the stamps, and no later run was one without a change, since each stored something. The manifest has instead a key of the names there that are not golyze's, which are read before the listing, so that a package that is added there is still seen. A cache in the module's own directory, or in one that a pattern starts in, is stamped like any other directory: a new package such as `pkg/db` can have the name of an entry.
- An entry goes out only when what golyze read of the package, and of the packages it depends on, is what the source hash is of ([#1248](https://github.com/golyze/golyze/issues/1248)). A file is read more than once in a run: by the parsing beside the listing, the hash, the parser for another variant of the package or for its types in a later wave, cgo, and rules that open files. When it is saved in between, a result of one text would go under the hash of another. So golyze looks at the size and the modification time of the files again after the analysis, takes a modification time after the start of the run for a change, and compares the ID of each text that was parsed for the analysis with the hash. The packages concerned get no entry, and the run leaves no manifest. cgo's output is kept for later runs only when its inputs pass the same check. Rejected: one read for all, whose texts would have to stay in memory for the whole run, and which cgo and rules that open files go past.
- What cgo needs can appear where golyze does not look, such as a header that a system package installs. So a package on which cgo failed, and every package that depends on it, gets no entry, and a run with such a package leaves a manifest that no later run takes for its result. Each run tries cgo again until it works.
- The headers that the C compiler read for the preambles of a package are in no key, since which they are is only known from reading them ([#351](https://github.com/golyze/golyze/issues/351)). golyze asks the C preprocessor for them, unless the text tells which they are (below), and stores them with their content hashes in cgo's output, in the package's entry and in the manifest. Each is used only while every header is unchanged, so cgo runs again after a change or a removal. Unchanged means the same size and modification time, and the content is read only when those cannot tell: a run without changes has hundreds of headers to check. golyze keeps no result of a header that had changed during the run when golyze read it, since the compiler may have read it before the change. All headers that the preprocessor names are recorded, also those of the system. When cgo then fails and go's build cache still has the output from before, golyze takes that, as the go command does, and keeps no result, so `go clean -cache` is enough. One gap is left: a header of the toolchain that changed while golyze had nothing stored for the package is stored with what go has cached from before, until it changes again.
  - go's cache key has no header from outside the package directory either. So for a package that reads such a header, other than one of the toolchain (the compiler, the C library or an SDK) or of the module cache, and for one whose stored headers have changed, golyze takes the Go files of the cgo tool, not those of `go list -compiled`, which can be older than the header. When only go gives files, as for flags that `CGO_CFLAGS_ALLOW` permits, golyze keeps no result of the package.
  - A preprocessor run takes longer than the rest of a run that has go's cache: on go-sqlite3 it made the first such run 7% slower. So golyze reads the `#include` lines of the preambles, and of the package's headers that they reach, as text. It starts no compiler when each names a file of the package directory, which is in the key, or nothing that `/usr/local/include` holds, and no flag or variable adds a directory to search: what is left is the toolchain's. A macro as the name, `#include_next`, a path with `..`, an unknown flag or a `CC` other than `cc`, `gcc` or `clang` leaves it to the preprocessor. Of the toolchain's headers golyze then records only the named ones that are in `/usr/include` or its directory of a target. A change in one that those include, or in one of an SDK, is not seen until the other inputs change or the output goes unused for five days, and `go clean -cache` does not help; `--no-cache` does.
  - A header that is added where the compiler now finds it first is not noticed, as by the go command.
  - With `--no-cache`, cgo's output is in a directory of the run, which is removed at its end, also when a signal ends the run.
- What pkg-config answers is in the source hash of a package that asks it, and in the key of a type of that package that a rule names. A no-change rerun asks again, which takes one process per such package. The answer comes from `.pc` files that golyze does not know. Where pkg-config looks for them depends on `PKG_CONFIG_PATH`, `PKG_CONFIG_LIBDIR` and other variables, which differ between its implementations, so comparing a list of variables would miss a change of a file or of another variable. golyze does not ask when a `#cgo pkg-config` line has an argument that the go command may refuse. Such a package gets no entry and is checked in every run.
  - The go command does not notice such a change itself. When the Go build cache holds the package from before it, `go build` passes with the old flags, and golyze with an empty cache can take the same files from there.
- The facts of the standard library ship inside the binary for known builds (toolchain, GOOS, GOARCH, `CGO_ENABLED`, no build tags or experiments), so a cold run computes facts only for non-standard dependencies, and for the standard library only those of Go rules.
- So do the standard library's types, as export data (`go/gcexportdata`, about 1.8MB per build, each package compressed alone): a run of a known build reads the packages it needs instead of parsing and checking them, which took 40 to 110ms of every cold run's critical path. Export data holds only what importers can reach, so facts about other objects in the bundle are skipped.
- A cached run is wrong whenever it differs from a run on an empty cache, so tests compare the two. `TestCachedEdits` in `internal/cli` makes a fixed table of edits, and the command in `internal/cachetest/generate` looks for cases that are missing there (see [CONTRIBUTING.md](../CONTRIBUTING.md#the-cache)). `internal/cachetest/trace` takes the inputs from the system calls of a run instead, so it also finds one that golyze does not record. Recording them in golyze, by sending every read through one layer, was tried: it left the same differences, since it does not see what go and the C compiler read, and a record for each directory made a run compute again when a file came to an unrelated one above the module. An edit after which the two are known to differ has the number of its issue in the table, until the fix removes it.
- Measured results are in [docs/performance-log.md](performance-log.md).

#### Inputs of the listing

Beside the listed files and the environment, these decide which packages and files a run covers. One type collects them (`listingInputs` in `internal/engine`), and every check of whether a listing still holds compares what it recorded. An input that a check would list by itself is one that the others miss.

- **The files that decide the modules:** the `go.work` in use, the `go.mod`, `go.sum` and `vendor/modules.txt` of the main modules, the `go.mod` of each module that `replace` takes from a directory, and the file that `-modfile` names. A module without a package in the run counts too, because its requirements can raise the version of another module.
- **Where go looked before that:** each directory from the current one upwards that has no `go.work`, or no `go.mod`, up to the one in use.
- **The directories of the main modules, and those where a pattern starts,** such as `./testdata/...`.
- **The directories of all other packages that can change,** with those above them in their module: an import reaches packages in `testdata`, in a directory with `_`, and in a replaced module. golyze does not walk a whole replaced module, since each directory costs a run without changes one more look at the disk.
- **The directories where an import would be in another module that can change,** when no module has it or a module with a longer path does.
- **The directories that a `//go:embed` pattern leads through or embeds,** also in `testdata` and below names with `_` or `.`: a `go.mod` in one takes its files out of the package, and a pattern without a file is an error until one is added ([#1171](https://github.com/golyze/golyze/issues/1171)). That costs a run without changes one look at the disk for each directory, beside the one for each embedded file.
- **Go files that a pattern matches in a directory without a listed package.** A build constraint leaves each of them out, and an edit of one can bring the package back.
- **Files that go names but cannot use:** a Go file with a malformed `//go:build` line, or a symbolic link that leads nowhere, such as one to code that is not generated yet. The directory of a link does not change when its target appears.

A stamp also holds the permissions of its file or directory, which change no modification time but decide whether go can read it. A run that cannot list or read what go would fails, as `go list` without `-e` does: with `-e`, a `./...` pattern stops at the first directory that it cannot read and lists only what came before it.

- **Which files count:** golyze asks `go/build` about each Go file of a package for which go has an error. `InvalidGoFiles` does not tell: go leaves it empty when it takes the package from its index, as it does a few seconds after the last edit, and it also has files with a syntax error, which golyze reports as findings.
- **Devices:** a Go file can be a link to `/dev/zero`, whose reading never ends. go stops at the first NUL, but golyze reads files whole, so its own listing and its scans pass over a device and leave the answer to `go list`. One that its name leaves out of the build is not in the listing, since analyzers read those files too.
- **What does not fail the run:** a file of a package that is only imported, which golyze does not check and whose missing names are type errors, and one outside the targets of `--new`, which lints the whole module.
- **The code before a change and the check of an editor** pass over such a file, unless it is a matter of permission. The change can be what corrects the file, and its copy of the repository lacks the target of a link to code that git ignores. An editor would keep every finding of the module as it was while someone writes a `//go:build` line.

#### What is removed

What users see is in [docs/cli.md](cli.md#cache). The rules are those of the Go build cache, which also removes after five days what nothing has used ([#82](https://github.com/golyze/golyze/issues/82)).

- The modification time of an entry says when it was last used. Reading a result sets it at most once an hour, so results stay up to an hour longer. Entries that are directories (binaries with Go rules, cgo's output, copies of repositories for `--new`) are marked at every use, on the directory: the modification time of a binary is part of the key of its results.
- The removal is part of `golyze run`, with a time budget, rather than a process that golyze leaves behind. `golyze-trim.txt` in the cache holds where the next run goes on, and is empty after the last part.
- A manifest stays while a run without changes reads it, but the listing, file headers and package results it names can be gone. The next edit then lists the packages again and reads every file.
- An entry that is a directory is renamed before it is deleted, so it is there as a whole or not at all. A copy of a repository can take many runs to delete. Symbolic links, which such a copy has, are never followed.
- Two locks keep an entry that is in use:
  - One per kind, while an entry is looked for and marked as used, since the files of cgo's output are read later in the run.
  - One per binary and one per copy of a repository, for as long as a run uses it. A run holds its own binary, which it starts again for `--new`, and those of [other combinations of rule modules](#go-rules). macOS also kills or hangs a process whose file is removed while it starts. So there can be more than ten binaries while runs go on, or when one run needs more.
- A build that was killed leaves a directory with up to a whole binary in it. The next binary that is stored removes it, since no process holds its lock.
- Entries can only be stored under the kinds in `internal/cache/kinds.go`, which the removal goes over, and the tests of the commands fail when anything else stays in the cache.

### What the core holds

The core is what golyze links. Everything else is a [Go rule](#go-rules) that a repository adds.

A rule gets into the core when all of this holds:

- **It has a place.** One of three:
  - It is about mistakes and meets the criteria of [golyze:recommended](#what-golyzerecommended-holds).
  - It rewrites code to a newer form, and `go fix` applies it. These rules are `golyze:modern`.
  - It is in the suite of `go vet`, so that a repository can adopt it while old violations remain and then name it in a [go.vet file](#govet-files). It is in no preset unless it meets the criteria for one.
- **It has been seen.** A rule that would bring a linter or code of its own into golyze has reported a mistake in code that people or agents wrote, not only in a program written to show it.
- **Its license fits.** golyze is under the MIT license, and a test checks the license of everything it links.

A linter that is linked stays whole. Its rules without a place are off, and are turned on by their ID. Leaving them out would save no time, since a rule that is off does not run, and to get one back a repository would have to build a Go rule.

These criteria replace the ones of 2026-12-25 ([#630](https://github.com/golyze/golyze/issues/630)). Those asked for merged fixes in two repositories, or for a rule to be on by default in `go vet` or gopls. Most rules that were in for the second reason report nothing in public code, so nothing was known about them but that somebody else had chosen them. Now each has a program that goes wrong.

No rule of gocritic, revive or testifylint is in, although five of theirs meet the criteria of `golyze:recommended`: they would bring 17 modules, and reported nothing in 52 million lines.

Every linter runs as its original implementation. To make one faster, there are two ways that keep its logic:

- A check can keep the original implementation's logic in a copy that skips, with a cheaper syntactic test, the nodes it cannot report on; the original's own test data then checks the copy. The prototype does this for six staticcheck checks whose time went into its pattern matcher (see [the performance log](performance-log.md#staticcheck)).
- Checks that share an expensive input can share the work of reading it while keeping their logic. The prototype does this for the checks on staticcheck's IR: one pass finds the call sites 31 of them look for, the IR of imports holds only what the package refers to, and the functions of generated files, whose diagnostics golyze drops, get no body unless a fact reads it, and their package-level initializers stay out of the init function. The upstream test data of every check on the IR checks the result, and the facts are compared with and without the skipped bodies. On roots the same holds for syntax: a check whose diagnostics in a file depend only on that file's syntax, the package's types and facts, and the IR runs without the generated files, with the inspector and the type index built again from the files it sees. Which checks qualify was established by reading each one: of the default linters, ST1000, SA5008, testinggoroutine, hostport, and asmdecl look across files and see every file, as do analyzers with facts or a result. A generated file with a line directive is kept, since its diagnostics may land in another file (cgo's output).

Whether a linter behaves as its original is checked every night: golyze, `go vet` and staticcheck run with the same rules on the benchmark repositories, and each difference in their diagnostics is either explained in `bench/differences.yaml` or reported ([bench/README.md](../bench/README.md#comparison-with-go-vet-and-staticcheck)).

#### golyze's own rules about code

golyze also has rules that no linter has, under `golyze/`. Their issues are treated like those of any linter: comments suppress them, unlike those of golyze's rules about its comments and configuration.

- `golyze/lost-write` ([#193](https://github.com/golyze/golyze/issues/193)) reports a write to a field of a struct copy that nothing reads afterwards. A copy is a range value, a value receiver or parameter, or a local variable that got a struct from somewhere else than a composite literal. It follows the uses of the variable over the control flow graph of the function, not SSA form, which keeps the order of reads and writes. It gives up where it cannot see every read: a closure, `defer` or `go` statement that uses the copy, a named result, and an address that is taken. The exception is a function of the same package that only writes through the pointer it gets: passing it the copy is a write. It skips a function with a label named `_`, since the graph takes all of them for one place. No facts of other packages are needed, so golyze does not analyze the bodies of dependencies for it. It reads the other files of the package, including generated ones, so it is not a `Local` check.

- `golyze/scanner-err-in-loop` reports a loop over a `bufio.Scanner` that calls `Err` only in its body. A line that is too long ends the loop, and the check inside it never sees the error.
- `golyze/json-trailing-input` reports `Decoder.More` used to refuse input after a JSON value. More returns false before a `]` or `}`, so `{"a":1}}` is accepted. A text search of 323 pull requests by agents found this mistake in 2, and one of them corrected it. The rule looks only at a decoder that lives in one function and decodes one value there, because More is right inside an array, which another function may have opened.

`golyze/lost-write` is in no preset. The other two are in `golyze:recommended`. `golyze/nil-wrap`, `golyze/late-header` and `golyze/new-pointer-comparison` were rules here until [#630](https://github.com/golyze/golyze/issues/630). What they report is true, but in 16 of 20, 5 of 7 and 3 of 3 findings all judges wanted a change, and for the last one there is ordinary code that is right. `golyze/local-time-as-utc` reported nothing.

#### Measurement of the Go worker path (2026-12-19)

This was measured before golyze ran the linters in its own process, for a design in which a Rust core hands packages to a separate Go worker. That design was dropped when Go was chosen for the core (2026-12-22). The constraints at the end apply only to it.

A prototype extracts the analyzers by reusing golangci-lint's linter assembly as it is, then runs them with `go list -deps` (without `-export`), type checking from source, and x/tools' `checker`. The target is the golangci-lint repository (184 packages at the root, 1,251 including dependencies), tests excluded, `CGO_ENABLED=0`, on a 12-core Apple Silicon machine. The linters are 11 external linters that do not depend on golangci-lint's own mechanisms (bodyclose, nilerr, errorlint, exhaustive, forcetypeassert, noctx, wastedassign, nilnil, errname, musttag, recvcheck).

| Condition | Go worker | golangci-lint |
|---|---|---|
| All caches empty | 1.5s (CPU 10s, RSS 4.3 to 4.5GB) | 10.0s (CPU 80s, 1.1GB) |
| Only the Go build cache is warm | 1.2 to 1.3s | 1.7 to 1.8s |
| No-change rerun | not measured (no cache) | 0.55s |

- **Behavior:** It matched the original implementation. On the golangci-lint repository, the diagnostics were compared down to the position, and the only difference was one `//nolint` that the Go worker does not handle. On the x/tools repository, the count matched the 1,646 diagnostics before golangci-lint merges duplicates, and all 1,448 diagnostics it printed were contained in the Go worker's diagnostics.
- **Speed:** golangci-lint's cold run is slow because of compiling dependency packages (loading takes 8.5s of 9.9s). The Go worker avoids this, so its cold run is fast. But the CPU time is the same, and it only looks fast because it works in parallel. Loading and type checking take about 0.5s before any rule runs, so it cannot match guff's cold run on this repository (0.58s, including tests).
- **Time per linter:** It varies widely. Most of the analysis time of the 11 linters is one linter, wastedassign (about 0.43s), and 6 of them took 1 to 4ms. Choose the linters to port natively by how widely they are used and by their measured time per linter.
- **Memory:** 2.1 to 2.25GB remains after GC. This is because the structure keeps the ASTs and type information of all packages, and applying a limit makes it 3 times slower. Adding staticcheck, govet, and ineffassign brought RSS to 6GB.

The constraints on the Go worker path that this showed are:

- **Duplicated type checking:** The Go worker type-checks by itself, so the same work is done twice, once in the Rust core and once in the worker.
- **The AST cannot be shared:** musttag depends on the deprecated `ast.Ident.Obj`. When parsing without producing it, 6 of 8 diagnostics disappeared with no error. The Go worker has to parse again by itself, and the Rust core's AST cannot be handed over.
- **Reproducing go/packages information:** Without `pass.Module`, musttag runs `go list` by itself and produced false positives. The information that go/packages provides must be reproduced exactly, including old specifications. This kind of drift is found only by comparing against golangci-lint, so always run it as a regression test against real repositories. `pass.Module.GoVersion` is the exception: it has the `go` prefix that `go test` gives a rule, not the bare form of go/packages.
- **Surrounding processing:** golyze reimplements the exclusion of generated code. It does not merge the diagnostics of a line as golangci-lint does (see [Output](#output)). Suppression comments are golyze's own (see [Suppressions](#suppressions)).
- **Not measured:** with tests and cgo included, the 17 linters that depend on golangci-lint's own mechanisms, and repositories larger than 1,251 packages.

### Memory

Release the AST and type information of a package early, once its analysis is done. A linted package keeps them until its result is written and every package that takes facts from its bodies has them. On Kubernetes, with 1,529 linted packages, keeping them until the end of the run filled the 3GiB limit, and collecting garbage took half of a cold run. staticcheck writes the result for each package to disk and drops it from memory. Memory is recorded, not a target (see [Goals](#goals)).

What importers do not need goes earlier than the package:

- The scopes of its functions, with the locals in them. go/types has them hang on the package for as long as anything imports it, and has no way to let go of them, so golyze empties two unexported fields (`dropLocals` in `internal/check`). With another version of go/types, where these fields are not as expected, it keeps the scopes. A rule sees a dependency with empty scopes, as `go vet` gives it one from export data without any.
- The index of the packages that a package can refer to, which the cache needs while the package is settled.

nilnesserr's SSA form has only those members of an import that the package refers to, as the IR of staticcheck does. On Kubernetes with `golyze:recommended` (4 CPUs, 2026-12-27) these changes took a cold run from 19.4 to 16.1 seconds, and what it allocates from 18 to 15 GB. The peak stays at the limit below.

golyze collects garbage only past a limit, since a run keeps most of what it allocates. The limit is 3 GiB at first. A run that needs more would spend most of its time collecting, so golyze raises the limit when that happens ([#683](https://github.com/golyze/golyze/issues/683)):

- **When:** collecting took more than 30% of the CPU time since the collection before, twice in a row, and twice the live heap is above the limit. The new limit is 2.5 times the live heap. The live heap alone does not decide: it raised the limit in ordinary runs too, which then took twice the memory and were no faster.
- **How far:** half of the memory of the machine, or 75% of the limit of the cgroup when that is lower than the memory of the machine, and never below 3 GiB. Both numbers are provisional. On a machine, an editor and other tools need memory too, and in a container runs mostly the lint job. Golyzes that lint at the same time, each with the Go rules of other modules, divide it.
- **When that is not enough,** a line on stderr names the reason and the way out.
- **Measured** on prometheus (032e10b) with `golyze:recommended` and contextcheck, on 4 CPUs and 16 GB, one run each:

  | Limit | Collecting | Wall time | Peak |
  |---|---|---|---|
  | 3 GiB | 53% | 52 s | 5.5 GiB |
  | Raised, to 9.2 GiB | 29% | 23 s | 9.1 GiB |
  | Raised in a cgroup with 8 GiB, to 6 GiB | 39% | 28 s | 6.1 GiB |
  | Raised in a cgroup with 6 GiB, to 4.5 GiB | 49% | 43 s | 5.6 GiB |

  The findings are the same. Without contextcheck, the peak stays at 3.0 GiB.
- Rejected: a higher fixed limit. golyze would be killed in containers in which it finishes today.
- The checks of the [language server](#editors) keep 3 GiB, since they run in the background while someone works. With `GOGC` or `GOMEMLIMIT` set, golyze changes nothing.

### Custom rules

Repository rules have IDs of the form `local/<name>`, and a rule runs only when a `.golyze.yaml` lists it with a level. They are analyzers in Go, which golyze builds into a copy of itself. The decisions below are provisional. Open items are listed under [Open questions and risks](#open-questions-and-risks).

#### Where rules live

- Rules sit in `.golyze/rules/` next to a `.golyze.yaml` and belong to that configuration. A configuration that extends it by relative path gets its rules along with its levels: rule definitions flow through `extends` the same way levels do.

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

  - A file in `services/billing` sees the shared rules and billing's own. A file in `services/search` sees neither. Listing a shared rule there is an unknown rule ID, and the error names the configuration that defines it.
  - Two visible rules with the same ID are a configuration error, so a module cannot silently replace a shared rule.
  - `golyze config show` prints, for each rule, the file that sets its level and, for a rule of the repository, the directory of the module that defines it.
- A Go module can have the analyzers that several repositories share (see [Shared configurations](#shared-configurations)).
- `go list ./...` skips directories starting with `.`, so the project never lints or builds `.golyze/rules/` as its own code.

#### Only Go rules

A repository writes its rules in Go only ([#631](https://github.com/golyze/golyze/issues/631)). Until 2026-12-26 there were also pattern rules: a YAML file with a snippet of Go code with metavariables, conditions on types and names, options, examples and a fix.

- **Rules in Go were right more often, and took as long to write.** Claude Haiku wrote 5 conventions as both kinds, 3 times each, and hidden code checked the results. All 15 Go rules missed nothing and reported nothing wrong, and 8 of the 15 pattern rules. The median time was 74 seconds and 69 seconds, the mean cost $0.022 and $0.021. Of the 7 failures, 3 were findings on a type with a `Lock` method of its own, which is rare, and the others came from what a pattern could not express.
- A Go rule can also move to a [go.vet file](#govet-files) as it is, and its tests, options and fixes are those of any analyzer. The pattern language needed syntax, name lookup and documentation of its own.
- **What this gives up:** every rule needs a build, about 3 seconds after a change of a rule and 6.6 seconds with empty caches on a small module (macOS, one run each). A ban of a function was right in both kinds and faster to write as a pattern (27 to 44 seconds, not 59 to 66). Nobody can use a repository's rules any more [without running its code](#running-repository-code).
- A YAML file in `.golyze/rules/` is an error that says so. Rejected: ignoring it, after which a rule stops working and nobody notices.

#### Go rules

- `.golyze/rules/` is a Go module of its own, with its own `go.mod`, so the rules' dependencies stay out of the project's `go.mod`. ruleguard resolves its rule dependencies through the linted module, which breaks in repositories with several modules (go-ruleguard issue #253).
- Rules are go/analysis analyzers, written with go/ast and go/types. The module lists them in one exported variable (the exact form is open). Third-party analyzers are imported there like any dependency, so `go.sum` pins them and Renovate or Dependabot update them.

  ```go
  var Analyzers = []*analysis.Analyzer{ctxfirst.Analyzer, nilaway.Analyzer}
  ```

- The ID is `local/` plus `Analyzer.Name`, whether the analyzer is written in the repository or imported: `local/ctxfirst`, `local/nilaway`.
- golyze refuses a module that `analysis.Validate` refuses, as `go vet` does, so a `Name` is a Go identifier. For another name, the error says which one to take and which `golyze rule rename` to run. Rejected: a warning for some time before names such as `no-exit` are refused. No release before the check could run Go rules, so only a golyze built from source was affected, and `analysistest` fails for such a rule anyway. Releases run Go rules now, so the same change would break more repositories today. Known limit: when the baseline has the Go rules and two names have to change, `golyze rule rename` refuses both, and only a build from before the check can rename them one by one. Reconsider with a warning for one release if a repository in use turns out to have such names.
- Options in `.golyze.yaml` are passed as the analyzer's flags (`Analyzer.Flags`). Unknown keys are configuration errors, and so is a list, a map or `null` as a value: only the analyzer knows how its flag reads several values. Rejected: setting the flag once for each element of a list, which leaves a plain string flag with the last one.
- Rules are tested with `analysistest` and `// want` comments, like any analyzer. Whether a fix is safe is declared in `.golyze.yaml` ([#81](https://github.com/golyze/golyze/issues/81)).
- golyze builds itself again with the rule modules (self-rebuild), once per combination of rule modules in effect, and caches the binary. The rules then run in the same process, scheduler and cache as built-in rules. The key includes golyze's own build and, for every module in the combination, its `go.mod`, `go.sum` and Go sources, the files its packages embed, and the packages it imports from modules that a `replace` directive takes from a directory. The rule directory and a package of it that is imported can be symbolic links. Only the packages it uses count, so a rule module can import a package of the repository it checks without a build after every edit. The binary is built for the machine golyze runs on, also when `GOOS` or `GOARCH` name another. golangci-lint's module plugins returned stale results when the key missed a plugin's version or the source in its subdirectories (golangci-lint issues #6826 and #6950).
  - The prototype generates a main package that calls `golyzemain.Main` with the modules' `Analyzers`, and builds it in a workspace with golyze's module and the rule modules. The modules are combined with minimal version selection, as `go.work` does. When the combination fails to build, golyze prints the build output and exits with code 2.
  - That key has the paths of the files, because the binary knows its rule directories, and the compiler writes the path of each source file into it. A rule may read a file next to its source, which `runtime.Caller` finds. So one binary for all checkouts would let a rule read the files of another one ([#1107](https://github.com/golyze/golyze/issues/1107)).
    - A second checkout with the same rules still does not link again, which takes most of the time and memory of its build and 50 MB of disk. It gets an entry with its own directories and a hard link to the binary of the first. golyze puts its paths into what the binary says of the rules, such as the stack of a panic. Only the traces of Go itself, as after a stack overflow, name the first checkout.
    - Whether the rules are the same is asked of `go list` and `go env` in the generated workspace, and not told by the key above: what that key misses, such as a file for a later Go than golyze's, is at most stale in one checkout, but can differ between two at any time. The question is asked again after the build, in case someone edited a rule meanwhile. An edit that was undone by then, as by switching a branch back and forth, leaves the same content, so golyze also compares what the file system says of the files, of the directories that decide which files a package has, and of the symbolic links on the way: inode, size, and the times of the last modification and of the last change. No tool can set the last one back. When any of them differs, or was changed so shortly before the build that the clock of the file system may not tell another change apart, no other checkout gets the binary, which costs one build. These stamps are in no key, since each checkout has its own. The checkout of the edit itself keeps the binary, as before there was sharing.
    - The scan of the rules' source looks for what tells a program where it was compiled. Rules that use it get a build for each checkout, and so do those with cgo, assembly or `go:linkname`, where it cannot tell. A reader of export data in `golang.org/x/tools`, which most published analyzers import, is an exception by name: it says where it was called from only when the data is broken.
    - Results are not shared: their key has the directory of the module, as without Go rules. A rule may read a file of the repository that golyze does not follow, and would get the findings that belong to the file of the other checkout. A test has such a rule.
    - Rejected: compiling with `-trimpath`, which would take the path from the rules that need it, and passing the directories to one shared binary through the environment, which every place that starts it would have to do.
  - One binary per combination, not one per repository: a rule that fails to build stops only the configurations that use it. One binary would also refuse two modules with the same path, or two that import the same analyzer, and the modules would raise each other's dependency versions.
  - A run whose configurations use several combinations has one process for each. The golyze it starts as, chosen by the configuration of the first target, lints the packages of its own combination and those without Go rules. It starts the binaries of the other combinations as child processes, each of which lints the packages of its combination, and puts the findings together before anything that needs all of them: unused suppressions, the baseline, duplicates, and fixes.
    - Every process lists the packages and type-checks what its own packages need. The cached API hashes, facts and findings belong to one binary, so a cold run costs more with each combination. At most one child per four cores runs at a time, because each needs the memory of a run.
    - A run without changes starts no child. It checks that the binaries are still those the last run used.
    - A child reads a pipe from golyze to its end and exits, so that the rules do not run on when golyze is killed. This starts once the packages of the rule modules are initialized: an `init` function that never returns is not covered.
    - A process that a rule starts can outlive the run, and no run waits for it. One started in an `init` function also inherits the lock on the copy that `--new` lints, so golyze unlocks the copy when it is done, after the golyzes it started have ended. If the one that lints the copy crashes, those that it started in turn end by themselves, which can be a moment after the unlock. A golyze that a signal ends, Ctrl-C included, does not unlock it: the next run with `--new` then waits, without a message, until that process ends.
  - A rule module reuses another module's helpers through an ordinary import with `replace`. This is independent of `extends`.
  - A configuration that enables no Go rule runs the golyze it was started as, except that `golyze explain` of a Go rule builds it, on or off, to read its description, and `golyze run --rules` and `golyze baseline --rules` build the Go rules that are off for the linted files to look up a `local/` ID that nothing else knows. One that enables a Go rule runs the cached binary in its place: the measured overhead is one process start. golyze replaces its own process (`execve`) with it rather than starting a child, so no signal that ends golyze, `SIGKILL` included, leaves the rules running. Windows, for which golyze does not build yet, needs another way.
  - A golyze built from a checkout imports golyze from there. A release has no source tree, so it downloads the module of its own version with `go mod download`, which follows the user's `GOPROXY` and verifies checksums ([#626](https://github.com/golyze/golyze/issues/626)). The version and the commit are those the go command recorded in the binary. Rejected: carrying the source in the binary, because the build needs golyze's dependencies from the network all the same.
  - golyze's `go.mod` takes some modules from its subdirectories with `replace`, and a module's archive leaves out subdirectories that have a `go.mod`. The release downloads those as modules too, by the pseudo-version of the release's commit, since they have no tags of their own, and names them in the `go.work` it generates.
  - One of these modules is `honnef.co/go/tools`, which golyze has [a changed copy](../internal/third_party/honnef/GOLYZE.md) of. The rules are built with the copy too, since one binary holds one version of a module. A package of the copy exports what that of upstream does, with the same types, so a rule that passes its tests builds ([#506](https://github.com/golyze/golyze/issues/506)). Where golyze's checks need another result from an analyzer, they have an analyzer of their own beside it. When a rule imports a package that the copy leaves out, the error says that golyze has a copy. `rule add` refuses a package that needs one for the same reason: the published module that the `go` command sees in the rule module has it, so golyze holds the list of the copy's packages, which a test keeps up to date.
  - The build uses the profile of golyze's command, which the go command would not find for a generated main package.
  - The build can start from what a release has compiled already ([#843](https://github.com/golyze/golyze/issues/843)). For repositories without caches in CI, that build took longer than the lint: with 100 small analyzers and 4 CPUs, a run without any cache went from 28.0 to 5.2 seconds on lazygit, from 38.3 to 14.9 on prometheus and from 39.4 to 15.8 on tailscale, with the same findings. Downloading Go, for a user of another version, adds 2.5 to 3 seconds, and the archive of the release about 100 MB.
    - The archive is a build cache of the go command. The go command decides what of it fits, by its own keys, so a part that does not fit costs time and never gives a wrong binary. Its checksum is in the binary of the release.
    - Compiled packages fit one Go release only. So this build runs the Go that built the release, through `GOTOOLCHAIN`, and the rules run on that one instead of the user's. Accepted as long as a user can choose (2026-12-26). About 80 published analyzers found the same on lazygit and prometheus with Go 1.27.0 and 1.27.5.
    - The cache is shared between machines only with `-trimpath`, which hides from a rule where its source and GOROOT are. golyze gives both back, since a rule may read a file next to its source. With that flag, the go command leaves the directory of a package out of its own keys, so the one that gives the path back names the directory. Otherwise a second checkout got packages compiled in the first, and its rules read the files there. It turns cgo off, for which the archive has the standard library, only when that selects the same files.
    - Whatever is in the way ends in the full build. The reason is on stderr for a user who asked for `prebuilt`, and in the log of `-v` otherwise. An error in the rules themselves does not: a full build would say the same.
    - `GOLYZE_RULE_BUILD=auto` is the default since 2026-12-27, before golyze had users, to see it at work. `prebuilt` alone would be a poor default: it does not use what the user's build cache has. With a full build there, 100 small analyzers took 4.6 seconds instead of 1.5, and 107 published ones 21.6 instead of 12.1. So golyze asks `go list` first which packages a full build would compile, by the go command's own keys (0.2 to 0.5 seconds), and downloads only when at least 100 of them are in the archive. A rule edit after either build stays with it, as neither fills the cache of the other.
    - Nobody asked for what `auto` does, so it leaves `GOTOOLCHAIN=local` alone, gives a slow download up after 5 seconds and does not repeat a failed one for an hour. With `prebuilt`, a server that did not answer cost 20 seconds after each edit.
    - It is an environment variable, as `GOLYZE_CACHE` is: every command that needs the rules builds them, and the choice belongs to a machine. A flag would have to be on each of them, and an option in `.golyze.yaml` would hold for people and CI alike.
    - Rejected: golyze running the compiler and the linker itself, with compiled packages and both tools in the release. It is as fast, and faster with another version of `golang.org/x/tools`, but it did again what `go build` does, and got it wrong without a message: it ignored a `replace` of a module that golyze has, and took the files for a build without cgo.
    - Tests keep the two builds the same ([Both builds of Go rules](../CONTRIBUTING.md#both-builds-of-go-rules)). They fail when the build that they mean to check ended in the full one, since both sides would then be the same build.
    - It is not the default yet. What had to be checked before that found the same with v0.0.6: macOS on Intel and on Apple silicon, Alpine, a proxy with a login, a temporary directory without the right to execute, and the download from a published release.
- Running in the same process avoids a second type check: the rules see the core's own `types.Info` and facts, the cache stores their facts with the built-in rules' facts, and early cutoff covers them. The measurements are in [docs/performance-log.md](performance-log.md#go-rules).
- golyze scans the source of the rule modules while it builds them, to know what the rules' findings in a package depend on. The cache tracks the objects the package's source refers to, its facts, and its module's path, version and go line. When the scan can name all else that the rules look at, golyze tracks that too, and Go rules take part in the cutoff by referenced objects. If not, the whole combination of modules does not take part, and `golyze run -v` says which line is the reason.
  - The scan type-checks the rules and goes by permission. A rule may use a list of standard library packages, a few packages of golang.org/x/tools (the analysis API, inspect, ctrlflow, buildssa), and any package whose own source passes. Anything unknown fails the scan, which costs time and never a finding.
  - The scan looks at the declarations that a rule can run, starting from each element of `Analyzers`. Published analyzers share packages with command-line programs that load packages, and what only those programs run does not count. A type that is mentioned brings all its methods, and an `init` function or the initial value of a variable counts when it sets something that the rule uses.
  - These are what a rule may look at besides the references. The binary records which of them its rules use, and only those cost anything:

    | What the rule does | When an importer is checked again |
    |---|---|
    | Looks an object up by a name that is a constant of the rule (`Scope().Lookup("Context")`) | an object with such a name changes in a package that it imports, directly or not |
    | Reads the import list or the Go version of another package | a package that it imports, directly or not, imports something else |
    | Lists all facts, or reads a fact of a package or an object that it found in one of the ways above | the facts of a package that it imports, directly or not, change, or an object that they are about |
    | Asks where an object of another package is declared | the declaration moves to another column or file. With a rule that reads files, also when a mark in the comment directly above the declaration, or above the `const`, `var` or `type` group that holds it, or at the end of its line changes: `//nolint:x`, `@contextcheck(...)`, `Deprecated: ...`, a word alone |
    | Reads files | go.mod changes |

    - To know that a name is a constant of the rule, the scan follows strings through variables, fields, containers, calls and concatenation. Places that can share a container, a pointer or a type have one set of strings. The scan fails when a name can come from the analyzed code, from a flag, or from a function whose effect on strings it does not know.
    - The line of a declaration is left out, because most edits move the declarations below them. With the line in it, inserting one took about a second on lazygit and protobuf-go. A rule that shows a line does so in its message: when a finding of a Go rule has the line number of a declaration in a dependency that the package refers to, the package is checked again once that file changes on that line or above it. The text of the line alone does not tell that the declaration moved, since an identical line can take its place ([#862](https://github.com/golyze/golyze/issues/862)). Counting every number instead took 0.8 seconds after any edit on lazygit on the Linux runners, because `nilerr` shows lines of the package itself.
    - The comments at a declaration of the standard library are left out too ([#800](https://github.com/golyze/golyze/issues/800)), but not its file and column. The types that golyze ships name files of the machine that built them, so a run that reads them does not find the comments that a run from source finds. They change only with the toolchain, which is part of every cache key.
    - A rule still goes stale when it decides by the number of a line in another package, when it shows the line of a declaration there that the source of the analyzed package does not name, or when it depends on another file it reads (except go.mod and those marks), such as the prose of a comment there, or on state it shares between packages.
  - While a Go rule that fails the scan is enabled, a package's API hash also covers its unexported names, what it imports, and the APIs of its dependencies, and no dependency is left out of the type check. After an edit that changes such a hash, all importers are checked in one pass, since each of them has to be. Such a rule can still go stale when it depends on where a dependency declares something, too.
  - Compared before this was chosen: running only the rules that fail the scan again. It leaves the type check and the SSA of every importer, which alone take 0.3 to 0.8 seconds after an API edit on lazygit, protobuf-go and text with 4 CPUs.
  - Rule authors declare nothing. A wrong declaration would lose findings without a message.
  - A test lists the API of go/types and x/tools that leads from one package to another, so that a new Go or x/tools version that adds to it fails until someone decides whether rules may use it.
- A Go rule that keeps state between packages runs on one package at a time. golyze runs an analyzer on several packages at once in one process, and `go vet` starts a process for each, so a published analyzer can write to a package variable and never have failed: decorder ended most runs with `concurrent map read and map write` ([#684](https://github.com/golyze/golyze/issues/684)). Of 73 published analyzers that need no settings, 3 do this (decorder, loggercheck, perfsprint).
  - The scan of the rules' source finds them. It follows the values that lead to package variables, and to what the code that makes an analyzer gives to its `Run` function, through calls, fields and interfaces, and looks for writes in what can run while a package is checked. Writes that `sync.Once` lets one run do, and places that every access uses under the same mutex, do not count.
  - A rule runs together with the analyzers that it requires, but for those that golyze's own linters require too. Rules that write to the same variable, or read what another one writes, take turns. All other analyzers go on beside them.
  - `golyze run -v` names each of these rules and the line that is the reason.
  - When the scan cannot read the source, all rules run on one package at a time. A rule that only fails the scan for the cache does not.
  - What a rule leaves in a variable stays there for the next package, unlike under `go vet`. A write through reflection, `unsafe` or C is not found.
  - Rejected: running every Go rule on one package at a time, which costs all of them the parallel run for the sake of a few, and a warning from `golyze rule add`, after which the rule would still end the run.
- golyze treats the facts of its own analyzers in special ways, and knows those analyzers by the type of their facts. A Go rule may have the name of one of them.
- The facts of Go rules are gob-encoded like those of built-in rules, so a rule's fact types must be gob-encodable. A fact that is not fails the run with the analyzer's name; one whose empty value alone cannot be encoded (NilAway has such a type) is fine.
- A package reads the facts of a Go rule on the packages it imports in encoded and decoded form on every run, with or without the cache, as under `go vet`. What the encoding leaves out (unexported fields, facts on objects importers cannot name) is therefore missing from the first run on, instead of only once the cache is used. golyze prints no warning about it. The facts of golyze's own analyzers skip this step, because a test shows that encoding them loses nothing an importer reads.
- A rule that looks past the references of a package gets the standard library from its source instead of from the export data golyze carries, which leaves out what importers cannot reach.

#### go.vet files

golyze aims to read the `go.vet` files of golang/go#82464 and run the analyzers they enable, but not for now. Go 1.28 RC 1 has them behind `GOEXPERIMENT=vetfiles`. The time to start is when Go has them without the experiment, and repositories that use them ask for it.

- A repository can already share its analyzers: a `go.vet` file can name one from `.golyze/rules/` when the project's `go.mod` requires that module and replaces it with the directory (checked with Go 1.28 RC 1). [Custom rules](custom-rules.md#move-a-rule-to-a-govet-file) has the steps.
- The documentation shows a `go.vet` file as a place where a finished rule can go, and leaves the choice to the repository. No command recommends the move.
- What stands in the way of a move can be seen before it:
  - `golyze rule held` lists what golyze holds back of a rule ([#748](https://github.com/golyze/golyze/issues/748)). It lints once more, with the rule on everywhere and without comments, `ignores` and the filter for generated files, and then asks the configuration as it is about each finding. In five repositories, some rules had nothing left in golyze and failed in `go test`. Rejected: a list in the output of `golyze run`, which is for what to fix.
  - `golyze explain` and `golyze rule held` name the line where a rule can open files by itself ([#742](https://github.com/golyze/golyze/issues/742)). `go test` fails the package when the rule does open one that is not the package's own. The scan of the rules finds it, by the functions of the standard library that open a file, read the environment or change the directory. It cannot tell whether a run gets there, or which file it opens: errcheck opens one that is not the package's own only with an option. `golyze rule held` therefore does not say that `go test` fails ([#960](https://github.com/golyze/golyze/issues/960)), and the documentation lets `go test` decide.
- Moving a rule was tried on bbolt with errcheck and Go 1.28 RC 1 (2026-12-26):
  - `go test` and golyze reported the same 180 positions. After the violations were rewritten by a script and the rule was taken out of `.golyze.yaml`, `go test` passed, and failed again on a violation added on purpose.
  - A `go mod tidy` without the experiment, of Go 1.27 or of 1.28 RC 1, removes the requirement on the rules, and the next `go test` with the experiment fails. The documentation therefore tells most repositories to wait.
  - A `go.vet` file that names a published analyzer directly got `golang.org/x/tools` v0.51.0, whose `Analyzer` type `go test` refuses. It needs v0.54.0, which `.golyze/rules/` had already.
- A `go.work` file in `.golyze` that names the project and the rules, with `GOWORK` pointing to it, works without a change of `go.mod` (tried on uuid, cobra, chi, gin, fzf, bubbletea and cli/cli with Go 1.28 RC 1, 2026-12-26). In etcd and kubernetes, `go work use ./.golyze/rules` in their own `go.work` was enough, in kubernetes with `GOFLAGS=-mod=readonly`.
  - The `replace` in `go.mod` reaches importers. In a copy of uuid served as a version, it raised the `go` line of the importer from 1.24 to 1.27, and `go list -m all` failed there, because nothing serves the module of the rules. So the documentation has the workspace file for modules that others import.
  - Its price is `GOWORK` in every call. `go mod tidy` with the experiment fails when `go.mod` does not require the rules.
- Some of what the files leave out is meant to stay so: `disable` works on whole packages on purpose, and analyzers that only advise do not belong in a `go.vet` file. Options are an open question for the Go team.
- `//nolint` has no effect on the findings of `go test`, and `go vet` does not run these analyzers.

- A go.vet file has no baseline, so a rule enabled there fails `go test` until every old violation is fixed. golyze would report only what a change adds, so the rule can start working before that.
- Once golyze reads the files, a repository lists its analyzers once, in the standard place, and golyze stays an addition to what Go runs rather than a replacement for it.
- Open: how a rule enabled in both a go.vet file and `.golyze.yaml` gets its level.

#### Changing a rule

- `golyze run --new` lists a change to what a rule of the repository detects, while the rule is at `warning` or `error`. Otherwise an agent stuck on a rule could add one exclusion to the rule and pass, with no change to `.golyze.yaml` to see. It fails nothing: until [#679](https://github.com/golyze/golyze/issues/679) such a change needed an approval, which went away with [the others](#the-record-of-existing-violations-2026-12-26).
  - What counts is the module of the rule, and a premise that a `.golyze.yaml` gives it.
  - In the module every Go file counts except the tests, for all rules of the module: golyze cannot tell which rule uses a function. So do files for another system or build tag, files that the code embeds, C and assembly files, every `replace` directive but for the version that it puts in place, and the packages that the module imports from a directory that one names, or all of them when it imports none. The repository around the rules is the exception: there only imported packages count. Line ends of source files do not. The hash is therefore the same on every machine, unless git gives an embedded text file other line ends there, which `.gitattributes` prevents.
  - Dependency versions in `go.mod` and `go.sum` do not count, since those pull requests are reviewed as usual. The exception is a module that a directory replaces for one version only, since another version leaves the directory out. Such a bot also raises the `go` line, so only crossing 1.22 counts there, below which the iterations of a loop share their variables.
  - Not covered: what a Go rule reads while it runs, the code of dependencies and which version go selects, a package that only a dependency imports from a replaced directory when the rules import others of it or the rules are inside it, files in directories below a package with C code, and options in `.golyze.yaml`.
- `golyze rule rename <old> <new>` rewrites the ID in the configurations and suppression comments that mean this rule. The author changes the `Name` first, since a program that edits Go code cannot know what else uses it.
  - **A rename gives the recorded violations and the judgments of the rule its new ID, and changes nothing else.** It edits the files of the record, so what another branch brings under the old ID is left after the merge. The same command takes it over: once a configuration has the new ID, what is there under it belongs to the rule, and is no reason to refuse ([#1112](https://github.com/golyze/golyze/issues/1112), [#1123](https://github.com/golyze/golyze/issues/1123)). That includes a configuration copied from a shared module that renamed the rule ([#1110](https://github.com/golyze/golyze/issues/1110)). Until then `golyze run` reports the comments and violations, and `golyze rule stats` and `golyze rule demote` name the judgments, which no run reads. The tests are `TestRename`, `TestRenameGoRule`, `TestRenameAfterAMerge` and `TestRenameAfterACopy`.
  - An ID that a configuration, a comment, a rule or the record already has is refused as the new one, since what was allowed for that rule would then be allowed for this one.
  - `golyze run --new` reads the comments and the record before the change with the new ID. git tells which rule has another name and detects the same. When the same change also edits what the rule detects, or gives its old ID to another rule, the old findings and comments can count as new.
  - Not covered: comments in YAML files that mention the ID, and files in nested repositories, `vendor` and `node_modules`.
- A rule that fails to load, parse, or build is a configuration error (exit code 2), never skipped. ruleguard logs and skips broken rule files by default, and a Biome plugin under `overrides` never ran, with no message (Biome issue #12850). A rule that silently does not run looks like a clean result.

#### Writing a rule

- `golyze rule new <name>` writes a Go rule that passes its test to `.golyze/rules/` next to the `.golyze.yaml` in effect, and `golyze rule add <package> ...` adds published analyzers there. Both create the module when there is none, print the lines that turn the rules on at `shadow`, and do not edit `.golyze.yaml`.
- `rule add` takes packages that offer exactly one analyzer: one exported variable, or without one a single function that needs no arguments. For any other it says what to write, since a choice of settings is the user's. It works the change out beside the module and writes it only when the module builds with it. Of several packages it adds all that it can: when the module does not build with them together, it adds them one at a time to tell which one is in the way. A package can move the versions of what the module requires already, as with `go get`: `rule add` prints a line for each direct requirement that is upgraded or downgraded, and names the added versions as `go.mod` ends up with them. Rejected: refusing such an add, since another version of a shared dependency is often the only way to have both.
- Many linters have their analyzer in a package named `analyzer`, so `rule add` imports one whose name says nothing, or is taken, under the last part of its module's path. A number behind the name would tell no one which linter it is.
- `rule new` and `rule add` edit the list as text, so `Analyzers` has to be a composite literal, `append` with one as its first argument, or the list of another package such as `golyze.Analyzers`, as repositories with [shared rules](#shared-configurations) have it. The last of these becomes `append([]*analysis.Analyzer{...}, golyze.Analyzers...)` ([#1111](https://github.com/golyze/golyze/issues/1111)). For any other expression, they say how to write it. Rejected: `append(golyze.Analyzers, ...)`, which can write into the shared list's array.
- `rule add` and `rule new` learn the names of analyzers from their source and run none. Rejected: asking a golyze built with the rules, which is exact, but would run code that was just downloaded before anyone turned the rule on. A name that the source does not show is left to `golyze explain local`. Both follow a shared list to the analyzers that it takes from other modules, since a second analyzer with the name of one would end every run. They do not when code puts the list together: it can drop some of what it names, and `rule add` would refuse an analyzer that is not there.
- An unknown linter, rule or preset in `.golyze.yaml` is an error that names `golyze rule add`. golyze keeps no list of which package has which linter: it would go stale with every release.
- `golyze explain` goes by the configuration of the current directory. When a `.golyze.yaml` below has another rule with the ID, it names the command to run there ([#492](https://github.com/golyze/golyze/issues/492)). Rejected: describing those rules from above. Two directories can have different rules with one ID, and the level and the premise are of one directory.

#### Measuring a rule

The numbers come from [Rules at `shadow` over past commits](#rules-at-shadow-over-past-commits-2026-12-23).

- **How often a rule fires does not decide on it.** Two rules gained 55 and 53 findings in the same commits, of which 42 and 0 were wrong. Someone has to read findings.
- **Sample ([#161](https://github.com/golyze/golyze/issues/161)):** `golyze rule sample <rule>` picks 30 findings to read, from the code that exists.
  - With 30 findings and none wrong, the share of wrong ones is below 10% with 95% confidence.
  - Two rules of the repository with one ID, in directories of rules that the other's files do not see, have 30 each ([#851](https://github.com/golyze/golyze/issues/851)). The directory tells them apart, not what they detect: the two can have the same source.
  - It takes what `golyze run` would report in the module at any level, `shadow` and what the baseline allows included, one finding for each line of a rule. Suppressed findings are left out.
  - The choice goes by a hash of each finding's declaration, its line and its position among equal lines there. Rejected: a hash of the line alone, which picks equal lines all or none, so that 30 findings can be one line repeated. Rejected: the rule's ID in the hash, since a rename would then change the choice.
  - Waiting for new findings takes too long: 9 of 64 pairs of a rule and a repository gained 30 over the measured commits, while 30 had that many from the start.
  - It runs only that rule, and so do `golyze rule stats <rule>` and `golyze feedback` ([#735](https://github.com/golyze/golyze/issues/735)): after an edit of a Go rule, no cached result holds, and another try would cost a run of every rule. The results of one rule are entries of their own. golyze first looks for those of a run of all rules, for up to 50 packages or so, and runs all when it finds most of them, since then only what was edited is left to compute. `golyze run --rules` runs all, to tell which comments suppress nothing.
- **The bar of 10%** can be met, but by few rules as first written: 3 of 26 had no wrong finding among those read, and only one of them had 30 to read. Reading the wrong findings shows how to narrow a rule. One from a fixed bug went from 17 right of 34 to 17 of 17.
- **Judgments ([#161](https://github.com/golyze/golyze/issues/161)):** `golyze feedback <rule> <file>:<line> --useful`, or `--not-useful --reason "..."`, records what a person or an agent found.
  - Each is a new file under `.golyze/feedback/`, named by 12 random hex digits, with the hash of what the rule detects as in [Changing a rule](#changing-a-rule). Pull requests therefore do not conflict.
  - For a built-in rule it has the golyze version instead of what the rule detects, and an upgrade ends no judgment. `golyze rule rename` gives the judgments of a rule its new ID, and they go on counting when only the string after `Name:` changed. It names those of the renamed rule that do not count. A comment is part of the source, so `golyze rule new` writes none that repeats the ID ([#816](https://github.com/golyze/golyze/issues/816)). Rejected: leaving comments out of the hash, which would change the hash that every recorded judgment has.
  - It also has the rule's options. A judgment stops counting when a repository's rule or the options change, or when the rule is turned off for its file. Otherwise the judgments from before a rule was narrowed would still speak against it. A premise that does not hold in the module turns the rule off too ([#1239](https://github.com/golyze/golyze/issues/1239)): the judgments of that module would lower the rule where it still runs.
  - A judgment changes neither the result of a run nor the allowance, so it needs no review. A team can leave the directory out of its CODEOWNERS entry.
  - A judgment is of the module that has its code now. When a directory becomes a module of its own ([#1124](https://github.com/golyze/golyze/issues/1124)), golyze finds its judgments in the modules above, up to the top of the repository, and the module above counts them no longer. The baseline differs: each module has a record of its own, since it decides what a run reports, and `golyze baseline update` writes it anew. A judgment cannot be written anew. Rejected: naming the files to move, since the paths in each would have to be edited too.
  - Rejected: keeping judgments on the machine. One checkout says little, and nobody else would see them.
  - Rejected: using the reasons in `//golyze:ignore` instead. They miss a wrong finding that an agent obeyed, and `shadow` findings, which nobody suppresses.
- **Runs ([#162](https://github.com/golyze/golyze/issues/162)):** `golyze run --new` notes how the findings it showed before ended, and after how many runs.
  - Merged commits do not show this: of 1,467 findings added, 1,434 were still there at the end.
  - The totals stay on the machine, shared by all checkouts of a module, in a state directory of their own. They are not kept in the cache, which can be deleted at any time. Nothing is sent anywhere.
  - Rejected: no such log. golyze could then not say how often findings are fixed. It has no numbers across a team.
  - Only a run that looked for a finding can say that it is gone. `--rules` and targets do not matter, since `--new` lints the whole module and narrows the result. Another configuration file or build, a rule that failed, or a package that does not type-check does, and the finding stays open.
  - The same holds on another branch until a run finds it there. Rejected: to go on when the checked-out commit has the tip of the finding's branch. Changes without a commit can be in a stash, and the finding would count as removed and, once they are back, as new again.
  - A finding is known by its declaration and by hashes of its line and five on each side, which are matched with the lines of the declaration now. That tells a line that was removed from one that changed, and the line from others with the same text. Rejected: the source itself, since a rule about secrets would copy them out of the repository, and longer hashes than 16 bits, since they would confirm any guess at a weak one. 16 bits leave many candidates of a long list and few of a short one.
  - A finding on the line that took the place of its own is the same one, and so is one on the same line of another declaration after a rename: a new one, or an old one whose declaration has a new name too and at least half of the lines around it the same. When only one of the two holds, golyze cannot tell a rename from a removal, and leaves the finding open.
  - An upgrade of golyze is no `rule-changed`, as it ends no judgment: golyze does not know whether a built-in rule detects something else.
- **What counts as fixed:** the finding is gone while its rule runs unchanged at the same level, the package type-checks, the declaration still exists, the line changed, and no suppression covers it. Findings that were removed or suppressed, or whose rule changed, are counted apart.
  - This overcounts: of 98 such changes in merged commits, 60 did what the rule asks.
  - It also misses fixes on another line, such as a `defer reg.Verify(t)` added below the line of the finding. A finding that is gone while its line is unchanged is counted apart as well, since a change to other code can end it too.
  - The number is shown with both notes, and never decides alone that a rule is named or lowered.
  - Rejected: counting every finding that is gone. For 100 of 216, the declaration or the file was gone.
- **Totals ([#163](https://github.com/golyze/golyze/issues/163)):** `golyze rule stats` prints both kinds of numbers, and names the rules with more than 10% of their judged findings not useful.
  - Two rules of the repository with one ID, in directories of rules that the other's files do not see, have a row each, in the order of the directories, and each names its directory relative to the module root, which the JSON has as `Dir` ([#851](https://github.com/golyze/golyze/issues/851)). No other row has one. The numbers of `golyze run --new` stay one for the ID, since its log has no directory in its totals.
  - The share counts only findings that `golyze rule sample` had picked. Those reported on their own are mostly bad ones and are shown apart.
  - Below 30 judgments it says that there are too few, unless every finding was judged. That needs a finding, and a module that compiles, since findings can be missing otherwise.
  - A judgment counts for as long as it does for `golyze rule sample`, also after its finding was fixed or suppressed. Rejected: only the findings that the code has now. Fixing what is right would leave a rule with what is wrong.
  - A finding with several judgments from the sample is not useful when one of them says so.
  - A finding that was judged again after its function or file was renamed counts once ([#849](https://github.com/golyze/golyze/issues/849)). A judgment whose declaration is gone from its package counts with a judged finding that has its line of code, apart from the names of the two declarations, also one that was fixed since, one for one and with the same verdict where there is one. Such a judgment also counts as one with another of its line number in its file, for a finding renamed more than once. Rejected: matching by names, as `golyze baseline update` does, since findings with the same line count the same whichever pairs with which. A removed function can be taken for a renamed one. That counts fewer findings, so it can delay `golyze rule demote`, and also raise the share of not useful ones when the dropped judgment said useful.
  - It lists the rules that have a finding, a suppression or a judgment that counts, and those with judgments that a change of the rules or the options ended. It says how many these are and which of the two changed ([#1114](https://github.com/golyze/golyze/issues/1114)). An edit by hand ends the judgments of all rules beside it, and `too few` alone reads as if nobody had judged the rule. Judgments in files that the rule is off for are not among them: neither changed, and they count again once it is on.
  - A judgment that ended is no longer listed once its finding was judged again ([#1146](https://github.com/golyze/golyze/issues/1146)), since nothing is left to do about it. After a rename, it goes one for one with a finding that has its code. One whose finding is gone, as after a rule was narrowed, is listed only while no judgment of the rule counts: nobody can judge it again, and the line would stay for good. Rejected: asking to delete the files. They do no harm, and count again when an edit is taken back.
  - It says that a rule meets the bar when the share is below 10%. That is an estimate: only 30 judgments with none wrong give the 95% confidence above.
- **Lowering a level ([#164](https://github.com/golyze/golyze/issues/164)):** `golyze rule demote` lowers a style rule from `error` to `warning` when at least 30 sampled judgments are committed and more than 10% of them are not useful, over all modules that take the level from the same entry.
  - Two rules with one ID ([#851](https://github.com/golyze/golyze/issues/851)) are counted and lowered apart, in the configurations that see each. An entry that both take from one file stays at `error`, and golyze names the line.
  - It writes the change to `.golyze.yaml` and prints the numbers. A scheduled job runs it and opens a pull request with them, and a person merges it.
  - The person who merges the pull request decides. An agent asks the user before it runs the command.
  - A rule that is not marked as style is never touched. A repository marks its own with `style: true`, next to the level in `.golyze.yaml`.
  - When one entry has the mark and another one that decides for a configuration at `error` lacks it ([#985](https://github.com/golyze/golyze/issues/985)), golyze names the latter with its line. A mark that a later entry replaced counts as one that a reader sees. A configuration that sets the level only in `overrides` is named by that line, since the mark cannot be there.
  - Only the judgments of the commit that is checked out count, whatever the working tree has. Otherwise one checkout could decide by judgments that nobody else sees.
  - It changes no file of another module, so that one place decides about an entry, whichever directory a job runs in. Such a rule stays at `error` in all places, and golyze names the line and the command to run there. So does one whose level a YAML alias shares with other rules. Outside of every module, it changes the files that are in none, as at the root of a workspace without a `go.mod`. It lowers entries in files only. No preset has a style rule, and `TestPresetRulesExist` keeps it that way.
  - Modules that share an entry get the lower level together, so their judgments are added up ([#1125](https://github.com/golyze/golyze/issues/1125)). A module that alone is above 10% therefore lowers nothing when the others bring the share below. One that replaces the entry decides about its own. Each module keeps a sample of its own for `golyze rule sample` and `golyze rule stats`, since findings are judged where they are.
  - Rejected: lowering as soon as one module is above 10%. With more modules, one gets there by chance more often, and it would overrule the others. Several modules with few judgments each would never get there.
  - Rejected: only the judgments of the module that has the entry. Those of the others would never count, and without a `go.mod` at the root nothing could be lowered.
  - A module that golyze cannot lint is left out and named on stderr, although the share could be another one with it. Rejected: exit code 2, since any module of the repository would then stop a job at its root. Only an error in the module of the run ends it. Only modules with committed judgments of the entry are linted.
  - **golyze marks a built-in rule when its findings are only about layout, naming, comments, the size of code, or the choice between forms that do the same, so that leaving one can never leave a bug, a vulnerability or a performance problem. When in doubt, it does not.** The list is `styleRules` in `internal/linters/style.go`, and its test is `TestStyleRules`. Upstream tags do not decide: go-critic tags `builtinShadow` and `regexpMust` as style, which can point at a bug, and most linters have no tags. A rule whose options can forbid something, such as the keys of `sloglint/slog-style`, is in doubt.
  - The mark is not in the hash of what a rule detects. Otherwise marking a rule would end the judgments that show it to be not useful.
  - Rejected: a run that ignores the level when the numbers are bad. The same commit would give different results as judgments are added.
  - Rejected: only naming the rule. Someone would have to write the change by hand, and until then the rule keeps failing runs.

#### Running repository code

- With Go rules, `golyze run`, `golyze baseline`, `golyze baseline update`, `golyze rule sample`, `golyze rule held`, `golyze rule stats`, `golyze rule demote`, `golyze feedback`, and `golyze config show` build and run code from the repository, without asking, and so does `golyze explain` of a Go rule or of the linter `local`, also when no Go rule is on. `golyze rule rename` does so when a directory of rules that it looks at has Go rules, to learn their names. `golyze run --rules`, `golyze baseline --rules`, `golyze rule sample`, `golyze rule stats` and `golyze feedback` also do so for a `local/` ID of a rule that is not enabled for the linted files, with the Go rules that the configurations of the run and that of the start directory see. The documentation says so.
- Who starts `golyze run` chose to run it in this repository, as they run `go test` and `make` there. Claude Code asks the user to trust a folder before running the hooks it defines.
- A trust step for `golyze run`, like `direnv allow`, would add a step for every developer and CI job, and an agent can run that step itself.
- `golyze lsp` asks for trust, because an editor starts it without anyone choosing to. VS Code has workspace trust, but Neovim starts a language server as soon as a file of its language is opened, and reading someone else's code must not run it. The client names the trusted directories in `initializationOptions`, which come from the user's own settings. golyze keeps no list, so a repository or an agent in it cannot add to one through golyze.
  - A directory is compared after its symbolic links are followed, so that a link inside a trusted one trusts nothing elsewhere. This is decided anew for each check, which then runs in the directory that the links lead to: by way of a link from an untrusted repository, it would read the `.golyze.yaml` and Go rules of that one. Unsaved text below a linked directory is left out, since the go command would otherwise list the package there. What applies to a trusted module from above it, such as a `.golyze.yaml` with Go rules, runs too, as it does for `golyze run`.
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
  gocyclo/high-complexity: { level: warning, options: { min-complexity: 15 } }
  local/no-direct-sql: shadow

overrides:
  - files: ["**/*_test.go"]
    rules:
      errcheck/unchecked-error: off
      local/use-testutil-helpers: error

ignores:
  - "internal/gen/**"

builds:
  default: {}
  integration: { tags: [integration] }
```

#### Rule IDs and values

- Every rule ID has two parts, `linter/check`: `staticcheck/SA4006`, `govet/printf`. A linter with a single check still gets a check name (`unused/unused-object`). golyze's own rules use `golyze/`, and repository rules in `.golyze/rules/` use `local/`.
  - The rule ID is the key for `golyze explain`, per-rule precision metrics, suppressions, and the baseline. One shape lets all of them handle it the same way.
  - golangci-lint selects whole linters, and each linter has its own vocabulary for its checks: `checks: ["all", "-ST1000"]` in staticcheck, `enable` in govet, tags in gocritic, a `rules` list in revive.
- A value is either a level, or `{ level, options }`. A Go rule can also have `style: true` there ([#164](https://github.com/golyze/golyze/issues/164)), under `rules` only. Levels are `off`, `shadow` (record only), `warning`, and `error`.
- `warning` was `warn` until [#314](https://github.com/golyze/golyze/issues/314), so that `.golyze.yaml`, the output and the records can use one word. The output has to say `warning` where it names the level of a finding: a GitHub problem matcher drops lines whose severity is not `error`, `warning` or `notice`. With `warning` in the output and `warn` in `.golyze.yaml`, 12 of 12 edits that models made to `.golyze.yaml` were wrong, and with one word, 0 of 12. `warn` is an unknown level, also in a record that an earlier golyze wrote, and the error suggests `warning`. At the commit that `golyze run --new` compares with, a `.golyze.yaml` or a record that says `warn` cannot be read either. golyze compares without it, so a weaker configuration or a missing baseline that was already there can be listed as new. When the change removes a record, golyze stops on such a record instead. Rejected: accepting both words.
- Options belong to rules. There are no linter-wide settings: staticcheck's `dot-import-whitelist`, `initialisms`, and `http-status-code-whitelist` are each read by a single check (ST1001, ST1003, ST1013).
- A linter declares every option in code with its name, type and default (`linters.Option`), and nothing else defines options: the checks on `.golyze.yaml`, and the output that lists options, read the declarations. Each run starts from the defaults, so one process can run a linter with several sets of options.
- The top-level keys are `extends`, `rules`, `overrides`, `ignores`, and `builds`.

#### Format

- YAML only. YAML is the dominant configuration format in the Go ecosystem: GitHub code search finds about 73,000 `.golangci.yml` / `.golangci.yaml` files against about 640 `.golangci.toml` files, and goreleaser, sqlc, buf, gqlgen, and mockery all use YAML.
- golyze accepts no second format. ESLint's flat-config posts call accepting several formats "in hindsight, to not be a great idea": rules came to depend on values only the JavaScript format could express. One format also means one code path when golyze edits the file.
- Unquoted `off` is read as the string `"off"`, although YAML 1.1 reads it as `false`.
- golyze edits `.golyze.yaml` (adding rules, rule renames) while keeping comments and formatting. `yaml.v3` only finds the place, and golyze changes the bytes there: written back by the library, a file loses blank lines and alignment. It then parses the result and compares it with what it meant to write. An ID behind an alias or an escape is an error rather than a guess. Appended entries use block style even when the surrounding entries use flow style.

#### Composition

- Order: the entries of `extends` from left to right, then the file's own `rules`, then the matching `overrides`. Later entries win.
- A redefined value replaces the earlier one entirely. This covers a rule's level and options, and the `ignores` and `builds` lists. The file alone then shows the full value. The cost: overriding one option of a rule from a shared configuration resets the other options set there to the rule's defaults.
- A finding follows the options in effect for the file it is in. Linters keep their options in variables, and some rules look at several files, so golyze runs a rule on the whole package once for each set of options its files have, and keeps the findings in the files that have that set. The runs with other options start when every analyzer of the run before is done, and share its parsing and type checking.
  - Facts are computed once, for all packages. An option that facts depend on, and every option of a Go rule, whose code may read a flag only once, must have one value in all entries that turn the rule on. Otherwise golyze exits with code 2 and names the rule. For a Go rule, this is per combination of rule modules, since each has a process of its own. The check looks at the entries and not at the files they match, so that the same configuration does not fail for some targets only.
  - An entry that turns a rule `off` does not count.
- There are two presets. `golyze:recommended` has rules about mistakes (see [What golyze:recommended holds](#what-golyzerecommended-holds)), and golyze's own rules about [the comments of other tools](#comments-of-other-tools) and about [reasons](#suppressions). `golyze:modern` has the analyzers of `go fix`, in the version of the `golang.org/x/tools` that golyze links ([#1115](https://github.com/golyze/golyze/issues/1115)). Every rule in them is `error`. In golangci-lint, any issue fails the run, and `severity` only changes how output is labeled.
  - `golyze:modern` is not on by default. Its findings are true, and nobody who judged them as a reviewer asked for a change: 0 of 113. 37 of 100 pull requests that agents wrote would get one. Whether a repository wants one form everywhere is its own decision.
  - There is no `golyze:strict` and no `golyze:all`. Every built-in rule together reports 6 findings in 1,000 lines that agents write, most of them from `govet/shadow` and `govet/fieldalignment`, and what is left out has nothing in common but that it missed the criteria.
  - Each linter had two presets, `golyze:<linter>` and `golyze:<linter>/all`, until [#630](https://github.com/golyze/golyze/issues/630). They turned on rules for where they come from and not for what they report.
- The preset can leave a rule out of test files. The limit belongs to the entry that the preset has for the rule, so an entry in the file itself replaces it. If the preset had an entry in `overrides`, that would win over `rules`, and `staticcheck/SA1000: error` would have no effect in tests.
- No categories and no wildcards. In Oxlint, the per-rule settings of a shared configuration win over the consumer's categories, so a consumer's `pedantic: off` does not turn off a shared configuration's pedantic rule. A rule filed under an unexpected category can also stay disabled without anyone noticing (React Hooks' `rules-of-hooks` sits in `pedantic`).

#### What golyze:recommended holds

`golyze:recommended` is for a repository without a linter configuration. A rule is in it when all of this holds:

1. **It is demonstrated.** With the current Go release, there is a small program on which the rule reports something and which goes wrong when it runs: it panics, hangs, races, loses an error, prints a wrong result, or passes a test that should fail. Code that has no effect counts too.
2. **Nobody found ordinary code that is right and gets a finding.** When two judges accept such a program, the rule needs 20 findings from real code of which 90% are worth a change. When the program can only be a test, the rule is on outside tests instead.
3. **Nothing else reports it.** Neither the compiler nor the analyzers that `go test` runs by default do.
4. **Its findings are worth a change.** Of 4 or more from real code, every judge would ask for a change in 90%.
5. **It is the only one.** Of two rules that report each other's program, the one of `go vet` is in, because a go.vet file can name it.

That a rule reports nothing in public code, or that the mistake does little harm, does not keep it out.

How it was measured (2026-12-27):

- **Material:** 284 pull requests by agents (157,000 lines), of which 100 were not opened before the criteria and the list were fixed, 82 public repositories (52 million lines), and 706 rules. Up to three language models judged findings without seeing the name of the rule.
- **On the lines that agents wrote, the rules report one mistake and nothing else.** It is one of `golyze/json-trailing-input`, in the 100 pull requests. Of 126 mistakes that agents committed and corrected later, one of the 706 rules would have reported one, and the new rule reports another. The preset is a cheap guard against rare mistakes, and there is no evidence that it finds the ones agents usually make.
- **What it replaces:** the 144 rules before reported 28 findings on the 100 pull requests, most of them about newer forms. No judge asked for a change in any.
- **Asking for measured precision alone leaves no rule.** Four sets of criteria were written without knowledge of the present rules, by four language models, and fixed before the measurement. Each asked for more findings from real code, or for more harm, than any rule could show. Conditions 1 and 2 are the answer to that, and they were written after the first measurements.

Weak points:

- Whether code is ordinary, in condition 2, is an opinion. 30 of the 36 rules that it kept out report nothing in public code.
- Condition 3 depends on `go test`. An agent that runs only golyze is not told about a wrong `Printf`.
- The models judge harm differently (Cohen's kappa 0.37 to 0.54 between pairs), so condition 4 takes the strictest.

`govet/atomicalign`, `staticcheck/SA1027` and `staticcheck/SA9007` were not decided: they need a 32-bit machine, or a program that deletes a directory. `staticcheck/SA1011` keeps its limit to code outside tests from the measurement of 2026-12-24.

#### Lookup

- Each file uses its nearest `.golyze.yaml`, wherever golyze starts. Configurations are not merged with their ancestors. A nested configuration that wants its parent's settings extends it by relative path: `extends: [../../.golyze.yaml]`.
  - "Above" follows the path as spelled, and at a symbolic link also goes on around its target when the spelled path has no `.golyze.yaml`. By the spelled path alone, a module entered through a link would lose the configuration above it and pass. By the target alone, a linked directory would lose the configuration beside the link. That is about a repository entered through a link and a link that leads out of it: a target through a link inside the repository [is the directory itself](#explicit-configuration). A link can change its target while no file changes, so the key of a cached run holds where the working directory leads.
  - The files of a package are in one directory, so a package has one configuration. A rule runs only on the packages whose configuration turns it on. The rules that need facts run on every package for the facts, and only the findings of the configurations that turn them on are kept.
  - `go.mod` has the configuration nearest to it. A check that reports there runs when that configuration turns it on, whatever package golyze runs it on.
  - `--new` lints both sides with the current configurations: a file at the base gets the `.golyze.yaml` nearest to its place in the working tree. For a package that the change moved, that is its new place. Turning a rule on in a nested configuration therefore makes no old violation new. See [Changed files](#changed-files).
  - A cached result depends on what the configuration sets for the files of its package and on the options of the rules with facts, not on the other configurations of the run.
  - The Go rules of a configuration run only on its packages, in a process for each combination of rule modules (see [Go rules](#go-rules)). A package that the process for its combination did not lint is an error, because a rule that silently does not run looks like a clean result.
  - ESLint's flat-config posts say that "in hindsight", they would have removed the configuration cascade. Users did not notice configuration files in ancestor directories.
- The name is `.golyze.yaml`, and golyze looks for no other. It was `golyze.yaml` until 2026-12-27. The new one follows the dotfiles that Go users know, such as `.golangci.yml` and `.goreleaser.yaml`.
  - Rejected: `.golyze/config.yaml`, which would leave one entry at the root. Globs, `extends` and `${configDir}` resolve from the directory of the file, so a file in `.golyze/` would need an exception, as Cargo has for `.cargo/config.toml`. Each nested configuration would also need a directory for one file. golangci-lint has left a similar request open over the relative paths and the additional places to look ([golangci/golangci-lint#4554](https://github.com/golangci/golangci-lint/issues/4554)).
  - What this costs: `ls`, `fd` and `rg` leave out hidden files by default. In a small repository, Claude Haiku still found the file and changed the right line in 3 of 3 runs, as with the two other names.
- There is no root configuration and no `root` flag. Every key, `builds` included, can appear in any `.golyze.yaml`. A nested configuration with no `extends` stands alone.
  - Configurations with different build tags in one run exit with code 2, and the error names two of the files. This also covers a directory whose files the tags of the run leave out, which `go list` does not mention. Loading the packages separately for each distinct set of builds is what the design wants instead; it is open.
- `files`, `ignores`, and local `extends` paths resolve relative to the directory of the file they are written in, also when another configuration extends that file.

#### Scoping

- An `overrides` entry has `files` (globs) and `rules`, nothing else.
  - No `extends` inside `overrides`. ESLint's AND-merging of `files` and `excludedFiles` under `extends` in `overrides` was, in its authors' words, "confusing even to us".
  - No `builds`. Build conditions apply to a whole package, and a glob can split one.
- Globs support `!` for negation.
- A glob that ends in a name without wildcards also matches what is below a directory of that name (`internal/gen`, `**/gen`), and `./`, `//`, `x/../` and the last slash of `**/` mean nothing. People write these forms for a directory, and nothing said that they matched no file ([#420](https://github.com/golyze/golyze/issues/420)). They are taken out before anything looks at the glob, so `./**/*_test.go` too keeps test files from being loaded. A glob that starts with `/`, and a list that starts with `!`, are errors for the same reason.
- `{a,b}` in a glob stands for one glob for each case, in the order of bash. Of the 300 Go repositories with the most stars, 121 have path patterns in the configuration of golangci-lint; 34 of these use `(a|b)` in one, 25 of them inside a path, where a list takes several entries.
  - It is expanded before anything else, so the rules for a whole glob hold for each case: `../` in front, a directory name at the end, and `**/*_test.go`, which keeps test files from being loaded. A list that is rewritten with braces makes no `weaker:` line.
  - Rejected: a glob library, `github.com/gobwas/glob` or `github.com/bmatcuk/doublestar`. They read the braces while they match, where these rules do not reach. golyze would still have to expand, and the library would replace only the translation into a regular expression. Most mistakes with globs were not in that, but in which path of a file they are matched against: of 13 that were fixed, doublestar would have avoided three.
  - A mistake is an error where bash takes the brace for a part of a name, as it would match no file: braces without a comma or without their other half, and a space beside a comma. A glob can stand for at most 100, since each is matched against every file; the largest one in those repositories stands for 24.
- A glob with `[` or `]` is an error. Other tools read `[ab]` as alternatives, golyze took it for a part of a name, and nothing said that it matched no file ([#982](https://github.com/golyze/golyze/issues/982)). Only one of those repositories needs a class to choose between Go paths, and `{a,b}` can say the same. With support, a real name such as `api/[id].go` would mean `api/i.go` and `api/d.go`. `?` stands for the character.
- A glob of a file in `extends` matches files outside the directory of that file only if it starts with `../`. The path of such a file starts with `..`, which a leading `**` or `*` would match, so `**/*.go` in an extended `lint/base.yaml` hid the findings of the whole repository ([#980](https://github.com/golyze/golyze/issues/980)). `**/*_test.go` there keeps only the test files below that directory from being loaded.
  - Git does not matter for this. While it was only so in a subdirectory of the repository, the same `lint/base.yaml` hid every finding of `svc` when both were submodules, or without git.
  - `golyze run` names a glob without `../` that matches no file below that directory ([#1102](https://github.com/golyze/golyze/issues/1102)). After the change, a rule that `**/*.go` turned on in `lint/base.yaml` was off everywhere, and the run passed. Files in the directories that `./...` leaves out, links to a directory included, do not count unless the glob names the directory: the rules of a shared configuration are in `.golyze/rules` beside it. golyze says nothing about a glob with `../`, since only a walk of the repository could tell, nor about one in a file above the linted ones, which several modules can share and which need not match in each. It says nothing either when the list has the same glob with `../`, as the two together are about every file. `golyze baseline update` names the same globs ([#1275](https://github.com/golyze/golyze/issues/1275)): with an override that no longer matched, it took the findings of that override out of the record as if they were fixed. What the update records stays the same.
  - The file of `--config` can be outside the repository, to serve several. Its globs, and those of files that it extends in its directory, can then match every linted file without a `../`, which `**/*_test.go` does. In a subdirectory of the repository, also in a submodule ([#1044](https://github.com/golyze/golyze/issues/1044)), they are like those of `extends`.
    - A glob such as `api/**` still starts from the directory of that file. A CI job that copied the configuration of the repository there, so that a change cannot rewrite it, passed with the rules for `api` off ([#1212](https://github.com/golyze/golyze/issues/1212)). `golyze run` names such a glob, but only when it would match a linted file from the root of the repository or the module, and no other glob of the list does so. A glob for another repository that shares the file is not named in this one, where nobody has anything to do about it. For a file above the repository, one is not named either when something beside the repository has the name that the glob starts with, since it can be meant for that.
    - Rejected: reading the globs from the root of the repository, since one file would then mean different files by where it is used, and `../repo/api/**`, which works today, would no longer match.
- `ignores` takes globs. The key keeps its name although `//golyze:ignore` hides a single finding: asked to leave out a directory or to hide one finding, agents chose the right one in all 11 runs that finished.
  - Files with the `// Code generated ... DO NOT EDIT.` header are excluded by default. This holds for Go files. golyze also reports in assembly files (`.s`), where `govet/asmdecl` and `govet/framepointer` report, and generated ones are not excluded ([#799](https://github.com/golyze/golyze/issues/799)): those rules look for mistakes, not style, and `go vet` shows their findings. In arrow-go, at the commit of the benchmark corpus and for linux/amd64, the 6 findings of `govet/framepointer` are all in generated assembly, and `go vet` reports the same ones. `ignores` leaves such files out. golangci-lint keeps no finding in assembly.
  - Ignored files are still type-checked as dependencies. Only their diagnostics are dropped.
  - One finding can still be in a generated or ignored file: that a package has a type or syntax error, or was not analyzed because it uses a type that does not exist, or because of cgo or an import cycle (see [Exit codes](#exit-codes)). A run must not pass on a package that does not compile, such as one with a mistake in an action of a goyacc grammar, whose output is marked as generated ([#522](https://github.com/golyze/golyze/issues/522)). The rules that need types do not run on such a package, so passing would also hide findings in its hand-written files; `go build` and golangci-lint fail on it too. Reconsider if the failure between an edit and regenerating the code often gets in the way, or if golyze fails on a generated file that `go build` accepts. What the go command refuses a package for is kept the same way, though golyze still analyzes such a package where it can. That includes the package name in a test file which `**/*_test.go` keeps from being loaded, since `go build` fails on it too ([#1038](https://github.com/golyze/golyze/issues/1038)). A syntax error is reported in every such file, since type errors in other files often follow from it, and they would be all that a reader sees ([#1015](https://github.com/golyze/golyze/issues/1015)). Any other reason goes there only when the package has no such finding in another file, since dropping it would hide that the hand-written files were skipped too. A package with only ignored files gets none.
  - `.gitignore` is not read, so the linted files match the files Go builds. `go list ./...` already skips `testdata`, `vendor`, and directories starting with `_` or `.`.
- Test files are always loaded. To skip them, add `**/*_test.go` to `ignores`; golyze then skips loading test variants of packages. Any other glob that covers test files only drops what is reported in them. A rule for test files only is enabled in an `overrides` entry for `**/*_test.go`.
- `builds` names build conditions (tags, GOOS). With several, golyze would load packages once per build and merge the diagnostics, labeling those that appear only in some builds.
  - A single load cannot cover every file: pairs such as `wireinject` and `!wireinject` define the same names.
  - Packages whose files do not depend on the conditions should be able to share cache entries across builds (not yet measured).
  - golyze implements one build. For another, run it again with `GOFLAGS=-tags=...` or `GOOS=...`. A `GOOS` and `GOARCH` for which go has no port end the run, with the message of the go command ([#1230](https://github.com/golyze/golyze/issues/1230)). `go list` takes any names, so with a misspelled `GOOS` in CI the run left out the files of that system and passed. The answer is that of the `go env` which every listing asks for the settings: a list in golyze would refuse a port that a newer Go adds.
  - A `-tags` in `GOFLAGS`, set in the environment or with `go env -w`, replaces the `tags` of every `builds` for the run, so configurations with different tags do not clash in it. `-tags=` gives the build without tags. The go command lets its command line win over `GOFLAGS`, but golyze takes `builds` as the build of a repository and `GOFLAGS` as that of one run: otherwise the way to lint another build does nothing where `builds` is set, and a named file that only that build has passes unchecked ([#491](https://github.com/golyze/golyze/issues/491)).
  - `golyze run --new` names each changed file that the build leaves out, such as one behind `//go:build integration` ([#59](https://github.com/golyze/golyze/issues/59)). `golyze run` does not: rclone has 124 such files, most of them for another OS, and would list them every time. The skill has an agent check such a file with `--new` for the whole module ([#1104](https://github.com/golyze/golyze/issues/1104)). Rejected: naming the file without `--new`, which reports its old issues as if they were to fix, and with it, which passes when the change broke a caller in another file.
  - `golyze baseline update` does say it ([#1098](https://github.com/golyze/golyze/issues/1098)): a record made on macOS lets a run on Linux fail, and `the record matches the code` hid that. The last line of an update has the number of the files each time, since it would claim too much without. The files, with the `GOOS` or tags that build them, are named only when there can be something to record or to lower in them: those that the change touched, those of a package of which the update lowered the record, and all, as a number and three names, when the change edited a `.golyze.yaml` or old findings were recorded. A change that is committed on the default branch, or in a repository without a remote, touched no file, so only the lowered number shows that a function moved in a file of another build. In other runs nobody has anything to do about them. A file counts only when it has a declaration that is no import and a build that this Go release can make has it, so not a `tools.go`, one with `//go:build ignore` or one for an older release.
    - Assembly counts too ([#1232](https://github.com/golyze/golyze/issues/1232)): a record made on arm64 let `govet/asmdecl` fail on amd64, and nothing said that `f_amd64.s` was not read. It counts only where a rule is on that reads the assembly of a build, which any Go rule can do, and with a function in it, so not a file that is there only to allow functions without a body. The setting that golyze names has to build a Go file of the directory as well, since go builds no assembly without one. A lower number of Go code does not name the assembly of its package, as no finding moves between the two; otherwise each fix in such a package would ask for the other build.
  - The `next:` line of an update says when to stop ([#1147](https://github.com/golyze/golyze/issues/1147)). On a branch that edits a `.golyze.yaml` each run names the files of the other build, and an agent that followed the line went back and forth. Once for each build is enough while the runs only add to the record. A run that took findings out may have dropped what only another build finds in a file that both have, so its line asks for the other builds again. It may have no line, since a build that leaves no file out has none to name: a function that only `x_linux.go` calls is unused on macOS, and the run for Linux takes that finding out. So the line of the other runs says it too: after a run that takes findings out, once more for the other builds. Rejected: leaving the line out once the record has the other build. A record does not say which build an entry is from, and two files can declare the same name, so golyze would call a build recorded that never ran, and CI would fail as before #1098. Also rejected: noting on the machine which builds ran. It would not know of a run elsewhere, which the line proposes, so the text would still be needed.
    - When two builds each find something in a file that both have, no order of the updates ends, and the line of an update that takes findings out says what does ([#1229](https://github.com/golyze/golyze/issues/1229)): a `//golyze:ignore` at the finding, or its code in a file of its build. Where `golyze/unused-suppression` is on, it names only the second, since the other build reports the comment. Rejected: an entry for each build ([#1096](https://github.com/golyze/golyze/issues/1096)), since a build that nobody recorded would then fail on every old finding.
  - Where a name is undefined, golyze names the file outside the build that declares it, its constraint, and the tags to set if tags alone bring it in ([#1094](https://github.com/golyze/golyze/issues/1094)). In temporal, an undefined name was the only sign that a tag is missing. The lines are below the finding and not in its text, which `--new` compares and `--fix` reads. They are worked out in each run after the cache, since no result depends on such a file, and a run without an undefined name reads nothing for them. For another system golyze gives no command: the declaration for this one can just as well be what is missing.
  - `golyze init` does not copy the `-tags` of `GOFLAGS` to `builds` ([#1269](https://github.com/golyze/golyze/issues/1269)). It did while it also recorded findings, since the record was of the code with them.
- Not in the configuration: the Go version (read from `go.mod`), output format, concurrency, issue limits, and diff-only modes. These are CLI flags (see [Command line](#command-line)), because agents, humans, and CI want different output from the same repository.

#### Shared configurations

- Within a repository, `extends` takes a file by relative path. It resolves no modules, and it does bring the rules defined next to that file (see [Where rules live](#where-rules-live)).
- **`extends` does not read a configuration from a Go module** ([#84](https://github.com/golyze/golyze/issues/84), decided on 2026-12-26). Repositories share without it:
  - A module of the team exports its analyzers as a list, and `.golyze/rules/rules.go` of each repository is one line: `var Analyzers = golyze.Analyzers`. `go.mod` and `go.sum` pin it, and Renovate found that `go.mod` without settings of its own.
  - The same module holds a `.golyze.yaml`, which each repository copies, commits and extends by path. It carries levels, options, overrides and `ignores`, and the repository's own file can replace each of them. After a copy that turns a rule off, `golyze run --new` lists it.
  - What this costs is the copy: an update of `go.mod` does not bring the new file.
- That copy is all that reading the module would save, and golyze would have to fetch, verify and update a dependency of its own for it:
  - Nothing like `go.sum` covers an entry of `extends`. In a prototype with a private module, a version whose content was replaced turned a rule off, and the run passed. The same replacement stopped a run that had the module in `go.sum`. For a public module, the checksum database would notice.
  - Pinning through `go.mod` does not work when nothing imports the module: `go mod tidy` removes a plain `require`. A `tool` line survives, but `tool` is meant for commands.
  - Renovate needs a setting of its own for `.golyze.yaml`, and Dependabot cannot read it.
- A module with analyzers is not the safer way to share. Its code runs in `golyze run` with the environment of the user or the CI job, and a new version can bring any code. This holds for every Go rule that a repository adds. A copied configuration file runs nothing.
- Of 16 golangci-lint configurations that public projects share between repositories, most held a selection of linters, their options and excluded paths. Ten also exclude findings by the text of the message or of the line, which golyze leaves out on purpose.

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

//golyze:ignore errcheck/unchecked-error,gosec/G104 best-effort cleanup, see #123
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
- golangci-lint considers its `//nolint` code frozen and plans to deprecate the directive (#6261, #6962). golyze does not honor `//nolint`, `//lint:ignore`, or `#nosec` (see [Comments of other tools](#comments-of-other-tools)).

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

- Only `//golyze:ignore` and `//golyze:ignore-file` suppress diagnostics. Two kinds of comment would leave agents and reviewers to know both, and the old one names linters, which hides more than was meant. The comments that golangci-lint and its linters honor hide nothing, whatever the rules in `.golyze.yaml` say. For a linter that reads them in the syntax trees, golyze takes them out of the copy that the linter gets (`internal/linters`).
- `golyze/foreign-suppression` reports each of them, and every other `//lint:ignore` and `//lint:file-ignore`, whether or not it stands at a diagnostic. An agent that writes `//nolint` out of habit is told in the same run what to write. The comments of other tools are golangci-lint's `//nolint`, and those that one of its linters reads by itself, such as `#nosec`, `//revive:disable`, `//exhaustruct:ignore`, `//exhaustive:ignore` and `ginkgo-linter:ignore-*` (`internal/suppress` holds the list). An analyzer that a repository adds as a Go rule still honors the ones that it reads by itself. Comments that tell a linter what the code does or what to check, such as `//exhaustive:enforce` and `//bodyclose:handled`, keep working.
  - The message names the comment to write in that place, with the rules at `warning` or `error` that report where it covers and that the old one names. `//nolint:<name>` also names the Go rule `local/<name>`, since a repository that moves a linter to `golyze rule add` still has the comments for it ([#1078](https://github.com/golyze/golyze/issues/1078)). golyze goes by the name alone: it does not know which linter an analyzer with another name was. They are taken from the whole run, so one message is enough for them. A diagnostic about a comment of another tool, such as a missing period at a `//nolint`, is not among them: it is gone once the comment is replaced. `staticcheck/ST1000` stays, since without the comment it reports that the doc comment is missing. Diagnostics that only the old comment reached, such as those in the body of a function, are not in that comment: a `//golyze:ignore` belongs at their own lines. When a `//nolint` is only for such ones, the message names these lines. A comment that would go above the `package` clause is a `//golyze:ignore-file`.
  - With nothing to suppress, the message says that the comment can be removed ([#1234](https://github.com/golyze/golyze/issues/1234)). A comment to write with placeholders for the rule and the reason, as it had before, is invalid when pasted, and in three public repositories most comments got it. The message speaks of the errors and warnings of this run alone, since a rule that is `off` or at `shadow`, or another build, may report there. When rules could not run on the package, it does not say that the comment can go.
  - It is `error` in `golyze:recommended`, since a comment without effect misleads whoever reads it.
  - The option `allow` lists the comments to leave out, by their first word. It is for repositories that run another tool on the same code, such as gosec for `#nosec`. It does not bring their effect back.
  - `//golyze:ignore golyze/foreign-suppression` works, for a single comment that another tool needs.
  - Three places name the option `allow` for a repository that keeps the other linter (2026-12-26): `golyze baseline update`, when it records such comments, the README and the skill `golyze`. Setting it stays the user's choice. Agents (Claude Sonnet, 8 runs each, on cobra) set it in 8 of 8 with the README, and proposed it in 8 of 8 with the skill or the line, which `golyze init` printed then.
  - Decided against: `golyze init` does not write the option when it finds a configuration of golangci-lint. A repository that moves away would have to remove it later, and nothing would say so. The message of the finding does not name it either: that changed nothing in 8 runs.
- There is no option to honor the comments. A flag or an environment variable would let whoever runs golyze turn them on again.
- `nolintlint/directive` was a rule about `//nolint` and is gone. `golyze/unused-suppression` and `golyze/suppression-reason` are about golyze's own comments.

#### New suppressions and weakened configuration

- `golyze run --new` lists each comment that a change added, and each thing that makes golyze check less ([Tooling](#tooling)), after the findings. Neither fails the run ([#678](https://github.com/golyze/golyze/issues/678)).
- Until [#679](https://github.com/golyze/golyze/issues/679), three rules failed the run until a file with an approval was committed. [The record of existing violations](#the-record-of-existing-violations-2026-12-26) says why they went away and what is given up.
- The rules about suppressions (`golyze/suppression-reason`, `golyze/unused-suppression`) cannot be suppressed inline.

### Baseline

#### The record of existing violations (2026-12-26)

Built in [#678](https://github.com/golyze/golyze/issues/678) (the list of `--new`), [#679](https://github.com/golyze/golyze/issues/679) (the end of approvals) and [#680](https://github.com/golyze/golyze/issues/680) (the record and its commands).

**Purpose.** In a large repository with several teams, old violations cannot all be fixed at once. A `go.vet` file fails `go test` on every finding, so an analyzer cannot be turned on before the code is clean. The record lets it work from the first day. Once a rule has nothing left, moving it to `go.vet` is a matter of taste.

**Decisions**

- **A violation in code that the change wrote cannot be recorded.** It is fixed, or gets a comment with a reason. Of 2,592 changes to the ESLint and Oxlint records of 206 public repositories, 61 raised the numbers together with source changes and without a change of configuration or dependencies. In 3 of 6 that were read, new code had been recorded.
- **One command, `golyze baseline update`, replaces `record`, `move` and `compact`.** Since it refuses new violations, making the record match the code is safe, and an agent can run it without asking.
  - New means that the code before the change did not have the violation, and that the change wrote or edited its declaration. The first half alone is wrong: 45 of 1,909 violations that commits added were on lines that the commit did not write, mostly because something became deprecated.
  - Counting is not enough either: in a prototype that compared numbers, one violation fixed in a file made room for a new one.
  - A finding that the change causes in code it did not touch, such as a caller of a function that became deprecated, can be recorded. `golyze run --new` lists each rule whose record grew.
  - Code that is moved and rewritten in one change counts as new. In a prototype, that happened in 3 of 26 commits that only moved violations by their messages; 6 others of the 26 did contain new code.
  - Code that a change brings back together with its entries is [not new](#code-that-a-change-brings-back).
- **One file per rule**, `.golyze/baseline/<rule ID>.yaml`. Two branches that turn on different rules merge, and a finished rule is a file that is gone.
- **The pull request that fixes a violation lowers the record.** Forgetting it fails nothing, and `golyze run --new` still reports a violation that comes back, unless [its old code](#code-that-a-change-brings-back) does. The command touches only what the change touched, so that branches do not collide over unrelated entries. *This may be looked at again.*
- **`golyze baseline` lists what is left** per rule, and per directory for one rule. Teams of `CODEOWNERS` are not read: one directory often has several.
- **Approvals go away**: `golyze approve`, `golyze/new-suppression`, `golyze/weakened-config` and `golyze/missing-baseline`. The record of violations does not need them, and they stopped a run also after everything was recorded. Of 120 commits in 40 public Go repositories that added a suppression comment, 100 had a legitimate reason, and an approval stops all of them. A required reason stops 40 of the 100, until it is written. No other linter was found that asks for an approval.

**What is given up**

- An approval deters. Of Claude runs that were told to hurry, 5 of 6 suppressed a difficult finding without approvals, and 0 of 6 with them, although 3 of those did not finish.
- Where nobody reviews, nobody reads what `--new` lists. golyze does not promise to protect a change that is merged without a review.
- After a new violation was pushed to the default branch, `golyze baseline update` can record it. It looks like one that an upgrade of golyze found.

**Measurements.** 1,347 commits of temporal, cli and spicedb were linted with 16 rules, and the records replayed.

| | Per file | Per declaration |
|---|---|---|
| Commits that fail although their messages show nothing new | 10 | 26, of which 6 did contain new code |
| Old findings shown beside a new one | 3,060 | 761 |

Entries stay per declaration: old findings beside new ones made agents turn vet off (see [Repository rules next to go.vet files](#repository-rules-next-to-govet-files-2026-12-22)), and one command repairs a rename.

| Branches | Commits that edit the record | Conflicts |
|---|---|---|
| 9 merges old | 77 (5.7%) | 2 (0.15%) |
| 90 merges old | 77 (5.7%) | 12 (0.9%) |

- With a job on the default branch that lowers the numbers, 26 commits edit the record and 12 conflict as well. The job also needs a token that can write, and someone to merge its pull request every week.
- These repositories get two to eight commits a day, so the conflicts of a larger one are an estimate.
- With the commands of before and with the refusing one, 16 of 16 agent runs that turned on two rules and added a method were right. The refusal rests on what people did, not on what agents did.

**Rejected**

- **ESLint's form**, one file with counts per file and rule: every fix has to edit it, and recording again accepts new violations. Oxlint, PHPStan, RuboCop, detekt and Rush Stack accept them too; betterer refuses unless asked.
- **No record, only `--new`**: a run over the whole module keeps failing on old violations, and a checkout without history cannot run it.
- **Keeping `golyze baseline record`, `move` and `compact`, and refusing only in `record`**: that record had one snapshot for each package and files with random names, which a scheduled job folded in. They avoid conflicts for few pull requests, and hide which rules are finished.
- **Comparing with the merge base alone**, without a committed record, as what decides whether a run fails. On a branch that agents push to directly, the merge base moves with each push, so a committed violation stops being new.
- **`merge=union` and custom merge drivers** for conflicts. GitHub does not document support for them in pull request merges, and users report that it ignores them (community discussion #9288).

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

- **An entry** is a package directory, a declaration and its file, with the number of violations. Entries are sorted, one a line, so that a change is easy to review.
  - The directory is the one from the module root, and `.` for the root package. ` [test]` after it marks the external test package. Go's own `internal/db_test` could also be a directory.
  - Declared names are written as in the source: `Open`, `(*Client).Close`, or the name of a package-level type, variable or constant. Receivers have no type parameters: `(*List).Push`. A declaration of several names goes by the first. In a group (`const (...)`), a comment at the end of a line counts for the declaration that ends there, and what belongs to none of its parts goes by the first name.
    - Until [#1089](https://github.com/golyze/golyze/issues/1089), that comment went by the first name of the group too. A comment removed from one line then made room for a new one on another, also with `--new`, and a name added above the first one failed the run on lines that nobody edited. Rejected: reading an old entry for the new name, which would keep that room for as long as golyze does it. `golyze baseline update` moves the entries once.
  - `@<file>` names the file of the declaration. A finding outside a declaration, such as one about an import, has only `@<file>`, and one in `go.mod` has `@go.mod`.
    - Files that never build together, such as `x_linux.go` and `x_windows.go`, can declare the same name. Until [#1096](https://github.com/golyze/golyze/issues/1096) they shared a number, the larger one, so a new violation in the file with fewer passed, and the entry stayed after its own file was fixed, for as long as the other declared the name.
    - The price is that an entry goes stale when its function moves to another file or its file gets another name. `golyze baseline update` takes the number along, as after a rename, and a run that fails because of it names the command.
    - Rejected: the file only for names that several files declare, since adding a file for another system would then change the entries of the first one; an entry for each build, which records most violations once per build and depends on which ones a team runs; and the build constraint in place of the file, which changes with every edit of the constraint.
    - An entry without a file, from an older golyze, allows nothing. `golyze run` says so and names the command, which writes the record again, once for each build that golyze checks. Rejected: reading such an entry for every file, which keeps the shared number for as long as golyze does it.
  - Line numbers are not recorded, so edits elsewhere in the file do not invalidate entries. Message text is not used either: golyze rewrites messages when it ports rules.
- **A number** is from 1 to 1,000,000. What golyze cannot read is an error (exit code 2), and so is a record of an older golyze: the message says which directories to delete.
- **Judgments and commands** write an entry with its rule, as in `internal/db:TestOpen:staticcheck/SA4006`. Import paths and rule IDs have no colon. They name the file only where the declaration does not say enough, for `init`, `_` and what is in none: a judgment is of one finding, whose line it has, and stays when the function moves to another file.
- **What golyze prints or writes cannot be steered by the files**, which come with any pull request. A symbolic link in them is an error, since golyze would write or remove files outside the repository through it. So is an entry with control characters. A line that names a declaration that is gone is printed only for names without spaces and shell syntax.

#### How the record is compared

- When an entry is above its number, all of its diagnostics are shown, as in ESLint and SwiftLint: a run without git cannot tell the new one. `--new` can.
- `error` and `warning` findings count, and the entry does not say which level they had. `shadow` findings, syntax errors and type errors are never recorded or hidden.
- [Related information](#output) of a Go rule on the line of its finding counts too, although golyze does not show it. Without it, the numbers in existing records would allow new findings. That of a built-in rule does not count.
- With a file as the target, the numbers of its whole package count, and only the findings in the file are reported.
- A diagnostic above the record names `golyze baseline update` only when a declaration with recorded violations of its rule is gone from its file, or its entry has no file: the entry of the same declaration in another file, or else the one whose number and name are the most alike. The hint can be wrong. Following it does no harm, since the command refuses new code. A declaration in a file that git tracks and a sparse checkout leaves out is not gone, neither here nor in the number of recorded findings that are gone ([#1218](https://github.com/golyze/golyze/issues/1218)). Here golyze goes by the file alone, while the command also reads it from git: in a partial clone, a run would have to fetch it. A run that asked git this records the index file beside the files of the record, so that the next one notices a pull or a switch that removes the file from git and touches nothing else ([#1273](https://github.com/golyze/golyze/issues/1273)). A `git status` that rewrites the index costs one slower run. Rejected: to ask git in every run, which more than doubled the time of one without changes. The command starts with the settings of the build that a file with the finding needs, as for findings in code that the change did not edit ([#1144](https://github.com/golyze/golyze/issues/1144)). So do those in the lines about what is gone and about a raised `go` line. Without them, the command takes the old entry out on another system and cannot record the new one there, and no later run names a command.

- **A number that is too high** lets a new violation pass until it is lowered. Two pull requests can leave one without a conflict, when one turns a rule on and the other fixes a violation of it.
  - `golyze baseline update` lowers a number in code that the change did not touch to the larger of the record at the base and the code. What the base has too stays, so that pull requests do not edit unrelated entries, and the last line says how many violations of such code are gone ([#1039](https://github.com/golyze/golyze/issues/1039)).
  - `golyze run` names the command for those only when no Go file differs from the base. On a branch with other changes the command does not lower them, so the line could not be cleared, and an agent might edit the record by hand.
- **A conflict in the record is resolved by `golyze baseline update`** ([#1040](https://github.com/golyze/golyze/issues/1040)). It takes the record at the base for the files in conflict, with the IDs that rules have now, and applies the change to it. The side of the default branch is `--theirs` in a merge and `--ours` in a rebase, so telling the user to take it led to the wrong one. In a prototype on 25 merges and rebases that conflicted only in the record, the wrong side gave a right record in none, and in all 25 with the limit above.
  - It does not write the index, and prints the `git add` instead.
  - With targets or `--rules` it refuses: the other entries would go back to the numbers of the base.

#### What counts as new code

Two halves decide it: the comparison of `--new` finds the violations that the code before the change did not have, and the text of declarations tells whether the change wrote the code.

- **In another declaration, a violation counts as the old one only when the text of its line is the same.** Otherwise one that was fixed would make up for one that was added in another function of the file. Within a declaration, the rule and message are enough.
- **A declaration is renamed or moved** when it is gone and a new one has the same text apart from the name, or more than half of its lines. Its old name in messages and lines is taken for the new one, so that violations of `gocyclo/high-complexity`, whose messages name the function, are followed too.
  - A message can also have what the rule makes of the name: `staticcheck/ST1003` suggests a better one. So what is left after comparing messages is compared without them, by the rule and the text of the line in the declaration, one for one ([#1211](https://github.com/golyze/golyze/issues/1211)). Rejected: finding the forms of a name in messages, since each rule has its own.
  - A new name is an edit for what is still left: of the whole declaration that has it, since its cause can be on another line, as for a method that became `String` and formats its receiver, and elsewhere of the line with the name. That needs the findings of the old code. For a declaration from a module that the run did not lint, or a package that did not type-check, the finding can be an old one and is recorded as before.
- **A declaration counts as edited** when its text differs, without the space around lines. One that only moved within its package is not. Of files for different builds that declare the same name, each has its own declaration, so a copy for another system is new code.
- **In a package that did not type-check before the change**, golyze has no findings from before, only the text of declarations. A violation above the record in a declaration or import that the change wrote or edited, in a file that was there before, makes `golyze baseline update` write nothing and exit 2, as without the code before the change ([#845](https://github.com/golyze/golyze/issues/845)). One in a declaration that the change did not touch is not in new code, and is recorded. Rejected: refusing every new record in such a package, which would stop turning a rule on, renaming a function, or recording what regenerated code causes while a test does not type-check at the base.
- **While a merge is in progress**, the base is the merge base of the default branch with `HEAD` and the commit that is being merged, taken together (`git merge-base <default> HEAD MERGE_HEAD`), which is the one of the merge commit. What either side has from the default branch would otherwise look like the change's own: all that the default branch brings when it is merged, and what `HEAD` has of it when a branch that forked earlier is merged.
- **During a cherry-pick**, `golyze baseline update` compares with `HEAD` ([#1092](https://github.com/golyze/golyze/issues/1092)). The branch that takes the commit is often not the default one, and the record at the merge base lacks what only that branch has. A rebase picks commits too, but there `HEAD` has a part of the change, so it stays with the merge base.
- **What commits of the change recorded** is not refused again: a release branch never merges, so its own findings would stay new code for good ([#1092](https://github.com/golyze/golyze/issues/1092)). That holds for the number that the record at `HEAD` has more than at the base, and for code that is as it was in the last commit that changed the record of the rule. In later code the room that a fix left would hide a new violation. An entry that is not committed is taken out, and the output says so and how to keep it ([#1149](https://github.com/golyze/golyze/issues/1149)). Rejected: keeping it, since golyze cannot tell what `--base` recorded from a number that was raised by hand for the change's own violations.
- **A refusal names the revision** that it was measured from, and after those from the merge base, one line per run names `--base` ([#1093](https://github.com/golyze/golyze/issues/1093)). On a release branch, all that the branch added since it forked is refused, and the change at hand may have written none of it. The line asks for the commit that the change started from, since a later one would record the change's own violations. It is left out with `--base`, and when the base is `HEAD`: no commit has the refused code then.
- **Without a remote**, `golyze baseline update` compares with `HEAD`, since there is nothing else to compare with. `--new` stays an error there: it would say nothing about committed code.

#### Code that a change brings back

The revert of a fix has to be possible in a hurry, and the violations in it were accepted before. So a finding in code that the change wrote is not new when the baseline of the working tree has room for it, and a commit had the declaration with the same text and a baseline with at least the present number for it ([#1117](https://github.com/golyze/golyze/issues/1117)). `golyze run --new` and `golyze baseline update` share the decision.

- **Only states of the branch count**: the reference of the comparison and its first parents. Otherwise a pull request could add a violation with an entry in one commit and take both out in the next, and a later one could bring them back.
  - With rebase merges, the commits of a pull request are themselves on that line, so there this way is open. It is accepted: it takes two pull requests, the first one shows the entry in its commits, and git does not tell which commits came together.
- **It does not matter whether the fix lowered the record.** Where it did not, the same text is the old violation all the same. Another violation in the room that the fix left is reported.
- **The output names the commit** that had the code, and the one that changed it. Old code that is typed again passes too, and a reviewer can tell from the commits whether it was meant as a revert.
- **The history is read only for a finding that would fail and has an entry.** One `git log` for the file and the record lists the commits, and the text of the file is read only where the record had the number. When no commit has it, that took 0.13 seconds in golang/go (65,740 commits) and 0.6 to 1.3 seconds in kubernetes (60,333 first parents).
- **What is missing in the clone is not fetched**, since git would fetch one object at a time. The finding is reported, and stderr says why.
- **When the revert does not bring back the entry, the user writes it.** That is so after a conflict in the record, where `golyze baseline update` takes the numbers from before the change, and when a later update took out an entry that the fix had left ([#1216](https://github.com/golyze/golyze/issues/1216)). The command refuses the finding, and says which line to write when a commit had the code with that entry. It does not write the line itself, since nothing shows whether the change is a revert or has old code again.
  - For this, it reads the history for every refused finding. When a part of the history is missing, it says so only after a conflict: elsewhere most refused findings are new code, and the advice to fetch the history would not help with those.
- A declaration that was edited since, and a file, package or rule that got another name since, are not followed. Neither is one that the record of the time has [without its file](#the-files). A rename of the rule in the change itself is. The way for them is an override in one pull request that the next one removes.
- Rejected: accepting any entry that the change writes, with which a new violation passes; an option or a comment that names the commit, which has to be found out while the revert is urgent, and which an agent can write too; and only documenting the way with two pull requests.

#### What an update leaves alone

- A finding whose file is in no main module of the run, as in a dependency that is a target or where a Go rule reports in the standard library, has no record to go into. The command writes the rest, lists it with why and exits with 1, instead of saying that the record matches while `golyze run` still fails on it ([#831](https://github.com/golyze/golyze/issues/831), [#852](https://github.com/golyze/golyze/issues/852)). Such a finding does not tell which package it is of, so with targets golyze lints their packages alone once more, and lists what that run reports: a path target covers no such file, and the first run has all of each module. Rejected: a new form of record entry for such a file.
- It shrinks only what the run could see. Entries stay as they are for a rule that is `off` in the configuration used or whose premise does not hold, a package that does not type-check or imports one that does not, and a declaration in a file that the build, `ignores` or its `Code generated` header leaves out. golyze parses every Go file of the package for this: a declaration that is not in the file of its entry is gone. An entry of an assembly file or `go.mod` names the file, and stays when the run did not analyze it, as for another `GOARCH`.
  - The one exception is `--drop-off-rules`, for an override that is meant to stay ([#747](https://github.com/golyze/golyze/issues/747)). It drops an entry whose rule the configuration turns `off` in its file, or, for a declaration that is not there, in every Go file of the directory, or, with no Go file left there, for a file that would be in it. The configuration of each file alone says so, also of a generated file, a file that the build leaves out, an assembly file that the run did not analyze and a file of `ignores`: an override is written by path, so it says the same for every build. It keeps the entries of a rule at `shadow` or whose premise does not hold, of files of `ignores` where the rule is on, and of a package with a file that does not parse. `golyze baseline` counts what the flag drops apart as `(off)`, with the entries of a package that does not parse where the rule is off in every file of its directory, which the flag keeps until it parses, and as `(ignored)` what removing a line of `ignores` would bring back. Rejected: reaching only rules that an override turns off; a rule ID as the flag's argument; dropping the entries of `ignores` where the rule is on; and keeping those of generated files and of files that the build leaves out, which no run of any build reports while the override stands.
  - A file of a rule that this golyze does not have stays too ([#1101](https://github.com/golyze/golyze/issues/1101)). When a team has mixed versions, the older one meets rules that the newer one recorded. It cannot tell them from rules that golyze removed, and an agent that runs the command commits what it changes. So the output names the version and the file, and somebody who knows that the rule was removed deletes it. `--drop-off-rules` keeps the file as well, and a conflict in it is an error, since its numbers cannot be made to match the code. The rules under `local/` are in the same commit as the record, so one that does not exist was removed, and its entries go. Rejected: dropping the file with a message, which loses the record before anybody has read it.
  - A directory with a `go.mod` of its own is not in the module, so its entries go, whatever the change did there ([#1085](https://github.com/golyze/golyze/issues/1085)).
  - A violation at `shadow` still counts as there, so lowering a rule for a while does not lose its entries.
  - A violation that only another build finds, in a file that both builds have, is lowered away. golyze cannot know that build.
    - So `golyze run` does not name the command alone for such an entry ([#1223](https://github.com/golyze/golyze/issues/1223)). It called the finding gone in each run on the system that does not have it, and whoever followed the line broke the check of the other one. The line now says that another build can still have the finding, with the setting of one, when the build leaves out Go files and one of the builds that have them has the file of the entry. An entry of a file that is deleted or that only this build has keeps the short line. The build is worked out when golyze lints and is kept with the result, so a run without a change is as fast as before. Rejected: noting in the record which build an entry is from, see [#1096](https://github.com/golyze/golyze/issues/1096); and leaving the line out, since a fixed finding would then stay recorded and make room for a new one.
  - Whether a suppression is unused shows only while the rule it names is at `warning` or `error`, so `golyze/unused-suppression` keeps those of a rule that is `off` or `shadow`.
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

- A target is a path, with or without `./`: a file, a directory, or a directory with `/...` for all below it. An import path of the module works where no such path exists. This holds for every command that takes targets ([#309](https://github.com/golyze/golyze/issues/309)).
  - Without targets, a command covers the module that the current directory is in, and at the root of a `go.work` workspace without a `go.mod` all of its modules. No flag changes that. `golyze run` linted `./...` before, while `--new`, `golyze baseline` and `golyze baseline update` covered the module, so the scope depended on the flag. What `--fix` writes, `golyze baseline update` records and a printed command covers is never more than that scope.
    - Rejected: the current directory and below for all, as in golangci-lint. `golyze run --new` would pass although the change has findings elsewhere. In 848 commits of 9 repositories, 67 had new findings. From one of the directories that such a commit edited, 76 of 150 runs reported nothing. A conflict in the record also needs the whole module.
    - In a directory without a module and a workspace, `golyze run` fails and names the command for the module of each target, or for the nearest modules below ([#1222](https://github.com/golyze/golyze/issues/1222)). The error of the go command proposed `go mod init`, a second module beside the one with the code. The search reads at most 2,000 directories, as the directory can be a home directory. Rejected: linting those modules, since each needs a run of its own without a `go.work`.
    - Rejected: all modules of a workspace, wherever golyze runs in it. In a module that `go.work` leaves out, it would lint the others and pass.
    - The cost is that `golyze run --fix` below the root also changes files elsewhere. In restic without a baseline, that was 36 of 38 files from `internal/repository`. Of 84 answers that agents gave from the flags alone, 71 took the current directory for the scope, so `--help` states the rule.
  - Targets were Go package patterns before, where a word without `./` is an import path. So `golyze run internal/...` linted the packages of that name in the standard library, reported findings there that nobody can fix, and left out the module's own `internal`. golangci-lint reads the same words as paths, and so do the file targets of golyze.
  - Outside the source tree of the go command, the standard library is no target ([#393](https://github.com/golyze/golyze/issues/393)). A name such as `net/http` that is no path in the current directory, and a wildcard that matches such a package, is a usage error that says how to lint it on purpose. Findings in the Go installation look like findings of the change, and nobody can fix them there. `all` and `...` are refused also where they mean only the module, or the first import, or a setting of the go command, would turn a run that passes into an error. A path into the installation, and every target in its source tree, work.
    - The message names that way, since agents need it. Of 8 that were to try a rule on `net/http`, all got there with it, and one gave up without it.
    - Rejected: a flag such as `--allow-stdlib`, which an agent can add to get past the error. It is easy to add later.
    - Rejected: to accept `std` alone, which nobody types by accident. It would allow the whole library and refuse the one package that a rule crashed on.
    - Rejected: to leave the standard library out of `all`. What remains are the dependencies, whose findings the user cannot fix either.
  - Rejected: every target is a path, as in golangci-lint. `golyze run example.com/m/internal/db` worked, and findings, `go list` and `go test` name packages that way.
  - The cost is that a directory hides an import path, or a name such as `work`, that worked before: in the module `app` with a directory `app`, `app/...` is the directory and no longer the whole module. When the directory has no packages, the error says so and names the path to use instead.
  - A wildcard within a name is a path when a directory matches it, and else an import path: with a directory `examples`, `example...` is that directory and no longer all of a module `example.com/m`.
  - A target without `./` is no path when a part of it cannot be in an import path, such as a name with a space. With `./` or without it, golyze cannot lint such a directory (see below).
  - A target that starts with `...` is matched against import paths as before. It names no directory, and as a path `.../lib` would leave out a `lib` directly in the current directory.
- Where the file system ignores letter case, golyze takes the working directory, targets and configuration files by the names that the disk lists ([#956](https://github.com/golyze/golyze/issues/956)). Globs, the baseline and the state directory compare names, so `./API` for the directory `api` was linted with other rules and recorded twice. What the disk calls `Util` and git still `util` has the name of the disk in findings and in the record, and that of git where a change is compared ([#1007](https://github.com/golyze/golyze/issues/1007)).
- For a file, golyze loads and type-checks the file's whole package and reports diagnostics for that file only.
  - golangci-lint, staticcheck, and `go vet` load a lone file as a package of its own, so symbols from the package's other files are reported as undefined (golangci-lint issue #1574). An agent passes exactly that: the edited file.
  - ESLint with typescript-eslint and `oxlint --type-aware` behave the same way: given one file, they resolve types across the project and report diagnostics for that file only (checked locally).
  - Problems that an edit causes elsewhere, such as a broken caller in another package, are not shown. `golyze run --new` reports them.
- A named Go or assembly file lints its package and reports the findings in the file. One that is ignored, generated (a Go file), excluded from the build, part of a Go rule under `.golyze/rules`, neither a Go nor an assembly file, or an assembly file where go builds no Go file is not linted, and the exit code is 0, so a hook can pass every edited file. When nothing is left to lint, the last line of the run says why ([#316](https://github.com/golyze/golyze/issues/316)): `golyze: pass: nothing to lint: README.md is not a Go file`. A path that does not exist, or that has no packages, is a usage error, and the message says what to type instead where golyze can tell. It proposes only what names a package. So is a directory or package that is named and whose Go files the build all leaves out, also beside other targets, as `go vet` fails on it: it passed with 0 packages, which looked like a check ([#957](https://github.com/golyze/golyze/issues/957)). The files on disk count, since go lists no test files where tests are off. One whose files `ignores` all matches passes, and so does `golyze baseline update` with a named file of such a directory, which it lints as a package.
  - Rejected: exit code 2 when nothing is left. With an edit hook that ran golyze on a `README.md`, an agent reported an error of the hook after a correct edit in 3 of 3 runs, and in none of 3 with exit code 0.
  - A named file that go cannot load from the current module, such as one of a nested module, is a usage error.
  - Type and syntax errors elsewhere in a named file's package are reported too. The package's analyzers are skipped, so hiding them would make the file look clean.
- A module below the current one is not linted. The last line of the run names it, and the exit code does not change ([#316](https://github.com/golyze/golyze/issues/316)).
  - Named are the modules in directories that a `...` target would cover without their `go.mod`: none in `testdata`, `vendor`, a directory that starts with `.` or `_`, or one that an `ignore` directive leaves out. Those inside another nested module are named too, so that a script which runs golyze in each of them misses none ([#973](https://github.com/golyze/golyze/issues/973)). A file or a single package as the target names none. Of more than three, the line has the number and the first three.
  - The target `work` names the modules below the directory of the `go.work` that it does not use, and the one in that directory ([#1225](https://github.com/golyze/golyze/issues/1225)). CI runs it to check the whole repository, and passed in silence over a module that nobody had added. Outside of every module, where no `ignore` directive can leave a directory out, golyze does not look into `node_modules`, nor into another repository without a module of the workspace: a `go.work` can be above many clones.
  - With `--new`, the line names all modules that the change has a file in, first and by their own count ([#1227](https://github.com/golyze/golyze/issues/1227)). In a repository with 151 other modules, the first three did not have the changed one, and an agent had to find it in the diff. A removed file counts, since the code that used it is still there. One that no run reads, as in `testdata` or `vendor`, does not.
    - Rejected: at most three of these too. The one left out would be code of the change that nothing checked.
  - Agents were asked whether a repository passes lint whose only finding was in such a module, 8 times each. Without the line, all of them said yes. With it, all named the module that was not linted, and half linted it too.
  - Rejected: exit code 2. All agents noticed that as well, but a run at the root could then never pass. Of 135 repositories, 67 have more than one `go.mod` outside `testdata`.
- A directory whose name cannot be in an import path, such as `a b`, is not linted, because go cannot import its package and lists it without its files ([#357](https://github.com/golyze/golyze/issues/357)).
  - A target that names such a directory, or a file in it that golyze would lint elsewhere, is a usage error: the run would lint nothing of what it was given.
  - For a `...` target above it, the last line of the run names it as it names a module, and the exit code does not change, so that a run works with `node_modules/@s/x` in the module. A directory without a file to lint is not named, so `ignores` and an `ignore` directive in `go.mod` keep it out.
- `golyze run --rules <ID>` ([#378](https://github.com/golyze/golyze/issues/378)) reports and fixes only what the named rules find, so one rule can be fixed at a time. With `--fix`, it narrows the fixes too. The last line names the rules, so that such a run is not taken for one of all rules. `golyze baseline` has the same flag. A configuration of its own for `--config` would have to repeat the options and `overrides` of the rule.
  - All rules still run, and only what they find is narrowed. So a comment of another rule is not taken for unused, and the run shares the cache of a full run.
  - It turns no rule on: an unknown ID, or a rule that is off for every linted file, exits with 2. Syntax and type errors are reported all the same.
- Each file uses its nearest configuration, as described under [Lookup](#lookup).

#### Exit codes

[Exit codes](cli.md#exit-codes) lists them. All commands use the same three codes: 0 is done, 1 is a fault in what was checked, 2 is that golyze could not do what it was asked.

- There is no code of its own for code that could not be analyzed ([#315](https://github.com/golyze/golyze/issues/315)). The line between that and wrong usage or configuration did not hold: without a `go.mod`, `golyze run` exited with 2 and `golyze run ./x` with 3, and a `.golyze.yaml` that does not parse gave 2 and such a `go.mod` 3. A run that lints only part of the code exits with 2 even with `error` diagnostics, since it is not the result that was asked for. Packages with a type error or a failure of cgo are the exception: golyze reports them as findings, so the run exits with 1.
- `--deny-warnings` makes warnings fail, as in Oxlint ([#99](https://github.com/golyze/golyze/issues/99)). `warning` stays a level for introducing a rule gradually.
- Syntax and type errors in the linted code are problems in the code that the agent fixes, so they are exit code 1. golyze reports them first and states which analysis was skipped: the last line of the run and `Outcome` in `json` name the packages ([#514](https://github.com/golyze/golyze/issues/514)). A package that imports one with a syntax error gets a finding at its import when the targets leave out the package that has the error, or `ignores` all of its files, so that the run does not pass ([#958](https://github.com/golyze/golyze/issues/958), [#1037](https://github.com/golyze/golyze/issues/1037)). Otherwise no finding tells that of such a package, nor with `--new` of one whose errors are old. A run without `--new` that did not analyze a package and has no error to show for it fails with a finding at that package, which says that this is a bug in golyze. The causes known so far were found one at a time, each after runs that had passed ([#766](https://github.com/golyze/golyze/issues/766), [#958](https://github.com/golyze/golyze/issues/958), [#979](https://github.com/golyze/golyze/issues/979), [#1037](https://github.com/golyze/golyze/issues/1037)). A package without an error of its own is skipped too when it uses what another package declares with a type that does not exist, and golyze reports the first such use in it, outside generated and ignored files if there is one. go/types can also report an error about correct code there, such as a call of a method that the missing type would have, or a constant from `unsafe.Sizeof` that overflows ([#650](https://github.com/golyze/golyze/issues/650)). golyze leaves out the errors in code that uses the type and keeps the others, which the author can fix right away; the package gets the line about the missing type when none is left. A size of such a type has no value, as for a type from C. Skipping every package that imports one with type errors, as `go vet` does, would hide the findings of most of a module while a central package is being edited. staticcheck also reports compile errors as diagnostics; golangci-lint uses a separate code (7).
- Code that needs a newer Go than golyze was built with ends the run with exit code 2 and no findings ([#741](https://github.com/golyze/golyze/issues/741), [#847](https://github.com/golyze/golyze/issues/847)): a `go` line or a build constraint of a later release, or a package of the standard library of a later release that does not parse or type-check, apart from the error that says it needs that release. What `go/types` says there is no finding of the code, and `golyze/typecheck` sent agents to lower the `go` line. A newer toolchain alone does not end the run, since golyze reads most of its standard library (all but `net/http`, `net/url`, `mime/multipart` and what imports them, with Go 1.27 and 1.28 RC 1). With Go rules, the message names the `go` line of the rules ([#1244](https://github.com/golyze/golyze/issues/1244)): it works for every way to select a Go. Rejected: building the rules with the Go that the module selects, since each `toolchain` line would then need a build of its own, also where golyze reads the code without it.
- A failure of cgo on a package is reported like a type error, with the message of the C compiler or the cgo tool: a missing header or C compiler, C code that does not compile, a name that C does not declare ([#119](https://github.com/golyze/golyze/issues/119)). It can also be a problem of the machine, but the other packages can be linted all the same, which ending the run would hide. The finding is at the line that the message names, at the `#include` for an error in a header, and else at `import "C"`. A package that needs what cgo would have made of another one is not analyzed, and golyze repeats the reason there, since the other one can be a dependency that the run does not lint. An error in a C file of the package, a library that is missing, a `pkg-config --libs` that fails, or a refused flag for the linker or the C++ compiler does not keep the Go code from being checked and is not reported. For a package that is left to the go command alone, they do: an error in the C code or of the linker is then reported at the package. With `CGO_ENABLED=0`, go leaves files that import "C" out of the build, and so does golyze.
  - A flag for the C compiler that the go command refuses and a `pkg-config --cflags` that fails are reported in the same way ([#364](https://github.com/golyze/golyze/issues/364)). For a package that is left to the go command alone, any refused flag and any failure of pkg-config are. The cause is often the same as for a missing header, a library that the machine lacks. Before, such a failure ended the run, also when it was that of a dependency whose C types nothing used.
  - Rejected: ending the run so that nobody overlooks the failure. The finding cannot be suppressed or recorded in the baseline, so the run exits with 1 until it is fixed.
- An import cycle is a type error at each import of the cycle, in the packages that the targets match ([#340](https://github.com/golyze/golyze/issues/340)). The go command names one package of the cycle, and which one depends on the targets, so a run on a single package, or one with `--new`, could miss it. Of cycles that share an import golyze reports the shortest, because one import between distant packages can close thousands. When no target is on the cycle, such as one between packages of a replaced module, the error is at the imports in the targets that lead to it. It is reported in a generated file too when the package has no other error.
  - The cycle is taken out of the package graph where the graph is built, so nothing that walks the graph has to expect one.
- What the go command refuses to build is a type error in its words ([#416](https://github.com/golyze/golyze/issues/416)). An import that go has no file of, such as of a module that is not required, has its message at each import, since `go/types` only says that the package name is empty. The import of a program or of an internal package and a `//go:embed` pattern without a file get no error from `go/types`: the error that go puts on the importing package is reported where go puts it, and the package is analyzed all the same, since its types are complete. A missing asset that a build step writes would otherwise hide every other finding in the package. A `//go:embed` pattern without a file fails the run also when a build step has yet to write the file, as in a checkout without the built frontend, and no comment suppresses it: `go build` and golangci-lint fail there too. A placeholder file that the pattern matches or a build tag on the embedding file avoids it. Reconsider with a rule of its own, which can be suppressed, if repositories turn up that can use neither.
- What only the compiler or `go test` refuses is a type error too, in their words, as far as a change of ordinary code runs into it: `//go:embed` and `//go:linkname` directives, functions without a body, and the signatures of tests and a second `TestMain` ([#1013](https://github.com/golyze/golyze/issues/1013), [#1014](https://github.com/golyze/golyze/issues/1014)). Neither go/types nor go list looks for these. Running the compiler would find all of them, but takes the time of a build. Other misplaced directives of the compiler, and limits such as the size of a stack frame, are left to `go build`.
- An error of go/types that names several places, such as `F redeclared in this block`, is one finding at the first of them, with the others in its text ([#975](https://github.com/golyze/golyze/issues/975)). A file of another package is named by its directory and name only, since the types of the standard library that the binary carries have paths of the machine that built it.
- An error in the imports of a file, such as a half-typed one, is the only error of its package, apart from other syntax errors, other imports that fail and a failure of cgo on it ([#479](https://github.com/golyze/golyze/issues/479)). go lists none of the imports of such a file, so golyze has no types for them. The other errors of `go/types` in the package can then be false, such as an undefined name from a package that is called other than its path ends, or a missing method of an embedded type, and nothing tells which are. A real one is reported once the import is right, as with `go vet`. go stops reading imports at the first other declaration, so an import below one counts as such an error too. An error below the imports does not hide the type errors.
- A Go rule's finding without a position, or in a file that is neither a Go file nor `go.mod`, ends a run with exit code 2 that names the rule, at `warning` and `error` ([#408](https://github.com/golyze/golyze/issues/408)). A comment cannot suppress it and the baseline has no declaration to record it by, and dropping it would make the code look clean. At `shadow` `golyze run` leaves it out without a message, since the code that brings it out is often written by someone who cannot fix the rule. `golyze rule sample` and `golyze rule stats` name the rule, the package and the reason, still show the other findings and exit with 0, and `stats` does not say that such a rule meets the 10% bar. Rejected: exit code 2 at `shadow`, as for a rule that panics. A panic leaves the analysis incomplete, while here every other result is whole, and the failure also stopped `golyze rule sample` for other rules. Reconsider with a warning in `golyze run` if rules are raised without looking at either command and then break runs.
- No flag changes what an exit code means. golangci-lint's `--issues-exit-code` can make "diagnostics found" indistinguishable from "the linter failed".

#### Fixes

- `--fix` applies safe fixes. `--fix-suggestions` also applies fixes that may change behavior. There is no third level for dangerous fixes. Which fixes are safe is decided per rule, and `.golyze.yaml` can change it ([#81](https://github.com/golyze/golyze/issues/81)).
  - A built-in rule's fixes are suggestions unless a list in golyze names them as safe. A rule outside `modernize` joins the list when its fixes change nothing a program does, error texts included, and delete no comments but those that suppress nothing. The first list is `nlreturn`, `wsl`, `wsl_v5`, `whitespace` without its two options that delete comments, and the `modernize` rules that `go fix` runs by default.
  - The `modernize` rules that `go fix` runs by default are safe, except those known to change a result, output or what `go vet` reports in code that nobody wrote to show it, such as a public repository or the code of a user's report ([#911](https://github.com/golyze/golyze/issues/911)). The fix of `atomictypes` changes what a program prints and adds findings of `govet/copylocks`, and that of `waitgroupgo` hides calls from `govet/testinggoroutine`, both in public code. Rejected: that they change nothing a program does, since fixes such as those of `slicescontains`, `mapsloop` and `slicessort` differ only in code written to show it, such as a nil pointer that the loop never read or a NaN.
  - `modernize/slicesbackward` is left out as an exception, because its fix changes what a loop does when the body changes the slice ([#473](https://github.com/golyze/golyze/issues/473)).
  - The fixes of the repository's own rules are suggestions. The key `fix` of a rule's value says `safe` or `suggestion`, and is an error for a rule that offers no fixes. Which built-in rules offer some is a table in the code, which a test compares with the source of the analyzers.
- A fix that golyze does not apply because of what it edits, such as a file of another package or one that imports `"C"`, keeps the reason in place of its edits, and a run that asks for such a fix prints it ([#411](https://github.com/golyze/golyze/issues/411), [#526](https://github.com/golyze/golyze/issues/526)). Otherwise the author of a rule sees the same output as for a diagnostic without a fix. A run without `--fix` prints nothing about it.
- The fix of `govet/fieldalignment` is left out where a literal without field names could give its values to other fields ([#1217](https://github.com/golyze/golyze/issues/1217)). The code can compile with the values swapped, since a constant fits several types. The types of the package tell its own literals. In the files beside it that the run has no types for, every literal without keys that has as many values as the struct has fields counts. A struct whose fields are all exported, and whose type another package can name, is never reordered. Rejected: looking for its literals in the packages of the run, which would miss those of other modules, and adding field names to the literals, which can be in files that golyze does not write.
- A fix that deletes a comment with the code is applied, and a line gives the comment ([#476](https://github.com/golyze/golyze/issues/476)). Leaving such fixes out would keep most rewrites of a loop or a closure from real code, where nearly every block has a comment. No line gives a comment that the finding starts at and covers, such as one of `modernize/plusbuild`: someone who follows the line would write it back ([#738](https://github.com/golyze/golyze/issues/738)).
- Of fixes whose edits overlap or touch, one is applied, and the others are left for the next pass. Two insertions at one place are not joined, since the right order is not known. The same edit from two fixes is made once.
- A run lints again after each pass, ten times at most, and writes the files once at the end. `--fix` and `--diff` share all of it, so the diff is what `--fix` writes.
  - The new text of a pass is in real files, in a temporary directory, which take the place of the originals in the package graph. An overlay for the parser alone is not enough, as with [`--new`](#changed-files): linters and Go rules open files themselves. A copy of the module would be, but every package would be analyzed again, since cache entries hold the paths of the files. Here the packages without a fix keep their entries. Reported positions name the originals. A golyze that lints a part of the run for its Go rules gets the same texts, and tells which packages no longer type-check.
  - A run can take any such text, also that of an editor's unsaved files ([#297](https://github.com/golyze/golyze/issues/297)). A file that is not on disk yet is linted with the package of its directory, and cgo compiles edited cgo files from the text. A file that is in no package of the run, such as one that a build constraint leaves out, fails a pass of `--fix`, since nothing would check the fixes in it. An editor keeps such a file open while others change, so a caller can ask instead for a run that leaves it out and names it. Nothing is reported in it then, also not about the file on disk, whose positions need not fit the text.
  - Each pass, and the report on the written files, is a golyze process of its own, because linters keep state for the whole process.
  - Fixes can undo each other: two checks of `wsl_v5` want a blank line at a place and want none ([#418](https://github.com/golyze/golyze/issues/418)). A run ends when a pass leads to text that it had before, since all that follows would repeat. Of the texts in the circle, it keeps the one with the fewest fixes, so that a place that the checks disagree on stays as it was where possible, and another run changes nothing.
  - A fix is listed as fixed when the text at the end has it. golyze follows the place of each edit through the passes and leaves out what was undone. Comparing the lines of the first and the last text would not tell which of several fixes on a line is left.
  - With `--new`, the findings that existed are matched with those of a pass over the lines that the fixes moved, by the same steps as over the change.
- Code that stopped type-checking is never written. After each pass, golyze looks at the linted packages that type-checked before.
  - A fix after which a file imports a package twice is left out before it is applied ([#848](https://github.com/golyze/golyze/issues/848)). Analyzers add such an import under another name when a declaration hides the one that the file has, as a parameter `maps` does, and the fixed code then has a finding of `staticcheck/ST1019` that no `--fix` ends. golyze does not add one itself either, for a fix that leaves the imports to it. Making ST1019 accept such an import was rejected: it would have to tell why each import is there.
  - A use of a standard library symbol that a fix adds and the file's Go version does not have counts as an error too ([#739](https://github.com/golyze/golyze/issues/739)). go/types checks with the standard library of the installed Go and accepts it, while the Go release that `go.mod` asks for cannot build it. The symbols are those of `govet/stdversion`, applied also below go1.21, where that rule is silent. A file can have such uses before the fixes, so golyze counts them by file and symbol, and lints the files without fixes only when the fixed text has one.
  - It first repairs the imports from the type errors: it removes the ones that are unused, and adds a package of the standard library when only one has the name and everything taken from it. A later major version, such as `math/rand/v2`, counts only when no other package of the name has all of it, so that `json.Marshal` still means `encoding/json`. Only import lines change, so a file that `gofmt` would change is not formatted, as `goimports` would do.
  - If a package is still broken, golyze leaves out each fix whose own text has a type error and lints again ([#736](https://github.com/golyze/golyze/issues/736)). On caddy, two fixes of errorlint declared a variable twice: the search by rule lost 9 fixes of the two packages and took 12 lints, and this takes 6. A fix that is at fault for an error elsewhere is left for the search, and one that is not at fault can be left out for an error that another fix caused in its text.
  - If a package is broken even so, golyze tries the fixes of the rules in halves on top of those that hold, until it finds the rules at fault. It drops those in the broken package, or in the ones it imports, for the rest of the run. Dropping whole passes instead would let one bad Go rule keep every other fix out.
  - The line about a dropped rule gives the first type error with its place in the fixed text ([#461](https://github.com/golyze/golyze/issues/461)): the match to repair can be in another file than the one that a reader looks at.
  - A package outside the run is not checked: for a named file, that would mean loading every importer in an editing hook.
- Linters write fixes for `gofmt` to clean up: `nlreturn`, `whitespace` and `wsl` put a line end between the indentation and the code, and `embeddedstructfieldcheck` adds a blank line too many, which it then reports again. golyze formats only a file that was formatted before, `\r\n` line ends aside, so it corrects such an edit itself: one that leaves nothing but line ends leaves one blank line at most, and the indentation as it was ([#472](https://github.com/golyze/golyze/issues/472)). Formatting every fixed file was rejected, because the diff would hold lines that no finding is about.
- Files are replaced by renaming a new one over them, below the module's directory opened as a root, so a run that is stopped leaves no half-written file and no symbolic link leads out of the module. golyze first checks that all files can be written and are unchanged.
- One function writes the files of `run --fix`, `init`, `rule new`, `rule add`, `rule rename`, `rule demote` and `baseline update`, all of them or none. It writes every new text beside its file before it renames any, and when a rename or a removal fails, it puts back what it changed and names what it could not. A new file takes its name by a hard link, which, unlike a rename, takes the place of nothing. A file that nobody can write is left alone, except one of the baseline. Since each file is replaced, its directory has to be writable, and a hard link to it keeps the old text. Rejected: writing in place, which a stop leaves half written.
- A run without the flags counts the findings with safe fixes. The count is stored with the result, so a run without a change does not read the fixes.
- `--diff` prints the changes instead of writing them. It combines with either. Stdout holds the diff and then the outcome, which `git apply` and `patch` accept, also from a pipe, so the other lines that `--new` adds go to stderr. The exit code is that of a run without the flags. Until [#316](https://github.com/golyze/golyze/issues/316), stdout held only the diff, and a run that had nothing to change but did not pass printed nothing.
- Applied fixes are reported one per line, separately from the remaining diagnostics. Otherwise an agent that writes an import and its use in separate edits does not see that the lint between the two edits removed the import.
- The exit code reflects the remaining diagnostics: 0 when everything was fixed, as in Ruff.
- Fixes with placeholders (rustc's `HasPlaceholders`) are never applied.

#### Output

- `--format text|json`. There is one text form, for people and agents alike, and golyze does not detect agents ([#316](https://github.com/golyze/golyze/issues/316)).
  - `--format agent` was the default when golyze found an agent's environment variables. The same finding then had another word order and another limit than for the person next to the agent, and tests found no reliable difference for agents between the forms.
- golyze does not switch formats in CI. Oxlint switches to GitHub annotations under `GITHUB_ACTIONS`, but the same command should print the same output locally and in CI. For annotations on a pull request, a workflow can register a problem matcher, which reads the `text` format.
- `text` prints each diagnostic as a line with the location, level, message and rule ID. The level is there for a reader and a problem matcher to tell an error from a warning. Messages can quote code of several lines, so line breaks become spaces, and other control characters and bytes that are not UTF-8 are escaped. Every command prints file names and other text from the repository this way, without quotes, so that a path looks the same in every line and can be pasted ([#764](https://github.com/golyze/golyze/issues/764)); a name with a line break is then written like one with the characters `\` and `n`. Only `json` has the text as the rule gave it. Applied fixes get their own lines. There are no source excerpts.
- The last line of `golyze run` is its outcome, such as `golyze: fail: 48 errors, 31 warnings in 3 packages` ([#316](https://github.com/golyze/golyze/issues/316)). `json` has it in `Outcome`, with the same numbers.
  - A clean run and a run of warnings gave no sign that golyze finished, and a run that failed on a finding without a fix printed nothing under `--diff`. Output without the line was cut or lost.
  - `pass`, `fail` and `error` stand for the exit codes 0, 1 and 2. A run that stops early still ends with the line. A usage error of the flags themselves is no run and has none.
  - It counts the linted package directories, and the findings at `error` and `warning`, also those that a limit left out. What the run did not list, lint or analyze follows, such as what `--new` or the [baseline](#baseline) hides.
  - `json` has the facts as fields and not the line as a string, like the rest of the report.
- Every diagnostic of a line is shown ([#1031](https://github.com/golyze/golyze/issues/1031)), in `text`, `json`, `--new` and `golyze lsp`. Until then golyze kept one per line, as golangci-lint does (`uniq-by-line`), and did not say that it left others out. There is no option to go back.
  - The commits that introduced the limit in golangci-lint give no reason. oxlint, ESLint, Biome, Ruff, Clippy, ktlint, staticcheck and go vet all print every diagnostic of a line.
  - What it hid was mostly about other problems. On 20 repositories of the benchmark corpus, it hid none of the 203 findings of `golyze:recommended`, 666 of 18,248 (3.6%) with nearly all built-in rules, and 1,082 of 46,617 (2.3%) with published analyzers as well. One agent read a random sample of 60 of the last ones: 57 were about another problem than the finding shown.
  - Agents needed more runs with it. They fixed a module in which 11 of 23 findings were hidden. All 64 runs fixed everything:

    | Output | Runs of golyze, Claude Haiku (10 each) | Claude Sonnet (6 each) |
    |---|---|---|
    | One finding per line | 3.0 | 4.7 |
    | One per line, and the number hidden | 2.1 | 5.8 |
    | One for each range | 2.1 | 2.3 |
    | Every finding | 2.0 | 2.5 |

  - Rejected: one per line with the number of hidden ones. Claude Sonnet went looking for them with `--rules` and `--format json`.
  - Rejected: one for each range. Of 95 findings that shared a range with another one, about a third were about another problem, such as `bodyclose` and `noctx` on one call.
  - Of type errors, a line shows those that `go build` prints, which leaves out a message that the line has twice in a row.
  - A line with a syntax error shows one syntax error and nothing else, since the type errors there often only follow from it ([#1012](https://github.com/golyze/golyze/issues/1012)). A syntax error after the first of its file is only counted in the first one's text, and is listed where a type error is on its line.
  - Related information of a built-in rule, such as the other import of `staticcheck/ST1019`, stands below the diagnostic that it belongs to, so that one problem counts once and one comment suppresses it ([#995](https://github.com/golyze/golyze/issues/995)). That of a Go rule is a diagnostic of its own, except on the line of the one that it belongs to.
  - A diagnostic with the same rule, position and message as another one is shown once: the variants of a package repeat those of the files that they share.
  - `golyze rule sample`, `golyze feedback` and the outcomes that `--new` records still take one finding of a rule for each line. Another unit would make earlier judgments and numbers incomparable.
- No format has a cap by default ([#308](https://github.com/golyze/golyze/issues/308)). `--max-diagnostics N` sets one for both formats, and the last line then has the total and how many are not shown. The `agent` format had a cap of 20.
  - Of 24 linters, type checkers and compilers run on 200 violations, 20 print all of them. golangci-lint prints at most 3 with the same text and 50 per linter, and its total leaves out the rest without saying so. Biome prints 20 and says how many it left out. `go build` and clang-tidy stop early only at compile errors.
  - Agents that fixed 65 to 103 findings in three repositories fixed all of them with no cap, with 20 and with 50, 6 runs each. With a cap, each run turned it off to see the rest.
  - Asked for the total of 376 and of 1,349 findings, agents gave the right one in 6 of 6 runs, both without a cap and with 50. Without one they ran golyze 4 to 8 times instead of 2 or 3, because Claude Code cuts the output of a failed command to about 10,000 characters, and in a long one the last line is lost.
  - These were runs of one small model (Claude Haiku). Codex was not tested.
  - Rejected: a cap for agents alone. The same command would then print something else for the person next to the agent.
- Diagnostics go to stdout. Progress and errors go to stderr, and so does what Go rules print to stdout ([#1233](https://github.com/golyze/golyze/issues/1233)). A rule can print when its package is initialized, before any code of golyze runs, and by a process that it starts. So a golyze with Go rules has stderr as file 1 from its start, and gets the real stdout as another file. Rejected: replacing `os.Stdout`, which a logger made earlier and a process do not see. Color is used only on a terminal, and `NO_COLOR` is respected.

#### Changed files

- `--new[=REV]` lints the whole module before and after the change, with the current configurations, and reports the findings that the change added ([#59](https://github.com/golyze/golyze/issues/59)). They can be in files the change did not touch. Without `REV`, the base is the merge base with the remote's default branch.
  - A finding is new when the code before the change, its dependencies included, does not have it, judged by the current golyze, configuration, premises and build environment, and by the later of the two `go` lines ([#909](https://github.com/golyze/golyze/issues/909)).
    - Some rules report more for a later Go. Agents that raised the `go` line and had to get the run to pass rewrote code that had nothing to do with it, such as old tests. So the findings that only the raise shows in old code do not fail the run. One line gives their number by rule, and says that `golyze run` fails on them until they are recorded. When `govet` findings are among them, it says that `go test` can fail on them too. The line does not change the outcome.
    - This holds for every rule alike. Rejected: an exception for the rules that depend on the version, such as those of `modernize`, which would need a list of them.
    - The findings are compared once, with those of the old code linted with the later line. Comparing them also with those for the old line hid a violation that the change added to a function with an old one of the same rule. The old code is linted with its own line as well, but only for the number and for what the raise breaks.
    - The go command can take another toolchain for the later line. The old code is then linted with that one, since its standard library can have deprecated something since.
    - A file that type-checked before, but does not with the later line and its toolchain, is compared with the findings for the old line instead. Its package would otherwise count as one that did not type-check before the change, and the run would pass although the raise broke it. When the change repairs it as well, the old findings that only the raise shows there are new.
    - A file whose package imports such a package, directly or indirectly, is compared with the findings for both lines, since a finding there can depend on facts that the broken one does not give ([#935](https://github.com/golyze/golyze/issues/935)). Added and not replaced: its findings that only the raise shows are still not new.
    - When a rule fails on the old code with its old line, golyze says so as for any failure there, and leaves the rule out of the number, which it cannot know ([#936](https://github.com/golyze/golyze/issues/936)). The run still passes.
    - The copy of the old code keeps its `go.mod`, and golyze takes the later line in memory. Written into the file, it could need other `require` lines, or not agree with `vendor/modules.txt`.
    - A premise about the `go` line is judged by the current one, as before. For the number, it is judged by the old one, so that the findings of a rule that the raise turned on count.
    - Only a module that had a `go.mod` before has a raised line. A lowered line stays as it was: the old code has its own, which is the later one.
  - The old findings of a file that the change brought into the build, by its constraint or its name, are not new either ([#1120](https://github.com/golyze/golyze/issues/1120)). The build that checks the code is that of now, as its `go` line is, and `golyze baseline update` has the same comparison. One line for each module names the files, the number by rule, and the command that records them, since `golyze run` fails until then.
    - The old code is linted again with the file as it was, but with its present constraint and name. Only the findings in the file itself come from that run. When the file breaks its package there, its old findings are new. Rejected: taking each finding in a declaration that the change did not edit for an old one, without linting. It would pass a finding that the same change causes there, such as a call of a function that it deprecates.
    - For every other file, the old code as it was built decides, with the later line after a raised `go` line. The change caused what shows there only with the file, such as a function that only the removed stub called, or a caller of a function that the file deprecates. So it stays new until it is fixed or recorded, as elsewhere. Rejected: the findings of the second run for all files, which passed these, and reported an old unused function as new when the change removed its only call from the file.
    - The file is changed in the copy of the old code for the time of the run, so only its package and those that import it are linted again. A change that touches no constraint and no name costs nothing.
    - A file that the build had in its place and has no more, such as a stub for the other builds, is left out when it declares the same. Its findings from before still count, but one that both have in the same declaration counts once: the sum would hide a new one.
    - A use of cgo is no constraint here, and a declaration that moved from a file outside the build to one in it is reported as before, with the line about code that the change did not edit.
    - A change of `builds` gets the same line ([#1168](https://github.com/golyze/golyze/issues/1168)). It needs no second run: the old code is linted with the present configuration anyway, so all findings of such a file are old. A file came into the build when the tags that its configuration set before the change leave out its old text. With these tags changed, that also decides for an edited constraint: a tag renamed in both brings nothing in. A `-tags` in `GOFLAGS` replaces both, so nothing changed then. Rejected: linting the old code with its old tags too, which would also tell the findings in other files that only show with the new tags. That is a run of every package with another build, for a rare finding. When such a finding is not recorded, the run for the line about old findings that show since the change (below) has it.
    - That run is done only when a package of the old code does not type-check with the tags of now ([#1214](https://github.com/golyze/golyze/issues/1214)). Without it, code that a new tag brought in and that does not compile counted as broken before the change, and `--new` passed. For the files of such a package the old code with its own tags decides, as after a raised `go` line: when it type-checked, or the build had none of its files, the errors and findings are new, and when it did not, the package is not compared. Rejected: going by the constraints alone. They do not tell whether a package with other files too was broken before, nor that a file of another package that came in broke it.
  - Old findings that `golyze run` reports only since the change get a line as well, also when no `go` line or file explains them ([#1243](https://github.com/golyze/golyze/issues/1243), [#1235](https://github.com/golyze/golyze/issues/1235)). A pull request that turned a rule on, lost entries of the record or renamed a function with one passed, and the default branch failed after the merge.
    - The number is what `golyze run` reports now less what it reported before the change, with the configuration, the `go` line and the record of then. So a finding on which it already failed is not blamed on the change, and a repository without a record has a line only when the change makes golyze check more. A finding that went from `warning` to `error` counts, since the run passed before.
    - The code before the change is linted once more, with its own configuration and Go rules, only when old findings are not recorded and the change touched what golyze is configured by or moved their files. Rejected: comparing the levels of the two configurations, which cannot tell what other options or an edited Go rule show.
    - It counts all findings of an entry above its number, as `golyze run` reports them, except for an entry that the line about a raised `go` line or about a file has. One finding is in one line.
    - When the branch lacks commits of the reference, a finding counts only when the merge base had its entry too, or had the rule at a lower level. Otherwise the line would blame the branch for what these commits recorded or turned off. In a clone without the merge base, or with several of them, golyze cannot tell, and compares with the reference alone.
    - The lines do not change the outcome, as those about a raised `go` line.
  - Findings in code that the change did not edit get one line for each module, with their places and the `golyze baseline update` that records them ([#1118](https://github.com/golyze/golyze/issues/1118)). Without it, whoever read the failure of a deprecated function's callers in a CI log did not learn that they can be recorded. The command has the targets and `--rules` of the run ([#1242](https://github.com/golyze/golyze/issues/1242)): on docker/compose, a run of one package listed 1 finding, and the command for the module recorded 14. For a named file, `golyze baseline update` therefore covers the entries of that file, and no longer those of its package.
    - The line leaves out what the command refuses, judged by the same test, so that it does not lead an agent to record its own findings. There is none when the command would write nothing.
    - It asks to fix the findings first, since the change caused them.
    - It also leaves out findings in hand-written files that git ignores ([#1103](https://github.com/golyze/golyze/issues/1103)): golyze cannot tell whether the change wrote them. `golyze baseline update` still records them, since an old ignored file would otherwise fail `golyze run` with no way out, and names each such file of which it records more than before. Nothing would point at the file after that.
    - The command starts with the `GOOS`, `GOARCH`, `CGO_ENABLED` and tags of the run that a file with a finding needs, since the one who reads the log of CI can have another system, where the command would record nothing. It has none for files that every build has. The constraints of these files decide, and not those of the code that causes a finding, which golyze does not know: a function that only `lib_linux.go` deprecates still gives the plain command for its callers in other files.
    - Rejected: a line below each finding, which repeats one command for every caller.
  - Every `golyze baseline update` that `golyze run` names comes from one place, which decides the `--base`, the build settings, `--config` and the targets for a module. Each line filled in the base by itself before, and all but one forgot it. After `--new=REV` for a push to the default branch, or without a remote, the named command recorded the violations of the change itself, and for a pull request into a release branch it was refused.
    - The command has `--base=REV` when it would compare with another commit than the run. The exception is a `REV` that is a commit of the current branch after the merge base: after `--new=HEAD` on a branch, `--base=HEAD` would record what the branch committed before. Without `--base` the command refuses more, and the lines say or leave out what it can refuse.
    - git does not say which branch a commit is of. A `REV` counts as another branch when it is the name of one that is not the current branch, here or on a remote, or a tag, or when it is a hash at which another branch and the current one part, which `git merge-base` and the line about missing commits give. Any other commit counts as one of the current branch, since a command that is missing does no harm.
    - In that exception, the older commit can have a finding that the branch fixed and the change brings back, and the command would record it. So when the run reports findings in code that the change wrote, and a line would name the command, the run also compares with that commit, as the command does. It names none when the command would record one of them. It compares too when an old finding of a line is in code edited since that commit, which the command records when only its declaration got another name. That takes about as long again as the run, and happens in no other case. Rejected: naming none whenever there is such a finding, which takes away a command that mostly works.
    - During a cherry-pick, the command takes `HEAD` and `golyze run --new` the merge base, so no line names one.
  - When no file differs from the base, the run says so and names `--new=REV`, and still exits with 0: a branch without changes is a normal state ([#313](https://github.com/golyze/golyze/issues/313)). After a push to the default branch the merge base is the commit itself, so the run would otherwise look like a real check. golyze does not choose another revision, such as the parent commit. To tell, `git diff` reads files that are no Go files too, with the configured clean filters off, since one such as that of Git LFS writes to the repository: a file that needs its filter can count as differing, and the line is then missing.
  - A revision that does not exist is an error that names the next step for its case ([#1220](https://github.com/golyze/golyze/issues/1220), [#1253](https://github.com/golyze/golyze/issues/1253)): before the first commit, at the all-zero ID that CI passes for the first push of a branch, and for the commit before a force push, which no fetch of the branches brings. Rejected: to compare with another revision instead, which would report on another change than the one that was asked for.
  - The flag is named after what it reports. It was `--changed`, which reads as "findings in changed files": shown only the name of the flag, models took it so in 7 of 12 answers, and took `--new` so in 1 of 12 ([#312](https://github.com/golyze/golyze/issues/312)).
  - `REV` takes `=`, so that the flag alone needs no value, and a word after `--new` is a target. A word there that names a revision is an error that says how to write what was meant, also when it is a path too: linting the path would leave the revision unused without saying so. Rejected: a separate flag for the revision, which made no difference in the same kind of test.
  - Targets narrow only what is reported. Both sides are still linted whole, so code that moved into the targets is not taken for new.
  - With a `REV` that has commits which the change lacks, the lines about the change (`weaker:`, `recorded:`, `new suppression:`, code that is brought back) compare with the merge base, and one line says so ([#1219](https://github.com/golyze/golyze/issues/1219)). A tree that is behind differs from `REV` as if the change had undone those commits, and an agent told to undo a weaker configuration would edit files that the branch never touched.
    - What the branch did itself stays listed, also in a file that both sides changed. With several merge bases there is none to compare with that has all that the branch has, so the lines stay as they are.
    - The findings are still compared with `REV`, which the user named. The line names those in code that only the commits of `REV` changed.
    - Rejected: to leave out each line that the comparison of `REV` with the merge base has too, since a line can sum up many rules and globs; and to only add the line about the missing commits, after lines that blame the branch.
  - A finding was there before when, in this order, the same rule and message are left in the same declaration, on the line that the diff maps it to or on one with the same source text; the same rule reported on that line; the same rule and message are left in the same file, renames followed; or the same rule, message and source text are left elsewhere. Numbers in messages are ignored.
  - The step for the same line elsewhere is for code that moved, so it leaves out a finding whose code a changed file still has when the build leaves that file out ([#753](https://github.com/golyze/golyze/issues/753)) or it is generated ([#838](https://github.com/golyze/golyze/issues/838)): the run does not report it there, and a copy elsewhere would pass for the old one. The code is its declaration, or outside of all declarations its line in the same file. A declaration that another such file had before, as one for another platform does, does not count. Steps in the same declaration still apply, so splitting a function into one file for each platform adds nothing. The names of `init`, of `_` and of what is outside all declarations have the file, so for those the same text in the same package counts too, except for a comment that covers its whole file.
  - The state before the change is a copy of the repository in the cache: git writes its files at the base there, with an index of its own, and golyze adds the files of the working tree that git ignores and the current run read, such as generated code. The old code can read more than that: a package that the change gave a `go.mod` of its own, or a module that it stopped importing or took out of `go.work`, is no longer loaded. For each directory that had Go files at the base, of which the current run loaded none, and that was in a module the old code can use, golyze therefore also adds the ignored Go and assembly files directly in it (C files and headers only for a package with cgo), and what its `//go:embed` patterns take, as the go command resolves them and never through a symbolic link. They are there only for the old code to type-check: their findings and suppression comments stand for nothing in the current code. golyze looks no further, since a file too many can hide a finding or be a secret, while a missing one only leaves a package uncompared, as an ignored package below such a directory does. Such a file can also break the old code, as a leftover or a file that took the place of a tracked one does. When a package does not type-check and such files were copied into it or into what it imports, golyze lints a second copy of the old code without them, and takes from it the packages that type-check there. The second copy is kept beside the first, so that the next run finds both as they were and analyzes neither again. An overlay over the working tree would avoid the copy, but Go rules and analyzers open files themselves and would read the current ones.
  - The copy keeps each file's absolute path below its own root. Modules outside the repository, such as `replace ../lib`, are linked next to it. An absolute path into the repository, in a `go.mod`, a `go.work` or the file that `-modfile` names, would lead the old code to the files as they are now, so the copy has relative paths instead ([#467](https://github.com/golyze/golyze/issues/467)), also in `vendor/modules.txt`, which has to agree with them. Relative to modules at different depths, one directory has different paths, which the go command refuses as conflicting replacements, so the `go.work` of the copy gets a `replace` for all of them ([#620](https://github.com/golyze/golyze/issues/620)). The `go.mod` of a module outside the repository keeps its absolute paths, unless one leads into the repository, so `vendor/modules.txt` gets the path that the go command expects there. Of a module that the workspace itself uses, `go.work` can replace only a version, and one is enough for the go command to accept the others ([#652](https://github.com/golyze/golyze/issues/652)). A `go.work` outside the repository or ignored by git is copied instead, because the go command adds checksums next to it, and names only modules that the base has.
  - What else leads to the files as they are now by an absolute path is changed for the copy too: a symbolic link that git has ([#1008](https://github.com/golyze/golyze/issues/1008)), and the settings that tell the C compiler where headers are, such as `CGO_CFLAGS` and `CPATH` ([#1018](https://github.com/golyze/golyze/issues/1018)). The headers that the C compiler read for the working tree are copied when git does not have them, as those of a submodule, and the directories of those beside the repository are linked, for a relative path in a `#cgo` line ([#1017](https://github.com/golyze/golyze/issues/1017)).
  - An ignored `vendor` directory is left out, and modules come from the module cache: it holds only the packages that the current code imports.
  - Submodules are taken from the working tree, so an issue caused by moving a submodule to another commit is not reported as new.
  - Ignored files of a package or module that the change moved are put where it was, with the package name it had. Their imports stay as they are, so a generated file that imports a moved package by its new path does not type-check there. git's renames of Go files and `go.mod` tell what moved. A package does not count as moved when Go files are left in the old directory, when others were in the new one before, or when git has no Go file of it. Of several packages that became one, only one gets the ignored files back. In these cases old issues can count as new.
  - The configurations are read as they are now. A file at the base has the `.golyze.yaml` that is nearest to its place in the working tree, and `overrides` and `ignores` see it at that place. A package that moved counts as being where most of its Go files went, and one that git does not take for moved as having gone with its directory, when nothing is left of that and the new one has a package at the same place. `go.mod` counts as being where the module is. A file that moved without its package counts as being in the old directory, so an issue that the new directory's configuration turns on in it can count as new.
  - The current module is linted, and the modules of the workspace that the targets are in. An issue in code that came from another module counts as new. Above the modules of a workspace, golyze needs a target as it does without the flag, and lints all of them.
  - git's hooks and the user's index stay out of it, and golyze writes nothing to the repository. The one exception is a partial clone, where git fetches the missing files of the base as it does for any command. Filters that the user configured, such as git-crypt's, do run, as in a checkout: without them the files would not be the ones that were linted before. Files in Git LFS are left as pointers.
  - A second golyze process lints the copy, because linters look at the working directory and keep state for the whole process. Its results are cached like any other.
  - Added `//golyze:ignore` and `//golyze:ignore-file` comments are listed. One of another tool hides nothing, so an added one is a finding of `golyze/foreign-suppression` instead. Its message follows the findings under the comment, so it is matched by the comment, as the listed ones are: much as findings, so that a comment that moved with its code is not new. One on a line of its own has to stand above the same line. Empty lines are skipped to find that line. A line of closing brackets alone, or the end of the file, identifies no comment, so such a comment is new in another file unless its declaration moved with it, as is one that covers its whole file. A comment of another tool that was edited is not new either when it names no more linters and the code at it, in the same declaration, is the same: such edits are upkeep, as when a linter is turned off, and in four public repositories that use golangci-lint 12 commits shortened a list and 31 changed only the reason ([#970](https://github.com/golyze/golyze/issues/970)). When its code changed too, golyze cannot tell it from an added one. Listing one does not fail the run, which would also block justified ones.
  - Each added or edited Go file that the build leaves out is named. `go list` says which of the files in the changed directories those are, so a directory with no other file is covered.
  - The copy has an ignored file as it is now, so every finding in it matches itself. A pattern can match source by accident, and a new file there passed without a word ([#1103](https://github.com/golyze/golyze/issues/1103)). The run therefore names each ignored file with findings that the baseline does not allow, and does not count them as existing. It says nothing of a file without such a finding, which `golyze run` passes too, nor of one with the header of generated code. Rejected: reporting the findings as new, since an old file and the output of a generator that writes no header would fail every run, and leaving out files that are older than the base by their time, since after a rebase the base is newer than the code of the branch.
  - A package that did not type-check before the change is named, and none of its findings are reported: golyze runs no analyzer on such a package, so fixing it would make every old finding look new. A package that imports one that did not parse, or uses what another one declares with a type that does not exist, is treated the same way. Findings that the change added to the files of such a package are missed, except those of `golyze/foreign-suppression`, which needs no types: they are compared unless the package itself did not parse. This also happens when ignored files of the current tree, such as generated code, do not fit the old code. A failure of cgo in the current tree is the exception: it is reported as new whatever the old code did. A header that the machine lacks is missing for both, so the run would pass there forever without checking the package.
  - The last line counts the existing findings that are not shown.
  - The `json` format carries the same: the added findings in `Issues`, and the reference, the number of existing findings, those that a raised `go` line shows, the added suppressions, the files and the packages beside them.
  - Findings at `shadow` alone are no reason to lint the code before the change, except for `json`, which lists the added ones. When that code cannot be linted, `json` leaves them out and names their directories in `NotCompared`, and the exit code stays 0. Failing would let a rule on trial break a run.
  - A Go file that is a symbolic link counts as changed with the file in the repository that it leads to, since git shows only the link.
- There is no line-level filtering like golangci-lint's `--new-from-rev` family.
  - Issues against it include an unknown revision not being fatal (#3320), misbehavior after code removal (#4622), moved files (#4349), and requests for a baseline file (#3356). Line filtering stands in for a baseline, and golyze has one.
  - Line filtering also hides diagnostics that an edit causes on other lines.
- There is no `--staged`. A pre-commit hook can pass the files.

#### Explicit configuration

- `--config <file>` uses that file for every linted file. Nested `.golyze.yaml` files are not read. Its `extends` is read as usual.
- Paths in it stay relative to its own directory. Oxlint does the same. ESLint and Ruff resolve paths from the current directory under `--config` (checked locally), which gives one file two meanings depending on where golyze runs. A configuration passed with `--config` therefore sits at the repository root, for example `golyze.ci.yaml`.
  - The path of `--config` and the working directory can reach the repository through different symbolic links: `git rev-parse --show-toplevel` prints a path without any, and on macOS `/tmp` is one. The globs are therefore matched against one path, that from the directory of the configuration to the directory of the file, both without symbolic links. This holds for all commands, and for the files that `extends` names. A cached result holds only while the links lead to the same place.
  - A link to a directory in the repository has no name of its own there: `api/**` matches the files of a link `alias` to `api`. It had one until `run ./alias` and `run --new ./alias` disagreed, and a glob such as `../gen/**` matched every file when the link to the repository was in a directory `gen`. Of the 200 Go repositories with the most stars, two have a link to a directory with a Go package, four in all, and `./...` does not follow one. A glob that starts with such a link, as `alias/**` and `../link/api/**` do, is an error that says what to write, and one with a wildcard before the link is not recognized.
  - A target through such a link is replaced by the directory that it leads to before a command reads it, whether it is a path or an import path of the module or of one in `go.work` ([#1215](https://github.com/golyze/golyze/issues/1215), [#1274](https://github.com/golyze/golyze/issues/1274)), so that findings, fixes, the record and `--new` have the one path that git knows. go takes the link for a package of its own: the record did not apply to it and got a second entry for each finding, and an import of an `internal` package beside it was an error. When the link leads into another module that the run does not load, the target is an error that names the module, as that directory is: no record holds the finding under the name of the link. The working directory stays as the shell has it, since the commands that golyze prints can have a `cd ..`.
  - A link keeps its name when it leads out of the nearest directory that holds both it and the configuration, such as out of the repository. The configuration applies to its files, by their other path `**` would leave them out, and that path can differ between machines.
  - The directory of a configuration file is taken without links too. When `lint` is a link to `tools/lint`, `../api/**` in `lint/base.yaml` is an error that names `../../api/**`, since it would match no file.
  - A file that is a link, also a configuration file, is in the directory of the link.
  - `..` in `extends` and `--config` leads where the system says: above a link, to the directory around its target. By the text alone, `../.golyze.yaml` in a module that is entered through a link was another file, or none.
- A separate CI configuration is optional. Weakening changes to `.golyze.yaml` are already reported as diagnostics. A CI configuration that extends the repository's `.golyze.yaml` weakens along with it, so it has to be self-contained.
- A monorepo keeps an independent `.golyze.yaml` per module and runs golyze per module from its task runner.

#### Instructions for agents

- `golyze skill list` and `golyze skill get <name>` print usage instructions in the Agent Skills format. The text is embedded in the binary, so it always matches the installed version.
  - Each skill is one file in `internal/skill`. A test runs every command that a skill names, so a renamed command or flag fails it. What a finding or `golyze explain` already says is left out, since each sentence costs tokens in every session that loads the skill.
  - The skill `golyze` covers running golyze, the fix levels, reading its output, `golyze explain`, writing suppressions, and asking the user before adding one and before changing a rule at `warning` or `error`. `golyze baseline update` ([#680](https://github.com/golyze/golyze/issues/680)) needs no question, since it refuses what the agent wrote.
  - The skill `golyze-rule` covers writing rules. The agent proposes candidates and waits, because the user decides which rules the repository has. An agreed rule goes in at `shadow`, and the agent asks again before it raises the level, records findings, or removes the convention from the document.
  - The skill `golyze-setup` covers the setup that depends on the repository ([#1269](https://github.com/golyze/golyze/issues/1269)): what to fix and record, comments of other linters, how the team and CI get golyze, the stub, and a line in the instructions for agents. An agent can look at all of that, and a program would have to guess. It proposes everything in one message and waits, since each point is the user's decision. Rejected: a part of the skill `golyze`, which many sessions load, while the setup is done once.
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
  - Git says which modules belong to the repository, since `node_modules`, `.cache` or `.claude/worktrees` can hold others. Modules below a directory that starts with `.` or `_` count, unlike in the last line of `golyze run` ([#1088](https://github.com/golyze/golyze/issues/1088)): the file applies there too, and CI can lint them. Of the 14 modules of 99designs/gqlgen, 13 are below such directories, and its CI lints two of them. Modules in `testdata` are fixtures, and stay out. So does a module without Go code, which is there to keep the go command out of a directory.
  - There is no flag to write a file where one above applies already. It would drop the settings of that one, and `golyze run --new` would report it as `weaker:`.
- At the root of a workspace without a `go.mod`, `golyze run`, `golyze baseline` and `golyze baseline update` without targets [cover all modules](#targets). They failed there and named the target `work` before ([#1087](https://github.com/golyze/golyze/issues/1087)). Where a path has that name, they take the modules that have packages. `golyze run ./...` still fails, since go finds no module there, and prints the command without the target.
- There is no MCP server.
  - Every agent that edits Go code has a shell, and can be told to run golyze there. In 500 Go repositories, 144 mention linting in their instructions for agents, and one lints from an agent hook.
  - A skill costs only its name and description until it is used. An MCP server's tool schemas are paid for in every turn.
  - Playwright recommends its CLI with skills over its MCP server for coding agents for this reason, and GitHub's gh-aw moved from Playwright's MCP server to the CLI.

#### Editors

`golyze lsp` is a language server that shows the findings of `golyze run` ([#298](https://github.com/golyze/golyze/issues/298)). An adapter that runs `golyze run` for an editor reads only the disk: after a rename by gopls, with one of 7 changed files in cobra saved, it reported 52 type errors that the editor's text does not have. Its columns are bytes, and editors count in UTF-16.

- **A process per check.** The server (`internal/lsp`) follows the documents and starts a golyze for each check. Linters and Go rules keep state for the whole process, and a rule can hang or crash it. The server holds only the unsaved text and what it has shown, with the text that it showed it in and, once edits have moved it, the result as the check placed it, and leaves Go's garbage collector as it is: the [settings for short runs](#memory) let a prototype grow to 2.4GB. Apart from that, only the paths that the last check of each module read, and the directories that the editor was asked to watch, stay in memory between checks, which take what did not change from the cache.
- **The whole module, for each open and save.** An edit can change findings in other packages. A new check ends the one that runs, with every process that it started, and one that was ended shows nothing. For that a check leads a process group, and has its temporary files in one directory, also those of the go command and the C compiler. It ends itself in the same way when the server is gone.
- **Changes on disk** ([#904](https://github.com/golyze/golyze/issues/904), [#908](https://github.com/golyze/golyze/issues/908), [#916](https://github.com/golyze/golyze/issues/916)). The editor watches, and the server has no watcher of its own. It asks for `**`, not for patterns by name: VS Code reports a directory that is renamed or deleted as one event, which no pattern such as `**/*.go` matches. The server takes such an event for one of each file below the directory, which it reads from the disk, or from the last check when the directory is gone. An editor watches `**` only below its workspace folders, so for a client with `relativePatternSupport` the server also asks for the directories outside that the last check read. It keeps asking for one that a later check did not read, such as that of a `.golyze.yaml` that was deleted. Rejected: watching in the server or polling, which would do again what the editor does, on every system.
- **Extended configurations** ([#666](https://github.com/golyze/golyze/issues/666)). `extends` can lead to a file that is neither above nor below a module. When a file changes, the server follows the `extends` of the configurations of each module to see whether the module reads it, or it lies below the `.golyze` beside one. It reads the files itself, as for a `go.work`. Rejected: having each check report what it read, since a check that fails on a mistake in an extended file reports nothing, and the fix of the mistake would start none.
- **The other modules of a workspace** ([#303](https://github.com/golyze/golyze/issues/303)). Renaming a function in one module breaks its callers in another, whose findings would stay as they were. After a change of the code of a module or of its `go.mod`, the server also checks the modules of the `go.work` that depend on it, by a requirement or an import, which needs none in a workspace. It reads both from the files, since no process may start for a module that is not trusted, and each module passes the same trust check as that of a saved file. They are checked one at a time, each once the checks of what it depends on are done, so that they take little from the module of the saved file, and they do not wait for other checks, which can hang: in opentelemetry-go, with a `go.work` over 26 modules and `trace` saved, its findings took a median of 174ms alone and 184ms with a file of 25 other modules open, and those were done after 3.5s. A module without an open file is not checked and loses its findings, which can be wrong now.
  - A module that `replace` takes from a directory counts too, also without a `go.work` ([#1245](https://github.com/golyze/golyze/issues/1245)). Then only the `go.mod` files are read, those of the replaced modules for what they require, since go wants a requirement for each import there. In opentelemetry-go-contrib, saving a file of a module with 29 such directives takes as long as before.
- **Unsaved text** is given to the check as that of [a pass of `--fix`](#fixes) is, with the files that are in no package left out. A check also reads that of the other modules in directories that its module depends on. The check that two `.golyze.yaml` files do not ask for different builds still reads build constraints from the disk, so it follows an unsaved edit of one at the save.
- **A package that does not compile keeps its findings** ([#302](https://github.com/golyze/golyze/issues/302)). `golyze run` analyzes neither it nor those that import it, so one syntax error in lazygit would clear most of the module in the editor, until the next correct save. The server keeps what it showed in those files, moved along the lines that stayed (a longest common subsequence, since a diff with anchors can take unchanged lines between two edits for removed ones), and drops a finding whose line was changed or removed. The check still runs the rules that need no types there, and what they find counts only on lines without a kept finding: the one shown for a line would otherwise change with what runs. It goes by files, so the files of a package are checked as usual when only its external tests do not compile. A finding in `go.mod` is kept when no package at all was analyzed.
- **What is not shown.** Type and syntax errors, which gopls shows too, so the editor instead says how many packages were not analyzed. Findings that gopls repeats, such as `govet/printf`, are shown: a language server does not see what another one shows.
- **A module without a `.golyze.yaml`** is not checked, unlike by `golyze run`, which uses the defaults there. Opening someone else's code should not show findings that nobody asked for.
- **Fixes are code actions** ([#301](https://github.com/golyze/golyze/issues/301)). The edits of a finding alone are not enough: applied one by one in a prototype, 2 of 3 broke the build, because an import was missing or left over. So the server makes them with the code of [`--fix`](#fixes), which repairs the imports and type-checks the result, and each lint of it is a process like that of a check. Whether the module is trusted is decided anew before each of them, since a directory can become a link between two.
  - A quick fix gets its edit when it is chosen (`codeAction/resolve`), since editors ask for the fixes at each move of the cursor. golyze then lints the current text, looks for the same finding and takes the fix from there, so a file that changed on disk cannot get an edit for another text. One that breaks a package is not applied, and a message says why: VS Code does not show the error of a request.
  - None is offered when an open file of a module that the check read has another text than then: the module of the finding, or a trusted one that it depends on. A kept finding has none.
  - `source.fixAll.golyze` lints the editor's text and is answered only when a client asks for that kind, because every answer takes a check. It applies the fixes of the findings in that file, over as many passes as `--fix` does. When golyze cannot check, only the log says so, since the check after the save shows the reason.
  - A message names the comments that the fixes delete, since a save applies them without showing what changed ([#890](https://github.com/golyze/golyze/issues/890)). The log has the lines that `--fix` prints, those about left-out fixes of the file too.
  - The removal of an unused rule ID is left out of unsaved text, as from the later passes of `--fix`: the comment can be needed.
  - The edits replace only what differs, so that the cursor stays where it is, and carry the version of the document. A request that is cancelled, or whose files change, ends its processes, and there are no edits for an older text. When only another file that the check reads changes, golyze makes the fixes again from the new text instead of refusing, unless the fixes then edit that file: an editor that saves several files sends the change of one while it waits for the fixes of another ([#897](https://github.com/golyze/golyze/issues/897)).
- **A code action adds a `//golyze:ignore`** ([#1035](https://github.com/golyze/golyze/issues/1035)), one for each rule of a line. It is a `quickfix` that is never preferred, so that only a choice of the user suppresses something.
  - The comment goes at the end of the line, and only where none can stand there on a line of its own above. A comment above covers all lines of the code below it: in 1,999 findings of 11 corpus repositories, "above" alone covered other lines 1,048 times, and this order 260 times. The end of the line alone had no place for 402 of them, and this order for 19, which are at or above a `package` clause.
  - Above, it goes over a comment of another tool, since golangci-lint looks for a `//nolint` directly above the code, and never over `import "C"`, where cgo would take it for C code.
  - An existing `//golyze:ignore` is not extended. The rule would take over a reason that was written for another one, and `golyze/suppression-reason` could not report that.
  - The comment has no reason, which `golyze/suppression-reason` then reports. Rejected: a placeholder such as `TODO`, which that rule would accept. A client with `snippetEditSupport` gets a snippet that puts the cursor there.
  - It needs no check, only the text and the line that the finding has now, so it is offered after an edit and while a package does not compile. The list only looks for a place, and the edit is made when the action is chosen, because `gofmt` runs over the file for it: a new comment can move those of the lines around it.
  - VS Code turns spaces at the start of a snippet into tabs, and indents its later lines. So a snippet that has several lines starts at the start of a line, and it is always the first edit of the file.
- **Findings are sent again** when the text changed, also when they did not. Editors move underlines along with an edit, and Neovim drops them with `:edit`.
- **Findings follow the edits** ([#668](https://github.com/golyze/golyze/issues/668)). A result can reach an editor after an edit that the check did not read: the file was edited while the check ran, or the editor, which sends edits after a pause (150ms in Neovim), had not sent it yet. Neovim ignores the version of a result and puts its underlines back on the old lines. So the server moves a result along the lines that stayed, as it does for a package that does not compile, before it shows it, and sends it again when an edit that arrives later moves a finding, or removes the line of one, since an editor keeps the underline of a removed line on the next one. A removed line is told from a rewritten one by the number of lines between those that stayed, from the text of one edit to that of the next. It drops those on changed or removed lines, keeps the result as the check placed it, so that an undone edit brings them back, and sends nothing for any other edit, such as typing on the line of a finding. Rejected: checking again, since a check can take longer than the pause between two edits, and only reads unsaved text to be overtaken again; and withholding the result, since someone who keeps typing would never see one.
- **Findings of a closed file are sent again** ([#895](https://github.com/golyze/golyze/issues/895)), placed in the text on disk: Neovim also drops them when it unloads a buffer, as with `:bdelete`, and no check sends what it has sent.
- **The end is that of the rule** ([#304](https://github.com/golyze/golyze/issues/304)), in `analysis.Diagnostic`. The server underlines to it, but no further than the first line, so that a finding about a loop does not underline its body. Without one, which is so for most findings of `golyze:recommended` in cobra and lazygit (`staticcheck/ST1006`), it underlines the name or number at the start, or one character, since editors show an empty range each in another way. An end that a `//line` directive puts in another file, or before the start, or whose column is unknown, is dropped. So is one of code that cgo rewrote, whose columns in cgo's output are not those of the file: around a call with a pointer check it writes a function and does not say where the code after it is. An end counts there only when the code of the finding in cgo's output is the same text as in the file. It decides nothing else: not which finding is kept for a line, and not which findings of package variants are the same. errcheck reports only the position of a call's `(`, so golyze looks up the end of the call there. The range of `errcheck/unchecked-error` therefore starts at the parenthesis, such as at `()` in `file.Close()`: the column is golangci-lint's, and `text` output must not change. Rejected: starting the underline of the editor at the start of the call, since its position would differ from that of `golyze run --format json`; and moving the position, which changes the column in `text` output.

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
| An own IR layer for staticcheck's checks | It could save up to 24% of a cold run, but is large and may change findings. The targets are met without it | the cold targets are no longer met |

### Linters requested from golangci-lint

On 2026-12-23 and 24, 20 linters that people had requested from golangci-lint were examined, most of them with a prototype. Nine of the requests became eight proposals for rules that are off by default ([#192](https://github.com/golyze/golyze/issues/192) to [#199](https://github.com/golyze/golyze/issues/199)). These eleven were left out. A rule had to report real bugs in at least two repositories, be wrong in less than 10% of its findings, add at most 5% of CPU time to a cold run, and not repeat an existing rule.

The counts of wrong findings come from reading the code, not from running it. Those marked with * are from repositories that the prototype was not tuned on.

| Request | What it would report | Why it was left out | Look again when |
|---|---|---|---|
| [Ended context in a cleanup](https://github.com/golangci/golangci-lint/discussions/5558) | A cleanup that gets a context that has already ended, and does nothing | 22 of 30 findings wrong*. Often the callee does not use the context, or skipping the work is intended | a narrower form is right on new code |
| [errgroupctx](https://github.com/golangci/golangci-lint/discussions/6522) | A goroutine of an errgroup that waits for the parent context, so that `Wait` hangs | No finding in 86 repositories*, and it needs facts of dependencies | two repositories fix such a bug |
| [errgroupcheck](https://github.com/golangci/golangci-lint/pull/4891) | An errgroup without `Wait`, or a return before it | 12 of 24 findings wrong*. The goroutines often end soon and nothing depends on them | the harmless cases can be told apart |
| [Typed nil](https://github.com/golangci/golangci-lint/discussions/4754) | A nil pointer returned as an interface that is then not nil | 37 of 42 findings wrong*. The callers rule the nil out in ways the code of the function does not show. Speed is not the obstacle: with only the facts of its own package, it adds 2 to 6% | the conditions of the callers can be followed |
| [paircheck](https://github.com/golangci/golangci-lint/discussions/6934) | A path that does not release what a configured call acquired | 6 of 30 findings wrong* outside tests. The two that matter are transactions that `unqueryvet/tx-leaks` already reports | it is wrong in less than 10% of findings on new code |
| [goconcurrencylint](https://github.com/golangci/golangci-lint/pull/6496) | Wrong use of `WaitGroup` and mutexes | 26 of 30 findings about mutexes wrong, and no misuse of a `WaitGroup` in about 60 review comments | two repositories fix such a bug |
| [checklocks](https://github.com/golangci/golangci-lint/issues/2479) | A value that a mutex guards, used without the lock | 20 of 30 findings wrong*. Whether another goroutine can use the value at that time is not visible to the rule | several repositories annotate which mutex guards a value |
| [badtime](https://github.com/golangci/golangci-lint/issues/795) | `time.Time` compared with `==`, or used as a map key | One bug in one repository. The 50 comparisons that were read had none | a second repository has such a bug |
| [xmlencoderclose](https://github.com/golangci/golangci-lint/pull/3895) | An `xml.Encoder` that is not closed, so that the end of the output is missing | No bug found in code, reviews or commits | two repositories have such a bug |
| [lintservemux](https://github.com/golangci/golangci-lint/issues/3480) | A server on `http.DefaultServeMux`, which also serves what other packages registered there | `gosec/G108` and a rule of the repository cover it. The rest occurs in one repository | a second repository has a handler that a dependency registered |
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
  - Detecting option changes that loosen a rule. Whether a change loosens depends on the rule (raising `min-complexity` from 15 to 30 loosens `gocyclo/high-complexity`).
  - The final file name.
- **Suppressions:** See [Suppressions](#suppressions) for what is decided. Still open:
  - How suppressed diagnostics appear in JSON output.
- **Baseline:** See [Baseline](#baseline) for what is decided. Still open:
  - How counts combine across several builds.
  - Whether a job on the default branch should lower the record instead of the pull request that fixes a violation.
- **Custom rules:** See [Custom rules](#custom-rules) for what is decided. Still open:
  - The form of the exported analyzer list.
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

## Prototype scope

This was the scope of the first prototype. All five parts work, with two differences: it runs golangci-lint's linters rather than a few rules, and Go rules run in golyze's own process rather than in a worker. [The performance log](performance-log.md#status) has the results.

1. **Loading and type checking:** On the measurement target repository (including `*_test.go`, with `CGO_ENABLED=1`), the differential test against go/types passes.
2. **Execution engine:** Run a few syntax-only rules and a few types-based rules, with one traversal per phase.
3. **Cache and early cutoff:** Confirm that dependents are not re-analyzed after a one-file change, measuring both a comment added at the end of the file and a line insertion that shifts declaration positions.
4. **Pattern rules**, which [went away](#only-go-rules) later.
5. **Go worker:** Run one go/analysis analyzer.

The goal times themselves were not a completion condition. The guideline was as follows.

- The loading, type-checking, and cache paths run on all packages, and their time fits within half of the goal times (the rest is for running rules).
- For the rules implemented, golyze produces the same diagnostics as golangci-lint.

In the comparison, remove golangci-lint's output thinning (`max-issues-per-linter: 0`, `max-same-issues: 0`) and align the handling of `*_test.go`.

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
