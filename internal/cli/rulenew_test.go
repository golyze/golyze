package cli

import (
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/golyze/golyze/internal/rulemod"
)

const newRulePath = ".golyze/rules/x.go"

// A new rule passes its test before any edit, with .golyze.yaml or without.
func TestRuleNewThenGoTest(t *testing.T) {
	for name, files := range map[string]map[string]string{
		"without .golyze.yaml": {"go.mod": goMod},
		"with .golyze.yaml":    {"go.mod": goMod, ".golyze.yaml": "rules: {}\n"},
		"beside a Go module without Go files": {
			"go.mod": goMod, ".golyze.yaml": "rules: {}\n",
			".golyze/rules/go.mod": "module example.com/m/rules\n\ngo 1.27\n",
		},
	} {
		t.Run(name, func(t *testing.T) {
			module(t, files)
			code, stdout, stderr := run("rule", "new", "x")
			if code != 0 || !strings.HasPrefix(stdout, "wrote "+filepath.FromSlash(newRulePath)+", with a test in ") || !strings.Contains(stdout, "\nnext: edit the rule") {
				t.Fatalf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
			}
			test := exec.Command("go", "test", "-v", "./...")
			test.Dir = ".golyze/rules"
			if out, err := test.CombinedOutput(); err != nil || !strings.Contains(string(out), "--- PASS: TestX") {
				t.Errorf("go test: %v\n%s", err, out)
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
		"at a module root without .golyze.yaml": {
			files: map[string]string{"go.mod": goMod},
			want:  []string{"run `golyze init`", "add to .golyze.yaml:\nrules:\n  local/x: shadow\n"},
		},
		"below a module root without .golyze.yaml": {
			files: map[string]string{"go.mod": goMod, "a/a.go": "package a\n"},
			in:    "a",
			want:  []string{"create .golyze.yaml here", "    - golyze:recommended\n", "    local/x: shadow\n"},
		},
		"with .golyze.yaml": {
			files: map[string]string{"go.mod": goMod, ".golyze.yaml": "rules: {}\n"},
			want:  []string{"add local/x: shadow under rules in .golyze.yaml\n"},
		},
		".golyze.yaml above": {
			files: map[string]string{"go.mod": goMod, ".golyze.yaml": "rules: {}\n", "a/a.go": "package a\n"},
			in:    "a",
			want:  []string{"wrote ../.golyze/rules/x.go, ", "under rules in ../.golyze.yaml\n"},
		},
		"turned off": {
			files: map[string]string{"go.mod": goMod, ".golyze.yaml": "rules:\n  local/x: off\n"},
			want:  []string{".golyze.yaml turns local/x off"},
		},
		"already named": {
			files: map[string]string{"go.mod": goMod, ".golyze.yaml": "rules:\n  local/x: error\n"},
			want:  []string{".golyze.yaml already names local/x\n"},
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
	const goRule = "package rules\n"
	for name, tc := range map[string]struct {
		files map[string]string
		arg   string
		want  string
	}{
		"upper case":    {arg: "No", want: "cannot name a rule"},
		"a path":        {arg: "../x", want: "cannot name a rule"},
		"a hyphen":      {arg: "a-b", want: "as in a_b"},
		"a digit first": {arg: "1a", want: "start with a letter"},
		"empty":         {arg: "", want: "cannot name a rule"},
		"a file of the rules that golyze had before": {arg: "x", files: map[string]string{".golyze/rules/x.yaml": "message: m\n"}, want: "golyze reads no YAML files"},
		"a file without a go.mod":                    {arg: "x", files: map[string]string{newRulePath: goRule}, want: "no file of the package declares Analyzers"},
		"extended": {
			arg:  "x",
			want: "local/x is already a rule",
			files: map[string]string{
				".golyze.yaml":        "extends: [./shared/.golyze.yaml]\n",
				"shared/.golyze.yaml": "rules: {}\n",
				"shared/" + rulesFile: noCalls("x", "f"),
			},
		},
		"broken .golyze.yaml": {arg: "x", files: map[string]string{".golyze.yaml": "nope: 1\n"}, want: "nope"},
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

// The lines printed for a module without .golyze.yaml work after golyze init.
func TestRuleNewThenInit(t *testing.T) {
	module(t, map[string]string{"go.mod": goMod, "a.go": "// Package m is m.\npackage m\n"})
	code, stdout, stderr := run("rule", "new", "x")
	_, lines, found := strings.Cut(stdout, "add to .golyze.yaml:\n")
	if code != 0 || !found {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	if code, _, stderr = run("init"); code != 0 {
		t.Fatalf("init: exit %d, stderr %q", code, stderr)
	}
	b, err := os.ReadFile(".golyze.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(".golyze.yaml", append(b, lines...), 0o644); err != nil {
		t.Fatal(err)
	}
	// golyze run would replace the process of the test.
	if cfg, err := loadConfig("", "."); err != nil || !slices.Contains(cfg.Enabled(), "local/x") {
		t.Errorf("the configuration does not enable the rule: %v", err)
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
	if code != 2 || !strings.Contains(stderr, "not a directory") {
		t.Errorf("exit %d, stderr %q", code, stderr)
	}
}

// The names of Go rules come from their source, so nothing is built or run.
func TestRuleNewWithGoRules(t *testing.T) {
	module(t, goRuleFiles(t, `package rules

import "golang.org/x/tools/go/analysis"

func init() { panic("it ran") }

var Analyzers = []*analysis.Analyzer{{Name: "r", Doc: "r", Run: func(*analysis.Pass) (any, error) { return nil, nil }}}
`))
	if code, stdout, stderr := run("rule", "new", "r"); code != 2 || stdout != "" || !strings.Contains(stderr, "local/r is already a rule") {
		t.Errorf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	if code, _, stderr := run("rule", "new", "x"); code != 0 {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	if b, err := os.ReadFile(".golyze/rules/rules.go"); err != nil || !strings.Contains(string(b), "X}") {
		t.Errorf("rules.go has no X: %v\n%s", err, b)
	}
}

// In a workspace, the go command refuses a module that is not listed there.
func TestRuleNewInAWorkspace(t *testing.T) {
	module(t, map[string]string{"go.mod": goMod, ".golyze.yaml": "rules: {}\n", "go.work": "go 1.27\n\nuse .\n"})
	if code, stdout, stderr := run("rule", "new", "x"); code != 0 || !strings.Contains(stdout, "run `GOWORK=off go test ./...` in .golyze/rules") {
		t.Errorf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
}

// A rule changes no file that its module only links to.
func TestRuleNewWithALinkedList(t *testing.T) {
	module(t, map[string]string{"go.mod": goMod, ".golyze.yaml": "rules: {}\n"})
	if code, _, stderr := run("rule", "new", "one"); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
	rules := filepath.Join(".golyze", "rules")
	if err := os.Rename(filepath.Join(rules, "rules.go"), "list.txt"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join("..", "..", "list.txt"), filepath.Join(rules, "rules.go")); err != nil {
		t.Skip(err)
	}
	before, err := os.ReadFile("list.txt")
	if err != nil {
		t.Fatal(err)
	}
	code, stdout, stderr := run("rule", "new", "two")
	want := "golyze: cannot write through a symbolic link that leads out of .golyze/rules, and nothing was changed: put a copy of the file in place of .golyze/rules/rules.go\n"
	if code != 2 || stdout != "" || filepath.ToSlash(stderr) != want {
		t.Errorf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	if after, err := os.ReadFile("list.txt"); err != nil || string(after) != string(before) {
		t.Errorf("the linked file changed: %v\n%s", err, after)
	}
}

// The module of golang.org/x/tools is one that golyze is built with.
func TestRuleAdd(t *testing.T) {
	version := toolsVersion()
	if version == "" {
		t.Fatal("the version of golang.org/x/tools is not known")
	}
	nilness := "golang.org/x/tools/go/analysis/passes/nilness@" + version
	module(t, map[string]string{"go.mod": goMod, ".golyze.yaml": "rules: {}\n"})
	code, stdout, stderr := run("rule", "add", nilness)
	want := "added nilness.Analyzer " + version + " to .golyze/rules/rules.go\nnext: add local/nilness: shadow under rules in .golyze.yaml\n"
	if code != 0 || filepath.ToSlash(stdout) != want || stderr != "" {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	if b, err := os.ReadFile(".golyze.yaml"); err != nil || string(b) != "rules: {}\n" {
		t.Errorf(".golyze.yaml is %q, %v", b, err)
	}
	before, err := os.ReadFile(".golyze/rules/rules.go")
	if err != nil {
		t.Fatal(err)
	}
	put(t, map[string]string{".golyze.yaml": "extends: [./shared/.golyze.yaml]\n", "shared/.golyze.yaml": "rules: {}\n", "shared/" + rulesFile: noCalls("lostcancel", "f")})
	for arg, want := range map[string]string{
		nilness: "already has nilness.Analyzer",
		"golang.org/x/tools/go/analysis/passes/lostcancel@" + version: "local/lostcancel is already a rule",
		"golang.org/x/tools/go/analysis/analysistest@" + version:      "no exported go/analysis analyzer",
	} {
		if code, stdout, stderr := run("rule", "add", arg); code != 2 || stdout != "" || !strings.Contains(stderr, want) {
			t.Errorf("%s: exit %d, stdout %q, stderr %q", arg, code, stdout, stderr)
		}
	}
	if after, err := os.ReadFile(".golyze/rules/rules.go"); err != nil || string(after) != string(before) {
		t.Errorf("rules.go changed: %v\n%s", err, after)
	}

	passes := "golang.org/x/tools/go/analysis/passes/"
	code, stdout, stderr = run("rule", "add", passes+"shadow@"+version, passes+"lostcancel@"+version, passes+"unusedwrite@"+version)
	want = "added shadow.Analyzer " + version + " to .golyze/rules/rules.go\nadded unusedwrite.Analyzer " + version + " to .golyze/rules/rules.go\n" +
		"next: add under rules in .golyze.yaml:\n  local/shadow: shadow\n  local/unusedwrite: shadow\n"
	if refused := passes + "lostcancel@" + version + ": local/lostcancel is already a rule"; code != 2 || filepath.ToSlash(stdout) != want || !strings.Contains(stderr, refused) {
		t.Errorf("several: exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
}

// Commands that run at the same time all add what they say they did.
func TestRuleNewAtTheSameTime(t *testing.T) {
	module(t, map[string]string{"go.mod": goMod, ".golyze.yaml": "rules: {}\n"})
	names := []string{"one", "two", "three"}
	var wait sync.WaitGroup
	for _, name := range names {
		wait.Go(func() {
			if code, _, stderr := run("rule", "new", name); code != 0 {
				t.Errorf("%s: exit %d, stderr %q", name, code, stderr)
			}
		})
	}
	wait.Wait()
	got, err := rulemod.Names([]string{filepath.Join(".golyze", "rules")})
	slices.Sort(got)
	if slices.Sort(names); err != nil || !slices.Equal(got, names) {
		t.Errorf("the rules are %q, %v", got, err)
	}
}

// What golyze prints for an analyzer whose name it cannot tell works in a
// module without .golyze.yaml too.
func TestNextForAnUnknownName(t *testing.T) {
	module(t, map[string]string{"go.mod": goMod})
	p, err := findRulePlace()
	if err != nil {
		t.Fatal(err)
	}
	if got := p.next([]string{"local/<name>"}, ""); !strings.Contains(got, "run `golyze init`") {
		t.Errorf("got %q", got)
	}
}

// Names that differ only in _ share the file of a rule.
func TestRuleNewWithATakenFileName(t *testing.T) {
	module(t, map[string]string{"go.mod": goMod})
	if code, _, stderr := run("rule", "new", "ab_c"); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
	before, err := os.ReadFile(".golyze/rules/rules.go")
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.FromSlash(".golyze/rules/abc.go") + " already exists; choose another name"
	if code, stdout, stderr := run("rule", "new", "a_bc"); code != 2 || stdout != "" || !strings.Contains(stderr, want) {
		t.Errorf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	if after, err := os.ReadFile(".golyze/rules/rules.go"); err != nil || string(after) != string(before) {
		t.Errorf("rules.go is %q, %v", after, err)
	}
}
