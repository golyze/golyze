package cli

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const unreadNote = "golyze: golyze.yaml is not read: rename it to .golyze.yaml\n"

func TestCommandsNameAConfigurationThatIsNotRead(t *testing.T) {
	repository(t, map[string]string{
		"go.mod":      "module example.com/m\n\ngo 1.27\n",
		"golyze.yaml": "rules: {staticcheck/S1002: error}\n",
		"a.go":        "package m\n\n" + boolComparison,
	})
	for _, args := range [][]string{{"config", "show", "a.go"}, {"explain", "staticcheck/S1002"}, {"baseline"}, {"baseline", "update"}} {
		if code, _, stderr := run(args...); code != 0 || strings.Count(stderr, unreadNote) != 1 {
			t.Errorf("%v: exit %d, stderr %q", args, code, stderr)
		}
	}
	for _, args := range [][]string{{"rule", "sample", "local/x"}, {"rule", "held", "local/x"}, {"feedback", "local/x", "a.go:3", "--useful"}, {"rule", "stats", "local/x"}} {
		if code, _, stderr := run(args...); code != 2 || !strings.HasPrefix(stderr, unreadNote+"golyze: unknown rule") {
			t.Errorf("%v: exit %d, stderr %q", args, code, stderr)
		}
	}
	for _, args := range [][]string{{"rule", "stats"}, {"rule", "demote"}} {
		if code, _, stderr := run(args...); code != 0 || strings.Count(stderr, unreadNote) != 1 {
			t.Errorf("%v: exit %d, stderr %q", args, code, stderr)
		}
	}
	if err := os.Rename("golyze.yaml", "other.yaml"); err != nil {
		t.Fatal(err)
	}
	put(t, map[string]string{"golyze.yaml": "rules: {}\n"})
	if _, _, stderr := run("config", "show", "--config=other.yaml", "a.go"); strings.Contains(stderr, "is not read") {
		t.Errorf("with --config: %q", stderr)
	}
}

func TestInitRefusesBesideAConfigurationThatIsNotRead(t *testing.T) {
	initRepo(t, map[string]string{"golyze.yml": "rules: {}\n", "sub/go.mod": goMod, "sub/a.go": "package m\n"})
	t.Chdir("sub")
	wantInit(t, 2, "golyze: ../golyze.yml is not read: rename it to .golyze.yaml, or remove it; nothing was written\n")
	if _, err := os.Stat(".golyze.yaml"); err == nil {
		t.Error("golyze init wrote a .golyze.yaml")
	}
	if code, _, stderr := run("init", "--own-config"); code != 0 {
		t.Errorf("--own-config: exit %d, %s", code, stderr)
	}
}

func TestLSPNamesAConfigurationThatIsNotRead(t *testing.T) {
	module(t, map[string]string{"go.mod": goMod, "sub/a.go": "package sub\n", "golyze.yaml": "rules: {}\n"})
	dir := workingDir(t)
	path := filepath.Join(dir, "sub/a.go")
	e := startEditor(t, "", false, dir)
	e.opens(path, "package sub\n")
	e.settle()
	want := "golyze: " + filepath.Join(dir, "golyze.yaml") + " is not read: rename it to .golyze.yaml"
	if !slices.Contains(e.messages, want) {
		t.Errorf("messages %q, want %q", e.messages, want)
	}
	n := len(e.messages)
	e.saves(path, "package sub\n")
	e.settle()
	if len(e.messages) != n {
		t.Errorf("said again: %q", e.messages)
	}
}
