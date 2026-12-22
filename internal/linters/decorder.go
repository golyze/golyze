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
	decOrder                              []string // the default when empty
	ignoreUnderscoreVars                  bool
	disableType, disableConst, disableVar bool
}

var (
	decorderMu    sync.Mutex
	decorderOrder = []string{"type", "const", "var", "func"}
	decorderOpts  = decorderSettings{decOrder: decorderOrder}
)

func decorderAnalyzer(name, doc string, flags func(s decorderSettings) map[string]string) *analysis.Analyzer {
	return &analysis.Analyzer{
		Name: name,
		Doc:  doc,
		Run: func(pass *analysis.Pass) (any, error) {
			decorderMu.Lock()
			defer decorderMu.Unlock()
			order := decorderOpts.decOrder
			if len(order) == 0 {
				order = decorderOrder
			}
			base := map[string]string{
				decorder.FlagDdnc: "true", decorder.FlagDdoc: "true", decorder.FlagDiffc: "true",
				decorder.FlagDtdnc: "false", decorder.FlagDcdnc: "false", decorder.FlagDvdnc: "false",
				decorder.FlagIuv: fmt.Sprint(decorderOpts.ignoreUnderscoreVars), decorder.FlagDo: strings.Join(order, ","),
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
	l.Declare = func() map[string][]Option {
		s := &decorderOpts
		underscore := option("ignore-underscore-vars", &s.ignoreUnderscoreVars)
		return map[string][]Option{
			"dec-num": {
				underscore, option("disable-type-dec-num-check", &s.disableType),
				option("disable-const-dec-num-check", &s.disableConst), option("disable-var-dec-num-check", &s.disableVar),
			},
			"dec-order": {option("dec-order", &s.decOrder), underscore},
		}
	}
	return l
}
