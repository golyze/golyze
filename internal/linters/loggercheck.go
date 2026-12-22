package linters

import (
	"slices"
	"sync"

	"github.com/timonwong/loggercheck"
	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/passes/inspect"
)

func init() { register(loggercheckLinter()) }

var loggercheckLibs = []string{"kitlog", "klog", "logr", "slog", "zap"}

// loggercheckLinter has one check per logger library, which is how
// golangci-lint's settings switch them on and off, and one for custom rules.
// Each check runs its own upstream instance with the other libraries disabled.
func loggercheckLinter() *Linter {
	const custom = "custom-rules"
	var requireStringKey, noPrintfLike bool
	var rules []string
	disabled := map[string][]string{custom: loggercheckLibs}
	for _, lib := range loggercheckLibs {
		disabled[lib] = slices.DeleteFunc(slices.Clone(loggercheckLibs), func(s string) bool { return s == lib })
	}
	// Each instance is built on its first use, by check name.
	instances := map[string]func() *analysis.Analyzer{}
	build := func() error {
		for name, disable := range disabled {
			instances[name] = sync.OnceValue(func() *analysis.Analyzer {
				opts := []loggercheck.Option{
					loggercheck.WithDisable(disable),
					loggercheck.WithRequireStringKey(requireStringKey),
					loggercheck.WithNoPrintfLike(noPrintfLike),
				}
				if name == custom {
					opts = append(opts, loggercheck.WithRules(rules))
				}
				return loggercheck.NewAnalyzer(opts...)
			})
		}
		return nil
	}
	_ = build()

	l := &Linter{Name: "loggercheck", Apply: build}
	add := func(name, doc string) {
		a := &analysis.Analyzer{
			Name:     "loggercheck_" + name,
			Doc:      doc,
			Requires: []*analysis.Analyzer{inspect.Analyzer},
			Run: func(pass *analysis.Pass) (any, error) {
				if name == custom && len(rules) == 0 {
					return nil, nil
				}
				return instances[name]().Run(pass)
			},
		}
		l.Checks = append(l.Checks, &Check{Name: name, Analyzer: a, Default: true, Doc: doc})
	}
	for _, lib := range loggercheckLibs {
		add(lib, "Check key-value pairs of "+lib+" calls.")
	}
	add(custom, "Check key-value pairs of the functions the rules option lists.")

	l.Declare = func() map[string][]Option {
		common := []Option{option("require-string-key", &requireStringKey), option("no-printf-like", &noPrintfLike)}
		out := map[string][]Option{}
		for _, lib := range loggercheckLibs {
			out[lib] = common
		}
		out[custom] = append(slices.Clone(common), option("rules", &rules))
		return out
	}
	return l
}
