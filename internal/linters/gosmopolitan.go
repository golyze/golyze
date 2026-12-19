package linters

import "github.com/xen0n/gosmopolitan"

func init() { register(gosmopolitanLinter()) }

func gosmopolitanLinter() *Linter {
	a := gosmopolitan.NewAnalyzer()
	// Test files are left to exclusion rules, as golangci-lint does.
	mustSetFlag(a, "lookattests", "true")
	l := &Linter{Name: "gosmopolitan"}
	l.Checks = []*Check{{Name: "non-cosmopolitan", Analyzer: a, Default: true, Doc: "Report i18n-unfriendly code: watched scripts in string literals and time.Local."}}
	l.Configure = func(opts map[string]map[string]any) error {
		return configureChecks(l, opts, func(c *Check, o map[string]any) error {
			return setAnalyzerFlags(c.ID(), a, o, map[string]string{
				"allow-time-local":  "allowtimelocal",
				"escape-hatches":    "escapehatches",
				"watch-for-scripts": "watchforscripts",
			})
		})
	}
	return l
}
