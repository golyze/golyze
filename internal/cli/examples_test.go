package cli

import (
	"os"
	"strings"
	"testing"
)

const examplesRule = `message: Do not call time.Now.
hint: h
pattern: time.Now()
examples:
  invalid: ["func f() { _ = time.Now() }"]
  valid: ["func f() { x := 1 }"]
`

func write(t *testing.T, name, src string) {
	t.Helper()
	if err := os.WriteFile(name, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestRunChecksExamples(t *testing.T) {
	const file = ".golyze/rules/no-time-now.yaml"
	broken := strings.Replace(examplesRule, "pattern: time.Now()", "pattern: time.Noww()", 1)
	module(t, map[string]string{
		"go.mod":      "module example.com/m\n\ngo 1.25\n",
		"m.go":        "package m\n\nimport \"time\"\n\nfunc F() time.Time { return time.Now() }\n",
		"golyze.yaml": "rules:\n  local/no-time-now: error\n",
		file:          examplesRule,
	})
	for _, step := range []struct {
		rule    string
		code    int
		checked bool
	}{
		{examplesRule, 1, true},
		{broken, 2, false},
		{broken, 2, false},
		{examplesRule, 1, false},
		{examplesRule + "# edited\n", 1, true},
	} {
		write(t, file, step.rule)
		code, stdout, stderr := run("run", "-v")
		if code != step.code || strings.Contains(stderr, "checked the examples of 1 ") != step.checked {
			t.Errorf("%q: exit %d, stderr %q", step.rule, code, stderr)
		}
		if code == 2 && (stdout != "" || !strings.Contains(stderr, ".golyze/rules/no-time-now.yaml: local/no-time-now: invalid[0] is not reported:\n      func f() { _ = time.Now() }")) {
			t.Errorf("broken rule: stdout %q, stderr %q", stdout, stderr)
		}
	}
	write(t, file, broken)
	write(t, "golyze.yaml", "rules:\n  local/no-time-now: off\n")
	if code, _, stderr := run("run"); code != 0 {
		t.Errorf("rule off: exit %d, stderr %q", code, stderr)
	}
}

// An example that needs more than the standard library says the same about a
// rule whatever the repository holds.
func TestRunLeavesOutExamplesOfTheRepository(t *testing.T) {
	const rule = `message: m
hint: h
pattern: $f()
where:
  f: { object: { in: [example.com/m/clock.Now] } }
examples:
  invalid:
    - "func f() { clock.Now() }"
    - "import \"example.com/m/clock\"\n\nfunc f() { clock.Now() }"
  valid:
    - "func f() { log.Info() }"
    - "func f() { time.Now() }"
`
	module(t, map[string]string{
		"go.mod":               "module example.com/m\n\ngo 1.25\n",
		"clock/clock.go":       "package clock\n\nfunc Now() {}\n",
		"golyze.yaml":          "rules:\n  local/r: error\n",
		".golyze/rules/r.yaml": rule,
	})
	for _, name := range []string{"Now", "Later"} {
		write(t, "clock/clock.go", "package clock\n\nfunc "+name+"() {}\n")
		if code, stdout, stderr := run("run", "--no-cache"); code != 0 {
			t.Errorf("%s: exit %d, stdout %q, stderr %q", name, code, stdout, stderr)
		}
	}
}
