# xtools

Copies of two `golang.org/x/tools` v0.54.0 analyzers (BSD-3-Clause, see
LICENSE), `go/analysis/passes/directive` and `go/analysis/passes/buildtag`,
with two changes each. The Go files the build ignores come from the
`ignoredfiles` analyzer, which parses them once and in parallel, instead of
each analyzer parsing every one of them again in turn. On
`golang.org/x/sys/unix`, with hundreds of files for other platforms, the two
analyzers were most of the run (dev-cold on x/sys: 187ms before, 138ms
after).

The diagnostics are the same: directive still skips a file that does not
parse, and buildtag still stops at the first one. The documentation and URL
come from the upstream analyzers.

Both also read a file that is not Go source only as far as they look into
it: the `header` package reads up to the line where their loops stop
(`headerEnd` in each, which follows those loops), instead of reading the
whole file and computing all its lines. go-sqlite3's package holds a
9.8MB C file of which they read the license comment (33ms each before).
`TestHeaderEnd` checks that the start gets the diagnostics the whole file
gets, on examples and, with `GOLYZE_HEADER_CORPUS`, on every C, C++,
assembly, Objective-C, Fortran and SWIG file of a directory tree.

Update by copying the upstream files again and reapplying the changes around
`ignoredfiles` and `header`.
