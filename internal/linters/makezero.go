package linters

import (
	"fmt"

	"github.com/ashanbrown/makezero/v2/makezero"
	"golang.org/x/tools/go/analysis"
)

func init() { register(makezeroLinter()) }

func makezeroLinter() *Linter {
	var always bool
	a := &analysis.Analyzer{
		Name: "makezero",
		Doc:  "Find slice declarations with non-zero initial length",
		Run: func(pass *analysis.Pass) (any, error) {
			zero := makezero.NewLinter(always)
			for _, file := range pass.Files {
				hints, err := zero.Run(pass.Fset, pass.TypesInfo, file)
				if err != nil {
					return nil, fmt.Errorf("makezero linter failed on file %q: %w", file.Name.String(), err)
				}
				for _, hint := range hints {
					pass.Report(analysis.Diagnostic{Pos: hint.Pos(), Message: hint.Details()})
				}
			}
			return nil, nil
		},
	}
	readsComments("makezero", a)
	l := &Linter{Name: "makezero"}
	l.Checks = []*Check{{Name: "non-zero-length-append", Analyzer: a, Default: true}}
	l.Declare = sameOptions(l, func() []Option { return []Option{option("always", &always)} })
	return l
}
