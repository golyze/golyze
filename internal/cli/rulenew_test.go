package cli

import (
	"errors"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/golyze/golyze/internal/pattern"
)

const newRulePath = ".golyze/rules/x.yaml"

// A new rule passes its examples before any edit, with golyze.yaml or without.
func TestRuleNewThenRuleTest(t *testing.T) {
	for name, files := range map[string]map[string]string{
		"without golyze.yaml": {"go.mod": goMod},
		"with golyze.yaml":    {"go.mod": goMod, "golyze.yaml": "rules: {}\n"},
		"beside a Go module without Go files": {
			"go.mod": goMod, "golyze.yaml": "rules: {}\n",
			".golyze/rules/go.mod": "module example.com/m/rules\n\ngo 1.27\n",
		},
	} {
		t.Run(name, func(t *testing.T) {
			module(t, files)
			code, stdout, stderr := run("rule", "new", "x")
			if code != 0 || !strings.HasPrefix(stdout, "wrote "+filepath.FromSlash(newRulePath)+"\nnext: ") {
				t.Fatalf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
			}
			code, stdout, stderr = run("rule", "test")
			if code != 0 || stdout != "ok   local/x (1 invalid, 1 valid)\n" {
				t.Errorf("rule test: exit %d, stdout %q, stderr %q", code, stdout, stderr)
			}
		})
	}
}

func TestRuleNewNextStep(t *testing.T) {
	for name, tc := range map[string]struct {
		files map[string]string
		in    string
		want  []string
	}{
		"at a module root without golyze.yaml": {
			files: map[string]string{"go.mod": goMod},
			want:  []string{"run `golyze init`", "add to golyze.yaml:\nrules:\n  local/x: shadow\n"},
		},
		"below a module root without golyze.yaml": {
			files: map[string]string{"go.mod": goMod, "a/a.go": "package a\n"},
			in:    "a",
			want:  []string{"create golyze.yaml here", "    - golyze:recommended\n", "    local/x: shadow\n", "golyze/missing-baseline"},
		},
		"with golyze.yaml": {
			files: map[string]string{"go.mod": goMod, "golyze.yaml": "rules: {}\n"},
			want:  []string{"add local/x: shadow under rules in golyze.yaml\n"},
		},
		"golyze.yaml above": {
			files: map[string]string{"go.mod": goMod, "golyze.yaml": "rules: {}\n", "a/a.go": "package a\n"},
			in:    "a",
			want:  []string{"wrote ../.golyze/rules/x.yaml\n", "under rules in ../golyze.yaml\n"},
		},
		"turned off": {
			files: map[string]string{"go.mod": goMod, "golyze.yaml": "rules:\n  local/x: off\n"},
			want:  []string{"golyze.yaml turns local/x off"},
		},
		"already named": {
			files: map[string]string{"go.mod": goMod, "golyze.yaml": "rules:\n  local/x: error\n"},
			want:  []string{"golyze.yaml already names local/x\n"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			module(t, tc.files)
			if tc.in != "" {
				t.Chdir(tc.in)
			}
			code, stdout, stderr := run("rule", "new", "x")
			if code != 0 {
				t.Fatalf("exit %d, stderr %q", code, stderr)
			}
			for _, want := range tc.want {
				if !strings.Contains(filepath.ToSlash(stdout), want) {
					t.Errorf("stdout has no %q:\n%s", want, stdout)
				}
			}
		})
	}
}

func TestRuleNewUsageErrors(t *testing.T) {
	const rule = "message: m\nhint: h\npattern: f()\n"
	for name, tc := range map[string]struct {
		files map[string]string
		arg   string
		want  string
	}{
		"upper case":                   {arg: "No", want: "cannot name a rule"},
		"a path":                       {arg: "../x", want: "cannot name a rule"},
		"underscore":                   {arg: "a_b", want: "cannot name a rule"},
		"empty":                        {arg: "", want: "cannot name a rule"},
		"existing":                     {arg: "x", files: map[string]string{newRulePath: rule}, want: "already exists"},
		"existing without golyze.yaml": {arg: "x", files: map[string]string{"golyze.yaml": "", newRulePath: rule}, want: "already exists"},
		"extended": {
			arg:  "x",
			want: "local/x is already a rule",
			files: map[string]string{
				"golyze.yaml":                 "extends: [./shared/golyze.yaml]\n",
				"shared/golyze.yaml":          "rules: {}\n",
				"shared/.golyze/rules/x.yaml": rule,
			},
		},
		"broken golyze.yaml": {arg: "x", files: map[string]string{"golyze.yaml": "nope: 1\n"}, want: "nope"},
	} {
		t.Run(name, func(t *testing.T) {
			files := map[string]string{"go.mod": goMod}
			maps.Copy(files, tc.files)
			module(t, files)
			code, stdout, stderr := run("rule", "new", tc.arg)
			if code != 2 || stdout != "" || !strings.Contains(stderr, tc.want) {
				t.Errorf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
			}
			if got, err := os.ReadFile(newRulePath); err == nil && string(got) != tc.files[newRulePath] {
				t.Errorf("%s was written:\n%s", newRulePath, got)
			}
		})
	}
}

// The lines printed for a module without golyze.yaml work after golyze init.
func TestRuleNewThenInit(t *testing.T) {
	module(t, map[string]string{"go.mod": goMod, "a.go": "// Package m is m.\npackage m\n"})
	code, stdout, stderr := run("rule", "new", "x")
	_, rest, found := strings.Cut(stdout, "add to golyze.yaml:\n")
	lines, _, _ := strings.Cut(rest, "With a golangci-lint")
	if code != 0 || !found {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	if code, _, stderr = run("init"); code != 0 {
		t.Fatalf("init: exit %d, stderr %q", code, stderr)
	}
	b, err := os.ReadFile("golyze.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("golyze.yaml", append(b, lines...), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, stdout, stderr = run("run"); code != 0 {
		t.Errorf("run: exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
}

func TestRuleNewTwice(t *testing.T) {
	module(t, map[string]string{"go.mod": goMod})
	if code, _, stderr := run("rule", "new", "x"); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
	if err := os.WriteFile(newRulePath, []byte("edited\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, _, _ := run("rule", "new", "x"); code != 2 {
		t.Errorf("exit %d", code)
	}
	if got, err := os.ReadFile(newRulePath); err != nil || string(got) != "edited\n" {
		t.Errorf("the file is %q, %v", got, err)
	}
}

// A file where the rule directory goes is no existing rule.
func TestRuleNewOverAFile(t *testing.T) {
	module(t, map[string]string{"go.mod": goMod, ".golyze/rules": ""})
	code, _, stderr := run("rule", "new", "x")
	if code != 3 || !strings.Contains(stderr, "cannot write") {
		t.Errorf("exit %d, stderr %q", code, stderr)
	}
}

// writeNewRule is what keeps a file that appears after the checks.
func TestWriteNewRule(t *testing.T) {
	for name, tc := range map[string]struct {
		link, to string
		ok       bool
	}{
		"a directory outside the module": {link: ".golyze", to: "../out"},
		"rules outside the module":       {link: ".golyze/rules", to: "../../out"},
		"a link to nowhere outside":      {link: newRulePath, to: "../../../out/x.yaml"},
		"a directory inside the module":  {link: ".golyze", to: "in", ok: true},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			t.Chdir(dir)
			for _, d := range []string{"m/in", "out"} {
				if err := os.MkdirAll(d, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			home := filepath.Join(dir, "m")
			link := filepath.Join(home, filepath.FromSlash(tc.link))
			if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(filepath.FromSlash(tc.to), link); err != nil {
				t.Skip(err)
			}
			err := writeNewRule(home, filepath.Join(home, filepath.FromSlash(newRulePath)))
			if (err == nil) != tc.ok {
				t.Errorf("err = %v", err)
			}
			if entries, _ := os.ReadDir("out"); len(entries) > 0 {
				t.Errorf("wrote outside the module: %v", entries)
			}
		})
	}
	t.Run("an existing file", func(t *testing.T) {
		home := t.TempDir()
		path := filepath.Join(home, filepath.FromSlash(newRulePath))
		if err := writeNewRule(home, path); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("edited\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := writeNewRule(home, path); !errors.Is(err, errRuleExists) {
			t.Errorf("err = %v", err)
		}
		if got, _ := os.ReadFile(path); string(got) == string(pattern.Template) {
			t.Error("the file was overwritten")
		}
	})
}

func TestRuleNewWithGoRules(t *testing.T) {
	bin := goRuleModule(t, `package rules

import "golang.org/x/tools/go/analysis"

var Analyzers = []*analysis.Analyzer{{Name: "r", Doc: "r", Run: func(*analysis.Pass) (any, error) { return nil, nil }}}
`)
	if out, code := exitOf(t, bin, "rule", "new", "r"); code != 2 || !strings.Contains(out, "local/r is already a Go rule") {
		t.Errorf("exit %d: %s", code, out)
	}
	if _, err := os.Stat(".golyze/rules/r.yaml"); err == nil {
		t.Error("the file was written")
	}
	if out, code := exitOf(t, bin, "rule", "new", "x"); code != 0 {
		t.Fatalf("exit %d: %s", code, out)
	}
	if out, code := exitOf(t, bin, "rule", "test"); code != 0 {
		t.Errorf("rule test: exit %d: %s", code, out)
	}
}

// exitOf runs bin and returns what it printed and its exit code.
func exitOf(t *testing.T, bin string, args ...string) (string, int) {
	t.Helper()
	cmd := exec.Command(bin, args...)
	out, _ := cmd.CombinedOutput()
	return string(out), cmd.ProcessState.ExitCode()
}
