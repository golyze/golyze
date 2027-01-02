// Package initgc keeps the collector off while the packages of golyze initialize, which
// takes most of the time of a run that has nothing to check. They allocate a few
// megabytes, and a run collects nothing below a far higher limit afterwards (see
// package memory).
//
// Go initializes a package as soon as those that it imports are ready, in the order of
// the import paths. This one imports next to nothing, and its path sorts before
// golang.org/x/tools, whose packages allocate the most.
package initgc

import "runtime/debug"

var before = debug.SetGCPercent(-1)

// End sets the collector as the user has it, for a process that golyze does not tune.
func End() { debug.SetGCPercent(before) }
