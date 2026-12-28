package linters

import "slices"

const (
	everywhere   = true
	outsideTests = false
)

// recommended has the rules of `golyze:recommended`, and whether each is on in
// test files too. "What golyze:recommended holds" in docs/design.md says how they
// are chosen. That a linter is on by default somewhere else is no reason.
var recommended = map[string]bool{
	"golyze/foreign-suppression": everywhere,
	"golyze/json-trailing-input": everywhere,
	"golyze/scanner-err-in-loop": everywhere,
	"golyze/suppression-reason":  everywhere,
	"govet/appends":              everywhere,
	"govet/asmdecl":              everywhere,
	"govet/assign":               everywhere,
	"govet/cgocall":              everywhere,
	"govet/defers":               everywhere,
	"govet/framepointer":         everywhere,
	"govet/httpresponse":         everywhere,
	"govet/sigchanyzer":          everywhere,
	"govet/sortslice":            everywhere,
	"govet/unmarshal":            everywhere,
	"staticcheck/SA1000":         outsideTests,
	"staticcheck/SA1001":         everywhere,
	"staticcheck/SA1002":         everywhere,
	"staticcheck/SA1004":         everywhere,
	"staticcheck/SA1005":         everywhere,
	"staticcheck/SA1007":         everywhere,
	"staticcheck/SA1010":         everywhere,
	"staticcheck/SA1011":         outsideTests,
	"staticcheck/SA1013":         everywhere,
	"staticcheck/SA1016":         everywhere,
	"staticcheck/SA1018":         everywhere,
	"staticcheck/SA1020":         everywhere,
	"staticcheck/SA1023":         everywhere,
	"staticcheck/SA1025":         everywhere,
	"staticcheck/SA1030":         outsideTests,
	"staticcheck/SA1031":         everywhere,
	"staticcheck/SA2003":         everywhere,
	"staticcheck/SA3001":         everywhere,
	"staticcheck/SA4005":         everywhere,
	"staticcheck/SA4008":         everywhere,
	"staticcheck/SA4012":         outsideTests,
	"staticcheck/SA4013":         everywhere,
	"staticcheck/SA4014":         everywhere,
	"staticcheck/SA4015":         everywhere,
	"staticcheck/SA4017":         outsideTests,
	"staticcheck/SA4020":         everywhere,
	"staticcheck/SA4022":         everywhere,
	"staticcheck/SA4024":         everywhere,
	"staticcheck/SA4027":         everywhere,
	"staticcheck/SA4028":         outsideTests,
	"staticcheck/SA4029":         everywhere,
	"staticcheck/SA4030":         everywhere,
	"staticcheck/SA5000":         everywhere,
	"staticcheck/SA5003":         everywhere,
	"staticcheck/SA5005":         everywhere,
	"staticcheck/SA5007":         everywhere,
	"staticcheck/SA9008":         everywhere,
	"staticcheck/SA9010":         everywhere,
}

// modern has the rules of `golyze:modern`: those of `go fix` in the Go release
// that golyze is built with, as the golang.org/x/tools in go.mod has them. Each is on
// in test files too.
var modern = []string{
	"govet/hostport",
	"govet/inline",
	"modernize/any",
	"modernize/atomictypes",
	"modernize/embedlit",
	"modernize/errorsastype",
	"modernize/forvar",
	"modernize/mapsloop",
	"modernize/minmax",
	"modernize/newexpr",
	"modernize/plusbuild",
	"modernize/rangeint",
	"modernize/reflecttypefor",
	"modernize/slicesbackward",
	"modernize/slicescontains",
	"modernize/slicessort",
	"modernize/stditerators",
	"modernize/stringsbuilder",
	"modernize/stringscut",
	"modernize/stringscutprefix",
	"modernize/stringsseq",
	"modernize/testingcontext",
	"modernize/unsafefuncs",
	"modernize/waitgroupgo",
}

// Recommended reports whether the check is in `golyze:recommended`.
func (c *Check) Recommended() bool {
	_, ok := recommended[c.ID()]
	return ok
}

// RecommendedInTests reports whether `golyze:recommended` has the check on in test
// files too.
func (c *Check) RecommendedInTests() bool { return recommended[c.ID()] }

// Modern reports whether the check is in `golyze:modern`.
func (c *Check) Modern() bool { return slices.Contains(modern, c.ID()) }
