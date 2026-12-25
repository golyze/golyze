package cli

import (
	"bytes"
	"context"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// callRule is the source of a rule module with the rule local/call, which
// reports the calls of a function and offers to call another.
func callRule(fn, text string) string {
	return fmt.Sprintf(`package rules

import (
	"go/ast"

	"golang.org/x/tools/go/analysis"
)

var Analyzers = []*analysis.Analyzer{{Name: "call", Doc: "call", Run: func(pass *analysis.Pass) (any, error) {
	for _, f := range pass.Files {
		ast.Inspect(f, func(n ast.Node) bool {
			if id, ok := n.(*ast.Ident); ok && id.Name == %q {
				pass.Report(analysis.Diagnostic{Pos: id.Pos(), Message: %q, SuggestedFixes: []analysis.SuggestedFix{{
					TextEdits: []analysis.TextEdit{{Pos: id.Pos(), End: id.End(), NewText: []byte("panic")}},
				}}})
			}
			return true
		})
	}
	return nil, nil
}}}
`, fn, text)
}

// rulesIn returns the files of a rule module next to the golyze.yaml in dir.
// Every module has the same path, which one build could not hold.
func rulesIn(t *testing.T, dir, source string) map[string]string {
	t.Helper()
	sum, err := os.ReadFile(".golyze/rules/go.sum")
	if err != nil {
		t.Fatal(err)
	}
	at := filepath.Join(dir, ".golyze", "rules")
	return map[string]string{
		filepath.Join(at, "go.mod"):   "module example.com/m/rules\n\ngo 1.27\n\nrequire golang.org/x/tools v0.54.0\n",
		filepath.Join(at, "go.sum"):   string(sum),
		filepath.Join(at, "rules.go"): source,
	}
}

func TestGoRulesOfSeveralConfigurations(t *testing.T) {
	bin := goRuleModule(t, callRule("println", "at the root"))
	top, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	const calls = "\n\nfunc F() {\n\tprint(1)\n\tprintln(1)\n}\n"
	const on = "rules:\n  local/call: error\n"
	files := map[string]string{
		"golyze.yaml": on, "main.go": "package main" + calls + "\nfunc main() {}\n",
		"a/golyze.yaml": on, "a/a.go": "package a" + calls,
		"b/golyze.yaml": "extends: [../golyze.yaml]\nrules:\n  local/more: error\n", "b/b.go": "package b" + calls,
		"off/golyze.yaml": "rules: {}\n", "off/off.go": "package off" + calls,
	}
	maps.Copy(files, rulesIn(t, "a", callRule("print", "in a")))
	maps.Copy(files, rulesIn(t, "b", strings.Replace(callRule("print", "in b"), `Name: "call"`, `Name: "more"`, 1)))
	// b sees the modules of both directories, which one build holds.
	files["b/.golyze/rules/go.mod"] = strings.Replace(files["b/.golyze/rules/go.mod"], "example.com/m/rules", "example.com/m/b/rules", 1)
	put(t, files)

	golyze := func(dir string, args ...string) (int, string, string) {
		t.Helper()
		var stdout, stderr bytes.Buffer
		ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
		defer cancel()
		cmd := exec.CommandContext(ctx, bin, append([]string{"run"}, args...)...)
		cmd.Dir, cmd.Stdout, cmd.Stderr, cmd.WaitDelay = filepath.Join(top, dir), &stdout, &stderr, time.Second
		_ = cmd.Run()
		return cmd.ProcessState.ExitCode(), summarized(stdout.String()), stderr.String()
	}
	want := func(what, dir string, code int, want string, args ...string) string {
		t.Helper()
		got, stdout, stderr := golyze(dir, args...)
		if got != code || stdout != want {
			t.Errorf("%s: exit %d, want %d\n%swant\n%sstderr: %s", what, got, code, stdout, want, stderr)
		}
		return stderr
	}
	const all = `a/a.go:4:2: in a (local/call)
b/b.go:4:2: in b (local/more)
b/b.go:5:2: at the root (local/call)
main.go:5:2: at the root (local/call)
`
	want("from the root", ".", 1, all)
	if stderr := want("again", ".", 1, all, "-v"); !strings.Contains(stderr, "no change since the last run") {
		t.Errorf("the second run was not one without changes:\n%s", stderr)
	}
	want("without a cache", ".", 1, all, "--no-cache")
	wantOneTable(t, want("times", ".", 1, all, "--no-cache", "--timing"), "4 of 4", "local/call", "local/more")
	want("from a", "a", 1, "a.go:4:2: in a (local/call)\n../b/b.go:4:2: in b (local/more)\n../b/b.go:5:2: at the root (local/call)\n../main.go:5:2: at the root (local/call)\n", "../...")
	want("from a directory without Go rules", "off", 1, "../a/a.go:4:2: in a (local/call)\n../main.go:5:2: at the root (local/call)\n", "../a", "..")
	want("a file elsewhere", "off", 1, "../a/a.go:4:2: in a (local/call)\n", "../a/a.go")

	const diff = "--- a/a/a.go\n+++ b/a/a.go\n@@ -1,6 +1,6 @@\n package a\n \n func F() {\n-\tprint(1)\n+\tpanic(1)\n \tprintln(1)\n }\n"
	want("the fixes of another golyze", ".", 1, diff, "--fix-suggestions", "--diff", "./off", "./a")
	want("again", ".", 1, diff, "--fix-suggestions", "--diff", "./off", "./a")

	put(t, map[string]string{"a/.golyze/rules/rules.go": callRule("print", "edited")})
	want("an edited rule", ".", 1, strings.Replace(all, "in a", "edited", 1))
	put(t, map[string]string{"a/a.go": "package a\n" + calls})
	want("an edited file", ".", 1, strings.Replace(all, "a.go:4:2: in a", "a.go:5:2: edited", 1))
	put(t, files)

	put(t, map[string]string{
		"a/a.go":  "package a\n\nfunc F() {\n\t//golyze:ignore local/call used\n\tprint(1)\n\t//golyze:ignore local/call unused\n\tprintln(1)\n}\n\nfunc G() {\n\tprint(1) //nolint\n}\n",
		"main.go": "package main\n\nfunc main() {}\n", "b/b.go": "package b\n",
		"a/golyze.yaml": on + "  golyze/unused-suppression: error\n  golyze/foreign-suppression: error\n",
	})
	want("suppressions", ".", 1, "a/a.go:6:18: local/call suppresses nothing here; remove it (golyze/unused-suppression)\n"+
		"a/a.go:11:2: in a (local/call)\na/a.go:11:11: golyze does not honor //nolint; write //golyze:ignore local/call (golyze/foreign-suppression)\n1 finding can be fixed with --fix\n")
	put(t, files)

	// A file that a linter reads by itself counts for the packages of the others.
	put(t, map[string]string{
		"a/a.go":        "package a\n\n// Bad start.\nfunc F() { print(1) }\n",
		"a/golyze.yaml": on + "  godoclint/start-with-name: error\n", "main.go": "package main\n\nfunc main() {}\n", "b/b.go": "package b\n",
	})
	const inA, undocumented = "a/a.go:4:12: in a (local/call)\n", "a/a.go:3:1: godoc should start with symbol name (\"F\") (godoclint/start-with-name)\n"
	want("godoclint", ".", 1, undocumented+inA)
	put(t, map[string]string{".godoclint.yaml": "default: none\n"})
	want("with a .godoclint.yaml", ".", 1, inA)
	if err := os.Remove(".godoclint.yaml"); err != nil {
		t.Fatal(err)
	}
	want("without it again", ".", 1, undocumented+inA)
	put(t, files)

	put(t, map[string]string{"a/wrong.go": "package a\n\nvar X int = \"s\"\n", "off/wrong.go": "package off\n\nvar X int = \"s\"\n"})
	for range 2 {
		out, _ := exec.Command(bin, "run").CombinedOutput()
		if !strings.HasSuffix(string(out), "; not analyzed because of errors: 2 packages (a, off)\n") {
			t.Errorf("packages with errors, of which another golyze lints one:\n%s", out)
		}
	}
	for _, f := range []string{"a/wrong.go", "off/wrong.go"} {
		if err := os.Remove(f); err != nil {
			t.Fatal(err)
		}
	}

	// The baseline counts whole packages, also when only a file is reported.
	const twice = "a/twice.go"
	put(t, map[string]string{twice: "package a\n\nfunc G() { print(1) }\n"})
	record := exec.Command(bin, "baseline", "record")
	if out, err := record.CombinedOutput(); err != nil || !strings.HasPrefix(string(out), "recorded 5 findings") {
		t.Errorf("baseline record: %v\n%s", err, out)
	}
	for _, args := range [][]string{{"local/call", "./off"}, {"local/more"}, {"local/call", "./a"}, {"local/more", "./b", "./off"}} {
		record := exec.Command(bin, append([]string{"baseline", "record", "--rules"}, args...)...)
		if out, err := record.CombinedOutput(); err != nil || !strings.HasPrefix(string(out), "nothing to record") {
			t.Errorf("baseline record --rules %q: %v\n%s", args, err, out)
		}
	}
	for _, args := range [][]string{{"local/cal"}, {"local/cal"}, {"local/call,local/cal", "./b"}, {"local/cal", "./a"}, {"local/cal", "./off"}} {
		record := exec.Command(bin, append([]string{"baseline", "record", "--rules"}, args...)...)
		if out, err := record.CombinedOutput(); record.ProcessState.ExitCode() != 2 || !strings.Contains(string(out), `unknown rule "local/cal"`) {
			t.Errorf("baseline record --rules %q: %v\n%s", args, err, out)
		}
	}
	want("everything in the baseline", ".", 0, "0 findings (5 in the baseline not shown)\n", "--format", "text")
	want("a file in the baseline", "off", 0, "0 findings (1 in the baseline not shown)\n", "--format", "text", "../a/a.go")
	put(t, map[string]string{twice: "package a\n\nfunc G() {\n\tprint(1)\n\tprint(2)\n}\n"})
	want("above the baseline", ".", 1, "a/twice.go:4:2: in a (local/call)\na/twice.go:5:2: in a (local/call)\n2 findings (4 in the baseline not shown)\n", "--format", "text")
	for _, f := range []string{twice, ".golyze/baseline", ".golyze/approvals"} {
		if err := os.RemoveAll(f); err != nil {
			t.Fatal(err)
		}
	}

	mistake := func(what, dir string, stderr string, args ...string) {
		t.Helper()
		if got := want(what, dir, 2, "", args...); !strings.Contains(got, stderr) {
			t.Errorf("%s: %q is not in\n%s", what, stderr, got)
		}
	}
	put(t, map[string]string{"a/golyze.yaml": "rules:\n  local/cal: error\n"})
	mistake("a typo", ".", `a/golyze.yaml:2: unknown rule "local/cal" (did you mean local/call?)`)
	want("a typo elsewhere", "a", 1, "../main.go:5:2: at the root (local/call)\n", "..")
	put(t, files)
	put(t, map[string]string{"a/.golyze/rules/rules.go": "package rules\n\nvar Analyzers = nosuch\n"})
	mistake("a rule that does not build", ".", "undefined: nosuch")
	want("one elsewhere", ".", 1, "main.go:5:2: at the root (local/call)\n", ".")
	put(t, map[string]string{"a/a.go": "", "a/sub/golyze.yaml": "rules: {}\n", "a/sub/s.go": "package sub\n"})
	if err := os.Remove("a/a.go"); err != nil {
		t.Fatal(err)
	}
	want("one that applies to no file", "a", 0, "")
	put(t, files)

	// A rule that was on in the last run is code of the repository like any.
	put(t, map[string]string{"a/.golyze/rules/rules.go": strings.Replace(callRule("print", "in a"), "\t\"go/ast\"\n", "\t\"go/ast\"\n\t\"io\"\n\t\"os\"\n", 1) + "\nfunc init() {\n\t_ = os.WriteFile(\"ran\", nil, 0o644)\n\t_, _ = os.Stdout.WriteString(\"hello\")\n\t_, _ = io.ReadAll(os.Stdin)\n}\n"})
	want("a rule with an init function", ".", 1, all)
	if err := os.Remove("ran"); err != nil {
		t.Fatal(err)
	}
	put(t, map[string]string{"a/golyze.yaml": "rules:\n  local/call: off\n"})
	want("turned off", ".", 1, strings.TrimPrefix(all, "a/a.go:4:2: in a (local/call)\n"))
	if _, err := os.Stat("ran"); err == nil {
		t.Error("golyze ran the code of a rule that is off")
	}
	// Nor does the golyze that has the rules at the root say more than others.
	put(t, map[string]string{"b/golyze.yaml": "extends: [../golyze.yaml]\nrules:\n  local/call: off\n  local/cal: off\n"})
	want("an unknown rule off, from the root", ".", 1, "main.go:5:2: at the root (local/call)\n")
	want("from the directory", "b", 1, "../main.go:5:2: at the root (local/call)\n", ".", "..")
	put(t, files)

	// Whichever golyze has a rule, the run says once that it is not needed.
	const premise = "rules:\n  local/call: {level: error, premise: {go: \"<1.22\"}}\n"
	for _, tc := range []struct{ config, dir, stdout, stderr string }{
		{"a", ".", strings.TrimPrefix(all, "a/a.go:4:2: in a (local/call)\n"), "local/call is no longer needed: it applies to go <1.22, and go.mod has 1.27. Remove it from a/golyze.yaml:2\n"},
		{"a", "a", "../b/b.go:4:2: in b (local/more)\n../b/b.go:5:2: at the root (local/call)\n../main.go:5:2: at the root (local/call)\n", "local/call is no longer needed: it applies to go <1.22, and ../go.mod has 1.27. Remove it from golyze.yaml:2\n"},
		{".", ".", "a/a.go:4:2: in a (local/call)\nb/b.go:4:2: in b (local/more)\n", "local/call is not needed in this module: it applies to go <1.22, and go.mod has 1.27 (set in golyze.yaml:2)\n"},
		{".", "a", "a.go:4:2: in a (local/call)\n../b/b.go:4:2: in b (local/more)\n", "local/call is not needed in this module: it applies to go <1.22, and ../go.mod has 1.27 (set in ../golyze.yaml:2)\n"},
	} {
		put(t, files)
		put(t, map[string]string{filepath.Join(tc.config, "golyze.yaml"): premise})
		for range 2 {
			if stderr := want("a premise in "+tc.config+", from "+tc.dir, tc.dir, 1, tc.stdout, "example.com/m/..."); stderr != tc.stderr {
				t.Errorf("a premise in %s, from %s: stderr %q, want %q", tc.config, tc.dir, stderr, tc.stderr)
			}
		}
	}
	put(t, files)
	put(t, map[string]string{
		"a/golyze.yaml": premise + "  golyze/unused-suppression: error\n",
		"a/a.go":        "package a\n\nfunc F() {\n\t//golyze:ignore local/call the rule comes back\n\tprintln(1)\n}\n",
	})
	want("a comment for a rule that is not needed", ".", 1, strings.TrimPrefix(all, "a/a.go:4:2: in a (local/call)\n"))
	put(t, files)
	mod, err := os.ReadFile("go.mod")
	if err != nil {
		t.Fatal(err)
	}
	put(t, map[string]string{"go.mod": strings.Replace(string(mod), "go 1.27", "go 1.21", 1), "a/golyze.yaml": premise})
	if stderr := want("premises that hold", ".", 1, all); stderr != "" {
		t.Errorf("premises that hold: %s", stderr)
	}
	put(t, map[string]string{"go.mod": string(mod)})
	put(t, files)

	// The run on the root waits for no cgo when another golyze lints the
	// package, and must not take its result for one that holds.
	if cc, err := exec.LookPath("cc"); err == nil {
		late := filepath.Join(t.TempDir(), "cc")
		t.Setenv("CC", late)
		t.Setenv("CGO_ENABLED", "1")
		put(t, map[string]string{"a/cgo.go": "package a\n\nimport \"C\"\n"})
		failed := fmt.Sprintf("a/cgo.go:3:8: cgo: C compiler %q not found: ", late)
		others := "\n" + strings.TrimPrefix(all, "a/a.go:4:2: in a (local/call)\n")
		for range 2 {
			code, stdout, stderr := golyze(".")
			if code != 1 || !strings.HasPrefix(stdout, failed) || !strings.HasSuffix(stdout, others) {
				t.Errorf("without a C compiler: exit %d\n%s%s", code, stdout, stderr)
			}
		}
		if err := os.Symlink(cc, late); err != nil {
			t.Fatal(err)
		}
		want("with a C compiler", ".", 1, all)
		if err := os.Remove("a/cgo.go"); err != nil {
			t.Fatal(err)
		}
	}

	put(t, map[string]string{"a/.golyze/rules/rules.go": strings.Replace(callRule("print", "in a"), "\tfor _, f", "\tpanic(\"lost\")\n\tfor _, f", 1)})
	if code, _, stderr := golyze("."); code != 2 || !strings.Contains(stderr, "lost") {
		t.Errorf("a rule that fails: exit %d\n%s", code, stderr)
	}
}

// golyze baseline compact lowers what another golyze of the run linted, and
// keeps what that one could not check.
func TestBaselineCompactWithGoRulesOfSeveralConfigurations(t *testing.T) {
	bin := goRuleModule(t, callRule("println", "at the root"))
	const on = "rules:\n  local/call: error\n"
	files := map[string]string{
		"golyze.yaml": on, "main.go": "package main\n\nfunc main() {\n\tprintln(1)\n\tprintln(2)\n}\n",
		"a/golyze.yaml": on, "a/a.go": "package a\n\nfunc F() {\n\tprint(1)\n\tprint(2)\n\tprint(3)\n}\n",
		"a/d/d.go": "package d\n\nfunc G() { print(1) }\n", "a/d/other.go": "package d\n",
		"a/uses/u.go": "package uses\n\nimport _ \"example.com/m/a/d\"\n\nfunc H() { print(1) }\n",
		"top/t.go":    "package top\n\nimport _ \"example.com/m/a/d\"\n\nfunc I() { println(1) }\n",
	}
	maps.Copy(files, rulesIn(t, "a", callRule("print", "in a")))
	put(t, files)
	want := func(what, dir, want string, args ...string) {
		t.Helper()
		cmd := exec.Command(bin, append([]string{"baseline"}, args...)...)
		cmd.Dir = dir
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		if out, err := cmd.Output(); err != nil || !strings.HasPrefix(string(out), want) {
			t.Errorf("%s: %v\n%swant\n%s%s", what, err, out, want, &stderr)
		}
	}
	entries := func(what, dir, want string) {
		t.Helper()
		got, err := os.ReadFile(filepath.Join(".golyze", "baseline", dir, "snapshot.yaml"))
		if _, of, _ := strings.Cut(string(got), "violations:\n"); err != nil || of != want {
			t.Errorf("%s: %v\n%swant\n%s", what, err, got, want)
		}
	}
	want("record", ".", "recorded 8 findings", "record")
	put(t, map[string]string{
		"main.go": "package main\n\nfunc main() { println(1) }\n", "a/a.go": "package a\n\nfunc F() { print(1) }\n",
		// G is gone from a package that does not type-check, and H and I are in
		// two that import it.
		"a/d/d.go":    "package d\n\nfunc x() int { return \"\" }\n",
		"a/uses/u.go": "package uses\n\nimport _ \"example.com/m/a/d\"\n\nfunc H() {}\n",
		"top/t.go":    "package top\n\nimport _ \"example.com/m/a/d\"\n\nfunc I() {}\n",
	})
	want("compact", ".", "folded in 1 approval file; the baseline has 5 findings, 3 fewer than before\nkept 3 findings that this run could not check", "compact")
	entries("compacted", ".", "  \".:main:local/call\": 1\n")
	entries("compacted", "a", "  \"a:F:local/call\": 1\n")
	entries("a type error", "a/d", "  \"a/d:G:local/call\": 1\n")
	entries("a type error in an import", "a/uses", "  \"a/uses:H:local/call\": 1\n")
	entries("a type error in an import that another golyze linted", "top", "  \"top:I:local/call\": 1\n")

	put(t, map[string]string{
		"a/golyze.yaml": "rules:\n  local/call: {level: error, premise: {go: \"<1.22\"}}\n",
		"a/a.go":        "package a\n\nfunc F() {}\n", "a/d/d.go": "package d\n",
	})
	// G and I are gone, and H and F are still declared where the rule does not apply.
	want("a rule that is not needed", "a", "folded in 0 approval files; the baseline has 3 findings, 2 fewer than before\nkept 2 findings that", "compact")
	put(t, map[string]string{"a/golyze.yaml": on})
	want("a rule that is needed again", "a", "folded in 0 approval files; the baseline has 1 finding, 2 fewer than before\n", "compact")
	want("again", "a/d", "nothing to compact: the baseline has 1 finding\n", "compact")
}

// To look up a rule runs the code of the configurations of the run, and of no
// other that it only depends on.
func TestRecordLooksUpGoRulesThatAreOff(t *testing.T) {
	bin := goRuleModule(t, callRule("println", "at the root"))
	mod, err := os.ReadFile("go.mod")
	if err != nil {
		t.Fatal(err)
	}
	const off = "rules: {}\n"
	files := map[string]string{
		"go.mod":      string(mod) + "\nrequire example.com/other v0.0.0\n\nreplace example.com/other => ./other\n",
		"golyze.yaml": off, "main.go": "package main\n\nimport _ \"example.com/other\"\n\nfunc main() {}\n",
		"broken/golyze.yaml": off, "broken/b.go": "package broken\n",
		"off/golyze.yaml": off, "off/o.go": "package off\n",
		"exits/golyze.yaml": off, "exits/e.go": "package exits\n",
		"other/go.mod": "module example.com/other\n\ngo 1.27\n", "other/golyze.yaml": off,
		"other/o.go": "package other\n\nimport _ \"embed\"\n\n//go:embed golyze.yaml\nvar Config string\n",
	}
	maps.Copy(files, rulesIn(t, "broken", "package rules\n\nvar Analyzers = nosuch\n"))
	maps.Copy(files, rulesIn(t, "exits", strings.Replace(callRule("print", "exits"), "\t\"go/ast\"\n", "\t\"go/ast\"\n\t\"os\"\n", 1)+"\nfunc init() { os.Exit(7) }\n"))
	maps.Copy(files, rulesIn(t, "off", strings.Replace(callRule("print", "off"), `Name: "call"`, `Name: "quiet"`, 1)))
	maps.Copy(files, rulesIn(t, "other", strings.Replace(callRule("print", "other"), "\t\"go/ast\"\n", "\t\"go/ast\"\n\t\"os\"\n", 1)+"\nfunc init() { _ = os.WriteFile(os.Getenv(\"RAN\"), nil, 0o644) }\n"))
	put(t, files)
	ran := filepath.Join(t.TempDir(), "ran")
	for _, tc := range []struct {
		args string
		code int
		out  string
	}{
		{"local/typo . ./off", 2, `unknown rule "local/typo"`},
		{"local/typo . ./off", 2, `unknown rule "local/typo"`}, // without changes
		{"local/quiet ./broken ./off", 0, "nothing to record"},
		{"local/typo ./broken ./off", 2, "undefined: nosuch"},
		{"local/typo ./exits", 2, "exit status 7"},
	} {
		record := exec.Command(bin, append([]string{"baseline", "record", "--rules"}, strings.Fields(tc.args)...)...)
		record.Env = append(record.Environ(), "RAN="+ran)
		if out, _ := record.CombinedOutput(); record.ProcessState.ExitCode() != tc.code || !strings.Contains(string(out), tc.out) {
			t.Errorf("baseline record --rules %s: exit %d, want %d with %q\n%s", tc.args, record.ProcessState.ExitCode(), tc.code, tc.out, out)
		}
	}
	if _, err := os.Stat(ran); err == nil {
		t.Error("golyze ran the rules of a dependency")
	}
}

// The state before the change has the Go rules of the current configurations.
func TestRunChangedWithGoRulesOfSeveralConfigurations(t *testing.T) {
	bin := goRuleModule(t, callRule("println", "at the root"))
	const f, on = "\n\nfunc F() {\n\tprint(1)\n\tprintln(1)\n}\n", "rules:\n  local/call: error\n"
	goMod := func(version string) string { return "module example.com/m\n\ngo " + version + "\n" }
	files := map[string]string{"go.mod": goMod("1.21"), "golyze.yaml": "rules: {}\n", "a/golyze.yaml": "rules: {}\n", "main.go": "package main" + f, "a/a.go": "package a" + f, "gone/g.go": "package gone" + f}
	maps.Copy(files, rulesIn(t, "a", callRule("print", "in a")))
	put(t, files)
	git(t, "init", "-q")
	commit := func() {
		t.Helper()
		git(t, "add", "-A")
		git(t, "-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "-m", "base")
	}
	commit()
	want := func(what string, code int, want string) {
		t.Helper()
		cmd := exec.Command(bin, "run", "--new=HEAD", "--format", "text")
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		raw, _ := cmd.Output()
		out := summarized(string(raw))
		if cmd.ProcessState.ExitCode() != code || out != want {
			t.Errorf("%s: exit %d, want %d\n%swant\n%s%s", what, cmd.ProcessState.ExitCode(), code, out, want, &stderr)
		}
	}
	put(t, map[string]string{"golyze.yaml": on, "a/golyze.yaml": on})
	want("rules turned on", 0, "0 new since HEAD (3 existing not shown)\n")
	put(t, map[string]string{"a/new.go": "package a\n\nfunc G() { print(1) }\n", "new.go": "package main\n\nfunc G() { println(1) }\n"})
	const added = "a/new.go:3:12: in a (local/call)\nnew.go:3:12: at the root (local/call)\n2 new since HEAD (3 existing not shown)\n"
	want("new files", 1, added)
	want("again", 1, added)
	// The rule applies to the go.mod before, but not to that of now.
	put(t, map[string]string{"go.mod": goMod("1.27"), "a/golyze.yaml": "rules:\n  local/call: {level: error, premise: {go: \"<1.22\"}}\n"})
	want("a rule that is not needed", 1, "new.go:3:12: at the root (local/call)\n1 new since HEAD (2 existing not shown)\n")
	put(t, map[string]string{"go.mod": goMod("1.21"), "a/golyze.yaml": on})
	// Only the state before has a file under a's configuration.
	commit()
	if err := os.Remove("a/new.go"); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename("a/a.go", "main2.go"); err != nil {
		t.Fatal(err)
	}
	put(t, map[string]string{"main2.go": "package main\n\nfunc H() { println(2) }\n"})
	want("a package that is gone", 1, "main2.go:3:12: at the root (local/call)\n1 new since HEAD (3 existing not shown)\n")
}

// Nor may a golyze stay that lints the files with the Go rules of another
// configuration.
func TestKilledWithGoRulesOfAnotherConfiguration(t *testing.T) {
	bin := goRuleModule(t, callRule("println", "at the root"))
	files := map[string]string{"a/golyze.yaml": "rules:\n  local/r: error\n", "a/a.go": "package a\n"}
	maps.Copy(files, rulesIn(t, "a", `package rules

import (
	"os"
	"strconv"

	"golang.org/x/tools/go/analysis"
)

var Analyzers = []*analysis.Analyzer{{Name: "r", Doc: "r", Run: func(*analysis.Pass) (any, error) {
	if err := os.WriteFile("pid.tmp", []byte(strconv.Itoa(os.Getpid())), 0o644); err != nil {
		return nil, err
	}
	if err := os.Rename("pid.tmp", "pid"); err != nil {
		return nil, err
	}
	for {
	}
}}}
`))
	files["golyze.yaml"] = "rules:\n  local/call: error\n"
	put(t, files)
	var stderr bytes.Buffer
	cmd := exec.Command(bin, "run", "--no-cache")
	cmd.Stderr = &stderr
	cmd.WaitDelay = time.Second
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	pid := waitForPID(t, cmd, &stderr)
	if pid == cmd.Process.Pid {
		t.Error("golyze itself ran the rule of another configuration")
	}
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = cmd.Wait()
	p, err := os.FindProcess(pid)
	if err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(5 * time.Second); p.Signal(syscall.Signal(0)) == nil; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			_ = p.Kill()
			t.Fatal("the process running the rule outlived golyze")
		}
	}
}
