package linters

import (
	"fmt"
	"reflect"

	"golang.org/x/tools/go/analysis"
)

// splitBase wraps an upstream analyzer that reports for several checks in one
// pass. It returns the diagnostics as its result instead of reporting them,
// and splitView analyzers hand each check its own.
func splitBase(a *analysis.Analyzer) *analysis.Analyzer {
	return &analysis.Analyzer{
		Name:             a.Name + "_all",
		Doc:              a.Doc,
		Requires:         a.Requires,
		RunDespiteErrors: a.RunDespiteErrors,
		ResultType:       reflect.TypeFor[[]analysis.Diagnostic](),
		Run: func(pass *analysis.Pass) (any, error) {
			var out []analysis.Diagnostic
			p := *pass
			p.Analyzer = a
			p.Report = func(d analysis.Diagnostic) { out = append(out, d) }
			if _, err := a.Run(&p); err != nil {
				return nil, err
			}
			return out, nil
		},
	}
}

// splitView reports the diagnostics of base that keep accepts.
func splitView(base *analysis.Analyzer, name, doc string, keep func(analysis.Diagnostic) bool) *analysis.Analyzer {
	return &analysis.Analyzer{
		Name:     name,
		Doc:      doc,
		Requires: []*analysis.Analyzer{base},
		Run: func(pass *analysis.Pass) (any, error) {
			for _, d := range pass.ResultOf[base].([]analysis.Diagnostic) {
				if keep(d) {
					pass.Report(d)
				}
			}
			return nil, nil
		},
	}
}

// identityMessage is the Linter.Message of linters whose analyzers are split
// views: golangci-lint prints the upstream message as it is.
func identityMessage(_ *Check, msg string) string { return msg }

// checkOptions builds a Configure from the option variables of each check.
func checkOptions(linter string, perCheck map[string]map[string]any) func(map[string]map[string]any) error {
	return func(opts map[string]map[string]any) error {
		for name, o := range opts {
			dst, ok := perCheck[name]
			if !ok {
				return fmt.Errorf("%s/%s: takes no options", linter, name)
			}
			if err := setOptions(linter+"/"+name, o, dst); err != nil {
				return err
			}
		}
		return nil
	}
}

// setFlagOptions sets the analyzer's flags from options of its only check;
// flagOf maps an option key to its flag.
func setFlagOptions(a *analysis.Analyzer, linter string, opts map[string]map[string]any, flagOf map[string]string) error {
	for name, o := range opts {
		for k, v := range o {
			flag, ok := flagOf[k]
			if !ok {
				return unknownOption(k, "%s/%s: unknown option %q", linter, name, k)
			}
			b, err := boolOpt(v)
			if err != nil {
				return fmt.Errorf("%s/%s: option %q: %w", linter, name, k, err)
			}
			if err := a.Flags.Set(flag, boolString(b)); err != nil {
				return fmt.Errorf("%s/%s: option %q: %w", linter, name, k, err)
			}
		}
	}
	return nil
}
