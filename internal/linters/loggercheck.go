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
	var requireStringKey, noPrintfLike bool
	var rules []string
	l := &Linter{Name: "loggercheck"}
	add := func(name, doc string, disable []string, skip func() bool) {
		var once sync.Once
		var inst *analysis.Analyzer
		a := &analysis.Analyzer{
			Name:     "loggercheck_" + name,
			Doc:      doc,
			Requires: []*analysis.Analyzer{inspect.Analyzer},
			Run: func(pass *analysis.Pass) (any, error) {
				if skip != nil && skip() {
					return nil, nil
				}
				once.Do(func() {
					opts := []loggercheck.Option{
						loggercheck.WithDisable(disable),
						loggercheck.WithRequireStringKey(requireStringKey),
						loggercheck.WithNoPrintfLike(noPrintfLike),
					}
					if name == "custom-rules" {
						opts = append(opts, loggercheck.WithRules(rules))
					}
					inst = loggercheck.NewAnalyzer(opts...)
				})
				return inst.Run(pass)
			},
		}
		l.Checks = append(l.Checks, &Check{Name: name, Analyzer: a, Default: true, Doc: doc})
	}
	for _, lib := range loggercheckLibs {
		add(lib, "Check key-value pairs of "+lib+" calls.", slices.DeleteFunc(slices.Clone(loggercheckLibs), func(s string) bool { return s == lib }), nil)
	}
	add("custom-rules", "Check key-value pairs of the functions the rules option lists.", loggercheckLibs, func() bool { return len(rules) == 0 })

	common := func() map[string]any {
		return map[string]any{"require-string-key": &requireStringKey, "no-printf-like": &noPrintfLike}
	}
	perCheck := map[string]map[string]any{}
	for _, c := range l.Checks {
		perCheck[c.Name] = common()
	}
	perCheck["custom-rules"]["rules"] = &rules
	l.Configure = checkOptions("loggercheck", perCheck)
	return l
}
