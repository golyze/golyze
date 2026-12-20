package linters

import (
	"fmt"
	"strings"
	"sync"

	"gitlab.com/bosi/decorder"
	"golang.org/x/tools/go/analysis"
)

func init() { register(decorderLinter()) }

// decorder's analyzer runs its three checks from package-level options set
// by flags. Each golyze check runs the upstream analyzer with only its own
// check enabled, under a lock because the options are shared. In
// golangci-lint's default settings all three are disabled.
type decorderSettings struct {
	decOrder                              string
	ignoreUnderscoreVars                  bool
	disableType, disableConst, disableVar bool
}

var (
	decorderMu   sync.Mutex
	decorderOpts = decorderSettings{decOrder: "type,const,var,func"}
)

func decorderAnalyzer(name, doc string, flags func(s decorderSettings) map[string]string) *analysis.Analyzer {
	return &analysis.Analyzer{
		Name: name,
		Doc:  doc,
		Run: func(pass *analysis.Pass) (any, error) {
			decorderMu.Lock()
			defer decorderMu.Unlock()
			base := map[string]string{
				decorder.FlagDdnc: "true", decorder.FlagDdoc: "true", decorder.FlagDiffc: "true",
				decorder.FlagDtdnc: "false", decorder.FlagDcdnc: "false", decorder.FlagDvdnc: "false",
				decorder.FlagIuv: fmt.Sprint(decorderOpts.ignoreUnderscoreVars), decorder.FlagDo: decorderOpts.decOrder,
			}
			for k, v := range flags(decorderOpts) {
				base[k] = v
			}
			for k, v := range base {
				if err := decorder.Analyzer.Flags.Set(k, v); err != nil {
					return nil, err
				}
			}
			return decorder.Analyzer.Run(pass)
		},
	}
}

func decorderLinter() *Linter {
	l := &Linter{Name: "decorder"}
	// Messages are the upstream's own, without the analyzer name.
	l.Message = func(_ *Check, msg string) string { return msg }
	l.Checks = []*Check{
		{Name: "dec-num", Doc: "Report multiple type, const or var declarations that are not grouped.", Analyzer: decorderAnalyzer("decorder-dec-num", "number of declarations", func(s decorderSettings) map[string]string {
			return map[string]string{
				decorder.FlagDdnc: "false", decorder.FlagDtdnc: fmt.Sprint(s.disableType),
				decorder.FlagDcdnc: fmt.Sprint(s.disableConst), decorder.FlagDvdnc: fmt.Sprint(s.disableVar),
			}
		})},
		{Name: "dec-order", Doc: "Report declarations that are not in the configured order.", Analyzer: decorderAnalyzer("decorder-dec-order", "order of declarations", func(decorderSettings) map[string]string {
			return map[string]string{decorder.FlagDdoc: "false"}
		})},
		{Name: "init-func-first", Doc: "Report init functions that are not the first function in the file.", Analyzer: decorderAnalyzer("decorder-init-func-first", "init function first", func(decorderSettings) map[string]string {
			return map[string]string{decorder.FlagDiffc: "false"}
		})},
	}
	l.Configure = func(opts map[string]map[string]any) error {
		s := &decorderOpts
		var order []string
		err := textCheckOptions(l, opts, map[string]map[string]any{
			"dec-num": {
				"ignore-underscore-vars": &s.ignoreUnderscoreVars, "disable-type-dec-num-check": &s.disableType,
				"disable-const-dec-num-check": &s.disableConst, "disable-var-dec-num-check": &s.disableVar,
			},
			"dec-order": {"dec-order": &order, "ignore-underscore-vars": &s.ignoreUnderscoreVars},
		})
		if len(order) > 0 {
			s.decOrder = strings.Join(order, ",")
		}
		return err
	}
	return l
}
