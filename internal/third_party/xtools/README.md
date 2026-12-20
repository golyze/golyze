# xtools

Copies of two `golang.org/x/tools` v0.54.0 analyzers (BSD-3-Clause, see
LICENSE), `go/analysis/passes/directive` and `go/analysis/passes/buildtag`,
with one change each: the Go files the build ignores come from the
`ignoredfiles` analyzer, which parses them once and in parallel, instead of
each analyzer parsing every one of them again in turn. On
`golang.org/x/sys/unix`, with hundreds of files for other platforms, the two
analyzers were most of the run (dev-cold on x/sys: 187ms before, 138ms
after).

The diagnostics are the same: directive still skips a file that does not
parse, and buildtag still stops at the first one. The documentation and URL
come from the upstream analyzers. `analyzerutil.ReadFile`, internal to
x/tools, is copied as `readFile`.

Update by copying the upstream files again and reapplying the change around
`ignoredfiles`.
