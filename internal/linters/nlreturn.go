package linters

import "github.com/ssgreg/nlreturn/v2/pkg/nlreturn"

func init() { register(nlreturnLinter()) }

func nlreturnLinter() *Linter {
	a := nlreturn.NewAnalyzer()
	// golangci-lint's default settings pass block-size 0, not the analyzer's
	// own default of 1, so a one-line block is reported too.
	if err := a.Flags.Set("block-size", "0"); err != nil {
		panic(err)
	}
	l := &Linter{Name: "nlreturn"}
	l.Checks = []*Check{{Name: "missing-newline", Analyzer: a, Default: true, Doc: "Require a new line before return and branch statements."}}
	l.Configure = func(opts map[string]map[string]any) error { return textFlagOptions(l, opts) }
	return l
}
