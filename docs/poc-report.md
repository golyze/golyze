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
