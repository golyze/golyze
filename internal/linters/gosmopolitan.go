package linters

import "github.com/xen0n/gosmopolitan"

func init() { register(gosmopolitanLinter()) }

func gosmopolitanLinter() *Linter {
	a := gosmopolitan.NewAnalyzer()
	// Test files are left to exclusion rules, as golangci-lint does.
	mustSetFlag(a, "lookattests", "true")
	l := &Linter{Name: "gosmopolitan"}
	l.Checks = []*Check{{Name: "non-cosmopolitan", Analyzer: a, Default: true, Doc: "Report i18n-unfriendly code: watched scripts in string literals and time.Local."}}
	l.Declare = sameOptions(l, func() []Option {
		return []Option{
			FlagOption("allow-time-local", &a.Flags, "allowtimelocal"),
			listFlagOption("escape-hatches", &a.Flags, "escapehatches"),
			listFlagOption("watch-for-scripts", &a.Flags, "watchforscripts"),
		}
	})
	return l
}
