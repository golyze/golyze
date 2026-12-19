package linters

import (
	"github.com/sashamelentyev/usestdlibvars/pkg/analyzer"
)

func init() { register(usestdlibvarsLinter()) }

func usestdlibvarsLinter() *Linter {
	a := analyzer.New()
	// The two deprecated flags are no-ops upstream and are not exposed.
	keys := map[string]string{
		"constant-kind":        analyzer.ConstantKindFlag,
		"crypto-hash":          analyzer.CryptoHashFlag,
		"http-method":          analyzer.HTTPMethodFlag,
		"http-status-code":     analyzer.HTTPStatusCodeFlag,
		"default-rpc-path":     analyzer.RPCDefaultPathFlag,
		"sql-isolation-level":  analyzer.SQLIsolationLevelFlag,
		"time-layout":          analyzer.TimeLayoutFlag,
		"time-month":           analyzer.TimeMonthFlag,
		"time-weekday":         analyzer.TimeWeekdayFlag,
		"tls-signature-scheme": analyzer.TLSSignatureSchemeFlag,
		"time-date-month":      analyzer.TimeDateMonthFlag,
	}
	defaults := map[string]any{}
	for k, f := range keys {
		defaults[f] = k == "http-method" || k == "http-status-code"
	}
	g6SetFlags(a, defaults)
	l := &Linter{Name: "usestdlibvars"}
	l.Checks = []*Check{{Name: "stdlib-variable", Analyzer: a, Default: true}}
	l.Configure = func(opts map[string]map[string]any) error {
		for name, o := range opts {
			if err := g6FlagOptions("usestdlibvars/"+name, a, o, keys); err != nil {
				return err
			}
		}
		return nil
	}
	return l
}
