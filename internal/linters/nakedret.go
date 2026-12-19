package linters

import (
	"fmt"

	"github.com/alexkohler/nakedret/v2"
)

func init() { register(nakedretLinter()) }

func nakedretLinter() *Linter {
	cfg := &nakedret.NakedReturnRunner{MaxLength: 30}
	l := &Linter{Name: "nakedret"}
	l.Checks = []*Check{{Name: "naked-return", Analyzer: nakedret.NakedReturnAnalyzer(cfg), Default: true, Doc: "Report naked returns in functions longer than a maximum size."}}
	l.Configure = func(opts map[string]map[string]any) error {
		var max int
		err := textCheckOptions(l, opts, map[string]map[string]any{"naked-return": {"max-func-lines": &max}})
		if err != nil {
			return err
		}
		if o, ok := opts["naked-return"]; ok {
			if _, ok := o["max-func-lines"]; ok {
				if max < 0 {
					return fmt.Errorf("nakedret/naked-return: option \"max-func-lines\": must not be negative")
				}
				cfg.MaxLength = uint(max)
			}
		}
		return nil
	}
	return l
}
