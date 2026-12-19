package linters

import (
	"testing"

	"github.com/Antonboom/testifylint/analyzer"
)

func TestThelperCheck(t *testing.T) {
	for msg, want := range map[string]string{
		"parameter *testing.T should be the first or after context.Context": "t_first",
		"parameter testing.TB should have name tb":                          "tb_name",
		"test helper function should start from b.Helper()":                 "b_begin",
		"parameter *testing.F should have name f":                           "f_name",
		"something else": "",
	} {
		if got := thelperCheck(msg); got != want {
			t.Errorf("thelperCheck(%q) = %q, want %q", msg, got, want)
		}
	}
}

// Each testifylint check name must be a checker the upstream analyzer knows.
func TestTestifylintCheckerNames(t *testing.T) {
	l := Get("testifylint")
	if len(l.Checks) != len(testifylintCheckers) {
		t.Fatal("checks and checkers differ")
	}
	for _, name := range testifylintCheckers {
		if err := analyzer.New().Flags.Set("enable", name); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	probe := testifylintLinter()
	if err := probe.Configure(map[string]map[string]any{
		"formatter":     {"require-f-funcs": true},
		"require-error": {"fn-pattern": "^Error$"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := probe.Configure(map[string]map[string]any{"empty": {"x": true}}); err == nil {
		t.Fatal("unknown option accepted")
	}
}

func TestSpanMessages(t *testing.T) {
	if !spanEnd.MatchString("span.End is not called on all paths, possible memory leak") ||
		!spanEnd.MatchString("return can be reached without calling span.End") ||
		spanEnd.MatchString("return can be reached without calling span.SetStatus") ||
		!spanSetStatus.MatchString("return can be reached without calling span.SetStatus") {
		t.Fatal("span messages misclassified")
	}
}
