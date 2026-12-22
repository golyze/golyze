package linters

import (
	"github.com/karamaru-alpha/copyloopvar"
)

func init() { register(copyloopvarLinter()) }

func copyloopvarLinter() *Linter {
	a := copyloopvar.NewAnalyzer()
	g6GoAtLeast122(a)
	g6SetFlags(a, map[string]any{"check-alias": false})
	l := &Linter{Name: "copyloopvar"}
	l.Checks = []*Check{{Name: "copied-loop-var", Analyzer: a, Default: true}}
	l.Declare = sameOptions(l, func() []Option {
		return boolFlagOptions(&a.Flags, map[string]string{"check-alias": "check-alias"})
	})
	return l
}
