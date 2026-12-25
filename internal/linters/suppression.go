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
	NewSuppression     = "golyze/new-suppression"
)

// The rules that compare the configuration with the baseline.
const (
	WeakenedConfig  = "golyze/weakened-config"
	MissingBaseline = "golyze/missing-baseline"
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

const newDoc = `Report a //golyze:ignore or //golyze:ignore-file comment that nobody has approved.
Each rule ID in a comment needs an approval of its own. The baseline of the
module, in .golyze/, has the number of them for each declaration and rule, and
golyze reports the comments of a declaration that has more.

Fix the code instead of suppressing the finding. If it cannot be fixed, ask the
user, and after they agree run the golyze approve command that the message
gives. It adds a file to commit, so the approval shows in the diff.

For a repository that has suppressions when it turns the rule on, a person
records them all with golyze baseline record --rules golyze/new-suppression.

golyze cannot tell who ran a command. To enforce the approval, require a review
by a code owner for .golyze/. No comment suppresses this rule.`

const weakenedDoc = `Report a weaker golyze.yaml or a changed rule of the repository without approval.
The baseline of the module, in .golyze/, has a summary of each golyze.yaml: the
level of every rule, the overrides and ignores, with extends resolved. golyze
reports a rule with a lower level or without one, also when only an override
lowers it, files that ignores leaves out in addition, or an ignore directive of
the go.mod, a golyze.yaml that is new beside recorded ones, and one that is gone.
It does not compare options.

It also reports a change to what a rule in .golyze/rules detects while a
configuration has the rule at warning or error: every key of a pattern rule but
message, hint, examples and style, the Go files of the Go rules but tests, and a
premise in golyze.yaml. The mark style: true counts too when it is added, because
golyze rule demote can then lower the rule without asking. A new rule needs no
approval, and one at shadow changes freely.

Undo the change and fix the code instead. If it has to stay, ask the user, and
after they agree run the golyze approve command that the message gives. It adds
a file to commit, so the approval shows in the diff.

A stricter configuration needs no approval. golyze baseline compact records it.

The rule keeps the level that the baseline has for it until a lower one is
approved, so turning it off is reported too. No comment suppresses it. Without a
golyze.yaml it does not run.`

const missingDoc = `Report a module that has no approved configuration in its baseline.
Without a record in .golyze/, golyze/weakened-config and golyze/new-suppression
have nothing to compare with. This one finding then stands for theirs, also when
somebody removes .golyze/.

A person records the suppressions and the configuration that are there, with the
command that the message gives, and commits .golyze/. An agent asks the user
first. A repository that does not want these checks sets golyze/missing-baseline,
golyze/new-suppression and golyze/weakened-config to off in golyze.yaml.

A record covers every directory at and below the one with its .golyze/. There, a
module needs a record of its own, whatever its golyze.yaml says.

golyze baseline compact never writes the first record. No comment suppresses this
rule. Without a golyze.yaml it runs only where a record covers the module.`

// suppressionLinter declares golyze's own rules: those about suppression
// comments, those that compare with the baseline, and those about code. The
// engine reports the first two, since it alone knows what a comment suppressed,
// so their analyzers do nothing.
func suppressionLinter() *Linter {
	check := func(name, doc string) *Check {
		a := &analysis.Analyzer{Name: name, Doc: doc, Run: func(*analysis.Pass) (any, error) { return nil, nil }}
		return &Check{Name: name, Analyzer: a, Doc: firstLine(doc), Local: true, IgnoresGoMod: true}
	}
	invalid := check("invalid-suppression", "Report a mistake in a //golyze:ignore comment. Always an error; golyze.yaml cannot set it.")
	invalid.AlwaysOn = true
	reason := check("suppression-reason", "Report a //golyze:ignore comment without a reason.")
	unused := check("unused-suppression", "Report a rule ID in a //golyze:ignore comment that suppressed nothing.")
	foreign := check("foreign-suppression", foreignDoc)
	checks := []*Check{invalid, reason, unused, foreign}
	for _, c := range []*Check{check("new-suppression", newDoc), check("weakened-config", weakenedDoc), check("missing-baseline", missingDoc)} {
		c.NeedsRecord = true
		checks = append(checks, c)
	}
	l := &Linter{Name: "golyze", Checks: append(checks, lostWriteCheck())}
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
