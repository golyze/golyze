package linters

import (
	"github.com/ckaznocha/intrange"
)

func init() { register(intrangeLinter()) }

func intrangeLinter() *Linter {
	a := *intrange.Analyzer
	g6GoAtLeast122(&a)
	l := &Linter{Name: "intrange"}
	l.Checks = []*Check{{Name: "int-range", Analyzer: &a, Default: true}}
	return l
}
