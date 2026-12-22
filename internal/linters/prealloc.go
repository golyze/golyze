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
	l.Declare = sameOptions(l, func() []Option {
		return []Option{option("simple", &o.simple), option("range-loops", &o.rangeLoops), option("for-loops", &o.forLoops)}
	})
	return l
}
