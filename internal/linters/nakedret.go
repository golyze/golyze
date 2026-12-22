package linters

import (
	"github.com/alexkohler/nakedret/v2"
)

func init() { register(nakedretLinter()) }

func nakedretLinter() *Linter {
	cfg := &nakedret.NakedReturnRunner{MaxLength: 30}
	l := &Linter{Name: "nakedret"}
	l.Checks = []*Check{{Name: "naked-return", Analyzer: nakedret.NakedReturnAnalyzer(cfg), Default: true, Doc: "Report naked returns in functions longer than a maximum size."}}
	l.Declare = sameOptions(l, func() []Option {
		return []Option{parsedOption("max-func-lines", IntType, int(cfg.MaxLength), &cfg.MaxLength, uintOpt)}
	})
	return l
}
