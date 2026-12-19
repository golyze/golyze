package linters

import (
	"github.com/alexkohler/prealloc/pkg"
	"golang.org/x/tools/go/analysis"
)

func init() { register(preallocLinter()) }

type preallocSettings struct{ simple, rangeLoops, forLoops bool }

func preallocLinter() *Linter {
	o := preallocSettings{simple: true, rangeLoops: true}
	a := &analysis.Analyzer{
		Name: "prealloc",
		Doc:  "Find slice declarations that could potentially be pre-allocated",
		Run: func(pass *analysis.Pass) (any, error) {
			pkg.Check(pass, o.simple, o.rangeLoops, o.forLoops)
			return nil, nil
		},
	}
	l := &Linter{Name: "prealloc"}
	l.Checks = []*Check{{Name: "slice-prealloc", Analyzer: a, Default: true}}
	l.Configure = func(opts map[string]map[string]any) error {
		for name, c := range opts {
			err := setOptions("prealloc/"+name, c, map[string]any{
				"simple": &o.simple, "range-loops": &o.rangeLoops, "for-loops": &o.forLoops,
			})
			if err != nil {
				return err
			}
		}
		return nil
	}
	return l
}
