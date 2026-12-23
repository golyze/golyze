package pattern

import (
	"fmt"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"strings"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/passes/inspect"
	"golang.org/x/tools/go/ast/inspector"
	"golang.org/x/tools/imports"
)

// Run applies the rule to one Go source file and returns its messages.
// Code that does not type-check fully still runs: conditions on the parts
// without types do not hold.
func (r *Rule) Run(src string, opts map[string]any) ([]string, error) {
	if !strings.HasPrefix(strings.TrimSpace(src), "package ") {
		src = "package p\n\n" + src
	}
	// Examples name standard library packages without importing them.
	if fixed, err := imports.Process("example.go", []byte(src), &imports.Options{Comments: true, TabIndent: true, TabWidth: 8}); err == nil {
		src = string(fixed)
	}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "example.go", src, parser.ParseComments)
	if err != nil {
		return nil, err
	}
	info := &types.Info{
		Types: map[ast.Expr]types.TypeAndValue{}, Defs: map[*ast.Ident]types.Object{}, Uses: map[*ast.Ident]types.Object{},
		Selections: map[*ast.SelectorExpr]*types.Selection{}, Implicits: map[ast.Node]types.Object{}, Scopes: map[ast.Node]*types.Scope{},
	}
	conf := types.Config{Importer: importer.ForCompiler(fset, "source", nil), Error: func(error) {}}
	pkg, _ := conf.Check("p", fset, []*ast.File{f}, info)
	var msgs []string
	ins := inspector.New([]*ast.File{f})
	pass := &analysis.Pass{
		Analyzer:  &analysis.Analyzer{Name: "local/" + r.Name},
		Fset:      fset,
		Files:     []*ast.File{f},
		Pkg:       pkg,
		TypesInfo: info,
		ResultOf:  map[*analysis.Analyzer]any{inspect.Analyzer: ins, indexAnalyzer: newCallIndex(ins)},
		Report:    func(d analysis.Diagnostic) { msgs = append(msgs, d.Message) },
	}
	r.run(pass, opts)
	return msgs, nil
}

// Test runs the rule's examples: every invalid one must be reported and no
// valid one. A rule without both kinds fails, since a test that checks
// nothing passes silently.
func (r *Rule) Test() []error {
	opts, err := r.Resolve(nil)
	if err != nil {
		return []error{err}
	}
	var errs []error
	if len(r.Invalid) == 0 || len(r.Valid) == 0 {
		errs = append(errs, fmt.Errorf("local/%s: needs at least one invalid and one valid example", r.Name))
	}
	for i, ex := range r.Invalid {
		msgs, err := r.Run(ex, opts)
		switch {
		case err != nil:
			errs = append(errs, fmt.Errorf("local/%s: invalid[%d]: %v", r.Name, i, err))
		case len(msgs) == 0:
			errs = append(errs, fmt.Errorf("local/%s: invalid[%d] is not reported:\n%s", r.Name, i, indent(ex)))
		}
	}
	for i, ex := range r.Valid {
		msgs, err := r.Run(ex, opts)
		switch {
		case err != nil:
			errs = append(errs, fmt.Errorf("local/%s: valid[%d]: %v", r.Name, i, err))
		case len(msgs) > 0:
			errs = append(errs, fmt.Errorf("local/%s: valid[%d] is reported (%s):\n%s", r.Name, i, msgs[0], indent(ex)))
		}
	}
	return errs
}

func indent(s string) string {
	return "    " + strings.ReplaceAll(strings.TrimSpace(s), "\n", "\n    ")
}
