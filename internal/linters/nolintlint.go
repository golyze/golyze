package linters

import (
	"fmt"
	"go/ast"
	"regexp"
	"strings"
	"unicode"

	"golang.org/x/tools/go/analysis"
)

func init() { register(nolintlintLinter()) }

// NolintExpectPrefix starts the category of a diagnostic that is only a
// candidate "unused directive" report: the rest of the category is the
// linter the directive names, or empty for a directive without linters. The
// report processor keeps such a diagnostic only when no issue of that linter
// fell under the directive, which no analyzer can know.
const NolintExpectPrefix = "nolint-expect:"

var (
	nolintCommentPattern   = regexp.MustCompile(`^//\s*(nolint)(:\s*[\w-]+\s*(?:,\s*[\w-]+\s*)*)?\b`)
	nolintFullPattern      = regexp.MustCompile(`^//\s*nolint(?::(\s*[\w-]+\s*(?:,\s*[\w-]+\s*)*))?\s*(//.*)?\s*\n?$`)
	nolintLeadingSpace     = regexp.MustCompile(`^//(\s*)`)
	nolintBlankExplanation = regexp.MustCompile(`\s*(//\s*)?$`)
)

func nolintlintLinter() *Linter {
	var requireExplanation, requireSpecific, allowUnused bool
	var allowNoExplanation []string

	a := &analysis.Analyzer{
		Name: "nolintlint",
		Doc:  "Reports ill-formed or insufficient nolint directives",
		Run: func(pass *analysis.Pass) (any, error) {
			excluded := map[string]bool{}
			for _, e := range allowNoExplanation {
				excluded[e] = true
			}
			report := func(c *ast.Comment, text, category string) {
				pass.Report(analysis.Diagnostic{Pos: c.Pos(), Message: text, Category: category})
			}
			for _, file := range pass.Files {
				for _, group := range file.Comments {
					for _, c := range group.List {
						checkNolintDirective(c, nolintOptions{requireExplanation, requireSpecific, allowUnused, excluded}, report)
					}
				}
			}
			return nil, nil
		},
	}
	l := &Linter{Name: "nolintlint", Reporter: true}
	l.Checks = []*Check{{Name: "directive", Analyzer: a, Default: true, Doc: "Report ill-formed, unspecific, unexplained or unused //nolint directives."}}
	l.Configure = func(opts map[string]map[string]any) error {
		for name, o := range opts {
			err := setOptions("nolintlint/"+name, o, map[string]any{
				"require-explanation":  &requireExplanation,
				"require-specific":     &requireSpecific,
				"allow-no-explanation": &allowNoExplanation,
				"allow-unused":         &allowUnused,
			})
			if err != nil {
				return err
			}
		}
		return nil
	}
	return l
}

type nolintOptions struct {
	requireExplanation, requireSpecific, allowUnused bool
	excluded                                         map[string]bool
}

func checkNolintDirective(c *ast.Comment, o nolintOptions, report func(c *ast.Comment, text, category string)) {
	text := c.Text
	if !nolintCommentPattern.MatchString(text) {
		return
	}
	leadingSpace := ""
	if m := nolintLeadingSpace.FindStringSubmatch(text); len(m) > 0 {
		leadingSpace = m[1]
	}
	directive := "//"
	if leadingSpace != "" {
		directive += " "
	}
	directive += strings.TrimSpace(strings.Split(strings.SplitN(text, ":", 2)[0], "//")[1])

	// A directive written as machine-readable has no space after the slashes.
	if leadingSpace != "" {
		expected := text[:2] + strings.TrimLeftFunc(text[2:], unicode.IsSpace)
		report(c, fmt.Sprintf("directive %#q should be written without leading space as %#q", text, expected), "")
	}

	full := nolintFullPattern.FindStringSubmatch(text)
	if len(full) == 0 {
		report(c, fmt.Sprintf("directive %#q should match `%s[:<comma-separated-linters>] [// <explanation>]`", text, directive), "")
		return
	}
	lintersText, explanation := full[1], full[2]

	var linters []string
	if lintersText != "" && !strings.HasPrefix(lintersText, "all") {
		for _, name := range strings.Split(lintersText, ",") {
			if name = strings.TrimSpace(name); name != "" {
				linters = append(linters, name)
			}
		}
	}

	if o.requireSpecific && len(linters) == 0 {
		report(c, fmt.Sprintf("directive %#q should mention specific linter such as `%s:my-linter`", text, directive), "")
	}

	if !o.allowUnused {
		if len(linters) == 0 {
			report(c, fmt.Sprintf("directive %#q is unused", text), NolintExpectPrefix)
		}
		for _, linter := range linters {
			report(c, fmt.Sprintf("directive %#q is unused for linter %q", text, linter), NolintExpectPrefix+linter)
		}
	}

	if o.requireExplanation && (explanation == "" || strings.TrimSpace(explanation) == "//") {
		needs := len(linters) == 0
		for _, l := range linters {
			if !o.excluded[l] {
				needs = true
				break
			}
		}
		if needs {
			without := nolintBlankExplanation.ReplaceAllString(text, "")
			report(c, fmt.Sprintf("directive %#q should provide explanation such as `%s // this is why`", text, without), "")
		}
	}
}
