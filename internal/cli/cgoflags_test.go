package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// harmlessFlag is a compiler flag that is not among those of the go command.
const harmlessFlag = "-fno-ident"

// recordCompiler makes a script the C compiler, and returns a function that
// tells whether flag was among the arguments of any call.
func recordCompiler(t *testing.T, flag string) func() bool {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the compiler is a shell script")
	}
	out, err := exec.Command("go", "env", "CC").Output()
	if err != nil {
		t.Skip(err)
	}
	cc, err := exec.LookPath(strings.TrimSpace(string(out)))
	if err != nil {
		t.Skip("no C compiler:", err)
	}
	dir := t.TempDir()
	script, log := filepath.Join(dir, "cc"), filepath.Join(dir, "log")
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho \"$@\" >>'"+log+"'\nexec '"+cc+"' \"$@\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CC", script)
	t.Setenv("CGO_ENABLED", "1")
	return func() bool {
		b, err := os.ReadFile(log)
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		return strings.Contains(string(b), flag)
	}
}

func cgoFile(pkg, flag string) string {
	return "package " + pkg + "\n\n// #cgo CFLAGS: " + flag + "\n// #define VAL 7\nimport \"C\"\n\nfunc V() int { return C.VAL }\n"
}

// A run that fails for a flag must not leave results behind that a second run
// with the same cache would show without the error.
func TestRunRefusesCgoFlagEachTime(t *testing.T) {
	reached := recordCompiler(t, harmlessFlag)
	module(t, map[string]string{
		"go.mod":      goMod,
		"golyze.yaml": "rules:\n  errcheck/unchecked-error: error\n",
		"a/a.go":      cgoFile("a", harmlessFlag),
		"b/b.go":      "package b\n\nimport \"example.com/m/a\"\n\nfunc W() int { return a.V() }\n",
	})
	t.Setenv("GOLYZE_CACHE", t.TempDir())
	check := func(name string, fails bool) {
		t.Helper()
		code, stdout, stderr := run("run", "./...")
		if refused := strings.Contains(stderr, "invalid flag in #cgo CFLAGS: "+harmlessFlag); refused != fails || (code == 0) == fails {
			t.Errorf("%s: exit %d, stdout %q, stderr %q", name, code, stdout, stderr)
		}
	}
	check("first run", true)
	check("second run", true)
	if reached() {
		t.Error("the flag reached the compiler")
	}
	t.Setenv("CGO_CFLAGS_ALLOW", harmlessFlag)
	check("allowed by the user", false)
	t.Setenv("CGO_CFLAGS_ALLOW", "")
	check("no longer allowed", true)
}

// The examples of a rule can import packages of the repository, which the
// source importer of the standard library loads.
func TestRuleTestRefusesCgoFlag(t *testing.T) {
	const rule = "message: Do not call V.\nhint: Call W.\npattern: a.V()\nexamples:\n  valid:\n    - var _ = a.W()\n  invalid:\n    - |\n      package p\n\n      import \"example.com/m/%\"\n\n      var _ = a.V()\n"
	for _, tc := range []struct {
		name, imported, flag, disallow string
		fails                          bool
	}{
		{"allowed flag", "a", "-DX=1", "", false},
		{"refused flag", "a", harmlessFlag, "", true},
		{"refused flag in a dependency", "b", harmlessFlag, "", true},
		{"flag that the user refuses", "a", "-DX=1", "-DX=1", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reached := recordCompiler(t, tc.flag)
			t.Setenv("CGO_CFLAGS_DISALLOW", tc.disallow)
			module(t, map[string]string{
				"go.mod":               goMod,
				"golyze.yaml":          "rules: {}\n",
				"a/a.go":               cgoFile("a", tc.flag),
				"b/b.go":               "package a\n\nimport \"example.com/m/a\"\n\nfunc V() int { return a.V() }\n",
				"c/c.go":               "package c\n\nimport \"example.com/m/" + tc.imported + "\"\n\nvar _ = a.V()\n",
				".golyze/rules/x.yaml": strings.Replace(rule, "%", tc.imported, 1),
			})
			code, stdout, stderr := run("rule", "test")
			if refused := strings.Contains(stdout, "cgo example.com/m/a: a #cgo line has a flag that the go command may refuse"); refused != tc.fails || (code == 0) == tc.fails {
				t.Errorf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
			}
			// The other commands that load what a file imports. They check it
			// alone when its package does not load.
			for _, args := range [][]string{{"rule", "ast", "c/c.go"}, {"rule", "try", ".golyze/rules/x.yaml", "c/c.go"}} {
				code, stdout, stderr := run(args...)
				// The path does not run into a message without a position.
				if (code == 2) != tc.fails || (args[1] == "try" && strings.Contains(stderr, "c.go:cgo")) {
					t.Errorf("%q: exit %d, stdout %q, stderr %q", args, code, stdout, stderr)
				}
			}
			if reached() != !tc.fails {
				t.Errorf("the flag reached the compiler: %v", reached())
			}
		})
	}
}
