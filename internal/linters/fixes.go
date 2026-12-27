package linters

import "slices"

// fixable lists, by linter, the checks whose analyzers return suggested fixes
// with edits, and those that the engine makes fixes for. TestFixable compares
// it with the source of the analyzers.
var fixable = map[string][]string{
	"exptostd": {"exp-to-std"},
	"golyze":   {"unused-suppression"},
	"govet": {
		"assign", "composites", "fieldalignment", "findcall", "hostport", "inline", "printf",
		"sigchanyzer", "sortslice", "stringintconv", "timeformat", "unreachable",
	},
	"modernize": {
		"any", "atomictypes", "embedlit", "errorsastype", "forvar", "importcomment", "mapsloop", "minmax",
		"newexpr", "plusbuild", "rangeint", "reflecttypeassert", "reflecttypefor", "slicesbackward",
		"slicesclip", "slicescontains", "slicessort", "stditerators", "stringsbuilder", "stringscut",
		"stringscutprefix", "stringsseq", "testingcontext", "unsafefuncs", "waitgroupgo",
	},
	"staticcheck": {
		"QF1001", "QF1002", "QF1003", "QF1004", "QF1005", "QF1006", "QF1007", "QF1008", "QF1009", "QF1010",
		"QF1011", "QF1012",
		"S1001", "S1002", "S1003", "S1004", "S1005", "S1010", "S1011", "S1012", "S1016", "S1018", "S1021",
		"S1024", "S1025", "S1028", "S1030", "S1033", "S1034", "S1035", "S1036", "S1037", "S1039",
		"SA1004", "SA1006", "SA1008", "SA1012", "SA1013", "SA1016", "SA4013", "SA4026", "SA4029", "SA5004",
		"SA6005", "SA9002", "SA9004",
		"ST1013", "ST1017", "ST1018", "ST1023",
	},
}

// safeFixes lists, by linter, the checks whose fixes apply without a look.
// Those of modernize are the ones `go fix` applies by default, but for those
// known to change a result, output or what `go vet` reports in code that
// nobody wrote to show it, and for slicesbackward, whose loop reads an element
// before the body, which can change the slice. The fix of golyze deletes only
// suppressions of nothing.
var safeFixes = map[string][]string{
	"golyze": {"unused-suppression"},
	"modernize": {
		"any", "embedlit", "errorsastype", "forvar", "mapsloop", "minmax", "newexpr", "plusbuild",
		"rangeint", "reflecttypefor", "slicescontains", "slicessort", "stditerators", "stringsbuilder",
		"stringscut", "stringscutprefix", "stringsseq", "testingcontext", "unsafefuncs",
	},
}

// SafeFixes reports whether the check's fixes are safe to apply unseen, unless
// .golyze.yaml says otherwise.
func (c *Check) SafeFixes() bool {
	return slices.Contains(safeFixes[c.Linter.Name], c.Name)
}
