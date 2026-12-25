package linters

import (
	"go/token"
	"path/filepath"

	"github.com/golangci/unconvert"
	"golang.org/x/tools/go/analysis"
)

func init() { register(unconvertLinter()) }

func unconvertLinter() *Linter {
	fastMath, safe := false, false
	unconvert.SetFastMath(fastMath)
	unconvert.SetSafe(safe)
	a := &analysis.Analyzer{
		Name: "unconvert",
		Doc:  "Remove unnecessary type conversions",
		Run: func(pass *analysis.Pass) (any, error) {
			written := unconvertPass(pass)
			for _, p := range unconvert.Run(written) {
				pass.Report(analysis.Diagnostic{Pos: lineColumn(written, p.Filename, p.Line, p.Column), Message: "unnecessary conversion"})
			}
			return nil, nil
		},
	}
	l := &Linter{Name: "unconvert", Reporter: true}
	l.Checks = []*Check{{Name: "unnecessary-conversion", Analyzer: a, Default: true, Doc: "Report type conversions that do not change the type."}}
	l.Declare = sameOptions(l, func() []Option {
		return []Option{option("fast-math", &fastMath), option("safe", &safe)}
	})
	l.Apply = func() error {
		unconvert.SetFastMath(fastMath)
		unconvert.SetSafe(safe)
		return nil
	}
	return l
}

// unconvertPass is the pass in which unconvert gives the written line and
// column of a conversion: those after //line directives, which the engine
// follows, can fit several places or another one, and miss the column. It has
// another name for the output of cgo in the go command's cache, where unconvert
// takes names that end in -d for files that only cgo has code in.
func unconvertPass(pass *analysis.Pass) *analysis.Pass {
	written := withoutLineDirectives(pass)
	named := map[*token.File]*token.File{}
	for _, f := range pass.Files {
		if tf := written.Fset.File(f.FileStart); hasLineDirective(f) && filepath.Ext(tf.Name()) != ".go" {
			c := token.NewFileSet().AddFile(tf.Name()+".cgo1.go", tf.Base(), tf.Size())
			c.SetLines(tf.Lines())
			named[tf] = c
		}
	}
	return withFiles(written, named)
}
