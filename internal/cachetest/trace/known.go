package main

import "strings"

// known are the differences that golyze is known to have. A difference that is not
// here fails the command, and so does one of these that is gone.
var known = []struct{ tree, change, step, why string }{
	{"cgo", "/stddef.h", "after it", headers},
	{"pkg-config", "/stddef.h", "after it", headers},
	{"pkg-config", "/stdc-predef.h", "after it", headers},
	{"cgo", "forbid ", "after it", forbidden},
	{"pkg-config", "forbid ", "after it", forbidden},
	{"links", "replace by a directory gen/there.go", "after taking it back", "a link that leads to a directory is not among the Go files that golyze watches"},
	{"module", "empty m/a/a.go", "after it", "an importer of an importer of a package without a package clause gets one more error"},
}

const (
	headers   = "a header that comes to be found before the one that was: see docs/design.md"
	forbidden = "golyze does not notice that a C header lost its permissions"
)

// knownAs returns the number of the entry of known for a change, or -1.
func knownAs(tree, change, step string) int {
	for i, k := range known {
		if k.tree == tree && k.step == step && strings.Contains(change, k.change) {
			return i
		}
	}
	return -1
}
