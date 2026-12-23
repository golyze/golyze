package linters

import (
	"github.com/kkHAIKE/contextcheck"
	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/passes/ctrlflow"
	"golang.org/x/tools/go/analysis/passes/inspect"
)

func init() { register(contextcheckLinter()) }

func contextcheckLinter() *Linter {
	a := contextcheck.NewAnalyzer(contextcheck.Configuration{})
	// golangci-lint adds these requirements for the SSA builder's sake.
	a.Requires = append(a.Requires, ctrlflow.Analyzer, inspect.Analyzer)
	run := contextcheck.NewRun(nil, false)
	// golangci-lint limits the analysis to the repositories of the loaded
	// packages. The driver does not tell a pass whether its package is a
	// root, but a package of a module with a version came from the module
	// cache, and a standard library package has no module.
	a.Run = func(pass *analysis.Pass) (any, error) {
		if pass.Module.Path == "" || pass.Module.Version != "" {
			return nil, nil
		}
		return run(pass)
	}
	readsComments("contextcheck", a)
	return &Linter{
		Name:   "contextcheck",
		Checks: []*Check{{Name: "non-inherited-context", Analyzer: a, Default: true, Doc: "Report functions that use a non-inherited context."}},
	}
}
