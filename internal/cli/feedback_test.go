package cli

import (
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/golyze/golyze/internal/baseline"
	"github.com/golyze/golyze/internal/pathname"
)

var printlnRule = rulesOf(callsRule{Name: "noprintln", Func: "println", Message: "println is for debugging"})

func judgedModule(t *testing.T, extra map[string]string) {
	t.Helper()
	files := map[string]string{
		"go.mod":       goMod,
		".golyze.yaml": "rules:\n  local/noprintln: shadow\n  govet/unusedresult: error\n",
		rulesFile:      printlnRule,
		"a.go":         "package m\n\nimport \"errors\"\n\nfunc F() {\n\tprintln(\"a\")\n\terrors.New(\"x\")\n\tif true {\n\t\tprintln(\"a\")\n\t}\n}\n",
		"a_test.go":    "package m\n\nimport (\n\t\"errors\"\n\t\"testing\"\n)\n\nfunc TestF(t *testing.T) {\n\terrors.New(\"t\")\n}\n",
		"b/b.go":       "package b\n",
	}
	maps.Copy(files, extra)
	module(t, files)
}

// succeed runs golyze and returns what it prints, which has to end with exit code 0.
func succeed(t *testing.T, args ...string) string {
	t.Helper()
	code, stdout, stderr := printed(args...)
	if code != 0 {
		t.Fatalf("golyze %s: exit %d\n%s%s", strings.Join(args, " "), code, stdout, stderr)
	}
	return stdout
}

func judgments(t *testing.T) []baseline.Judgment {
	t.Helper()
	out, err := baseline.Judgments(".")
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// wantJudged checks the last line of a sample that golyze rule sample prints.
func wantJudged(t *testing.T, rule, want string) {
	t.Helper()
	out := succeed(t, "rule", "sample", rule)
	if !strings.Contains(out, "\n"+want+"\n") {
		t.Errorf("golyze rule sample %s has no line %q:\n%s", rule, want, out)
	}
}

func change(t *testing.T, name, old, new string) {
	t.Helper()
	data, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), old) {
		t.Fatalf("%s has no %q", name, old)
	}
	put(t, map[string]string{name: strings.Replace(string(data), old, new, 1)})
}

func TestRuleSampleAndFeedback(t *testing.T) {
	judgedModule(t, nil)
	first := succeed(t, "rule", "sample", "local/noprintln")
	want := "a.go:6:2: local/noprintln: println is for debugging\n    println(\"a\")\n    errors.New(\"x\")\n    if true {\n" +
		"a.go:9:3: local/noprintln: println is for debugging\n            println(\"a\")\n        }\n    }\n" +
		"2 of 2 findings, 0 judged\nnext: for each finding, run\n" +
		"      golyze feedback local/noprintln <file>:<line> --useful\n" +
		"      golyze feedback local/noprintln <file>:<line> --not-useful --reason \"...\"\n"
	if first != want {
		t.Errorf("golyze rule sample:\n%s\nwant:\n%s", first, want)
	}
	// What finds them needs the same configuration.
	put(t, map[string]string{"my strict.yaml": "rules:\n  local/noprintln: error\n"})
	named := succeed(t, "rule", "sample", "--config", "my strict.yaml", "local/noprintln")
	if want := "      golyze feedback local/noprintln <file>:<line> --config 'my strict.yaml' --useful\n"; !strings.Contains(named, want) {
		t.Errorf("with --config:\n%s", named)
	}
	put(t, map[string]string{"b/b.go": "package b\n\nfunc G() {}\n"})
	if again := succeed(t, "rule", "sample", "local/noprintln"); again != first {
		t.Errorf("after an edit to another file:\n%s", again)
	}
	code, before, _ := printed("run")

	out := succeed(t, "feedback", "local/noprintln", "a.go:9", "--not-useful", "--reason", "it's meant: here")
	all := judgments(t)
	if len(all) != 1 || out != "wrote "+all[0].Path+"\n" {
		t.Fatalf("golyze feedback printed %q and wrote %v", out, all)
	}
	got := all[0]
	if got.Detects == "" || got.Golyze != "" || got.Useful || !got.Sampled || got.Entry != ".:F:local/noprintln" ||
		got.At != "a.go:9" || got.Code != `println("a")` || got.Reason != "it's meant: here" {
		t.Errorf("the judgment is %+v", got)
	}
	marked := succeed(t, "rule", "sample", "local/noprintln")
	if !strings.Contains(marked, "a.go:9:3: local/noprintln: println is for debugging [judged: not useful]\n") || !strings.Contains(marked, "\n2 of 2 findings, 1 judged\n") {
		t.Errorf("the finding is not marked:\n%s", marked)
	}
	// Lines that move take the judgment along.
	change(t, "a.go", "func F() {\n", "func F() {\n\tprint()\n\n")
	if out := succeed(t, "rule", "sample", "local/noprintln"); !strings.Contains(out, "a.go:11:3: local/noprintln: println is for debugging [judged: not useful]\n") {
		t.Errorf("after the lines moved:\n%s", out)
	}
	change(t, "a.go", "\tprint()\n\n", "")

	succeed(t, "feedback", "local/noprintln", "a.go:6:2", "--useful")
	wantJudged(t, "local/noprintln", "2 of 2 findings, 2 judged")
	if after, stdout, _ := printed("run"); after != code || stdout != before {
		t.Errorf("golyze run with judgments: exit %d\n%s\nwithout: exit %d\n%s", after, stdout, code, before)
	}

	change(t, rulesFile, "for debugging", "for tests")
	wantJudged(t, "local/noprintln", "2 of 2 findings, 0 judged")
}

// A judgment replaces no other one, so golyze names those that say something else.
func TestFeedbackNamesAnotherJudgment(t *testing.T) {
	judgedModule(t, nil)
	judge := func(verdict ...string) (wrote, stderr string) {
		t.Helper()
		code, stdout, stderr := printed(append([]string{"feedback", "local/noprintln", "a.go:6"}, verdict...)...)
		if code != 0 {
			t.Fatalf("exit %d: %s", code, stderr)
		}
		return strings.TrimSuffix(strings.TrimPrefix(stdout, "wrote "), "\n"), stderr
	}
	notUseful := []string{"--not-useful", "--reason", "meant for the other line"}
	succeed(t, "feedback", "local/noprintln", "a.go:9", "--useful")
	first, stderr := judge(notUseful...)
	wantText(t, "the first judgment", stderr, "")
	_, stderr = judge(notUseful...)
	wantText(t, "the same again", stderr, "")
	if err := os.Remove(first); err != nil {
		t.Fatal(err)
	}
	second := ""
	for _, g := range judgments(t) {
		if !g.Useful {
			second = g.Path
		}
	}
	useful, stderr := judge("--useful")
	wantText(t, "another", stderr, "golyze: the finding is also judged not useful, in "+second+"; to take a judgment back, delete its file\n")
	if err := os.Remove(second); err != nil {
		t.Fatal(err)
	}
	if got := succeed(t, "rule", "sample", "local/noprintln"); strings.Contains(got, "not useful]") {
		t.Errorf("after deleting the file:\n%s", got)
	}
	_, stderr = judge(notUseful...)
	wantText(t, "the other way round", stderr, "golyze: the finding is also judged useful, in "+useful+"; to take a judgment back, delete its file\n")
	// What no longer counts contradicts nothing.
	change(t, rulesFile, "for debugging", "for tests")
	_, stderr = judge("--useful")
	wantText(t, "after a change of the rule", stderr, "")

	put(t, map[string]string{".golyze/feedback/0123456789ab.yaml": "rule: [\n"})
	if _, stderr := judge("--useful"); !strings.HasPrefix(stderr, "golyze: cannot tell whether the finding has another judgment: ") {
		t.Errorf("beside a file that golyze cannot read: %q", stderr)
	}
}

func TestFeedbackOfABuiltInRule(t *testing.T) {
	const rule = "govet/unusedresult"
	judgedModule(t, nil)
	succeed(t, "feedback", rule, "a.go:7", "--useful")
	succeed(t, "feedback", rule, "a_test.go:9", "--useful")
	for _, j := range judgments(t) {
		if j.Golyze != version() || j.Detects != "" {
			t.Errorf("the judgment is %+v", j)
		}
	}
	wantJudged(t, rule, "2 of 2 findings, 2 judged")
	change(t, ".golyze.yaml", "unusedresult: error\n", "unusedresult: error\noverrides:\n  - files: [\"**/*_test.go\"]\n    rules:\n      govet/unusedresult: off\n")
	wantJudged(t, rule, "1 of 1 finding, 1 judged")
	change(t, ".golyze.yaml", "unusedresult: error\n", "unusedresult: {level: error, options: {funcs: [errors.New]}}\n")
	wantJudged(t, rule, "1 of 1 finding, 0 judged")
}

func TestRuleSamplePicks(t *testing.T) {
	var src strings.Builder
	src.WriteString("package m\n\nfunc G() {\n")
	for i := range 40 {
		fmt.Fprintf(&src, "\tprintln(%d)\n", i/2) // each twice
	}
	src.WriteString("}\n")
	judgedModule(t, map[string]string{"c.go": src.String()})
	picked := func() []string {
		var out []string
		lines := strings.Split(succeed(t, "rule", "sample", "local/noprintln"), "\n")
		for i, l := range lines {
			if strings.Contains(l, ": local/noprintln: ") {
				out = append(out, lines[i+1])
			}
		}
		slices.Sort(out)
		return out
	}
	// The 42 findings, those the baseline would allow too.
	wantJudged(t, "local/noprintln", "30 of 42 findings, 0 judged")
	before := picked()
	change(t, "c.go", "func G() {\n", "func G() {\n\t// moved\n\n")
	if after := picked(); !slices.Equal(before, after) {
		t.Errorf("other lines, other choice: %v, then %v", before, after)
	}
}

// Findings with the same line in one function are told apart, when lines move and
// when one of them goes.
func TestFeedbackOnEqualLines(t *testing.T) {
	judgedModule(t, map[string]string{"c.go": "package m\n\nfunc G() {\n\tprintln(\"c\")\n\tprintln(\"c\")\n\tprintln(\"c\")\n}\n"})
	succeed(t, "feedback", "local/noprintln", "c.go:5", "--useful")
	marked := func(want int) {
		t.Helper()
		out := succeed(t, "rule", "sample", "local/noprintln")
		for _, line := range []int{4, 5, 6, 7, 8} {
			at := fmt.Sprintf("c.go:%d:2: local/noprintln: println is for debugging", line)
			if strings.Contains(out, at+" [judged:") != (line == want) {
				t.Errorf("want only line %d marked:\n%s", want, out)
				return
			}
		}
	}
	marked(5)
	change(t, "c.go", "func G() {\n", "func G() {\n\n")
	marked(6)
	change(t, "c.go", "func G() {\n\n", "func G() {\n")
	change(t, "c.go", "println(\"c\")", "print(\"c\")")
	marked(5)
	// The judged one is fixed: none of the others was read.
	change(t, "c.go", "print(\"c\")\n\tprintln(\"c\")", "print(\"c\")\n\tprint(\"c\")")
	marked(0)
}

// A //line directive can name a file that is not there.
func TestFeedbackAtALineDirective(t *testing.T) {
	judgedModule(t, map[string]string{"c.go": "package m\n\n//line gen.go:10\nfunc G() { println(\"g\") }\n"})
	succeed(t, "feedback", "local/noprintln", "gen.go:10", "--useful")
	wantJudged(t, "local/noprintln", "3 of 3 findings, 1 judged")
}

func TestFeedbackRefuses(t *testing.T) {
	judgedModule(t, nil)
	for args, want := range map[string]string{
		"feedback local/noprintln a.go:1 --useful":              "there is no finding of local/noprintln at a.go:1",
		"feedback govet/unusedresult a.go:6 --useful":           "there is no finding of govet/unusedresult at a.go:6",
		"feedback local/noprintln a.go:6":                       "--useful or --not-useful",
		"feedback local/noprintln a.go:6 --useful --not-useful": "--useful or --not-useful",
		"feedback local/noprintln a.go:6 --not-useful":          "--reason",
		"feedback local/noprintln a.go --useful":                "want <file>:<line>",
		"feedback local/nope a.go:6 --useful":                   `unknown rule "local/nope"`,
		"rule sample modernize/any":                             "modernize/any is off for every file",
		"rule sample golyze/unused-suppression":                 "is not judged",
		"rule sample nope":                                      "is no rule ID",
	} {
		code, stdout, stderr := printed(strings.Fields(args)...)
		if code != 2 || !strings.Contains(stderr, want) {
			t.Errorf("golyze %s: exit %d, want 2 with %q\n%s%s", args, code, want, stdout, stderr)
		}
	}
	if _, err := os.Stat(filepath.Join(".golyze", "feedback")); !os.IsNotExist(err) {
		t.Errorf("something was written: %v", err)
	}
}

func TestJudgmentsOfTwoBranchesMerge(t *testing.T) {
	ownGit(t)
	judgedModule(t, nil)
	git(t, "init", "-q", "-b", "main")
	commitAll(t)
	for _, branch := range []string{"one", "two"} {
		git(t, "switch", "-q", "-c", branch, "main")
		succeed(t, "feedback", "local/noprintln", "a.go:6", "--useful")
		commitAll(t)
	}
	git(t, "merge", "-q", "--no-edit", "one")
	if n := len(judgments(t)); n != 2 {
		t.Errorf("%d judgments after the merge", n)
	}
	wantJudged(t, "local/noprintln", "2 of 2 findings, 1 judged")
}

func TestRuleRenameKeepsJudgments(t *testing.T) {
	ownGit(t)
	judgedModule(t, nil)
	git(t, "init", "-q")
	succeed(t, "feedback", "local/noprintln", "a.go:6", "--useful")
	renamesTo(t, "noprintln", "nodebug")
	wantJudged(t, "local/nodebug", "2 of 2 findings, 1 judged")
}

func TestFeedbackOfAGoRule(t *testing.T) {
	// Two rules in one module, which share the hash of its source.
	bin := goRuleModule(t, strings.Replace(callRule("panic", "no panic"), "var Analyzers = []*analysis.Analyzer{", "var Analyzers = []*analysis.Analyzer{{Name: \"exit\", Doc: \"exit\", Run: func(pass *analysis.Pass) (any, error) {\n\tfor _, f := range pass.Files {\n\t\tpass.Reportf(f.Decls[0].Pos(), \"no exit\")\n\t}\n\treturn nil, nil\n}}, ", 1))
	put(t, map[string]string{
		".golyze.yaml": "rules:\n  local/call: shadow\n  local/exit: shadow\n",
		"main.go":      "package main\n\nfunc main() { panic(1) }\n",
	})
	run := func(args ...string) string {
		out, err := exec.Command(bin, args...).CombinedOutput()
		if err != nil {
			t.Fatalf("golyze %s: %v\n%s", strings.Join(args, " "), err, out)
		}
		return string(out)
	}
	run("feedback", "local/call", "main.go:3", "--useful")
	if out := run("rule", "sample", "local/call"); !strings.Contains(out, "1 of 1 finding, 1 judged\n") {
		t.Errorf("golyze rule sample:\n%s", out)
	}
	change(t, ".golyze/rules/rules.go", `"no panic"`, `"do not panic"`)
	if out := run("rule", "sample", "local/call"); !strings.Contains(out, "1 of 1 finding, 0 judged\n") {
		t.Errorf("after a change to the rule:\n%s", out)
	}
	// A rename changes the source, but not what the rules there detect.
	ownGit(t)
	git(t, "init", "-q")
	run("feedback", "local/call", "main.go:3", "--useful")
	run("feedback", "local/exit", "main.go:3", "--useful")
	change(t, ".golyze/rules/rules.go", `Name: "call"`, `Name: "calls"`)
	// A judgment of another rule does not make the rename read the configuration there.
	for name, data := range map[string]string{
		"sub/.golyze.yaml":            "rules: [",
		".golyze/feedback/other.yaml": "rule: govet/unusedresult\ngolyze: v0\nuseful: true\nentry: \"sub:F:govet/unusedresult\"\nat: sub/a.go:1\ncode: x()\n",
	} {
		if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	run("rule", "rename", "local/call", "local/calls")
	if out := run("rule", "sample", "local/exit"); !strings.Contains(out, "1 of 1 finding, 1 judged\n") {
		t.Errorf("the other rule after a rename:\n%s", out)
	}
	if out := run("rule", "sample", "local/calls"); !strings.Contains(out, "1 of 1 finding, 1 judged\n") {
		t.Errorf("after a rename:\n%s", out)
	}
}

func TestRealPlaceOfAMissingFile(t *testing.T) {
	dir := pathname.Real(t.TempDir())
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(dir, link); err != nil {
		t.Skip(err)
	}
	if got, want := realPlace(filepath.Join(link, "gen", "x.go")), filepath.Join(dir, "gen", "x.go"); got != want {
		t.Errorf("got %s, want %s", got, want)
	}
	if err := os.Symlink(filepath.Join(dir, "target.go"), filepath.Join(dir, "a.go")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "target.go"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if got, want := realPlace(filepath.Join(link, "a.go")), filepath.Join(dir, "a.go"); got != want {
		t.Errorf("a linked file: got %s, want %s", got, want)
	}
}

// A judgment is of the module that has its code, also when it was recorded before the
// directory became one.
func TestJudgmentsOfADirectoryThatBecameAModule(t *testing.T) {
	const code = "package p\n\nfunc F() {\n\tprintln()\n}\n"
	ownGit(t)
	judgedModule(t, map[string]string{"b/b.go": code, "b/c/c.go": code, "b/c/d/d.go": code})
	git(t, "init", "-q")
	for _, file := range []string{"a.go:6", "b/b.go:4", "b/c/c.go:4", "b/c/d/d.go:4"} {
		succeed(t, "feedback", "local/noprintln", file, "--not-useful", "--reason", "meant")
	}
	put(t, map[string]string{"b/go.mod": "module example.com/m/b\n\ngo 1.25\n", "b/c/go.mod": "module example.com/m/b/c\n\ngo 1.25\n"})
	wantCounted := func(rule string, modules map[string][]string) {
		t.Helper()
		for dir, want := range modules {
			t.Run(rule+" in "+dir, func(t *testing.T) {
				t.Chdir(dir)
				var at []string
				for _, r := range stats(t, rule).Rules[0].Reasons {
					at = append(at, r.At)
				}
				if !slices.Equal(at, want) {
					t.Errorf("judged: %q, want %q", at, want)
				}
				if out := succeed(t, "rule", "sample", rule); strings.Count(out, "[judged: not useful]") != len(want) {
					t.Errorf("golyze rule sample:\n%s", out)
				}
			})
		}
	}
	wantCounted("local/noprintln", map[string][]string{".": {"a.go:6"}, "b": {"b.go:4"}, "b/c": {"c.go:4", "d/d.go:4"}})

	// A rename from the new module reaches the files in the one above.
	nameAnalyzer(t, "noprintln", "nodebug")
	t.Run("rename", func(t *testing.T) {
		t.Chdir("b/c")
		if code, stdout, stderr := run("rule", "rename", "local/noprintln", "local/nodebug"); code != 0 || strings.Contains(stderr, "count") {
			t.Fatalf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
		}
	})
	wantCounted("local/nodebug", map[string][]string{".": {"a.go:6"}, "b/c": {"c.go:4", "d/d.go:4"}})

	// They are not of another rule with the ID, which a module has for itself.
	put(t, map[string]string{
		"b/.golyze.yaml":         "rules:\n  local/nodebug: shadow\n",
		"b/" + rulesFile:         noCalls("nodebug", "println"),
		"b/.golyze/rules/go.mod": "module example.com/b\n\ngo 1.27\n",
	})
	wantCounted("local/nodebug", map[string][]string{".": {"a.go:6"}, "b": nil, "b/c": nil})
	t.Chdir("b/c")
	succeed(t, "feedback", "local/nodebug", "c.go:4", "--useful")
	if out := succeed(t, "rule", "stats"); !strings.Contains(out, "local/nodebug: 1 judgment in ../../.golyze/feedback no longer counts, since the source of the rules in ../.golyze/rules has changed.") {
		t.Errorf("golyze rule stats:\n%s", out)
	}
}
