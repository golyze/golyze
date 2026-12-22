package linters

import (
	"regexp"

	"golang.org/x/tools/go/analysis"
)

func init() { register(suppressionLinter()) }

// The rules about golyze's suppression comments.
const (
	InvalidSuppression = "golyze/invalid-suppression"
	SuppressionReason  = "golyze/suppression-reason"
	UnusedSuppression  = "golyze/unused-suppression"
)

// SuppressionReasonPattern is the option `pattern` of SuppressionReason, or
// nil.
var SuppressionReasonPattern *regexp.Regexp

// suppressionLinter declares the rules about suppression comments. The
// engine reports them, since it alone knows what a comment suppressed, so
// their analyzers do nothing.
func suppressionLinter() *Linter {
	check := func(name, doc string) *Check {
		a := &analysis.Analyzer{Name: name, Doc: doc, Run: func(*analysis.Pass) (any, error) { return nil, nil }}
		return &Check{Name: name, Analyzer: a, Doc: doc, Local: true, IgnoresGoMod: true}
	}
	invalid := check("invalid-suppression", "Report a mistake in a //golyze:ignore comment. Always an error; golyze.yaml cannot set it.")
	invalid.AlwaysOn = true
	reason := check("suppression-reason", "Report a //golyze:ignore comment without a reason.")
	unused := check("unused-suppression", "Report a rule ID in a //golyze:ignore comment that suppressed nothing.")
	l := &Linter{Name: "golyze", Checks: []*Check{invalid, reason, unused}}
	l.Declare = func() map[string][]Option {
		return map[string][]Option{reason.Name: {parsedOption("pattern", StringType, "", &SuppressionReasonPattern, func(v any) (*regexp.Regexp, error) {
			pattern, err := stringOpt(v)
			if err != nil || pattern == "" {
				return nil, err
			}
			return regexp.Compile(pattern)
		})}}
	}
	return l
}
