package linters

import (
	"fmt"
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
	l.Configure = func(opts map[string]map[string]any) error {
		for name, o := range opts {
			if name != reason.Name {
				if err := setOptions("golyze/"+name, o, nil); err != nil {
					return err
				}
				continue
			}
			var pattern string
			if err := setOptions(SuppressionReason, o, map[string]any{"pattern": &pattern}); err != nil {
				return err
			}
			SuppressionReasonPattern = nil
			if pattern == "" {
				continue
			}
			re, err := regexp.Compile(pattern)
			if err != nil {
				return fmt.Errorf("%s: option %q: %w", SuppressionReason, "pattern", err)
			}
			SuppressionReasonPattern = re
		}
		return nil
	}
	return l
}
