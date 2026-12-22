package cli

import (
	"bytes"
	"flag"
	"io"
	"os"
	"slices"
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	for _, tc := range []struct {
		line    []string
		targets []string
		format  string
		all     bool
	}{
		{line: []string{"--format", "json", "a"}, targets: []string{"a"}, format: "json"},
		{line: []string{"a", "--format", "json", "b"}, targets: []string{"a", "b"}, format: "json"},
		{line: []string{"a", "-format=json"}, targets: []string{"a"}, format: "json"},
		{line: []string{"--all", "a"}, targets: []string{"a"}, all: true},
		{line: []string{"a", "--all=false", "b"}, targets: []string{"a", "b"}},
		{line: []string{"-", "--all"}, targets: []string{"-"}, all: true},
		{line: []string{"a", "--", "--all", "--", "b"}, targets: []string{"a", "--all", "--", "b"}},
		{line: []string{"a", "--format", "--", "b"}, targets: []string{"a", "b"}, format: "--"},
	} {
		fs := flag.NewFlagSet("t", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		format := fs.String("format", "", "")
		all := fs.Bool("all", false, "")
		targets, err := parse(fs, tc.line)
		if err != nil {
			t.Errorf("%q: %v", tc.line, err)
			continue
		}
		if !slices.Equal(targets, tc.targets) || *format != tc.format || *all != tc.all {
			t.Errorf("%q: targets %q, format %q, all %v", tc.line, targets, *format, *all)
		}
	}
}

// run calls Main and returns what it printed.
func run(args ...string) (code int, stdout, stderr string) {
	var out, errs bytes.Buffer
	code = Main(args, &out, &errs)
	return code, out.String(), errs.String()
}

func TestUnknownFlagAfterAnArgument(t *testing.T) {
	for _, c := range commands {
		args := append(strings.Fields(c.name), "arg", "--no-such-flag")
		code, stdout, stderr := run(args...)
		if code != 2 || stdout != "" || !strings.Contains(stderr, "not defined: -no-such-flag") {
			t.Errorf("%q: exit %d, stdout %q, stderr %q", args, code, stdout, stderr)
		}
	}
}

func TestRunFlagAfterTarget(t *testing.T) {
	module(t, map[string]string{
		"go.mod": "module example.com/m\n\ngo 1.25\n",
		"n.go":   "package m\n\nimport \"os\"\n\nfunc F() {\n\tos.Remove(\"x\")\n}\n",
	})
	code, stdout, stderr := run("run", "n.go", "--format", "json", "--no-cache")
	if code != 1 || !strings.HasPrefix(stdout, "{") || !strings.Contains(stdout, "errcheck/unchecked-error") {
		t.Errorf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
}

func TestMigrateFlagsAfterName(t *testing.T) {
	module(t, map[string]string{"c.yml": "version: \"2\"\n"})
	code, stdout, stderr := run("migrate", "golangci-lint", "-o", "-", "--config", "c.yml")
	if code != 0 || !strings.Contains(stdout, "rules:") {
		t.Errorf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	code, stdout, stderr = run("migrate", "golangci-lint", "c.yml", "-o", "-")
	if code != 2 || stdout != "" || !strings.Contains(stderr, "usage: golyze migrate golangci-lint") {
		t.Errorf("extra argument: exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
}

func TestRuleTryFlagAfterFiles(t *testing.T) {
	code, _, stderr := run("rule", "try", "rule.yaml", "f.go", "--no-such-flag")
	if code != 2 || !strings.Contains(stderr, "-no-such-flag") {
		t.Errorf("exit %d, stderr %q", code, stderr)
	}
	// After "--" the same words are arguments, one too many here.
	code, _, stderr = run("rule", "try", "--", "rule.yaml", "f.go", "--no-such-flag")
	if code != 2 || strings.Contains(stderr, "not defined") {
		t.Errorf("after --: exit %d, stderr %q", code, stderr)
	}
}

func TestCommandNames(t *testing.T) {
	for _, tc := range []struct {
		line string
		want string
	}{
		{"", "usage: golyze <command>\n\ncommands: run, rules, config, rule, migrate, version\n"},
		{"rule", "usage: golyze rule test [rule.yaml...] | golyze rule try <rule.yaml> <file.go>\n"},
		{"rule foo", "golyze: unknown rule command \"foo\"\n"},
		{"config", "usage: golyze config show [--config FILE] <file.go>\n"},
		{"migrate", "usage: golyze migrate golangci-lint [-config .golangci.yml] [-o golyze.yaml]\n"},
		{"lint ./...", "golyze: there is no \"lint\" command; use `golyze run` to lint\n"},
		{"frob", "golyze: unknown command \"frob\"; use `golyze run` to lint\n"},
	} {
		code, _, stderr := run(strings.Fields(tc.line)...)
		if code != 2 || stderr != tc.want {
			t.Errorf("golyze %s: exit %d, stderr %q", tc.line, code, stderr)
		}
	}
	for _, name := range []string{"version", "--version"} {
		if code, stdout, _ := run(name); code != 0 || stdout != "golyze "+version+"\n" {
			t.Errorf("golyze %s: exit %d, stdout %q", name, code, stdout)
		}
	}
}

// module makes a directory holding files the working directory.
func module(t *testing.T, files map[string]string) {
	t.Helper()
	t.Chdir(t.TempDir())
	t.Setenv("GOLYZE_CACHE", t.TempDir())
	for name, src := range files {
		if err := os.WriteFile(name, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestRunTargetThatMatchesNothing(t *testing.T) {
	module(t, map[string]string{"go.mod": "module example.com/m\n\ngo 1.25\n", "n.go": "package m\n"})
	code, stdout, stderr := run("run", "./nosuch/...", "--no-cache")
	if code != 2 || stdout != "" || !strings.Contains(stderr, "matches no packages") {
		t.Errorf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
}

func TestMigrateFindsTheConfiguration(t *testing.T) {
	module(t, map[string]string{".golangci.yaml": "version: \"2\"\n"})
	code, _, stderr := run("migrate", "golangci-lint")
	if code != 0 {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
	b, err := os.ReadFile("golyze.yaml")
	if err != nil || !strings.Contains(string(b), "rules:") {
		t.Errorf("golyze.yaml: %q, %v", b, err)
	}
}

func TestMigrateWithoutConfiguration(t *testing.T) {
	module(t, map[string]string{"go.mod": "module example.com/m\n"})
	code, _, stderr := run("migrate", "golangci-lint")
	if code != 2 || !strings.Contains(stderr, "-config") {
		t.Errorf("exit %d, stderr %q", code, stderr)
	}
	if _, err := os.Stat("golyze.yaml"); err == nil {
		t.Error("golyze.yaml was written")
	}
}

func TestMigrateLeavesAnExistingFile(t *testing.T) {
	module(t, map[string]string{".golangci.yml": "version: \"2\"\n", "golyze.yaml": "# mine\n"})
	code, stdout, stderr := run("migrate", "golangci-lint")
	if code != 2 || stdout != "" || !strings.Contains(stderr, "golyze.yaml already exists") || !strings.Contains(stderr, "-o") {
		t.Errorf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	if b, err := os.ReadFile("golyze.yaml"); err != nil || string(b) != "# mine\n" {
		t.Errorf("golyze.yaml: %q, %v", b, err)
	}
	if code, _, stderr := run("migrate", "golangci-lint", "-o", "other.yaml"); code != 0 {
		t.Errorf("with -o: exit %d, stderr %q", code, stderr)
	}
}
