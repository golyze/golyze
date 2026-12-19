package linters

import (
	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/passes/buildssa"
	"golang.org/x/tools/go/packages"
	"mvdan.cc/unparam/check"
)

func init() { register(unparamLinter()) }

func unparamLinter() *Linter {
	var checkExported bool
	a := &analysis.Analyzer{
		Name:     "unparam",
		Doc:      "Reports unused function parameters",
		Requires: []*analysis.Analyzer{buildssa.Analyzer},
		Run: func(pass *analysis.Pass) (any, error) {
			ssa := pass.ResultOf[buildssa.Analyzer].(*buildssa.SSA)
			c := &check.Checker{}
			c.CheckExportedFuncs(checkExported)
			c.Packages([]*packages.Package{{
				Fset: pass.Fset, Syntax: pass.Files, Types: pass.Pkg, TypesInfo: pass.TypesInfo,
			}})
			c.ProgramSSA(ssa.Pkg.Prog)
			issues, err := c.Check()
			if err != nil {
				return nil, err
			}
			for _, i := range issues {
				pass.Report(analysis.Diagnostic{Pos: i.Pos(), Message: i.Message()})
			}
			return nil, nil
		},
	}
	l := &Linter{Name: "unparam"}
	l.Checks = []*Check{{Name: "unused-param", Analyzer: a, Default: true}}
	l.Configure = func(opts map[string]map[string]any) error {
		for name, o := range opts {
			if err := setOptions("unparam/"+name, o, map[string]any{"check-exported": &checkExported}); err != nil {
				return err
			}
		}
		return nil
	}
	return l
}
