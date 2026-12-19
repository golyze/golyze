package linters

import "github.com/tomarrell/wrapcheck/v2/wrapcheck"

func init() { register(wrapcheckLinter()) }

func wrapcheckLinter() *Linter {
	a := wrapcheck.NewAnalyzer(wrapcheck.NewDefaultConfig())
	l := &Linter{Name: "wrapcheck"}
	l.Checks = []*Check{{Name: "unwrapped-error", Analyzer: a, Default: true}}
	l.Configure = func(opts map[string]map[string]any) error {
		for name, o := range opts {
			cfg := wrapcheck.NewDefaultConfig()
			var ignoreSigs, ignoreRegexps, globs, ifaces []string
			if err := setOptions("wrapcheck/"+name, o, map[string]any{
				"extra-ignore-sigs":        &cfg.ExtraIgnoreSigs,
				"ignore-sigs":              &ignoreSigs,
				"ignore-sig-regexps":       &ignoreRegexps,
				"ignore-package-globs":     &globs,
				"ignore-interface-regexps": &ifaces,
				"report-internal-errors":   &cfg.ReportInternalErrors,
			}); err != nil {
				return err
			}
			// An empty list keeps the default, as in golangci-lint.
			if len(ignoreSigs) != 0 {
				cfg.IgnoreSigs = ignoreSigs
			}
			if len(ignoreRegexps) != 0 {
				cfg.IgnoreSigRegexps = ignoreRegexps
			}
			if len(globs) != 0 {
				cfg.IgnorePackageGlobs = globs
			}
			if len(ifaces) != 0 {
				cfg.IgnoreInterfaceRegexps = ifaces
			}
			a.Run = wrapcheck.NewAnalyzer(cfg).Run
		}
		return nil
	}
	return l
}
