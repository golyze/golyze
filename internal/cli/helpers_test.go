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
	noExit     = rulesOf(callsRule{Name: "noexit", Func: "os.Exit", Message: "no exit", Hint: "return an error"})
	weakerExit = rulesOf(callsRule{Name: "noexit", Func: "os.Exit", Message: "no exit", Hint: "return an error", Except: "main"})
)

func removed(t *testing.T, names ...string) {
	t.Helper()
	for _, name := range names {
		if err := os.RemoveAll(name); err != nil {
			t.Fatal(err)
		}
	}
}

// wantFindings is wantRun without the lines of the hints.
func wantFindings(t *testing.T, what string, code int, want string, args ...string) {
	t.Helper()
	for range 2 { // the second answers from the cache
		got, stdout, stderr := run(append([]string{"run"}, args...)...)
		if out := findingLines(stdout); got != code || out != want {
			t.Errorf("%s: golyze run %s: exit %d, want %d\n%swant\n%sstderr: %s", what, strings.Join(args, " "), got, code, out, want, stderr)
		}
	}
}

// findingLines returns the lines of an output but those of the hints.
func findingLines(stdout string) string {
	var out strings.Builder
	for line := range strings.Lines(message.ReplaceAllString(withoutNote(stdout), "$1 $2")) {
		if !strings.HasPrefix(line, "\t") {
			out.WriteString(line)
		}
	}
	return out.String()
}
