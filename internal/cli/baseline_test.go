package cli

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/golyze/golyze/internal/baseline"
)

// textFormat makes the text format the default, as outside a coding agent.
func textFormat(t *testing.T) {
	t.Helper()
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

// update runs golyze baseline update as if all of the code had been committed, so
// that nothing in it is new.
func update(t *testing.T, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	asCommitted(t, func() { code, stdout, stderr = run(append([]string{"baseline", "update", "--base=HEAD"}, args...)...) })
	return code, stdout, stderr
}

// updateWith is update with the golyze that a test built.
func updateWith(t *testing.T, bin, want string) {
	t.Helper()
	asCommitted(t, func() {
		cmd := exec.Command(bin, "baseline", "update", "--base=HEAD")
		var stderr strings.Builder
		cmd.Stderr = &stderr
		if out, err := cmd.Output(); string(out) != want {
			t.Errorf("golyze baseline update: %v\n%swant\n%s%s", err, out, want, &stderr)
		}
	})
}

// asCommitted calls f with a repository in which all of the module is committed.
func asCommitted(t *testing.T, f func()) {
	t.Helper()
	top, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if module, err := baseline.ModuleRoot(top); err == nil {
		top = module
	}
	for _, name := range []string{"GIT_DIR", "GIT_WORK_TREE"} {
		if old, ok := os.LookupEnv(name); ok {
			defer func() { _ = os.Setenv(name, old) }()
		} else {
			defer func() { _ = os.Unsetenv(name) }()
		}
	}
	if err := errors.Join(os.Setenv("GIT_DIR", filepath.Join(t.TempDir(), "git")), os.Setenv("GIT_WORK_TREE", top)); err != nil {
		t.Fatal(err)
	}
	git(t, "init", "-q")
	git(t, "add", "-A", "-f")
	git(t, "-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "--allow-empty", "-m", "all")
	f()
}

// record adds the violations in the code to the record, or with paths and --rules only
// those of them, and returns the new entries.
func record(t *testing.T, code int, want string, args ...string) string {
	t.Helper()
	fs := flag.NewFlagSet("record", flag.ContinueOnError)
	config := fs.String("config", "", "")
	var only []string
	rulesFlag(fs, &only, "")
	_, paths, err := parse(fs, args)
	if err != nil {
		t.Fatal(err)
	}
	want = strings.TrimSuffix(want, " in FILE\n")
	args = nil
	if *config != "" {
		args = []string{"--config", *config}
	}
	before := loadRecord(t)
	got, stdout, stderr := update(t, args...)
	after := loadRecord(t)
	added, now := baseline.Counts{}, maps.Clone(before.Violations)
	for e, n := range before.Above(after.Violations) {
		if (only == nil || slices.Contains(only, e.Rule)) && (len(paths) == 0 || slices.ContainsFunc(paths, func(p string) bool { return path.Clean(p) == e.Dir || path.Dir(p) == e.Dir })) {
			added[e] = n
			now[e] += n
		}
	}
	u, err := after.With(now)
	if err != nil {
		t.Fatal(err)
	}
	if err := baseline.Write(u); err != nil {
		t.Fatal(err)
	}
	out := next
	if len(added) > 0 {
		out = "recorded " + count(added.Total(), "finding")
	}
	if got != code || out != want && want != "" {
		t.Fatalf("recording %s: exit %d, want %d\n%swant\n%s%sstderr: %s", strings.Join(args, " "), got, code, out, want, stdout, stderr)
	}
	return written(added)
}

func loadRecord(t *testing.T) *baseline.Record {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	module, err := baseline.ModuleRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	r, err := baseline.Load(module)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// written lists entries, one a line.
func written(entries baseline.Counts) string {
	var out strings.Builder
	keys := map[string]int{}
	for e, n := range entries {
		keys[e.String()] = n
	}
	for _, e := range slices.Sorted(maps.Keys(keys)) {
		fmt.Fprintf(&out, "%s %d\n", e, keys[e])
	}
	return out.String()
}

// updated runs golyze baseline update as update does, and again to see that it changes
// nothing, and returns the entries of the record. want is without the last line, unless
// that is the one for errors in the code. The files of other builds do not matter.
func updated(t *testing.T, want string, args ...string) string {
	t.Helper()
	wantCode, last := 0, matches
	if before, ok := strings.CutSuffix(want, hiding); ok {
		wantCode, last, want = 1, hiding, before
	}
	code, stdout, stderr := update(t, args...)
	stdout = ofThisBuild.ReplaceAllString(stdout, "")
	if code != wantCode || stdout != want+last {
		t.Errorf("exit %d, stdout:\n%swant:\n%sstderr: %s", code, stdout, want+last, stderr)
	}
	once := tree(t)
	if code, stdout, stderr := update(t, args...); code != wantCode || ofThisBuild.ReplaceAllString(stdout, "") != last || !maps.Equal(tree(t), once) {
		t.Errorf("again: exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	return written(loadRecord(t).Violations)
}

// ofThisBuild is what the last line of golyze baseline update has when files are left out.
var ofThisBuild = regexp.MustCompile(` of this build, which leaves out [^\n]*files?`)

const (
	matches = "golyze: pass: the record matches the code\n"
	hiding  = "golyze: fail: errors in the code hide other findings\n"
)

const (
	removeA  = "package m\n\nimport \"errors\"\n\nfunc A() {\n\terrors.New(\"a\")\n\terrors.New(\"b\")\n}\n"
	removeAB = removeA + "\nfunc B() {\n\terrors.New(\"c\")\n}\n"
	next     = "nothing to record\n"
)

func TestBaseline(t *testing.T) {
	textFormat(t)
	module(t, map[string]string{"go.mod": goMod, ".golyze.yaml": dropped, "a.go": removeAB})
	wantRun(t, "without a record", 1, "a.go:6 govet/unusedresult\na.go:7 govet/unusedresult\na.go:11 govet/unusedresult\n")
	if got, want := record(t, 0, "recorded 3 findings in FILE\n"), ".:A@a.go:govet/unusedresult 2\n.:B@a.go:govet/unusedresult 1\n"; got != want {
		t.Errorf("recorded\n%swant\n%s", got, want)
	}
	wantRun(t, "recorded", 0, "0 findings (3 in the baseline not shown)\n")
	record(t, 0, next)

	put(t, map[string]string{"a.go": strings.Replace(removeAB, "\"c\")\n", "\"c\")\n\terrors.New(\"d\")\n", 1)})
	wantRun(t, "one more", 1, "a.go:11 govet/unusedresult\na.go:12 govet/unusedresult\n2 findings (2 in the baseline not shown)\n")

	// Fixing one of A leaves room for another. The entry of B names the file that it
	// has moved out of.
	put(t, map[string]string{"a.go": strings.Replace(removeA, "\terrors.New(\"b\")\n", "", 1), "b.go": "package m\n\nimport \"errors\"\n\nfunc B() {\n\terrors.New(\"c\")\n}\n"})
	moved := "b.go:6 govet/unusedresult\n" + gone("B", "a.go")
	wantRun(t, "fixed and moved", 1, moved+"1 finding (1 in the baseline not shown)\n")
	wantRun(t, "one file", 1, "b.go:6 govet/unusedresult\n"+gone("B", "a.go", "b.go"), "b.go")
	if files, err := filepath.Glob(".golyze/*/*"); err != nil || len(files) != 1 {
		t.Errorf("files of the record: %q, %v, want one", files, err)
	}

	put(t, map[string]string{"b.go": "package m\n\nimport \"errors\"\n\nfunc C() {\n\terrors.New(\"c\")\n}\n"})
	wantRun(t, "renamed", 1, "b.go:6 govet/unusedresult\n"+gone("B", "a.go")+"1 finding (1 in the baseline not shown)\n")
	wantRun(t, "another file of the package", 0, "0 findings (1 in the baseline not shown)\n", "a.go")
}

// A run with no change notices each way in which a record can change.
func TestBaselineChangesUnderACachedRun(t *testing.T) {
	textFormat(t)
	module(t, map[string]string{"go.mod": goMod, ".golyze.yaml": dropped, "a.go": removeA, "p/p.go": strings.Replace(removeA, "package m", "package p", 1)})
	const a, p = "a.go:6 govet/unusedresult\na.go:7 govet/unusedresult\n", "p/p.go:6 govet/unusedresult\np/p.go:7 govet/unusedresult\n"
	wantRun(t, "no .golyze", 1, a+p)
	const file = ".golyze/baseline/govet/unusedresult.yaml"
	put(t, map[string]string{file: "\".:A@a.go\": 2\n"})
	wantRun(t, "a file", 1, p+"2 findings (2 in the baseline not shown)\n")
	put(t, map[string]string{file: "\".:A@a.go\": 1\n"})
	wantRun(t, "a file of the same size", 1, a+p)
	put(t, map[string]string{file: "\".:A@a.go\": 2\n\"p:A@p.go\": 2\n"})
	wantRun(t, "another entry", 0, "0 findings (4 in the baseline not shown)\n")
	put(t, map[string]string{".golyze/approvals/1.yaml": "violations: {}\n"})
	if code, _, stderr := run("run"); code != 2 || !strings.Contains(stderr, "is from an older version of golyze") {
		t.Errorf("an old directory: exit %d, stderr %q", code, stderr)
	}
	if err := os.RemoveAll(".golyze/approvals"); err != nil {
		t.Fatal(err)
	}
	wantRun(t, "no old directory", 0, "0 findings (4 in the baseline not shown)\n")
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	wantRun(t, "no file", 1, a+p)
	if err := os.RemoveAll(".golyze"); err != nil {
		t.Fatal(err)
	}
	wantRun(t, "no .golyze again", 1, a+p)
}

func TestBaselineThatCannotBeRead(t *testing.T) {
	const file = ".golyze/baseline/govet/unusedresult.yaml"
	module(t, map[string]string{"go.mod": goMod, "a.go": "package m\n", file: "A: 3\n"})
	for _, args := range [][]string{{"run"}, {"run", "a.go"}, {"baseline"}, {"baseline", "update"}} {
		if code, stdout, stderr := run(args...); code != 2 || stdout != "" || !strings.Contains(stderr, file+": ") {
			t.Errorf("%q: exit %d, stdout %q, stderr %q", args, code, stdout, stderr)
		}
	}
}

func TestBaselineFormats(t *testing.T) {
	textFormat(t)
	module(t, map[string]string{"go.mod": goMod, ".golyze.yaml": dropped, "a.go": removeA})
	record(t, 0, "recorded 2 findings in FILE\n")
	put(t, map[string]string{"b.go": "package m\n\nimport \"errors\"\n\nfunc B() {\n\terrors.New(\"c\")\n\terrors.New(\"d\")\n}\n"})
	_, stdout, _ := run("run", "--max-diagnostics", "1")
	if want := "b.go:6:2: unusedresult: result of errors.New call not used (govet/unusedresult)\n2 findings (2 in the baseline not shown)\n"; stdout != want {
		t.Errorf("capped:\n%swant\n%s", stdout, want)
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

// offConfig returns a configuration without the rule of the findings.
func offConfig(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "off.yaml")
	if err := os.WriteFile(path, []byte("rules:\n  govet/unusedresult: off\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestBaselineLevels(t *testing.T) {
	textFormat(t)
	const levels = "rules:\n  govet/unusedresult: LEVEL\n"
	at := func(level string) map[string]string {
		return map[string]string{".golyze.yaml": strings.Replace(levels, "LEVEL", level, 1)}
	}
	module(t, map[string]string{"go.mod": goMod, "a.go": removeA})
	put(t, at("shadow"))
	record(t, 0, next)
	put(t, at("warning"))
	wantRun(t, "warnings", 1, "a.go:6 govet/unusedresult\na.go:7 govet/unusedresult\n", "--deny-warnings")
	record(t, 0, "recorded 2 findings in FILE\n")
	wantRun(t, "recorded warnings", 0, "0 findings (2 in the baseline not shown)\n", "--deny-warnings")
	put(t, map[string]string{"b.go": "package m\n\nimport \"errors\"\n\nfunc B() {\n\terrors.New(\"c\")\n}\n"})
	wantRun(t, "a new warning", 0, "b.go:6 govet/unusedresult\n1 finding (2 in the baseline not shown)\n")
	wantRun(t, "a new warning", 1, "b.go:6 govet/unusedresult\n1 finding (2 in the baseline not shown)\n", "--deny-warnings")
	// The record does not say at which level.
	put(t, at("error"))
	wantRun(t, "raised", 1, "b.go:6 govet/unusedresult\n1 finding (2 in the baseline not shown)\n")
}

// A finding that shares its line with another one is recorded like any other.
func TestBaselineCountsFindingsOfOneLine(t *testing.T) {
	textFormat(t)
	const two = "package m\n\nimport \"errors\"\n\nfunc F(p string) { errors.New(p); p = p }\n"
	module(t, map[string]string{"go.mod": goMod, ".golyze.yaml": "rules:\n  govet/assign: error\n  govet/unusedresult: error\n", "a.go": two})
	wantRun(t, "without a record", 1, "a.go:5 govet/unusedresult\na.go:5 govet/assign\n")
	record(t, 0, "recorded 2 findings in FILE\n")
	put(t, map[string]string{"a.go": strings.Replace(two, "; p = p", "", 1)})
	wantRun(t, "one fixed", 0, "0 findings (1 in the baseline not shown)\n")
	put(t, map[string]string{"a.go": strings.Replace(two, "p = p", "p = p; errors.New(\"x\")", 1)})
	wantRun(t, "one more on the line", 1, "a.go:5 govet/unusedresult\na.go:5 govet/unusedresult\n2 findings (1 in the baseline not shown)\n")
}

func TestBaselineLists(t *testing.T) {
	textFormat(t)
	in := func(pkg string) string { return strings.Replace(removeAB, "package m", "package "+pkg, 1) }
	module(t, map[string]string{
		"go.mod": goMod, ".golyze.yaml": dropped + "  local/f: error\n",
		rulesFile: noCalls("f", "errors.New"),
		"a.go":    removeA, "p/p.go": in("p"), "p/x/x.go": in("x"), "p/x/y/y.go": in("y"),
	})
	want := func(want string, args ...string) {
		t.Helper()
		if code, stdout, stderr := run(append([]string{"baseline"}, args...)...); code != 0 || stdout != want || stderr != "" {
			t.Errorf("%q: exit %d\n%swant\n%sstderr: %s", args, code, stdout, want, stderr)
		}
	}
	want("no recorded violations\n")
	record(t, 0, "recorded 2 findings in FILE\n", "--rules", "govet/unusedresult", ".")
	want("govet/unusedresult  2\n")
	record(t, 0, "recorded 20 findings in FILE\n")
	want("govet/unusedresult  11\nlocal/f             11\n")
	want("p/...  9\n.      2\n", "--rules", "local/f")
	want("govet/unusedresult  3\nlocal/f             3\n", "p")
	want("govet/unusedresult  3\nlocal/f             3\n", "p/p.go")
	want("p  3\n", "--rules", "local/f", "p")
	want("p/x/...  6\np        3\n", "--rules", "local/f", "p/...")
	want("p/x        3\np/x/y/...  3\n", "--rules", "local/f", "p/x/...")
	t.Chdir("p")
	want("./...  9\n..     2\n", "--rules", "local/f")
	want("x/...  6\n.      3\n", "--rules", "local/f", "./...")
	t.Chdir("..")
	// The findings themselves, which golyze run leaves out.
	if code, stdout, stderr := run("baseline", "--findings", "--rules", "govet/unusedresult", "p"); code != 0 || strings.Count(stdout, "\n") != 4 ||
		!strings.HasPrefix(stdout, "p/p.go:6:2: unusedresult: result of errors.New call not used (govet/unusedresult)\n") || !strings.HasSuffix(stdout, "\n3 recorded findings\n") {
		t.Errorf("--findings: exit %d\n%s%s", code, stdout, stderr)
	}
	want("govet/unusedresult  2\n", "--rules", "govet/unusedresult,staticcheck/SA4006", ".")
	want("no recorded violations\n", "--rules", "staticcheck/SA4006")

	// What is fixed is not left, and what golyze cannot see is as it was recorded.
	put(t, map[string]string{"a.go": "package m\n", "p/p.go": in("p") + "\nfunc C() {\n\terrors.New(\"d\")\n}\n", ".golyze.yaml": dropped + "  local/f: off\n"})
	want("local/f             11 (off)\ngovet/unusedresult   9\n4 recorded findings are gone; run: golyze baseline update\n")
	want("0 recorded findings; 11 more in the record where the rule is off\n2 recorded findings are gone; run: golyze baseline update --rules local/f\n", "--findings", "--rules", "local/f")
	// One that the change adds in another function is not recorded.
	if _, stdout, _ := run("baseline", "--findings"); strings.Contains(stdout, "p/p.go:16") || !strings.Contains(stdout, "\n9 recorded findings; 11 more in the record where") {
		t.Errorf("--findings lists\n%s", stdout)
	}
	put(t, map[string]string{"p/x/y/y.go": in("y") + "\nvar x int = \"\"\n"})
	if code, stdout, stderr := run("baseline"); code != 1 || !strings.Contains(stdout, "govet/unusedresult   9\n") || !strings.Contains(stderr, "p/x/y/y.go:14:") {
		t.Errorf("a type error: exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}

	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"--rules", "govet/unusedresults"}, "did you mean govet/unusedresult?"},
		{[]string{"--rules", "govet"}, "no rule ID"},
		{[]string{"--rules", ""}, "no rule ID"},
		{[]string{"--rules", "govet/unusedresult,"}, "no rule ID"},
		{[]string{"record"}, `unknown baseline command "record"`},
		{[]string{"./nosuch"}, "nosuch"},
	} {
		if code, stdout, stderr := run(append([]string{"baseline"}, tc.args...)...); code != 2 || stdout != "" || !strings.Contains(stderr, tc.want) {
			t.Errorf("%q: exit %d, stdout %q, stderr %q, want %q", tc.args, code, stdout, stderr, tc.want)
		}
	}
}

func TestBaselineEntries(t *testing.T) {
	textFormat(t)
	const remove = "\terrors.New(\"a\")\n"
	module(t, map[string]string{
		"go.mod":       goMod,
		".golyze.yaml": dropped + "  golyze/unused-suppression: error\n  golyze/suppression-reason: warning\n  staticcheck/ST1019: error\n",
		"p/p.go":       "package p\n\nimport \"errors\"\nimport again \"errors\"\n\ntype T struct{}\n\nfunc (*T) M() {\n" + remove + "}\n\nfunc init() {\n" + remove + "}\n\nfunc init() {\n" + remove + "}\n\nvar _ = again.New\n",
		"p/q.go":       "package p\n\nimport \"errors\"\n\nfunc init() {\n" + remove + "}\n\n//golyze:ignore govet/unusedresult\nfunc Fine() {}\n",
		"p/p_test.go":  "package p\n\nimport \"errors\"\n\nfunc helper() {\n" + remove + "}\n\nvar _ = helper\n",
		"p/x_test.go":  "package p_test\n\nimport \"errors\"\n\nfunc helper() {\n" + remove + "}\n\nvar _ = helper\n",
		// The record is one, whatever configuration a file has.
		"n/.golyze.yaml": "rules:\n  govet/unusedresult: warning\n",
		"n/n.go":         "package n\n\nimport \"errors\"\n\nfunc F() {\n" + remove + "}\n",
	})
	want := `n:F@n.go:govet/unusedresult 1
p [test]:helper@x_test.go:govet/unusedresult 1
p:(*T).M@p.go:govet/unusedresult 1
p:@p.go:staticcheck/ST1019 1
p:Fine@q.go:golyze/suppression-reason 1
p:Fine@q.go:golyze/unused-suppression 1
p:helper@p_test.go:govet/unusedresult 1
p:init@p.go:govet/unusedresult 2
p:init@q.go:govet/unusedresult 1
`
	if got := record(t, 0, "recorded 10 findings in FILE\n"); got != want {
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
	const src = "package m //nolint\n\nimport \"errors\"\n\nfunc A() {\n\terrors.New(\"a\") //nolint:govet\n}\n"
	module(t, map[string]string{"go.mod": goMod, ".golyze.yaml": dropped + "  golyze/foreign-suppression: error\n", "a.go": src, "b.go": "package m\n"})
	const want = ".:@a.go:golyze/foreign-suppression 1\n.:A@a.go:golyze/foreign-suppression 1\n.:A@a.go:govet/unusedresult 1\n"
	if got := record(t, 0, "recorded 3 findings in FILE\n"); got != want {
		t.Errorf("recorded\n%swant\n%s", got, want)
	}
	wantRun(t, "recorded", 0, "0 findings (3 in the baseline not shown)\n")
	wantRun(t, "recorded, one file", 0, "0 findings (3 in the baseline not shown)\n", "a.go")
	record(t, 0, next)

	// Another finding under the comment changes its message only.
	put(t, map[string]string{"a.go": strings.Replace(src, "\terrors.New", "\t_ = errors.New", 1)})
	wantRun(t, "nothing under it", 0, "0 findings (2 in the baseline not shown)\n")
	put(t, map[string]string{"a.go": src + "\nfunc B() {} //nolint\n"})
	wantRun(t, "one more", 1, "a.go:9 golyze/foreign-suppression\n1 finding (3 in the baseline not shown)\n")
}

func TestBaselineLeavesOutErrorsInTheCode(t *testing.T) {
	textFormat(t)
	module(t, map[string]string{"go.mod": goMod, "a.go": removeA, "p/p.go": "package p\n\nvar x int = \"\"\n"})
	record(t, 1, "recorded 2 findings in FILE\n")
	wantRun(t, "a type error", 1, "p/p.go:3 golyze/typecheck\n1 finding (2 in the baseline not shown)\n")
	_, _, stderr := update(t)
	if !strings.Contains(stderr, "p/p.go:3:13: ") || !strings.Contains(stderr, "not recorded") {
		t.Errorf("stderr %q", stderr)
	}
}

// Two branches that turn on different rules, or that fix different functions, merge
// without a conflict.
func TestBaselineMerges(t *testing.T) {
	changedRepo(t)
	const lib = "package lib\n\nimport \"errors\"\n\nfunc One() {\n\terrors.New(\"1\")\n\n\tprintln()\n\n\tprintln()\n}\n\nfunc Two(p string) {\n\terrors.New(\"2\")\n\tp = p\n}\n\nfunc Load() {}\n"
	put(t, map[string]string{".golyze.yaml": "rules:\n  govet/assign: off\n  # ----\n  # ----\n  # ----\n  govet/unusedresult: off\n", "lib/lib.go": lib})
	commitAll(t)
	branch := func(name string, files map[string]string) {
		t.Helper()
		git(t, "switch", "-q", "-c", name, "feature")
		put(t, files)
		if code, stdout, stderr := run("baseline", "update", "--base=feature"); code != 0 {
			t.Fatalf("exit %d, %s%s", code, stdout, stderr)
		}
		commitAll(t)
	}
	config := func(old string) map[string]string {
		data, err := os.ReadFile(".golyze.yaml")
		if err != nil {
			t.Fatal(err)
		}
		return map[string]string{".golyze.yaml": strings.Replace(string(data), old+": off", old+": error", 1)}
	}
	branch("one-rule", config("govet/assign"))
	git(t, "switch", "-q", "feature")
	branch("another-rule", config("govet/unusedresult"))
	git(t, "merge", "-q", "--no-edit", "one-rule")
	wantRun(t, "both rules", 0, "0 findings (3 in the baseline not shown)\n")
	git(t, "branch", "-f", "feature", "HEAD")

	branch("fix-one", map[string]string{"lib/lib.go": strings.Replace(lib, "errors.New(\"1\")", "_ = errors.New(\"1\")", 1)})
	branch("fix-two", map[string]string{"lib/lib.go": strings.Replace(lib, "\tp = p\n", "", 1)})
	git(t, "merge", "-q", "--no-edit", "fix-one")
	wantRun(t, "both fixes", 0, "0 findings (1 in the baseline not shown)\n")
	if got, want := written(loadRecord(t).Violations), "lib:Two@lib.go:govet/unusedresult 1\n"; got != want {
		t.Errorf("record\n%swant\n%s", got, want)
	}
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
	put(t, map[string]string{"go.mod": goMod, ".golyze.yaml": dropped, "a.go": "package m\n\n// int one(void) { return 1; }\nimport \"C\"\nimport \"errors\"\n\nvar one = C.one()\n\nfunc F() {\n\terrors.New(\"a\")\n}\n"})
	if got, want := record(t, 0, "recorded 1 finding in FILE\n"), ".:F@a.go:govet/unusedresult 1\n"; got != want {
		t.Errorf("recorded\n%swant\n%s", got, want)
	}
	wantRun(t, "recorded", 0, "0 findings (1 in the baseline not shown)\n")
}

// What the baseline hides is not fixed either, and its last line does not end up
// in the diff.
func TestRunFixDiffWithABaseline(t *testing.T) {
	module(t, map[string]string{"go.mod": goMod, ".golyze.yaml": "rules:\n  modernize/any: error\n  govet/unusedresult: shadow\n", "a.go": anyParam, "c.go": removeA})
	record(t, 0, "recorded 1 finding in FILE\n")
	put(t, map[string]string{"b.go": strings.Replace(anyParam, "F(", "G(", 1)})
	want := strings.ReplaceAll(anyDiff("b.go"), "F(", "G(")
	for _, format := range []string{"text", "json"} {
		for range 2 {
			code, stdout, stderr := run("run", "--fix", "--diff", "--format", format)
			if code != 1 || stdout != want+"1 finding (1 in the baseline not shown)\n" || stderr != "" {
				t.Errorf("%s: exit %d\n%swant\n%sstderr: %s", format, code, stdout, want, stderr)
			}
		}
	}
}

// recordSome records what record does, whatever that is.
func recordSome(t *testing.T, args ...string) {
	t.Helper()
	record(t, 0, "", args...)
}

// Paths in another module of a workspace list what that module has recorded.
func TestBaselineListsOtherModulesOfAWorkspace(t *testing.T) {
	textFormat(t)
	in := func(pkg string) string { return strings.Replace(removeA, "package m", "package "+pkg, 1) }
	module(t, map[string]string{
		".golyze.yaml": dropped,
		"go.work":      "go 1.27\n\nuse (\n\t./one\n\t./two\n)\n",
		"one/go.mod":   "module example.com/one\n\ngo 1.27\n", "one/a.go": in("one"),
		"two/go.mod": "module example.com/two\n\ngo 1.27\n", "two/a.go": in("two"), "two/p/p.go": in("p"),
	})
	if code, stdout, stderr := update(t, "./one/...", "./two/..."); code != 0 {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	want := func(want string, args ...string) {
		t.Helper()
		if code, stdout, stderr := run(append([]string{"baseline"}, args...)...); code != 0 || stdout != want || stderr != "" {
			t.Errorf("%q: exit %d\n%swant\n%sstderr: %s", args, code, stdout, want, stderr)
		}
	}
	const rule = "govet/unusedresult"
	// From above the modules.
	want(rule+"  4\n", "./two/...")
	want(rule+"  2\n", "two/a.go")
	want(rule+"  4\n", "example.com/two/...")
	want(rule+"  6\n", "./one/...", "./two/...")
	want("two        2\ntwo/p/...  2\n", "--rules", rule, "./two/...")
	put(t, map[string]string{"two/gen.go": "// Code generated by x. DO NOT EDIT.\n\npackage two\n"})
	want("no recorded violations\n", "two/gen.go")
	// From another module.
	t.Chdir("one")
	want(rule + "  2\n")
	want(rule+"  4\n", "../two/...")
	want(rule+"  4\n", "example.com/two/...")
	want(rule+"  6\n", "./...", "../two/...")
	if code, stdout, stderr := run("baseline", "--findings", "./...", "../two/..."); code != 0 || !strings.Contains(stdout, "two/p/p.go:") || !strings.HasSuffix(stdout, "\n6 recorded findings\n") {
		t.Errorf("--findings: exit %d\n%s%s", code, stdout, stderr)
	}
}
