package linters

import "golang.org/x/tools/go/analysis"

// withModule gives the analyzer an empty module for a package without one, in
// GOPATH mode, as the drivers of x/tools do. Analyzers that were only tried with
// those fail or crash without it. The others keep the nil that
// analysis.Pass.Module allows, which some take for GOPATH mode.
func withModule(a *analysis.Analyzer) *analysis.Analyzer {
	run := a.Run
	a.Run = func(pass *analysis.Pass) (any, error) {
		if pass.Module == nil {
			p := *pass
			p.Module = &analysis.Module{}
			pass = &p
		}
		return run(pass)
	}
	return a
}
