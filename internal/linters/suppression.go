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

// ReasonPattern reads the option `pattern` of SuppressionReason from the
// options of its entry in golyze.yaml; nil is no pattern.
func ReasonPattern(options map[string]any) (*regexp.Regexp, error) {
	v, ok := options["pattern"]
	if !ok {
		return nil, nil
	}
	return optionalPattern(v)
}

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
	// Declared to be checked; the engine takes it from ReasonPattern, because
	// it differs between files and these analyzers do not use it.
	var pattern *regexp.Regexp
	l.Declare = func() map[string][]Option {
		return map[string][]Option{reason.Name: {parsedOption("pattern", StringType, "", &pattern, optionalPattern)}}
	}
	return l
}
