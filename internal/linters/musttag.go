package linters

import (
	"fmt"

	"go-simpler.org/musttag"
	"golang.org/x/tools/go/analysis"
)

func init() { register(musttagLinter()) }

func musttagLinter() *Linter {
	var funcs []musttag.Func
	d := newDelegate("musttag", nil, func() (*analysis.Analyzer, error) { return withModule(musttag.New(funcs...)), nil })
	l := &Linter{Name: "musttag", Checks: []*Check{{Name: "missing-tag", Analyzer: d.Analyzer, Default: true}}}
	l.Declare = sameOptions(l, func() []Option {
		return []Option{parsedOption("functions", ListType, []any{}, &funcs, musttagFuncs)}
	})
	l.Apply = d.rebuild
	return l
}

// musttagFuncs reads the `functions` option: a list of name, tag and arg-pos
// entries.
func musttagFuncs(v any) ([]musttag.Func, error) {
	list, err := listOpt(v)
	if err != nil {
		return nil, err
	}
	var out []musttag.Func
	for i, e := range list {
		m, err := mapOpt(e)
		if err != nil {
			return nil, fmt.Errorf("entry %d: %w", i, err)
		}
		var fn musttag.Func
		if err := setOptions(fmt.Sprintf("entry %d", i), m, map[string]any{"name": &fn.Name, "tag": &fn.Tag, "arg-pos": &fn.ArgPos}); err != nil {
			return nil, err
		}
		out = append(out, fn)
	}
	return out, nil
}
