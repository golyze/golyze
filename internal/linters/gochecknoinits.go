package linters

import (
	"go/ast"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/passes/inspect"
	"golang.org/x/tools/go/ast/inspector"
)

func init() { register(gochecknoinitsLinter()) }

var gochecknoinitsAnalyzer = &analysis.Analyzer{
	Name:     "gochecknoinits",
	Doc:      "Checks that no init functions are present in Go code",
	Requires: []*analysis.Analyzer{inspect.Analyzer},
	Run: func(pass *analysis.Pass) (any, error) {
		insp := pass.ResultOf[inspect.Analyzer].(*inspector.Inspector)
		for n := range insp.PreorderSeq((*ast.FuncDecl)(nil)) {
			fd := n.(*ast.FuncDecl)
			if fd.Name.Name == "init" && fd.Recv.NumFields() == 0 {
				pass.Reportf(fd.Pos(), "don't use %#q function", fd.Name.Name)
			}
		}
		return nil, nil
	},
}

func gochecknoinitsLinter() *Linter {
	l := &Linter{Name: "gochecknoinits"}
	l.Checks = []*Check{{Name: "init-function", Analyzer: gochecknoinitsAnalyzer, Default: true, Doc: "Report init functions."}}
	return l
}
