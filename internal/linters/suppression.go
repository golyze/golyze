package linters

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"golang.org/x/tools/go/analysis"

	"github.com/golyze/golyze/internal/suppress"
)

func init() { register(suppressionLinter()) }

// The rules about golyze's suppression comments, and the one about those of
// other tools.
const (
	InvalidSuppression = "golyze/invalid-suppression"
	SuppressionReason  = "golyze/suppression-reason"
	UnusedSuppression  = "golyze/unused-suppression"
	ForeignSuppression = "golyze/foreign-suppression"
)

// ReasonPattern reads the option `pattern` of SuppressionReason from the
// options of its entry in .golyze.yaml; nil is no pattern.
func ReasonPattern(options map[string]any) (*regexp.Regexp, error) {
	v, ok := options["pattern"]
	if !ok {
		return nil, nil
	}
	return optionalPattern(v)
}

// AllowedForeign reads the option `allow` of ForeignSuppression likewise: the
// suppress.ForeignTools whose comments it does not report.
func AllowedForeign(options map[string]any) ([]string, error) {
	v, ok := options["allow"]
	if !ok {
		return nil, nil
	}
	return foreignTools(v)
}

func foreignTools(v any) ([]string, error) {
	var tools []string
	if err := decodeInto(&tools, v); err != nil {
		return nil, err
	}
	for _, tool := range tools {
		if !slices.Contains(suppress.ForeignTools, tool) {
			return nil, fmt.Errorf("unknown comment %q (have %s)", tool, strings.Join(suppress.ForeignTools, ", "))
		}
	}
	return tools, nil
}

const foreignDoc = `Report a suppression comment of another tool, such as //nolint or #nosec.
golyze honors none of them, whatever the level of this rule: only
//golyze:ignore and //golyze:ignore-file suppress findings. If the finding is to
stay suppressed, replace the comment by the one that the message gives, with the
reason after the rule IDs. Otherwise remove it.

Comments that tell a linter what the code does or what to check, such as
//exhaustive:enforce, keep their effect and are not reported.

The option allow is for a repository that still runs the other tool. It lists
the first words of the comments that stay without a report, such as nolint,
nosec or lint. golyze does not honor these comments either.`

// suppressionLinter declares golyze's own rules: those about suppression
// comments, and those about code. The engine reports the first, since it alone
// knows what a comment suppressed, so their analyzers do nothing.
func suppressionLinter() *Linter {
	check := func(name, doc string) *Check {
		a := &analysis.Analyzer{Name: name, Doc: doc, Run: func(*analysis.Pass) (any, error) { return nil, nil }}
		return &Check{Name: name, Analyzer: a, Doc: firstLine(doc), Local: true, IgnoresGoMod: true}
	}
	invalid := check("invalid-suppression", "Report a mistake in a //golyze:ignore comment. Always an error; .golyze.yaml cannot set it.")
	invalid.AlwaysOn = true
	reason := check("suppression-reason", "Report a //golyze:ignore comment without a reason.")
	unused := check("unused-suppression", "Report a rule ID in a //golyze:ignore comment that suppressed nothing.")
	foreign := check("foreign-suppression", foreignDoc)
	l := &Linter{Name: "golyze", Checks: []*Check{invalid, reason, unused, foreign, lostWriteCheck(), scannerErrInLoopCheck(), jsonTrailingInputCheck()}}
	// The rule ID names the check, so no message repeats its analyzer's name.
	l.Message = func(_ *Check, msg string) string { return msg }
	// Declared to be checked; the engine takes them from ReasonPattern and
	// AllowedForeign, because they differ between files and these analyzers do
	// not use them.
	var pattern *regexp.Regexp
	var allow []string
	l.Declare = func() map[string][]Option {
		return map[string][]Option{
			reason.Name:  {parsedOption("pattern", StringType, "", &pattern, optionalPattern)},
			foreign.Name: {parsedOption("allow", StringsType, []string{}, &allow, foreignTools)},
		}
	}
	return l
}

// optionalPattern reads a regular expression; the empty one is none.
func optionalPattern(v any) (*regexp.Regexp, error) {
	s, err := stringOpt(v)
	if err != nil || s == "" {
		return nil, err
	}
	return regexp.Compile(s)
}
