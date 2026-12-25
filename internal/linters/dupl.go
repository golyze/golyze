package linters

import (
	"fmt"
	"go/token"
	"path/filepath"

	duplAPI "github.com/golangci/dupl/lib"
	"golang.org/x/tools/go/analysis"
)

func init() { register(duplLinter()) }

func duplLinter() *Linter {
	threshold := 150
	a := &analysis.Analyzer{
		Name: "dupl",
		Doc:  "Detects duplicate fragments of code.",
		Run: func(pass *analysis.Pass) (any, error) {
			pass = onDisk(pass)
			var names []string
			byName := map[string]*duplFile{}
			for _, f := range pass.Files {
				if pos, ok := cxGoFilePosition(pass, f); ok {
					names = append(names, pos.Filename)
					byName[pos.Filename] = &duplFile{f: pass.Fset.File(f.Pos()), nonAdj: pass.Fset.PositionFor(f.Pos(), false).Line, adj: pos.Line}
				}
			}
			issues, err := duplAPI.Run(names, threshold)
			if err != nil {
				return nil, err
			}
			root := moduleRoot(pass)
			for _, i := range issues {
				tf := byName[i.From.Filename()]
				// dupl puts the right side of an assignment before the left one,
				// so a fragment across both ends before it starts and gets line
				// 0. Low thresholds match such fragments.
				if tf == nil || i.From.LineStart() == 0 || i.To.LineStart() == 0 {
					continue
				}
				to := original(i.To.Filename())
				if !filepath.IsAbs(to) {
					to = filepath.Join(root, to)
				}
				rel, err := filepath.Rel(root, Place(to))
				if err != nil {
					return nil, err
				}
				dupl := fmt.Sprintf("%s:%d-%d", rel, i.To.LineStart(), i.To.LineEnd())
				pass.Report(analysis.Diagnostic{
					Pos: tf.f.LineStart(i.From.LineStart() + tf.nonAdj - tf.adj),
					Message: fmt.Sprintf("%d-%d lines are duplicate of %s",
						i.From.LineStart(), i.From.LineEnd(), cxFormatCode(dupl)),
				})
			}
			return nil, nil
		},
	}
	l := &Linter{Name: "dupl", Reporter: true}
	l.Checks = []*Check{{Name: "duplicate-code", Analyzer: a, Default: true, Doc: "Report code fragments duplicated across the package."}}
	l.Declare = sameOptions(l, func() []Option { return []Option{checkedOption(option("threshold", &threshold), atLeast(1))} })
	return l
}

// duplFile maps the line numbers dupl reports, which follow //line
// directives, back to lines of the token file.
type duplFile struct {
	f           *token.File
	nonAdj, adj int
}
