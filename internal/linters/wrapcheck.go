package linters

import "github.com/tomarrell/wrapcheck/v2/wrapcheck"

func init() { register(wrapcheckLinter()) }

func wrapcheckLinter() *Linter {
	cfg := wrapcheck.NewDefaultConfig()
	a := wrapcheck.NewAnalyzer(cfg)
	l := &Linter{Name: "wrapcheck"}
	l.Checks = []*Check{{Name: "unwrapped-error", Analyzer: a, Default: true}}
	l.Declare = sameOptions(l, func() []Option {
		return []Option{
			option("extra-ignore-sigs", &cfg.ExtraIgnoreSigs),
			option("ignore-sigs", &cfg.IgnoreSigs),
			option("ignore-sig-regexps", &cfg.IgnoreSigRegexps),
			option("ignore-package-globs", &cfg.IgnorePackageGlobs),
			option("ignore-interface-regexps", &cfg.IgnoreInterfaceRegexps),
			option("report-internal-errors", &cfg.ReportInternalErrors),
		}
	})
	l.Apply = func() error {
		// An empty list keeps the default, as in golangci-lint.
		set, def := cfg, wrapcheck.NewDefaultConfig()
		for _, f := range []struct{ list, def *[]string }{
			{&set.IgnoreSigs, &def.IgnoreSigs},
			{&set.IgnoreSigRegexps, &def.IgnoreSigRegexps},
			{&set.IgnorePackageGlobs, &def.IgnorePackageGlobs},
			{&set.IgnoreInterfaceRegexps, &def.IgnoreInterfaceRegexps},
		} {
			if len(*f.list) == 0 {
				*f.list = *f.def
			}
		}
		a.Run = wrapcheck.NewAnalyzer(set).Run
		return nil
	}
	return l
}
