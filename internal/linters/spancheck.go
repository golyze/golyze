package linters

import (
	"regexp"
	"sync"

	"github.com/jjti/go-spancheck"
	"golang.org/x/tools/go/analysis"
)

func init() { register(spancheckLinter()) }

var (
	spanEnd         = regexp.MustCompile(`\.End is not called on all paths|return can be reached without calling \S+\.End$`)
	spanSetStatus   = regexp.MustCompile(`\.SetStatus is not called on all paths|return can be reached without calling \S+\.SetStatus$`)
	spanRecordError = regexp.MustCompile(`\.RecordError is not called on all paths|return can be reached without calling \S+\.RecordError$`)
)

func spancheckLinter() *Linter {
	var ignoreSignatures, extraStartSignatures []string
	build := func() *analysis.Analyzer {
		cfg := spancheck.NewDefaultConfig()
		cfg.EnabledChecks = []string{"end", "set-status", "record-error"}
		cfg.IgnoreChecksSignaturesSlice = ignoreSignatures
		cfg.StartSpanMatchersSlice = append(cfg.StartSpanMatchersSlice, extraStartSignatures...)
		return spancheck.NewAnalyzerWithConfig(cfg)
	}
	inst := sync.OnceValue(build)
	upstream := &analysis.Analyzer{
		Name: "spancheck",
		Doc:  "Checks for mistakes with OpenTelemetry/Census spans.",
		// The upstream analyzer needs the control-flow and inspect results,
		// which its instance names as requirements.
		Requires: inst().Requires,
		Run: func(pass *analysis.Pass) (any, error) {
			p := *pass
			return inst().Run(&p)
		},
	}
	base := splitBase(upstream)

	l := &Linter{Name: "spancheck", Message: identityMessage}
	add := func(name, doc string, def bool, keep func(string) bool) {
		a := splitView(base, "spancheck_"+name, "spancheck "+name, func(d analysis.Diagnostic) bool { return keep(d.Message) })
		l.Checks = append(l.Checks, &Check{Name: name, Analyzer: a, Default: def, Doc: doc})
	}
	add("end", "Report spans that are not ended on every path.", true, func(m string) bool { return spanEnd.MatchString(m) })
	add("set-status", "Report error returns that do not set the span status.", false, func(m string) bool { return spanSetStatus.MatchString(m) })
	add("record-error", "Report error returns that do not record the error on the span.", false, func(m string) bool { return spanRecordError.MatchString(m) })
	add("unassigned-span", "Report spans that are started and dropped.", true, func(m string) bool { return m == "span is unassigned, probable memory leak" })

	l.Declare = func() map[string][]Option {
		extra := option("extra-start-span-signatures", &extraStartSignatures)
		ignore := option("ignore-check-signatures", &ignoreSignatures)
		return map[string][]Option{
			"end": {extra}, "unassigned-span": {extra},
			"set-status": {extra, ignore}, "record-error": {extra, ignore},
		}
	}
	l.Apply = func() error {
		inst = sync.OnceValue(build)
		return nil
	}
	return l
}
