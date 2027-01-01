package cli

import (
	"os"
	"strings"
	"testing"
)

const (
	guarded = "extends:\n  - golyze:recommended\n"
	ownRule = guarded + "rules:\n  local/noexit: error\n"
)

var (
	noExit     = rulesOf(callsRule{Name: "noexit", Func: "os.Exit", Message: "no exit"})
	weakerExit = rulesOf(callsRule{Name: "noexit", Func: "os.Exit", Message: "no exit", Except: "main"})
)

func removed(t *testing.T, names ...string) {
	t.Helper()
	for _, name := range names {
		if err := os.RemoveAll(name); err != nil {
			t.Fatal(err)
		}
	}
}

// wantFindings is wantRun without the notes.
func wantFindings(t *testing.T, what string, code int, want string, args ...string) {
	t.Helper()
	wantTwice(t, what, findingLines, code, want, args...)
}

func wantTwice(t *testing.T, what string, form func(string) string, code int, want string, args ...string) {
	t.Helper()
	for _, cache := range []string{"", ", from the cache"} {
		if !wantOutput(t, form, code, want, append([]string{"run"}, args...)...) {
			t.Logf("that was: %s%s", what, cache)
		}
	}
}

// wantOutput runs golyze and compares its exit code and the form of its output that a
// test is about, such as places or withoutNote.
func wantOutput(t *testing.T, form func(string) string, code int, want string, args ...string) bool {
	t.Helper()
	got, stdout, stderr := run(args...)
	if out := form(stdout); got != code || out != want {
		t.Errorf("golyze %s: exit %d, want %d\n%swant\n%sstderr: %s", strings.Join(args, " "), got, code, out, want, stderr)
		return false
	}
	return true
}

// wantQuiet is wantOutput for a run that prints nothing to the standard error.
func wantQuiet(t *testing.T, form func(string) string, code int, want string, args ...string) {
	t.Helper()
	got, stdout, stderr := run(args...)
	if out := form(stdout); got != code || out != want || stderr != "" {
		t.Errorf("golyze %s: exit %d, want %d; stderr %q; got:\n%swant:\n%s", strings.Join(args, " "), got, code, stderr, out, want)
	}
}

// places shortens the findings in an output to file:line rule.
func places(stdout string) string { return message.ReplaceAllString(stdout, "$1 $2") }

// findingLines returns the lines of an output but those of the notes.
func findingLines(stdout string) string {
	var out strings.Builder
	for line := range strings.Lines(places(withoutNote(stdout))) {
		if !strings.HasPrefix(line, "\t") {
			out.WriteString(line)
		}
	}
	return out.String()
}
