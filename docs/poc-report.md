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
