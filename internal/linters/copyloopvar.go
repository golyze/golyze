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
	l.Configure = func(opts map[string]map[string]any) error {
		for name, o := range opts {
			if err := g6FlagOptions("copyloopvar/"+name, a, o, map[string]string{"check-alias": "check-alias"}); err != nil {
				return err
			}
		}
		return nil
	}
	return l
}
