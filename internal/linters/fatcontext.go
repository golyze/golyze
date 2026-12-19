package linters

import "go.augendre.info/fatcontext/pkg/analyzer"

func init() { register(fatcontextLinter()) }

func fatcontextLinter() *Linter {
	a := analyzer.NewAnalyzer()
	structPointers, loops, funcLits := false, true, true
	l := &Linter{Name: "fatcontext", Checks: []*Check{{Name: "nested-context", Analyzer: a, Default: true}}}
	l.Configure = func(opts map[string]map[string]any) error {
		err := checkOptions("fatcontext", map[string]map[string]any{
			"nested-context": {
				"check-struct-pointers":   &structPointers,
				"check-loops":             &loops,
				"check-function-literals": &funcLits,
			},
		})(opts)
		if err != nil {
			return err
		}
		for flag, v := range map[string]bool{
			analyzer.FlagCheckStructPointers:   structPointers,
			analyzer.FlagCheckLoops:            loops,
			analyzer.FlagCheckFunctionLiterals: funcLits,
		} {
			if err := a.Flags.Set(flag, boolString(v)); err != nil {
				return err
			}
		}
		return nil
	}
	return l
}
