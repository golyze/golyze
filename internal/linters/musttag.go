package linters

import (
	"fmt"
	"sync"

	"go-simpler.org/musttag"
	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/passes/inspect"
)

func init() { register(musttagLinter()) }

func musttagLinter() *Linter {
	var funcs []musttag.Func
	var once sync.Once
	var inst *analysis.Analyzer
	// The upstream analyzer takes its functions when it is created, which is
	// after the options are applied.
	a := &analysis.Analyzer{
		Name:     "musttag",
		Doc:      "enforce field tags in (un)marshaled structs",
		Requires: []*analysis.Analyzer{inspect.Analyzer},
		Run: func(pass *analysis.Pass) (any, error) {
			once.Do(func() { inst = musttag.New(funcs...) })
			return inst.Run(pass)
		},
	}
	l := &Linter{Name: "musttag", Checks: []*Check{{Name: "missing-tag", Analyzer: a, Default: true}}}
	l.Configure = func(opts map[string]map[string]any) error {
		for name, o := range opts {
			for k, v := range o {
				if k != "functions" {
					return unknownOption(k, "musttag/%s: unknown option %q", name, k)
				}
				list, ok := v.([]any)
				if !ok {
					return fmt.Errorf("musttag/%s: option %q: want a list", name, k)
				}
				for i, e := range list {
					m, ok := e.(map[string]any)
					if !ok {
						return fmt.Errorf("musttag/%s: option %q: entry %d: want a map", name, k, i)
					}
					var fn musttag.Func
					dst := map[string]any{"name": &fn.Name, "tag": &fn.Tag, "arg-pos": &fn.ArgPos}
					if err := setOptions(fmt.Sprintf("musttag/%s: functions[%d]", name, i), m, dst); err != nil {
						return err
					}
					funcs = append(funcs, fn)
				}
			}
		}
		return nil
	}
	return l
}
