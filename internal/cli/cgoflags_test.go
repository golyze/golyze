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
		"go.mod":       goMod,
		".golyze.yaml": "rules:\n  govet/unusedresult: error\n",
		"a/a.go":       cgoFile("a", harmlessFlag),
		"b/b.go":       "package b\n\nimport \"example.com/m/a\"\n\nfunc W() int { return a.V() }\n",
	})
	t.Setenv("GOLYZE_CACHE", t.TempDir())
	check := func(name string, fails bool) {
		t.Helper()
		code, stdout, stderr := run("run", "./...")
		if refused := strings.Contains(stdout, "a/a.go:5:8: cgo: invalid flag in #cgo CFLAGS: "+harmlessFlag); refused != fails || code != map[bool]int{true: 1}[fails] {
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
