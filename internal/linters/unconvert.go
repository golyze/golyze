package linters

import (
	"github.com/golangci/unconvert"
	"go/token"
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
			for _, p := range unconvert.Run(pass) {
				pass.Report(analysis.Diagnostic{Pos: unconvertPos(pass, p), Message: "unnecessary conversion"})
			}
			return nil, nil
		},
	}
	l := &Linter{Name: "unconvert", Reporter: true}
	l.Checks = []*Check{{Name: "unnecessary-conversion", Analyzer: a, Default: true, Doc: "Report type conversions that do not change the type."}}
	l.Configure = func(opts map[string]map[string]any) error {
		for name, o := range opts {
			if err := setOptions("unconvert/"+name, o, map[string]any{"fast-math": &fastMath, "safe": &safe}); err != nil {
				return err
			}
		}
		unconvert.SetFastMath(fastMath)
		unconvert.SetSafe(safe)
		return nil
	}
	return l
}

// unconvertPos finds a position unconvert reports by line and column. The
// position follows //line directives, which cgo's generated files carry, so
// it can name a file that is no token file of the pass.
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
