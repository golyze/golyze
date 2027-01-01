package cli

import (
	"fmt"
	"strings"
	"testing"
)

// go/types checks with the standard library of the installed Go, so a fix can
// write a symbol that the module's Go release does not have.
func TestRunFixLeavesOutNewerStandardLibrary(t *testing.T) {
	const join = "package m\n\nimport \"errors\"\n\nfunc join(a, b error) error { return a }\n\nfunc F(err error) error {\n\treturn join(err, errors.New(\"x\"))\n}\n"
	joined := strings.Replace(join, "return join(", "return errors.Join(", 1)
	// Code that has such a use already, which the installed Go builds.
	const old = "\nvar _ = errors.Join\n"
	const uses = "package m\n\nimport \"errors\"\n\nfunc G() error { return old() }\n\nfunc old() error { return errors.New(\"x\") }\n\nfunc fresh() error { return nil }\n" + old
	const tagged = "//go:build go1.20\n\n" + join
	leftOut := func(at string) string {
		return "golyze: the fix of local/r is left out at " + at + ": the code does not type-check with it (" + at + " with the fixes: errors.Join requires go1.20 or later (module is go1.19))\n"
	}
	type file struct{ before, after string }
	for version, tc := range map[string]struct {
		files map[string]file
		// stderr has the lines about the fixes that are left out.
		stderr string
	}{
		"1.19": {map[string]file{
			"newer/a.go":  {join, join},
			"tagged/a.go": {tagged, "//go:build go1.20\n\n" + joined},
			// Such a use is there before the fix, which adds none, or one more.
			"none/a.go": {uses, strings.Replace(uses, "return old()", "return fresh()", 1)},
			"one/a.go":  {join + old, join + old},
		}, leftOut("newer/a.go:8") + leftOut("one/a.go:8")},
		"1.20": {map[string]file{"a.go": {join, joined}}, ""},
	} {
		t.Run(version, func(t *testing.T) {
			before, after := map[string]string{
				"go.mod":       fmt.Sprintf("module example.com/m\n\ngo %s\n", version),
				".golyze.yaml": "rules:\n  local/r: error\n  local/old: error\n",
				rulesFile: rulesOf(callsRule{Name: "r", Func: "join", Fix: "errors.Join", Message: "call errors.Join"},
					callsRule{Name: "old", Func: "old", Fix: "fresh", Message: "call fresh"}),
			}, map[string]string{}
			for name, f := range tc.files {
				before[name], after[name] = f.before, f.after
			}
			textModule(t, withRuleModules(t, before))
			_, stdout, stderr := runAsGolyze([]string{"run", "--fix-suggestions"})
			if stderr != tc.stderr {
				t.Errorf("stderr: %swant\n%s\nstdout: %s", stderr, tc.stderr, stdout)
			}
			wantFiles(t, after)
		})
	}
}
