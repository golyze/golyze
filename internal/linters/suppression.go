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
// suppress.RunnerWords whose comments it does not report.
func AllowedForeign(options map[string]any) ([]string, error) {
	v, ok := options["allow"]
	if !ok {
		return nil, nil
	}
	return runnerWords(v)
}

func runnerWords(v any) ([]string, error) {
	var words []string
	if err := decodeInto(&words, v); err != nil {
		return nil, err
	}
	for _, word := range words {
		if !slices.Contains(suppress.RunnerWords, word) {
			return nil, fmt.Errorf("the rule reports no comment that starts with %q: remove it from the list (have %s)", word, strings.Join(suppress.RunnerWords, ", "))
		}
	}
	return words, nil
}

const foreignDoc = `Report a //nolint of golangci-lint, or a //lint:ignore of staticcheck.
golyze honors neither of them, nor //lint:file-ignore, whatever the level of this
rule. If the finding is to stay suppressed, write the //golyze:ignore that the
message gives, with the reason after the rule IDs. Remove the other comment if
the repository runs no linter that reads it.

A comment that an analyzer reads by itself, such as #nosec for gosec, is not
reported: it works when the analyzer is a rule in .golyze/rules. A //lint:ignore
with a name that is no check of staticcheck is one of these. So is a //nolint
with contextcheck, errortype, ireturn or nilaway, if the repository has a rule
of that name. golyze run --new lists those that a change adds, whether or not
they hide anything.

The option allow is for a repository that still runs golangci-lint or
staticcheck. It lists the first words of the comments that stay without a
report: nolint, lint. golyze does not honor these comments either.`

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
			foreign.Name: {parsedOption("allow", StringsType, []string{}, &allow, runnerWords)},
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
