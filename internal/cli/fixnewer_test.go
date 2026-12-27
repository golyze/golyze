package cli

import (
	"fmt"
	"path/filepath"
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
	const file = "package m\n\nimport \"errors\"\n\nfunc G() error { return old() }\n\nfunc old() error { return errors.New(\"x\") }\n\nfunc fresh() error { return nil }\n" + old
	const tagged = "//go:build go1.20\n\n" + join
	for _, tc := range []struct {
		name, version, before, after string
		// stderr has the line about the fix that is left out, or is empty.
		stderr string
	}{
		{"newer than the module", "1.19", join, join, "golyze: the fix of local/r is left out at a.go:8: the code does not type-check with it (a.go:8 with the fixes: errors.Join requires go1.20 or later (module is go1.19))\n"},
		{"in the module's release", "1.20", join, joined, ""},
		{"in the file's release", "1.19", tagged, "//go:build go1.20\n\n" + joined, ""},
		{"used before the fix, which adds none", "1.19", file, strings.Replace(file, "return old()", "return fresh()", 1), ""},
		{"used before the fix, which adds one", "1.19", join + old, join + old, "golyze: the fix of local/r is left out at a.go:8: the code does not type-check with it (a.go:8 with the fixes: errors.Join requires go1.20 or later (module is go1.19))\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rule := callsRule{Name: "r", Func: "join", Fix: "errors.Join", Message: "call errors.Join"}
			if strings.Contains(tc.before, "func old()") {
				rule = callsRule{Name: "r", Func: "old", Fix: "fresh", Message: "call fresh"}
			}
			textModule(t, withRuleModules(t, map[string]string{
				"go.mod":       fmt.Sprintf("module example.com/m\n\ngo %s\n", tc.version),
				".golyze.yaml": "rules:\n  local/r: error\n",
				rulesFile:      rulesOf(rule),
				"a.go":         tc.before,
			}))
			_, stdout, stderr := runAsGolyze([]string{"run", "--fix-suggestions"})
			if stderr != tc.stderr {
				t.Errorf("stderr: %swant\n%s\nstdout: %s", stderr, tc.stderr, stdout)
			}
			wantFiles(t, map[string]string{"a.go": tc.after})
		})
	}
}

func TestLSPRefusesAFixNewerThanTheModule(t *testing.T) {
	const text = "package m\n\nimport \"errors\"\n\nfunc join(a, b error) error { return a }\n\nfunc F(err error) error {\n\treturn join(err, errors.New(\"x\"))\n}\n"
	module(t, withRuleModules(t, map[string]string{
		"go.mod":       "module example.com/m\n\ngo 1.19\n",
		".golyze.yaml": "rules:\n  local/r: error\n",
		rulesFile:      rulesOf(callsRule{Name: "r", Func: "join", Fix: "errors.Join", Message: "call errors.Join"}),
		"a.go":         "package m\n",
	}))
	path := filepath.Join(workingDir(t), "a.go")
	e := startEditor(t, "", false, workingDir(t))
	e.opens(path, "package m\n")
	e.saves(path, text)
	e.settle()
	got := e.actions(path)
	if len(got) != 1 {
		t.Fatalf("%+v", got)
	}
	if a := e.chooses(got[0]); a.Edit != nil {
		t.Errorf("the edit %+v", a.Edit)
	}
	want := "golyze did not apply the fix of local/r: example.com/m does not type-check with it: errors.Join requires go1.20 or later (module is go1.19)"
	if len(e.messages) != 1 || e.messages[0] != want {
		t.Errorf("messages %q, want %q", e.messages, want)
	}
}
