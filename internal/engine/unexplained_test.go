package engine

import (
	"testing"

	"github.com/golyze/golyze/internal/report"
)

// No code is known that brings the finding out, since each cause found so far
// has one of its own.
func TestUnexplained(t *testing.T) {
	rule := report.Issue{Rule: "govet/printf", Linter: "govet", Level: "error"}
	for name, tc := range map[string]struct {
		issues     []report.Issue
		unanalyzed []string
		want       int
	}{
		"everything analyzed":        {nil, nil, 0},
		"no finding":                 {nil, []string{"a/a.go", "b/b.go"}, 1},
		"a finding of a rule":        {[]report.Issue{rule}, []string{"a/a.go"}, 1},
		"a type error":               {[]report.Issue{rule, {Rule: typecheckRule, Linter: "typecheck", Level: "error"}}, []string{"a/a.go"}, 0},
		"a syntax error of a target": {[]report.Issue{{Rule: syntaxRule, Linter: "typecheck", Level: "error"}}, []string{"a/a.go"}, 0},
	} {
		got := unexplained(tc.issues, tc.unanalyzed)
		if len(got) != tc.want {
			t.Errorf("%s: %d findings, want %d", name, len(got), tc.want)
		}
		for _, is := range got {
			if is.Level != "error" || is.Pos.Filename != "a/a.go" || is.Pos.Line != 1 {
				t.Errorf("%s: %+v", name, is)
			}
		}
	}
}
