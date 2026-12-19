package linters

import (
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
	l.Configure = func(opts map[string]map[string]any) error {
		sel := make([]bool, len(bidichkRunes))
		vars := map[string]any{}
		for i, r := range bidichkRunes {
			vars[r.option] = &sel[i]
		}
		if err := textCheckOptions(l, opts, map[string]map[string]any{"bidirectional-unicode": vars}); err != nil {
			return err
		}
		var names []string
		for i, r := range bidichkRunes {
			if sel[i] {
				names = append(names, r.rune)
			}
		}
		if len(names) == 0 {
			return nil
		}
		return a.Flags.Set("disallowed-runes", strings.Join(names, ","))
	}
	return l
}
