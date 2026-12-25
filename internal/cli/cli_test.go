package cli

import (
	"bytes"
	"flag"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/golyze/golyze/internal/engine"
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
	return code, summarized(out.String()), summarized(errs.String())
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
		"n.go":   "package m\n\nimport \"errors\"\n\nfunc F() {\n\terrors.New(\"x\")\n}\n",
	})
	code, stdout, stderr := run("run", "n.go", "--format", "json", "--no-cache")
	if code != 1 || !strings.HasPrefix(stdout, "{") || !strings.Contains(stdout, "govet/unusedresult") {
		t.Errorf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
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

func TestIsServer(t *testing.T) {
	for args, want := range map[string]bool{"lsp": true, "run": false, "internal-lsp-check": false, "": false, "nosuch": false} {
		if got := IsServer(strings.Fields(args)); got != want {
			t.Errorf("IsServer(%q) = %v", args, got)
		}
	}
}

func TestCommandNames(t *testing.T) {
	for _, tc := range []struct {
		line string
		want string
	}{
		{"", "usage: golyze <command>\n\ncommands: run, init, explain, config, rule, approve, baseline, feedback, skill, lsp, version\n"},
		{"rule", "usage: golyze rule list | golyze rule test [rule.yaml...] | golyze rule try <rule.yaml> <file.go> | golyze rule ast <file.go>[:line] | golyze rule new <name> | golyze rule add <package>[@version] ... | golyze rule rename <old> <new> [--config FILE] | golyze rule sample <rule> [--config FILE] | golyze rule stats [<rule>] [--config FILE] [--format text|json] | golyze rule demote [--config FILE]\n"},
		{"rules", "golyze: there is no \"rules\" command; use `golyze rule list` to list the rules\n"},
		{"rule foo", "golyze: unknown rule command \"foo\"\n"},
		{"config", "usage: golyze config show [--config FILE] <file.go|go.mod> | golyze config schema\n"},
		{"migrate", "golyze: unknown command \"migrate\"; use `golyze run` to lint\n"},
		{"skill", "usage: golyze skill list | golyze skill get <name>\n"},
		{"lint ./...", "golyze: there is no \"lint\" command; use `golyze run` to lint\n"},
		{"frob", "golyze: unknown command \"frob\"; use `golyze run` to lint\n"},
	} {
		code, _, stderr := run(strings.Fields(tc.line)...)
		if code != 2 || stderr != tc.want {
			t.Errorf("golyze %s: exit %d, stderr %q", tc.line, code, stderr)
		}
	}
	for _, name := range []string{"version", "--version"} {
		if code, stdout, _ := run(name); code != 0 || stdout != "golyze "+version()+"\n" {
			t.Errorf("golyze %s: exit %d, stdout %q", name, code, stdout)
		}
	}
}

func TestHelp(t *testing.T) {
	for _, line := range []string{"--help", "-h", "help"} {
		code, stdout, stderr := run(strings.Fields(line)...)
		if code != 0 || stderr != "" {
			t.Errorf("golyze %s: exit %d, stderr %q", line, code, stderr)
		}
		for _, c := range commands {
			if listed := strings.Contains(stdout, "\n  "+c.name+" "); listed == c.hidden {
				t.Errorf("golyze %s lists %q: %v", line, c.name, listed)
			}
			if !c.hidden && c.about == "" {
				t.Errorf("golyze %s says nothing about %q", line, c.name)
			}
		}
	}
	for _, line := range []string{"rule --help", "help rule"} {
		code, stdout, _ := run(strings.Fields(line)...)
		if code != 0 || !strings.Contains(stdout, "\n  rule try ") || strings.Contains(stdout, "\n  run ") {
			t.Errorf("golyze %s: exit %d, stdout:\n%s", line, code, stdout)
		}
	}
	for _, c := range commands {
		for _, args := range [][]string{append(strings.Fields(c.name), "--help"), append([]string{"help"}, strings.Fields(c.name)...)} {
			if code, stdout, stderr := run(args...); code != 0 || stderr != "" || !strings.HasPrefix(stdout, "usage: "+c.usage+"\n") {
				t.Errorf("%q: exit %d, stdout %q, stderr %q", args, code, stdout, stderr)
			}
		}
	}
	if code, stdout, stderr := run("help", "frob"); code != 2 || stdout != "" || !strings.Contains(stderr, `unknown command "frob"`) {
		t.Errorf("golyze help frob: exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
}

const goMod = "module example.com/m\n\ngo 1.25\n"

// module makes a directory holding files the working directory. A test gets the
// output for people whoever runs it.
func module(t *testing.T, files map[string]string) {
	t.Helper()
	t.Chdir(t.TempDir())
	cacheDir := t.TempDir()
	t.Setenv("GOLYZE_CACHE", cacheDir)
	t.Cleanup(func() { checkRemoval(t, cacheDir) })
	for name, src := range files {
		if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
			t.Fatal(err)
		}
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

// config show from the command line: without a golyze.yaml, with --config,
// and on what exits 2.
func TestConfigShow(t *testing.T) {
	module(t, map[string]string{
		"go.mod":          "module example.com/m\n\ngo 1.25\n",
		"a.go":            "package m\n",
		"other.yaml":      "rules:\n  govet/printf: warning\n",
		"wrong.yaml":      "rules:\n  govet/prinft: warning\n",
		"testdata/x/f.go": "package x\n",
	})
	for _, tc := range []struct {
		args string
		code int
		want []string
	}{
		{"a.go", 0, []string{"configuration: golyze:recommended without the rules that need a baseline (there is no golyze.yaml)", "golyze:recommended\n"}},
		{"--config other.yaml a.go", 0, []string{"configuration: other.yaml", "govet/printf                warning  other.yaml:2"}},
		{"testdata/x/f.go", 0, []string{"note: it is under testdata/"}},
		{"--config wrong.yaml a.go", 2, []string{"did you mean govet/printf?"}},
		{"nothing.go", 2, []string{"nothing.go: no such file"}},
		{"testdata", 2, []string{"is a directory"}},
	} {
		code, stdout, stderr := run(append([]string{"config", "show"}, strings.Fields(tc.args)...)...)
		for _, want := range tc.want {
			if code != tc.code || !strings.Contains(stdout+stderr, want) {
				t.Errorf("config show %s: exit %d, want %d with %q:\n%s%s", tc.args, code, tc.code, want, stdout, stderr)
			}
		}
	}
	// Run from inside testdata, ./... lints the files there.
	t.Chdir("testdata/x")
	if code, stdout, stderr := run("config", "show", "f.go"); code != 0 || strings.Contains(stdout, "note:") {
		t.Errorf("from testdata: exit %d\n%s%s", code, stdout, stderr)
	}
}

// go.mod has no rule when none that can report there is on, and `ignores` can
// leave it out.
func TestConfigShowGoMod(t *testing.T) {
	module(t, map[string]string{
		"go.mod":    "module example.com/m\n\ngo 1.25\n",
		"a.go":      "package m\n",
		"off.yaml":  "rules:\n  govet/printf: error\n",
		"skip.yaml": "rules:\n  govet/printf: error\nignores: [go.mod]\n",
	})
	show := func(args ...string) string {
		code, stdout, stderr := run(append([]string{"config", "show"}, args...)...)
		if code != 0 {
			t.Errorf("config show %v: exit %d\n%s%s", args, code, stdout, stderr)
		}
		return stdout
	}
	if got := show("--config", "off.yaml", "go.mod"); !strings.HasSuffix(got, "files\n\nno rule that reports in go.mod is on\n") {
		t.Errorf("no rule:\n%s", got)
	}
	if got := show("--config", "skip.yaml", "go.mod"); !strings.Contains(got, `not linted: ignores "go.mod" (skip.yaml:3)`) {
		t.Errorf("ignored:\n%s", got)
	}
}

// A run judges golyze/weakened-config and golyze/missing-baseline by the module:
// no override or `ignores` turns them off for go.mod, and a record keeps their
// level.
func TestConfigShowGoModRulesOfTheModule(t *testing.T) {
	const base = "rules:\n  golyze/missing-baseline: warning\n  golyze/weakened-config: error\n"
	module(t, map[string]string{
		"go.mod":      "module example.com/m\n\ngo 1.25\n",
		"a.go":        "package m\n",
		"golyze.yaml": base,
		"over.yaml":   base + "overrides:\n  - files: [go.mod]\n    rules:\n      golyze/weakened-config: off\n      golyze/missing-baseline: off\n",
		"skip.yaml":   base + "ignores: [go.mod]\n",
	})
	show := func(args ...string) string {
		code, stdout, stderr := run(append([]string{"config", "show"}, args...)...)
		if code != 0 {
			t.Errorf("config show %v: exit %d\n%s%s", args, code, stdout, stderr)
		}
		return stdout
	}
	rules := func(path string) string {
		return "golyze/missing-baseline  warning  " + path + ":2\ngolyze/weakened-config   error    " + path + ":3\n"
	}
	const both = "golyze/missing-baseline and golyze/weakened-config"
	for path, note := range map[string]string{
		"over.yaml": "a run reports on go.mod when it lints a package of the module, not when it names only files; this does not hold for " + both,
		"skip.yaml": `ignores "go.mod" (skip.yaml:4) for every rule but ` + both,
	} {
		want := "configuration: " + path + "\n\nnote: " + note + "\n\n" + rules(path)
		if got := show("--config", path, "go.mod"); got != want {
			t.Errorf("%s:\n%s\nwant:\n%s", path, got, want)
		}
	}

	record(t, 0, "recorded 1 configuration in FILE\n", "--rules", "golyze/weakened-config")
	write := func(name, src string) {
		if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("golyze.yaml", "rules:\n  govet/printf: error\n")
	const line = "golyze/weakened-config  error    .golyze\n"
	if got := show("go.mod"); !strings.HasSuffix(got, line) {
		t.Errorf("lowered:\n%s\nwant:\n%s", got, line)
	}
	if code, stdout, stderr := run("run"); code != 1 || !strings.Contains(stdout, "(golyze/weakened-config)") {
		t.Errorf("run: exit %d\n%s%s", code, stdout, stderr)
	}
	// A module below is covered by the record.
	write("sub/go.mod", "module example.com/sub\n\ngo 1.25\n")
	write("sub/golyze.yaml", "rules:\n  golyze/missing-baseline: off\n")
	const covered = "golyze/missing-baseline  warning  ../.golyze\n"
	t.Chdir("sub")
	if got := show("go.mod"); !strings.HasSuffix(got, covered) {
		t.Errorf("covered:\n%s\nwant:\n%s", got, covered)
	}
}

// A file of the repository is quoted even without a line.
func TestFormatPlace(t *testing.T) {
	quote := printable
	for _, tc := range []struct {
		place engine.Place
		want  string
	}{
		{engine.Place{Source: "golyze:recommended"}, "golyze:recommended"},
		{engine.Place{Source: "a\nb", Extended: true}, `"a\nb" (extends)`},
		{engine.Place{Source: "a.yaml", Line: 2}, "a.yaml:2"},
	} {
		if got := formatPlace(tc.place, quote); got != tc.want {
			t.Errorf("%+v: %q, want %q", tc.place, got, tc.want)
		}
	}
}

// tree is the content of every file under the current directory.
func tree(t *testing.T) map[string]string {
	t.Helper()
	files := map[string]string{}
	if err := filepath.WalkDir(".", func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(path)
		files[path] = string(b)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return files
}

func TestRunDenyWarnings(t *testing.T) {
	for _, tc := range []struct {
		level      string
		code, deny int
	}{
		{level: "warning", code: 0, deny: 1},
		{level: "shadow", code: 0, deny: 0},
	} {
		module(t, map[string]string{
			"go.mod":      goMod,
			"golyze.yaml": "rules:\n  govet/unusedresult: " + tc.level + "\n",
			"n.go":        "package m\n\nimport \"errors\"\n\nfunc F() {\n\terrors.New(\"x\")\n}\n",
		})
		for _, format := range []string{"text", "json"} {
			args := []string{"run", "--format", format, "--no-cache"}
			code, stdout, stderr := run(args...)
			deny, denied, deniedErr := run(append(args, "--deny-warnings")...)
			if code != tc.code || deny != tc.deny {
				t.Errorf("%s %s: exit %d and %d with --deny-warnings, want %d and %d; stderr %q %q", tc.level, format, code, deny, tc.code, tc.deny, stderr, deniedErr)
			}
			// Only the json format shows shadow findings.
			shown := tc.level == "warning" || format == "json"
			if denied != stdout || strings.Contains(stdout, "govet/unusedresult") != shown {
				t.Errorf("%s %s: stdout %q, with --deny-warnings %q", tc.level, format, stdout, denied)
			}
		}
	}
}

// Trying a rule at shadow changes only the json output, and one at warning takes
// no line from an error.
func TestRunWithAnotherRuleOnTheLine(t *testing.T) {
	const on = "rules:\n  staticcheck/SA4017: error\n  golyze/foreign-suppression: warning\n  golyze/unused-suppression: error\n"
	module(t, map[string]string{
		"go.mod": goMod,
		"a.go":   "package m\n\nimport \"strings\"\n\nfunc keep(s string) string {\n\tprintln(s)\n\treturn s\n}\n\nfunc F(p string) { strings.ToUpper(p); keep(p) }\n\nfunc G(p string) {\n\tkeep(p) //nolint:errcheck\n\tprintln() //golyze:ignore govet/unusedresult\n}\n",
	})
	trial := func(level string) string {
		return "  govet/unusedresult: { level: \"" + level + "\", options: { funcs: [example.com/m.keep] } }\n"
	}
	alone := map[string]string{}
	for _, level := range []string{"off", "shadow", "warning"} {
		put(t, map[string]string{"golyze.yaml": on + trial(level)})
		for _, format := range []string{"text"} {
			code, stdout, stderr := run("run", "--format", format)
			if level == "off" {
				alone[format] = stdout
			}
			if code != 1 || !strings.Contains(stdout, "a.go:10:20: ") || strings.Contains(stdout, "a.go:10:40: ") || level == "shadow" && stdout != alone[format] {
				t.Errorf("%s %s: exit %d, stdout %q, stderr %q, with the rule off %q", level, format, code, stdout, stderr, alone[format])
			}
		}
	}
	put(t, map[string]string{"golyze.yaml": on + trial("shadow")})
	_, stdout, _ := run("run", "--format", "json")
	if strings.Count(stdout, `"shadow"`) != 2 || strings.Count(stdout, `"staticcheck/SA4017"`) != 1 {
		t.Errorf("json: %s", stdout)
	}
}

// What go cannot load ends the run with the code of wrong usage, and the
// message says why.
func TestRunCannotLoad(t *testing.T) {
	for name, tc := range map[string]struct {
		target, stderr string
		files          map[string]string
	}{
		"no go.mod":                    {"./x", "go.mod file not found", map[string]string{"x/x.go": "package x\n"}},
		"a go.mod that does not parse": {"./...", "errors parsing go.mod", map[string]string{"go.mod": "modul m\n", "m.go": "package m\n"}},
	} {
		t.Run(name, func(t *testing.T) {
			module(t, tc.files)
			code, stdout, stderr := run("run", tc.target)
			if code != 2 || stdout != "" || !strings.Contains(stderr, tc.stderr) {
				t.Errorf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
			}
		})
	}
}
