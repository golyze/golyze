package cli

import (
	"strings"
	"testing"
)

func TestRunTiming(t *testing.T) {
	t.Setenv("GOLYZE_CACHE", t.TempDir())
	t.Chdir(t.TempDir())
	put(t, map[string]string{
		"go.mod":      "module example.com/m\n\ngo 1.27\n",
		"golyze.yaml": "rules:\n  govet/assign: error\n",
		"m.go":        "package m\n\nfunc f(a int) {\n\ta = a\n}\n",
	})
	code, want, stderr := run("run", "--no-cache", "--format", "text")
	if code != 1 || !strings.Contains(want, "govet/assign") || stderr != "" {
		t.Fatalf("without --timing: exit %d, stdout %q, stderr %q", code, want, stderr)
	}
	const times, phases = "linter govet", "parse"
	for _, c := range []struct {
		flags         []string
		times, phases bool
	}{
		{[]string{"--timing"}, true, false},
		{[]string{"-v"}, false, false},
		{[]string{"-v", "--timing"}, true, true},
	} {
		code, stdout, stderr := run(append([]string{"run", "--no-cache", "--format", "text"}, c.flags...)...)
		if code != 1 || stdout != want {
			t.Errorf("%q: exit %d, stdout %q, want exit 1 and %q", c.flags, code, stdout, want)
		}
		if strings.Contains(stderr, times) != c.times || strings.Contains(stderr, phases) != c.phases {
			t.Errorf("%q: stderr %q, want times: %t, phases: %t", c.flags, stderr, c.times, c.phases)
		}
	}
}
