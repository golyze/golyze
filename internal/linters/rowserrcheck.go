package linters

import (
	"github.com/golangci/rowserrcheck/passes/rowserr"
)

func init() { register(rowserrcheckLinter()) }

func rowserrcheckLinter() *Linter {
	a := rowserr.NewAnalyzer()
	l := &Linter{Name: "rowserrcheck"}
	l.Checks = []*Check{{Name: "unchecked-rows-err", Analyzer: a, Default: true}}
	l.Configure = func(opts map[string]map[string]any) error {
		for name, o := range opts {
			var pkgs []string
			if err := setOptions("rowserrcheck/"+name, o, map[string]any{"packages": &pkgs}); err != nil {
				return err
			}
			a.Run = rowserr.NewRun(pkgs...)
		}
		return nil
	}
	return l
}
