package linters

import "slices"

// fixable lists, by linter, the checks whose analyzers return suggested fixes
// with edits, and those that the engine makes fixes for. TestFixable compares
// it with the source of the analyzers.
var fixable = map[string][]string{
	"canonicalheader":          {"non-canonical-header"},
	"copyloopvar":              {"copied-loop-var"},
	"dupword":                  {"duplicate-word"},
	"embeddedstructfieldcheck": {"empty-line"},
	"err113":                   {"dynamic-error"},
	"errorlint":                {"errorf", "asserts", "comparison"},
	"exhaustruct_v5":           {"missing-struct-fields"},
	"exptostd":                 {"exp-to-std"},
	"fatcontext":               {"nested-context"},
	"ginkgolinter":             {"ginkgo-gomega-usage"},
	"golyze":                   {"unused-suppression"},
	"govet": {
		"assign", "composites", "fieldalignment", "findcall", "hostport", "inline", "printf",
		"sigchanyzer", "sortslice", "stringintconv", "timeformat", "unreachable",
	},
	"iface":    {"unused", "opaque", "unusedmethod"},
	"importas": {"import-alias"},
	"intrange": {"int-range"},
	"mirror":   {"mirror-method"},
	"modernize": {
		"any", "atomictypes", "embedlit", "errorsastype", "forvar", "importcomment", "mapsloop", "minmax",
		"newexpr", "plusbuild", "rangeint", "reflecttypeassert", "reflecttypefor", "slicesbackward",
		"slicesclip", "slicescontains", "slicessort", "stditerators", "stringsbuilder", "stringscut",
		"stringscutprefix", "stringsseq", "testingcontext", "unsafefuncs", "waitgroupgo",
	},
	"nakedret":    {"naked-return"},
	"nlreturn":    {"missing-newline"},
	"noinlineerr": {"inline-error"},
	"perfsprint":  {"faster-alternative"},
	"protogetter": {"use-getter"},
	"sloglint":    {"slog-style"},
	"staticcheck": {
		"QF1001", "QF1002", "QF1003", "QF1004", "QF1005", "QF1006", "QF1007", "QF1008", "QF1009", "QF1010",
		"QF1011", "QF1012",
		"S1001", "S1002", "S1003", "S1004", "S1005", "S1010", "S1011", "S1012", "S1016", "S1018", "S1021",
		"S1024", "S1025", "S1028", "S1030", "S1033", "S1034", "S1035", "S1036", "S1037", "S1039",
		"SA1004", "SA1006", "SA1008", "SA1012", "SA1013", "SA1016", "SA4013", "SA4026", "SA4029", "SA5004",
		"SA6005", "SA9002", "SA9004",
		"ST1013", "ST1017", "ST1018", "ST1023",
	},
	"tagalign": {"tag-alignment"},
	"testifylint": {
		"bool-compare", "compares", "contains", "empty", "encoded-compare", "equal-values", "error-is-as",
		"error-nil", "expected-actual", "formatter", "len", "negative-positive", "nil-compare", "regexp",
		"suite-broken-parallel", "suite-dont-use-pkg", "suite-extra-assert-call", "suite-thelper",
	},
	"usestdlibvars": {"stdlib-variable"},
	"usetesting":    {"testing-helper"},
	"whitespace":    {"unnecessary-newline"},
	"wsl":           {"whitespace"},
	"wsl_v5":        {"whitespace"},
}

// safeFixes lists, by linter, the checks whose fixes change nothing a program
// does, error texts included, and delete no comments but suppressions of
// nothing. Those of modernize are the ones `go fix` applies by default, which
// the Go team requires to be safe, but for slicesbackward: its loop reads an
// element before the body, which can change the slice.
var safeFixes = map[string][]string{
	"golyze": {"unused-suppression"},
	"modernize": {
		"any", "atomictypes", "embedlit", "errorsastype", "forvar", "mapsloop", "minmax", "newexpr",
		"plusbuild", "rangeint", "reflecttypefor", "slicescontains", "slicessort",
		"stditerators", "stringsbuilder", "stringscut", "stringscutprefix", "stringsseq", "testingcontext",
		"unsafefuncs", "waitgroupgo",
	},
	"nlreturn":   {"missing-newline"},
	"whitespace": {"unnecessary-newline"},
	"wsl":        {"whitespace"},
	"wsl_v5":     {"whitespace"},
}

// unsafeWith lists, by linter, the options that make the fixes of its safe
// checks unsafe when they are not at their defaults. whitespace's fix for them
// deletes a comment at the end of a function.
var unsafeWith = map[string][]string{
	"whitespace": {"multi-func", "multi-if"},
}

// SafeFixes reports whether the check's fixes are safe to apply unseen when it
// runs with these options, unless golyze.yaml says otherwise.
func (c *Check) SafeFixes(options map[string]any) bool {
	if c.FixSafe {
		return true
	}
	if !slices.Contains(safeFixes[c.Linter.Name], c.Name) {
		return false
	}
	unsafe := unsafeWith[c.Linter.Name]
	if len(unsafe) == 0 {
		return true
	}
	return !slices.ContainsFunc(c.Linter.Changed(map[string]map[string]any{c.Name: options}, c.Name), func(o Changed) bool {
		return slices.Contains(unsafe, o.Name)
	})
}
