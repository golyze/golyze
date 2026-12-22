package linters

import "go.augendre.info/fatcontext/pkg/analyzer"

func init() { register(fatcontextLinter()) }

func fatcontextLinter() *Linter {
	a := analyzer.NewAnalyzer()
	l := &Linter{Name: "fatcontext", Checks: []*Check{{Name: "nested-context", Analyzer: a, Default: true}}}
	l.Declare = sameOptions(l, func() []Option {
		return boolFlagOptions(&a.Flags, map[string]string{
			"check-struct-pointers":   analyzer.FlagCheckStructPointers,
			"check-loops":             analyzer.FlagCheckLoops,
			"check-function-literals": analyzer.FlagCheckFunctionLiterals,
		})
	})
	return l
}
