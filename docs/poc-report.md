# Go PoC report

Status of the Go prototype against the Goals in [design.md](design.md),
measured on the corpus in [bench](../bench/README.md). Machine: Apple M-series
(darwin/arm64), the same one as
[the baseline](../bench/baseline/2026-12-19-darwin-arm64.md).

## Improvement log

Each entry is one adopted change with numbers from the CPU profiler
(`golt run -cpuprofile`, pprof `Duration` is wall time of the profiled run,
`Total samples` is CPU time).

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

The same fix belongs upstream; golt keeps the copy until it lands.

### 2026-12-19: standard library facts ship inside the binary

On small modules the facts analyzers on the standard library were most of
a cold run: on cobra, 970ms of 1.2s CPU went to standard library packages
(full type check, IR, facts), the same work for every module built with one
toolchain. `just stdfacts` now computes the facts of every standard library
package for a toolchain, GOOS, GOARCH and CGO_ENABLED, and golt embeds the
result (`internal/stdfacts/data`, 45KB per target, gzip). A run whose build
matches checks the standard library without function bodies and decodes
the facts by object path; build tags, GOEXPERIMENT, other analyzer flags or
another toolchain fall back to computing them. `GOLT_STDFACTS=off` turns it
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
package's own inputs (source hash, configuration, golt build, go
environment) and used when the dependencies it was computed with still have
the same API hash and facts digest. A run decides packages in dependency
order and computes only the misses, in as few driver runs ("waves") as
early cutoff allows: an edit that keeps a package's API and facts
recomputes that package alone.

- The API hash leaves out positions, so inserting a line keeps importers
  cached; their issues cannot point into another package (golt checks
  this before writing an entry).
- It also leaves out unexported functions, variables and constants, which
  importers cannot name: cgo names its helpers after a hash of the files,
  and a comment in a cgo file changed the hash.
- A no-change rerun compares the size and modification time of every
  source file, module file, configuration file and main-module directory
  from the previous run and returns its result without calling go list.

`go list -compiled` compiled and linked all C code of a cgo package to
produce the Go files golt type-checks (8.4s for go-sqlite3 with an empty
build cache). golt now also runs the cgo tool alone, which writes only the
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

golt now looks up every cgo package in its own cache first and races only
for the missing ones; when `go list -compiled` wins, its files are copied
into the cache under the same key.

| fyne, edit run | Before | After |
|---|---|---|
| `go list` + cgo step (`-v` phase log) | 4,697ms | 117ms |
| edit-shift median, 3 and 5 samples | 4.06s (207ms–5.01s) | 203ms (202ms–207ms) |

## Local rules

### Pattern rules

`.golt/rules/<name>.yaml` defines `local/<name>`, with the format in
[design.md](design.md#pattern-rules): a Go snippet with `$x` (one node),
`$*x` (any number of list elements) and `$_`, a statement sequence, or a
declaration; `where` conditions on a metavariable (`type`, `implements`,
`assignable-to`, `object.in` with a list or `$options.<name>`, `text`,
`not`); `inside` and `not-inside`; typed options with defaults set from
`golt.yaml`; `{x}` in the message; a required hint carried into the JSON
output. A rule that fails to load is a configuration error. The rule files
are part of the cache key and of the no-change check.

`golt rule test` runs each rule's examples and fails a rule without both an
invalid and a valid one; `golt rule try <rule.yaml> <file.go>` prints what a
rule reports on one file. Examples are type-checked against the standard
library from source; a test of the shipped example takes 0.7s, most of it
importing `time` from source.

Not done: `has`, `fix`, running changed rules' examples during `golt run`,
and the approval of changes to a rule.

### Go rules

The prototype tried the in-process form: golt generates a main package that
calls `goltmain.Main` with the rule module's `Analyzers`, builds it in a
workspace with golt's module and the rule module, and keeps the binary by
the hash of golt's build, the toolchain and the module's `go.mod`, `go.sum`
and Go sources. `golt run` with a configuration that enables a Go rule runs
that binary in its place. A separate worker process was the alternative.

Measured with one Go rule (`ctxfirst`, a `FuncDecl` walk), dev-cold (empty
golt cache, warm Go build cache), median of 5:

| Repo | golt, no Go rule | with the Go rule, binary cached | with the Go rule, binary built in the run |
|---|---|---|---|
| cobra | 0.12s | 0.12s | 0.83s |
| lazygit | 0.78s | 0.76s | 1.48s |

- In-process, the rule costs nothing measurable: it shares the parse, type
  check, inspector and cache with the built-in rules.
- A separate worker would type-check again whatever missed the cache. The
  lower bound is golt's own listing and type checking: 30ms + 53ms on
  cobra and 153ms + 370ms on lazygit (from the `-v` phase log), before any
  facts the rules need.
- Building the binary costs 0.7s with a warm Go build cache, once per
  change of golt or the rule module. The binary sits in the golt cache
  directory, so a CI job that does not keep that directory pays it on
  every run.

Adopted: the in-process build. Open: how a released golt, which has no
source tree to import, rebuilds itself.

## Linters

golt carries every linter golangci-lint has at the pinned revision except
its formatters (gci, gofmt, gofumpt, goimports, golines, swaggo): 114
linters with 688 checks, 494 of them on by default. Each runs in-process
as the upstream analyzer, at the module version golangci-lint pins, behind
a golt wrapper that maps golangci-lint's settings to rule options. The 17
linters that depend on golangci-lint's own mechanisms (contextcheck,
depguard, dupl, errcheck, gocognit, goconst, gocritic, gocyclo,
gomoddirectives, gomodguard, gosec, importas, nolintlint, promlinter,
revive, unconvert, unused) are among them; their reporter and context
roles are reproduced in the wrappers, and nolintlint's unused-directive
check in the report processor.

### Differential test, default settings

`go run ./bench diff -group speed -linters <all 113>` runs golangci-lint
with every linter enabled at its defaults, output thinning off, against
golt with the same linters, and compares file, line, linter and message.

| Matched | Only golt | Only golangci-lint | Same-line collisions |
|---|---|---|---|
| 597,596 | 29 | 1 | 4,148 |

Every linter agrees at 100% except gomoddirectives on sentry-go (5
matched, 29 only golt, 1 only golangci-lint). Each difference is
classified:

| Difference | Kind | Reason |
|---|---|---|
| gomoddirectives on a go.work workspace | intended | golangci-lint checks one go.mod per run, the module of whichever package's pass reaches it first; golt checks every workspace module, deterministically. |
| same-line collisions | intended, post-processing | golangci-lint keeps one issue per line (uniq_by_line); which one survives depends on map and goroutine order, so the harness counts a line where both tools report but keep different issues as a collision, not a mismatch. |

Linters with no issue on the speed group (gochecksumtype, grouper,
arangolint, clickhouselint, ginkgolinter, loggercheck, sloglint,
zerologlint, maintidx, bidichk, goheader, decorder, gomodguard, importas)
are only checked for wiring; their non-default options are covered by unit
tests, not by the differential.

Intended differences in options the default run does not reach, from the
wrappers:

- testifylint: golt runs every checker and filters afterwards, so
  disabling a higher-priority checker also drops the lower-priority report
  on the same call, where upstream would report it.
- loggercheck: a function matched by a built-in library and by a custom
  rule is reported twice.
- paralleltest, gocritic, revive: the Go version comes from the `go` line
  of go.mod; golangci-lint prefers a `toolchain` line.
- gosec `severity` and `confidence` apply per check, not linter-wide.

### Processors

| golangci-lint processor | golt |
|---|---|
| nolint (`//nolint`, unused-directive detection) | report processor; unused directives are resolved per package pass, not across the run |
| generated (lax) | the same detection as golangci-lint's lax mode; strict and disable modes are reported by migration |
| uniq_by_line | report processor, keeping the issue golangci-lint's order would keep |
| exclusion rules, presets, paths | not in golt.yaml by design (they belong in the baseline); `bench diff -own` applies them the way golangci-lint does to compare the final output |

### Repositories' own configurations

`golt migrate golangci-lint` converts a v2 configuration: `linters.default`
and enable/disable into explicit rule IDs, each linter's settings into
options (linters that select sub-checks, such as govet, staticcheck,
gocritic, revive, testifylint, gosec, modernize and mnd, translate their
own vocabulary), `run.build-tags` into `builds` and `run.tests: false`
into an ignore. Exclusions, presets, formatters and v1 configurations are
listed as not converted.

`go run ./bench diff -own` runs golangci-lint twice on each repository's
own configuration, with and without its exclusion rules, presets and
paths, and golt with the migrated configuration. The analyzer stage
compares golt with the run without exclusions; the final stage compares
golangci-lint's real output with golt's after the bench applies the same
exclusions.

Tuning set (the diag repositories that are also in speed):

| Stage | Matched | Only golt | Only golangci-lint |
|---|---|---|---|
| analyzers | 5,859 | 0 | 0 |
| final | 127 | 0 | 1 |

The one final difference (lo) is intended: golangci-lint applies exclusion
rules before nolint, so a `//nolint:revive` whose issue an exclusion rule
removed is reported as unused; in golt the exclusion is a baseline entry
applied after inline suppressions, so the directive still suppresses an
issue.

HOLDOUT_PLACEHOLDER

## Type-check differential

`go run ./bench typediff -group speed` runs `golt internal-typediff` in each
repository under its environment (`CGO_ENABLED=1` where the corpus sets it).
golt type-checks every package from source, `*_test.go` and test variants
included, with function bodies, and compares each package's exported API
(object declarations and the method sets of named types) with the
compiler's export data from `go list -export`.

| Packages | API compared | Exported objects | Type errors | API differences |
|---|---|---|---|---|
| 13,880 | 13,832 | 567,106 | 0 | 0 |

The first run showed 412 differences, all from the comparison itself: the
compiler records `interface{}` as `any`, and records methods promoted from
an embedded interface with the embedding type as receiver. Both are
normalized now. The 48 packages not compared have no export data (`unsafe`,
test mains).
