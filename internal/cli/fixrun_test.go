package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/golyze/golyze/internal/cachetest"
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

// notWritten is what a run with --fix says of a finding of modernize/any in a file
// that golyze does not write.
func notWritten(at string) string {
	return "golyze: the fix of modernize/any is left out at " + at + ": it edits a file that golyze does not write, such as one behind a symbolic link or of another module\n"
}

// Fixes that a run does not apply, and comments that go with the code.
func TestRunFixSaysWhatItLeavesOutAndDeletes(t *testing.T) {
	textModule(t, map[string]string{
		"go.mod":       "module example.com/m\n\ngo 1.27\n",
		".golyze.yaml": "rules:\n  modernize/any: error\n  modernize/slicescontains: { level: error, fix: suggestion }\n  golyze/unused-suppression: error\n",
		"c/c.go":       "package c\n\nimport \"C\"\n\nvar a, b interface{}\nvar c int //golyze:ignore modernize/any\n",
		"a.go":         "package m\n\nfunc F(a []int) bool {\n\t// Stays.\n\tfor _, x := range a { // each one\n\t\tif x == 1 {\n\t\t\treturn true /* found */\n\t\t}\n\t}\n\treturn false\n}\n",
	})
	const cgo = "golyze: the fix of modernize/any is left out at c/c.go:5: golyze fixes no file that imports \"C\"\n" +
		"golyze: the fix of golyze/unused-suppression is left out at c/c.go:6: golyze fixes no file that imports \"C\"\n"
	const deleted = "golyze: a.go:5: the fix of modernize/slicescontains deletes the comment // each one\n" +
		"golyze: a.go:5: the fix of modernize/slicescontains deletes the comment /* found */\n"
	if _, _, stderr := run("run"); stderr != "" {
		t.Errorf("without --fix: %s", stderr)
	}
	for flag, want := range map[string]string{"--fix": cgo, "--fix-suggestions": cgo + deleted} {
		if code, _, stderr := run("run", flag, "--diff"); code != 1 || stderr != want {
			t.Errorf("%s: exit %d\n%swant\n%s", flag, code, stderr, want)
		}
	}
}

// Comments that go with an import that the fixes leave unused.
func TestRunFixSaysWhichImportCommentsItDeletes(t *testing.T) {
	const (
		head  = "package m\n\nimport (\n\t\"fmt\" // twice\n"
		tail  = ")\n\nfunc F(x []int) {\n\t%s\n\tfmt.Println(x)\n}\n"
		order = "sort.Slice(x, func(i, j int) bool { return x[i] < x[j] })"
		line  = "removing an import that the fixes left unused deletes the comment "
	)
	textModule(t, map[string]string{
		"go.mod":       "module example.com/m\n\ngo 1.27\n",
		".golyze.yaml": "rules:\n  modernize/slicessort: error\n",
		"m.go":         head + "\t// TODO: drop sort.\n\t/* stable */ \"sort\" // twice\n" + fmt.Sprintf(tail, order),
	})
	want := "golyze: m.go: " + line + "// twice\ngolyze: m.go:5: " + line + "// TODO: drop sort.\ngolyze: m.go:6: " + line + "/* stable */\n"
	if code, _, stderr := run("run", "--fix"); code != 0 || stderr != want {
		t.Errorf("exit %d\n%swant\n%s", code, stderr, want)
	}
	wantFiles(t, map[string]string{"m.go": strings.Replace(head, "\t\"fmt", "\t\"slices\"\n\t\"fmt", 1) + fmt.Sprintf(tail, "slices.Sort(x)")})
}

// A fix that a declaration makes import a package again, under another name, is
// left out, also when a later pass finds it, and the finding stays.
func TestRunFixImportsOnce(t *testing.T) {
	const (
		src   = "package m\n\nfunc A(out, m map[string]int) {\n\tfor k, v := range m {\n\t\tout[k] = v\n\t}\n}\n\nfunc B(maps []map[string]int, out map[string]int) {\n\tfor _, m := range maps {\n\t\tfor k, v := range m {\n\t\t\tout[k] = v\n\t\t}\n\t}\n}\n"
		fixed = "package m\n\nimport \"maps\"\n\nfunc A(out, m map[string]int) {\n\tmaps.Copy(out, m)\n}\n\nfunc B(maps []map[string]int, out map[string]int) {\n\tfor _, m := range maps {\n\t\tfor k, v := range m {\n\t\t\tout[k] = v\n\t\t}\n\t}\n}\n"
		left  = "a.go:12:4: mapsloop: Replace m[k]=v loop with maps.Copy (modernize/mapsloop)\n"
		note  = "golyze: the fix of modernize/mapsloop is left out at a.go:12: it imports \"maps\" a second time\n"
	)
	textModule(t, map[string]string{
		"go.mod":       "module example.com/m\n\ngo 1.27\n",
		".golyze.yaml": "rules:\n  modernize/mapsloop: error\n  staticcheck/ST1019: error\n",
		"a.go":         src,
	})
	wantFixRun(t, "--fix", 1, "a.go:5:3: fixed: mapsloop: Replace m[k]=v loop with maps.Copy (modernize/mapsloop)\n"+left, note)
	wantFiles(t, map[string]string{"a.go": fixed})
	// Now the import is there from the start, and the finding counts as one
	// that --fix cannot fix.
	wantFixRun(t, "", 1, left, "")
	wantFixRun(t, "--fix", 1, left, note)
	wantFiles(t, map[string]string{"a.go": fixed})
}

// errorfRules replace fmt.Errorf by errors.New and leave the imports to golyze.
const errorfRules = `package rules

import (
	"go/ast"

	"golang.org/x/tools/go/analysis"
)

var Analyzers = []*analysis.Analyzer{{Name: "errorf", Doc: "errorf", Run: func(pass *analysis.Pass) (any, error) {
	for _, f := range pass.Files {
		ast.Inspect(f, func(n ast.Node) bool {
			if s, ok := n.(*ast.SelectorExpr); ok && s.Sel.Name == "Errorf" {
				pass.Report(analysis.Diagnostic{Pos: s.Pos(), Message: "use errors.New", SuggestedFixes: []analysis.SuggestedFix{
					{Message: "use errors.New", TextEdits: []analysis.TextEdit{{Pos: s.Pos(), End: s.End(), NewText: []byte("errors.New")}}},
				}})
			}
			return true
		})
	}
	return nil, nil
}}}
`

const anyFixed = "package m\n\nfunc F(x any) {}\n"

const (
	sprintf      = "package b\n\nimport \"fmt\"\n\nfunc G(s string) string { return fmt.Sprintf(\"%s\", s) }\n"
	sprintfFixed = "package b\n\nfunc G(s string) string { return s }\n"
	sprintfText  = "S1025: the argument is already a string, there's no need to use fmt.Sprintf"
	anyText      = "any: interface{} can be replaced by any"
)

func TestRunFix(t *testing.T) {
	for _, tc := range []struct{ name, args, before, after string }{
		{
			"text", "",
			"a.go:3:10: fixed: " + anyText + " (modernize/any)\nb/b.go:5:34: " + sprintfText + " (staticcheck/S1025)\n1 more finding can be fixed with --fix-suggestions\n",
			"b/b.go:5:34: " + sprintfText + " (staticcheck/S1025)\n1 more finding can be fixed with --fix-suggestions\n",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			textModule(t, map[string]string{
				"go.mod":       "module example.com/m\n\ngo 1.27\n",
				".golyze.yaml": "rules:\n  modernize/any: warning\n  staticcheck/S1025: error\n",
				"a.go":         anyParam, "b/b.go": sprintf,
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
		"go.mod":       "module example.com/m\n\ngo 1.27\n",
		".golyze.yaml": "rules:\n  modernize/any: warning\n  staticcheck/S1025: error\n",
		"a.go":         anyParam, "b/b.go": sprintf,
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
		{"", "modernize/any staticcheck/S1025", "absent"},
		{"--fix", "staticcheck/S1025", "modernize/any"},
		{"--fix", "staticcheck/S1025", ""},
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
		".golyze.yaml": "rules:\n  modernize/any: warning\n  staticcheck/S1025: error\n" +
			"overrides:\n  - files: [shadow/**]\n    rules:\n      modernize/any: shadow\n",
		"a.go": anyParam, "b.go": strings.Replace(anyParam, "F", "G", 1), "shadow/a.go": anyParam, "b/b.go": sprintf,
	})
	const want = "a.go:3:10: " + anyText + " (modernize/any)\nb.go:3:10: " + anyText + " (modernize/any)\nb/b.go:5:34: " + sprintfText + " (staticcheck/S1025)\n"
	for range 2 {
		wantFixRun(t, "", 1, want+"2 findings can be fixed with --fix\n", "")
	}
	wantFixRun(t, "--no-cache a.go", 0, "a.go:3:10: "+anyText+" (modernize/any)\n1 finding can be fixed with --fix\n", "")
	wantFixRun(t, "./b", 1, "b/b.go:5:34: "+sprintfText+" (staticcheck/S1025)\n", "")
}

// Imports that the fixes left unused go, and those of the standard library
// that they lack come. A file that gofmt accepts stays so, and another is not
// formatted.
func TestRunFixImports(t *testing.T) {
	const ugly = "package m\n\nimport \"fmt\"\n\nfunc  H() error { return fmt.Errorf(\"x\") }\n"
	textFormat(t)
	bin := goRuleModule(t, errorfRules)
	if err := os.Remove("main.go"); err != nil {
		t.Fatal(err)
	}
	put(t, map[string]string{
		".golyze.yaml": "rules:\n  staticcheck/S1025: error\n  local/errorf: error\n",
		"a.go":         "package m\n\nimport (\n\t\"fmt\"\n\t\"os\"\n)\n\nfunc F(s string) string { return os.Args[0] + fmt.Sprintf(\"%s\", s) }\n",
		"b.go":         "package m\n\nimport \"fmt\"\n\nfunc G() error { return fmt.Errorf(\"x\") }\n\nvar _ = fmt.Sprint\n",
		"c.go":         ugly,
		"a_test.go":    "package m\n\nimport \"testing\"\n\nfunc TestF(*testing.T) { F(\"\") }\n",
	})
	out, err := exec.Command(bin, "run", "--fix-suggestions").Output()
	if err != nil || strings.Count(string(out), ": fixed: ") != 3 {
		t.Errorf("%v\n%s", err, out)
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
			"go.mod":       "module example.com/m\n\ngo 1.27\n",
			".golyze.yaml": "rules:\n  modernize/slicescontains: error\n",
			"a.go":         strings.TrimSuffix(src.String(), "\n"),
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
			want += fmt.Sprintf("\nfunc F%d(xs []string) bool {\n\tprintln()\n\tfound := slices.Contains(xs, \"a\")\n\treturn found\n}\n", i)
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

// A rule that renames Old to New and one that renames it back want the
// opposite of each other.
func TestRunFixesThatUndoEachOther(t *testing.T) {
	textFormat(t)
	bin := goRuleModule(t, strings.Replace(fixRules, "rename(\"api\", \"Old\", \"New\"),", "rename(\"api\", \"Old\", \"New\"),\n\trename(\"back\", \"New\", \"Old\"),", 1))
	golyze := func(args ...string) (string, string) {
		var stdout, stderr strings.Builder
		cmd := exec.Command(bin, append([]string{"run"}, args...)...)
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		if err := cmd.Run(); cmd.ProcessState.ExitCode() != 1 {
			t.Errorf("%q: %v", args, err)
		}
		return summarized(stdout.String()), summarized(stderr.String())
	}
	const src = "package main\n\nfunc Old() {}\n\nfunc main() {}\n"
	const left = "main.go:3:6: use New (local/api)\n"
	const stderr = "golyze: the fixes of local/api and local/back in main.go undo each other: change the code by hand at line 3\n"
	put(t, map[string]string{
		".golyze.yaml": "rules:\n  local/r: { level: error, fix: safe }\n  local/api: { level: error, fix: safe }\n  local/back: { level: error, fix: safe }\n",
		"main.go":      src,
	})
	for _, args := range [][]string{{"--fix"}, {"--fix", "--diff"}} {
		want := left
		if len(args) > 1 {
			want = ""
		}
		if out, errs := golyze(args...); out != want || errs != stderr {
			t.Errorf("%q:\n%swant\n%sstderr: %s", args, out, want, errs)
		}
		wantFiles(t, map[string]string{"main.go": src})
	}

	const printing = "package main\n\nimport \"log\"\n\nfunc Old() {}\n\nfunc main() { log.Println() }\n"
	put(t, map[string]string{"main.go": printing})
	fixed := strings.Replace(printing, "Println", "Print", 1)
	line5 := strings.NewReplacer("line 3", "line 5").Replace(stderr)
	left5 := strings.Replace(left, ":3:6:", ":5:6:", 1)
	for _, want := range []string{"main.go:7:19: fixed: use Print (local/r)\n" + left5, left5} {
		if out, errs := golyze("--fix"); out != want || errs != line5 {
			t.Errorf("\n%swant\n%sstderr: %s", out, want, errs)
		}
		wantFiles(t, map[string]string{"main.go": fixed})
	}
}

func TestRunFixSuppressions(t *testing.T) {
	const f = "func F(x interface{}) {}"
	textModule(t, map[string]string{
		"go.mod":       "module example.com/m\n\ngo 1.27\n",
		".golyze.yaml": "rules:\n  modernize/any: error\n  modernize/minmax: warning\n  govet/unusedresult: warning\n  golyze/unused-suppression: warning\n",
		"line/a.go":    "package m\n\n// F does it.\n//golyze:ignore modernize/minmax it is needed\n" + f + "\n",
		"end/a.go":     "package m\n\nvar a int //golyze:ignore modernize/minmax\n",
		"first/a.go":   "package m\n\n" + f + " //golyze:ignore modernize/minmax,modernize/any why\n",
		"same/a.go":    "package m\n\n" + f + " //golyze:ignore modernize/minmax,govet/unusedresult see modernize/minmax\n",
		"middle/a.go":  "package m\n\n" + f + " //golyze:ignore modernize/minmax,modernize/any,govet/unusedresult why\n",
		"last/a.go":    "package m\n\n" + f + " //golyze:ignore modernize/any,modernize/minmax why\n",
		"all/a.go":     "package m\n\nvar a int //golyze:ignore modernize/any,modernize/minmax,govet/unusedresult\n",
		"whole/a.go":   "//golyze:ignore-file modernize/minmax\n\npackage m\n",
		"next/a.go":    "//golyze:ignore-file modernize/minmax\n//golyze:ignore-file govet/unusedresult\n\npackage m\n\n//golyze:ignore modernize/minmax one\n//golyze:ignore modernize/any two\n//golyze:ignore govet/unusedresult,modernize/minmax three\n//golyze:ignore modernize/minmax four\n" + f + "\n",
		"crlf/a.go":    "package m\r\n\r\nvar a int //golyze:ignore modernize/minmax\r\n\r\n//golyze:ignore modernize/minmax\r\nvar b int\r\n",
		"eof/a.go":     "package m\n\nvar a int //golyze:ignore modernize/minmax",
		"tests/a.go":   "package m\n\nvar a int //golyze:ignore modernize/minmax\n", "tests/a_test.go": "package m\n",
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
		"last/a.go":   "package m\n\n" + f + " //golyze:ignore modernize/any why\n",
		"all/a.go":    "package m\n\nvar a int\n",
		"whole/a.go":  "package m\n",
		"next/a.go":   "package m\n\n//golyze:ignore modernize/any two\n" + f + "\n",
		"crlf/a.go":   "package m\r\n\r\nvar a int\r\n\r\nvar b int\r\n",
		"eof/a.go":    "package m\n\nvar a int",
		"tests/a.go":  "package m\n\nvar a int\n",
	})
	wantFixRun(t, "--fix", 0, "", "")
	const unsafe = "package m\n\nvar a int //golyze:ignore modernize/minmax\n"
	put(t, map[string]string{"end/a.go": unsafe, ".golyze.yaml": "rules:\n  modernize/minmax: warning\n  golyze/unused-suppression: { level: warning, fix: suggestion }\n"})
	if code, stdout, _ := run("run", "--fix", "end/a.go"); code != 0 || !strings.HasSuffix(stdout, "1 more finding can be fixed with --fix-suggestions\n") {
		t.Errorf("as a suggestion: exit %d\n%s", code, stdout)
	}
	wantFiles(t, map[string]string{"end/a.go": unsafe})
}

// A fix of a Go rule can write a suppression, which then needs a reason like any
// other.
func TestRunFixThatAddsASuppression(t *testing.T) {
	textFormat(t)
	bin := goRuleModule(t, strings.Replace(fixRules, `"Old", "New"`, `"Old", "New //golyze:ignore local/r"`, 1))
	const src = "package main\n\nconst (\n\tZero = iota\n\tOld\n)\n\nvar x = Old\n\nfunc main() { _ = x }\n"
	put(t, map[string]string{
		".golyze.yaml": "rules:\n  local/r: error\n  local/api: { level: error, fix: safe }\n  golyze/suppression-reason: error\n",
		"main.go":      src,
	})
	out, _ := exec.Command(bin, "run", "--fix").CombinedOutput()
	if strings.Count(string(out), ": fixed: ") != 2 || strings.Count(string(out), "this comment gives no reason") != 2 {
		t.Errorf("%s", out)
	}
	want := strings.ReplaceAll(src, "Old", "New //golyze:ignore local/r")
	wantFiles(t, map[string]string{"main.go": strings.Replace(want, "\tNew ", "\tNew  ", 1)}) // as gofmt does
}

// The fix makes one group of the declarations, and the comment would hide what
// is wrong with the others.
func TestRunFixThatWidensASuppression(t *testing.T) {
	textFormat(t)
	bin := goRuleModule(t, `package rules

import (
	"go/ast"

	"golang.org/x/tools/go/analysis"
)

var Analyzers = []*analysis.Analyzer{{Name: "group", Doc: "group", Run: func(pass *analysis.Pass) (any, error) {
	for _, f := range pass.Files {
		for _, d := range f.Decls {
			fn, ok := d.(*ast.FuncDecl)
			if !ok || len(fn.Body.List) < 3 {
				continue
			}
			if _, ok := fn.Body.List[2].(*ast.DeclStmt); !ok {
				continue
			}
			first, second, third := fn.Body.List[0], fn.Body.List[1], fn.Body.List[2]
			pass.Report(analysis.Diagnostic{Pos: second.Pos(), Message: "group them", SuggestedFixes: []analysis.SuggestedFix{{TextEdits: []analysis.TextEdit{
				{Pos: first.Pos(), End: third.End(), NewText: []byte("var (\n\t\ta interface{}\n\t\tb int\n\t\tc interface{}\n\t)")},
			}}}})
		}
	}
	return nil, nil
}}}
`)
	const src = "package main\n\nfunc main() {\n\t//golyze:ignore modernize/any it is old\n\tvar a interface{}\n\tvar b int\n\tvar c interface{}\n\n\tprintln(a, b, c)\n}\n"
	put(t, map[string]string{
		".golyze.yaml": "rules:\n  modernize/any: { level: error, fix: suggestion }\n  local/group: { level: error, fix: safe }\n",
		"main.go":      src,
	})
	for _, args := range [][]string{{}, {}, {"--fix"}} {
		cmd := exec.Command(bin, append([]string{"run"}, args...)...)
		out, _ := cmd.CombinedOutput()
		stdout := summarized(string(out))
		if cmd.ProcessState.ExitCode() != 1 || strings.Contains(stdout, "with --fix\n") || strings.Contains(stdout, ": fixed: ") || !strings.Contains(stdout, "main.go:6:2: ") || !strings.Contains(stdout, "main.go:7:8: ") {
			t.Errorf("%q: exit %d\n%s", args, cmd.ProcessState.ExitCode(), stdout)
		}
		wantFiles(t, map[string]string{"main.go": src})
	}
}

// The finding that a comment hides is missing while the package it calls, or one
// further away, lacks a generated file.
func TestRunFixKeepsSuppressionsWithoutADependency(t *testing.T) {
	const use = "package use\n\nimport \"example.com/m/dep\"\n\nfunc F() {\n\tdep.Close() //golyze:ignore govet/unusedresult best effort\n}\n"
	const far = "package far\n\nimport \"example.com/m/use\"\n\nvar a = use.F //golyze:ignore govet/unusedresult\n"
	gen := map[string]string{"dep/gen.go": "package dep\n\ntype Error interface {\n\terror\n\tCode() int\n}\n"}
	textModule(t, map[string]string{
		"go.mod":       "module example.com/m\n\ngo 1.27\n",
		".golyze.yaml": "rules:\n  govet/unusedresult: { level: error, options: { funcs: [example.com/m/dep.Close] } }\n  golyze/unused-suppression: error\n",
		"dep/d.go":     "package dep\n\nfunc Close() Error { return nil }\n",
		"use/u.go":     use,
		"far/f.go":     far,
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
	wantFiles(t, map[string]string{"use/u.go": use, "far/f.go": strings.Replace(far, " //golyze:ignore govet/unusedresult", "", 1)})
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
				edits = append(edits, analysis.TextEdit{Pos: id.Pos(), End: id.End(), NewText: []byte("New //golyze:ignore local/r")})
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
		".golyze.yaml": "rules:\n  local/r: error\n  local/api: { level: error, fix: safe }\n  golyze/suppression-reason: error\n",
	})
	commitAll(t)
	files := map[string]string{
		"a.go":    "package main\n\nvar x = Old\n",
		"main.go": "package main\n\nconst (\n\tZero = iota\n\tOld\n)\n\nfunc main() { _ = x }\n",
	}
	put(t, files)
	for _, args := range [][]string{{"a.go"}, {"a.go"}, {"--new=HEAD", "a.go"}} {
		out, _ := exec.Command(bin, append([]string{"run", "--fix"}, args...)...).CombinedOutput()
		if !strings.HasPrefix(summarized(string(out)), "golyze: the fix of local/api is left out at a.go:3: it edits a file that the command does not name\na.go:3:9: use New (local/api)\n") || strings.Contains(string(out), "fixed") {
			t.Errorf("%q:\n%s", args, out)
		}
		wantFiles(t, files)
	}
	out, _ := exec.Command(bin, "run", "--fix", "a.go", "main.go").CombinedOutput()
	if strings.Count(string(out), ": fixed: ") != 1 || strings.Count(string(out), "this comment gives no reason") != 2 {
		t.Errorf("%s", out)
	}
}

// While other fixes are tried, the file is in a directory where local/here finds
// nothing.
func TestRunFixKeepsSuppressions(t *testing.T) {
	textFormat(t)
	bin := goRuleModule(t, `package rules

import (
	"go/ast"
	"os"
	"path/filepath"

	"golang.org/x/tools/go/analysis"
)

var Analyzers = []*analysis.Analyzer{{Name: "here", Doc: "here", Run: func(pass *analysis.Pass) (any, error) {
	for _, f := range pass.Files {
		dir := filepath.Dir(pass.Fset.File(f.Pos()).Name())
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err != nil {
			continue
		}
		for _, d := range f.Decls {
			if fn, ok := d.(*ast.FuncDecl); ok && fn.Doc != nil {
				pass.Report(analysis.Diagnostic{Pos: fn.Pos(), Message: "here"})
			}
		}
	}
	return nil, nil
}}}
`)
	const src = "package main\n\n//golyze:ignore local/here it is documented\n// F does it.\nfunc F(x interface{}) {} //golyze:ignore modernize/minmax\n\nfunc main() {}\n"
	put(t, map[string]string{
		".golyze.yaml": "rules:\n  local/here: error\n  modernize/any: error\n  modernize/minmax: warning\n  golyze/unused-suppression: error\n",
		"main.go":      src,
	})
	for _, want := range []string{"main.go:5:10: fixed: " + anyText + " (modernize/any)\nmain.go:5:42: fixed: modernize/minmax suppresses nothing here; remove it (golyze/unused-suppression)\n", ""} {
		cmd := exec.Command(bin, "run", "--fix")
		if out, err := cmd.CombinedOutput(); err != nil || summarized(string(out)) != want {
			t.Errorf("%v\n%swant\n%s", err, out, want)
		}
		wantFiles(t, map[string]string{"main.go": strings.Replace(strings.Replace(src, "interface{}", "any", 1), " //golyze:ignore modernize/minmax", "", 1)})
	}
}

// What a run must not write stays, and its findings are not counted.
func TestRunFixLeavesFiles(t *testing.T) {
	outside := t.TempDir()
	textModule(t, map[string]string{
		"go.mod":         "module example.com/m\n\ngo 1.27\n",
		".golyze.yaml":   "rules:\n  modernize/any: error\n  golyze/unused-suppression: warning\nignores: [ignored/**]\n",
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
	if code != 1 || stdout != want || stderr != notWritten("link/a.go:3") {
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
		"go.mod":       "module example.com/m\n\ngo 1.27\n\nrequire example.com/lib v0.0.0\n\nreplace example.com/lib => ./lib\n",
		".golyze.yaml": "rules:\n  modernize/any: error\n",
		"a.go":         use, "lib/go.mod": "module example.com/lib\n\ngo 1.27\n", "lib/lib.go": lib,
	}
	fixed := strings.Replace(use, "interface{}", "any", 1)
	t.Run("replace", func(t *testing.T) {
		textModule(t, files)
		wantFixRun(t, "--fix ./... example.com/lib", 1, "a.go:5:10: fixed: "+anyText+" (modernize/any)\nlib/lib.go:3:10: "+anyText+" (modernize/any)\n", notWritten("lib/lib.go:3"))
		wantFiles(t, map[string]string{"a.go": fixed, "lib/lib.go": lib})
	})
	t.Run("vendor", func(t *testing.T) {
		textModule(t, files)
		if out, err := exec.Command("go", "mod", "vendor").CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		const vendored = "vendor/example.com/lib/lib.go"
		wantFixRun(t, "--fix a.go "+vendored, 1, "a.go:5:10: fixed: "+anyText+" (modernize/any)\n"+vendored+":3:10: "+anyText+" (modernize/any)\n", notWritten(vendored+":3"))
		wantFiles(t, map[string]string{"a.go": fixed, vendored: lib})
	})
	t.Run("vendor of a directory", func(t *testing.T) {
		textModule(t, files)
		const vendored = "a/vendor/example.com/old/lib.go"
		put(t, map[string]string{vendored: lib})
		wantFixRun(t, "--fix "+vendored, 1, vendored+":3:10: "+anyText+" (modernize/any)\n", notWritten(vendored+":3"))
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
		wantFixRun(t, "--fix ./link/...", 1, "link/lib.go:3:10: "+anyText+" (modernize/any)\n", notWritten("link/lib.go:3"))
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
		wantFixRun(t, "--fix ../link/... ../next/...", 1, "../next/lib.go:3:10: fixed: "+anyText+" (modernize/any)\n../link/lib.go:3:10: "+anyText+" (modernize/any)\n", notWritten("../link/lib.go:3"))
		wantFiles(t, map[string]string{"../link/lib.go": lib, "../next/lib.go": strings.Replace(lib, "interface{}", "any", 1)})
	})
	t.Run("a link to the module cache", func(t *testing.T) {
		textModule(t, nil)
		cache := t.TempDir()
		put(t, map[string]string{filepath.Join(cache, "m@v1.0.0", ".golyze.yaml"): files[".golyze.yaml"], filepath.Join(cache, "m@v1.0.0", "go.mod"): "module example.com/m\n\ngo 1.27\n", filepath.Join(cache, "m@v1.0.0", "lib.go"): lib})
		if err := os.Symlink(filepath.Join(cache, "m@v1.0.0"), "link"); err != nil {
			t.Fatal(err)
		}
		t.Setenv("GOMODCACHE", cache)
		t.Chdir("link")
		wantFixRun(t, "--fix", 1, "lib.go:3:10: "+anyText+" (modernize/any)\n", notWritten("lib.go:3"))
		wantFiles(t, map[string]string{"lib.go": lib})
	})
}

// With a replace directive that names the module itself, two modules have the
// same files.
func TestRunFixWithTwoModulesInOneDirectory(t *testing.T) {
	textModule(t, map[string]string{
		"go.mod":       "module example.com/new\n\ngo 1.27\n\nrequire example.com/old v0.0.0\n\nreplace example.com/old => ./\n",
		".golyze.yaml": "rules:\n  modernize/any: error\n",
		"a.go":         anyParam,
	})
	want := map[string]string{"a.go": anyFixed}
	wantFixRun(t, "--fix ./... example.com/old/...", 0, "a.go:3:10: fixed: "+anyText+" (modernize/any)\n", "")
	wantFiles(t, want)
	// Now the package of the other module comes before those of the main one.
	put(t, map[string]string{"a.go": anyParam, "lib/lib.go": "package lib\n", "old.go": "package m\n\nimport _ \"example.com/old/lib\"\n"})
	wantFixRun(t, "--fix", 0, "a.go:3:10: fixed: "+anyText+" (modernize/any)\n", "")
	wantFiles(t, want)
}

// A file that a symbolic link leads to is in the run under two names, so its
// fix could break the package that has the link.
func TestRunFixLeavesFilesWithLinks(t *testing.T) {
	textModule(t, map[string]string{
		"go.mod":       "module example.com/m\n\ngo 1.27\n",
		".golyze.yaml": "rules:\n  modernize/any: error\n",
		"a.go":         anyParam, "file/a.go": anyParam, "test/x_test.go": anyParam, "dir/a.go": anyParam, "lib/lib.go": anyParam,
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
	if code != 1 || strings.Count(stdout, "fixed: ") != 2 || strings.Contains(stdout, "can be fixed") || !strings.HasPrefix(stderr, "golyze: the fixes of modernize/any are left out at dir/a.go:3, file/a.go:3, test/x_test.go:3: it edits a file that golyze does not write") {
		t.Errorf("exit %d\n%s%s", code, stdout, stderr)
	}
	wantFiles(t, map[string]string{"a.go": anyFixed, "lib/lib.go": anyFixed, "file/a.go": anyParam, "test/x_test.go": anyParam, "dir/a.go": anyParam})
}

func TestRunFixReadOnlyFile(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root writes any file")
	}
	textModule(t, map[string]string{
		"go.mod": "module example.com/m\n\ngo 1.27\n", ".golyze.yaml": "rules:\n  modernize/any: error\n", "a.go": anyParam, "b/b.go": anyParam,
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
	put(t, map[string]string{".golyze.yaml": "rules:\n  modernize/any: error\n  modernize/slicescontains: error\n", "lib/lib.go": old})
	commitAll(t)
	put(t, map[string]string{"lib/lib.go": old + "\n" + fmt.Sprintf(loop, "New") + "\nfunc NewAny(x interface{}) {}\n"})
	code, stdout, stderr := run("run", "--new=HEAD", "--fix")
	if code != 0 || strings.Count(stdout, ": fixed: ") != 2 || !strings.HasSuffix(stdout, "\n0 new since HEAD (2 existing not shown)\n") || stderr != "" {
		t.Errorf("exit %d\n%s%s", code, stdout, stderr)
	}
	want := strings.Replace(old, "lib\n", "lib\n\nimport \"slices\"\n", 1) + "\nfunc New(xs []string) bool {\n\tprintln()\n\tfound := slices.Contains(xs, \"a\")\n\n\treturn found\n}\n\nfunc NewAny(x any) {}\n"
	wantFiles(t, map[string]string{"lib/lib.go": want})
}

// With --new --fix, the line about --fix-suggestions counts the new findings
// only, with and without a safe fix that makes another golyze report.
func TestRunFixChangedCountsSuggestions(t *testing.T) {
	changedRepo(t)
	const old = "package lib\n\nimport \"fmt\"\n\nfunc Load() {}\n\nfunc Old(s string) string { return fmt.Sprintf(\"%s\", s) }\n"
	const shadow = "package shadow\n\nimport \"fmt\"\n\nfunc F(s string) string { return fmt.Sprintf(\"%s\", s) }\n"
	put(t, map[string]string{
		".golyze.yaml": "rules:\n  modernize/any: error\n  staticcheck/S1025: error\n" +
			"overrides:\n  - files: [shadow/**]\n    rules:\n      staticcheck/S1025: shadow\n",
		"lib/lib.go": old, "shadow/shadow.go": "package shadow\n",
	})
	commitAll(t)
	added := old + "\nfunc New(s string) string { return fmt.Sprintf(\"%s\", s) }\n"
	const line = "\n1 more finding can be fixed with --fix-suggestions\n1 new since HEAD (1 existing not shown)\n"
	for _, safe := range []string{"", "\nfunc NewAny(x interface{}) {}\n"} {
		put(t, map[string]string{"lib/lib.go": added + safe, "shadow/shadow.go": shadow})
		code, stdout, stderr := run("run", "--new=HEAD", "--fix")
		if code != 1 || strings.Count(stdout, ": fixed: ") != strings.Count(safe, "func") || !strings.Contains(stdout, line) || stderr != "" {
			t.Errorf("%q: exit %d\n%s%s", safe, code, stdout, stderr)
		}
	}
	for _, args := range [][]string{{"--fix", "--diff"}, {"--fix", "--format", "json"}, nil} {
		_, stdout, stderr := run(append([]string{"run", "--new=HEAD"}, args...)...)
		if strings.Contains(stdout+stderr, "can be fixed") {
			t.Errorf("%q:\n%s%s", args, stdout, stderr)
		}
	}
	code, stdout, stderr := run("run", "--new=HEAD", "--fix-suggestions")
	if code != 0 || strings.Count(stdout, ": fixed: ") != 1 || strings.Contains(stdout, "can be fixed") || stderr != "" {
		t.Errorf("exit %d\n%s%s", code, stdout, stderr)
	}
}

// What was there before the change is left as it is, also in a file that other fixes
// change. What the change wrote is fixed even if it is in the baseline.
func TestRunFixChangedWithABaseline(t *testing.T) {
	changedRepo(t)
	const kept, recorded = "\nfunc Kept(x interface{}) {}\n", "\nfunc Recorded(x interface{}) {}\n"
	const old = "package lib\n\nfunc Load() {}\n" + kept
	put(t, map[string]string{".golyze.yaml": "rules:\n  modernize/any: error\n  modernize/slicescontains: error\n", "lib/lib.go": old})
	record(t, 0, "recorded 1 finding in FILE\n")
	commitAll(t)
	put(t, map[string]string{"lib/lib.go": old + recorded})
	record(t, 0, "recorded 1 finding in FILE\n")
	const loop = "\nfunc New(xs []string) bool {\n\tfor _, x := range xs {\n\t\tif x == \"a\" {\n\t\t\treturn true\n\t\t}\n\t}\n\treturn false\n}\n"
	put(t, map[string]string{"lib/lib.go": old + loop + recorded})
	for _, fixed := range []int{2, 0} {
		code, stdout, stderr := run("run", "--new=HEAD", "--fix")
		if code != 0 || strings.Count(stdout, ": fixed: ") != fixed || !strings.HasSuffix(stdout, "\nrecorded: modernize/any: 1 more existing finding\n0 new since HEAD (1 existing not shown)\n") && fixed > 0 || stderr != "" {
			t.Errorf("exit %d, want %d fixed\n%s%s", code, fixed, stdout, stderr)
		}
		wantFiles(t, map[string]string{"lib/lib.go": "package lib\n\nimport \"slices\"\n\nfunc Load() {}\n" + kept + "\nfunc New(xs []string) bool {\n\treturn slices.Contains(xs, \"a\")\n}\n\nfunc Recorded(x any) {}\n"})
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
						{Message: "read the guide"},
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

func advise(pass *analysis.Pass) (any, error) {
	for _, f := range pass.Files {
		pass.Report(analysis.Diagnostic{Pos: f.Name.Pos(), Message: "ask", SuggestedFixes: []analysis.SuggestedFix{{Message: "read the guide"}}})
	}
	return nil, nil
}

var Analyzers = []*analysis.Analyzer{
	rename("r", "Println", "Print"),
	rename("broken", "Fatal", "Nope"),
	rename("api", "Old", "New"),
	{Name: "advised", Doc: "advised", Run: advise},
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
		put(t, map[string]string{"main.go": src, ".golyze.yaml": "rules:\n  local/r: " + tc.rule + "\n"})
		if code, out := golyze(tc.flag); code != tc.code || !strings.HasPrefix(out, strings.SplitAfter(tc.out, "\n")[0][:20]) || strings.Contains(tc.out, "fixed") != strings.Contains(out, "fixed") {
			t.Errorf("%s with %s: exit %d, want %d\n%swant\n%s", tc.rule, tc.flag, code, tc.code, out, tc.out)
		}
		wantFiles(t, map[string]string{"main.go": tc.want})
	}

	t.Run("two rules change the same code", func(t *testing.T) {
		const wrapped = "package main\n\nimport \"log\"\n\nfunc main() {\n\twrap(func() {\n\t\tlog.Println(\"x\")\n\t})()\n}\n\nfunc wrap(f func()) func() { return f }\n"
		put(t, map[string]string{"main.go": wrapped, ".golyze.yaml": "rules:\n  local/r: { level: error, fix: safe }\n  local/unwrap: { level: error, fix: safe }\n"})
		code, out := golyze("--fix")
		if code != 0 || strings.Count(out, ": fixed: ") != 2 || strings.Count(out, "\n") != 2 {
			t.Errorf("exit %d\n%s", code, out)
		}
		wantFiles(t, map[string]string{"main.go": strings.NewReplacer("Println", "Print", "wrap(func() {", "func() {", "})()", "}()").Replace(wrapped)})
	})

	t.Run("one rule breaks the package", func(t *testing.T) {
		const two = "package main\n\nimport \"log\"\n\nfunc main() {\n\tlog.Println(\"x\")\n\tlog.Fatal(\"x\")\n}\n"
		put(t, map[string]string{"main.go": two, ".golyze.yaml": "rules:\n  local/r: { level: error, fix: safe }\n  local/broken: { level: error, fix: safe }\n"})
		code, out := golyze("--fix")
		const said = "golyze: the fix of local/broken is left out at main.go:7: the code does not type-check with it (main.go:7 with the fixes: undefined: log.Nope)\n"
		if code != 1 || !strings.Contains(out, said) || !strings.Contains(out, "main.go:7:6: use Nope (local/broken)\n") || !strings.Contains(out, "main.go:6:6: fixed: use Print (local/r)\n") || strings.Contains(out, "can be fixed") {
			t.Errorf("exit %d\n%s", code, out)
		}
		wantFiles(t, map[string]string{"main.go": strings.Replace(two, "Println", "Print", 1)})
	})

	t.Run("a fix breaks an importer", func(t *testing.T) {
		const lib, api = "package lib\n\nimport \"log\"\n\nfunc Old() {\n\tlog.Println(\"x\")\n}\n", "package main\n\nimport \"example.com/m/lib\"\n\nfunc main() { lib.Old() }\n"
		const use = "// Code generated by hand. DO NOT EDIT.\n\n" + api
		put(t, map[string]string{"main.go": use, "lib/lib.go": lib, ".golyze.yaml": "rules:\n  local/r: { level: error, fix: safe }\n  local/api: { level: error, fix: safe }\n"})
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
		if code, out := golyze("--fix"); code != 1 || strings.Count(out, "left out") != 2 || !strings.Contains(out, "local/api in example.com/m are left out: ") || !strings.Contains(out, "the fix of local/api is left out at lib/lib.go:5: the code does not type-check with it (lib/lib.go:9 with the fixes: New redeclared in this block)\n") {
			t.Errorf("the importer holds only with the fix: exit %d\n%s", code, out)
		}
		wantFiles(t, map[string]string{"main.go": api, "lib/lib.go": strings.Replace(taken, "Println", "Print", 1)})
	})

	t.Run("advice is no fix", func(t *testing.T) {
		put(t, map[string]string{"main.go": src, ".golyze.yaml": "rules:\n  local/advised: error\n"})
		for _, flag := range []string{"--fix", "--fix-suggestions", "--format=text"} {
			if code, out := golyze(flag); code != 1 || strings.Contains(out, "fixed") || !strings.Contains(out, "ask (local/advised)\n") || strings.Contains(out, "guide") {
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
		".golyze.yaml": "rules:\n  local/api: { level: error, fix: safe }\n",
		"lib/lib.go":   lib,
		"b/.golyze.yaml": "rules:\n  local/r: { level: error, fix: safe }\n  local/unwrap: { level: error, fix: safe }\n" +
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
			"golyze: the fixes of local/api in example.com/m/lib are left out: the code does not type-check with them (b/a.go:5 with the fixes: undefined: lib.Old)\n" +
				"b/b.go:6:2: fixed: unwrap (local/unwrap)\nb/b.go:7:7: fixed: use Print (local/r)\nlib/lib.go:3:6: use New (local/api)\n",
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
		".golyze.yaml":   "rules:\n" + anyRule,
		"b/.golyze.yaml": "rules:\n  local/r: { level: error, fix: safe }\n  staticcheck/S1025: { level: error, fix: safe }\n" + anyRule,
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
		if err := cmd.Run(); err != nil || strings.Count(stdout.String(), ": fixed: ") != 3 || strings.Contains(cachetest.Untimed(stderr.String()), "golyze") {
			t.Errorf("%s: %v\n%s%s", flag, err, &stdout, &stderr)
		}
		wantFiles(t, map[string]string{
			"top/top.go":   strings.Replace(top, "interface{}", "any", 1),
			"b/one/one.go": strings.Replace(one, "interface{}", "any", 1),
			"b/two/two.go": strings.Replace(sprintfFixed, "package b", "package two", 1),
		})
	}
}

// One of the fixes of a rule does not type-check, and the code of another one is
// the same but for its types.
func TestRunFixLeavesOutOneFix(t *testing.T) {
	textFormat(t)
	bin := goRuleModule(t, `package rules

import (
	"go/ast"
	"go/token"

	"golang.org/x/tools/go/analysis"
)

// is replaces x == y by is(x, y).
func is(pass *analysis.Pass) (any, error) {
	for _, f := range pass.Files {
		ast.Inspect(f, func(n ast.Node) bool {
			if b, ok := n.(*ast.BinaryExpr); ok && b.Op == token.EQL {
				pass.Report(analysis.Diagnostic{Pos: b.Pos(), Message: "call is", SuggestedFixes: []analysis.SuggestedFix{{TextEdits: []analysis.TextEdit{
					{Pos: b.Pos(), End: b.Pos(), NewText: []byte("is(")},
					{Pos: b.X.End(), End: b.Y.Pos(), NewText: []byte(", ")},
					{Pos: b.End(), End: b.End(), NewText: []byte(")")},
				}}}})
			}
			return true
		})
	}
	return nil, nil
}

var Analyzers = []*analysis.Analyzer{{Name: "is", Doc: "is", Run: is}}
`)
	const src = "package main\n\nimport \"io\"\n\nfunc main() {}\n\nfunc is(a, b error) bool { return a != nil && a.Error() != b.Error() }\n\n" +
		"func good(v error) bool { return v == io.EOF }\n\nfunc bad(v any) bool { return v == io.EOF }\n\nfunc also(v error) bool { return io.EOF == v }\n"
	put(t, map[string]string{"main.go": src, ".golyze.yaml": "rules:\n  local/is: { level: error, fix: safe }\n"})
	cmd := exec.Command(bin, "run", "--fix")
	out, _ := cmd.CombinedOutput()
	const want = "golyze: the fix of local/is is left out at main.go:11: the code does not type-check with it (main.go:11 with the fixes: cannot use v (variable of interface type any) as error value in argument to is: "
	if !strings.HasPrefix(cachetest.Untimed(string(out)), want) || strings.Count(string(out), "left out") != 1 || strings.Count(string(out), ": fixed: ") != 2 {
		t.Errorf("%s", out)
	}
	wantFiles(t, map[string]string{"main.go": strings.NewReplacer("(v error) bool { return v == io.EOF", "(v error) bool { return is(v, io.EOF)", "io.EOF == v", "is(io.EOF, v)").Replace(src)})
}

// A fix breaks only a package that no fix edits, which has the error to name,
// also when an earlier run left that package in the cache.
func TestRunFixNamesTheErrorOfAnotherPackage(t *testing.T) {
	textFormat(t)
	bin := goRuleModule(t, `package rules

import (
	"go/ast"

	"golang.org/x/tools/go/analysis"
)

func rename(pass *analysis.Pass) (any, error) {
	for _, f := range pass.Files {
		for _, d := range f.Decls {
			if fn, ok := d.(*ast.FuncDecl); ok && fn.Name.Name == "Old" {
				pass.Report(analysis.Diagnostic{Pos: fn.Name.Pos(), Message: "rename", SuggestedFixes: []analysis.SuggestedFix{{TextEdits: []analysis.TextEdit{
					{Pos: fn.Name.Pos(), End: fn.Name.End(), NewText: []byte("New")},
				}}}})
			}
		}
	}
	return nil, nil
}

var Analyzers = []*analysis.Analyzer{{Name: "rename", Doc: "rename", Run: rename}}
`)
	put(t, map[string]string{
		"main.go":      "package main\n\nimport \"example.com/m/p\"\n\nfunc main() { p.Old() }\n",
		"p/p.go":       "package p\n\nfunc Old() {}\n",
		".golyze.yaml": "rules:\n  local/rename: { level: error, fix: safe }\n",
	})
	const want = "golyze: the fixes of local/rename in example.com/m/p are left out: the code does not type-check with them (main.go:5 with the fixes: undefined: p.Old)\n"
	for range 2 {
		out, _ := exec.Command(bin, "run", "--fix").CombinedOutput()
		if !strings.HasPrefix(cachetest.Untimed(string(out)), want) {
			t.Errorf("%swant\n%s", out, want)
		}
	}
}

// The finding is about the comment that its fix deletes.
func TestRunFixDeletesTheCommentItIsAbout(t *testing.T) {
	const code = "\npackage m\n"
	for name, head := range map[string]string{"one": "// +build !never\n", "two": "// +build !never\n// +build !no\n"} {
		textModule(t, map[string]string{
			"go.mod": "module example.com/m\n\ngo 1.27\n", ".golyze.yaml": "rules:\n  modernize/plusbuild: error\n",
			"a.go": "//go:build !never && !no\n" + head + code,
		})
		code, stdout, stderr := run("run", "--fix")
		if code != 0 || !strings.Contains(stdout, ": fixed: ") || stderr != "" {
			t.Errorf("%s: exit %d\n%sstderr: %s", name, code, stdout, stderr)
		}
	}
}

func TestRunFixKeepsWhatDoesNotTypeCheck(t *testing.T) {
	const broken = "package m\n\nfunc F(x interface{}) { nope() }\n"
	textModule(t, map[string]string{
		"go.mod": "module example.com/m\n\ngo 1.27\n", ".golyze.yaml": "rules:\n  modernize/any: error\n", "a.go": broken, "b/b.go": anyParam,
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
	textModule(t, map[string]string{"go.mod": "module example.com/m\n\ngo 1.27\n", ".golyze.yaml": "rules:\n  staticcheck/SA4013: error\n", "a.go": src})
	if code, stdout, stderr := run("run", "--fix-suggestions"); code != 0 || stderr != "" {
		t.Errorf("exit %d\n%s%s", code, stdout, stderr)
	}
	wantFiles(t, map[string]string{"a.go": strings.NewReplacer("!!(t{} == t{})", "(t{} == t{})", "!(!t{}.ok)", "(t{}.ok)", "!!b, !(!b), !!!!b, a && !!(a || b)", "b, b, b, a && (a || b)").Replace(src)})
}

// What the baseline hides stays as it is, also in the passes over edited code.
func TestRunFixWithABaseline(t *testing.T) {
	textModule(t, map[string]string{
		"go.mod":       "module example.com/m\n\ngo 1.27\n",
		".golyze.yaml": "rules:\n  modernize/any: error\n",
		"a.go":         anyParam,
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

// --recorded fixes what the baseline hides, and leaves the record as it is.
func TestRunFixRecorded(t *testing.T) {
	const config = "rules:\n  modernize/any: error\n  govet/unusedresult: error\n"
	textModule(t, map[string]string{
		"go.mod":       "module example.com/m\n\ngo 1.27\n",
		".golyze.yaml": config, "a.go": anyParam, "c.go": removeA, "p/p.go": strings.Replace(anyParam, "package m", "package p", 1),
	})
	record(t, 0, "recorded 4 findings in FILE\n")
	refused := func(want string, args ...string) {
		t.Helper()
		if code, _, stderr := run(append([]string{"run", "--recorded"}, args...)...); code != 2 || !strings.Contains(stderr, want) {
			t.Errorf("%q: exit %d, stderr %q, want %q", args, code, stderr, want)
		}
	}
	refused("--recorded needs --fix")
	refused("use one of them", "--fix", "--new")
	if code, stdout, stderr := run("run", "--fix", "--recorded", "--diff"); code != 0 || strings.Count(stdout, "\n+++ ") != 2 {
		t.Errorf("--diff: exit %d\n%s%s", code, stdout, stderr)
	}
	if code, stdout, stderr := run("run", "--fix", "--recorded", "."); code != 0 || !strings.HasPrefix(stdout, "a.go:3:10: fixed: "+anyText+" (modernize/any)\nto take what was fixed out of the record, run: golyze baseline update '.'\n") || strings.Contains(stdout, "p/p.go") {
		t.Errorf("exit %d\n%s%s", code, stdout, stderr)
	}
	wantFiles(t, map[string]string{"a.go": anyFixed, "c.go": removeA, "p/p.go": strings.Replace(anyParam, "package m", "package p", 1)})
	if code, stdout, _ := update(t, "."); code != 0 || stdout != "modernize/any: 1 fewer\n"+matches {
		t.Errorf("update: exit %d, %q", code, stdout)
	}
	// Nothing is left to fix, and the rest stays hidden.
	if code, stdout, stderr := run("run", "--fix", "--recorded", "--rules", "govet/unusedresult"); code != 0 || strings.Contains(stdout, "fixed") {
		t.Errorf("without a fix: exit %d\n%s%s", code, stdout, stderr)
	}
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
	put(t, map[string]string{".golyze.yaml": "rules:\n  local/r: { level: error, fix: safe }\n", "main.go": old + "\nfunc main() {}\n"})
	updateWith(t, bin, "local/r: 1 more\n"+matches)
	// The fix of main's log.Println waits for the one around it.
	put(t, map[string]string{
		".golyze.yaml": "rules:\n  local/r: { level: error, fix: safe }\n  local/unwrap: { level: error, fix: safe }\n  local/api: { level: error, fix: safe }\n",
		"main.go":      old + "\nfunc main() { wrap(func() { log.Println(\"x\") })() }\n",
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
	textFormat(t)
	bin := goRuleModule(t, errorfRules)
	put(t, map[string]string{
		".golyze.yaml": "rules:\n  modernize/any: error\n  local/errorf: { level: error, fix: safe }\n",
		"main.go":      "package main\n\nimport \"fmt\"\n\nfunc F(x interface{}) error { return fmt.Errorf(\"x\") }\n\nfunc main() {}\n",
		"tmp/x.txt":    "",
	})
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", filepath.Join(dir, "tmp"))
	if out, err := exec.Command(bin, "run", "--fix-suggestions").Output(); err != nil {
		t.Errorf("%v\n%s", err, out)
	}
	wantFiles(t, map[string]string{"main.go": "package main\n\nimport \"errors\"\n\nfunc F(x any) error { return errors.New(\"x\") }\n\nfunc main() {}\n"})
}

func TestRunFixTimesTheFirstRun(t *testing.T) {
	textModule(t, map[string]string{
		"go.mod":       "module example.com/m\n\ngo 1.27\n",
		".golyze.yaml": "rules:\n  modernize/any: error\n",
		"a.go":         "package m\n\nfunc F(x interface{}) {}\n",
		"b/b.go":       "package b\n",
	})
	code, _, stderr := run("run", "--fix", "--timing", "--no-cache")
	if code != 0 {
		t.Errorf("exit %d", code)
	}
	wantOneTable(t, stderr, "2 of 2", "modernize/any")
	wantFiles(t, map[string]string{"a.go": "package m\n\nfunc F(x any) {}\n"})
}
