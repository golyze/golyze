package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"

	"github.com/golyze/golyze/internal/cachetest"
)

// goRulesTree has a Go rule that uses a fact, a package of its module and
// an embedded file. Its module needs the version of x/tools that golyze has.
func goRulesTree(source string) (tree, error) {
	mod, err := os.ReadFile(filepath.Join(source, "go.mod"))
	if err != nil {
		return tree{}, err
	}
	sum, err := os.ReadFile(filepath.Join(source, "go.sum"))
	if err != nil {
		return tree{}, err
	}
	tools := regexp.MustCompile(`(?m)^\s*(golang\.org/x/tools v\S+)`).FindSubmatch(mod)
	if tools == nil {
		return tree{}, fmt.Errorf("no golang.org/x/tools in the go.mod of %s", source)
	}
	const rule = `package rules

import (
	_ "embed"
	"go/ast"
	"go/types"

	"example.com/m/rules/names"
	"golang.org/x/tools/go/analysis"
)

//go:embed message.txt
var message string

type old struct{}

func (*old) AFact() {}

var Analyzers = []*analysis.Analyzer{{Name: "old", Doc: "old", FactTypes: []analysis.Fact{new(old)}, Run: func(pass *analysis.Pass) (any, error) {
	for _, f := range pass.Files {
		ast.Inspect(f, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.FuncDecl:
				if names.Old(n.Name.Name) {
					pass.ExportObjectFact(pass.TypesInfo.Defs[n.Name], new(old))
				}
			case *ast.Ident:
				if fn, ok := pass.TypesInfo.Uses[n].(*types.Func); ok && pass.ImportObjectFact(fn, new(old)) {
					pass.Reportf(n.Pos(), "%s", message)
				}
			}
			return true
		})
	}
	return nil, nil
}}}
`
	return tree{name: "go rules", goRules: true, config: "rules:\n  local/old: error\n", files: cachetest.Files{
		"m/go.mod": "module example.com/m\n\ngo 1.27\n",
		"m/a/a.go": "package a\n\nfunc OldF() {}\n\nfunc F() {}\n",
		"m/b/b.go": "package b\n\nimport \"example.com/m/a\"\n\nfunc G() { a.OldF() }\n",

		"m/.golyze/rules/go.mod":         "module example.com/m/rules\n\ngo 1.27\n\nrequire " + string(tools[1]) + "\n",
		"m/.golyze/rules/go.sum":         string(sum),
		"m/.golyze/rules/rules.go":       rule,
		"m/.golyze/rules/message.txt":    "old 1",
		"m/.golyze/rules/names/names.go": "package names\n\nimport \"strings\"\n\nfunc Old(name string) bool { return strings.HasPrefix(name, \"Old\") }\n",
	}}, nil
}
