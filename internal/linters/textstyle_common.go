package linters

import (
	"fmt"
	"go/ast"
	"go/token"
	"path/filepath"

	"golang.org/x/tools/go/analysis"
)

// goSourceFile reports whether a file's position, with //line directives
// applied but falling back to the real file for non-Go targets (cgo), is a
// Go file; golangci-lint skips the others in these linters.
func goSourceFile(pass *analysis.Pass, f *ast.File) (token.Position, bool) {
	pos := pass.Fset.PositionFor(f.Pos(), true)
	if filepath.Ext(pos.Filename) != ".go" {
		pos = pass.Fset.PositionFor(f.Pos(), false)
	}
	return pos, filepath.Ext(pos.Filename) == ".go"
}

// endOfLine is the position of the end of a 1-based line, which is the end
// of the file for a last line without a newline.
func endOfLine(f *token.File, line int) token.Pos {
	if line >= f.LineCount() {
		return f.Pos(f.Size())
	}
	return f.LineStart(line+1) - 1
}

// textFlagOptions applies each option as a flag of the check's analyzer, which
// is how these analyzers take their settings.
func textFlagOptions(l *Linter, opts map[string]map[string]any) error {
	for name, o := range opts {
		c := findCheck(l, name)
		if c == nil {
			return fmt.Errorf("%s: unknown check %q", l.Name, name)
		}
		for k, v := range o {
			if c.Analyzer.Flags.Lookup(k) == nil {
				return unknownOption(k, "%s: unknown option %q", c.ID(), k)
			}
			if err := c.Analyzer.Flags.Set(k, flagValue(v)); err != nil {
				return fmt.Errorf("%s: option %q: %w", c.ID(), k, err)
			}
		}
	}
	return nil
}

// textCheckOptions runs setOptions for each check's options with the variables
// that check owns; checks absent from vars take no options.
func textCheckOptions(l *Linter, opts map[string]map[string]any, vars map[string]map[string]any) error {
	for name, o := range opts {
		if findCheck(l, name) == nil {
			return fmt.Errorf("%s: unknown check %q", l.Name, name)
		}
		if err := setOptions(l.Name+"/"+name, o, vars[name]); err != nil {
			return err
		}
	}
	return nil
}
