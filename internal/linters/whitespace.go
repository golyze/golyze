package linters

import "github.com/ultraware/whitespace"

func init() { register(whitespaceLinter()) }

func whitespaceLinter() *Linter {
	a := whitespace.NewAnalyzer(&whitespace.Settings{})
	spareComments(a)
	wholeComments(a)
	l := &Linter{Name: "whitespace"}
	l.Checks = []*Check{{Name: "unnecessary-newline", Analyzer: a, Default: true, Doc: "Report unnecessary newlines at the start and end of blocks."}}
	l.Declare = sameOptions(l, func() []Option {
		return flagOptions(&a.Flags, map[string]string{"multi-if": "multi-if", "multi-func": "multi-func"})
	})
	return l
}
