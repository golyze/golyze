package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// textFormat makes the text format the default, as outside a coding agent.
func textFormat(t *testing.T) {
	t.Helper()
	for _, k := range []string{"CLAUDECODE", "AI_AGENT", "CODEX_SANDBOX", "CURSOR_AGENT", "GEMINI_CLI"} {
		t.Setenv(k, "")
	}
}

// wantRun compares what golyze run prints, with findings shortened to
// file:line rule, with the cache as it is and again without a change.
func wantRun(t *testing.T, what string, code int, want string, args ...string) {
	t.Helper()
	for range 2 {
		got, stdout, stderr := run(append([]string{"run"}, args...)...)
		if out := message.ReplaceAllString(stdout, "$1 $2"); got != code || out != want {
			t.Errorf("%s: golyze run %s: exit %d, want %d\n%swant\n%sstderr: %s", what, strings.Join(args, " "), got, code, out, want, stderr)
		}
	}
}

var approval = regexp.MustCompile(`\.golyze/approvals/[0-9a-f]{6}\.yaml`)

// record runs golyze baseline record and returns the entries it wrote.
func record(t *testing.T, code int, want string, args ...string) string {
	t.Helper()
	got, stdout, stderr := run(append([]string{"baseline", "record"}, args...)...)
	if out := approval.ReplaceAllString(stdout, "FILE"); got != code || out != want {
		t.Fatalf("golyze baseline record %s: exit %d, want %d\n%swant\n%sstderr: %s", strings.Join(args, " "), got, code, stdout, want, stderr)
	}
	var entries strings.Builder
	for _, path := range approval.FindAllString(stdout, -1) {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		_, text, _ := strings.Cut(string(data), "violations:\n")
		entries.WriteString(text)
	}
	return entries.String()
}

const (
	removeA  = "package m\n\nimport \"os\"\n\nfunc A() {\n\tos.Remove(\"a\")\n\tos.Remove(\"b\")\n}\n"
	removeAB = removeA + "\nfunc B() {\n\tos.Remove(\"c\")\n}\n"
	next     = "nothing to record: no finding at the error or warn level is outside the baseline\n"
)

func TestBaseline(t *testing.T) {
	textFormat(t)
	module(t, map[string]string{"go.mod": goMod, "a.go": removeAB})
	wantRun(t, "without a record", 1, "a.go:6 errcheck/unchecked-error\na.go:7 errcheck/unchecked-error\na.go:11 errcheck/unchecked-error\n")
	if got, want := record(t, 0, "recorded 3 findings in FILE\n"), "  \".:A:errcheck/unchecked-error\": 2\n  \".:B:errcheck/unchecked-error\": 1\n"; got != want {
		t.Errorf("recorded\n%swant\n%s", got, want)
	}
	wantRun(t, "recorded", 0, "0 findings (3 in the baseline not shown)\n")
	record(t, 0, next)

	put(t, map[string]string{"a.go": strings.Replace(removeAB, "\"c\")\n", "\"c\")\n\tos.Remove(\"d\")\n", 1)})
	wantRun(t, "one more", 1, "a.go:11 errcheck/unchecked-error\na.go:12 errcheck/unchecked-error\n2 findings (2 in the baseline not shown)\n")

	// Fixing one of A leaves room for another, and moving B to another file
	// changes nothing.
	put(t, map[string]string{"a.go": strings.Replace(removeA, "\tos.Remove(\"b\")\n", "", 1), "b.go": "package m\n\nimport \"os\"\n\nfunc B() {\n\tos.Remove(\"c\")\n}\n"})
	wantRun(t, "fixed and moved", 0, "0 findings (2 in the baseline not shown)\n")
	wantRun(t, "one file", 0, "0 findings (1 in the baseline not shown)\n", "b.go")
	if files, err := filepath.Glob(".golyze/*/*"); err != nil || len(files) != 1 {
		t.Errorf("files of the record: %q, %v, want one", files, err)
	}

	put(t, map[string]string{"b.go": "package m\n\nimport \"os\"\n\nfunc C() {\n\tos.Remove(\"c\")\n}\n"})
	wantRun(t, "renamed", 1, "b.go:6 errcheck/unchecked-error\n1 finding (1 in the baseline not shown)\n")
	wantRun(t, "another file of the package", 0, "0 findings (1 in the baseline not shown)\n", "a.go")
}

// A run with no change notices each way in which a record can change.
func TestBaselineChangesUnderACachedRun(t *testing.T) {
	textFormat(t)
	module(t, map[string]string{"go.mod": goMod, "a.go": removeA, "p/p.go": strings.Replace(removeA, "package m", "package p", 1)})
	const a, p = "a.go:6 errcheck/unchecked-error\na.go:7 errcheck/unchecked-error\n", "p/p.go:6 errcheck/unchecked-error\np/p.go:7 errcheck/unchecked-error\n"
	wantRun(t, "no .golyze", 1, a+p)
	put(t, map[string]string{".golyze/approvals/1.yaml": "violations:\n  \".:A:errcheck/unchecked-error\": 2\n"})
	wantRun(t, "an approval", 1, p+"2 findings (2 in the baseline not shown)\n")
	put(t, map[string]string{".golyze/baseline/p/snapshot.yaml": "violations:\n  \"p:A:errcheck/unchecked-error\": 1\n"})
	wantRun(t, "a snapshot", 1, p+"2 findings (2 in the baseline not shown)\n")
	put(t, map[string]string{".golyze/baseline/p/snapshot.yaml": "violations:\n  \"p:A:errcheck/unchecked-error\": 2\n"})
	wantRun(t, "a snapshot of the same size", 0, "0 findings (4 in the baseline not shown)\n")
	if err := os.Remove(".golyze/approvals/1.yaml"); err != nil {
		t.Fatal(err)
	}
	wantRun(t, "an approval that is gone", 1, a+"2 findings (2 in the baseline not shown)\n")
	if err := os.RemoveAll(".golyze"); err != nil {
		t.Fatal(err)
	}
	wantRun(t, "no .golyze again", 1, a+p)
}

func TestBaselineThatCannotBeRead(t *testing.T) {
	const file = ".golyze/approvals/1.yaml"
	module(t, map[string]string{"go.mod": goMod, "a.go": "package m\n", file: "violations: 3\n"})
	for _, args := range [][]string{{"run"}, {"run", "a.go"}, {"baseline", "record"}} {
		if code, stdout, stderr := run(args...); code != 2 || stdout != "" || !strings.Contains(stderr, file+": ") {
			t.Errorf("%q: exit %d, stdout %q, stderr %q", args, code, stdout, stderr)
		}
	}
}

func TestBaselineFormats(t *testing.T) {
	textFormat(t)
	module(t, map[string]string{"go.mod": goMod, "a.go": removeA})
	record(t, 0, "recorded 2 findings in FILE\n")
	put(t, map[string]string{"b.go": "package m\n\nimport \"os\"\n\nfunc B() {\n\tos.Remove(\"c\")\n\tos.Remove(\"d\")\n}\n"})
	_, stdout, _ := run("run", "--format", "agent", "--max-diagnostics", "1")
	if want := "b.go:6:11: errcheck/unchecked-error: Error return value of `os.Remove` is not checked\n... 1 more; narrow the run to fewer files or packages, or pass --max-diagnostics 0\n2 findings (2 in the baseline not shown)\n"; stdout != want {
		t.Errorf("agent:\n%swant\n%s", stdout, want)
	}
	hidden := func(args ...string) any {
		_, stdout, stderr := run(append([]string{"run", "--format", "json"}, args...)...)
		var out map[string]any
		if err := json.Unmarshal([]byte(stdout), &out); err != nil {
			t.Fatalf("%v: %s%s", err, stdout, stderr)
		}
		return out["InBaseline"]
	}
	if got := hidden(); got != 2.0 {
		t.Errorf("json: InBaseline %v, want 2", got)
	}
	if got := hidden("--config", offConfig(t)); got != nil {
		t.Errorf("json with nothing hidden: InBaseline %v, want none", got)
	}
}

// offConfig returns a configuration without errcheck.
func offConfig(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "off.yaml")
	if err := os.WriteFile(path, []byte("rules:\n  errcheck/unchecked-error: off\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestBaselineLevels(t *testing.T) {
	textFormat(t)
	const levels = "rules:\n  errcheck/unchecked-error: LEVEL\n"
	at := func(level string) map[string]string {
		return map[string]string{"golyze.yaml": strings.Replace(levels, "LEVEL", level, 1)}
	}
	module(t, map[string]string{"go.mod": goMod, "a.go": removeA})
	put(t, at("shadow"))
	record(t, 0, next)
	put(t, at("warn"))
	wantRun(t, "warnings", 1, "a.go:6 errcheck/unchecked-error\na.go:7 errcheck/unchecked-error\n", "--deny-warnings")
	record(t, 0, "recorded 2 findings in FILE\n")
	wantRun(t, "recorded warnings", 0, "0 findings (2 in the baseline not shown)\n", "--deny-warnings")
	put(t, map[string]string{"b.go": "package m\n\nimport \"os\"\n\nfunc B() {\n\tos.Remove(\"c\")\n}\n"})
	wantRun(t, "a new warning", 0, "b.go:6 errcheck/unchecked-error\n1 finding (2 in the baseline not shown)\n")
	wantRun(t, "a new warning", 1, "b.go:6 errcheck/unchecked-error\n1 finding (2 in the baseline not shown)\n", "--deny-warnings")
	// The record does not say at which level.
	put(t, at("error"))
	wantRun(t, "raised", 1, "b.go:6 errcheck/unchecked-error\n1 finding (2 in the baseline not shown)\n")
}

// Of two findings on a line one is shown. The other is recorded too, so that it
// does not come up when the first is fixed.
func TestBaselineCountsBeforeOnePerLine(t *testing.T) {
	textFormat(t)
	const two = "package m\n\nimport \"os\"\n\nfunc F(p string) { os.Open(p) }\n"
	module(t, map[string]string{"go.mod": goMod, "golyze.yaml": "rules:\n  gosec/G304: error\n  errcheck/unchecked-error: error\n", "a.go": two})
	wantRun(t, "without a record", 1, "a.go:5 errcheck/unchecked-error\n")
	record(t, 0, "recorded 2 findings in FILE\n")
	put(t, map[string]string{"a.go": strings.Replace(two, "os.Open", "_, _ = os.Open", 1)})
	wantRun(t, "one fixed", 0, "0 findings (1 in the baseline not shown)\n")
	put(t, map[string]string{"a.go": strings.Replace(two, "os.Open(p)", "os.Open(p); os.Remove(\"x\")", 1)})
	wantRun(t, "one more on the line", 1, "a.go:5 errcheck/unchecked-error\n1 finding (1 in the baseline not shown)\n")
}

func TestBaselineRecordArguments(t *testing.T) {
	textFormat(t)
	files := map[string]string{
		"go.mod": goMod, "golyze.yaml": "extends: [golyze:recommended]\nrules:\n  local/f: error\n",
		".golyze/rules/f.yaml": "message: m\nhint: h\npattern: os.Remove($_)\n",
		"a.go":                 removeA, "p/p.go": strings.Replace(removeA, "package m", "package p", 1),
	}
	module(t, files)
	if code, stdout, stderr := run("baseline", "record", "--rules", "errcheck/uncheckederror"); code != 2 || stdout != "" || !strings.Contains(stderr, "did you mean errcheck/unchecked-error?") {
		t.Errorf("unknown rule: exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	for _, rules := range []string{"errcheck", "", "errcheck/unchecked-error,"} {
		if code, stdout, stderr := run("baseline", "record", "--rules", rules); code != 2 || stdout != "" || !strings.Contains(stderr, "no rule ID") {
			t.Errorf("--rules %q: exit %d, stdout %q, stderr %q", rules, code, stdout, stderr)
		}
	}
	record(t, 0, next, "--rules", "staticcheck/SA4006")
	if got, want := record(t, 0, "recorded 2 findings in FILE\n", "--rules", "errcheck/unchecked-error", "p/p.go"), "  \"p:A:errcheck/unchecked-error\": 2\n"; got != want {
		t.Errorf("a rule in a file: recorded\n%swant\n%s", got, want)
	}
	if got, want := record(t, 0, "recorded 4 findings in FILE\n", "--rules", "local/f, golyze/unused-suppression"), "  \".:A:local/f\": 2\n  \"p:A:local/f\": 2\n"; got != want {
		t.Errorf("a rule: recorded\n%swant\n%s", got, want)
	}
	if got, want := record(t, 0, "recorded 2 findings in FILE\n"), "  \".:A:errcheck/unchecked-error\": 2\n"; got != want {
		t.Errorf("the rest: recorded\n%swant\n%s", got, want)
	}
	wantRun(t, "all recorded", 0, "0 findings (8 in the baseline not shown)\n")
}

func TestBaselineEntries(t *testing.T) {
	textFormat(t)
	const remove = "\tos.Remove(\"a\")\n"
	module(t, map[string]string{
		"go.mod":      goMod,
		"golyze.yaml": "extends: [golyze:recommended]\nrules:\n  golyze/unused-suppression: error\n  golyze/suppression-reason: warn\n",
		"p/p.go":      "package p\n\nimport \"os\"\nimport osagain \"os\"\n\ntype T struct{}\n\nfunc (*T) M() {\n" + remove + "}\n\nfunc init() {\n" + remove + "}\n\nfunc init() {\n" + remove + "}\n\nvar _ = osagain.Args\n",
		"p/q.go":      "package p\n\nimport \"os\"\n\nfunc init() {\n" + remove + "}\n\n//golyze:ignore errcheck/unchecked-error\nfunc Fine() {}\n",
		"p/p_test.go": "package p\n\nimport \"os\"\n\nfunc helper() {\n" + remove + "}\n\nvar _ = helper\n",
		"p/x_test.go": "package p_test\n\nimport \"os\"\n\nfunc helper() {\n" + remove + "}\n\nvar _ = helper\n",
		// The record is one, whatever configuration a file has.
		"n/golyze.yaml": "rules:\n  errcheck/unchecked-error: warn\n",
		"n/n.go":        "package n\n\nimport \"os\"\n\nfunc F() {\n" + remove + "}\n",
	})
	want := `  "n:F:errcheck/unchecked-error": 1
  "p:(*T).M:errcheck/unchecked-error": 1
  "p:@p.go:staticcheck/ST1019": 2
  "p:Fine:golyze/suppression-reason": 1
  "p:Fine:golyze/unused-suppression": 1
  "p:helper:errcheck/unchecked-error": 1
  "p:init@p.go:errcheck/unchecked-error": 2
  "p:init@q.go:errcheck/unchecked-error": 1
  "p [test]:helper:errcheck/unchecked-error": 1
`
	if got := record(t, 0, "recorded 11 findings in FILE\n"); got != want {
		t.Errorf("recorded\n%swant\n%s", got, want)
	}
	for _, target := range []string{"./...", "./p", "p/p.go", "p/q.go", "p/p_test.go", "p/x_test.go", "n/n.go"} {
		for _, args := range [][]string{{target}, {target, "--no-cache"}} {
			if code, stdout, stderr := run(append([]string{"run"}, args...)...); code != 0 || !strings.HasPrefix(stdout, "0 findings (") {
				t.Errorf("%q: exit %d, %s%s", args, code, stdout, stderr)
			}
		}
	}
}

// A comment of another tool is recorded like other findings.
func TestBaselineOfForeignSuppressions(t *testing.T) {
	textFormat(t)
	const src = "package m //nolint\n\nimport \"os\"\n\nfunc A() {\n\tos.Remove(\"a\") //nolint:errcheck\n}\n"
	module(t, map[string]string{"go.mod": goMod, "a.go": src, "b.go": "package m\n"})
	const want = "  \".:@a.go:golyze/foreign-suppression\": 1\n  \".:A:errcheck/unchecked-error\": 1\n  \".:A:golyze/foreign-suppression\": 1\n"
	if got := record(t, 0, "recorded 3 findings in FILE\n"); got != want {
		t.Errorf("recorded\n%swant\n%s", got, want)
	}
	wantRun(t, "recorded", 0, "0 findings (3 in the baseline not shown)\n")
	wantRun(t, "recorded, one file", 0, "0 findings (3 in the baseline not shown)\n", "a.go")
	record(t, 0, next)

	// Another finding under the comment changes its message only.
	put(t, map[string]string{"a.go": strings.Replace(src, "\tos.Remove", "\t_ = os.Remove", 1)})
	wantRun(t, "nothing under it", 0, "0 findings (2 in the baseline not shown)\n")
	put(t, map[string]string{"a.go": src + "\nfunc B() {} //nolint\n"})
	wantRun(t, "one more", 1, "a.go:9 golyze/foreign-suppression\n1 finding (3 in the baseline not shown)\n")
}

func TestBaselineLeavesOutErrorsInTheCode(t *testing.T) {
	textFormat(t)
	module(t, map[string]string{"go.mod": goMod, "a.go": removeA, "p/p.go": "package p\n\nvar x int = \"\"\n"})
	record(t, 1, "recorded 2 findings in FILE\n")
	wantRun(t, "a type error", 1, "p/p.go:3 golyze/typecheck\n1 finding (2 in the baseline not shown)\n")
	_, _, stderr := run("baseline", "record")
	if !strings.Contains(stderr, "p/p.go:3:13: ") || !strings.Contains(stderr, "not recorded") {
		t.Errorf("stderr %q", stderr)
	}
}

// Two branches that fix what the baseline holds, or add to it, merge without a
// conflict and pass, also when both add to one entry.
func TestBaselineMerges(t *testing.T) {
	changedRepo(t)
	const lib = "package lib\n\nimport \"os\"\n\nfunc One() {\n\tos.Remove(\"1\")\n\n\tprintln()\n\n\tprintln()\n}\n\nfunc Two() {\n\tos.Remove(\"2\")\n}\n\nfunc Load() {}\n"
	branch := func(name, old, new string, add bool) {
		git(t, "switch", "-q", "-c", name, "feature")
		put(t, map[string]string{"lib/lib.go": strings.Replace(lib, old, new, 1)})
		if add {
			record(t, 0, "recorded 1 finding in FILE\n")
		}
		git(t, "add", "-A")
		git(t, "commit", "-q", "-m", name)
	}
	put(t, map[string]string{"lib/lib.go": lib})
	record(t, 0, "recorded 2 findings in FILE\n")
	git(t, "add", "-A")
	git(t, "commit", "-q", "-m", "record")

	branch("fix-one", "os.Remove(\"1\")", "_ = os.Remove(\"1\")", false)
	branch("fix-two", "os.Remove(\"2\")", "_ = os.Remove(\"2\")", false)
	git(t, "merge", "-q", "--no-edit", "fix-one")
	wantRun(t, "both fixes", 0, "")

	branch("add-first", "func One() {\n", "func One() {\n\tos.Remove(\"first\")\n", true)
	branch("add-last", "\tprintln()\n}", "\tprintln()\n\tos.Remove(\"last\")\n}", true)
	git(t, "merge", "-q", "--no-edit", "add-first")
	wantRun(t, "both approvals", 0, "0 findings (4 in the baseline not shown)\n")
}

// For now --changed compares alone: it never hides what a change added, also
// where the baseline has room for it.
func TestRunChangedDisregardsTheBaseline(t *testing.T) {
	changedRepo(t)
	put(t, map[string]string{".golyze/approvals/1.yaml": "violations:\n  \"lib:Old:errcheck/unchecked-error\": 2\n"})
	wantRun(t, "the whole module", 0, "0 findings (1 in the baseline not shown)\n")
	wantChanged(t, 0, "0 new since origin/main (1 existing not shown)\n")
	put(t, map[string]string{"lib/lib.go": strings.Replace(oldViolation, "\tos.Remove(\"a\")\n", "\tos.Remove(\"a\")\n\tos.Remove(\"b\")\n", 1)})
	wantRun(t, "within the allowance", 0, "0 findings (2 in the baseline not shown)\n")
	wantChanged(t, 1, "lib/lib.go:7 errcheck/unchecked-error\n1 new since origin/main (1 existing not shown)\n")
}

// The findings in a file that cgo rewrites have the path without symbolic links.
func TestBaselineWithCgo(t *testing.T) {
	textFormat(t)
	t.Setenv("CGO_ENABLED", "1")
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(t.TempDir(), link); err != nil {
		t.Fatal(err)
	}
	module(t, nil)
	t.Chdir(link)
	put(t, map[string]string{"go.mod": goMod, "a.go": "package m\n\n// int one(void) { return 1; }\nimport \"C\"\nimport \"os\"\n\nvar one = C.one()\n\nfunc F() {\n\tos.Remove(\"a\")\n}\n"})
	if got, want := record(t, 0, "recorded 1 finding in FILE\n"), "  \".:F:errcheck/unchecked-error\": 1\n"; got != want {
		t.Errorf("recorded\n%swant\n%s", got, want)
	}
	wantRun(t, "recorded", 0, "0 findings (1 in the baseline not shown)\n")
}

// What the baseline hides is not fixed either, and its last line does not end up
// in the diff.
func TestRunFixDiffWithABaseline(t *testing.T) {
	module(t, map[string]string{"go.mod": goMod, "golyze.yaml": "rules:\n  modernize/any: error\n  errcheck/unchecked-error: shadow\n", "a.go": anyParam, "c.go": removeA})
	record(t, 0, "recorded 1 finding in FILE\n")
	put(t, map[string]string{"b.go": strings.Replace(anyParam, "F(", "G(", 1)})
	want := strings.ReplaceAll(anyDiff("b.go"), "F(", "G(")
	for _, format := range []string{"text", "json"} {
		for range 2 {
			code, stdout, stderr := run("run", "--fix", "--diff", "--format", format)
			if code != 1 || stdout != want || stderr != "1 finding (1 in the baseline not shown)\n" {
				t.Errorf("%s: exit %d\n%swant\n%sstderr: %s", format, code, stdout, want, stderr)
			}
		}
	}
}
