// Package readers tells an analyzer which others read its result, so that it can leave
// out what none of them needs.
package readers

import "golang.org/x/tools/go/analysis"

// List has the analyzers of a run on one package that require another, directly or not.
type List []*analysis.Analyzer

var wanted = map[*analysis.Analyzer]bool{}

// Want has the driver tell a who reads its result. It is for init functions.
func Want(a *analysis.Analyzer) { wanted[a] = true }

// Wanted reports whether a asked with Want.
func Wanted(a *analysis.Analyzer) bool { return wanted[a] }

// Tell adds the readers to what a pass of a gets, under a itself, which cannot require
// its own result.
func Tell(resultOf map[*analysis.Analyzer]any, a *analysis.Analyzer, l List) { resultOf[a] = l }

// Of returns the readers of the pass's result. known is false under a driver that does
// not tell: anything can be read then.
func Of(pass *analysis.Pass) (l List, known bool) {
	l, known = pass.ResultOf[pass.Analyzer].(List)
	return l, known
}
