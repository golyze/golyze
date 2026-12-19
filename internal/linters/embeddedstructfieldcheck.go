package linters

import (
	"strings"

	"github.com/manuelarte/embeddedstructfieldcheck/analyzer"
	"golang.org/x/tools/go/analysis"
)

func init() { register(embeddedstructfieldcheckLinter()) }

// Upstream reports three kinds of problems from one analyzer, two of them
// behind flags; each check runs it with both flags on and keeps its kind
// of diagnostic, selected by message. forbid-mutex comes first because
// upstream reports it before the other two on the same line, and the first
// issue on a line is the one that survives.
func embeddedstructfieldcheckLinter() *Linter {
	build := func() (*analysis.Analyzer, error) {
		a := analyzer.NewAnalyzer()
		mustSetFlag(a, analyzer.EmptyLineCheck, "true")
		mustSetFlag(a, analyzer.ForbidMutexCheck, "true")
		return a, nil
	}
	kinds := []struct {
		name, doc string
		def       bool
		keep      func(analysis.Diagnostic) bool
	}{
		{"forbid-mutex", "Report sync.Mutex and sync.RWMutex embedded in a struct.", false,
			func(d analysis.Diagnostic) bool { return strings.HasSuffix(d.Message, " should not be embedded") }},
		{"misplaced-embedded-field", "Report embedded fields listed after regular fields.", true,
			func(d analysis.Diagnostic) bool {
				return strings.HasPrefix(d.Message, "embedded fields should be listed")
			}},
		{"empty-line", "Report a missing empty line between embedded and regular fields.", true,
			func(d analysis.Diagnostic) bool { return strings.HasPrefix(d.Message, "there must be an empty line") }},
	}
	l := &Linter{Name: "embeddedstructfieldcheck"}
	for _, k := range kinds {
		d := newDelegate("embeddedstructfieldcheck/"+k.name, k.keep, build)
		l.Checks = append(l.Checks, &Check{Name: k.name, Analyzer: d.Analyzer, Default: k.def, Doc: k.doc})
	}
	l.Message = func(_ *Check, msg string) string { return msg }
	return l
}
