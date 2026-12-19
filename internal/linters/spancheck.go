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
	var once sync.Once
	var inst *analysis.Analyzer
	upstream := &analysis.Analyzer{
		Name:     "spancheck",
		Doc:      "Checks for mistakes with OpenTelemetry/Census spans.",
		Requires: nil,
		Run: func(pass *analysis.Pass) (any, error) {
			once.Do(func() {
				cfg := spancheck.NewDefaultConfig()
				cfg.EnabledChecks = []string{"end", "set-status", "record-error"}
				cfg.IgnoreChecksSignaturesSlice = ignoreSignatures
				cfg.StartSpanMatchersSlice = append(cfg.StartSpanMatchersSlice, extraStartSignatures...)
				inst = spancheck.NewAnalyzerWithConfig(cfg)
			})
			p := *pass
			return inst.Run(&p)
		},
	}
	// The upstream analyzer needs the control-flow and inspect results, which
	// its instance names as requirements; the wrapper must require them too.
	probe := spancheck.NewAnalyzerWithConfig(spancheck.NewDefaultConfig())
	upstream.Requires = probe.Requires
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

	all := map[string]any{"extra-start-span-signatures": &extraStartSignatures}
	withIgnore := map[string]any{"extra-start-span-signatures": &extraStartSignatures, "ignore-check-signatures": &ignoreSignatures}
	l.Configure = checkOptions("spancheck", map[string]map[string]any{
		"end": all, "unassigned-span": all, "set-status": withIgnore, "record-error": withIgnore,
	})
	return l
}
