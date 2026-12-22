package linters

import "github.com/ssgreg/nlreturn/v2/pkg/nlreturn"

func init() { register(nlreturnLinter()) }

func nlreturnLinter() *Linter {
	a := nlreturn.NewAnalyzer()
	// golangci-lint's default settings pass block-size 0, not the analyzer's
	// own default of 1, so a one-line block is reported too.
	mustSetFlag(a, "block-size", "0")
	l := &Linter{Name: "nlreturn"}
	l.Checks = []*Check{{Name: "missing-newline", Analyzer: a, Default: true, Doc: "Require a new line before return and branch statements."}}
	l.Declare = sameOptions(l, func() []Option { return []Option{FlagOption("block-size", &a.Flags, "block-size")} })
	return l
}
