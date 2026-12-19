package linters

import (
	"go/ast"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/passes/inspect"
	"golang.org/x/tools/go/ast/inspector"
)

func init() { register(dogsledLinter()) }

var dogsledMaxBlanks = 2

var dogsledAnalyzer = &analysis.Analyzer{
	Name:     "dogsled",
	Doc:      "Checks assignments with too many blank identifiers (e.g. x, _, _, _, := f())",
	Requires: []*analysis.Analyzer{inspect.Analyzer},
	Run: func(pass *analysis.Pass) (any, error) {
		insp := pass.ResultOf[inspect.Analyzer].(*inspector.Inspector)
		for n := range insp.PreorderSeq((*ast.FuncDecl)(nil)) {
			fd := n.(*ast.FuncDecl)
			if fd.Body == nil {
				continue
			}
			for _, stmt := range fd.Body.List {
				assign, ok := stmt.(*ast.AssignStmt)
				if !ok {
					continue
				}
				blanks := 0
				for _, lhs := range assign.Lhs {
					if id, ok := lhs.(*ast.Ident); ok && id.Name == "_" {
						blanks++
					}
				}
				if blanks > dogsledMaxBlanks {
					pass.Reportf(assign.Pos(), "declaration has %v blank identifiers", blanks)
				}
			}
		}
		return nil, nil
	},
}

func dogsledLinter() *Linter {
	l := &Linter{Name: "dogsled"}
	l.Checks = []*Check{{Name: "blank-identifiers", Analyzer: dogsledAnalyzer, Default: true, Doc: "Report assignments with too many blank identifiers."}}
	l.Configure = func(opts map[string]map[string]any) error {
		return textCheckOptions(l, opts, map[string]map[string]any{"blank-identifiers": {"max-blank-identifiers": &dogsledMaxBlanks}})
	}
	return l
}
