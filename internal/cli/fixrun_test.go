package cli

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// wantFiles compares files with their expected text, and checks that nothing
// that golyze made is left beside them.
func wantFiles(t *testing.T, files map[string]string) {
	t.Helper()
	for name, want := range files {
		if got, err := os.ReadFile(name); err != nil || string(got) != want {
			t.Errorf("%s: %v\n%swant\n%s", name, err, got, want)
		}
		if left, _ := filepath.Glob(filepath.Join(filepath.Dir(name), ".golyze-fix-*")); left != nil {
			t.Errorf("left behind: %q", left)
		}
	}
}

func textModule(t *testing.T, files map[string]string) {
	t.Helper()
	textFormat(t)
	module(t, files)
}

// wantFixRun runs golyze and compares all that it prints.
func wantFixRun(t *testing.T, args string, code int, stdout, stderr string) {
	t.Helper()
	got, out, errs := run(append([]string{"run"}, strings.Fields(args)...)...)
	if got != code || out != stdout || errs != stderr {
		t.Errorf("golyze run %s: exit %d, want %d\n%swant\n%sstderr: %swant\n%s", args, got, code, out, stdout, errs, stderr)
	}
}

const anyFixed = "package m\n\nfunc F(x any) {}\n"

const (
	sprintf      = "package b\n\nimport \"fmt\"\n\nfunc G(s string) string { return fmt.Sprintf(\"%s\", s) }\n"
	sprintfFixed = "package b\n\nfunc G(s string) string { return s }\n"
	sprintfText  = "string-format: fmt.Sprintf can be replaced with just using the string"
	anyText      = "any: interface{} can be replaced by any"
)

func TestRunFix(t *testing.T) {
	for _, tc := range []struct{ name, args, before, after string }{
		{
			"text", "",
			"a.go:3:10: fixed: " + anyText + " (modernize/any)\nb/b.go:5:34: " + sprintfText + " (perfsprint/faster-alternative)\n1 more finding can be fixed with --fix-suggestions\n",
			"b/b.go:5:34: " + sprintfText + " (perfsprint/faster-alternative)\n1 more finding can be fixed with --fix-suggestions\n",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			textModule(t, map[string]string{
				"go.mod":      "module example.com/m\n\ngo 1.27\n",
				"golyze.yaml": "rules:\n  modernize/any: warning\n  perfsprint/faster-alternative: error\n",
				"a.go":        anyParam, "b/b.go": sprintf,
			})
			wantFixRun(t, "--fix"+tc.args, 1, tc.before, "")
			wantFiles(t, map[string]string{"a.go": anyFixed, "b/b.go": sprintf})
			wantFixRun(t, "--fix"+tc.args, 1, tc.after, "")
			if code, stdout, stderr := run(strings.Fields("run --fix-suggestions" + tc.args)...); code != 0 || !strings.HasPrefix(stdout, "b/b.go:5:34: fixed: ") || strings.Count(stdout, "\n") != 1 || stderr != "" {
				t.Errorf("--fix-suggestions: exit %d\n%s%s", code, stdout, stderr)
			}
			wantFiles(t, map[string]string{"a.go": anyFixed, "b/b.go": sprintfFixed})
			wantFixRun(t, "--fix-suggestions"+tc.args, 0, "", "")
		})
	}
}

func TestRunFixJSON(t *testing.T) {
	textModule(t, map[string]string{
		"go.mod":      "module example.com/m\n\ngo 1.27\n",
		"golyze.yaml": "rules:\n  modernize/any: warning\n  perfsprint/faster-alternative: error\n",
		"a.go":        anyParam, "b/b.go": sprintf,
	})
	type issue struct {
		Rule, Text string
		Pos        struct {
			Filename string
			Line     int
		}
	}
	for _, tc := range []struct {
		args          string
		issues, fixed string
	}{
		{"", "modernize/any perfsprint/faster-alternative", "absent"},
		{"--fix", "perfsprint/faster-alternative", "modernize/any"},
		{"--fix", "perfsprint/faster-alternative", ""},
	} {
		_, stdout, stderr := run(append([]string{"run", "--format", "json"}, strings.Fields(tc.args)...)...)
		var out struct {
			Issues []issue
			Fixed  *[]issue
		}
		if err := json.Unmarshal([]byte(stdout), &out); err != nil || stderr != "" {
			t.Fatalf("%v: %s%s", err, stdout, stderr)
		}
		rules := func(issues []issue) string {
			var ids []string
			for _, is := range issues {
				ids = append(ids, is.Rule)
			}
			return strings.Join(ids, " ")
		}
		fixed := "absent"
		if out.Fixed != nil {
			fixed = rules(*out.Fixed)
		}
		if rules(out.Issues) != tc.issues || fixed != tc.fixed {
			t.Errorf("%q: issues %q, want %q; fixed %q, want %q", tc.args, rules(out.Issues), tc.issues, fixed, tc.fixed)
		}
	}
}

// Without a flag, the last line counts what --fix fixes, also when nothing
// changed since the last run.
func TestRunCountsFixes(t *testing.T) {
	textModule(t, map[string]string{
		"go.mod": "module example.com/m\n\ngo 1.27\n",
		"golyze.yaml": "rules:\n  modernize/any: warning\n  perfsprint/faster-alternative: error\n" +
			"overrides:\n  - files: [shadow/**]\n    rules:\n      modernize/any: shadow\n",
		"a.go": anyParam, "b.go": strings.Replace(anyParam, "F", "G", 1), "shadow/a.go": anyParam, "b/b.go": sprintf,
	})
	const want = "a.go:3:10: " + anyText + " (modernize/any)\nb.go:3:10: " + anyText + " (modernize/any)\nb/b.go:5:34: " + sprintfText + " (perfsprint/faster-alternative)\n"
	for range 2 {
		wantFixRun(t, "", 1, want+"2 findings can be fixed with --fix\n", "")
	}
	wantFixRun(t, "--no-cache a.go", 0, "a.go:3:10: "+anyText+" (modernize/any)\n1 finding can be fixed with --fix\n", "")
	wantFixRun(t, "./b", 1, "b/b.go:5:34: "+sprintfText+" (perfsprint/faster-alternative)\n", "")
}

// Imports that the fixes left unused go, and those of the standard library
// that they lack come. A file that gofmt accepts stays so, and another is not
// formatted.
func TestRunFixImports(t *testing.T) {
	const ugly = "package m\n\nimport \"fmt\"\n\nfunc  H() error { return fmt.Errorf(\"x\") }\n"
	textModule(t, map[string]string{
		"go.mod":      "module example.com/m\n\ngo 1.27\n",
		"golyze.yaml": "rules:\n  perfsprint/faster-alternative: error\n",
		"a.go":        "package m\n\nimport (\n\t\"fmt\"\n\t\"os\"\n)\n\nfunc F(s string) string { return os.Args[0] + fmt.Sprintf(\"%s\", s) }\n",
		"b.go":        "package m\n\nimport \"fmt\"\n\nfunc G() error { return fmt.Errorf(\"x\") }\n\nvar _ = fmt.Sprint\n",
		"c.go":        ugly,
		"a_test.go":   "package m\n\nimport \"testing\"\n\nfunc TestF(*testing.T) { F(\"\") }\n",
	})
	code, stdout, stderr := run("run", "--fix-suggestions")
	if code != 0 || strings.Count(stdout, "\n") != 3 || stderr != "" {
		t.Errorf("exit %d\n%s%s", code, stdout, stderr)
	}
	wantFiles(t, map[string]string{
		"a.go": "package m\n\nimport (\n\t\"os\"\n)\n\nfunc F(s string) string { return os.Args[0] + s }\n",
		"b.go": "package m\n\nimport (\n\t\"errors\"\n\t\"fmt\"\n)\n\nfunc G() error { return errors.New(\"x\") }\n\nvar _ = fmt.Sprint\n",
		"c.go": strings.NewReplacer(`"fmt"`, `"errors"`, "fmt.Errorf", "errors.New").Replace(ugly),
	})
}

// Many fixes in one file that each add the same import are all applied, with
// the text that --diff shows, and alike for findings from the cache.
func TestRunFixPasses(t *testing.T) {
	var src strings.Builder
	src.WriteString("package m\n\n")
	for i := range 15 {
		fmt.Fprintf(&src, "func F%d(xs []string) bool {\n\tprintln()\n\tfound := false\n\tfor _, x := range xs {\n\t\tif x == \"a\" {\n\t\t\tfound = true\n\t\t\tbreak\n\t\t}\n\t}\n\treturn found\n}\n\n", i)
	}
	for _, args := range []string{"--fix", "--fix --no-cache"} {
		textModule(t, map[string]string{
			"go.mod":      "module example.com/m\n\ngo 1.27\n",
			"golyze.yaml": "rules:\n  modernize/slicescontains: error\n  nlreturn/missing-newline: error\n",
			"a.go":        strings.TrimSuffix(src.String(), "\n"),
		})
		if args == "--fix" {
			run("run")
		}
		git(t, "init", "-q")
		git(t, "add", "-A")
		_, diff, _ := run(strings.Fields("run --diff " + args)...)
		if out, err := exec.Command("git", "diff", "--exit-code").CombinedOutput(); err != nil {
			t.Errorf("--diff wrote:\n%s", out)
		}
		if code, stdout, stderr := run(strings.Fields("run " + args)...); code != 0 || stderr != "" {
			t.Errorf("%s: exit %d\n%s%s", args, code, stdout, stderr)
		}
		want := "package m\n\nimport \"slices\"\n"
		for i := range 15 {
			want += fmt.Sprintf("\nfunc F%d(xs []string) bool {\n\tprintln()\n\tfound := slices.Contains(xs, \"a\")\n\n\treturn found\n}\n", i)
		}
		wantFiles(t, map[string]string{"a.go": want})
		written, err := os.ReadFile("a.go")
		if err != nil {
			t.Fatal(err)
		}
		git(t, "checkout", "-q", "a.go")
		apply := exec.Command("git", "apply", "-p1")
		apply.Stdin = strings.NewReader(diff)
		if out, err := apply.CombinedOutput(); err != nil {
			t.Fatalf("%v: %s\n%s", err, out, diff)
		}
		wantFiles(t, map[string]string{"a.go": string(written)})
		wantFixRun(t, args, 0, "", "")
	}
}

// Two checks of wsl_v5 want the opposite of each other in F: a blank line above
// go, and none before the check of err.
func TestRunFixesThatUndoEachOther(t *testing.T) {
	const f = "func next() (int, error) { return 0, nil }\n\nfunc F() {\n\ts, err := next()\n\tif err != nil {\n\t\treturn\n\t}\n\tgo func(v int) {\n\t\tif _, err := next(); err != nil {\n\t\t\tprintln(v)\n\t\t}\n\t}(s)\n}\n"
	const text = "missing whitespace above this line (too many statements above go) (wsl_v5/whitespace)\n"
	textModule(t, map[string]string{
		"go.mod":      "module example.com/m\n\ngo 1.27\n",
		"golyze.yaml": "extends: [golyze:wsl_v5]\n",
		"a/a.go":      "package a\n\n" + f,
	})
	stderr := "golyze: the fixes of wsl_v5/whitespace in a/a.go undo each other: change the code by hand at line 7\n"
	for _, args := range []string{"--fix", "--fix --diff"} {
		stdout := "a/a.go:7:2: " + text
		if args != "--fix" {
			stdout = ""
		}
		wantFixRun(t, args, 1, stdout, stderr)
		wantFiles(t, map[string]string{"a/a.go": "package a\n\n" + f})
	}

	put(t, map[string]string{"a/a.go": "package a\n\nfunc G() {\n\tprintln()\n\ta := 1\n\t_ = a\n}\n\n" + f})
	stderr = strings.Replace(stderr, "line 7", "line 14", 1)
	const left = "a/a.go:14:2: " + text
	wantFixRun(t, "--fix", 1, "a/a.go:5:2: fixed: missing whitespace above this line (invalid statement above assign) (wsl_v5/whitespace)\n"+left, stderr)
	wantFiles(t, map[string]string{"a/a.go": "package a\n\nfunc G() {\n\tprintln()\n\n\ta := 1\n\t_ = a\n}\n\n" + f})
	wantFixRun(t, "--fix", 1, left, stderr)
}

func TestRunFixSuppressions(t *testing.T) {
	const f = "func F(x interface{}) {}"
	textModule(t, map[string]string{
		"go.mod":      "module example.com/m\n\ngo 1.27\n",
		"golyze.yaml": "rules:\n  modernize/any: error\n  modernize/minmax: warning\n  errcheck/unchecked-error: warning\n  golyze/unused-suppression: warning\n",
		"line/a.go":   "package m\n\n// F does it.\n//golyze:ignore modernize/minmax it is needed\n" + f + "\n",
		"end/a.go":    "package m\n\nvar a int //golyze:ignore modernize/minmax\n",
		"first/a.go":  "package m\n\n" + f + " //golyze:ignore modernize/minmax,modernize/any why\n",
		"same/a.go":   "package m\n\n" + f + " //golyze:ignore modernize/minmax,errcheck/unchecked-error see modernize/minmax\n",
		"middle/a.go": "package m\n\n" + f + " //golyze:ignore modernize/minmax,modernize/any,errcheck/unchecked-error why\n",
		"last/a.go":   "package m\n\n" + f + " //golyze:ignore modernize/any,modernize/minmax, why\n",
		"all/a.go":    "package m\n\nvar a int //golyze:ignore modernize/any,modernize/minmax,errcheck/unchecked-error\n",
		"whole/a.go":  "//golyze:ignore-file modernize/minmax\n\npackage m\n",
		"next/a.go":   "//golyze:ignore-file modernize/minmax\n//golyze:ignore-file errcheck/unchecked-error\n\npackage m\n\n//golyze:ignore modernize/minmax one\n//golyze:ignore modernize/any two\n//golyze:ignore errcheck/unchecked-error,modernize/minmax three\n//golyze:ignore modernize/minmax four\n" + f + "\n",
		"crlf/a.go":   "package m\r\n\r\nvar a int //golyze:ignore modernize/minmax\r\n\r\n//golyze:ignore modernize/minmax\r\nvar b int\r\n",
		"eof/a.go":    "package m\n\nvar a int //golyze:ignore modernize/minmax",
		"tests/a.go":  "package m\n\nvar a int //golyze:ignore modernize/minmax\n", "tests/a_test.go": "package m\n",
	})
	code, stdout, stderr := run("run", "--fix")
	if code != 0 || strings.Contains(strings.ReplaceAll(stdout, ": fixed: ", ""), "suppresses nothing") != true || strings.Count(stdout, "tests/a.go") != 1 || stderr != "" {
		t.Errorf("exit %d\n%s%s", code, stdout, stderr)
	}
	wantFiles(t, map[string]string{
		"line/a.go":   "package m\n\n// F does it.\nfunc F(x any) {}\n",
		"end/a.go":    "package m\n\nvar a int\n",
		"first/a.go":  "package m\n\n" + f + " //golyze:ignore modernize/any why\n",
		"same/a.go":   "package m\n\nfunc F(x any) {}\n",
		"middle/a.go": "package m\n\n" + f + " //golyze:ignore modernize/any why\n",
		"last/a.go":   "package m\n\n" + f + " //golyze:ignore modernize/any, why\n",
		"all/a.go":    "package m\n\nvar a int\n",
		"whole/a.go":  "package m\n",
		"next/a.go":   "package m\n\n//golyze:ignore modernize/any two\n" + f + "\n",
		"crlf/a.go":   "package m\r\n\r\nvar a int\r\n\r\nvar b int\r\n",
		"eof/a.go":    "package m\n\nvar a int",
		"tests/a.go":  "package m\n\nvar a int\n",
	})
	wantFixRun(t, "--fix", 0, "", "")
	const unsafe = "package m\n\nvar a int //golyze:ignore modernize/minmax\n"
	put(t, map[string]string{"end/a.go": unsafe, "golyze.yaml": "rules:\n  modernize/minmax: warning\n  golyze/unused-suppression: { level: warning, fix: suggestion }\n"})
	if code, stdout, _ := run("run", "--fix", "end/a.go"); code != 0 || !strings.HasSuffix(stdout, "1 more finding can be fixed with --fix-suggestions\n") {
		t.Errorf("as a suggestion: exit %d\n%s", code, stdout)
	}
	wantFiles(t, map[string]string{"end/a.go": unsafe})
}

// Removing an unused ID needs no approval, and those that are left stay
// approved, or are reported.
func TestRunFixWithApprovedSuppressions(t *testing.T) {
	const ids, comment = "modernize/minmax,modernize/any", " //golyze:ignore modernize/minmax,modernize/any why\n"
	const f, g = "package m\n\nfunc F(x interface{}) {}", "\nfunc G(x interface{}) {}\n"
	textModule(t, map[string]string{
		"go.mod":      "module example.com/m\n\ngo 1.27\n",
		"golyze.yaml": "rules:\n  modernize/any: error\n  modernize/minmax: error\n  golyze/unused-suppression: error\n  golyze/new-suppression: error\n",
		"a.go":        f + comment + g,
	})
	if code, stdout, stderr := run("baseline", "record", "--rules", "golyze/new-suppression"); code != 0 {
		t.Fatalf("exit %d\n%s%s", code, stdout, stderr)
	}
	needed := strings.Replace(comment, ids, "modernize/any", 1)
	fixed := map[string]string{"a.go": f + needed + strings.Replace(g, "interface{}", "any", 1)}
	if code, stdout, stderr := run("run", "--fix"); code != 0 || strings.Count(stdout, ": fixed: ") != 2 || stderr != "" {
		t.Errorf("exit %d\n%s%s", code, stdout, stderr)
	}
	wantFiles(t, fixed)

	put(t, map[string]string{"b/b.go": f + comment})
	code, stdout, stderr := run("run", "--fix")
	if code != 1 || strings.Count(stdout, ": fixed: ") != 1 || strings.Count(stdout, "not approved") != 1 || !strings.Contains(stdout, "\nb/b.go:3:42: this suppression is not approved") || stderr != "" {
		t.Errorf("one without an approval: exit %d\n%s%s", code, stdout, stderr)
	}
	fixed["b/b.go"] = f + needed
	wantFiles(t, fixed)
}

// A fix of a Go rule can write a suppression, which then needs an approval like
// any other.
func TestRunFixThatAddsASuppression(t *testing.T) {
	textFormat(t)
	bin := goRuleModule(t, strings.Replace(fixRules, `"Old", "New"`, `"Old", "New //golyze:ignore local/r ok"`, 1))
	const src = "package main\n\nconst (\n\tZero = iota\n\tOld\n)\n\nvar x = Old\n\nfunc main() { _ = x }\n"
	put(t, map[string]string{
		"golyze.yaml": "rules:\n  local/r: error\n  local/api: { level: error, fix: safe }\n  golyze/new-suppression: error\n",
		"main.go":     src,
	})
	out, _ := exec.Command(bin, "run", "--fix").CombinedOutput()
	if strings.Count(string(out), ": fixed: ") != 2 || strings.Count(string(out), "this suppression is not approved") != 2 {
		t.Errorf("%s", out)
	}
	want := strings.ReplaceAll(src, "Old", "New //golyze:ignore local/r ok")
	wantFiles(t, map[string]string{"main.go": strings.Replace(want, "\tNew ", "\tNew  ", 1)}) // as gofmt does
}

// The fix makes one group of the declarations, and the comment would hide what
// is wrong with the others.
func TestRunFixThatWidensASuppression(t *testing.T) {
	const src = "package m\n\nfunc F() {\n\t//golyze:ignore modernize/any it is old\n\tvar a interface{}\n\tvar b int\n\tvar c interface{}\n\n\tprintln(a, b, c)\n}\n"
	textModule(t, map[string]string{
		"go.mod":      "module example.com/m\n\ngo 1.27\n",
		"golyze.yaml": "rules:\n  modernize/any: { level: error, fix: suggestion }\n  wsl_v5/whitespace: error\n",
		"a.go":        src,
	})
	for _, args := range [][]string{{}, {}, {"--fix"}} {
		code, stdout, _ := run(append([]string{"run"}, args...)...)
		if code != 1 || strings.Contains(stdout, "with --fix\n") || strings.Contains(stdout, ": fixed: ") || !strings.Contains(stdout, "a.go:6:2: ") || !strings.Contains(stdout, "a.go:7:8: ") {
			t.Errorf("%q: exit %d\n%s", args, code, stdout)
		}
		wantFiles(t, map[string]string{"a.go": src})
	}
}

// The finding that a comment hides is missing while the package it calls, or one
// further away, lacks a generated file.
func TestRunFixKeepsSuppressionsWithoutADependency(t *testing.T) {
	const use = "package use\n\nimport \"example.com/m/dep\"\n\nfunc F() {\n\tdep.Close() //golyze:ignore errcheck/unchecked-error best effort\n}\n"
	const far = "package far\n\nimport \"example.com/m/use\"\n\nvar a = use.F //golyze:ignore errcheck/unchecked-error\n"
	gen := map[string]string{"dep/gen.go": "package dep\n\ntype Error interface {\n\terror\n\tCode() int\n}\n"}
	textModule(t, map[string]string{
		"go.mod":      "module example.com/m\n\ngo 1.27\n",
		"golyze.yaml": "rules:\n  errcheck/unchecked-error: error\n  golyze/unused-suppression: error\n",
		"dep/d.go":    "package dep\n\nfunc Close() Error { return nil }\n",
		"use/u.go":    use,
		"far/f.go":    far,
	})
	for _, args := range [][]string{{"./use", "./far"}, {"./use", "./far"}, {"./..."}, {"use/u.go", "--no-cache"}} {
		_, stdout, stderr := run(append([]string{"run", "--fix"}, args...)...)
		if strings.Contains(stdout, "suppresses nothing") || stderr != "" {
			t.Errorf("%q:\n%s%s", args, stdout, stderr)
		}
		wantFiles(t, map[string]string{"use/u.go": use, "far/f.go": far})
	}
	put(t, gen)
	if code, stdout, stderr := run("run", "--fix"); code != 0 || strings.Count(stdout, ": fixed: ") != 1 {
		t.Errorf("exit %d\n%s%s", code, stdout, stderr)
	}
	wantFiles(t, map[string]string{"use/u.go": use, "far/f.go": strings.Replace(far, " //golyze:ignore errcheck/unchecked-error", "", 1)})
}

// golyze would not report the suppression that such a fix adds to a file that
// was not named.
func TestRunFixOfAFileThatWasNotNamed(t *testing.T) {
	textFormat(t)
	bin := goRuleModule(t, `package rules

import (
	"go/ast"

	"golang.org/x/tools/go/analysis"
)

func rename(pass *analysis.Pass) (any, error) {
	var edits []analysis.TextEdit
	for _, f := range pass.Files {
		ast.Inspect(f, func(n ast.Node) bool {
			if id, ok := n.(*ast.Ident); ok && id.Name == "Old" {
				edits = append(edits, analysis.TextEdit{Pos: id.Pos(), End: id.End(), NewText: []byte("New //golyze:ignore local/r ok")})
			}
			return true
		})
	}
	if len(edits) > 0 {
		pass.Report(analysis.Diagnostic{Pos: edits[0].Pos, Message: "use New", SuggestedFixes: []analysis.SuggestedFix{{TextEdits: edits}}})
	}
	return nil, nil
}

var Analyzers = []*analysis.Analyzer{
	{Name: "r", Doc: "r", Run: func(*analysis.Pass) (any, error) { return nil, nil }},
	{Name: "api", Doc: "api", Run: rename},
}
`)
	ownGit(t)
	git(t, "init", "-q")
	put(t, map[string]string{
		"golyze.yaml": "rules:\n  local/r: error\n  local/api: { level: error, fix: safe }\n  golyze/new-suppression: error\n",
	})
	commitAll(t)
	files := map[string]string{
		"a.go":    "package main\n\nvar x = Old\n",
		"main.go": "package main\n\nconst (\n\tZero = iota\n\tOld\n)\n\nfunc main() { _ = x }\n",
	}
	put(t, files)
	for _, args := range [][]string{{"a.go"}, {"a.go"}, {"--new=HEAD", "a.go"}} {
		out, _ := exec.Command(bin, append([]string{"run", "--fix"}, args...)...).CombinedOutput()
		if !strings.HasPrefix(summarized(string(out)), "a.go:3:9: use New (local/api)\n") || strings.Contains(string(out), "fix") {
			t.Errorf("%q:\n%s", args, out)
		}
		wantFiles(t, files)
	}
	out, _ := exec.Command(bin, "run", "--fix", "a.go", "main.go").CombinedOutput()
	if strings.Count(string(out), ": fixed: ") != 1 || strings.Count(string(out), "this suppression is not approved") != 2 {
		t.Errorf("%s", out)
	}
}

// While other fixes are tried, the file is in a directory where
// godoclint/max-len finds nothing.
func TestRunFixKeepsSuppressions(t *testing.T) {
	src := "package m\n\n//golyze:ignore godoclint/max-len it is a table\n// F does it. " + strings.Repeat("word ", 30) + "\nfunc F(x interface{}) {} //golyze:ignore modernize/minmax\n"
	textModule(t, map[string]string{
		"go.mod":      "module example.com/m\n\ngo 1.27\n",
		"golyze.yaml": "rules:\n  godoclint/max-len: error\n  modernize/any: error\n  modernize/minmax: warning\n  golyze/unused-suppression: error\n",
		"a.go":        src,
	})
	// godoclint reads the working directory once, when a process starts.
	for _, want := range []string{"a.go:5:10: fixed: " + anyText + " (modernize/any)\na.go:5:42: fixed: modernize/minmax suppresses nothing here; remove it (golyze/unused-suppression)\n", ""} {
		cmd := exec.Command(os.Args[0], "run", "--fix")
		cmd.Env = append(os.Environ(), "TEST_AS_GOLYZE=1")
		if out, err := cmd.CombinedOutput(); err != nil || summarized(string(out)) != want {
			t.Errorf("%v\n%swant\n%s", err, out, want)
		}
		wantFiles(t, map[string]string{"a.go": strings.Replace(strings.Replace(src, "interface{}", "any", 1), " //golyze:ignore modernize/minmax", "", 1)})
	}
}

// wsl keeps its findings in a map, and one finding of a line is reported.
func TestRunFixIsRepeatable(t *testing.T) {
	const src = "package m\n\nfunc F(c bool) int {\n\ta := 1\n\tb := 2\n\tprintln(b)\n\tif c {\n\n\t\tprintln(a)\n\n\t}\n\treturn a\n}\n"
	var first, firstOut string
	for i := range 6 {
		textModule(t, map[string]string{
			"go.mod": "module example.com/m\n\ngo 1.27\n", "golyze.yaml": "rules:\n  wsl/whitespace: error\n", "a.go": src,
		})
		_, found, _ := run("run")
		_, stdout, _ := run("run", "--fix", "--no-cache")
		got, err := os.ReadFile("a.go")
		if err != nil {
			t.Fatal(err)
		}
		if out := found + stdout; i == 0 {
			first, firstOut = string(got), out
			// The second is found once the first moved the line.
			if !strings.Contains(stdout, "a.go:7:2: fixed: ") || !strings.Contains(stdout, "a.go:8:8: fixed: ") {
				t.Fatalf("want both findings of line 7 fixed:\n%s%s", stdout, got)
			}
		} else if string(got) != first || out != firstOut {
			t.Fatalf("run %d:\n%s%swant\n%s%s", i, out, got, firstOut, first)
		}
	}
}

// What a run must not write stays, and its findings are not counted.
func TestRunFixLeavesFiles(t *testing.T) {
	outside := t.TempDir()
	textModule(t, map[string]string{
		"go.mod":         "module example.com/m\n\ngo 1.27\n",
		"golyze.yaml":    "rules:\n  modernize/any: error\n  golyze/unused-suppression: warning\nignores: [ignored/**]\n",
		"generated/a.go": "// Code generated by x. DO NOT EDIT.\n\n" + anyParam + "\nvar a int //golyze:ignore modernize/any\n",
		"ignored/a.go":   anyParam,
		"a.go":           anyParam,
	})
	put(t, map[string]string{filepath.Join(outside, "a.go"): anyParam})
	for link, target := range map[string]string{"link/a.go": filepath.Join(outside, "a.go")} {
		if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
	}
	code, stdout, stderr := run("run", "--fix-suggestions")
	const want = "a.go:3:10: fixed: " + anyText + " (modernize/any)\nlink/a.go:3:10: " + anyText + " (modernize/any)\n"
	if code != 1 || stdout != want || stderr != "" {
		t.Errorf("exit %d\n%swant\n%s%s", code, stdout, want, stderr)
	}
	wantFiles(t, map[string]string{"a.go": anyFixed, "ignored/a.go": anyParam, filepath.Join(outside, "a.go"): anyParam})
	if to, err := os.Readlink("link/a.go"); err != nil || to != filepath.Join(outside, "a.go") {
		t.Errorf("the link: %q, %v", to, err)
	}
	wantFixRun(t, "", 1, "link/a.go:3:10: "+anyText+" (modernize/any)\n", "")
}

// The packages of other modules stay as they are when a target names them,
// also those in the directory of the module.
func TestRunFixLeavesOtherModules(t *testing.T) {
	// It is long enough for a second pass to find the offsets of the first.
	lib := "package lib\n\nfunc F(x interface{}) {}\n\n" + strings.Repeat("// More text.\n", 10)
	const use = "package m\n\nimport \"example.com/lib\"\n\nfunc F(x interface{}) { lib.F(x) }\n"
	files := map[string]string{
		"go.mod":      "module example.com/m\n\ngo 1.27\n\nrequire example.com/lib v0.0.0\n\nreplace example.com/lib => ./lib\n",
		"golyze.yaml": "rules:\n  modernize/any: error\n",
		"a.go":        use, "lib/go.mod": "module example.com/lib\n\ngo 1.27\n", "lib/lib.go": lib,
	}
	fixed := strings.Replace(use, "interface{}", "any", 1)
	t.Run("replace", func(t *testing.T) {
		textModule(t, files)
		wantFixRun(t, "--fix ./... example.com/lib", 1, "a.go:5:10: fixed: "+anyText+" (modernize/any)\nlib/lib.go:3:10: "+anyText+" (modernize/any)\n", "")
		wantFiles(t, map[string]string{"a.go": fixed, "lib/lib.go": lib})
	})
	t.Run("vendor", func(t *testing.T) {
		textModule(t, files)
		if out, err := exec.Command("go", "mod", "vendor").CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		const vendored = "vendor/example.com/lib/lib.go"
		wantFixRun(t, "--fix a.go "+vendored, 1, "a.go:5:10: fixed: "+anyText+" (modernize/any)\n"+vendored+":3:10: "+anyText+" (modernize/any)\n", "")
		wantFiles(t, map[string]string{"a.go": fixed, vendored: lib})
	})
	t.Run("vendor of a directory", func(t *testing.T) {
		textModule(t, files)
		const vendored = "a/vendor/example.com/old/lib.go"
		put(t, map[string]string{vendored: lib})
		wantFixRun(t, "--fix "+vendored, 1, vendored+":3:10: "+anyText+" (modernize/any)\n", "")
		wantFiles(t, map[string]string{vendored: lib})
	})
	t.Run("a link in go.work", func(t *testing.T) {
		textModule(t, files)
		other := t.TempDir()
		put(t, map[string]string{
			filepath.Join(other, "go.mod"): "module example.com/other\n\ngo 1.27\n", filepath.Join(other, "lib.go"): lib,
			"go.work": "go 1.27\n\nuse (\n\t.\n\t./link\n)\n",
		})
		if err := os.Symlink(other, "link"); err != nil {
			t.Fatal(err)
		}
		t.Setenv("GOWORK", "")
		wantFixRun(t, "--fix ./link/...", 1, "link/lib.go:3:10: "+anyText+" (modernize/any)\n", "")
		wantFiles(t, map[string]string{"link/lib.go": lib})
	})
	t.Run("a link next to go.work", func(t *testing.T) {
		textModule(t, files)
		other := t.TempDir()
		mod := func(name string) string { return "module example.com/" + name + "\n\ngo 1.27\n" }
		put(t, map[string]string{
			filepath.Join(other, "go.mod"): mod("other"), filepath.Join(other, "lib.go"): lib,
			"next/go.mod": mod("next"), "next/lib.go": lib,
			"sub/go.mod": mod("sub"), "sub/sub.go": "package sub\n",
			"sub/go.work": "go 1.27\n\nuse (\n\t.\n\t../link\n\t../next\n)\n",
		})
		if err := os.Symlink(other, "link"); err != nil {
			t.Fatal(err)
		}
		t.Setenv("GOWORK", "")
		t.Chdir("sub")
		wantFixRun(t, "--fix ../link/... ../next/...", 1, "../next/lib.go:3:10: fixed: "+anyText+" (modernize/any)\n../link/lib.go:3:10: "+anyText+" (modernize/any)\n", "")
		wantFiles(t, map[string]string{"../link/lib.go": lib, "../next/lib.go": strings.Replace(lib, "interface{}", "any", 1)})
	})
	t.Run("a link to the module cache", func(t *testing.T) {
		textModule(t, nil)
		cache := t.TempDir()
		put(t, map[string]string{filepath.Join(cache, "m@v1.0.0", "golyze.yaml"): files["golyze.yaml"], filepath.Join(cache, "m@v1.0.0", "go.mod"): "module example.com/m\n\ngo 1.27\n", filepath.Join(cache, "m@v1.0.0", "lib.go"): lib})
		if err := os.Symlink(filepath.Join(cache, "m@v1.0.0"), "link"); err != nil {
			t.Fatal(err)
		}
		t.Setenv("GOMODCACHE", cache)
		t.Chdir("link")
		wantFixRun(t, "--fix", 1, "lib.go:3:10: "+anyText+" (modernize/any)\n", "")
		wantFiles(t, map[string]string{"lib.go": lib})
	})
}

// With a replace directive that names the module itself, two modules have the
// same files.
func TestRunFixWithTwoModulesInOneDirectory(t *testing.T) {
	const src = "package m\n\n// Read the the header\n// and body.\nfunc F() {\n\tprintln()\n}\n"
	textModule(t, map[string]string{
		"go.mod":      "module example.com/new\n\ngo 1.27\n\nrequire example.com/old v0.0.0\n\nreplace example.com/old => ./\n",
		"golyze.yaml": "rules:\n  dupword/duplicate-word: { level: error, fix: safe }\n",
		"a.go":        src,
	})
	want := map[string]string{"a.go": strings.Replace(src, "the the", "the", 1)}
	wantFixRun(t, "--fix ./... example.com/old/...", 0, "a.go:3:1: fixed: Duplicate words (the) found (dupword/duplicate-word)\n", "")
	wantFiles(t, want)
	// Now the package of the other module comes before those of the main one.
	put(t, map[string]string{"a.go": src, "lib/lib.go": "package lib\n", "old.go": "package m\n\nimport _ \"example.com/old/lib\"\n"})
	wantFixRun(t, "--fix", 0, "a.go:3:1: fixed: Duplicate words (the) found (dupword/duplicate-word)\n", "")
	wantFiles(t, want)
}

// A file that a symbolic link leads to is in the run under two names, so its
// fix could break the package that has the link.
func TestRunFixLeavesFilesWithLinks(t *testing.T) {
	textModule(t, map[string]string{
		"go.mod":      "module example.com/m\n\ngo 1.27\n",
		"golyze.yaml": "rules:\n  modernize/any: error\n",
		"a.go":        anyParam, "file/a.go": anyParam, "test/x_test.go": anyParam, "dir/a.go": anyParam, "lib/lib.go": anyParam,
		"use/use.go": "package use\n\nimport _ \"example.com/m/linked\"\n",
	})
	for link, target := range map[string]string{"inner/a.go": "../file/a.go", "inner/x_test.go": "../test/x_test.go", "linked": "dir"} {
		if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
	}
	code, stdout, stderr := run("run", "--fix", "./...", "./linked")
	if code != 1 || strings.Count(stdout, "fixed: ") != 2 || strings.Contains(stdout, "can be fixed") || stderr != "" {
		t.Errorf("exit %d\n%s%s", code, stdout, stderr)
	}
	wantFiles(t, map[string]string{"a.go": anyFixed, "lib/lib.go": anyFixed, "file/a.go": anyParam, "test/x_test.go": anyParam, "dir/a.go": anyParam})
}

func TestRunFixReadOnlyFile(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root writes any file")
	}
	textModule(t, map[string]string{
		"go.mod": "module example.com/m\n\ngo 1.27\n", "golyze.yaml": "rules:\n  modernize/any: error\n", "a.go": anyParam, "b/b.go": anyParam,
	})
	if err := os.Chmod("b/b.go", 0o444); err != nil {
		t.Fatal(err)
	}
	if code, stdout, stderr := run("run", "--fix"); code != 2 || stdout != "" || !strings.HasPrefix(stderr, "golyze: no file was changed: ") {
		t.Errorf("exit %d\n%s%s", code, stdout, stderr)
	}
	wantFiles(t, map[string]string{"a.go": anyParam, "b/b.go": anyParam})
}

// With --new, only what the change added is fixed, also in the passes
// after the first, where the findings that were there have moved.
func TestRunFixChanged(t *testing.T) {
	changedRepo(t)
	const loop = "func %s(xs []string) bool {\n\tprintln()\n\tfound := false\n\tfor _, x := range xs {\n\t\tif x == \"a\" {\n\t\t\tfound = true\n\t\t\tbreak\n\t\t}\n\t}\n\n\treturn found\n}\n"
	old := "package lib\n\nfunc Load() {}\n\n" + fmt.Sprintf(loop, "Old") + "\nfunc OldAny(x interface{}) {}\n"
	put(t, map[string]string{"golyze.yaml": "rules:\n  modernize/any: error\n  modernize/slicescontains: error\n  nlreturn/missing-newline: error\n", "lib/lib.go": old})
	commitAll(t)
	put(t, map[string]string{"lib/lib.go": old + "\n" + fmt.Sprintf(loop, "New") + "\nfunc NewAny(x interface{}) {}\n"})
	code, stdout, stderr := run("run", "--new=HEAD", "--fix")
	if code != 0 || strings.Count(stdout, ": fixed: ") != 2 || !strings.HasSuffix(stdout, "\n0 new since HEAD (3 existing not shown)\n") || stderr != "" {
		t.Errorf("exit %d\n%s%s", code, stdout, stderr)
	}
	want := strings.Replace(old, "lib\n", "lib\n\nimport \"slices\"\n", 1) + "\nfunc New(xs []string) bool {\n\tprintln()\n\tfound := slices.Contains(xs, \"a\")\n\n\treturn found\n}\n\nfunc NewAny(x any) {}\n"
	wantFiles(t, map[string]string{"lib/lib.go": want})
}

// What the change records in the baseline is left as it is, also in a file that
// other fixes change.
func TestRunFixChangedWithABaseline(t *testing.T) {
	changedRepo(t)
	put(t, map[string]string{"golyze.yaml": "rules:\n  modernize/any: error\n  modernize/slicescontains: error\n", "lib/lib.go": "package lib\n\nfunc Load() {}\n"})
	commitAll(t)
	const recorded = "\nfunc Kept(x interface{}) {}\n"
	put(t, map[string]string{"lib/lib.go": "package lib\n\nfunc Load() {}\n" + recorded})
	record(t, 0, "recorded 1 finding in FILE\n")
	const loop = "\nfunc New(xs []string) bool {\n\tfor _, x := range xs {\n\t\tif x == \"a\" {\n\t\t\treturn true\n\t\t}\n\t}\n\treturn false\n}\n"
	put(t, map[string]string{"lib/lib.go": "package lib\n\nfunc Load() {}\n" + loop + recorded + "\nfunc NewAny(x interface{}) {}\n"})
	for _, fixed := range []int{2, 0} {
		code, stdout, stderr := run("run", "--new=HEAD", "--fix")
		if code != 0 || strings.Count(stdout, ": fixed: ") != fixed || !strings.HasSuffix(stdout, "0 new since HEAD (0 existing and 1 newly in the baseline not shown)\n") || stderr != "" {
			t.Errorf("exit %d, want %d fixed\n%s%s", code, fixed, stdout, stderr)
		}
		wantFiles(t, map[string]string{"lib/lib.go": "package lib\n\nimport \"slices\"\n\nfunc Load() {}\n\nfunc New(xs []string) bool {\n\treturn slices.Contains(xs, \"a\")\n}\n" + recorded + "\nfunc NewAny(x any) {}\n"})
	}
}

// fixRules are Go rules whose fixes replace an identifier by another.
const fixRules = `package rules

import (
	"go/ast"

	"golang.org/x/tools/go/analysis"
)

func rename(name, from, to string) *analysis.Analyzer {
	return &analysis.Analyzer{Name: name, Doc: name, Run: func(pass *analysis.Pass) (any, error) {
		for _, f := range pass.Files {
			ast.Inspect(f, func(n ast.Node) bool {
				if id, ok := n.(*ast.Ident); ok && id.Name == from {
					pass.Report(analysis.Diagnostic{Pos: id.Pos(), Message: "use " + to, SuggestedFixes: []analysis.SuggestedFix{
						{Message: "hint: read the guide"},
						{Message: "use " + to, TextEdits: []analysis.TextEdit{{Pos: id.Pos(), End: id.End(), NewText: []byte(to)}}},
					}})
				}
				return true
			})
		}
		return nil, nil
	}}
}

// unwrap replaces wrap(x) by x.
func unwrap(pass *analysis.Pass) (any, error) {
	for _, f := range pass.Files {
		file := pass.Fset.File(f.Pos())
		text, err := pass.ReadFile(file.Name())
		if err != nil {
			return nil, err
		}
		ast.Inspect(f, func(n ast.Node) bool {
			if c, ok := n.(*ast.CallExpr); ok && len(c.Args) == 1 {
				if id, ok := c.Fun.(*ast.Ident); ok && id.Name == "wrap" {
					arg := text[file.Offset(c.Args[0].Pos()):file.Offset(c.Args[0].End())]
					pass.Report(analysis.Diagnostic{Pos: c.Pos(), Message: "unwrap", SuggestedFixes: []analysis.SuggestedFix{
						{TextEdits: []analysis.TextEdit{{Pos: c.Pos(), End: c.End(), NewText: arg}}},
					}})
				}
			}
			return true
		})
	}
	return nil, nil
}

func hint(pass *analysis.Pass) (any, error) {
	for _, f := range pass.Files {
		pass.Report(analysis.Diagnostic{Pos: f.Name.Pos(), Message: "hinted", SuggestedFixes: []analysis.SuggestedFix{{Message: "hint: h"}}})
	}
	return nil, nil
}

var Analyzers = []*analysis.Analyzer{
	rename("r", "Println", "Print"),
	rename("broken", "Fatal", "Nope"),
	rename("api", "Old", "New"),
	{Name: "hinted", Doc: "hinted", Run: hint},
	{Name: "unwrap", Doc: "unwrap", Run: unwrap},
}
`

func TestRunFixWithGoRules(t *testing.T) {
	textFormat(t)
	bin := goRuleModule(t, fixRules)
	golyze := func(args ...string) (int, string) {
		cmd := exec.Command(bin, append([]string{"run"}, args...)...)
		out, _ := cmd.CombinedOutput()
		return cmd.ProcessState.ExitCode(), summarized(string(out))
	}
	const src = "package main\n\nimport \"log\"\n\nfunc main() { log.Println(\"x\") }\n"
	put(t, map[string]string{"main.go": src})
	for _, tc := range []struct {
		rule, flag string
		code       int
		out, want  string
	}{
		{"error", "--fix", 1, "main.go:5:19: use Print (local/r)\n1 more finding can be fixed with --fix-suggestions\n", src},
		{"{ level: error, fix: safe }", "--fix", 0, "main.go:5:19: fixed: use Print (local/r)\n", strings.Replace(src, "Println", "Print", 1)},
		{"error", "--fix-suggestions", 0, "main.go:5:19: fixed: use Print (local/r)\n", strings.Replace(src, "Println", "Print", 1)},
	} {
		put(t, map[string]string{"main.go": src, "golyze.yaml": "rules:\n  local/r: " + tc.rule + "\n"})
		if code, out := golyze(tc.flag); code != tc.code || !strings.HasPrefix(out, strings.SplitAfter(tc.out, "\n")[0][:20]) || strings.Contains(tc.out, "fixed") != strings.Contains(out, "fixed") {
			t.Errorf("%s with %s: exit %d, want %d\n%swant\n%s", tc.rule, tc.flag, code, tc.code, out, tc.out)
		}
		wantFiles(t, map[string]string{"main.go": tc.want})
	}

	t.Run("two rules change the same code", func(t *testing.T) {
		const wrapped = "package main\n\nimport \"log\"\n\nfunc main() {\n\twrap(func() {\n\t\tlog.Println(\"x\")\n\t})()\n}\n\nfunc wrap(f func()) func() { return f }\n"
		put(t, map[string]string{"main.go": wrapped, "golyze.yaml": "rules:\n  local/r: { level: error, fix: safe }\n  local/unwrap: { level: error, fix: safe }\n"})
		code, out := golyze("--fix")
		if code != 0 || strings.Count(out, ": fixed: ") != 2 || strings.Count(out, "\n") != 2 {
			t.Errorf("exit %d\n%s", code, out)
		}
		wantFiles(t, map[string]string{"main.go": strings.NewReplacer("Println", "Print", "wrap(func() {", "func() {", "})()", "}()").Replace(wrapped)})
	})

	t.Run("one rule breaks the package", func(t *testing.T) {
		const two = "package main\n\nimport \"log\"\n\nfunc main() {\n\tlog.Println(\"x\")\n\tlog.Fatal(\"x\")\n}\n"
		put(t, map[string]string{"main.go": two, "golyze.yaml": "rules:\n  local/r: { level: error, fix: safe }\n  local/broken: { level: error, fix: safe }\n"})
		code, out := golyze("--fix")
		const said = "golyze: the fixes of local/broken in example.com/m are left out: the code does not type-check with them\n"
		if code != 1 || !strings.Contains(out, said) || !strings.Contains(out, "main.go:7:6: use Nope (local/broken)\n") || !strings.Contains(out, "main.go:6:6: fixed: use Print (local/r)\n") || strings.Contains(out, "can be fixed") {
			t.Errorf("exit %d\n%s", code, out)
		}
		wantFiles(t, map[string]string{"main.go": strings.Replace(two, "Println", "Print", 1)})
	})

	t.Run("a fix breaks an importer", func(t *testing.T) {
		const lib, api = "package lib\n\nimport \"log\"\n\nfunc Old() {\n\tlog.Println(\"x\")\n}\n", "package main\n\nimport \"example.com/m/lib\"\n\nfunc main() { lib.Old() }\n"
		const use = "// Code generated by hand. DO NOT EDIT.\n\n" + api
		put(t, map[string]string{"main.go": use, "lib/lib.go": lib, "golyze.yaml": "rules:\n  local/r: { level: error, fix: safe }\n  local/api: { level: error, fix: safe }\n"})
		code, out := golyze("--fix")
		if code != 1 || !strings.Contains(out, "golyze: the fixes of local/api in example.com/m/lib are left out: ") || !strings.Contains(out, "lib/lib.go:6:6: fixed: use Print (local/r)\n") {
			t.Errorf("exit %d\n%s", code, out)
		}
		wantFiles(t, map[string]string{"main.go": use, "lib/lib.go": strings.Replace(lib, "Println", "Print", 1)})
		// Of two packages below the broken one, only the one at fault is left.
		const other = "package other\n\nfunc Old() {}\n"
		put(t, map[string]string{"main.go": strings.Replace(use, "import ", "import _ \"example.com/m/a\"\nimport _ \"example.com/m/z\"\nimport ", 1), "lib/lib.go": lib, "a/a.go": other, "z/z.go": other})
		if code, out := golyze("--fix"); code != 1 || strings.Count(out, "left out") != 1 || !strings.Contains(out, "local/api in example.com/m/lib are left out: ") {
			t.Errorf("beside others: exit %d\n%s", code, out)
		}
		wantFiles(t, map[string]string{"a/a.go": strings.Replace(other, "Old", "New", 1), "z/z.go": strings.Replace(other, "Old", "New", 1), "lib/lib.go": strings.Replace(lib, "Println", "Print", 1)})
		// Both sides change together where they can.
		put(t, map[string]string{"main.go": api, "lib/lib.go": lib})
		if code, out := golyze("--fix"); code != 0 || strings.Contains(out, "left out") {
			t.Errorf("both sides: exit %d\n%s", code, out)
		}
		wantFiles(t, map[string]string{"main.go": strings.Replace(api, "Old", "New", 1), "lib/lib.go": strings.NewReplacer("Println", "Print", "Old", "New").Replace(lib)})
		// Only lib breaks at first, and main without the fix of lib.
		const taken = lib + "\nfunc New(name string) {}\n"
		put(t, map[string]string{"main.go": api, "lib/lib.go": taken})
		if code, out := golyze("--fix"); code != 1 || strings.Count(out, "left out") != 2 || !strings.Contains(out, "local/api in example.com/m are left out: ") || !strings.Contains(out, "local/api in example.com/m/lib are left out: ") {
			t.Errorf("the importer holds only with the fix: exit %d\n%s", code, out)
		}
		wantFiles(t, map[string]string{"main.go": api, "lib/lib.go": strings.Replace(taken, "Println", "Print", 1)})
	})

	t.Run("a hint is no fix", func(t *testing.T) {
		put(t, map[string]string{"main.go": src, "golyze.yaml": "rules:\n  local/hinted: error\n"})
		for _, flag := range []string{"--fix", "--fix-suggestions", "--format=text"} {
			if code, out := golyze(flag); code != 1 || strings.Contains(out, "fixed") || !strings.Contains(out, "\thint: h\n") {
				t.Errorf("%s: exit %d\n%s", flag, code, out)
			}
		}
		wantFiles(t, map[string]string{"main.go": src})
	})
}

// Another golyze lints b, whose rules are its own, in every pass.
func TestRunFixWithGoRulesOfSeveralConfigurations(t *testing.T) {
	textFormat(t)
	bin := goRuleModule(t, fixRules)
	read := func(name string) string {
		text, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		return string(text)
	}
	const lib = "package lib\n\nfunc Old() {}\n"
	const use = "package b\n\nimport \"example.com/m/lib\"\n\nfunc G() { lib.Old() }\n"
	const twice = "package b\n\nimport \"log\"\n\nfunc F() {\n\twrap(func() {\n\t\tlog.Println(\"x\")\n\t})()\n}\n\nfunc wrap(f func()) func() { return f }\n"
	put(t, map[string]string{
		"golyze.yaml": "rules:\n  local/api: { level: error, fix: safe }\n",
		"lib/lib.go":  lib,
		"b/golyze.yaml": "rules:\n  local/r: { level: error, fix: safe }\n  local/unwrap: { level: error, fix: safe }\n" +
			"  golyze/unused-suppression: error\n",
		"b/.golyze/rules/go.mod":   strings.Replace(read(".golyze/rules/go.mod"), "example.com/m/rules", "example.com/m/b/rules", 1),
		"b/.golyze/rules/go.sum":   read(".golyze/rules/go.sum"),
		"b/.golyze/rules/rules.go": fixRules,
		"b/b.go":                   twice,
	})
	fixed := strings.NewReplacer("Println", "Print", "wrap(func() {", "func() {", "})()", "}()").Replace(twice)
	for _, tc := range []struct {
		name, use string
		code      int
		out       string
		want      map[string]string
	}{
		{"both", "package b\n\nvar a int //golyze:ignore local/r\n", 0,
			"b/a.go:3:27: fixed: local/r suppresses nothing here; remove it (golyze/unused-suppression)\n" +
				"b/b.go:6:2: fixed: unwrap (local/unwrap)\nb/b.go:7:7: fixed: use Print (local/r)\nlib/lib.go:3:6: fixed: use New (local/api)\n",
			map[string]string{"lib/lib.go": strings.Replace(lib, "Old", "New", 1), "b/a.go": "package b\n\nvar a int\n", "b/b.go": fixed}},
		{"a fix breaks a package of the other", use, 1,
			"golyze: the fixes of local/api in example.com/m/lib are left out: the code does not type-check with them\n" +
				"b/b.go:6:2: fixed: unwrap (local/unwrap)\nb/b.go:7:7: fixed: use Print (local/r)\nlib/lib.go:3:6: use New (local/api)\n\thint: read the guide\n",
			map[string]string{"lib/lib.go": lib, "b/a.go": use, "b/b.go": fixed}},
	} {
		put(t, map[string]string{"lib/lib.go": lib, "b/a.go": tc.use, "b/b.go": twice})
		cmd := exec.Command(bin, "run", "--fix")
		out, _ := cmd.CombinedOutput()
		if code := cmd.ProcessState.ExitCode(); code != tc.code || summarized(string(out)) != tc.out {
			t.Errorf("%s: exit %d, want %d\n%swant\n%s", tc.name, code, tc.code, out, tc.out)
		}
		wantFiles(t, tc.want)
	}

	// The golyze that lints top does not type-check two, which one uses only
	// in the body of a function. The rules of the other print, and read to the
	// end of the input, before its command starts.
	const anyRule = "  modernize/any: error\n"
	put(t, map[string]string{
		"golyze.yaml":   "rules:\n" + anyRule,
		"b/golyze.yaml": "rules:\n  local/r: { level: error, fix: safe }\n  perfsprint/faster-alternative: { level: error, fix: safe }\n" + anyRule,
		"b/.golyze/rules/rules.go": strings.NewReplacer("\"go/ast\"\n", "\"go/ast\"\n\t\"io\"\n\t\"os\"\n",
			"var Analyzers = ", "var (\n\t_, _ = os.Stdout.WriteString(\"printed\\n\")\n\t_, _ = io.ReadAll(os.Stdin)\n)\n\nvar Analyzers = ").Replace(fixRules),
		"b/b.go": "package b\n", "b/a.go": "package b\n",
	})
	const top = "package top\n\nimport \"example.com/m/b/one\"\n\nfunc G(x interface{}) string { return one.G(x) }\n"
	const one = "package one\n\nimport \"example.com/m/b/two\"\n\nfunc G(x interface{}) string { return two.G(\"a\") }\n"
	two := strings.Replace(sprintf, "package b", "package two", 1)
	for _, flag := range []string{"--no-cache", "--deny-warnings"} {
		put(t, map[string]string{"top/top.go": top, "b/one/one.go": one, "b/two/two.go": two})
		cmd := exec.Command(bin, "run", "--fix", flag)
		var stdout, stderr strings.Builder
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		if err := cmd.Run(); err != nil || strings.Count(stdout.String(), ": fixed: ") != 3 || strings.Contains(stderr.String(), "golyze") {
			t.Errorf("%s: %v\n%s%s", flag, err, &stdout, &stderr)
		}
		wantFiles(t, map[string]string{
			"top/top.go":   strings.Replace(top, "interface{}", "any", 1),
			"b/one/one.go": strings.Replace(one, "interface{}", "any", 1),
			"b/two/two.go": strings.Replace(sprintfFixed, "package b", "package two", 1),
		})
	}
}

func TestRunFixKeepsWhatDoesNotTypeCheck(t *testing.T) {
	const broken = "package m\n\nfunc F(x interface{}) { nope() }\n"
	textModule(t, map[string]string{
		"go.mod": "module example.com/m\n\ngo 1.27\n", "golyze.yaml": "rules:\n  modernize/any: error\n", "a.go": broken, "b/b.go": anyParam,
	})
	code, stdout, stderr := run("run", "--fix")
	if code != 1 || stdout != "b/b.go:3:10: fixed: "+anyText+" (modernize/any)\na.go:3:25: undefined: nope (golyze/typecheck)\n" || stderr != "" {
		t.Errorf("exit %d\n%s%s", code, stdout, stderr)
	}
	wantFiles(t, map[string]string{"a.go": broken, "b/b.go": anyFixed})
}

// SA4013 also offers to write !b, which golyze would apply if it came first.
// The operand keeps its parentheses, without which the code means another
// thing. Those around the inner negation stay for t{}.ok, which does not parse
// without them in the header of an if.
func TestRunFixDoubleNegation(t *testing.T) {
	const src = "package m\n\ntype t struct{ ok bool }\n\nfunc F(a, b bool) []bool {\n\tif !!(t{} == t{}) {\n\t\treturn nil\n\t}\n\tif !(!t{}.ok) {\n\t\treturn nil\n\t}\n\treturn []bool{!!b, !(!b), !!!!b, a && !!(a || b)}\n}\n"
	textModule(t, map[string]string{"go.mod": "module example.com/m\n\ngo 1.27\n", "golyze.yaml": "rules:\n  staticcheck/SA4013: error\n", "a.go": src})
	if code, stdout, stderr := run("run", "--fix-suggestions"); code != 0 || stderr != "" {
		t.Errorf("exit %d\n%s%s", code, stdout, stderr)
	}
	wantFiles(t, map[string]string{"a.go": strings.NewReplacer("!!(t{} == t{})", "(t{} == t{})", "!(!t{}.ok)", "(t{}.ok)", "!!b, !(!b), !!!!b, a && !!(a || b)", "b, b, b, a && (a || b)").Replace(src)})
}

// The code keeps its indentation and the file its line ends, also when gofmt does
// not format it afterwards.
func TestRunFixBlankLines(t *testing.T) {
	const (
		src   = "package m\n\nfunc F(x int) int {\n\n\tif x > 0 {\n\t\tx++\n\t\treturn x\n\t}\n\treturn 0\n}\n\ntype T struct{}\n\ntype TT struct {\n\tT\n\tm int\n}\n"
		fixed = "package m\n\nfunc F(x int) int {\n\tif x > 0 {\n\t\tx++\n\n\t\treturn x\n\t}\n\n\treturn 0\n}\n\ntype T struct{}\n\ntype TT struct {\n\tT\n\n\tm int\n}\n"
		odd   = "\nvar  odd = TT{}.m\n"
	)
	crlf := func(s string) string { return strings.ReplaceAll(s, "\n", "\r\n") }
	for name, tc := range map[string]struct{ src, want string }{
		"unformatted": {src + odd, fixed + odd}, "CRLF": {crlf(src), crlf(fixed)}, "unformatted with CRLF": {crlf(src + odd), crlf(fixed + odd)},
	} {
		t.Run(name, func(t *testing.T) {
			textModule(t, map[string]string{
				"go.mod":      "module example.com/m\n\ngo 1.27\n",
				"golyze.yaml": "extends:\n  - golyze:nlreturn/all\n  - golyze:whitespace/all\n  - golyze:wsl/all\n  - golyze:embeddedstructfieldcheck\n",
				"a.go":        tc.src,
			})
			_, diff, _ := run("run", "--fix-suggestions", "--diff")
			if code, stdout, stderr := run("run", "--fix-suggestions"); code != 0 || stderr != "" {
				t.Errorf("exit %d\n%s%s", code, stdout, stderr)
			}
			wantFiles(t, map[string]string{"a.go": tc.want})
			if err := os.WriteFile("a.go", []byte(tc.src), 0o600); err != nil {
				t.Fatal(err)
			}
			apply := exec.Command("git", "apply", "-p1")
			apply.Stdin = strings.NewReader(diff)
			if out, err := apply.CombinedOutput(); err != nil {
				t.Fatalf("%v: %s\n%s", err, out, diff)
			}
			wantFiles(t, map[string]string{"a.go": tc.want})
		})
	}
}

// wsl_v5 takes the rest of a comment that starts on the line of a brace or a
// colon for blank lines.
func TestRunFixKeepsCommentOfOpeningLine(t *testing.T) {
	const (
		head    = "package m\n\nfunc x() {}\n\n"
		message = "unnecessary whitespace (leading-whitespace) (wsl_v5/whitespace)\n"
	)
	for name, tc := range map[string]struct{ src, want, out string }{
		"no blank line":              {src: "func F() { /* a\n\tb */\n\tx()\n}\n\nfunc G() {\n\t/* c */\n}\n"},
		"blank lines in the comment": {src: "func F() { /* a\n\n\n\tb\n\n\n*/\n\tx()\n}\n"},
		"two comments":               {src: "func F() { /* a\n\tb */ /* c\n\td */\n\t// e\n\tx()\n}\n"},
		"case":                       {src: "func F(n int) {\n\tswitch n {\n\tcase 1: /* a\n\t\tb */\n\t\tx()\n\t}\n}\n"},
		"line directive":             {src: "//line b.go:90\nfunc F() { /* a\n\tb */\n\tx()\n}\n"},
		"closing line":               {src: "func F() {\n\tx() /* a\n\tb\n\tc */}\n"},
		"blank line below": {
			"func F() { /* a\n\tb */\n\n\tx()\n}\n", "func F() { /* a\n\tb */\n\tx()\n}\n", "a.go:7:1: fixed: " + message,
		},
		"blank line between comments": {
			"func F() { /* a\n\tb */\n\n\t// c\n\tx()\n}\n", "func F() { /* a\n\tb */\n\t// c\n\tx()\n}\n", "a.go:7:1: fixed: " + message,
		},
	} {
		for end, eol := range map[string]string{"LF": "\n", "CRLF": "\r\n"} {
			t.Run(name+" with "+end, func(t *testing.T) {
				text := func(s string) string { return strings.ReplaceAll(head+s, "\n", eol) }
				textModule(t, map[string]string{
					"go.mod": "module example.com/m\n\ngo 1.27\n", "golyze.yaml": "extends:\n  - golyze:wsl_v5/all\n", "a.go": text(tc.src),
				})
				wantFixRun(t, "--fix", 0, tc.out, "")
				wantFiles(t, map[string]string{"a.go": text(cmp.Or(tc.want, tc.src))})
			})
		}
	}
}

// The \r of CRLF line ends are not in the text of a comment, whose length
// go/ast takes for the end.
func TestRunAfterLongCommentWithCRLF(t *testing.T) {
	const (
		comment = "\t/*\n\t\ta\n\t\tb\n\t\tc\n\t\td\n\t*/\n"
		// Only H has a blank line, below its comment.
		src = "package m\n\nfunc F() {\n" + comment + "\tprintln()\n}\n\nfunc G() {\n\tprintln()\n" + comment + "}\n\n" +
			"func H() {\n\tprintln()\n" + comment + "\n}\n\n" +
			"func I(n int) {\n\tswitch n {\n\tcase 1:\n\t\tprintln()\n\t" + comment + "\tcase 2:\n\t}\n}\n"
		fixable = " can be fixed with --fix\n"
	)
	for rule, want := range map[string]string{
		"whitespace/unnecessary-newline: error": "a.go:32:1: unnecessary trailing newline (whitespace/unnecessary-newline)\n1 finding" + fixable,
		"wsl/whitespace: error": "a.go:21:1: block should not end with a whitespace (or comment) (wsl/whitespace)\n" +
			"a.go:32:1: block should not end with a whitespace (or comment) (wsl/whitespace)\n2 findings" + fixable,
		"wsl_v5/whitespace: { level: error, options: { case-max-lines: 1 } }": "a.go:31:1: unnecessary whitespace (trailing-whitespace) (wsl_v5/whitespace)\n" +
			"a.go:43:4: missing whitespace below this line (case-trailing-newline) (wsl_v5/whitespace)\n2 findings" + fixable,
		"revive/empty-lines: error": "a.go:23:10: empty-lines: extra empty line at the end of a block (revive/empty-lines)\n",
	} {
		for end, eol := range map[string]string{"LF": "\n", "CRLF": "\r\n"} {
			name, _, _ := strings.Cut(rule, ":")
			t.Run(name+" with "+end, func(t *testing.T) {
				textModule(t, map[string]string{
					"go.mod": "module example.com/m\n\ngo 1.27\n", "golyze.yaml": "rules:\n  " + rule + "\n", "a.go": strings.ReplaceAll(src, "\n", eol),
				})
				wantFixRun(t, "", 1, want, "")
			})
		}
	}
}

// whitespace and wsl take the lines of a comment for blank when it ends on the
// line of the code below it.
func TestRunFixKeepsCommentBeforeCode(t *testing.T) {
	const comment = "/* a\n\tb\n\tc\n\td\n\t*/"
	for linter, tc := range map[string]struct{ src, out string }{
		"whitespace": {"func F() {\n\tprintln()\n\t" + comment + "}\n", "a.go:9:4: unnecessary trailing newline (whitespace/unnecessary-newline)\n"},
		"wsl": {
			"func F(n int) {\n\tswitch n {\n\tcase 1:\n\t" + comment + "println()\n\t}\n}\n",
			"a.go:5:9: block should not start with a whitespace (wsl/whitespace)\n",
		},
	} {
		for end, eol := range map[string]string{"LF": "\n", "CRLF": "\r\n"} {
			t.Run(linter+" with "+end, func(t *testing.T) {
				src := strings.ReplaceAll("package m\n\n"+tc.src, "\n", eol)
				textModule(t, map[string]string{"go.mod": "module example.com/m\n\ngo 1.27\n", "golyze.yaml": "extends: [golyze:" + linter + "/all]\n", "a.go": src})
				wantFixRun(t, "--fix", 1, tc.out, "")
				wantFiles(t, map[string]string{"a.go": src})
			})
		}
	}
}

// The options of whitespace that make its fix delete a comment make it a
// suggestion.
func TestRunFixUnsafeOptions(t *testing.T) {
	const src = "package m\n\nfunc F() {\n\n\tprintln()\n}\n"
	for options, fixed := range map[string]bool{"": true, ", multi-func: true": false} {
		textModule(t, map[string]string{
			"go.mod": "module example.com/m\n\ngo 1.27\n", "golyze.yaml": "rules:\n  whitespace/unnecessary-newline: { level: error" + options + " }\n", "a.go": src,
		})
		run("run", "--fix")
		got, err := os.ReadFile("a.go")
		if err != nil || (string(got) != src) != fixed {
			t.Errorf("%q: %v\n%s", options, err, got)
		}
	}
}

// What the baseline hides stays as it is, also in the passes over edited code.
func TestRunFixWithABaseline(t *testing.T) {
	textModule(t, map[string]string{
		"go.mod":      "module example.com/m\n\ngo 1.27\n",
		"golyze.yaml": "rules:\n  modernize/any: error\n",
		"a.go":        anyParam,
	})
	record(t, 0, "recorded 1 finding in FILE\n")
	fresh := strings.Replace(anyParam, "F(", "G(", 1)
	put(t, map[string]string{"b.go": fresh})
	wantFixRun(t, "--fix", 0, "b.go:3:10: fixed: "+anyText+" (modernize/any)\n0 findings (1 in the baseline not shown)\n", "")
	want := map[string]string{"a.go": anyParam, "b.go": strings.Replace(anyFixed, "F(", "G(", 1)}
	wantFiles(t, want)
	wantFixRun(t, "--fix", 0, "0 findings (1 in the baseline not shown)\n", "")
	wantFiles(t, want)
}

// The baseline counts by declaration. A fix that renames one does not make what
// is recorded for it something to fix, while others in the file still are.
func TestRunFixRenamesInABaseline(t *testing.T) {
	textFormat(t)
	// The rules read to the end of the input before the command starts.
	bin := goRuleModule(t, strings.NewReplacer("\"go/ast\"\n", "\"go/ast\"\n\t\"io\"\n\t\"os\"\n",
		"var Analyzers = ", "var _, _ = io.ReadAll(os.Stdin)\n\nvar Analyzers = ").Replace(fixRules))
	golyze := func(args ...string) (int, string) {
		out, err := exec.Command(bin, args...).CombinedOutput()
		if ee := (*exec.ExitError)(nil); err != nil && !errors.As(err, &ee) {
			t.Fatal(err)
		} else if ee != nil {
			return ee.ExitCode(), summarized(string(out))
		}
		return 0, summarized(string(out))
	}
	const old = "package main\n\nimport \"log\"\n\nfunc Old() { log.Println(\"x\") }\n\nfunc wrap(f func()) func() { return f }\n"
	put(t, map[string]string{"golyze.yaml": "rules:\n  local/r: { level: error, fix: safe }\n", "main.go": old + "\nfunc main() {}\n"})
	if code, out := golyze("baseline", "record"); code != 0 {
		t.Fatalf("exit %d\n%s", code, out)
	}
	// The fix of main's log.Println waits for the one around it.
	put(t, map[string]string{
		"golyze.yaml": "rules:\n  local/r: { level: error, fix: safe }\n  local/unwrap: { level: error, fix: safe }\n  local/api: { level: error, fix: safe }\n",
		"main.go":     old + "\nfunc main() { wrap(func() { log.Println(\"x\") })() }\n",
	})
	if code, out := golyze("run", "--fix"); code != 1 || strings.Count(out, ": fixed: ") != 3 || !strings.Contains(out, "\nmain.go:5:18: use Print (local/r)\n") {
		t.Errorf("exit %d\n%s", code, out)
	}
	wantFiles(t, map[string]string{"main.go": strings.Replace(old, "Old", "New", 1) + "\nfunc main() { func() { log.Print(\"x\") }() }\n"})
}

// Each pass reads the configuration again, which a pipe does not allow.
func TestRunFixWithAConfigThatIsNoFile(t *testing.T) {
	textModule(t, map[string]string{"go.mod": "module example.com/m\n\ngo 1.27\n", "a.go": anyParam})
	wantFixRun(t, "--fix --config /dev/stdin", 2, "", "golyze: --fix and --fix-suggestions read the configuration several times, so --config has to name a regular file: /dev/stdin\n")
	wantFiles(t, map[string]string{"a.go": anyParam})
}

// The temporary directory can be in the module.
func TestRunFixWithTempDirInTheModule(t *testing.T) {
	textModule(t, map[string]string{
		"go.mod":      "module example.com/m\n\ngo 1.27\n",
		"golyze.yaml": "rules:\n  modernize/any: error\n  perfsprint/faster-alternative: error\n",
		"a.go":        "package m\n\nimport \"fmt\"\n\nfunc F(x interface{}) error { return fmt.Errorf(\"x\") }\n",
		"tmp/x.txt":   "",
	})
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", filepath.Join(dir, "tmp"))
	if code, stdout, stderr := run("run", "--fix-suggestions"); code != 0 || stderr != "" {
		t.Errorf("exit %d\n%s%s", code, stdout, stderr)
	}
	wantFiles(t, map[string]string{"a.go": "package m\n\nimport \"errors\"\n\nfunc F(x any) error { return errors.New(\"x\") }\n"})
}

func TestRunFixTimesTheFirstRun(t *testing.T) {
	textModule(t, map[string]string{
		"go.mod":      "module example.com/m\n\ngo 1.27\n",
		"golyze.yaml": "rules:\n  modernize/any: error\n",
		"a.go":        "package m\n\nfunc F(x interface{}) {}\n",
		"b/b.go":      "package b\n",
	})
	code, _, stderr := run("run", "--fix", "--timing", "--no-cache")
	if code != 0 {
		t.Errorf("exit %d", code)
	}
	wantOneTable(t, stderr, "2 of 2", "modernize/any")
	wantFiles(t, map[string]string{"a.go": "package m\n\nfunc F(x any) {}\n"})
}

// The findings of the guard rules are for a person to decide about: --fix
// leaves them, and what they are about.
func TestRunFixLeavesTheGuardRules(t *testing.T) {
	const strict = "rules:\n  modernize/any: error\n  golyze/missing-baseline: error\n  golyze/new-suppression: error\n  golyze/weakened-config: error\n"
	files := map[string]string{
		"go.mod":      "module example.com/m\n\ngo 1.27\n",
		"golyze.yaml": strict + "  errcheck/unchecked-error: error\n",
		"a.go":        "package m\n\nvar A = 1\n",
	}
	textModule(t, files)
	ownGit(t)
	git(t, "init", "-q")
	if code, stdout, stderr := run("baseline", "record", "--rules", recordGuard); code != 0 {
		t.Fatalf("exit %d\n%s%s", code, stdout, stderr)
	}
	git(t, "add", "-A")
	git(t, "commit", "-q", "-m", "base")
	record := map[string]string{}
	if err := filepath.WalkDir(".golyze", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(name)
		record[name] = string(b)
		return err
	}); err != nil || len(record) == 0 {
		t.Fatal(record, err)
	}
	const weaker, before = strict + "  errcheck/unchecked-error: off\n", "package m\n\nfunc F(x interface{}) {}\n\nfunc G(x interface{}) {} //golyze:ignore modernize/any why\n"
	for _, args := range [][]string{{"--fix"}, {"--fix", "--new=HEAD"}, {"--fix", "--diff"}} {
		put(t, map[string]string{"golyze.yaml": weaker, "a.go": before})
		code, stdout, stderr := run(append([]string{"run"}, args...)...)
		if code != 1 {
			t.Errorf("%q: exit %d\n%s%s", args, code, stdout, stderr)
		}
		want := map[string]string{"golyze.yaml": weaker, "go.mod": files["go.mod"], "a.go": strings.Replace(before, "interface{}", "any", 1)}
		if args[len(args)-1] == "--diff" {
			want["a.go"] = before
		} else if strings.Count(stdout, ": fixed: ") != 1 || !strings.Contains(stdout, "(golyze/weakened-config)") || !strings.Contains(stdout, "(golyze/new-suppression)") {
			t.Errorf("%q: exit %d\n%s%s", args, code, stdout, stderr)
		}
		maps.Copy(want, record)
		wantFiles(t, want)
	}
	// Without the record, one finding names the command that writes it.
	if err := os.RemoveAll(".golyze"); err != nil {
		t.Fatal(err)
	}
	code, stdout, stderr := run("run", "--fix")
	if code != 1 || !strings.Contains(stdout, "(golyze/missing-baseline)") {
		t.Errorf("without a record: exit %d\n%s%s", code, stdout, stderr)
	}
	if _, err := os.Stat(".golyze"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the record: %v", err)
	}
}
