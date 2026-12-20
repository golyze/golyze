// Package qf1010 is a copy of honnef.co/go/tools/quickfix/qf1010 from v0.8.2
// (MIT, see ../LICENSE); see ../README.md for the changes.
package qf1010

import (
	"go/ast"
	"go/types"

	"github.com/wadackel/golyze/internal/third_party/staticcheck/match"
	"honnef.co/go/tools/analysis/code"
	"honnef.co/go/tools/analysis/edit"
	"honnef.co/go/tools/analysis/report"
	"honnef.co/go/tools/knowledge"
	"honnef.co/go/tools/pattern"
	upstream "honnef.co/go/tools/quickfix/qf1010"

	"golang.org/x/tools/go/analysis"
)

func init() { upstream.Analyzer.Run = run }

var byteSlicePrintingQ = pattern.MustParse(`
	(Or
		(CallExpr
			(Symbol (Or
				"fmt.Print"
				"fmt.Println"
				"fmt.Sprint"
				"fmt.Sprintln"
				"log.Fatal"
				"log.Fatalln"
				"log.Panic"
				"log.Panicln"
				"log.Print"
				"log.Println"
				"(*log.Logger).Fatal"
				"(*log.Logger).Fatalln"
				"(*log.Logger).Panic"
				"(*log.Logger).Panicln"
				"(*log.Logger).Print"
				"(*log.Logger).Println")) args)

		(CallExpr (Symbol (Or
			"fmt.Fprint"
			"fmt.Fprintln")) _:args))`)

var byteSlicePrintingR = pattern.MustParse(`(CallExpr (Ident "string") [arg])`)

func run(pass *analysis.Pass) (any, error) {
	// golyze: the names the pattern's symbols end in.
	printing := func(node ast.Node) bool {
		return match.CallTo(node, "Print", "Println", "Sprint", "Sprintln", "Fatal", "Fatalln", "Panic", "Panicln", "Fprint", "Fprintln")
	}
	for _, m := range match.Matches(pass, byteSlicePrintingQ, printing) {
		args := m.State["args"].([]ast.Expr)
		for _, arg := range args {
			if !code.IsOfStringConvertibleByteSlice(pass, arg) {
				continue
			}
			if types.Implements(pass.TypesInfo.TypeOf(arg), knowledge.Interfaces["fmt.Stringer"]) {
				continue
			}

			fix := edit.Fix("Convert argument to string", edit.ReplaceWithPattern(pass.Fset, arg, byteSlicePrintingR, pattern.State{"arg": arg}))
			report.Report(pass, arg, "could convert argument to string", report.Fixes(fix))
		}
	}
	return nil, nil
}
