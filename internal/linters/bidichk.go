package linters

import (
	"slices"
	"strings"

	"github.com/breml/bidichk/pkg/bidichk"
)

func init() { register(bidichkLinter()) }

// bidichk's options each name one rune to report; with none set it reports
// all of them, as golangci-lint does.
var bidichkRunes = []struct{ option, rune string }{
	{"left-to-right-embedding", "LEFT-TO-RIGHT-EMBEDDING"},
	{"right-to-left-embedding", "RIGHT-TO-LEFT-EMBEDDING"},
	{"pop-directional-formatting", "POP-DIRECTIONAL-FORMATTING"},
	{"left-to-right-override", "LEFT-TO-RIGHT-OVERRIDE"},
	{"right-to-left-override", "RIGHT-TO-LEFT-OVERRIDE"},
	{"left-to-right-isolate", "LEFT-TO-RIGHT-ISOLATE"},
	{"right-to-left-isolate", "RIGHT-TO-LEFT-ISOLATE"},
	{"first-strong-isolate", "FIRST-STRONG-ISOLATE"},
	{"pop-directional-isolate", "POP-DIRECTIONAL-ISOLATE"},
}

func bidichkLinter() *Linter {
	a := bidichk.NewAnalyzer()
	l := &Linter{Name: "bidichk"}
	l.Checks = []*Check{{Name: "bidirectional-unicode", Analyzer: a, Default: true, Doc: "Report dangerous bidirectional unicode control characters."}}
	sel := make([]bool, len(bidichkRunes))
	l.Declare = sameOptions(l, func() []Option {
		var opts []Option
		for i, r := range bidichkRunes {
			opts = append(opts, option(r.option, &sel[i]))
		}
		return opts
	})
	l.Apply = func() error {
		// With none chosen all are reported, as in golangci-lint.
		none := !slices.Contains(sel, true)
		var names []string
		for i, r := range bidichkRunes {
			if sel[i] || none {
				names = append(names, r.rune)
			}
		}
		return a.Flags.Set("disallowed-runes", strings.Join(names, ","))
	}
	return l
}
