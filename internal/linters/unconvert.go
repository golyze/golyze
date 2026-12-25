package linters

import (
	"go/ast"
	"go/token"
	"slices"
	"strings"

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
			for _, p := range unconvert.Run(unconvertPass(pass)) {
				pass.Report(analysis.Diagnostic{Pos: unconvertPos(pass, p), Message: "unnecessary conversion"})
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
// follows, can fit several places or another one. The output of cgo keeps its
// directives, which lead to the columns of the source.
func unconvertPass(pass *analysis.Pass) *analysis.Pass {
	written := *pass
	written.Files = slices.DeleteFunc(slices.Clone(pass.Files), func(f *ast.File) bool {
		name := pass.Fset.File(f.FileStart).Name()
		return !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, ".cgo1.go")
	})
	p := *pass
	p.Fset = withoutLineDirectives(&written).Fset
	return &p
}

// unconvertPos finds a position unconvert reports by line and column. In the
// output of cgo, the position follows //line directives, so it can name a file
// that is no token file of the pass.
func unconvertPos(pass *analysis.Pass, p token.Position) token.Pos {
	for _, f := range pass.Files {
		tf := pass.Fset.File(f.Pos())
		if tf == nil {
			continue
		}
		if tf.Name() == p.Filename && p.Line <= tf.LineCount() {
			return tf.LineStart(p.Line) + token.Pos(p.Column-1)
		}
	}
	for _, f := range pass.Files {
		tf := pass.Fset.File(f.Pos())
		if tf == nil || pass.Fset.PositionFor(f.Pos(), true).Filename == "" {
			continue
		}
		for l := 1; l <= tf.LineCount(); l++ {
			start := tf.LineStart(l)
			end := tf.Pos(tf.Size())
			if l < tf.LineCount() {
				end = tf.LineStart(l + 1)
			}
			for pos := start; pos < end; pos++ {
				if q := pass.Fset.PositionFor(pos, true); q.Filename == p.Filename && q.Line == p.Line && q.Column == p.Column {
					return pos
				}
			}
		}
	}
	return token.NoPos
}
