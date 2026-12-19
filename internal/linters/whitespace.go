package linters

import "github.com/ultraware/whitespace"

func init() { register(whitespaceLinter()) }

func whitespaceLinter() *Linter {
	a := whitespace.NewAnalyzer(&whitespace.Settings{})
	l := &Linter{Name: "whitespace"}
	l.Checks = []*Check{{Name: "unnecessary-newline", Analyzer: a, Default: true, Doc: "Report unnecessary newlines at the start and end of blocks."}}
	l.Configure = func(opts map[string]map[string]any) error { return textFlagOptions(l, opts) }
	return l
}
