package linters

import (
	"go/ast"
	"go/token"
	"slices"
	"strings"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/passes/inspect"
	"golang.org/x/tools/go/analysis/passes/shadow"
	"golang.org/x/tools/go/ast/inspector"
	"honnef.co/go/tools/staticcheck/sa1019"
)

// The options in this file have no counterpart in golangci-lint: they name
// the code whose findings to leave out, where golangci-lint matches messages
// with regular expressions.

// ignoreOption adds to an upstream analyzer an option that lists what not to
// report. ignored tells whether an entry of the list covers a diagnostic.
func ignoreOption(name string, a *analysis.Analyzer, ignored func(list []string, pass *analysis.Pass, d analysis.Diagnostic) bool) Option {
	var list []string
	run := a.Run
	a.Run = func(pass *analysis.Pass) (any, error) {
		if len(list) == 0 {
			return run(pass)
		}
		p := *pass
		p.Report = func(d analysis.Diagnostic) {
			if !ignored(list, pass, d) {
				pass.Report(d)
			}
		}
		return run(&p)
	}
	return option(name, &list)
}

// ignoreSymbols leaves out deprecated symbols and packages by the names that
// SA1019's messages give them.
var ignoreSymbols = ignoreOption("ignore-symbols", sa1019.Analyzer, func(list []string, _ *analysis.Pass, d analysis.Diagnostic) bool {
	name, _, _ := strings.Cut(d.Message, " is deprecated: ")
	name, _, _ = strings.Cut(name, " has been deprecated since ")
	return slices.ContainsFunc(list, func(entry string) bool { return NamesSymbol(entry, name) })
})

// NamesSymbol reports whether an entry of SA1019's ignore-symbols covers a
// name in its messages: the entry is the name, or the import path of the
// package that a symbol belongs to, as in example.com/p for example.com/p.F
// and (*example.com/p.T).M.
func NamesSymbol(entry, name string) bool {
	if entry == name {
		return true
	}
	symbol, ok := strings.CutPrefix(strings.TrimLeft(name, "(*"), entry+".")
	if !ok {
		return false
	}
	// Otherwise, entry can be only the start of the import path, as
	// gopkg.in/yaml is of gopkg.in/yaml.v3.
	symbol, _, _ = strings.Cut(symbol, ")")
	symbol, _, _ = strings.Cut(symbol, "[")
	if strings.ContainsAny(symbol, "./") {
		return false
	}
	return token.IsExported(symbol) || strings.HasPrefix(name, "(")
}

// ignoreNames leaves out the variables with these names.
var ignoreNames = ignoreOption("ignore-names", shadow.Analyzer, func(list []string, pass *analysis.Pass, d analysis.Diagnostic) bool {
	in := pass.ResultOf[inspect.Analyzer].(*inspector.Inspector)
	c, ok := in.Root().FindByPos(d.Pos, d.End)
	if !ok {
		return false
	}
	id, ok := c.Node().(*ast.Ident)
	return ok && slices.Contains(list, id.Name)
})
