# golyze design

Status: Draft

## Overview

golyze is a linter for Go. It supports type-aware rules and custom rules, and it aims to run an order of magnitude faster than golangci-lint on a cold run (empty cache). It does package loading, type checking, analysis, and caching in one process. Custom rules written in Go run in the same process: golyze builds itself again with them (see [Go rules](#go-rules)).

Its selling point is a design that assumes an AI agent calls it after every file edit. Speed is a precondition for that. The differentiators are output that shows the agent its next step, repository-specific rules that need no build, and an easy path into large existing repositories. For a repository's own rules, go/analysis analyzers included, golyze does three things:

- It lets the repository enable them while their existing violations stay in the baseline.
- It reports to an agent only what the agent's change added.
- It proposes removing a rule whose declared premise no longer holds.

See [Repository rules next to go.vet files](#repository-rules-next-to-govet-files-2026-12-22).

golyze puts weight on letting golangci-lint users move over as they are. It aims to cover, in principle, all of golangci-lint's built-in linters.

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

golangci-lint and guff on the 19 repositories of the `speed` group of the [benchmark corpus](../bench/README.md): 9 to 2,831 packages including dependencies and tests, Go 1.27.5, the fixed rule set (golangci-lint's five default linters, tests included), on the same 12-core Apple Silicon machine. Per-repository medians are in [bench/baseline](../bench/baseline/2026-12-19-darwin-arm64.md). Noise between samples stayed under 5%.

| Scenario | golangci-lint | guff | guff's speedup, geometric mean (range) |
|---|---|---|---|
| Cold, empty Go build cache and tool cache (CI) | 2.5 to 76s | 0.10 to 2.4s (8.8s with cgo) | 14x (1.2 to 33x); 23x on 2 cores |
| Cold, warm Go build cache (developer machine) | 0.60 to 8.5s | 0.10 to 2.3s | 4.5x (2.5 to 8x); 7x on 2 cores |
| No-change rerun | 0.18 to 1.6s | 0.01 to 0.08s | 24x (12 to 32x) |
| One-file change, declarations shifted | 0.26 to 8.9s | 0.03 to 1.5s | 4.9x (2 to 127x) |

- The Go build cache decides golangci-lint's cold time (prometheus: 52s empty, 7.5s warm) and barely moves guff's, so the two cold conditions give very different speedups. [Goals](#goals) sets a target for each.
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
- **A finding at `shadow` could hide an `error`.** golyze keeps one finding per line and did not look at the levels then. Turning on a second rule at `shadow`, or at `warning`, made a run with an `error` exit 0. With the rules above, 1,506 of 12,165 findings were hidden by another one on their line. Since [#160](https://github.com/golyze/golyze/issues/160), the highest level wins, and `shadow` findings are outside the limit.
- **Limits:** One agent wrote the rules and judged the findings. Neither a person nor the maintainers checked its judgments, and the raw data was not kept. The commits are merged ones, so they do not show how an agent reacts to a finding. The runs on caddy and cli stopped after a quarter and a third of the planned commits, when the disk was full.

## Goals

The time targets below apply to running rules equivalent to golangci-lint's five default linters, including `*_test.go`. They are measured on the `speed` group of the [benchmark corpus](../bench/README.md), which pins the repositories, the Go toolchain, and the golangci-lint and guff revisions.

| Condition | Target |
|---|---|
| Cold run in CI: empty Go build cache and empty tool cache | at least 10 times faster than golangci-lint (provisional) |
| Cold run on a developer machine: warm Go build cache, empty tool cache | no slower than guff |
| No-change rerun | within 0.1 seconds |
| After a one-file change in a low-level package | within 0.3 seconds |

- Both cold conditions are targets because the Go build cache decides golangci-lint's cold time and hardly touches guff's. On the `speed-short` group, golangci-lint's cold run takes 2.5 to 11s with an empty Go build cache and 0.6 to 2.4s with a warm one; guff is 7 to 27 times faster than golangci-lint in the first condition and only 2 to 8 times in the second. Measured against golangci-lint alone, the CI condition would be met by any tool that avoids compiling dependencies, while the developer-machine condition is where agents actually run, so it is measured against the fastest known tool.
- The developer-machine cold target is met when the geometric mean of golyze / guff over the 19 repositories is at most 0.85 and every repository is at most 1.05.
  - Those thresholds are for 4 CPUs. On 2 CPUs the geometric mean is at most 0.88 and every repository at most 1.15. Six runs of one commit gave means of 0.847 to 0.868 and a worst repository of 1.126; resampled, such a commit misses 0.88 in 3% of runs and 0.85 in 91%.
  - On 2 CPUs the geometric mean of CPU time is also at most guff's. It has no limit per repository: 9 to 11 of the 19 were above guff in those runs.
  - Memory is recorded, not a target. golyze's maximum RSS is about 1.9 times guff's, because it runs without proportional GC under a 3GiB limit, and GC is under 2% of its CPU time.
  - The thresholds leave a margin against runner noise. Without one, a repository near 1.0 would pass or fail from run to run.
  - The geometric mean is not taken per CPU model. Each repository runs on whatever runner it gets, so a model's mean depends on which repositories landed on it. In one run, AMD EPYC 7763 drew five of the hardest repositories and averaged 0.973; in another it drew five others and averaged 0.795.
  - The other targets apply to every repository.
- The Go prototype's status against these targets is in [the performance log](performance-log.md#goals). The figures below are from GitHub's hosted `ubuntu-24.04` runners, 4 cores (two cores with two threads each).
  - No-change and one-file edits: the p95 of 20 samples is within the bound on every repository and every CPU model seen.
  - CI cold: golyze is at least 10 times faster than golangci-lint on every repository (geometric mean 0.03 of its time).
  - Developer-machine cold: met in four runs. The geometric mean of golyze / guff was 0.79 to 0.81, and the worst repository was 1.049 (tools, on AMD EPYC 7763).
  - On 2 CPUs: met in six runs of the commit that made the own lister the default. The geometric mean was 0.862 on average for wall time and 0.961 for CPU time.
- The edit scenarios save files as Claude Code does, by renaming a temporary file over the original. An in-place write missed that such a save made golyze run `go list` again.

The time targets are for built-in rules and pattern rules. For up to 100 rules written in Go that use no facts, on 4 CPUs, they are:

| Condition | Target |
|---|---|
| No-change rerun | within 0.1 seconds |
| After editing a function body or an exported API | within 0.3 seconds |
| After editing `go.mod` | within 0.3 seconds, or twice the time without the rules |
| Cold run on a developer machine | at most 1.5 times the time without the rules |

- Pattern rules get the last one too, for 100 rules of one shape on lazygit. It is met: at most 1.06 times for rules that name a function and 1.24 for sequences that name none (see [the performance log](performance-log.md#2026-12-23-pattern-rules-look-only-where-the-function-they-name-is-called)).
  - A no-change rerun with the 100 rules takes 67ms on lazygit (p95). It passes 0.1 seconds, by up to 20ms, on large repositories where the rules find many thousands of issues, which golyze prints again on every run.
- With 100 such rules split between two rule modules, whose configurations apply to different directories of lazygit, a run costs one more process: about 0.05 to 0.08 seconds more after an edit than with all of them in one module, 1.25 times as long cold, and the same after no change. On a developer machine in use, an edit took 0.26 to 0.35 seconds, so the target above is not always met (see [the performance log](performance-log.md#2026-12-23-the-go-rules-of-several-configurations-run-together)).
- Editing a rule has no target. golyze then builds itself again and checks every package.
- The figures for API and `go.mod` edits on the Linux runners are still to be measured.

The one-file change target applies both to the measured change (adding a comment at the end of the file) and to a change that inserts a line in the middle and shifts the positions of later declarations.

- Respond fast enough for an editor or a hook to call it on every edit.
- Support two ways to write custom rules:
  - Patterns with type conditions (no build needed)
  - Rules whose logic is written in Go (using go/ast and go/types as they are)
- Run existing go/analysis analyzers.
- Cover, in principle, all of golangci-lint's built-in linters. Map the configuration options to golangci-lint's as well, so that a migration tool can convert them.

### Features for AI agents

They are listed in priority order. Features that close loopholes and features that keep measuring rule precision are almost absent from existing Go tools, so they are the center of differentiation.

#### Close loopholes

When an agent gets stuck, it silences lint with suppression comments or slips past checks. The NCDC case and research such as ImpossibleBench show this.

- Report these as diagnostics in their own right: a newly added suppression comment, a suppression without a reason (off by default), a change that weakens rules in the configuration file, and a change to what a repository rule detects (see [Changing a rule](#changing-a-rule)). New and weaker are judged against the baseline, and a person approves by adding an approval file that shows in the pull request (see [Baseline](#baseline)).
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

- Make "why this is wrong" and "what to use instead" (`hint`) required fields of a rule. Output not only the forbidden form but also the helper to use instead and the premise to respect.
- Give each fix a safety level (the same distinction as rustc's `MachineApplicable` / `MaybeIncorrect` / `HasPlaceholders`), and let agents apply only the safe fixes automatically.
- Also report what was fixed automatically. If the agent cannot see a violation that an autofix removed, problems arise when it writes an import and its use in separate edits: the lint between the two edits can remove the import.
- Print only the failures, briefly, to agents and people alike. Say at the end how many there are. Make detailed explanations available later through `golyze explain <rule>`.
- Report syntax errors and type errors first, and state explicitly when analysis was skipped.
- Show the agent only the violations its change added.
  - Existing violations stay in the baseline and out of the agent's view.
  - When a newly enabled rule reported every old violation alongside the agent's own, agents treated the output as noise and turned the check off (see [Repository rules next to go.vet files](#repository-rules-next-to-govet-files-2026-12-22)).

#### Fit into the agent's work loop

- Ship usage instructions for agents inside the binary as skills (`golyze skill get`; see [Instructions for agents](#instructions-for-agents)).
- Set up `golyze.yaml`, the skill stub, and the AGENTS.md addition with one command (`golyze init`).
- An agent is told to run `golyze run --new`. golyze has no hook command, and no process that stays between runs (see [Not planned for now](#not-planned-for-now)). Only an editor starts one, the [language server](#editors).

#### Let the agent also do the work of adding rules

- A pattern written in `.golyze/rules/` and listed in `golyze.yaml` takes effect with no build. The intended workflow is that the agent writes new rules itself.
- Provide commands that run the AST dump, trying a rule on a code snippet, and fixing the rule as one loop (`golyze rule`).
- Start a new rule in shadow mode (record only) or as a warning, measure its precision (see [Measuring a rule](#measuring-a-rule)), and then make it an error. A team can require a reason for suppressions.
- A rule changes freely while it is `shadow`. Changing what a `warning` or `error` rule detects needs approval.
- Through a skill for writing rules (`golyze skill get golyze-rule`; see [Instructions for agents](#instructions-for-agents)), propose rule candidates from the conventions written in AGENTS.md, and conversely propose removing from the document the conventions that were moved into rules. In the research done, no tool that actually ships this was found.
- Do not turn every fixed bug into a rule by default.
  - Agents write such rules cheaply, but rules written from a single bug rarely caught anything later.
  - Offer this for bug classes that recur, such as a timer allocated on every iteration of a loop.

### Adoption features (required)

These are features that golangci-lint's configuration does not have (checked against the configuration schema in the same repository).

| Feature | Description | Example in ESLint / Oxlint |
|---|---|---|
| Per-file overrides | Change the rule set and settings per glob | `files` in flat config |
| Shared configuration | Load a configuration distributed as a Go module with `extends` | `extends`, configurations distributed via npm |
| Baseline of existing violations | Record the number of violations per declaration and rule, and fail only when the number grows. Pull requests never edit the record: approvals are added as new files, and one command shrinks the record. The same record holds suppression counts and a summary of the configuration, to judge new suppressions and weakened configuration. | ESLint's bulk suppressions (when the count is exceeded, all violations of that rule in that file are shown) |
| Migration | Convert `.golangci.yml` to a golyze configuration | `@oxlint/migrate` |

### API for writing rules

Making the API polished is part of the goal. [Custom rules](#custom-rules) records what is decided. Candidates for the rest:

- A selector syntax like esquery, combined with type conditions.
- An AST explorer that also shows node types, where a rule can be tried on the spot.
- Examples in the same file as the rule, as in ESLint's RuleTester (see [Examples](#examples)).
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

- the module graph of one main module with a pruned graph (go 1.17 or later), of `vendor/modules.txt`, or of a workspace, with `replace` in go.mod and go.work;
- the `./...` walk: nested modules, `testdata`, `_` and `.` directories, vendor, and go.mod `ignore` directives;
- file selection through go/build's `Context`, given the go command's tool and release tags, so build constraints, file-name suffixes and `go1.N` tags match;
- embed patterns, cgo's implicit imports, and the test variants and recompiled copies of `-test`.

It falls back to `go list` for everything else, and the run logs the reason: go lines before 1.17 (an unpruned graph), `exclude` in a workspace module, a main package with a `default.pgo` (go lists copies built for the profile), import paths go rejects, and any package go would report with an error (a missing import, an `internal` violation, an import cycle, two packages in a directory, a case collision). Matching errors byte for byte would mean reproducing the go command's diagnostics; falling back keeps them exact. `GOLYZE_LISTER=go` lists with `go list` alone.

The files the lister reads whole (the Go files of non-standard packages) go to the parser and the hasher instead of being read again. For a file that can change (outside the module cache), the stat is taken before the read, so a hash never pairs new contents with an old stamp. Each file's bytes are released on their first read.

A process reads each package of the standard library once per build context, however often it lists packages. This keeps the tests fast, which run golyze many times in a process. Packages of modules are read again for every listing, since they can change between two runs.

`bench listdiff` compares the two listings field by field per repository and configuration, and `internal/load/testdata/listown` holds fixtures ported from cmd/go's script tests. Both must stay identical; a difference is a bug in the lister, or a case to add to the fallback.

- `-test` generates test variants (such as `p [q.test]`), so identify packages by the `go list` ID, not by import path.
- Pass each module's Go language version (the `go` line in `go.mod`) to the type check.
- When `CGO_ENABLED=1` (the default), type-check every non-standard cgo package, dependencies included, from the Go files cgo generates. Faking `import "C"` in a dependency gave C constants no value, and fyne's dependencies then failed to type-check (map keys built from them collide). For a package of the standard library, `import "C"` is faked as a dependency, and real when the package is a target or under `cmd/` ([#392](https://github.com/golyze/golyze/issues/392)).
  - As a dependency, only its API counts, which exposes no C types. So a module that imports `net` needs no C compiler for it, and golyze can ship the types and facts.
  - The function bodies of a target are linted. With the fake, expressions there had no type, and 39 runs of rules crashed on `golyze run cmd`. A target that uses cgo is therefore never taken from the shipped types and facts, and what is read from them refers to its real types.
  - The packages under `cmd/` in `cmd/cgo/internal/test` import each other and expose C types in their API, so there the fake is wrong for a dependency too. Only packages under `cmd/` can import them, so no module pays for it.
  - `go list -compiled` produces these files, but compiles and links all of the package's C code when the Go build cache lacks it (8.4s for go-sqlite3). Running the cgo tool alone writes only the Go side (0.32s there, 4.6s for go-gl's OpenGL headers). The prototype races the two and keeps the winner's files in its cache by the hash of the cgo inputs, so a later run does neither. While `go list -x` prints no command, it is reading the build cache, and the cgo tool runs one package at a time so that its C compilers do not slow it down (threefold on fyne); the first command it prints lifts the limit. The cgo tool gets one extra header, which declares the variable of cgo's not-type probe (`name *__cgo_undefined__2;`) with an incomplete struct type: undeclared, it made gcc search every identifier for a spelling suggestion once per C function or variable, 81 of the 86 seconds of go-gl/gl's cgo step on a Linux runner. Declared, the line is still an error for anything but a type, and cgo writes the same files. The cgo files come in the background: only the cgo packages wait for them, and the rest of the graph is parsed and checked meanwhile.
  - The cgo tool passes any flag on to the C compiler, while the go command refuses those that could make the compiler load code. So golyze runs the tool only on packages whose `#cgo` flags, pkg-config names and pkg-config output are on the go command's list of allowed ones. It leaves the others to `go list -compiled` alone, which knows `CGO_CFLAGS_ALLOW` and the like. When that refuses a package, the run fails with its message, as it does when pkg-config fails. Both are to become findings of the package ([#364](https://github.com/golyze/golyze/issues/364), see [Exit codes](#exit-codes)).
  - When the C compiler or the cgo tool fails on a package, golyze reports why at that package, as a type error (see [Exit codes](#exit-codes)), and lints the others. The reason comes from the go command, since golyze's own way to run the cgo tool can be why the tool fails. When several files of a package fail, it is that of the first by name. The cgo tool takes `GOMAXPROCS` files at once and ends at the first that fails, so `go build` names another one from run to run, and golyze asks again with `GOMAXPROCS=1` for a package with several cgo files. When only the go command fails, the files of the cgo tool are used: the go command also checks the flags for the linker and the C++ compiler, and compiles and links the C code, which Go files do not need to be checked. Without this rule, the result depended on which of the two was first. golyze still type-checks the package with a faked `import "C"`, for its importers, but drops the errors of go/types: constants from C have no value then, so valid code has duplicate map keys. An importer that uses such a constant, or a C type, is not analyzed either.
  - A finding in these files is placed in the file that cgo read. cgo copies the author's `//line` directives, and go/scanner takes the relative names in them from the directory of the file that it reads, here a cache. golyze takes them from the directory of the package instead ([#524](https://github.com/golyze/golyze/issues/524)). The file that cgo's first directive names is replaced by the file of that name in the package: with `-trimpath`, the go command shares cgo's output between checkouts, and the directive names the checkout that was built first ([#624](https://github.com/golyze/golyze/issues/624)). cgo's own directives below one of the author count from it, so golyze matches the author's directives in the output with those in the source to find the line as written, which `//golyze:ignore` needs, and which is where a finding is reported when the directive names a file that is not Go. Below a directive without a column, cgo says nothing about the code after a call that it rewrote. When it put such a call on fewer lines, the line numbers up to the author's next directive are too low, as in the messages of the Go compiler.
  - The `-compiled` listing does not wait for the first: a scan of the patterns' directories for Go files that import "C" under the environment's build constraints starts `go list -compiled -deps` on them alongside `go list -deps -test`. The first listing stays the source of truth: only the packages it reports with cgo files are taken, and any the scan missed, or that the early listing did not produce, are listed after it as before. The early listing stops at its first `-x` command, since a build cache without cgo's output leaves the race to the cgo tool. When the early listing reaches every cgo package, the cgo tool waits until that listing ends or starts building: read from the build cache, the listing finishes first, and the C compilers' work would be thrown away (go-sqlite3's dev-cold CPU time, +15% once the package listing got faster). It starts only on the first run of a configuration with the cache and when the Go build cache directory exists: after that the cgo cache most likely holds the files, and without a build cache the listing would only stop at its first command.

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

For the standard library, every analyzer golyze knows has the facts that ship with the binary, whatever else is enabled. Only analyzers golyze does not know are computed there, from source, and the cache entry of such a package holds only their facts. A build without shipped facts computes those of every analyzer. The shipped facts are for packages that are only imported: with them, golyze is done with a package without looking at its source. A package of the standard library that is a target is linted from its source like any other ([#621](https://github.com/golyze/golyze/issues/621)).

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
  - Environment variables (`GOFLAGS`, `GOOS`, `GOARCH`, `CGO_ENABLED`, `GOEXPERIMENT`, `CC`, `PKG_CONFIG`, and others), the `go env -w` settings file (`GOENV`), the GOROOT path, and the Go toolchain version.
  - What `pkg-config --cflags` answers for the packages with a `#cgo pkg-config` line.
  - golyze's configuration and rule files.
  - The files that a linter reads by itself.

#### What the prototype does

- One entry per package, found by the package's own inputs: source hash, configuration (including rule files), golyze build, Go environment and build tags. An entry records, for each dependency, the public API hash and facts digest it was computed with, and is used only while they still hold. Packages are decided in dependency order, and the misses are computed in as few driver runs as early cutoff allows.
- The source hash of a package outside the standard library holds the names of the packages it imports. A dependency is checked against, and its entry lists, only the imports that its declarations refer to, found by those names. A package without files has no name, so without the names in the hash, the entry written after a file was deleted listed no such import and stayed in use when the file was back.
- The source hash of a package that can change holds its module's path, version and go line. It holds the contents of go.mod only while an enabled check may read the file (`Check.IgnoresGoMod` is unset, the default for a new check and for a Go rule whose source does not pass the scan under [Go rules](#go-rules)). The rules of `golyze:recommended`, golangci-lint's five default linters and pattern rules do not read it, so with only those enabled an edit of go.mod computes only the packages whose dependencies or go line it changed.
- Some linters read files that are neither Go code nor golyze's configuration: `goheader` its `template-path`, `godoclint` a `.godoclint.yaml`, `gomodguard_v2` with `local-replace-directives` the `go.mod` of each directory that replaces a module, `gocritic/ruleguard` the files that match its `rules`, and `revive/package-directory-mismatch` looks for a `.git` in the directory of a package. `Check.Reads` lists the paths, from the package's directory and the options, also those that hold nothing yet, and may list a glob. The entry of a package holds only while they are the same, and so does the result that a no-change rerun returns. The listing of packages stays valid when one changes. A file that a linter reads and does not list there gives old results; `local/linter-input` reports a direct read in `internal/linters`, but does not see one inside a linter's own module. `Check.Reads` lists no package that a rules file of `gocritic/ruleguard` imports, such as one with a bundle of rules, so an edit of such a package in the same repository keeps the old results.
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
  - An enabled check finds objects of imported packages by name (`linters.Check.FindsByName`): a Go rule whose source does not pass the scan under [Go rules](#go-rules), or a pattern rule whose `implements` or `assignable-to` names another package's type. No importer records references. The key of a linted package also covers each such type of a package that it does not import directly: the sources of that package and of the non-standard ones that it imports, without the function bodies, and of those that use cgo also their C files and headers, or that there is no such type.

  A hash over objects includes their package's name, and a type of another package is described with its package's name, since messages print types with it.
- The references and imports in the entry of a dependency in the main module include those of the bodies that its facts come from, also when the facts are those of a linted package. The entry then holds or not by itself, whichever packages the next run lints.
- Facts are stored per package with the entry, and their digest takes part in the validity check, so a change that keeps the API but changes facts still recomputes importers. An importer can also read facts of a package it does not import: `d.New().F.Old()` calls a method of `e.X`, and may have to report that it is deprecated. The hash of a type of another package, in the API hash and in the hashes of referenced objects, therefore covers the facts of the type's package, so such a change reaches the importers that reach the type, and no others.
- The digest covers the values gob sends, not its bytes: gob writes a map in random order, and numbers types in the order a process first meets them. For a fact type with its own `GobEncode` it covers what that returns. Some use gob themselves (`govet/inline`'s, NilAway's), so golyze numbers the types of its own cache entries before any fact is encoded, which gives inline's types the same numbers in every process while only built-in rules are enabled. With a Go rule such as NilAway, the first fact encoded decides the order, so importers can be checked again without need, never too rarely.
- The fixes of a package's findings are stored in its entry, also by a run that does not ask for them, so `--fix` after a plain run analyzes nothing again. For a no-change rerun they are stored apart from the manifest, which every such rerun decodes, and only a run with `--fix` reads them.
- Entries are written while the rest of the graph is analyzed: a package's entry goes out once its analyzers and those of the computed packages it imports are done. Linted packages are filtered (`//golyze:ignore`, generated files) first. A run that records an error writes no entry for packages that finish after it. The manifest's directory stamps are taken right after the listing, before the analysis.
- What cgo needs can appear where golyze does not look, such as a header that a system package installs. So a package on which cgo failed, and every package that depends on it, gets no entry, and a run with such a package leaves a manifest that no later run takes for its result. Each run tries cgo again until it works.
- What pkg-config answers is in the source hash of a package that asks it, and in the key of a type of that package that a rule names. A no-change rerun asks again, which takes one process per such package. The answer comes from `.pc` files that golyze does not know. Where pkg-config looks for them depends on `PKG_CONFIG_PATH`, `PKG_CONFIG_LIBDIR` and other variables, which differ between its implementations, so comparing a list of variables would miss a change of a file or of another variable. golyze does not ask when a `#cgo pkg-config` line has an argument that the go command may refuse. Such a package gets no entry and is checked in every run.
  - The go command does not notice such a change itself. When the Go build cache holds the package from before it, `go build` passes with the old flags, and golyze with an empty cache can take the same files from there.
- The facts of the standard library ship inside the binary for known builds (toolchain, GOOS, GOARCH, `CGO_ENABLED`, no build tags or experiments), so a cold run computes facts only for non-standard dependencies, and for the standard library only those of Go rules.
- So do the standard library's types, as export data (`go/gcexportdata`, about 1.8MB per build, each package compressed alone): a run of a known build reads the packages it needs instead of parsing and checking them, which took 40 to 110ms of every cold run's critical path. Export data holds only what importers can reach, so facts about other objects in the bundle are skipped.
- A cached run is wrong whenever it differs from a run on an empty cache, so tests compare the two. `TestCachedEdits` in `internal/cli` makes a fixed table of edits, and the command in `internal/cachetest/generate` looks for cases that are missing there (see [CONTRIBUTING.md](../CONTRIBUTING.md#the-cache)). An edit after which the two are known to differ has the number of its issue in the table, until the fix removes it.
- Measured results are in [docs/performance-log.md](performance-log.md).

#### Inputs of the listing

Beside the listed files and the environment, these decide which packages and files a run covers. One type collects them (`listingInputs` in `internal/engine`), and every check of whether a listing still holds compares what it recorded. An input that a check would list by itself is one that the others miss.

- **The files that decide the modules:** the `go.work` in use, the `go.mod`, `go.sum` and `vendor/modules.txt` of the main modules, the `go.mod` of each module that `replace` takes from a directory, and the file that `-modfile` names. A module without a package in the run counts too, because its requirements can raise the version of another module.
- **Where go looked before that:** each directory from the current one upwards that has no `go.work`, or no `go.mod`, up to the one in use.
- **The directories of the main modules, and those where a pattern starts,** such as `./testdata/...`.
- **The directories of all other packages that can change,** with those above them in their module: an import reaches packages in `testdata`, in a directory with `_`, and in a replaced module. golyze does not walk a whole replaced module, since each directory costs a run without changes one more look at the disk.
- **The directories where an import would be in another module that can change,** when no module has it or a module with a longer path does.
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

### Coverage of built-in linters

All of golangci-lint's linters are go/analysis analyzers wrapped by golangci-lint's `goanalysis` package. golyze runs them in its own process, all but the formatters and nolintlint, whose work [golyze's own rules about comments](#migration-from-golangciyml) do. `go test ./internal/upstream` fails with the names of the linters that golangci-lint has at the revision of [the benchmark corpus](../bench/corpus.json) and golyze lacks. There are two ways to cover a linter.

| Path | Target | Strengths | Weaknesses |
|---|---|---|---|
| Port natively into the core | The 5 default linters, and linters that are widely used or slow | Rides on the single traversal and shared type information, and meets the speed targets | Porting effort, and behavior drift from the original implementation |
| Run the original Go implementation | All other linters | Broad coverage quickly, and behavior matches the original | Its cost is the original's: a second intermediate representation, or a traversal of its own |

Every linter runs as its original implementation today. Native ports are chosen by measured usage and run time (see [the performance log](performance-log.md#native-ports)).

- Between the two, a check can keep the original implementation's logic in a copy that skips, with a cheaper syntactic test, the nodes it cannot report on; the original's own test data then checks the copy. The prototype does this for six staticcheck checks whose time went into its pattern matcher (see [the performance log](performance-log.md#staticcheck)).
- Checks that share an expensive input can share the work of reading it while keeping their logic. The prototype does this for the checks on staticcheck's IR: one pass finds the call sites 31 of them look for, the IR of imports holds only what the package refers to, and the functions of generated files, whose diagnostics golyze drops, get no body unless a fact reads it, and their package-level initializers stay out of the init function. The upstream test data of every check on the IR checks the result, and the facts are compared with and without the skipped bodies. On roots the same holds for syntax: a check whose diagnostics in a file depend only on that file's syntax, the package's types and facts, and the IR runs without the generated files, with the inspector and the type index built again from the files it sees. Which checks qualify was established by reading each one: of the default linters, ST1000, SA5008, testinggoroutine, hostport, and asmdecl look across files and see every file, as do analyzers with facts or a result. A generated file with a line directive is kept, since its diagnostics may land in another file (cgo's output). gocritic's embedded rule groups likewise share the standard library types their engines import, read from golyze's bundled export data, and gosec's taint analyzers share a call graph built only when one reads it.

- Some linters (contextcheck, depguard, dupl, errcheck, gocognit, goconst, gocritic, gocyclo, gomoddirectives, gomodguard, gomodguard_v2, gosec, importas, promlinter, revive, unconvert, unused) depend on golangci-lint's own mechanisms (`WithContextSetter` / `WithIssuesReporter`). golyze has a layer of its own that plays the same role (`internal/linters`).
- Check that behavior matches by running golyze and golangci-lint on the same repository, removing the output thinning (`max-issues-per-linter: 0`, `max-same-issues: 0`), and comparing the diagnostics.

#### golyze's own rules about code

golyze also has rules that no linter has, under `golyze/`. They are off by default, also in `golyze:recommended`. Their issues are treated like those of any linter: comments suppress them, and golyze keeps one issue per line, unlike for golyze's rules about its comments and configuration.

- `golyze/nil-wrap` ([#192](https://github.com/golyze/golyze/issues/192)) reports wrapping an error that is nil on every path to the call. It follows the statement lists of a function instead of its SSA form: in the prototype, a version on SSA had 18 findings where this one had 16, and cost about 13% more CPU time on caddy. It gives up where the statements do not show the value: an error that a closure assigns or whose address is taken, in a closure any error declared outside it, and functions with `goto`. A wrapper with a second `error` parameter, such as `Wrap(err, replacement)` of `github.com/juju/errors`, can return an error for nil, so it is not reported. Every other wrapper of an `errors` package is taken to return nil for nil.
- `golyze/lost-write` ([#193](https://github.com/golyze/golyze/issues/193)) reports a write to a field of a struct copy that nothing reads afterwards. A copy is a range value, a value receiver or parameter, or a local variable that got a struct from somewhere else than a composite literal. It follows the uses of the variable over the control flow graph of the function, not SSA form, which keeps the order of reads and writes. It gives up where it cannot see every read: a closure, `defer` or `go` statement that uses the copy, a named result, and an address that is taken. The exception is a function of the same package that only writes through the pointer it gets: passing it the copy is a write. It skips a function with a label named `_`, since the graph takes all of them for one place. No facts of other packages are needed, so golyze does not analyze the bodies of dependencies for it. It reads the other files of the package, including generated ones, so it is not a `Local` check.
- `golyze/late-header` ([#195](https://github.com/golyze/golyze/issues/195)) reports a change to a response header after it was sent, through a parameter of type `http.ResponseWriter` or a variable made of it, such as `h := w.Header()`. It follows the statement lists of a function and reports a change that any path reaches after a send, so a missing `return` after `http.Error` is found. A send does not reach the next iteration of a loop, since a flag often keeps the headers from being set twice there. Where an encoder, a template, a copy or a flush fails, it may have written nothing, so the branch of its error is not reported. It stays silent on a trailer that the package declares by a constant name, on every change in a function that declares one by a name that is not constant, on a key that begins with `"Trailer:"`, and, where the function declares a trailer or uses `http.TrailerPrefix`, on a key that is not constant. It does not follow helper functions. It reads the other files of the package for trailers, including generated ones, so it is not a `Local` check.
- `golyze/new-pointer-comparison` ([#196](https://github.com/golyze/golyze/issues/196)) reports `==`, `!=` and a `switch` case with `&T{}` or `new(T)`, and `errors.Is` or testify's `ErrorIs` and `NotErrorIs` with such a target. A type of size zero, or one whose size a type parameter decides, is left alone. For the calls, so is a type with a method `Is(error) bool`, and a type of another package in which any type has one, since that method may accept a new value and reading its body would take facts. Nor is a type of a package that the linted one does not import, which it reaches through an alias: the cache keys a package by the APIs of its imports, which do not hold the other types of such a package. `io/fs` is the exception, for `os.PathError`, since the standard library cannot change. It does not read the `Is` methods of the linted package either, so one that accepts another type of that package is not seen. The export data that golyze carries for the standard library leaves out unexported types, so the standard library packages with an `Is` method are a list in the code, which a test compares with the toolchain's source. An `Is` method added anywhere in a dependency changes the result for packages that never name that type, so while the rule is on, a cached package holds only while the whole API of each dependency does (`Check.FindsByName`).
- `golyze/scanner-err-in-loop` ([#198](https://github.com/golyze/golyze/issues/198)) reports a `for` loop whose condition calls `Scan` of a `bufio.Scanner` and whose body calls `Err`, when `Err` is not called on the scanner after the loop. vet's `scannererr` accepts any call of `Err`. It does not follow the control flow: a call that stands after the loop, in a closure or a `defer`, or in a loop around it counts. It stays silent where other code gets hold of the scanner: a parameter or a result of the function, and a scanner that is used in another way than through its methods, such as passed to a function or assigned to a second variable, or that a variable got from somewhere else than a call or a composite literal. A field or a package variable is reported like a local variable, although another function could check it. A loop on a struct that the function wraps the scanner in, with `Err` checked on the scanner itself, one that a `goto` leaves for an earlier check, and one in a closure that also holds an earlier check and is called again are reported wrongly. The message does not say that `Err` is always nil inside the loop: after a read error with data left in the buffer, `Scan` can return true while `Err` is already set.
- `golyze/local-time-as-utc` ([#199](https://github.com/golyze/golyze/issues/199)) reports `Format` and `AppendFormat` of a local time with a constant layout that ends in `Z`, `UTC` or `GMT`. A time is local where every source of its value is known: `time.Now`, `time.Unix`, `ModTime` of `fs.FileInfo`, and the variables, fields and results of the package that hold only such values. `Add`, `AddDate`, `Truncate` and `Round` keep the sources of their receiver. `time.UnixMilli`, `time.UnixMicro` and `Local` return local time too and are not taken as sources, since the issue does not name them. The rule does not follow the control flow: one unknown source anywhere silences the variable. A zero value counts neither way, or `return time.Time{}, err` and every field would be silent. Unknown are parameters, values whose address is taken, and the exported fields of a struct that decoding can set: one that a pointer to is used as `any`, also as a type parameter constrained by it, and one that is a type argument of a generic type, or of a function that has no parameter of that type, such as `decode[T]([]byte) (T, error)`, or gets a pointer to it, such as `*[]T`. Decoding is not seen, and its result can be reported wrongly, where a pointer reaches reflection through an interface with methods, where a generic function passes what it decodes to a callback, and where anonymous structs written apart are assigned other than one value at a time. A package that assigns `time.Local` gets no finding; one that another package sets to UTC is reported wrongly. Fields and package variables are followed only through the writes of their own package, exported ones too, so a write in another package is not seen. Test files are neither reported nor read for sources. It is wrong where an `fs.FileInfo` returns UTC, such as that of a zip archive. It reads the other files of the package, so it is not a `Local` check.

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
- **Reproducing go/packages information:** Without `pass.Module`, musttag runs `go list` by itself and produced false positives. The information that go/packages provides must be reproduced exactly, including old specifications. This kind of drift is found only by comparing against golangci-lint, so always run it as a regression test against real repositories.
- **Surrounding processing:** golyze reimplements the exclusion of generated code and the merging of duplicates on the same line. Suppression comments are golyze's own (see [Suppressions](#suppressions)); what they cover is dropped before the merging, so that it does not hide another diagnostic.
- **Not measured:** with tests and cgo included, the 17 linters that depend on golangci-lint's own mechanisms, and repositories larger than 1,251 packages.

### Memory

Release the AST and type information of a package early, once its analysis is done. staticcheck writes the result for each package to disk and drops it from memory. Memory is recorded, not a target (see [Goals](#goals)).

### Custom rules

Repository rules have IDs of the form `local/<name>`, and a rule runs only when a `golyze.yaml` lists it with a level. There are two kinds: pattern rules, which need no build, and Go rules, which golyze builds into a copy of itself. The decisions below are provisional. Open items are listed under [Open questions and risks](#open-questions-and-risks).

#### Where rules live

- Rules sit in `.golyze/rules/` next to a `golyze.yaml` and belong to that configuration. A configuration that extends it by relative path gets its rules along with its levels: rule definitions flow through `extends` the same way levels do.

  ```text
  repo/
    golyze.yaml                    local/no-direct-sql: error
    .golyze/rules/
      no-direct-sql.yaml         pattern rule, shared
      go.mod                     Go rule module, shared
      ctxfirst/ctxfirst.go
    services/billing/
      go.mod
      golyze.yaml                  extends: [../../golyze.yaml]
      .golyze/rules/
        no-float-money.yaml      pattern rule, billing only
    services/search/
      go.mod
      golyze.yaml                  no extends: sees no shared rules
  ```

  - A file in `services/billing` sees the shared rules and billing's own. A file in `services/search` sees neither. Listing a shared rule there is an unknown rule ID, and the error names the configuration that defines it.
  - Two visible rules with the same ID are a configuration error, so a module cannot silently replace a shared rule.
  - `golyze config show` prints, for each rule, the file that sets its level and, for a rule of the repository, what defines it: the file of a pattern rule, the module directory of a Go rule.
- Remote shared configurations still carry no rules (see [Shared configurations](#shared-configurations)). Sharing pattern rules across repositories is open.
- `go list ./...` skips directories starting with `.`, so the project never lints or builds `.golyze/rules/` as its own code.

#### Pattern rules

Write the pattern as a snippet of Go code, and combine it with relational operators (`inside`, `not-inside`, `has` and `not-has`) and type conditions. Use ast-grep's syntax and ruleguard's type conditions (type match, assignability) as references.

`subscribe` is determined from the kind of the pattern's root node, so pattern rules can run in the same traversal as built-in rules.

The prototype has no shared traversal. Its pattern rules share an index instead, built once per package: the calls, the statements made of one call, and the blocks and `case` and `select` clauses holding such a statement, by the last name of the function called.

- A rule that names a function, in the pattern or in the `object` condition on its callee, looks only at the nodes the index has under that name. For a pattern of several statements it takes the rarest of the functions named.
- A rule that names none tries every node of its root's kind.

A file that imports `"C"` is matched as it is written, while its package is type-checked from [what cgo makes of it](#package-resolution) ([#443](https://github.com/golyze/golyze/issues/443)). There, `C.CString(s)` is `(_Cfunc_CString)(s)`, and a call that passes a pointer is a function literal around the C function, so a pattern written from the source found nothing. golyze walks both syntax trees together and gives the code of the file the types of the output. When the file that the output was made from cannot be read, golyze matches the output: the go command also runs cgo on the Go files that SWIG writes, and deletes them. Rejected: type-checking the file itself, as gopls does. That checks the package twice, and go/types then takes `C.free` for a variable in every place once the package also passes it as a function pointer.

```yaml
# .golyze/rules/no-banned-call.yaml
options:
  functions: { type: "[]string", default: [time.Now] }
message: "Do not call {f}."
hint: Use clock.Now so tests can control time.
pattern: $f($*_)
where:
  f: { object: { in: $options.functions } }
examples:
  invalid: ["func f() { _ = time.Now() }"]
  valid: ["func f() { _ = time.Unix(0, 0) }"]
```

- One rule per YAML file. The ID comes from the file name: `no-banned-call.yaml` is `local/no-banned-call`. `message` and `hint` are required.
- A rule file and `golyze.yaml` each hold one YAML document. A second one is an error, so that nothing below a `---` is left out without a word. A `---` with nothing but comments after it is not one.
- A rule declares its options with a type and a default. `golyze.yaml` sets them like the options of built-in rules, and unknown keys and wrong types are configuration errors.
  - Options are referenced only in `where` conditions and in the message, never spliced into the pattern text. The pattern alone then decides which nodes the rule subscribes to, and a value in `golyze.yaml` cannot turn the pattern into invalid Go. The conditions `object`, `type` and `text` take one. golyze refuses one in `implements` or `assignable-to`, whose types it finds before the options of each file are known.
  - A rule has one set of options per file, as built-in rules do. Banning two lists with different messages takes two rules.
  - Without options, a monorepo that wants a shared rule with a different list per module would have to copy the rule, which undoes the sharing.
- A `fix` is a suggestion by default, applied by `--fix-suggestions`. `--fix` applies it only when the rule (`fix-safety: safe`) or `golyze.yaml` declares it `safe`, and `golyze.yaml` wins. `golyze rule test` asks a rule with a fix for an example of the fixed code ([#101](https://github.com/golyze/golyze/issues/101)).
  - An agent-written fix should not be applied unchecked. Biome treats plugin fixes as unsafe by default for the same reason.
  - The fix is text, with the source text of what the metavariables matched. Printing a syntax tree instead would lose comments and layout.
  - golyze adds the parentheses that keep the operands inside the fix and around it together. The author of a rule sees neither the operands nor the place.
  - A match gets no fix when the fix would delete a comment, or lose the `...` of an argument, which the pattern does not compare. The finding stays.
  - A pattern of several statements also matches in the body of a `case` or `select` clause. It gives one finding for a block or clause, and its fix replaces every match in it. One finding for each match would change what rules without a fix report.
  - Such a match ends at the first statement where it can, while the finding goes by the longest one, as `has` and `not-has` need. Replacing the longest one would take the code between two pairs of `Lock` and `Unlock` for a part of one.
  - `inside` and `not-inside` go by the nearest end for the same reason, so what is before, between and after the pairs is not inside.

#### Go rules

- `.golyze/rules/` is a Go module of its own, with its own `go.mod`, so the rules' dependencies stay out of the project's `go.mod`. ruleguard resolves its rule dependencies through the linted module, which breaks in repositories with several modules (go-ruleguard issue #253).
- Rules are go/analysis analyzers, written with go/ast and go/types. The module lists them in one exported variable (the exact form is open). Third-party analyzers are imported there like any dependency, so `go.sum` pins them and Renovate or Dependabot update them.

  ```go
  var Analyzers = []*analysis.Analyzer{ctxfirst.Analyzer, nilaway.Analyzer}
  ```

- The ID is `local/` plus `Analyzer.Name`, whether the analyzer is written in the repository or imported: `local/ctxfirst`, `local/nilaway`.
- golyze refuses a module that `analysis.Validate` refuses, as `go vet` does, so a `Name` is a Go identifier, unlike the name of a pattern rule. For another name, the error says which one to take and which `golyze rule rename` to run. Rejected: a warning for some time before names such as `no-exit` are refused. No release before the check could run Go rules, so only a golyze built from source was affected, and `analysistest` fails for such a rule anyway. Releases run Go rules now, so the same change would break more repositories today. Known limit: when the baseline has the Go rules and two names have to change, `golyze rule rename` refuses both, and only a build from before the check can rename them one by one. Reconsider with a warning for one release if a repository in use turns out to have such names.
- Options in `golyze.yaml` are passed as the analyzer's flags (`Analyzer.Flags`). Unknown keys are configuration errors.
- Rules are tested with `analysistest` and `// want` comments, like any analyzer. A small Go package from golyze, `hint`, attaches a hint to a diagnostic. It is optional, because imported analyzers do not carry one. Whether a fix is safe is declared in `golyze.yaml` ([#81](https://github.com/golyze/golyze/issues/81)).
- `hint` is a Go module of its own in golyze's repository, so a rule module that requires it does not take on golyze's dependencies.
  - The hint travels in the diagnostic, as a suggested fix without edits whose message starts with `hint: `. Other drivers report the same message. Related information would not do: golangci-lint reports each piece as an issue of its own, and `singlechecker` prints it on a line of its own.
  - golyze reads this form and does not import the package. A rule module therefore keeps the version of the package that its `go.sum` pins, and golyze must keep reading the form for as long as rules use it.
- golyze builds itself again with the rule modules (self-rebuild), once per combination of rule modules in effect, and caches the binary. The rules then run in the same process, scheduler and cache as built-in rules. The key includes golyze's own build and, for every module in the combination, its `go.mod`, `go.sum` and Go sources, the files its packages embed, and the packages it imports from modules that a `replace` directive takes from a directory. The rule directory and a package of it that is imported can be symbolic links. Only the packages it uses count, so a rule module can import a package of the repository it checks without a build after every edit. The binary is built for the machine golyze runs on, also when `GOOS` or `GOARCH` name another. golangci-lint's module plugins returned stale results when the key missed a plugin's version or the source in its subdirectories (golangci-lint issues #6826 and #6950).
  - The prototype generates a main package that calls `golyzemain.Main` with the modules' `Analyzers`, and builds it in a workspace with golyze's module and the rule modules. The modules are combined with minimal version selection, as `go.work` does. When the combination fails to build, golyze prints the build output and exits with code 2.
  - One binary per combination, not one per repository: a rule that fails to build stops only the configurations that use it. One binary would also refuse two modules with the same path, or two that import the same analyzer, and the modules would raise each other's dependency versions.
  - A run whose configurations use several combinations has one process for each. The golyze it starts as, chosen by the configuration of the first target, lints the packages of its own combination and those without Go rules. It starts the binaries of the other combinations as child processes, each of which lints the packages of its combination, and puts the findings together before anything that needs all of them: unused suppressions, the baseline, one finding per line, and fixes.
    - Every process lists the packages and type-checks what its own packages need. The cached API hashes, facts and findings belong to one binary, so a cold run costs more with each combination. At most one child per four cores runs at a time, because each needs the memory of a run.
    - A run without changes starts no child. It checks that the binaries are still those the last run used.
    - A child reads a pipe from golyze to its end and exits, so that the rules do not run on when golyze is killed. This starts once the packages of the rule modules are initialized: an `init` function that never returns is not covered.
    - A process that a rule starts can outlive the run, and no run waits for it. One started in an `init` function also inherits the lock on the copy that `--new` lints, so golyze unlocks the copy when it is done, after the golyzes it started have ended. If the one that lints the copy crashes, those that it started in turn end by themselves, which can be a moment after the unlock. A golyze that a signal ends, Ctrl-C included, does not unlock it: the next run with `--new` then waits, without a message, until that process ends.
  - A rule module reuses another module's helpers through an ordinary import with `replace`. This is independent of `extends`.
  - A configuration that enables no Go rule runs the golyze it was started as, except that `golyze explain` of a Go rule builds it, on or off, to read its description, and `golyze run --rules` and `golyze baseline record --rules` build the Go rules that are off for the linted files to look up a `local/` ID that nothing else knows. One that enables a Go rule runs the cached binary in its place: the measured overhead is one process start. golyze replaces its own process (`execve`) with it rather than starting a child, so no signal that ends golyze, `SIGKILL` included, leaves the rules running. Windows, for which golyze does not build yet, needs another way.
  - A golyze built from a checkout imports golyze from there. A release has no source tree, so it downloads the module of its own version with `go mod download`, which follows the user's `GOPROXY` and verifies checksums ([#626](https://github.com/golyze/golyze/issues/626)). The version and the commit are those the go command recorded in the binary. Rejected: carrying the source in the binary, because the build needs golyze's dependencies from the network all the same.
  - golyze's `go.mod` takes some modules from its subdirectories with `replace`, and a module's archive leaves out subdirectories that have a `go.mod`. The release downloads those as modules too, by the pseudo-version of the release's commit, since they have no tags of their own, and names them in the `go.work` it generates.
  - The build uses the profile of golyze's command, which the go command would not find for a generated main package.
- Running in the same process avoids a second type check: the rules see the core's own `types.Info` and facts, the cache stores their facts with the built-in rules' facts, and early cutoff covers them. The measurements are in [docs/performance-log.md](performance-log.md#go-rules).
- golyze scans the source of the rule modules while it builds them, to know whether the rules' findings in a package depend only on what the cache tracks: the objects the package's source refers to, its facts, and its module's path, version and go line. If so, Go rules take part in both cutoffs, the one by referenced objects and the one for go.mod. If not, the whole combination of modules takes part in neither, and `golyze run -v` says which line is the reason.
  - The scan type-checks the rules and goes by permission. A rule may use a list of standard library packages, a few packages of golang.org/x/tools (the analysis API, inspect, ctrlflow, buildssa), and any package whose own source passes. Within these, a rule must not take the scope or the import list of a package other than the one analyzed, ask for the file or line of anything but its own syntax, list all facts, type-check source again, look up members of an SSA program, or read files. Anything unknown fails the scan, which costs time and never a finding.
  - While a Go rule that fails the scan is enabled, a package's API hash also covers its unexported names, what it imports, and the APIs of its dependencies, and no dependency is left out of the type check. Such a rule can still go stale when it depends on where a dependency declares something, on another file it reads (except go.mod), or on state it shares between packages.
  - Rule authors declare nothing. A wrong declaration would lose findings without a message.
  - A test lists the API of go/types and x/tools that leads from one package to another, so that a new Go or x/tools version that adds to it fails until someone decides whether rules may use it.
- golyze treats the facts of its own analyzers in special ways, and knows those analyzers by the type of their facts. A Go rule may have the name of one of them.
- The facts of Go rules are gob-encoded like those of built-in rules, so a rule's fact types must be gob-encodable. A fact that is not fails the run with the analyzer's name; one whose empty value alone cannot be encoded (NilAway has such a type) is fine.
- A package reads the facts of a Go rule on the packages it imports in encoded and decoded form on every run, with or without the cache, as under `go vet`. What the encoding leaves out (unexported fields, facts on objects importers cannot name) is therefore missing from the first run on, instead of only once the cache is used. golyze prints no warning about it. The facts of golyze's own analyzers skip this step, because a test shows that encoding them loses nothing an importer reads.
- A rule that lists all facts gets those about the standard library from its source instead of from the export data golyze carries, which leaves out what importers cannot reach.

#### go.vet files

golyze aims to read the `go.vet` files of golang/go#82464 and run the analyzers they enable, but not for now. Go 1.28 RC 1 has them behind `GOEXPERIMENT=vetfiles`. The time to start is when Go has them without the experiment, and repositories that use them ask for it.

- A repository can already share its analyzers: a `go.vet` file can name one from `.golyze/rules/` when the project's `go.mod` requires that module and replaces it with the directory (checked with Go 1.28 RC 1).
- `//nolint` has no effect on the findings of `go test`, and `go vet` does not run these analyzers.

- A go.vet file has no baseline, so a rule enabled there fails `go test` until every old violation is fixed. golyze would report only what a change adds, so the rule can start working before that.
- Once golyze reads the files, a repository lists its analyzers once, in the standard place, and golyze stays an addition to `go vet` rather than a replacement for it.
- Open: how a rule enabled in both a go.vet file and `golyze.yaml` gets its level.

#### Changing a rule

- **While a rule of the repository is at `warning` or `error`, each part of what it detects has to be one that the record beside it accepts. A part that no record has is new and passes, unless the record of the configuration already has the rule at one of these levels.** `golyze/weakened-config` reports it, at its own level and only in a module with a record, and `golyze approve` approves it. Otherwise an agent stuck on a rule could add one exclusion to the rule file and pass, with no change to `golyze.yaml` to see. The tests of this rule are `TestChangedRules` and `TestJudge`.
  - The parts are the file of a pattern rule, the module of a Go rule, and a premise that a `golyze.yaml` gives the rule. Each has a key: `local/no-exit`, `local/*.go` and `golyze.yaml:local/no-exit premise`.
  - The mark of a style rule is compared like a part, although it changes nothing that is detected, because with it [`golyze rule demote`](#measuring-a-rule) approves a lower level by itself. Its key is `local/no-exit style`, or `golyze.yaml:local/call style` for a Go rule. Adding it to a recorded rule at `warning` or `error` needs an approval. A rule that is new or at `shadow` can carry it without one, and taking it away needs none. All marks have one hash, so a compaction drops the hash of a mark that is gone from a rule that is still there. Otherwise a mark that a person took away could come back without an approval.
  - In a pattern rule every key counts except `message`, `hint`, `examples` and `style`, which do not change what is detected. A key that golyze learns later counts without another decision. Layout, comments and the order of keys do not.
  - In a Go rule module every Go file counts except the tests, for all rules of the module: golyze cannot tell which rule uses a function. So do files for another system or build tag, files that the code embeds, C and assembly files, every `replace` directive but for the version that it puts in place, and the packages that the module imports from a directory that one names, or all of them when it imports none. The repository around the rules is the exception: there only imported packages count. Line ends of source files do not. The hash is therefore the same on every machine, unless git gives an embedded text file other line ends there, which `.gitattributes` prevents.
  - Dependency versions in `go.mod` and `go.sum` do not count. A dependency bot cannot run `golyze approve`, and its pull requests are reviewed as usual. The exception is a module that a directory replaces for one version only, since another version leaves the directory out. Such a bot also raises the `go` line, so only crossing 1.22 counts there, below which the iterations of a loop share their variables.
  - A rule that is `shadow` or `off` in every configuration changes freely, so writing and refining a rule happens in `shadow`. Lowering a rule to `shadow` in order to edit it is itself a weakened configuration, and a rule that is raised again after an edit is compared with what was accepted before.
  - Adding a rule needs no approval, except a Go rule in a module whose rules are recorded.
- The record sits next to the rule directory, in the `.golyze/` beside `rules/`, also where there is no `go.mod`. A change to a shared rule therefore needs one approval, not one per module that uses it. For a premise in `golyze.yaml` it is the `.golyze/` beside that file.
  - Whatever records a configuration with a rule at `warning` or `error` records the parts of the rule that no record has. This keeps "new" from being true twice: `golyze baseline record --rules golyze/weakened-config`, `golyze baseline compact`, and the approval of a new `golyze.yaml` all do so. Deleting the hash of a rule, or moving the rule to another directory, is therefore reported.
  - `golyze baseline compact` in a module updates the records beside all rules that the module uses, so the pull request of the scheduled job has more than one `.golyze/` when rules are shared.
  - Not covered: what a Go rule reads while it runs, the code of dependencies and which version go selects, a package that only a dependency imports from a replaced directory when the rules import others of it or the rules are inside it, files in directories below a package with C code, options in `golyze.yaml`, and a Go rule that needs no approval and changes others, since all run in one process.
  - A module knows only its own record. When a shared rule is new for it and has no hash beside it, its compaction records the rule as it is, although another module may have had the rule from another place or from before golyze compared rules. The approval of a new `golyze.yaml` can do the same when it sees several modules of Go rules and one of them has no hash: `golyze approve` does not build the rules, so it cannot tell which module a rule of another configuration is in. So does `golyze init`, for a rule of the module that another module has from it. Either way, the new hash shows in the diff.
- `golyze rule rename <old> <new>` renames the file of a pattern rule and rewrites the ID in the configurations and suppression comments that mean this rule. For a Go rule the author changes the `Name` first, since a program that edits Go code cannot know what else uses it.
  - **A rename carries over what the baseline has for the old ID and accepts nothing else: a rule that also detects something else, has a lower level or gets another suppression is reported as without the rename.** The tests of this rule are `TestRenameIsNoWayAroundTheGuards` and `TestRenameGoRule`.
  - Each baseline that covers a configuration with the rule gets an approval file with a [`renames` section](#file-formats), also without entries for it, since another branch can add some. An ID that a configuration, a comment, a rule or the baseline already has is refused as the new one, since what was allowed for that rule would then be allowed for this one. As compaction keeps the hash of a rule that is gone, its ID stays taken.
  - For a Go rule, the new hash of the module is accepted only when the module had an accepted one with the old `Name` put back. Comments with the ID in the module count as part of the rename. With any other change to the module the command refuses, as nothing then tells that the analyzer is the same rule. Otherwise a strict rule could be deleted and one that finds nothing take its place.
  - The command only sees the files as they are when it runs, so a rule with the new ID could be taken out before it and put back after it. It therefore goes by what the baselines accepted, in every directory of the repository, whether or not a configuration sees the rules there: it refuses when one has the hash of a pattern rule with the new ID, when an accepted module of Go rules has an analyzer with it, and when such a module is not as it was accepted, since the names in it are then unknown. The price is that two modules with a rule of their own cannot both rename it to the same ID once the first one is recorded.
  - These refusals do not stop someone who also changes the records for a moment, for example with an approval that is deleted after the rename, or who uses a record in a nested repository, which the command does not read. The approval file that remains looks like that of an honest rename. For a Go rule it also accepts the new hash of the module, so `golyze run` reports nothing about the module either. A person therefore has to check the file against the diff, like any approval: the same rule has to be there under its new ID, no rule may be gone, and in Go rules only the `Name` and comments with the ID may differ.
  - `golyze run --new` reads the comments and the record before the change with the new ID. It takes the renames from the approval files, and from git where a rule has another name and detects the same, so it also works without a baseline and after a compaction. After a compaction in the same change, git tells of a rename only when no other rule has the old ID now and nothing else about the rule changed, or about its module for a Go rule. Otherwise the room that the baseline had for the rule counts as allowed by the change, so the last line of the output has new violations there as newly in the baseline, and its suppressions without an approval count as new. When a change gives the ID of one rule to another, also to one in another directory, what a rule had before the change can count as of another one. A new suppression can then stand in for an old one that is gone from the same function, and the other renames that the configuration sees can go unread. `golyze run` still reports the suppressions, and accepts that room with or without a rename.
  - Not covered: a recorded Go rule that has its name in a constant, which the command refuses since it cannot put the old one back, comments in YAML files that mention the ID, and files in nested repositories, `vendor` and `node_modules`. When two branches each rename a Go rule of the same module, neither accepted the module that both make, so `golyze/weakened-config` reports it after the merge. A branch that recorded something under the old ID and is merged after the compaction needs to record it again, since the baseline no longer knows of the rename. So does a branch that recorded the first baseline of a module that shares the rule, since the rename had no baseline there to tell. In both cases `golyze run` reports the violations, as it reports a suppression comment with the old ID that another branch added. In the second one it cannot compare the detection of the rule until its hash is recorded again.
  - The refusals need a recorded hash, which `golyze/weakened-config` asks for. Without one, an author can replace a pattern rule by an analyzer that was there before and rename it, as they can change what a rule detects without a report.
- A rule that fails to load, parse, or build is a configuration error (exit code 2), never skipped. ruleguard logs and skips broken rule files by default, and a Biome plugin under `overrides` never ran, with no message (Biome issue #12850). A rule that silently does not run looks like a clean result.

#### Examples

- `golyze rule new <name>` writes a pattern rule that passes its examples to `.golyze/rules/` next to the `golyze.yaml` in effect, and prints the line that adds it at `shadow`. It does not edit `golyze.yaml`. Without one, `golyze rule test` reads the rules of the current directory, where `rule new` writes them.
- Each pattern rule carries at least one invalid and one valid example, and `golyze rule test` runs them. ast-grep fails a test run that matches no rule or runs no case. The prototype implements this, plus `golyze rule try <rule.yaml> <file.go>` for writing a rule in a loop and `golyze rule ast <file.go>[:line]` for the syntax tree, types and object names that rules see. Both check the file together with its package, so that a name of the package is the one `golyze run` matches. `rule try` names the file that it was given and the line and column of each match in it, in the form of `golyze run` but without following `//line` directives, says when nothing matched, and exits with 0 either way ([#317](https://github.com/golyze/golyze/issues/317)). Examples name standard library packages without importing them; golyze adds the imports before type-checking an example.
- A wrong name in `object` makes a rule report nothing ([#264](https://github.com/golyze/golyze/issues/264)). Only what the rule file, `golyze.yaml` and the golyze version decide stops `golyze run`: a likely mistyping of a name in the table of the standard library's API. Rejected: judging by the installed Go, its source or the modules of the build, which refused correct rules for some users of a shared rule. `golyze rule test` may ask them, since it stops no run ([rules](custom-rules.md#names)).
- `implements` and `assignable-to` hold whether or not the linted package imports the package of the type they name ([#434](https://github.com/golyze/golyze/issues/434)). golyze lists a package that nothing in the run imports, type-checks its declarations apart from the run, since it may import the linted package, and replaces in them the types that the linted package reaches by name, since go/types takes those of two checks for different ones. A name that means no type, or one of several, makes the condition neither true nor false, so that `not` does not report every value. `golyze run` then warns on stderr on each run, from the cache too, and does not stop: whether the type exists depends on the modules of the build and on what is linted, as for the names in `object`.
- `golyze run` also runs the examples of each enabled pattern rule whose file changed since they last passed. A change that breaks its own examples then fails the next run with exit code 2, even when the agent did not run `golyze rule test`.
  - Only examples that type-check with the standard library alone are run. One that imports or names anything else can break without a change to the rule, when a package of the repository changes or in another module that shares the rule. So can one that is not reported because the type in `implements` or `assignable-to` is not in the installed standard library. An unused variable or import does not count as a type error.
  - `golyze run` adds the standard library imports itself and never asks goimports, which looks in the current directory and the module cache too. `golyze rule test` still does, so that examples may use the repository's packages, and so do `golyze rule try` and `golyze rule ast` for code they check alone.
  - An example is left out when two standard library packages fit a name it uses, such as `template.New`, because goimports may take either. `crypto/rand` is preferred as goimports does, and a later major version such as `encoding/json/v2` only serves what no other package has.
  - Standard library packages are read from GOROOT, never from a vendor directory or GOPATH. A GOROOT that an update of Go removed is replaced by the go command's, and cgo is off where the go command turns it off. A package that still cannot be loaded is an error rather than a reason to leave the example out, unless another package fits the name.
  - That a rule passed is cached under its file's content, golyze's build, GOROOT and the target platform. Runs with no change do not look.
- The cost allows it: the standard library's types are loaded once per run, and checking 100 rules with two examples each takes about 1 second, one rule 0.08 seconds (macOS).

#### Measuring a rule

The numbers come from [Rules at `shadow` over past commits](#rules-at-shadow-over-past-commits-2026-12-23).

- **How often a rule fires does not decide on it.** Two rules gained 55 and 53 findings in the same commits, of which 42 and 0 were wrong. Someone has to read findings.
- **Sample ([#161](https://github.com/golyze/golyze/issues/161)):** `golyze rule sample <rule>` picks 30 findings to read, from the code that exists.
  - With 30 findings and none wrong, the share of wrong ones is below 10% with 95% confidence.
  - It takes what `golyze run` would report in the module at any level, `shadow` and what the baseline allows included, one finding for each line of a rule. Suppressed findings are left out.
  - The choice goes by a hash of each finding's declaration, its line and its position among equal lines there. Rejected: a hash of the line alone, which picks equal lines all or none, so that 30 findings can be one line repeated. Rejected: the rule's ID in the hash, since a rename would then change the choice.
  - Waiting for new findings takes too long: 9 of 64 pairs of a rule and a repository gained 30 over the measured commits, while 30 had that many from the start.
- **The bar of 10%** can be met, but by few rules as first written: 3 of 26 had no wrong finding among those read, and only one of them had 30 to read. Reading the wrong findings shows how to narrow a rule. One from a fixed bug went from 17 right of 34 to 17 of 17.
- **Judgments ([#161](https://github.com/golyze/golyze/issues/161)):** `golyze feedback <rule> <file>:<line> --useful`, or `--not-useful --reason "..."`, records what a person or an agent found.
  - Each is a new file under `.golyze/feedback/`, with the layout and naming of the [approval files](#what-is-committed) and the same record of what the rule detects as in [Changing a rule](#changing-a-rule). Pull requests therefore do not conflict.
  - For a built-in rule it has the golyze version instead of what the rule detects, and an upgrade ends no judgment. `golyze rule rename` gives the judgments of a rule its new ID.
  - It also has the rule's options. A judgment stops counting when a repository's rule or the options change, or when the rule is turned off for its file. Otherwise the judgments from before a rule was narrowed would still speak against it.
  - A judgment changes neither the result of a run nor the allowance, so it needs no approval. A team can leave the directory out of its CODEOWNERS entry.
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
  - The share counts only findings that `golyze rule sample` had picked. Those reported on their own are mostly bad ones and are shown apart.
  - Below 30 judgments it says that there are too few, unless every finding was judged. That needs a finding, and a module that compiles, since findings can be missing otherwise.
  - A judgment counts for as long as it does for `golyze rule sample`, also after its finding was fixed or suppressed. Rejected: only the findings that the code has now. Fixing what is right would leave a rule with what is wrong.
  - A finding with several judgments from the sample is not useful when one of them says so.
  - It lists the rules that have a finding, a suppression or a judgment that counts.
  - It says that a rule meets the bar when the share is below 10%. That is an estimate: only 30 judgments with none wrong give the 95% confidence above.
- **Lowering a level ([#164](https://github.com/golyze/golyze/issues/164)):** `golyze rule demote` lowers a style rule from `error` to `warning` when at least 30 sampled judgments are committed and more than 10% of them are not useful.
  - It writes the change to `golyze.yaml` and an approval file with the numbers, since a lower level is a [weakened configuration](#new-suppressions-and-weakened-configuration). A scheduled job runs it and opens a pull request, as for `golyze baseline compact`, and a person merges it.
  - Unlike `golyze approve`, the job asks nobody before it writes the approval file. The person who merges the pull request approves. An agent asks the user before it runs the command, as for `golyze approve`.
  - A rule that is not marked as style is never touched. A repository marks its own with `style: true`, in the file of a pattern rule, or next to the level of a Go rule in `golyze.yaml`.
  - Only the judgments of the commit that is checked out count, whatever the working tree has. Otherwise one checkout could decide by judgments that nobody else sees.
  - The approval covers only the change from `error` to `warning` that the command made. What the baseline did not accept before stays reported, since nobody approved it.
  - It changes no file outside the module, because another module can extend that and nobody judged the rule there. Such a rule stays at `error` in all places, and golyze names the line. So does one whose level a YAML alias shares with other rules. A rule that `golyze:recommended` leaves out of test files stays at `error` as long as only the preset sets it: an entry would need an override that turns it off in test files, and that would also turn it off in every file that extends this one, those of other modules included.
  - A nested module that uses the same `golyze.yaml` gets the lower level too. Refusing that would leave nothing to lower in a repository with one `golyze.yaml` for several modules. A record of the nested module still reports the change.
  - **golyze marks a built-in rule when its findings are only about layout, naming, comments, the size of code, or the choice between forms that do the same, so that leaving one can never leave a bug, a vulnerability or a performance problem. When in doubt, it does not.** The list is `styleRules` in `internal/linters/style.go`, and its test is `TestStyleRules`. Upstream tags do not decide: go-critic tags `builtinShadow` and `regexpMust` as style, which can point at a bug, and most linters have no tags. A rule whose options can forbid something, such as the keys of `sloglint/slog-style`, is in doubt.
  - The mark is not in the hash of what a rule detects. Otherwise marking a rule would end the judgments that show it to be not useful. It has [an approval of its own](#changing-a-rule). While that is missing, the command does not lower the rule: the approval that it writes would stay after the mark is taken away again.
  - Rejected: a run that ignores the level when the numbers are bad. The same commit would give different results as judgments are added, and `golyze/weakened-config` would not see it.
  - Rejected: only naming the rule. Someone would have to write the change and its approval by hand, and until then the rule keeps failing runs.

#### Running repository code

- With Go rules, `golyze run`, `golyze baseline record` and `compact`, `golyze migrate golangci-lint` when it records what remains, `golyze rule sample`, `golyze rule stats`, `golyze rule demote`, `golyze feedback`, and `golyze config show` build and run code from the repository, without asking, and so does `golyze explain` of a Go rule or of the linter `local`, also when no Go rule is on. So does `golyze rule new`, to refuse the name of a Go rule, which only a golyze built with the rules can list. `golyze rule rename` does so when a directory of rules that it looks at has Go rules, to learn their names. `golyze run --rules`, `golyze baseline record --rules`, `golyze rule sample`, `golyze rule stats` and `golyze feedback` also do so for a `local/` ID that is neither a pattern rule nor a Go rule enabled for the linted files, with the Go rules that the configurations of the run and that of the start directory see. The documentation says so. Pattern rules run no code. `golyze rule test` type-checks from source what an example imports, so an example that imports a package with cgo runs the C compiler with the flags its files ask for. When the go command may refuse one of them, the example fails instead, also with `CGO_CFLAGS_ALLOW` set. `golyze rule try` and `golyze rule ast` load the package of the file they are given as `golyze run` does, so for a package that uses cgo they run the C compiler as well, with the flags that the go command allows.
- Who starts `golyze run` chose to run it in this repository, as they run `go test` and `make` there. Claude Code asks the user to trust a folder before running the hooks it defines.
- A trust step for `golyze run`, like `direnv allow`, would add a step for every developer and CI job, and an agent can run that step itself.
- `golyze lsp` asks for trust, because an editor starts it without anyone choosing to. VS Code has workspace trust, but Neovim starts a language server as soon as a file of its language is opened, and reading someone else's code must not run it. The client names the trusted directories in `initializationOptions`, which come from the user's own settings. golyze keeps no list, so a repository or an agent in it cannot add to one through golyze.
  - A directory is compared after its symbolic links are followed, so that a link inside a trusted one trusts nothing elsewhere. This is decided anew for each check, which then runs in the directory that the links lead to: by way of a link from an untrusted repository, it would read the `golyze.yaml` and Go rules of that one. Unsaved text below a linked directory is left out, since the go command would otherwise list the package there. What applies to a trusted module from above it, such as a `golyze.yaml` with Go rules, runs too, as it does for `golyze run`.
  - Elsewhere the server only looks for `go.mod` and `golyze.yaml`, to tell the user about the setting. It starts no process, not even the go command, which can download a toolchain that `go.mod` names.
- The Go team chose differently for `go.vet` files (golang/go#82464, see [go.vet files](#govet-files)): workspace analyzers run only under `go test`, and `go vet` and gopls would need explicit consent.

### Configuration

golyze reads `golyze.yaml`: a table of rules keyed by check-level rule IDs. Without one, it runs `golyze:recommended`, except for the rules that [compare with a record](#new-suppressions-and-weakened-configuration). The decisions below are provisional. Open items are listed under [Open questions and risks](#open-questions-and-risks).

```yaml
# Shared configurations from modules and several builds do not work yet (planned).
extends:
  - golyze:recommended
  - github.com/acme/go-lint-config@v1.4.0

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

- Every rule ID has two parts, `linter/check`: `staticcheck/SA4006`, `govet/printf`. A linter with a single check still gets a check name (`errcheck/unchecked-error`). golyze's own rules use `golyze/`, and repository rules in `.golyze/rules/` use `local/`.
  - The rule ID is the key for `golyze explain`, per-rule precision metrics, suppressions, and the baseline. One shape lets all of them handle it the same way.
  - golangci-lint selects whole linters, and each linter has its own vocabulary for its checks: `checks: ["all", "-ST1000"]` in staticcheck, `enable` in govet, tags in gocritic, a `rules` list in revive.
- A value is either a level, or `{ level, options }`. A Go rule can also have `style: true` there ([#164](https://github.com/golyze/golyze/issues/164)), under `rules` only. Levels are `off`, `shadow` (record only), `warning`, and `error`.
- `warning` was `warn` until [#314](https://github.com/golyze/golyze/issues/314), so that `golyze.yaml`, the output and the records can use one word. The output has to say `warning` where it names the level of a finding: a GitHub problem matcher drops lines whose severity is not `error`, `warning` or `notice`. With `warning` in the output and `warn` in `golyze.yaml`, 12 of 12 edits that models made to `golyze.yaml` were wrong, and with one word, 0 of 12. `warn` is an unknown level, also in a record that an earlier golyze wrote, and the error suggests `warning`. At the commit that `golyze run --new` compares with, a `golyze.yaml` or a record that says `warn` cannot be read either. golyze compares without it, so a weaker configuration or a missing baseline that was already there can be listed as new. When the change removes a record, golyze stops on such a record instead. Rejected: accepting both words.
- Options belong to rules. There are no linter-wide settings: staticcheck's `dot-import-whitelist`, `initialisms`, and `http-status-code-whitelist` are each read by a single check (ST1001, ST1003, ST1013).
- A linter declares every option in code with its name, type and default (`linters.Option`), and nothing else defines options: the checks on `golyze.yaml`, and the output that lists options, read the declarations. Each run starts from the defaults, so one process can run a linter with several sets of options.
- The top-level keys are `extends`, `rules`, `overrides`, `ignores`, and `builds`.

#### Format

- YAML only. YAML is the dominant configuration format in the Go ecosystem: GitHub code search finds about 73,000 `.golangci.yml` / `.golangci.yaml` files against about 640 `.golangci.toml` files, and goreleaser, sqlc, buf, gqlgen, and mockery all use YAML.
- golyze accepts no second format. ESLint's flat-config posts call accepting several formats "in hindsight, to not be a great idea": rules came to depend on values only the JavaScript format could express. One format also means one code path when golyze edits the file.
- Unquoted `off` is read as the string `"off"`, although YAML 1.1 reads it as `false`.
- golyze edits `golyze.yaml` (migration, adding rules, rule renames) while keeping comments and formatting. `yaml.v3` only finds the place, and golyze changes the bytes there: written back by the library, a file loses blank lines and alignment. It then parses the result and compares it with what it meant to write. An ID behind an alias or an escape is an error rather than a guess. Appended entries use block style even when the surrounding entries use flow style.

#### Composition

- Order: the entries of `extends` from left to right, then the file's own `rules`, then the matching `overrides`. Later entries win.
- A redefined value replaces the earlier one entirely. This covers a rule's level and options, and the `ignores` and `builds` lists. The file alone then shows the full value. The cost: overriding one option of a rule from a shared configuration resets the other options set there to the rule's defaults.
- A finding follows the options in effect for the file it is in. Linters keep their options in variables, and some rules look at several files, so golyze runs a rule on the whole package once for each set of options its files have, and keeps the findings in the files that have that set. The runs with other options start when every analyzer of the run before is done, and share its parsing and type checking.
  - Facts are computed once, for all packages. An option that facts depend on, and every option of a Go rule, whose code may read a flag only once, must have one value in all entries that turn the rule on. Otherwise golyze exits with code 2 and names the rule. For a Go rule, this is per combination of rule modules, since each has a process of its own. The check looks at the entries and not at the files they match, so that the same configuration does not fail for some targets only.
  - An entry that turns a rule `off` does not count. Rules that share a setting with it, as those of gosec do, keep the setting.
- Rules are enabled in groups through presets:

  | Preset | Contents |
  |---|---|
  | `golyze:recommended` | the rules that hold in almost every Go repository (see [What golyze:recommended holds](#what-golyzerecommended-holds)), and golyze's own rules about [the comments of other tools](#comments-of-other-tools) and [new suppressions and weakened configuration](#new-suppressions-and-weakened-configuration) |
  | `golyze:<linter>` | the checks the linter enables by default |
  | `golyze:<linter>/all` | all checks of the linter |

  Every rule in a preset is `error`. In golangci-lint, any issue fails the run, and `severity` only changes how output is labeled.
- A preset can leave a rule out of test files. The limit belongs to the entry that the preset has for the rule, so an entry in the file itself replaces it. If the preset had an entry in `overrides`, that would win over `rules`, and `staticcheck/SA4010: error` would have no effect in tests.
- No categories and no wildcards. In Oxlint, the per-rule settings of a shared configuration win over the consumer's categories, so a consumer's `pedantic: off` does not turn off a shared configuration's pedantic rule. A rule filed under an unexpected category can also stay disabled without anyone noticing (React Hooks' `rules-of-hooks` sits in `pedantic`).

#### What golyze:recommended holds

`golyze:recommended` is for a repository without a linter configuration. A rule is in it for what it reports, whether or not golangci-lint runs it by default. Moving from golangci-lint does not depend on it: `golyze migrate golangci-lint` writes the [presets of the linters](#migration-from-golangciyml).

- A rule is in when all of this holds:
  - It is about correctness, or about an idiom that the Go project describes: in Effective Go, the Go wiki or the documentation of the standard library, or through `gofmt -s`, `go fix`, or an analyzer that gopls has on by default.
  - Fewer than 10% of its findings are wrong: untrue, or true and not worth a change. A rule with fewer than 5 findings in the sample is in when `go vet` or gopls has it on by default.
  - For an idiom, more than half of the repositories already follow it. One that does not has at most 10 findings in the median, unless the rule has a safe fix.
  - The message alone says what to change.
  - It costs little next to the rest. Two rules of `revive` are left out for this: they alone would load what all of its rules share, a second of CPU time on x/tools.
- A rule that passes only outside test files is limited to those.
- Measured on 141 public repositories and checked on 87 others (2026-12-24), with two judges for each finding. The preset had golangci-lint's default linters before: 82% of their findings were wrong, mostly those of `errcheck`, and the median repository had 68. Of the findings of the rules chosen here, 5% are wrong, and the median repository has 5.
- `errcheck`, `unused` and `staticcheck/SA1019` are therefore left out. A team adds each with a line.
- Rules that find real bugs and miss the 10%, such as `ineffassign`, `govet/copylocks` and `staticcheck/SA4006`, are for a later `golyze:strict`. It would hold all of `golyze:recommended`, and rules whose findings need a closer look before a change. It is no place for all that was left out: `errcheck`, with 93% of its findings wrong, does not belong there. It needs a criterion and a measurement of its own.

#### Lookup

- Each file uses its nearest `golyze.yaml`, wherever golyze starts. Configurations are not merged with their ancestors. A nested configuration that wants its parent's settings extends it by relative path: `extends: [../../golyze.yaml]`.
  - The files of a package are in one directory, so a package has one configuration. A rule runs only on the packages whose configuration turns it on. The rules that need facts run on every package for the facts, and only the findings of the configurations that turn them on are kept.
  - `go.mod` has the configuration nearest to it. A check that reports there runs when that configuration turns it on, whatever package golyze runs it on.
  - `--new` lints both sides with the current configurations: a file at the base gets the `golyze.yaml` nearest to its place in the working tree. For a package that the change moved, that is its new place. Turning a rule on in a nested configuration therefore makes no old violation new. See [Changed files](#changed-files).
  - A cached result depends on the configuration of its package and on the options of the rules with facts, not on the other configurations of the run.
  - The Go rules of a configuration run only on its packages, in a process for each combination of rule modules (see [Go rules](#go-rules)). A package that the process for its combination did not lint is an error, because a rule that silently does not run looks like a clean result.
  - ESLint's flat-config posts say that "in hindsight", they would have removed the configuration cascade. Users did not notice configuration files in ancestor directories.
- There is no root configuration and no `root` flag. Every key, `builds` included, can appear in any `golyze.yaml`. A nested configuration with no `extends` stands alone.
  - Configurations with different build tags in one run exit with code 2, and the error names two of the files. This also covers a directory whose files the tags of the run leave out, which `go list` does not mention. Loading the packages separately for each distinct set of builds is what the design wants instead; it is open.
- `files`, `ignores`, and local `extends` paths resolve relative to the directory of the file they are written in, also when another configuration extends that file.

#### Scoping

- An `overrides` entry has `files` (globs) and `rules`, nothing else.
  - No `extends` inside `overrides`. ESLint's AND-merging of `files` and `excludedFiles` under `extends` in `overrides` was, in its authors' words, "confusing even to us".
  - No `builds`. Build conditions apply to a whole package, and a glob can split one.
- Globs support `!` for negation.
- `ignores` takes globs. The key keeps its name although `//golyze:ignore` hides a single finding: asked to leave out a directory or to hide one finding, agents chose the right one in all 11 runs that finished.
  - Files with the `// Code generated ... DO NOT EDIT.` header are excluded by default.
  - Ignored files are still type-checked as dependencies. Only their diagnostics are dropped.
  - One finding can still be in a generated or ignored file: that a package has a type or syntax error, or was not analyzed because it uses a type that does not exist, or because of cgo or an import cycle (see [Exit codes](#exit-codes)). A run must not pass on a package that does not compile, such as one with a mistake in an action of a goyacc grammar, whose output is marked as generated ([#522](https://github.com/golyze/golyze/issues/522)). The rules that need types do not run on such a package, so passing would also hide findings in its hand-written files; `go build` and golangci-lint fail on it too. Reconsider if the failure between an edit and regenerating the code often gets in the way, or if golyze fails on a generated file that `go build` accepts. What the go command refuses a package for is kept the same way, though golyze still analyzes such a package where it can. It goes there only when the package has no such finding in another file, since dropping it would hide that the hand-written files were skipped too. A package with only ignored files gets none.
  - `.gitignore` is not read, so the linted files match the files Go builds. `go list ./...` already skips `testdata`, `vendor`, and directories starting with `_` or `.`.
- Test files are always loaded. To skip them, add `**/*_test.go` to `ignores`; golyze then skips loading test variants of packages. Any other glob that covers test files only drops what is reported in them. A rule for test files only is enabled in an `overrides` entry for `**/*_test.go`.
- `builds` names build conditions (tags, GOOS). With several, golyze would load packages once per build and merge the diagnostics, labeling those that appear only in some builds.
  - A single load cannot cover every file: pairs such as `wireinject` and `!wireinject` define the same names.
  - Packages whose files do not depend on the conditions should be able to share cache entries across builds (not yet measured).
  - golyze implements one build. For another, run it again with `GOFLAGS=-tags=...` or `GOOS=...`.
  - `golyze run --new` names each changed file that the build leaves out, such as one behind `//go:build integration` ([#59](https://github.com/golyze/golyze/issues/59)). `golyze run` does not: rclone has 124 such files, most of them for another OS, and would list them every time.
- Not in the configuration: the Go version (read from `go.mod`), output format, concurrency, issue limits, and diff-only modes. These are CLI flags (see [Command line](#command-line)), because agents, humans, and CI want different output from the same repository.

#### Shared configurations

- `extends: [github.com/acme/go-lint-config@v1.4.0]`. golyze fetches the module with `go mod download`, so GOPROXY, GOPRIVATE, and the checksum database apply. Only the first run needs the network; later runs read the module cache.
  - Mutable versions such as `latest` are rejected.
  - Pinning through `go.mod` does not work: a plain `require` with no importing package is removed by `go mod tidy`. A `tool` line survives `go mod tidy`, but `tool` is meant for commands.
- Shared configurations may reference built-in rules and presets only. ESLint calls re-creating module resolution for name-based `extends` and `plugins` "one of our biggest regrets about eslintrc". Shipping custom rules through shared configurations would bring back that dependency problem.
- Extending a local file by relative path resolves no modules, and it does bring the rules defined next to that file (see [Where rules live](#where-rules-live)).
- When to build it, and whether such a configuration may bring rules of its own, is open ([#84](https://github.com/golyze/golyze/issues/84)).

#### Errors and upgrades

- A `local/` rule runs only when `golyze.yaml` lists it. The configuration then lists every active rule with its level, and lowering a rule's level always shows up as a configuration change.
- Unknown rule IDs, unknown keys, and wrong option types are configuration errors. golyze suggests the nearest valid ID and exits with a code distinct from the one for diagnostics. Otherwise, a typo such as `govet/prinft: error` would leave the rule off while the configuration looks stricter.
- An unknown rule ID is an error at every level: `govet/prinft: off` would otherwise leave the rule on. The same goes for a linter's older names (`vet`, `gosimple`), which only `golyze migrate golangci-lint` reads, in `//nolint` comments and golangci-lint's configuration. golyze had them as IDs before v0.0.1, so `golyze migrate` rewrites them.
- One exception: the names of Go rules are known only by building them, and golyze does not build them only for this check. When a Go rule module is visible and no Go rule is enabled, an unknown `local/` ID at `off` passes.
- Rules, options and presets that a golyze upgrade renamed or removed are errors as well. `golyze migrate` rewrites them in every configuration, suppression comment and baseline of the git repository ([#98](https://github.com/golyze/golyze/issues/98)).
  - The table in `internal/gone` says what every old name became. The errors of `golyze run` and `golyze migrate` read it, and an entry is never taken out. `internal/linters/testdata/names.txt` lists every linter, rule and option that a golyze has had, and a test fails when one disappears without an entry in the table.
  - An approval file with `renames` tells each baseline that has an old ID. `migrate` writes it without asking, since the table decides which rule it is, and not the author of the change. A baseline therefore reads no other rename of a built-in rule: an approval file that says `errcheck/unchecked-error: govet/printf` is an error. Rejected: reading the old IDs of a baseline as the new ones without a file. An older golyze, on another machine or in CI, would then not know what the entries are for.
  - The violations and suppressions of a baseline count for the new ID only with that file, so what is missing shows up in `golyze run`. Its configurations are compared with the new ID also without it. Otherwise `vet/printf: error` could become `govet/printf: off` by hand, and `golyze/weakened-config` would say nothing, since it passes over rules that golyze does not have.
  - **The new name is there already:** a configuration keeps its value, and `migrate` says so when the two differ. In a baseline, the higher level stays, so a lower one in the configuration is reported. An entry that has a number under both IDs keeps the higher one: the file with `renames` takes off what would count twice. That happens when someone changed the names by hand and recorded again, and the sum would allow as many violations again.
  - **Two rules that become one** each have an entry in the table, and are read like the case above. **One rule that becomes two** is entered as removed, with both to use instead, as `nolintlint/directive` is: `renames` has one new ID for an old one, and `migrate` turns nothing on.
  - **A removed rule** needs no approval file. The guard rules pass over it, and the next compaction drops what the baseline has for it.
  - `migrate` does not compact. A compaction rewrites the record from what the code has, which belongs in a change of its own, and it can only tell what is left for the new ID after the renames.
  - When a branch that recorded under the old ID is merged after a compaction folded the renames in, `golyze run` reports those violations, and running `golyze migrate` again helps. Its numbers come on top of those of the snapshots, as those of any approval file do. [`golyze rule rename`](#where-rules-live) cannot do that, since nothing tells what the ID stood for.
  - A compaction before `golyze migrate` keeps what was approved under the old IDs, since a run finds nothing of them.
  - `golyze run --new` reads the comments, the configurations and the record from before the change with the new names, so a change that only migrates adds nothing. Without an old name in the comments of a changed file, the state before the change keeps its cached results.
  - Limits when a baseline has an entry under both IDs, which takes someone who changed the names by hand and recorded again, or a merge:
    - `migrate` takes off what counts twice when it runs. The baseline allows both numbers when one branch migrates and another changes the names by hand and records again, when `golyze baseline move` moved the two numbers to different functions, or when someone writes the file with `renames` by hand, until a compaction that sees the code. `golyze run --new` still reports the violations that the change adds in that room, but not the suppressions.
    - golyze cannot tell an approval for the same code from one for more. It keeps the higher number, so `golyze run` can report something that was approved, and never hides more. This happens after a compaction folded the renames in, when two branches approved something in the same function, one under each ID, or when another compaction comes before the next `migrate`.
    - Two branches that both take off the double write the same file, which counts once, unless their baselines differ or a compaction comes between their merges. It is then taken off twice. `golyze run` reports what was recorded, and `golyze baseline compact` exits with 2 where a number is below zero, until one of the files is corrected.
    - `--new` can report what a change records for a rule that it also migrates, and suppressions that nobody had approved beside one that it records.
  - Limits of `--new` when the names in comments were changed by hand and the approvals still have the old ID. `golyze run` reports all of these suppressions:
    - As long as another comment still has the old ID, or when the change renames one, `--new` can report a suppression that the change did not touch. `golyze migrate` settles this.
    - It can report a suppression that moved together with its approval under the old ID.
    - In a function with comments and approvals under both IDs, it can take a comment that the change renames for one that nobody had approved before, and not report it.
  - Limits when the numbers of all files together are below zero for an entry under an old ID, as when two branches each moved the same approval away from it, and the new ID has numbers above zero:
    - `migrate` adds the two when they are for the same function, so that less is allowed there. `--new` can then report a suppression comment that was approved, though the change only migrates. `golyze run` reports it too.
    - Without `migrate`, `--new` can report a violation that the change approves for that function.
    - A change that migrates and deletes an approval file which took the number below zero makes room. `--new` takes that room for an approval, and only counts a violation that the change adds in it as newly in the baseline. The deleted file is in the diff.
  - Other limits: it needs a git repository, since a shared configuration can be above the module. It does not see IDs outside of configurations, Go comments and baselines, such as those after `--rules` in a script. A comment in YAML that is behind a removed entry goes with it. When a rule gets an old ID back, a baseline with the rename has to be compacted first. Where `migrate` takes out a whole comment, `--new` can show the finding on that line in place of a new one of the same rule in the file. A configuration for `--config` that extends a file outside the repository or below `vendor` gets no error about that file.

#### Tooling

- `golyze config show <file>` prints the configuration in effect for a file, and the file and line each value comes from ([#90](https://github.com/golyze/golyze/issues/90)).
- `golyze config schema` prints a JSON Schema for `golyze.yaml`, including the options of each rule, for editor completion through yaml-language-server ([#100](https://github.com/golyze/golyze/issues/100)). It is built from the declared options and from the keys golyze reads, and accepts any `local/` ID, so it does not depend on the repository. SchemaStore can follow once there is a release.
- Changes reported as weakening the configuration (prototype scope), judged against the summary recorded in the baseline (see [New suppressions and weakened configuration](#new-suppressions-and-weakened-configuration)):
  - lowering a rule's level, or removing a rule
  - adding to `ignores`, or an `ignore` directive to `go.mod`
  - lowering a level in `overrides`
  - removing an `extends` entry
  - adding a configuration file

#### Migration from `.golangci.yml`

| `.golangci.yml` | golyze |
|---|---|
| `linters.default: standard` | `extends: [golyze:govet, golyze:staticcheck]`, and a line under `rules` for each of errcheck, ineffassign and unused, which have one rule |
| `linters.enable: [staticcheck]` | `extends: [golyze:staticcheck]` |
| `staticcheck.checks: ["all", "-ST1000"]` | `extends: [golyze:staticcheck/all]` and `staticcheck/ST1000: off` |
| `govet.enable-all: true` | `extends: [golyze:govet/all]` |
| `linters.settings.<linter>.*` | options of the rules that read them |
| settings that select what a linter reports, such as funcorder's `function`, godoclint's `default` and `enable`, or iface's `enable` | the rules they select, on or off |
| `linters.exclusions.paths` and `paths-except` | `ignores` |
| `linters.exclusions.rules` with `path` and `linters` | `overrides`; `off` under `rules` when the path matches every Go file, as `(.+)\.go$` does |
| `path-except` | a `!` glob |
| exclusion presets | rules that are `off`, and rule options: `std-error-handling` becomes errcheck's excluded functions, `comments` the arguments of revive's `exported` |
| `text` that matches every message of a rule, such as `SA1019: ` | the rule is `off`, for the rule's `path` if it has one |
| `text` that names what `SA1019`, `noctx`, `shadow` or `G115` report | `ignore-symbols`, `ignore-functions`, `ignore-names` or `ignore-conversions` of the rule, under `overrides` when the exclusion has a path |
| `text` that fits an option golangci-lint has too | errcheck's `exclude-functions`, forbidigo's `forbid` without the pattern, goconst's `ignore-string-values`, misspell's `ignore-rules`, dupword's `ignore`, and the arguments of revive's `exported` and `unused-parameter` |
| other exclusions (`text`, `source`) | the rule stays on, and the migration report lists the exclusion with the number of findings it matches |
| `run.tests: false` | `ignores: ["**/*_test.go"]` |
| `run.build-tags` | `builds` |
| `nolintlint` | `golyze/unused-suppression: error` unless `allow-unused` is `true`, and `golyze/suppression-reason: error` with `require-explanation: true`. `require-specific` needs nothing, since a comment always names rules, and `allow-no-explanation` is reported |
| `linters.exclusions.generated: lax` | the files only lax mode treats as generated, listed in `ignores` (it reads every comment up to and just past the package clause) |
| `${config-path}` and `${base-path}` in settings | paths relative to `golyze.yaml`; options that hold paths, such as gocritic's ruleguard `rules`, resolve against the directory of the `golyze.yaml` that sets them. A file outside the repository is an error, since a configuration has to mean the same in every checkout |
| `issues.fix` | reported, with `golyze run --fix` as the replacement ([#81](https://github.com/golyze/golyze/issues/81)) |
| `issues.new-from-rev` and related settings | `--new` |
| `//nolint`, `//lint:ignore`, and `#nosec` comments | `//golyze:ignore` comments (see [Migrating suppression comments](#migrating-suppression-comments)) |
| other `run`, `output`, and `issues` settings | reported as CLI flags to use instead |

The converted file extends the presets of linters where that makes it shorter, and turns off the rules in them that golangci-lint did not run. For its defaults, that gives a file of 16 lines instead of 203. A preset of its own for these defaults was rejected: it would save four more lines, and add a second preset beside `golyze:recommended` to choose from.

golangci-lint selects paths with regular expressions, and `golyze.yaml` with globs. The conversion compares the two on the Go files of the repository, and reports an expression that no glob matches the same files as; it writes no approximation. A glob can select less than the expression only among paths that no file has yet: `pkg/client` becomes `**/pkg/client/**`, which leaves out a later `mypkg/clients`. An expression that matches no file here is converted literally and reported as not confirmed.

The command checks the conversion by linting: once without any exclusion, and once with the converted ones. It compares the findings of all rules, before golyze keeps one per line, with those the original expressions match.

- **The result hides a finding that no exclusion matches:** the part that hides it is left out, and golyze lints again until nothing is left to undo. A rule stays on in the files of that exclusion; an option loses one name, not all of them. A preset that hides some messages of a rule therefore turns the rule off only where the rule reports nothing else. A noisy rule gets noticed; a check that silently disappears does not. A finding that another exclusion matches does not count, since golangci-lint hid it too. Neither does one that a `//nolint` comment hides.
- **The result hides only some of the findings an exclusion matches:** it stays, and the report lists the exclusion under those that need a decision, with the number of findings left, their rules, the first place and the reason. They count for the exit code. Suppose `std-error-handling` matches 50 unchecked `Close` calls and one `os.Stdout.Write`, and golangci-lint also reports `Write` on another file: the option gets the `Close` functions, and one finding is left. Dropping the whole conversion would bring back all 51 and tell the user nothing more.
- **A finding goes away though nothing converted covers it:** when test files are ignored, golyze loads them again, since a finding in another file can depend on them. What is still missing is listed in the report.
- **An exclusion matches no finding:** it is converted where the target is clear, and reported as not verified, since it may be for another OS or other build tags.
- **The code cannot be linted:** the file is written without the check, the report says so, and the command exits with 2. When only some of it cannot be analyzed, the report names that code.

`--dry-run` writes nothing, lists the remaining findings as well, and exits as `golyze run` would without the [baseline](#baseline) that migrating records them in. It is how to try golyze in a repository that uses golangci-lint, which no longer sees the suppressions once they are rewritten.

`golyze run` does not read `.golangci.yml`. Only `golyze migrate golangci-lint` does.

godoclint has a configuration file of its own, `.godoclint.yaml` or `.godoc-lint.yaml`, which golangci-lint reads. golyze is to stop reading it ([#345](https://github.com/golyze/golyze/issues/345)), so that `golyze.yaml` alone decides which rules run.

- The file replaces the rules that `golyze.yaml` chose, and `golyze/weakened-config` does not see it. With only `default: none` in it, all findings of godoclint were gone, and the exit code was 0. With other rules in it, their findings carried the name of the rule that `golyze.yaml` turned on.
- `golyze run` does not mention the file. `golyze migrate golangci-lint` names it under "Not carried over", since rules that only this file turns on are not checked until they are in `golyze.yaml`.
- Rejected: reading it and closing these gaps. The file can be in every directory under six names, and `golyze/weakened-config` would have to record them all. GitHub code search found it in 10 public repositories besides godoclint's own.
- Rejected: converting it in the migration, for the same small number of users.

golyze does not support excluding diagnostics by message text. golyze rewrites messages when it ports rules (adding `hint`, for example), so a regular expression written against golangci-lint's messages would silently stop matching. Some rules have an option that lists the code to leave out instead, by symbol, function, variable or conversion.

The migration turns a `text` into such an option when the expression, tried on the messages the rule can give, selects them by those names. It reports where the two differ: an expression that is open at the end of a name matches longer names too, and the entry for a deprecated package also covers the deprecated symbols in it. An expression that gives only part of a name, such as `SA1019: .*NewClient`, becomes the matching names among the findings in the code. One that selects by the reason in the message is not converted.

errcheck's messages show a call as the source writes it, `resp.Body.Close`, and its option takes functions, `(io.Closer).Close`. An expression that matches whatever stands before the name, such as `.*Close`, therefore becomes the functions of the standard library with that name, from a list golyze embeds, and those that the code calls. One about a certain variable is not converted. An argument of revive's `exported` turns off several messages at once, so it is set only when the expressions together match them all.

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
- golangci-lint considers its `//nolint` code frozen and plans to deprecate the directive (#6261, #6962). golyze does not honor `//nolint`, `//lint:ignore`, or `#nosec` (see [Comments of other tools](#comments-of-other-tools)), and `golyze migrate golangci-lint` rewrites them (see [Migrating suppression comments](#migrating-suppression-comments)).

#### Syntax

- `//golyze:ignore <rule-id>[,<rule-id>...] <reason>` and `//golyze:ignore-file <rule-id>[,<rule-id>...] <reason>`. The shared prefix lets one search (`golyze:ignore`) find every suppression. staticcheck's `lint:ignore` and `lint:file-ignore` need two.
- Rule IDs are required, separated by commas without spaces. There is no form that suppresses every rule, no wildcard, and no linter-wide form such as `staticcheck`. golangci-lint accepts a bare `//nolint`, `//nolint:all`, and linter names, each of which can cover many checks.
- The reason is the text after the first space following the rule IDs, and is optional. There is no separator such as `//` or `--`: the rule IDs are always present, so the boundary is clear. Go tools disagree on the separator anyway (`//nolint:x // reason`, `//lint:ignore X reason`, `#nosec G101 -- reason`).
- A mistake in a comment is a diagnostic of `golyze/invalid-suppression`, and the comment suppresses nothing:
  - a space after `//`, no rule ID, an empty one (`a/b,,c/d`), or another word that starts with `//golyze:ignore`, such as `//golyze:ignore-next-line`. golangci-lint's documentation calls `// nolint` invalid, but its code still honors it (checked with golangci-lint 2.16).
  - an unknown rule ID, with the nearest valid ID as a suggestion, as in the configuration. The exception for Go rules that are not built applies too (see [Errors and upgrades](#errors-and-upgrades)).
  - the ID of something that cannot be suppressed (see [Checks on suppressions](#checks-on-suppressions))
  - a comment on its own line with no code directly below it, `//golyze:ignore` above the `package` clause, and `//golyze:ignore-file` after it
- `golyze/invalid-suppression` is always an `error`, and naming it in `golyze.yaml` is a configuration error. It is a diagnostic (exit code 1), since exit code 2 would hide the other findings behind a mistake in one comment.
- A space inside the list of rule IDs is no mistake: it makes the rest read as the reason. The rule after the space stays reported, so the slip shows.

#### Scope

Scope is counted in lines of the file as written, whatever `//line` directives say.

- A comment at the end of a line covers that line.
- A comment on its own line covers the code that starts on the next line, with all of its lines: the outermost declaration, spec, struct field, interface method, parameter, statement, `case` clause, element of a literal or argument list, or other expression that starts there.
  - The lines between the one with a block's opening brace and the one with its closing brace are left out, for function bodies, function literals, and the blocks of statements. For a `case` clause, these are the lines after the one with its colon. A comment above a function therefore covers its signature, and one above `defer func() { os.Remove(p) }()` covers the whole line.
  - Other comment lines may stand between the comment and the code, and are covered too. A blank line may not.
  - In a doc comment, it covers all lines of the doc comment, where `revive/exported` and `godot` report. gofmt moves the directive to the end of the doc comment.
  - golangci-lint's `//nolint` on its own line covers the whole next node, so one comment above a function silences its whole body (checked with golangci-lint 2.16).
  - Covering only the next line, as staticcheck does, leaves diagnostics on later lines of a multi-line expression impossible to suppress. Ruff covers the logical line, and RuboCop's `disable-next` covers the next statement.
- `//golyze:ignore-file` covers the file. It must come before the `package` clause, blank lines in between or not, and is an error elsewhere. staticcheck accepts `//lint:file-ignore` anywhere in the file, where it is easy to miss. Before `package` it joins the package doc comment as a directive, so it does not show in documentation.
- There are no range comments (start and end). A range works as a small file-level exclusion, and Ruff warns about ranges left open (RUF104).
- `//golyze:ignore-file` is for the circumstances of one file. `overrides` is for a pattern across files.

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
- These two rules are off by default, also in `golyze:recommended` ([#77](https://github.com/golyze/golyze/issues/77)). golangci-lint's defaults check neither, so they would fail a repository right after it migrates, and a comment may be needed only under other build tags. A team that wants reasons turns the rule on later, and `golyze run --new` then fails only new comments.
- Syntax errors and type errors cannot be suppressed, and neither can golyze's own rules about suppressions, except `golyze/foreign-suppression`. The errors are reported as `golyze/syntax` and `golyze/typecheck`, which `golyze.yaml` cannot name; `golyze explain` describes them.
- golyze keeps one diagnostic per line. Those of its own rules about suppressions are left out of the limit: all of them are shown, next to the one about the code. So are those at `shadow`: they take no line from another diagnostic, and `json` has all of them. Among the others the highest level wins, so that a rule at `warning` cannot hide an `error`. At the same level the order of the linters decides, as in golangci-lint.
  - Of the diagnostics of one rule, the leftmost one stays, and at one column the first by its text. golangci-lint keeps the one that the linter reported first. Several linters range over a map, so that one differs between runs.
  - Sorting the reports in each such linter was rejected: the next linter that does the same would bring the problem back.
- Adding a rule at `shadow` changes neither the exit code nor the `text` output ([#160](https://github.com/golyze/golyze/issues/160)). Its suppressions are therefore not judged as unused, and the message of `golyze/foreign-suppression` does not name it.
- Like other diagnostics, these are not reported in generated files and files under `ignores`. In a package with syntax errors they wait until those are fixed, since the scopes depend on the syntax tree. Only `golyze/new-suppression`, which needs no scopes, goes on in the files without one.
- A rule renamed by a golyze upgrade makes the comments that name it errors. `golyze migrate` rewrites the comments along with `golyze.yaml`.
- Suppressions have no expiry date.
  - No linter surveyed (ESLint, Biome, Ruff, RuboCop, staticcheck, golangci-lint) expires suppression comments, and golangci-lint declined to add it (#6962).
  - A date that passes fails an unrelated change. eslint-plugin-unicorn's expiring TODO comments do not fail on pull requests by default for that reason. An agent facing an expired date would also just move the date.
  - `golyze/unused-suppression` catches suppressions whose cause is gone. A team that wants a deadline requires an issue reference with `pattern` and keeps the deadline in the issue.

#### Comments of other tools

- Only `//golyze:ignore` and `//golyze:ignore-file` suppress diagnostics. Two kinds of comment would leave agents and reviewers to know both, and the old one names linters, which hides more than was meant. The comments that golangci-lint and its linters honor hide nothing, whatever the rules in `golyze.yaml` say. For a linter that reads them in the syntax trees, golyze takes them out of the copy that the linter gets (`internal/linters`).
- `golyze/foreign-suppression` reports each of them, and every other `//lint:ignore` and `//lint:file-ignore`, whether or not it stands at a diagnostic. An agent that writes `//nolint` out of habit is told in the same run what to write. The list is that of [Migrating suppression comments](#migrating-suppression-comments).
  - The message names the comment to write in that place, with the rules at `warning` or `error` that report where it covers and that the old one names. They are taken from the whole run, before golyze keeps one diagnostic per line, so one message is enough for them. Diagnostics that only the old comment reached, such as those in the body of a function, are not in it: a `//golyze:ignore` belongs at their own lines. A comment that would go above the `package` clause is a `//golyze:ignore-file`.
  - It is `error` in `golyze:recommended`, since a comment without effect misleads whoever reads it.
  - The option `allow` lists the comments to leave out, by their first word. It is for repositories that run another tool on the same code, such as gosec for `#nosec`. It does not bring their effect back.
  - `//golyze:ignore golyze/foreign-suppression` works, for a single comment that another tool needs.
- There is no option to honor the comments. To compare golyze with golangci-lint, which honors them, the benchmark runs a golyze that is built with the tag `golyze_honor_foreign` ([bench/README.md](../bench/README.md#comments-of-other-tools)). A flag or an environment variable would let whoever runs golyze turn them on again. That build says what it is in every run. `migrate` honors them in the runs that show what they hide.
- `nolintlint/directive` was a rule about `//nolint` and is gone. The ID is unknown, and the error names `golyze/unused-suppression` and `golyze/suppression-reason`.

#### New suppressions and weakened configuration

- The [baseline](#baseline) records, per declaration and rule, the number of suppressions next to the number of existing violations. It also records a summary of the configuration in effect for each `golyze.yaml`: each rule's final level, `ignores`, and `overrides`.
  - ESLint's and Oxlint's bulk suppressions do not record inline `eslint-disable` comments.
- `golyze/new-suppression` reports suppressions beyond the allowance. `golyze/weakened-config` reports configuration weaker than the recorded summary (the changes listed under [Tooling](#tooling)). The comparison uses final levels, so replacing a preset with an equivalent one is not reported.
- A person approves with `golyze approve` ([#88](https://github.com/golyze/golyze/issues/88) for suppressions, [#89](https://github.com/golyze/golyze/issues/89) for the configuration), which adds one approval file to the pull request. CODEOWNERS can require review of `.golyze/` and of `golyze.yaml`. The skill tells agents to ask the user before running it.
  - Comparing with the merge base in git, as `--new` does for what to show, gives no way to approve: the diagnostic repeats on every run until the change merges. It also stops reporting on branches that agents push to directly (see [Why this layout](#why-this-layout)).
  - Moving a suppression to another package still looks new until `golyze baseline move` moves its allowance.
- One suppression is one rule ID of a comment without a mistake, whether it hides a finding or not. Counting only those that hide one would need the rule to run, and the number would differ between builds and between levels.
  - A `//golyze:ignore-file` counts as `package@<file>`. The comment at an import counts as `@<file>`, as a violation there does. With one name for both, a comment at an import that was approved could become one for the whole file, and `golyze baseline move` refuses that step as well.
  - What is approved is a number. A suppression that takes the place of an approved one in its declaration passes, as a violation does, also when it hides more.
  - golyze counts them whatever the level of the rule, so `golyze baseline compact` lowers them where it is off, and an approval works for a CI configuration that has it on. `golyze run`, `golyze baseline record` and `--new` look only where it is on.
  - `--new` reports an entry that has more unapproved suppressions than before, when the change added a comment to it or when there are more of the rule in the module. A renamed function with an old unapproved comment is therefore not new, and a comment that moved out of an approved entry is. A comment that golyze reads for the first time after the change counts as one more, also an old one: in a package that had no file in the build, or in a file outside the build that did not parse. It, or the old comment of a function that the same change renames, can then be reported as new.
  - Declarations of the same name in files of several builds share an entry, as `Open` in `open_linux.go` and `open_windows.go`. golyze reads the comments of the files that the build leaves out for these entries, and counts them. Otherwise a comment approved for one build would make room for a second one in the file of another, which no build would report. A comment that shares no entry with one of the build waits for a run of its own build.
  - Not reported: comments in generated files and in files under `ignores`, where golyze reports nothing but that a package does not compile or was not analyzed. A `Code generated` header, or a `//line` directive that names such a file, hides everything in its reach, not only this.
- **A record covers every directory at and below the one that holds its `.golyze/`, whatever `go.mod` or `golyze.yaml` files lie below.** Only the record of a module further down narrows it, never a configuration file. A record here is one with the summary of a configuration.
  - So adding, moving or removing a `go.mod` or a `golyze.yaml` takes no file out of the comparison, and turns none of the three rules off or down, without a finding. A changed `golyze.yaml`, or a file that it extends, gives `golyze/weakened-config`.
  - An `ignore` directive in `go.mod` takes a directory out of `./...`, with the `golyze.yaml` there. The record therefore has the directives of the module's `go.mod` as if they were the `ignores` of a configuration, and one more gives `golyze/weakened-config`.
  - A module without a record in a directory that one covers gets `golyze/missing-baseline`, whatever its own `golyze.yaml` says and also without one. So does a module that has the record of another in one of its directories: its `go.mod` was removed or moved, and nothing reads that record any more. The finding has at least the level of the rule in that record.
  - A record in a directory that has no `go.mod` any more adds to the ones above it and does not take their place.
  - Each module is checked by a run in it. `golyze run` in the module above neither lints the files that a new `go.mod` took out of it nor reports that `go.mod`, so CI has to run golyze in each module. `--new` reports it there too.
  - What the rule does not cover:
    - A `.golyze/` that is itself edited or removed. The diff and CODEOWNERS show both, and `--new` reports one that is removed.
    - A rule that a person approved at a lower level.
    - What lies above the record. In a workspace, go can take the `ignore` directives of a `go.mod` further up for the directories of the module.
    - Files that move to where `./...` never looks, such as `testdata` or a directory that starts with `_`. A `golyze.yaml` that moves with them is reported as gone.
    - For `--new`, a new `go.mod` or `golyze.yaml` that git ignores, and a `go.mod` that is a symbolic link of which only the target changes. A plain run in a new module reports it.
- What counts as weaker, for each `golyze.yaml` that applies to a file of the run:
  - The summary has overrides and `ignores` as lists of globs, in their order. A rule is weaker when some file could get a lower level than before, taking two globs for the same only when they are written alike. So no weaker configuration passes, and rewriting a glob can be reported although no file changes. Matching the files that exist now was rejected: the next file would get the lower level without a word.
  - An approval names the rule and the globs of the override (`golyze.yaml:errcheck/unchecked-error in **/*_test.go`) and holds the level, so it covers neither a lower level nor other files.
  - The findings have the level of the rule in the record when that is higher than the one in `golyze.yaml`. Lowering `golyze/weakened-config` to `warning` would otherwise pass everything else in the same change.
  - A `golyze.yaml` that is new next to recorded ones is reported whatever it holds, since its files leave the configuration above it. Its approval has its whole summary, so that weakening it later is reported. One that is gone is reported by every run in the module.
  - A configuration cannot take itself out of the comparison. One that ignores all files of its package, only tests, is still compared, and a `golyze.yaml` that is a link to nowhere is an error instead of none.
  - With `--config`, only that file and `go.mod` are compared, that file by its own path.
  - Nothing hides these findings: they do not go through suppression comments, `ignores`, or the record of violations, and golyze keeps them beside other findings of their line.
  - Not compared: options, fixes and `builds`. What a rule of the repository detects, premises included, has [its own comparison](#changing-a-rule). A rule that the installed golyze does not have is skipped, except one of the repository.
  - `--new` reads the `golyze.yaml` files and `.golyze/` from before the change for these two rules, unlike for the others, and reports a finding that they do not give. In a module without a record, it still reports an added suppression: there is no pile of old ones that the single `golyze/missing-baseline` would stand for. It also reports a `go.mod` that the change adds in a directory that a record covers, a record whose `go.mod` the change removed, and a record that the change removed when what covers its files now has a lower level of `golyze/missing-baseline`.
- When a module has no configuration summary at all, weakened configuration cannot be judged, so `golyze/missing-baseline` is reported instead. A new `golyze.yaml` next to recorded ones is reported as weakened configuration. Deleting `.golyze/` therefore fails the run rather than switching the checks off. A package without a snapshot has no allowance, so every suppression in it is new. `golyze init` writes the baseline last. `golyze migrate golangci-lint` records only the violations.
  - `golyze init` records only where no record says anything about the module yet, and only in the module: with one in its `.golyze/`, one of a directory above it in the repository, one below it in a directory of the packages of the module or on the way to one, one above the repository with a configuration, or where it would have to record rules that are not the module's own or that have a record beside them already, it writes the other files and records nothing, since accepting what `golyze run` reports there is the user's decision.
- `golyze/new-suppression`, `golyze/weakened-config`, and `golyze/missing-baseline` are `error` in `golyze:recommended`, so a repository is protected without having to find these rules first.
  - Removing `.golyze/` and turning the rules off in one change leaves `golyze run` nothing to compare with. `--new` reports it, and so does the diff: CODEOWNERS on both covers that.
  - `golyze migrate golangci-lint` turns them off in the `golyze.yaml` it writes, and says how to turn them on: by setting them to `error`, since the presets of the linters do not have them. Moving over should not change how a team works with suppressions. The skill `golyze-migrate` has the agent ask the user whether to turn them on.
  - They do not run without a `golyze.yaml`, so golyze can be tried without a record.
  - A `golyze.yaml` written by hand gives one `golyze/missing-baseline` finding on the first run, which names the command that writes the record.
- The rules about suppressions (`golyze/suppression-reason`, `golyze/unused-suppression`, and the three above) cannot be suppressed inline. Turning one off in the configuration is itself a weakening change.
- Approving together with the change passes these checks, and the approval file stays in the diff. A team that wants more runs CI with `--config`.

#### Migrating suppression comments

`golyze migrate golangci-lint` rewrites existing comments to match the diagnostics they actually suppress. It lints with the converted configuration, once with the comments of other tools and once without their effect, and compares all diagnostics, before golyze keeps one per line. A comment suppresses what it covers for its reader: `//nolint` the next node, `//revive:disable` the lines up to `enable`, `//exhaustive:ignore` the statement or declaration it belongs to.

| Existing comment | Result |
|---|---|
| suppresses diagnostics within the scope `//golyze:ignore` has there | `//golyze:ignore` with the IDs of the rules that fired |
| suppresses diagnostics outside that scope, for example across a function body or at the callers of a function | a `//golyze:ignore` at each of those lines |
| covers the file: `//nolint` directly above `package`, `//lint:file-ignore`, `//revive:disable` above the first declaration without an `enable`, or ginkgolinter's comment at an `import` | `//golyze:ignore-file` with the IDs of the rules that fired |
| suppresses nothing, but covers code and names exact rules or linters with a single rule | the same forms with those rules |
| suppresses nothing otherwise | left as it is, and listed in the report |
| `#nosec G104 -- reason` | `//golyze:ignore gosec/G104 reason` |

- Few comments cover a body: 28 of 2,070 `//nolint` comments in 33 repositories.
- A comment that golyze's scope would let hide more than before becomes comments at the lines instead. `//revive:disable-next-line` above a function whose signature spans lines is one.
- A comment at a line goes to its end. When another comment is there, or the line ends inside a string, it goes on a line of its own above the innermost code that starts on a line and covers it.
- Reasons are kept, and a comment without one stays without one. That reports nothing, because `golyze/suppression-reason` is off by default. `migrate` turns it on where `nolintlint` required an explanation, and its diagnostics are then part of the result, as `nolintlint`'s were before.
- Two comments in one (`//nolint:gosec // #nosec G304`) become one, and `/* #nosec G304 */` in front of code moves to the end of the line. Of several names, those that suppress nothing and stand for no single rule are dropped and listed.
- `nolintlint` is no name to keep, since golyze's rules about comments cannot be suppressed inline. A comment that names nothing else is removed and listed, as is a `//revive:enable` that ends nothing any more.
- The comments of other tools are golangci-lint's `//nolint`, and those that a bundled linter reads by itself, such as `#nosec`, `//revive:disable`, `//exhaustruct:ignore`, `//exhaustive:ignore`, `//exhaustive:ignore-default-case-required`, `//exhaustive:defrequire=0`, and `ginkgo-linter:ignore-*` (`internal/suppress` holds the list). A run that honors them (`engine.Options.HonorForeign`) shows by comparison the diagnostics they suppress.
- Comments that tell a linter what the code does or what to check stay as they are and keep working: `//exhaustive:enforce`, `//exhaustruct:optional`, `//bodyclose:handled`, and contextcheck's `// @contextcheck(req_has_ctx)`. They correct what the linter knows, so there is no diagnostic to put a rule ID on.
- Comments that suppress nothing stay because they may be needed under other build tags or on another OS. So do comments in files that the build leaves out, in generated files, and in files under `ignores`.
- So do comments in packages where golyze skips analyzers, because the package or one that it imports does not compile: nothing shows there what they suppress. When a run fails in another way, all comments stay.
- A diagnostic that no comment can account for is not suppressed, even if only the run without the comments' effect has it. For `unused`, `iface`, `contextcheck`, `exhaustruct_v5` and godoclint's rules about package documentation, whose comments reach further than their place, a comment elsewhere can account for one, and the report lists it. So can one in the same file for revive, which also goes by where the code of a diagnostic ends.
- Some comments stay though they suppress something: `//exhaustruct:ignore,optional`, which also says something about the code, a comment over several lines, one with text that is neither a name nor a reason (`// F reads long files. //godoclint:disable max-len`), one in the C code above `import "C"`, and two `#nosec` that stand together, of which gosec reads only the first. The diagnostics they suppress get comments at their lines all the same, where one can stand, and the old comments have no effect any more.
- Comments without effect are not brought to life: `//lint:ignore SA4006`, which golangci-lint never read, a `//nolint` with a blank line below, and the second of two stacked `//nolint`.
- `golyze.yaml` gets `golyze/foreign-suppression`: as `error` when no comment of another tool is left, and as `warning` when some are, so that migrating does not fail CI for comments that stayed. The baseline that migrating writes has only those of this build. A Go file counts when this entry decides the rule there. Those that the build leaves out and those of modules that were not linted count too, and so do those below another `golyze.yaml` that extends this one without an entry of its own. Generated files, files under `ignores` and those of any other `golyze.yaml` do not. The report gives the number of comments and the first one.
- `//nolint:staticcheck` names a linter, not a rule, so the diagnostics that fire decide the rule IDs.
- `migrate` lints the rewritten files before it writes any, and reports every difference: diagnostics that came back, that are hidden now, and new ones, such as those of `lll` for a comment that got longer. For this, a run takes the contents of files from memory (`engine.Options.Overlay`). Linters that read a file from the disk by themselves get a copy with the same positions, and what a run finds in such files is not cached.
- Comments that are left or removed are listed in the migration report.
- Go files are rewritten in place, since git can restore them. All are written next to the originals first and then renamed, and an error puts back those that were replaced, so it leaves every file as it was. An interrupt during the writing does not stop it. The command names each file it changed. A file that changed during the run, up to its own rename, is an error. `.golangci.yml` stays untouched.
- Comments are rewritten, and the findings recorded, only when `golyze run` reads the written file as the `golyze.yaml` of the current directory. With `--output` naming any other file, `migrate` writes that file alone, and `-` prints the configuration. The number of diagnostics in the report then has those that the comments hid.
  - Rejected: migrating the comments and the baseline for every name ([#310](https://github.com/golyze/golyze/issues/310)). The record was made with a configuration that `golyze run` did not read, and it hid findings of the current `golyze.yaml`.
  - A `golyze.yaml` in a directory below counts as another file. `golyze run` reads it for the packages there only, and the conversion lints every package with it.

### Baseline

The baseline records existing violations so that only new ones fail. It also holds the suppression counts and the configuration summaries that `golyze/new-suppression` and `golyze/weakened-config` compare against. It is the next step after [`--new`](#changed-files), which needs no record but shows the old violations to nobody and fails no run that omits the flag. The decisions below cover the prototype. [Possible extensions](#possible-extensions) lists what would remove more manual steps.

Violations are built: `golyze baseline record`, `move` and `compact`, the comparison in `golyze run`, and recording in `golyze migrate golangci-lint` ([#85](https://github.com/golyze/golyze/issues/85)). So are suppressions: `golyze/new-suppression` and `golyze approve` ([#88](https://github.com/golyze/golyze/issues/88)), and weaker configuration: `golyze/weakened-config` and `golyze/missing-baseline` and [changes to a rule](#changing-a-rule) ([#89](https://github.com/golyze/golyze/issues/89)).

Everything follows from one rule: a pull request never edits the record, the files under `.golyze/baseline/` and `.golyze/config/`. It only adds approval files and [judgments](#measuring-a-rule), and one command rewrites the record. Rules in `.golyze/rules/` are edited like code (see [Changing a rule](#changing-a-rule)).

#### What is committed

```text
.golyze/                                      at the module root
  baseline/<package directory>/snapshot.yaml  counts per entry; written only by golyze baseline compact
  config/summary.yaml                         summary of the configuration in effect for each golyze.yaml, and what
                                              the rules in .golyze/rules detect
  approvals/<random id>.yaml                  one file per approval
  feedback/<random id>.yaml                   one file per judgment of a finding; not part of the baseline
```

- An entry is a package directory, whether the code is in the external test package (`foo_test`), a declared name, and a rule ID. It holds the number of violations and the number of suppressions.
  - Declared names are written as in the source: `Open`, `(*Client).Close`, or the name of a package-level type, variable, or constant. `init` functions and `_` declarations can repeat within a package, so they are keyed by file.
  - Moving a declaration to another file in the same package, splitting a file, and renaming a file leave its entries valid, except those that name the file. Renaming a declaration or moving it to another package does not (see `golyze baseline move` below).
  - Line numbers are not recorded, so edits elsewhere in the file do not invalidate entries. Message text is not used either: golyze rewrites messages when it ports rules.
- The directory is called `approvals` also for what `golyze baseline record` writes without a reason. A person approves that by merging the pull request, and `golyze approve` and the messages use the same word. Of 30 answers about such a file under five names of the directory, none said that a person had accepted the violations.
- An approval file states what it allows (an entry and a delta, or a configuration change), where the code is, for the reviewer, and the reason. Its name is random, so two identical approvals stay two files.
- The summaries of a module are in one file, since a `golyze.yaml` above the module, or one given with `--config`, has no directory below `.golyze/config/`. Only one job writes it.
- The allowance of an entry is its count in the snapshot plus the approval files not yet folded into it.
- A package without a snapshot has no allowance: every violation and suppression in it is new. That is the normal state for a clean package.

#### File formats

Snapshots and approval files are YAML with the same sections. A section maps entries to numbers, one per line and sorted, so that a compaction is easy to review.

```yaml
# .golyze/approvals/7f3a9c2e51d0.yaml
violations:
  "internal/db:(*Client).Close:errcheck/unchecked-error": 2
  "internal/db:init@client.go:errcheck/unchecked-error": 1
  "internal/db [test]:TestOpen:staticcheck/SA4006": 1
```

- **An entry** is written `<package directory>:<declaration>:<rule>`, the same in files, commands and output. Import paths and rule IDs have no colon.
  - The directory is the one from the module root, and `.` for the root package. ` [test]` after it marks the external test package. Go's own `internal/db_test` could also be a directory.
  - `@<file>` after `init` and `_` names the file. A finding outside a declaration, such as one about an import, has only `@<file>`, and one in `go.mod` has `@go.mod`. `package@<file>` is a comment for the whole file, and stands only under `suppressions`.
  - Receivers are written without type parameters: `(*List).Push`. A declaration of several names goes by the first, and so does what a group (`const (...)`) has outside its parts.
- **Numbers** are totals in a snapshot, and changes in an approval file. One above 1,000,000 or below -1,000,000 is an error, so that no sum overflows and allows anything, and so is such a sum of all files. `golyze baseline move` takes from one entry what it adds to another.
- **A snapshot** is `snapshot.yaml` rather than `snapshot`, which a package in a directory `snapshot` would need for its own.
- **An unknown key is an error** (exit code 2), like any file that cannot be read. An approval that an older golyze passed over would look as if nobody had approved.
- **Other commands add sections and keys**, and the files that exist stay valid:

  ```yaml
  # .golyze/approvals/93733556431d.yaml
  suppressions:
    "internal/db:(*Client).Close:errcheck/unchecked-error": 1
  at: "internal/db/client.go:42"
  reason: "best-effort cleanup"
  ```

  ```yaml
  # .golyze/approvals/1c5be20a7f94.yaml
  config:
    "golyze.yaml:errcheck/unchecked-error": "warning"
  at: "golyze.yaml:5"
  reason: "too many findings in generated clients"
  ```

  ```yaml
  # .golyze/approvals/5d07c4b19e2a.yaml
  rules:
    "local/no-time-now": "9f2c41d85b7e0a36"
  at: ".golyze/rules/no-time-now.yaml"
  reason: "the clock package may call it"
  ```

  ```yaml
  # .golyze/approvals/2b8e04d6c1f3.yaml
  renames:
    "golyze.yaml:local/no-time-now": "local/use-clock"
    "local/no-time-now": "local/use-clock"
  ```

  - `renames` gives rules another ID, in every section of the whole record, whatever file has the entry. A branch that recorded something under the old ID therefore still merges. Only approval files have it, and compaction writes the entries with the new ID.
    - A key has the configuration too, since those of one module can have different rules with the old ID. One with another rule keeps the ID: `"sub/golyze.yaml:local/no-time-now": "local/no-time-now"`. The key without a configuration is for the other entries, never for the hash of a rule. It is left out when there is another rule, unless a configuration that is not the nearest `golyze.yaml` applies, as with `--config`.
    - A configuration without a key is newer than the rename, or comes from another branch. When the record has the old ID for it or for the packages below it, golyze exits with 2 and names the two keys to choose from. A person has to choose: the key says which rule was allowed what. Rejected: deciding it from the configuration as it is now. A later change of the file would then change what the entries are for, and what was allowed for one rule could become room for another. `golyze run --new` asks nothing about the state before the change, where nobody can add the key. It then cannot tell what the baseline had for a rule, so a suppression or a level without an approval, and what the change records, count as new.
    - Deleting a configuration does not change what its entries are for either. Where its key gives the new ID and the next one above says something else, golyze exits with 2 until the file is back or the key is corrected. Where its key keeps the old ID, the entries keep it too, and `golyze run` reports the violations of the renamed rule there.
    - Three cases are left. An entry has no trace of the `--config` that it was recorded with, so it counts for the nearest `golyze.yaml`. Where a configuration without a key is deleted, and only entries have the old ID, they count for the one above, as without a rename. And where the rename has a key for a configuration, but another branch gives it another rule with the old ID, `golyze run` reports what that branch recorded, and the key has to be corrected. Were that rule replaced by one with the new ID first, the second would get the room of the first.
    - Until the compaction the old ID stands for the new one, so golyze refuses to record anything new for it, also from another module that shares the rules. One ID with two new names, or a rename and its reverse, is an error (exit code 2).
    - Rejected: numbers that go from one ID to the other, as `golyze baseline move` writes them. They miss what another branch records, and a second summary beside the first would accept any level of the new ID.
  - `suppressions` counts like `violations`, and a snapshot holds both. `golyze approve` writes one with `at` and `reason`. It was the first section added, so a golyze from before it exits with 2 on a baseline that has one.
  - `summaries` has whole configurations, by the path of the `golyze.yaml` from the module root. `golyze baseline compact` writes them into `config/summary.yaml`, and `golyze baseline record` and the approval of a new `golyze.yaml` into an approval file. When there are several of one file, each rule has to be as strict as in one of them. `presets` in a summary lists, by preset, the rules that the configuration has only from one (see [Upgrades and rule changes](#upgrades-and-rule-changes)).
  - `config` and `rules` give what was accepted: a level, `ignored` for a glob of `ignores`, or `removed` for a `golyze.yaml` that is gone, and the hash of what a rule detects (`detects` in a [judgment](#measuring-a-rule)). That is the first 16 hex digits of the SHA-256 of the parts that count under [Changing a rule](#changing-a-rule). With 8, a rule that has a wanted hash is found within minutes. Each approval stands by itself, so two that accept different values for one key do not depend on an order.
  - `at` and `reason` are for the reviewer. Judgments use the same names, next to `entry`, `code` and `useful`.
- **Names of approval files** are 12 random hex digits. A file with `renames` is named by its content instead, so that two branches with the same one add one file. golyze never overwrites a file, but it cannot see the names on other branches. Of 10,000 files, two have the same name with a probability of 1 in 5 million, and git then reports a conflict.

#### Commands

| Command | Who runs it | What it writes | Effect on the allowance |
|---|---|---|---|
| `golyze run [--fix]` | anyone | code only, with `--fix` | none |
| `golyze approve '<entry>' --reason "..."` | a person, or an agent after the user agrees | one approval file | one more suppression for that entry, or one weaker configuration or changed rule accepted |
| `golyze baseline record [--rules <ids> \| <paths>]` | a person | one approval file with the violations above the allowance. With `--rules golyze/new-suppression` or `--rules golyze/weakened-config`, the existing suppressions, or the first configuration summary and what the rules detect | grows to the actual counts |
| `golyze baseline move '<old entry>' '<new entry>'` | anyone | one approval file that moves allowance from a declaration that no longer exists, of one rule, or of every rule when the entries have none | total unchanged |
| `golyze rule rename <old> <new>` | anyone | one approval file with the new ID for each baseline that has the rule, besides the configurations, comments and rule file | total unchanged |
| `golyze migrate` | anyone | one approval file with the new IDs for each baseline that has a built-in rule under an old one, besides the configurations and comments | total unchanged |
| `golyze baseline compact` | a scheduled job, or a person in a repository without one | snapshots and summaries, but never the first summary; deletes the approval files it folds in | never grows |

- A single violation cannot be approved. A violation above the allowance is fixed, or suppressed inline and the suppression approved, so every approval points at a line of source with a reason.
- `golyze baseline record` is for changes that add violations without anyone writing new code: adopting a rule, a golyze upgrade that adds rules or makes one find more, a path removed from `ignores`, a dependency upgrade that deprecates an API. Diagnostics never suggest it. Run after an agent added a violation, it would record that violation too.
- `golyze baseline move` applies only while the old declaration no longer exists in the code, so it cannot grow the total. A diagnostic on an entry above its allowance names the command when a recorded declaration in the same package has disappeared.
  - It looks for both declarations in every Go file of the package, also in those that the build leaves out, and does not lint.
  - Each entry that is gone is suggested once, for the entry of its rule whose number and name are the most alike. The suggestion can be wrong, but following it adds nothing to the total.
  - The suggestions for several rules of one declaration are one command without the rules only when they take every entry that the baseline has for it to the same new declaration. Otherwise each rule keeps its own command. A move of the declaration takes every rule of it, and golyze has no evidence of where a rule that it did not report went: after a split, its violations can be in another package, and the old declaration cannot be moved on from the wrong one while that exists. So a fixed or left out rule costs a command for each of the others.
- `golyze migrate golangci-lint` lists the findings that remain, and then records them as `golyze baseline record` does, unless `golyze run` [does not read the file that it wrote](#migrating-suppression-comments). It lints the files that it wrote, so the number is that of the next `golyze run` also where nested configurations apply. `--dry-run` lists them, says that migrating records them, and exits as `golyze run` would without the baseline.
- `golyze run --new` compares with the code before the change, so it reports what the change added even when the baseline has room. For an entry, the change may add as many violations as the allowance grew beyond the allowance before, the violations before, and the old violations that are in it now. For a rule, it may add no more than the allowance grew in total. So renames with `golyze baseline move` make no room, however many follow each other.
  - Some messages name the function, such as those of `gocyclo/high-complexity`, so golyze cannot follow their violations through a rename. A violation that is gone from an entry whose number the change lowered therefore makes up for one that is new. One fixed and one added in a function that the same change renames then pass together.
  - When the same change also lowers numbers of earlier fixes with `golyze baseline compact`, golyze cannot tell a violation that was recorded from one in the room that was there, and reports it.
- What golyze prints or writes for a baseline cannot be steered by its files, which come with any pull request. A symbolic link in it is an error, since golyze would write or remove files outside the repository through it. So is an entry with control characters. A `move` command is named only for entries without spaces and shell syntax.
- Diagnostics name the next command with its arguments quoted. Method names contain parentheses, which the shell would otherwise parse.

  ```text
  internal/db/client.go:42:18: error: this suppression is not approved (golyze/new-suppression)
    next: fix the code; if it cannot be fixed, ask the user, and after they agree run:
          golyze approve 'internal/db:(*Client).Close:errcheck/unchecked-error' --reason 'best-effort cleanup'
  ```

- When an entry is above its allowance, all of its diagnostics are shown, as in ESLint and SwiftLint. Showing only the new ones needs a way to tell old from new within an entry (see [Possible extensions](#possible-extensions)).
- `error` and `warning` findings count, and the entry does not say which level they had. `shadow` findings, syntax errors and type errors are never recorded or hidden.
- golyze counts and hides before it keeps one finding per line. Otherwise fixing the finding that is shown would bring up another one on its line that was never recorded.
- With a file as the target, the numbers of its whole package count, and only the findings in the file are reported.

#### Compaction

- `golyze baseline compact` lints the whole module. It does five things:
  - For each entry, it sets the count to the smaller of the allowance and the actual count.
  - It folds the approval files into the snapshots.
  - It deletes the approval files it folded in.
  - It tightens each configuration summary to the configuration in effect. A rule that is weaker there without an approval stays as recorded, and a `golyze.yaml` without a summary gets none.
  - It does the same with what the rules of the repository detect: a new rule is recorded, in the `.golyze/` beside it. A change without an approval leaves everything that was accepted, which is a list of hashes when several were. The hash of a rule that is gone stays too. Otherwise the rule would be new when it comes back, and a changed one could be recorded without an approval.
- It never raises a count, and records no violation, suppression or weaker configuration that was not recorded, so an agent can run it safely.
- It shrinks only what the run could see. Entries stay as they are for a rule that is `off` in the configuration used or whose premise does not hold, a package that does not type-check or imports one that does not, and a declaration in a file that the build, `ignores` or its `Code generated` header leaves out. golyze parses every Go file of the package for this: a declaration that is in none of them is gone.
  - A violation at `shadow` still counts as there, so lowering a rule for a while does not lose its entries.
  - A violation that only another build finds, in a file that both builds have, is lowered away. golyze cannot know that build.
  - Whether a suppression is unused shows only while the rule it names is at `warning` or `error`, so `golyze/unused-suppression` keeps those of a rule that is `off` or `shadow`.
- Two branches that each move the same entry merge, and together allow more than was recorded. `golyze baseline compact` then writes nothing and names the entry, when the snapshots would allow more of the rule than the total. Two that made the same rename leave a number that is too high, which it lowers.
- When an analyzer fails, or a file of the baseline changed during the run, it writes nothing. It removes the approval files before it puts the new snapshots in place, so that no moment has an approval counted twice.
- A team runs it from one scheduled job on the default branch, which opens a pull request. The owner of `.golyze/` reviews it: it only shrinks counts and removes folded files. Two compactions at once conflict with each other, so they run from that one job. [Configuration](configuration.md#keep-the-baseline-small) has one for GitHub Actions. In a repository without a job, the person or the agent runs it.
- After it, each package with entries has a file. In cli/cli, with 214 of them, a run without a change took 13 ms longer (48 instead of 35 ms), and one after an edit no longer than before.
- An entry whose violations were fixed is not a failure: it waits for the next compaction. Until then, one more violation of the same rule in the same declaration passes, except with `--new`.

#### Upgrades and rule changes

- The pull request that upgrades golyze, or that raises a rule, records the violations it adds with `golyze baseline record --rules <ids>`. The reviewer sees one approval file.
- In a merge queue, a pull request ahead of it that adds a violation of the new rule makes it fail, and it is retried. Only the upgrade waits; unrelated pull requests are not blocked.
- A preset, those of the linters included, changes only in a release that raises the minor version (from 0.1.0 on), and the release notes list the rules that came and went. The violations of a new rule go into the baseline with one command, and `--new` reports none of them.
  - Versioned presets (`golyze:recommended@1`) were rejected: golyze would keep every old list, and many repositories would stay on one. So was adding a rule as `shadow` first, since somebody has to decide for each rule when it becomes an `error`, and tell users again.
- A rule that an upgrade takes out of a preset is no weakened configuration: nobody edited `golyze.yaml`, and the upgrade is reviewed on its own. Before `golyze/weakened-config` compares, the rules that the summary has only from presets get the level that those give them now.
  - This is only for a rule of which the configuration still extends every preset that had it. A rule turned off in the file, a preset taken out of `extends`, and a removed entry of the file's own are reported as before, also in the change that upgrades golyze.
  - A summary from before golyze recorded `presets` reports such a rule once more.

#### Why this layout

- A record that pull requests edit breaks at the rate a monorepo merges.
  - Every fix of an existing violation would edit the record. Two pull requests that edit nearby entries conflict, which forces a rebase and a CI rerun.
  - Edits can also merge cleanly and wrongly. Suppose two pull requests each approve one suppression in the same entry. Both change its count from 5 to 6, git merges the identical change, and the record says 6 while the code has 7 (checked with local git merges). main then fails `golyze/new-suppression`, and a merge queue ejects the later pull request.
  - CODEOWNERS works on paths. Guarding such a record would request review on every pull request that only fixes violations, and reviewers would stop reading.
- Adding uniquely named files never conflicts, including against a compaction that rewrites snapshots and deletes folded files (checked with local git merges). One thing is needed for that: `.golyze/approvals/` must keep a file. When a compaction folds in every approval and a large one resembles the new snapshot, git takes the directory for renamed, and reports a conflict for each approval that a branch adds to it. So `golyze baseline compact` puts a `README.md` there. changesets uses the same pattern for release notes.
- Records next to the code, in each package directory, would let the code's owner approve. They were not chosen: a compaction that edits or creates a package's record conflicts with a pull request that deletes or renames that package (checked with local git merges). With one directory at the module root, pull requests that move code never touch the records.
- `merge=union` and custom merge drivers would resolve conflicts in a shared file. GitHub does not document support for them in pull request merges, and users report that it ignores them (community discussion #9288). golyze does not rely on them.
- Comparing with the merge base in git, without a committed record, is what `--new` does. It is enough to show what a change added, and is rejected as the record that decides what fails for a third reason as well. On a branch that agents commit and push to directly, the merge base moves with each push, so a committed suppression that was never approved stops being new. A committed record keeps reporting it until someone approves it.
- Other tools:
  - ESLint and Oxlint record counts per file and rule.
  - detekt and Rush Stack's bulk suppressions key by the enclosing declaration, which survives line moves.
  - ESLint, Oxlint, and PHPStan write their records only from an explicit command.
  - golyze combines the declaration key with a single explicit writer.

#### What approval guarantees

- An agent can write an approval file as easily as any other file, or run `golyze approve` itself.
- golyze guarantees that the allowance grows only through new files under `.golyze/approvals/`, one decision with its reason per file. Growth therefore shows in the diff, and CODEOWNERS on `.golyze/` requests review only for those pull requests, for compaction, and for changes to the rules in `.golyze/rules/`. That holds once `.golyze/feedback/` is left out of the entry; otherwise it requests review for each judgment too.
- Enforcement comes from the hosting platform: a required code-owner review, which the author of a pull request cannot give.
- Without CODEOWNERS and branch protection, approval is a person reading the diff. The skill and the documentation say so, and do not call it enforcement.

#### Possible extensions

Each removes a manual step at the cost of more machinery. The layout above leaves room for all of them.

- Carrying allowance over automatically when a declaration is renamed or moved to another package, by matching statements with identical text, instead of `golyze baseline move`.
- Judging rules that are not recorded yet against the merge base in CI, so an upgrade needs no recording step and never waits in the queue.
- Records in each package directory, so the code's owner approves.
- A required CI check that proves a compaction only shrinks, so compaction merges without a review.
- Showing only the new diagnostics of an entry above its allowance, using fingerprints of statements.

### Command line

golyze is a set of subcommands, and `golyze run` lints. golyze is positioned as a replacement for golangci-lint, so its commands map onto golangci-lint v2's: `run`, `config`, and `migrate`; `rule list` for `linters`; and `fmt` if formatters are added. The decisions below are provisional. Open items are listed under [Open questions and risks](#open-questions-and-risks). [Command line](cli.md) lists the commands. Of those for [measuring a rule](#measuring-a-rule), `golyze rule sample`, `golyze rule stats`, `golyze rule demote` and `golyze feedback` exist.

#### Command names

- `golyze run` lints. `golyze` with no arguments prints help.
  - Of about 40 linters surveyed, only golangci-lint uses `run` for linting. Elsewhere `run` executes a program (`go run`, `cargo run`).
  - `check` is more common (Ruff, Biome, Trunk, qlty), but it means different things across tools: lint, format, and more (Biome), a type check (`cargo check`, ty), or a format check (dprint).
  - golangci-lint v2's `run` already runs both linters and formatters. `run` keeps its meaning if golyze adds formatters, and a migrating user changes one word in Makefiles and CI.
  - Asked with no instructions how to run golyze (27 runs across three Claude models), agents typed `golyze run` 15 times, `golyze <pattern>` 8 times, `golyze check` 4 times, and `golyze lint` never. The guess followed how golyze was described: described as inspired by Ruff and Oxlint, one model switched to `check`.
- `golyze check`, `golyze lint`, and `golyze <pattern>` with a path-like argument fail with an error that points to `golyze run`. They are not aliases: one name per operation keeps documentation and agent instructions consistent, and the error costs a wrong guess one extra call.
- `golyze rule list` lists the rules ([#379](https://github.com/golyze/golyze/issues/379)). It was `golyze rules`, the only command that was a plural noun without a verb, next to `golyze skill list` and one letter from `golyze rule`.
  - `golyze rules` fails with an error that points to `golyze rule list`, as `golyze check` does to `golyze run`. Without help, models typed `golyze rules` in 18 of 240 answers and `golyze rule list` in none, so a guess costs one extra call.
  - `golyze rule` is not only for the repository's own rules: `golyze rule demote` lowers built-in ones too.
- The top-level `run` means linting with the configuration. A future ad-hoc pattern mode, like `ast-grep run`, belongs under `golyze rule`.
- Linting is not the bare binary's default, as it is in Oxlint and ESLint. A mistyped subcommand would turn into a package lookup, and Ruff deprecated its bare `ruff <path>` form in 2024, once it had several subcommands.

#### Targets

- A target is a path, with or without `./`: a file, a directory, or a directory with `/...` for all below it. An import path of the module works where no such path exists. With no arguments, golyze lints `./...`. This holds for every command that takes targets ([#309](https://github.com/golyze/golyze/issues/309)).
  - Targets were Go package patterns before, where a word without `./` is an import path. So `golyze run internal/...` linted the packages of that name in the standard library, reported findings there that nobody can fix, and left out the module's own `internal`. golangci-lint reads the same words as paths, and so do the file targets of golyze.
  - golyze never lints the standard library because a directory has the name of one of its packages. A name such as `net/http` that is no path in the current directory still goes to the go command as it is.
  - Rejected: every target is a path, as in golangci-lint. `golyze run example.com/m/internal/db` worked, and findings, `go list` and `go test` name packages that way.
  - The cost is that a directory hides an import path, or a name such as `work`, that worked before: in the module `app` with a directory `app`, `app/...` is the directory and no longer the whole module. When the directory has no packages, the error says so and names the path to use instead.
  - A wildcard within a name is a path when a directory matches it, and else an import path: with a directory `examples`, `example...` is that directory and no longer all of a module `example.com/m`.
  - A target without `./` is no path when a part of it cannot be in an import path, such as a name with a space. go lists such a package without its files, so with `./` in front golyze finds nothing in it ([#357](https://github.com/golyze/golyze/issues/357)).
  - A target that starts with `...` is matched against import paths as before. It names no directory, and as a path `.../lib` would leave out a `lib` directly in the current directory.
- For a file, golyze loads and type-checks the file's whole package and reports diagnostics for that file only.
  - golangci-lint, staticcheck, and `go vet` load a lone file as a package of its own, so symbols from the package's other files are reported as undefined (golangci-lint issue #1574). An agent passes exactly that: the edited file.
  - ESLint with typescript-eslint and `oxlint --type-aware` behave the same way: given one file, they resolve types across the project and report diagnostics for that file only (checked locally).
  - Problems that an edit causes elsewhere, such as a broken caller in another package, are not shown. `golyze run --new` reports them.
- A named file that is ignored, generated, excluded from the build, part of a Go rule under `.golyze/rules`, or not a Go file is not linted, and the exit code is 0, so a hook can pass every edited file. When nothing is left to lint, the last line of the run says why ([#316](https://github.com/golyze/golyze/issues/316)): `golyze: pass: nothing to lint: README.md is not a Go file`. A path that does not exist, or that has no packages, is a usage error, and the message says what to type instead where golyze can tell. It proposes only what names a package.
  - Rejected: exit code 2 when nothing is left. With an edit hook that ran golyze on a `README.md`, an agent reported an error of the hook after a correct edit in 3 of 3 runs, and in none of 3 with exit code 0.
  - A named file that go cannot load from the current module, such as one of a nested module, is a usage error.
  - Type and syntax errors elsewhere in a named file's package are reported too. The package's analyzers are skipped, so hiding them would make the file look clean.
- A module below the current one is not linted. The last line of the run names it, and the exit code does not change ([#316](https://github.com/golyze/golyze/issues/316)).
  - Named are the modules in directories that a `...` target would cover without their `go.mod`: none in `testdata`, `vendor`, a directory that starts with `.` or `_`, or one that an `ignore` directive leaves out. A file or a single package as the target names none. Of more than three, the line has the number and the first three.
  - Agents were asked whether a repository passes lint whose only finding was in such a module, 8 times each. Without the line, all of them said yes. With it, all named the module that was not linted, and half linted it too.
  - Rejected: exit code 2. All agents noticed that as well, but a run at the root could then never pass. Of 135 repositories, 67 have more than one `go.mod` outside `testdata`.
- `golyze run --rules <ID>` ([#378](https://github.com/golyze/golyze/issues/378)) reports and fixes only what the named rules find, so one rule can be fixed at a time. With `--fix`, it narrows the fixes too. The last line names the rules, so that such a run is not taken for one of all rules. The flag has the name and the form of the one of `golyze baseline record`. A configuration of its own for `--config` would have to repeat the options and `overrides` of the rule.
  - All rules still run, and only what they find is narrowed, before golyze keeps one finding per line. So a comment of another rule is not taken for unused, and the run shares the cache of a full run.
  - It turns no rule on: an unknown ID, or a rule that is off for every linted file, exits with 2. Syntax and type errors are reported all the same.
- Each file uses its nearest configuration, as described under [Lookup](#lookup).

#### Exit codes

[Exit codes](cli.md#exit-codes) lists them. All commands use the same three codes: 0 is done, 1 is a fault in what was checked, 2 is that golyze could not do what it was asked.

- There is no code of its own for code that could not be analyzed ([#315](https://github.com/golyze/golyze/issues/315)). The line between that and wrong usage or configuration did not hold: without a `go.mod`, `golyze run` exited with 2 and `golyze run ./x` with 3, and a `golyze.yaml` that does not parse gave 2 and such a `go.mod` 3. A run that lints only part of the code exits with 2 even with `error` diagnostics, since it is not the result that was asked for. Packages with a type error or a failure of cgo are the exception: golyze reports them as findings, so the run exits with 1.
- `--deny-warnings` makes warnings fail, as in Oxlint ([#99](https://github.com/golyze/golyze/issues/99)). `warning` stays a level for introducing a rule gradually.
- Syntax and type errors in the linted code are problems in the code that the agent fixes, so they are exit code 1. golyze reports them first and states which analysis was skipped. A package without an error of its own is skipped too when it uses what another package declares with a type that does not exist, and golyze reports the first such use in it, outside generated and ignored files if there is one. Skipping every package that imports one with type errors, as `go vet` does, would hide the findings of most of a module while a central package is being edited. staticcheck also reports compile errors as diagnostics; golangci-lint uses a separate code (7).
- A failure of cgo on a package is reported like a type error, with the message of the C compiler or the cgo tool: a missing header or C compiler, C code that does not compile, a name that C does not declare ([#119](https://github.com/golyze/golyze/issues/119)). It can also be a problem of the machine, but the other packages can be linted all the same, which ending the run would hide. The finding is at the line that the message names, at the `#include` for an error in a header, and else at `import "C"`. A package that needs what cgo would have made of another one is not analyzed, and golyze repeats the reason there, since the other one can be a dependency that the run does not lint. An error in a C file of the package, a library that is missing, a `pkg-config --libs` that fails, or a refused flag for the linker or the C++ compiler does not keep the Go code from being checked and is not reported. For a package that is left to the go command alone, they do: an error in the C code or of the linker is then reported at the package. With `CGO_ENABLED=0`, go leaves files that import "C" out of the build, and so does golyze.
  - A flag for the C compiler that the go command refuses and a `pkg-config --cflags` that fails end the run with exit code 2 today. For a package that is left to the go command alone, any refused flag and any failure of pkg-config do. They are all to be reported in the same way ([#364](https://github.com/golyze/golyze/issues/364)). The cause is often the same as for a missing header, a library that the machine lacks, and only one of the two stopped the run. The run also stopped when a dependency failed whose C types nothing used, and it named only the first failure.
  - Rejected: ending the run so that nobody overlooks the failure. The finding cannot be suppressed or recorded in the baseline, so the run exits with 1 until it is fixed.
- An import cycle is a type error at each import of the cycle, in the packages that the targets match ([#340](https://github.com/golyze/golyze/issues/340)). The go command names one package of the cycle, and which one depends on the targets, so a run on a single package, or one with `--new`, could miss it. Of cycles that share an import golyze reports the shortest, because one import between distant packages can close thousands. When no target is on the cycle, such as one between packages of a replaced module, the error is at the imports in the targets that lead to it. It is reported in a generated file too when the package has no other error.
  - The cycle is taken out of the package graph where the graph is built, so nothing that walks the graph has to expect one.
- What the go command refuses to build is a type error in its words ([#416](https://github.com/golyze/golyze/issues/416)). An import that go has no file of, such as of a module that is not required, has its message at each import, since `go/types` only says that the package name is empty. The import of a program or of an internal package and a `//go:embed` pattern without a file get no error from `go/types`: the error that go puts on the importing package is reported where go puts it, and the package is analyzed all the same, since its types are complete. A missing asset that a build step writes would otherwise hide every other finding in the package. A `//go:embed` pattern without a file fails the run also when a build step has yet to write the file, as in a checkout without the built frontend, and no comment suppresses it: `go build` and golangci-lint fail there too. A placeholder file that the pattern matches or a build tag on the embedding file avoids it. Reconsider with a rule of its own, which can be suppressed, if repositories turn up that can use neither.
- A match of `golyze rule try` is not a fault in what was checked: the author of a rule looks for it, and with exit code 1 a script or an agent took it for an error. It exits with 0 with and without matches ([#317](https://github.com/golyze/golyze/issues/317)).
- A Go rule's finding without a position, or in a file that is neither a Go file nor `go.mod`, ends a run with exit code 2 that names the rule, at `warning` and `error` ([#408](https://github.com/golyze/golyze/issues/408)). A comment cannot suppress it and the baseline has no declaration to record it by, and dropping it would make the code look clean. At `shadow` `golyze run` leaves it out without a message, since the code that brings it out is often written by someone who cannot fix the rule. `golyze rule sample` and `golyze rule stats` name the rule, the package and the reason, still show the other findings and exit with 0, and `stats` does not say that such a rule meets the 10% bar. Rejected: exit code 2 at `shadow`, as for a rule that panics. A panic leaves the analysis incomplete, while here every other result is whole, and the failure also stopped `golyze rule sample` for other rules. Reconsider with a warning in `golyze run` if rules are raised without looking at either command and then break runs.
- No flag changes what an exit code means. golangci-lint's `--issues-exit-code` can make "diagnostics found" indistinguishable from "the linter failed".

#### Fixes

- `--fix` applies safe fixes. `--fix-suggestions` also applies fixes that may change behavior. There is no third level for dangerous fixes. Which fixes are safe is decided per rule, and `golyze.yaml` can change it ([#81](https://github.com/golyze/golyze/issues/81)).
  - A built-in rule's fixes are suggestions unless a list in golyze names them as safe. A rule joins the list when its fixes change nothing a program does, error texts included, and delete no comments. The first list is `nlreturn`, `wsl`, `wsl_v5`, `whitespace` without its two options that delete comments, and the `modernize` rules that `go fix` runs by default. `modernize/slicesbackward` left it, because its fix changes what a loop does when the body changes the slice ([#473](https://github.com/golyze/golyze/issues/473)).
  - The fixes of the repository's own rules are suggestions, unless the file of a pattern rule says `fix-safety: safe`. The key `fix` of a rule's value says `safe` or `suggestion`, and is an error for a rule that offers no fixes. Which built-in rules offer some is a table in the code, which a test compares with the source of the analyzers.
- Of fixes whose edits overlap or touch, one is applied, and the others are left for the next pass. Two insertions at one place are not joined, since the right order is not known. The same edit from two fixes is made once.
- A run lints again after each pass, ten times at most, and writes the files once at the end. `--fix` and `--diff` share all of it, so the diff is what `--fix` writes.
  - The new text of a pass is in real files, in a temporary directory, which take the place of the originals in the package graph. An overlay for the parser alone is not enough, as with [`--new`](#changed-files): linters and Go rules open files themselves. A copy of the module would be, but every package would be analyzed again, since cache entries hold the paths of the files. Here the packages without a fix keep their entries. Reported positions name the originals. A golyze that lints a part of the run for its Go rules gets the same texts, and tells which packages no longer type-check.
  - A run can take any such text, also that of an editor's unsaved files ([#297](https://github.com/golyze/golyze/issues/297)). A file that is not on disk yet is linted with the package of its directory, and cgo compiles edited cgo files from the text. A file that is in no package of the run, such as one that a build constraint leaves out, fails a pass of `--fix`, since nothing would check the fixes in it. An editor keeps such a file open while others change, so a caller can ask instead for a run that leaves it out and names it. Nothing is reported in it then, also not about the file on disk, whose positions need not fit the text.
  - Each pass, and the report on the written files, is a golyze process of its own, because linters keep state for the whole process.
  - Fixes can undo each other: two checks of `wsl_v5` want a blank line at a place and want none ([#418](https://github.com/golyze/golyze/issues/418)). A run ends when a pass leads to text that it had before, since all that follows would repeat. Of the texts in the circle, it keeps the one with the fewest fixes, so that a place that the checks disagree on stays as it was where possible, and another run changes nothing.
  - A fix is listed as fixed when the text at the end has it. golyze follows the place of each edit through the passes and leaves out what was undone. Comparing the lines of the first and the last text would not tell which of several fixes on a line is left.
  - With `--new`, the findings that existed are matched with those of a pass over the lines that the fixes moved, by the same steps as over the change.
- Code that stopped type-checking is never written. After each pass, golyze looks at the linted packages that type-checked before.
  - It first repairs the imports from the type errors: it removes the ones that are unused, and adds a package of the standard library when only one has the name and everything taken from it. A later major version, such as `math/rand/v2`, counts only when no other package of the name has all of it, so that `json.Marshal` still means `encoding/json`. Only import lines change, so a file that `gofmt` would change is not formatted, as `goimports` would do.
  - If a package is still broken, golyze tries the fixes of the rules in halves on top of those that hold, until it finds the rules at fault. It drops those in the broken package, or in the ones it imports, for the rest of the run. Dropping whole passes instead would let one bad Go rule keep every other fix out.
  - A package outside the run is not checked: for a named file, that would mean loading every importer in an editing hook.
- Linters write fixes for `gofmt` to clean up: `nlreturn`, `whitespace` and `wsl` put a line end between the indentation and the code, and `embeddedstructfieldcheck` adds a blank line too many, which it then reports again. golyze formats only a file that was formatted before, `\r\n` line ends aside, so it corrects such an edit itself: one that leaves nothing but line ends leaves one blank line at most, and the indentation as it was ([#472](https://github.com/golyze/golyze/issues/472)). Formatting every fixed file was rejected, because the diff would hold lines that no finding is about.
- Files are replaced by renaming a new one over them, below the module's directory opened as a root, so a run that is stopped leaves no half-written file and no symbolic link leads out of the module. golyze first checks that all files can be written and are unchanged.
- A run without the flags counts the findings with safe fixes. The count is stored with the result, so a run without a change does not read the fixes.
- `--diff` prints the changes instead of writing them. It combines with either. Stdout holds the diff and then the outcome, which `git apply` and `patch` accept, also from a pipe, so the other lines that `--new` adds go to stderr. The exit code is that of a run without the flags. Until [#316](https://github.com/golyze/golyze/issues/316), stdout held only the diff, and a run that had nothing to change but did not pass printed nothing.
- Applied fixes are reported one per line, separately from the remaining diagnostics. Otherwise an agent that writes an import and its use in separate edits does not see that the lint between the two edits removed the import.
- The exit code reflects the remaining diagnostics: 0 when everything was fixed, as in Ruff.
- Fixes with placeholders (rustc's `HasPlaceholders`) are never applied. They are shown as hints.

#### Output

- `--format text|json`. There is one text form, for people and agents alike, and golyze does not detect agents ([#316](https://github.com/golyze/golyze/issues/316)).
  - `--format agent` was the default when golyze found an agent's environment variables. The same finding then had another word order and another limit than for the person next to the agent, and tests found no reliable difference for agents between the forms.
- golyze does not switch formats in CI. Oxlint switches to GitHub annotations under `GITHUB_ACTIONS`, but the same command should print the same output locally and in CI. For annotations on a pull request, a workflow can register a problem matcher, which reads the `text` format.
- `text` prints each diagnostic as a line with the location, level, message and rule ID, and the `hint` on the lines below. The level is there for a reader and a problem matcher to tell an error from a warning. Messages can quote code of several lines, so line breaks become spaces and other control characters are escaped. Only `json` has the text as the rule gave it. Applied fixes get their own lines. There are no source excerpts.
- The last line of `golyze run` is its outcome, such as `golyze: fail: 48 errors, 31 warnings in 3 packages` ([#316](https://github.com/golyze/golyze/issues/316)). `json` has it in `Outcome`, with the same numbers.
  - A clean run and a run of warnings gave no sign that golyze finished, and a run that failed on a finding without a fix printed nothing under `--diff`. Output without the line was cut or lost.
  - `pass`, `fail` and `error` stand for the exit codes 0, 1 and 2. A run that stops early still ends with the line. A usage error of the flags themselves is no run and has none.
  - It counts the linted package directories, and the findings at `error` and `warning`, also those that a limit left out. What the run did not list or lint follows, such as what `--new` or the [baseline](#baseline) hides.
  - `json` has the facts as fields and not the line as a string, like the rest of the report.
- No format has a cap by default ([#308](https://github.com/golyze/golyze/issues/308)). `--max-diagnostics N` sets one for both formats, and the last line then has the total and how many are not shown. The `agent` format had a cap of 20.
  - Of 24 linters, type checkers and compilers run on 200 violations, 20 print all of them. golangci-lint prints at most 3 with the same text and 50 per linter, and its total leaves out the rest without saying so. Biome prints 20 and says how many it left out. `go build` and clang-tidy stop early only at compile errors.
  - Agents that fixed 65 to 103 findings in three repositories fixed all of them with no cap, with 20 and with 50, 6 runs each. With a cap, each run turned it off to see the rest.
  - Asked for the total of 376 and of 1,349 findings, agents gave the right one in 6 of 6 runs, both without a cap and with 50. Without one they ran golyze 4 to 8 times instead of 2 or 3, because Claude Code cuts the output of a failed command to about 10,000 characters, and in a long one the last line is lost.
  - These were runs of one small model (Claude Haiku). Codex was not tested.
  - Rejected: a cap for agents alone. The same command would then print something else for the person next to the agent.
- Diagnostics go to stdout. Progress and errors go to stderr. Color is used only on a terminal, and `NO_COLOR` is respected.

#### Changed files

- `--new[=REV]` lints the whole module before and after the change, with the current configurations, and reports the findings that the change added ([#59](https://github.com/golyze/golyze/issues/59)). They can be in files the change did not touch. Without `REV`, the base is the merge base with the remote's default branch.
  - When no file differs from the base, the run says so and names `--new=REV`, and still exits with 0: a branch without changes is a normal state ([#313](https://github.com/golyze/golyze/issues/313)). After a push to the default branch the merge base is the commit itself, so the run would otherwise look like a real check. golyze does not choose another revision, such as the parent commit. To tell, `git diff` reads files that are no Go files too, with the configured clean filters off, since one such as that of Git LFS writes to the repository: a file that needs its filter can count as differing, and the line is then missing.
  - The flag is named after what it reports. It was `--changed`, which reads as "findings in changed files": shown only the name of the flag, models took it so in 7 of 12 answers, and took `--new` so in 1 of 12 ([#312](https://github.com/golyze/golyze/issues/312)).
  - `REV` takes `=`, so that the flag alone needs no value, and a word after `--new` is a target. A word there that names a revision is an error that says how to write what was meant, also when it is a path too: linting the path would leave the revision unused without saying so. Rejected: a separate flag for the revision, which made no difference in the same kind of test.
  - Targets narrow only what is reported. Both sides are still linted whole, so code that moved into the targets is not taken for new.
  - A finding was there before when, in this order, the same rule and message are left in the same declaration, on the line that the diff maps it to or on one with the same source text; the same rule reported on that line; the same rule and message are left in the same file, renames followed; or the same rule, message and source text are left elsewhere. Numbers in messages are ignored.
  - The state before the change is a copy of the repository in the cache: git writes its files at the base there, with an index of its own, and golyze adds the files of the working tree that git ignores and the current run read, such as generated code. The old code can read more than that: a package that the change gave a `go.mod` of its own, or a module that it stopped importing or took out of `go.work`, is no longer loaded. For each directory that had Go files at the base, of which the current run loaded none, and that was in a module the old code can use, golyze therefore also adds the ignored Go and assembly files directly in it (C files and headers only for a package with cgo), and what its `//go:embed` patterns take, as the go command resolves them and never through a symbolic link. They are there only for the old code to type-check: their findings and suppression comments stand for nothing in the current code. golyze looks no further, since a file too many can hide a finding or be a secret, while a missing one only leaves a package uncompared, as an ignored package below such a directory does. Such a file can also break the old code, as a leftover or a file that took the place of a tracked one does. When a package does not type-check and such files were copied into it or into what it imports, golyze lints a second copy of the old code without them, and takes from it the packages that type-check there. The second copy is kept beside the first, so that the next run finds both as they were and analyzes neither again. An overlay over the working tree would avoid the copy, but Go rules and analyzers open files themselves and would read the current ones, and the one that `migrate` uses (`engine.Options.Overlay`) only takes files whose comments changed.
  - The copy keeps each file's absolute path below its own root. Modules outside the repository, such as `replace ../lib`, are linked next to it. An absolute path into the repository, in a `go.mod`, a `go.work` or the file that `-modfile` names, would lead the old code to the files as they are now, so the copy has relative paths instead ([#467](https://github.com/golyze/golyze/issues/467)), also in `vendor/modules.txt`, which has to agree with them. Relative to modules at different depths, one directory has different paths, which the go command refuses as conflicting replacements, so the `go.work` of the copy gets a `replace` for all of them ([#620](https://github.com/golyze/golyze/issues/620)). A `go.work` outside the repository or ignored by git is copied instead, because the go command adds checksums next to it, and names only modules that the base has.
  - An ignored `vendor` directory is left out, and modules come from the module cache: it holds only the packages that the current code imports.
  - Submodules are taken from the working tree, so an issue caused by moving a submodule to another commit is not reported as new.
  - Ignored files of a package or module that the change moved are put where it was, with the package name it had. Their imports stay as they are, so a generated file that imports a moved package by its new path does not type-check there. git's renames of Go files and `go.mod` tell what moved. A package does not count as moved when Go files are left in the old directory, when others were in the new one before, or when git has no Go file of it. Of several packages that became one, only one gets the ignored files back. In these cases old issues can count as new.
  - The configurations are read as they are now. A file at the base has the `golyze.yaml` that is nearest to its place in the working tree, and `overrides` and `ignores` see it at that place. A package that moved counts as being where most of its Go files went, and one that git does not take for moved as having gone with its directory, when nothing is left of that and the new one has a package at the same place. `go.mod` counts as being where the module is. A file that moved without its package counts as being in the old directory, so an issue that the new directory's configuration turns on in it can count as new.
  - The current module is linted, and the modules of the workspace that the targets are in. An issue in code that came from another module counts as new. Above the modules of a workspace, golyze needs a target as it does without the flag, and lints all of them.
  - git's hooks and the user's index stay out of it, and golyze writes nothing to the repository. The one exception is a partial clone, where git fetches the missing files of the base as it does for any command. Filters that the user configured, such as git-crypt's, do run, as in a checkout: without them the files would not be the ones that were linted before. Files in Git LFS are left as pointers.
  - A second golyze process lints the copy, because linters look at the working directory and keep state for the whole process. Its results are cached like any other.
  - Added `//golyze:ignore` and `//golyze:ignore-file` comments are listed. One of another tool hides nothing, so an added one is a finding of `golyze/foreign-suppression` instead. Its message follows the findings under the comment, so it is matched by the comment, as the listed ones are: much as findings, so that a comment that moved with its code is not new. One on a line of its own has to stand above the same line. Listing one does not fail the run, which would also block justified ones and need a way to approve them. They fail the run only where `golyze/new-suppression` is on and they are not approved.
  - Each added or edited Go file that the build leaves out is named. `go list` says which of the files in the changed directories those are, so a directory with no other file is covered.
  - A package that did not type-check before the change is named, and none of its findings are reported: golyze runs no analyzer on such a package, so fixing it would make every old finding look new. A package that imports one that did not parse, or uses what another one declares with a type that does not exist, is treated the same way. Findings that the change added to the files of such a package are missed, except those of `golyze/foreign-suppression`, which needs no types: they are compared unless the package itself did not parse. This also happens when ignored files of the current tree, such as generated code, do not fit the old code. A failure of cgo in the current tree is the exception: it is reported as new whatever the old code did. A header that the machine lacks is missing for both, so the run would pass there forever without checking the package.
  - The last line counts the existing findings that are not shown.
  - The `json` format carries the same: the added findings in `Issues`, and the reference, the number of existing findings, the added suppressions, the files and the packages beside them.
  - Findings at `shadow` alone are no reason to lint the code before the change, except for `json`, which lists the added ones. When that code cannot be linted, `json` leaves them out and names their directories in `NotCompared`, and the exit code stays 0. Failing would let a rule on trial break a run.
- There is no line-level filtering like golangci-lint's `--new-from-rev` family.
  - Issues against it include an unknown revision not being fatal (#3320), misbehavior after code removal (#4622), moved files (#4349), and requests for a baseline file (#3356). Line filtering stands in for a baseline, and golyze has one.
  - Line filtering also hides diagnostics that an edit causes on other lines.
- There is no `--staged`. A pre-commit hook can pass the files.

#### Explicit configuration

- `--config <file>` uses that file for every linted file. Nested `golyze.yaml` files are not read. Its `extends` is read as usual.
- Paths in it stay relative to its own directory. Oxlint does the same. ESLint and Ruff resolve paths from the current directory under `--config` (checked locally), which gives one file two meanings depending on where golyze runs. A configuration passed with `--config` therefore sits at the repository root, for example `golyze.ci.yaml`.
  - The path of `--config` and the working directory can reach the repository through different symbolic links: `git rev-parse --show-toplevel` prints a path without any, and on macOS `/tmp` is one. A file that is not below the directory of a glob by its path is therefore compared by where both are in the repository. A glob that starts with `../`, also after a `!`, can name the link, as `../link/api/**` does, so it matches the path as it is spelled too. Others do not: `**/build/**` would match every file when the link is in a directory `build`. This holds for all commands, and for the files that `extends` names. A cached result holds only while the links lead to the same place.
  - Links in the repository keep their names, which are those that findings have: `api/**` does not match the files of a link `alias` to `api`. The directory of a configuration file that is itself a link is that of the link.
- A separate CI configuration is optional. Weakening changes to `golyze.yaml` are already reported as diagnostics. A CI configuration that extends the repository's `golyze.yaml` weakens along with it, so it has to be self-contained.
- A monorepo keeps an independent `golyze.yaml` per module and runs golyze per module from its task runner.

#### Instructions for agents

- `golyze skill list` and `golyze skill get <name>` print usage instructions in the Agent Skills format. The text is embedded in the binary, so it always matches the installed version.
  - Each skill is one file in `internal/skill`. A test runs every command that a skill names, so a renamed command or flag fails it. What a finding or `golyze explain` already says is left out, since each sentence costs tokens in every session that loads the skill.
  - The skill `golyze` covers running golyze, the fix levels, reading its output, `golyze explain`, writing suppressions, and asking the user before running `golyze approve` or `golyze baseline record` and before changing a rule at `warning` or `error`.
  - The skill `golyze-rule` covers writing rules. The agent proposes candidates and waits, because the user decides which rules the repository has. An agreed rule goes in at `shadow`, and the agent asks again before it raises the level, records findings, or removes the convention from the document.
  - The skill `golyze-migrate` covers moving from golangci-lint. The agent compares both linters before migrating, since golangci-lint does not know the rewritten comments, and asks once about everything that will change.
  - `golyze init` installs only the stub for `golyze`, and that skill names the other two. Both are for rare tasks, and a stub for each would cost its description in every session.
- `golyze init` writes a stub `SKILL.md` to `.claude/skills/golyze/` (Claude Code) and `.agents/skills/golyze/` (Codex, Cursor, Gemini CLI, and others). It also adds one line to AGENTS.md for agents without skill support.
  - The stub does not change between releases. It tells the agent to run `golyze skill get`. agent-browser uses the same pattern to avoid version drift.
  - Playwright and Prisma copy full skills into the repository and warn when the copies go stale.
  - The skill files and `AGENTS.md` are at the root of the Git working tree, where agents start. `golyze init` writes nothing through a symbolic link: `AGENTS.md` is often one to `CLAUDE.md`, and a skill directory can lead out of the repository.
  - `golyze init` refuses a module with a golangci-lint configuration, which `golyze migrate golangci-lint` converts. Writing `golyze:recommended` there would drop what the team chose.
  - `golyze migrate golangci-lint` writes no instructions for agents. The skill `golyze-migrate` has the agent write the ones of `golyze init`, in place of what `AGENTS.md` says about golangci-lint, and a test compares the two texts. Rejected: writing them in `migrate`, which would leave the old instruction to run golangci-lint beside the new one.
- There is no MCP server.
  - Every agent that edits Go code has a shell, and can be told to run golyze there. In 500 Go repositories, 144 mention linting in their instructions for agents, and one lints from an agent hook.
  - A skill costs only its name and description until it is used. An MCP server's tool schemas are paid for in every turn.
  - Playwright recommends its CLI with skills over its MCP server for coding agents for this reason, and GitHub's gh-aw moved from Playwright's MCP server to the CLI.

#### Editors

`golyze lsp` is a language server that shows the findings of `golyze run` ([#298](https://github.com/golyze/golyze/issues/298)). An adapter that runs `golyze run` for an editor reads only the disk: after a rename by gopls, with one of 7 changed files in cobra saved, it reported 52 type errors that the editor's text does not have. Its columns are bytes, and editors count in UTF-16.

- **A process per check.** The server (`internal/lsp`) follows the documents and starts a golyze for each check. Linters and Go rules keep state for the whole process, and a rule can hang or crash it. The server holds only the unsaved text and what it has shown, with the text that it showed it in, and leaves Go's garbage collector as it is: the [settings for short runs](#memory) let a prototype grow to 2.4GB. Nothing else stays in memory between checks, which take what did not change from the cache.
- **The whole module, for each open and save.** An edit can change findings in other packages. A new check ends the one that runs, with every process that it started, and one that was ended shows nothing. For that a check leads a process group, and has its temporary files in one directory, also those of the go command and the C compiler. It ends itself in the same way when the server is gone.
- **The other modules of a workspace** ([#303](https://github.com/golyze/golyze/issues/303)). Renaming a function in one module breaks its callers in another, whose findings would stay as they were. After a change of the code of a module or of its `go.mod`, the server also checks the modules of the `go.work` that depend on it, by a requirement or an import, which needs none in a workspace. It reads both from the files, since no process may start for a module that is not trusted, and each module passes the same trust check as that of a saved file. They are checked one at a time, each once the checks of what it depends on are done, so that they take little from the module of the saved file, and they do not wait for other checks, which can hang: in opentelemetry-go, with a `go.work` over 26 modules and `trace` saved, its findings took a median of 174ms alone and 184ms with a file of 25 other modules open, and those were done after 3.5s. A module without an open file is not checked and loses its findings, which can be wrong now.
- **Unsaved text** is given to the check as that of [a pass of `--fix`](#fixes) is, with the files that are in no package left out. A check also reads that of the modules of the workspace that its module depends on. The check that two `golyze.yaml` files do not ask for different builds still reads build constraints from the disk, so it follows an unsaved edit of one at the save.
- **A package that does not compile keeps its findings** ([#302](https://github.com/golyze/golyze/issues/302)). `golyze run` analyzes neither it nor those that import it, so one syntax error in lazygit would clear most of the module in the editor, until the next correct save. The server keeps what it showed in those files, moved along the lines that stayed (a longest common subsequence, since a diff with anchors can take unchanged lines between two edits for removed ones), and drops a finding whose line was changed or removed. The check still runs the rules that need no types there, and what they find counts only on lines without a kept finding: the one shown for a line would otherwise change with what runs. It goes by files, so the files of a package are checked as usual when only its external tests do not compile. A finding in `go.mod` is kept when no package at all was analyzed.
- **What is not shown.** Type and syntax errors, which gopls shows too, so the editor instead says how many packages were not analyzed. Findings that gopls repeats, such as `govet/printf`, are shown: a language server does not see what another one shows.
- **A module without a `golyze.yaml`** is not checked, unlike by `golyze run`, which uses the defaults there. Opening someone else's code should not show findings that nobody asked for.
- **Fixes are code actions** ([#301](https://github.com/golyze/golyze/issues/301)). The edits of a finding alone are not enough: applied one by one in a prototype, 2 of 3 broke the build, because an import was missing or left over. So the server makes them with the code of [`--fix`](#fixes), which repairs the imports and type-checks the result, and each lint of it is a process like that of a check. Whether the module is trusted is decided anew before each of them, since a directory can become a link between two.
  - A quick fix gets its edit when it is chosen (`codeAction/resolve`), since editors ask for the fixes at each move of the cursor. golyze then lints the current text, looks for the same finding and takes the fix from there, so a file that changed on disk cannot get an edit for another text. One that breaks a package is not applied, and a message says why: VS Code does not show the error of a request.
  - None is offered when an open file of a module that the check read has another text than then: the module of the finding, or a trusted one of the workspace that it depends on. A kept finding has none.
  - `source.fixAll.golyze` lints the editor's text and is answered only when a client asks for that kind, because every answer takes a check. It applies the fixes of the findings in that file, over as many passes as `--fix` does. When golyze cannot check, only the log says so, since the check after the save shows the reason.
  - The removal of an unused rule ID is left out of unsaved text, as from the later passes of `--fix`: the comment can be needed.
  - The edits replace only what differs, so that the cursor stays where it is, and carry the version of the document. A request that is cancelled, or whose text changes, ends its processes.
- **Findings are sent again** when the text changed, also when they did not. Editors move underlines along with an edit, and Neovim drops them with `:edit`.
- **The end is that of the rule** ([#304](https://github.com/golyze/golyze/issues/304)), in `analysis.Diagnostic`. The server underlines to it, but no further than the first line, so that a finding about a loop does not underline its body. Without one, which is so for most findings of `golyze:recommended` in cobra and lazygit (`staticcheck/ST1006`), it underlines the name or number at the start, or one character, since editors show an empty range each in another way. An end that a `//line` directive puts in another file, or before the start, or whose column is unknown, is dropped. So is one of code that cgo rewrote, whose columns in cgo's output are not those of the file: around a call with a pointer check it writes a function and does not say where the code after it is. An end counts there only when the code of the finding in cgo's output is the same text as in the file. A finding of a pattern rule keeps its end, since its position is in the file as written and not in the output. It decides nothing else: not which finding is kept for a line, and not which findings of package variants are the same. errcheck reports only the position of a call's `(`, so golyze looks up the end of the call there. The range of `errcheck/unchecked-error` therefore starts at the parenthesis, such as at `()` in `file.Close()`: the column is golangci-lint's, and `text` output must not change. Rejected: starting the underline of the editor at the start of the call, since its position would differ from that of `golyze run --format json`; and moving the position, which changes the column in `text` output.

#### Other behavior

- `golyze migrate golangci-lint` leaves `.golangci.yml` untouched and writes a new `golyze.yaml`. golangci-lint's `migrate` keeps the original as a `.bck` file and overwrites it.
- `golyze migrate` and `golyze migrate golangci-lint` share a name because both bring an older configuration up to the installed golyze. Biome splits `migrate` and `migrate eslint` the same way.
- `init` and `migrate golangci-lint` ask no questions. They list the files they wrote, and stop without overwriting when a file already exists. An agent can run them, and a rerun gives the same result. `migrate golangci-lint --dry-run` writes nothing, so it also works next to a `golyze.yaml`.

## Alternatives considered

| Option | Why it was not chosen |
|---|---|
| Improve golangci-lint | It requires changing the design of the loading mode and the cache key, which is a large change. A proposal to upstream can be considered separately, with the prototype results in hand. |
| Write the core in Rust | Decided against on 2026-12-22. The Go core meets the developer-machine target on 4 CPUs (0.743 of guff's time in geometric mean, no repository above 1.0). Most of the remaining time is in the analyzers, which a Rust core would still run in Go or replace with ports whose output can differ. Rust would also need a type checker of its own, which can diverge from go/types and has to follow every new language feature. |
| No type information (ast-grep, tree-sitter based) | It cannot handle type-aware rules and does not meet the goals. |
| Partial custom type inference (Biome, Semgrep style) | Unlike TypeScript, Go's type check is cheap, so there is no reason to give up a full type check. |
| Run Go rules in a Go-subset VM (ruleguard's quasigo approach) | It needs no build, but the packages that can be imported and the language features are limited. |
| Go `plugin` (.so) | It cannot be loaded unless the Go version and dependencies match the build exactly. |
| Declare plugins in `golyze.yaml` (`plugins: [module@version]`), as golangci-lint's `.custom-gcl.yml` does | Versions would live in a golyze-specific format that dependency bots do not update, and third-party analyzers would take a different path from the repository's own Go rules. A Go module under `.golyze/rules/` covers both. |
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
| [lintservemux](https://github.com/golangci/golangci-lint/issues/3480) | A server on `http.DefaultServeMux`, which also serves what other packages registered there | `gosec/G108` and a pattern rule cover it. The rest occurs in one repository | a second repository has a handler that a dependency registered |
| [Unchecked map reads](https://github.com/golangci/golangci-lint/discussions/4752) | A pointer read from a map without `ok`, and used | 40,817 findings. A narrower form had no bug in the 50 that were read | a second repository uses the value where `ok` is false |

Numbers from the repositories that a prototype was tuned on said little about new code. The prototype for ended contexts reported 1 of its 22 known wrong findings after it was corrected, and was then wrong in 22 of 30 on other repositories.

## Open questions and risks

- **staticcheck's IR:** The 55 default checks on it, with its builder, remain 15% of dev-cold CPU time and 9% of wall time in the prototype. What is left is the IR of the package's own function bodies, which every one of those checks reads, and the nilness and purity facts. Going further means either a maintained fork of staticcheck's IR package (18,500 lines), which the measurements put at a few percent at most, or an own IR or dataflow layer under all 55 checks, which rewrites staticcheck's analyses and leaves upstream's test data and the corpus as the only check that the output stays the same (see [the performance log](performance-log.md#the-checks-on-the-ir)).
- **Own package lister and cgo on dev-cold:** Settled for the lister: golyze lists packages in process (see Package resolution). On the Linux runners, dev-cold against guff is 0.743 in geometric mean on 4 CPUs (no repository above 1.0) and 0.847 on 2 CPUs (opentelemetry-go and ebiten above 1.0 on AMD EPYC 7763); see the improvement log in [the performance log](performance-log.md). cgo: go-sqlite3 waits on `go list -compiled` for cgo's output, started beside the listing from a scan for `import "C"`; guff fakes `import "C"`, which golyze rejected because it lost C constants' values.
- **Relation to guff:** It is a prior implementation in the same direction. Both are GPL-3.0-only, but golyze takes only ideas and measurements from guff and none of its code.
- **Declaration positions and the cache:** Settled in the prototype: the public API hash leaves out positions, and an entry whose issues point outside its own package is not written (see [What the prototype does](#what-the-prototype-does)). Facts that hold positions of another package would still go stale; none of the analyzers measured so far keeps one.
- **Work-in-progress code:** When handling a package with a type error, either continue while tolerating errors, as SonarQube does, or skip that package.
- **Configuration:** See [Configuration](#configuration) for what is decided. Still open:
  - Whether presets and shared configurations may set `builds`.
  - Detecting option changes that loosen a rule. Whether a change loosens depends on the rule (raising `min-complexity` from 15 to 30 loosens `gocyclo/high-complexity`).
  - The final file name.
- **Suppressions:** See [Suppressions](#suppressions) for what is decided. Still open:
  - How suppressed diagnostics appear in JSON output.
- **Baseline:** See [Baseline](#baseline) for what is decided. Still open:
  - The format of configuration summaries.
  - How counts combine across several builds.
  - Which [possible extensions](#possible-extensions) to build, once the prototype shows where the manual steps cost the most.
- **Custom rules:** See [Custom rules](#custom-rules) for what is decided. Still open:
  - How pattern rules are shared across repositories. A candidate: a Go module ships them, the rule module requires it, and golyze reads them from there.
  - The pattern syntax and the form of `where` conditions.
  - The form of the exported analyzer list.
  - The format of the record of approved rule contents.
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
- **License:** golyze is GPL-3.0-only, because five of the linters it links (depguard, go-header, gosmopolitan, grouper and nonamedreturns) are under GPL-3.0. golangci-lint is GPL-3.0 too, but it stays a reference for behavior, and its code (such as the configuration mapping) is not to be copied. Each linter has its own license, and one that cannot be combined with GPL-3.0-only cannot be built in; a test checks the license of everything golyze links and keeps [the list](third-party-licenses.md) complete.
- **Formatters:** golangci-lint v2 treats formatters (gofmt, goimports, gci, gofumpt, golines, swaggo) separately from linters. Whether to include them is on hold until someone who migrates from golangci-lint misses them ([#80](https://github.com/golyze/golyze/issues/80)).
- **Speed of the other linters:** The time targets are for golangci-lint's five default linters. The speed that a user who moved a golangci-lint configuration over as it is will feel depends on the linters it enables, which run as their original implementations. Which of them to port is open.
- **Effect of how diagnostics are written:** No research was found that compares how the agent's fix rate changes with the wording, the number of diagnostics per run, and the presence of a fix example. Decide while checking with per-rule measurements.
- **Relation to tests:** golyze is not a substitute for tests. It is used alongside them. In a Meta study, the error rate was lowest when the agent was given the results of both static analysis and tests (0.2%, versus 1.0% with tests alone).
- **Scope of measurement:** The [benchmark corpus](../bench/README.md) covers repositories from a few packages to kubernetes scale. The numbers under [Background](#background) come from one machine (12-core Apple Silicon, macOS), and those from the lower-bound prototype exclude `*_test.go` and cgo. The status against the Goals comes from GitHub's Linux runners, on 4 CPUs and on 2 of them, with tests included. Windows is not measured.

## Prototype scope

This was the scope of the first prototype. All five parts work, with two differences: it runs golangci-lint's linters rather than a few rules, and Go rules run in golyze's own process rather than in a worker. [The performance log](performance-log.md#status) has the results.

1. **Loading and type checking:** On the measurement target repository (including `*_test.go`, with `CGO_ENABLED=1`), the differential test against go/types passes.
2. **Execution engine:** Run a few syntax-only rules and a few types-based rules, with one traversal per phase.
3. **Cache and early cutoff:** Confirm that dependents are not re-analyzed after a one-file change, measuring both a comment added at the end of the file and a line insertion that shifts declaration positions.
4. **Pattern rules**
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
