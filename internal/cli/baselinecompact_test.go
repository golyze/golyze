package cli

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// compacted runs golyze baseline compact, and again to see that it changes
// nothing, and returns the entries of the snapshots.
func compacted(t *testing.T, want string, args ...string) string {
	t.Helper()
	args = append([]string{"baseline", "compact"}, args...)
	code, stdout, stderr := run(args...)
	if code != 0 || stdout != want {
		t.Errorf("exit %d, stdout:\n%swant:\n%sstderr: %s", code, stdout, want, stderr)
	}
	once := tree(t)
	if code, stdout, stderr := run(args...); code != 0 || !strings.HasPrefix(stdout, "nothing to compact: ") || !maps.Equal(tree(t), once) {
		t.Errorf("again: exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	var out strings.Builder
	if err := filepath.WalkDir(".golyze", func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		if d.Name() == "README.md" || d.Name() == "summary.yaml" || filepath.Dir(path) == filepath.Join(".golyze", "rules") {
			return nil
		}
		if d.Name() != "snapshot.yaml" {
			t.Errorf("%s is left", path)
		}
		_, entries, _ := strings.Cut(once[path], "violations:\n")
		out.WriteString(entries)
		return nil
	}); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return out.String()
}

const unseen = " that this run could not check: the rule is off or not needed, the package or one that it imports does not type-check, or the file is ignored or not in this build\n"

func TestBaselineCompact(t *testing.T) {
	textFormat(t)
	inP := func(src string) string { return strings.Replace(src, "package m", "package p", 1) }
	module(t, map[string]string{"go.mod": goMod, "a.go": removeAB, "p/p.go": inP(removeAB), "p/x_test.go": strings.Replace(removeA, "package m", "package p_test", 1), "q/q.go": strings.Replace(removeA, "package m", "package q", 1)})
	if code, stdout, _ := run("baseline", "compact"); code != 0 || stdout != "nothing to compact: there is no baseline\n" {
		t.Errorf("without a baseline: exit %d, stdout %q", code, stdout)
	}
	// Everything about x_test.go: errcheck, and unused has nothing to say on A.
	record(t, 0, "recorded 10 findings in FILE\n")
	const root, p, test, q = "  \".:A:govet/unusedresult\": 2\n  \".:B:govet/unusedresult\": 1\n", "  \"p:A:govet/unusedresult\": 2\n  \"p:B:govet/unusedresult\": 1\n", "  \"p [test]:A:govet/unusedresult\": 2\n", "  \"q:A:govet/unusedresult\": 2\n"
	if got := compacted(t, "folded in 1 approval file; the baseline has 10 findings, 0 fewer than before\n"); got != p+test+q+root {
		t.Errorf("snapshots:\n%s", got)
	}
	// golyze run reads what compact wrote.
	wantRun(t, "compacted", 0, "0 findings (10 in the baseline not shown)\n")
	record(t, 0, next)

	// A fix passes and writes nothing; it, a removed function and a removed
	// package are lowered then. One violation more is not raised.
	put(t, map[string]string{"a.go": strings.Replace(removeA, "\terrors.New(\"b\")\n", "", 1), "p/p.go": inP(strings.Replace(removeAB, "\"c\")\n", "\"c\")\n\terrors.New(\"d\")\n", 1))})
	if err := os.RemoveAll("q"); err != nil {
		t.Fatal(err)
	}
	const above = "p/p.go:11 govet/unusedresult\np/p.go:12 govet/unusedresult\n2 findings (5 in the baseline not shown)\n"
	before := tree(t)
	wantRun(t, "fixed", 1, above)
	if !maps.Equal(before, tree(t)) {
		t.Error("golyze run changed files")
	}
	t.Chdir("p") // the module is compacted wherever golyze runs
	if code, stdout, stderr := run("baseline", "compact"); code != 0 || stdout != "folded in 0 approval files; the baseline has 6 findings, 4 fewer than before\n" {
		t.Errorf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	t.Chdir("..")
	if got := compacted(t, "nothing to compact: the baseline has 6 findings\n"); got != p+test+"  \".:A:govet/unusedresult\": 1\n" {
		t.Errorf("snapshots:\n%s", got)
	}
	if _, err := os.Stat(".golyze/baseline/q"); !os.IsNotExist(err) {
		t.Errorf("the directory of q: %v", err)
	}
	wantRun(t, "lowered", 1, above)

	put(t, map[string]string{"a.go": "package m\n", "p/p.go": "package p\n", "p/x_test.go": "package p_test\n"})
	if got := compacted(t, "folded in 0 approval files; the baseline has 0 findings, 6 fewer than before\n"); got != "" {
		t.Errorf("snapshots:\n%s", got)
	}
}

// What the run cannot see keeps its number, also what approval files add to it.
func TestBaselineCompactKeepsWhatItCannotSee(t *testing.T) {
	textFormat(t)
	other := "linux"
	if runtime.GOOS == other {
		other = "darwin"
	}
	pkg := func(name string) string { return strings.Replace(removeA, "package m", "package "+name, 1) }
	files := map[string]string{
		"go.mod":                goMod,
		"golyze.yaml":           "rules:\n  govet/unusedresult: error\n",
		"os/x_" + other + ".go": pkg("os"), "os/x.go": strings.NewReplacer("package m", "package os", "A()", "B()").Replace(removeA),
		"off/off.go": pkg("off"), "part/a.go": pkg("part"), "part/a_test.go": strings.NewReplacer("package m", "package part", "A()", "B()").Replace(removeA),
		"typed/t.go": pkg("typed"), "user/u.go": strings.Replace(pkg("user"), "import \"errors\"", "import \"errors\"\nimport _ \"example.com/m/typed\"", 1),
		"skip/s.go": pkg("skip"), "gen/g.go": pkg("gen"), "low/l.go": pkg("low"),
	}
	module(t, files)
	record(t, 0, "recorded 18 findings in FILE\n")
	t.Setenv("GOOS", other)
	record(t, 0, "recorded 2 findings in FILE\n")
	t.Setenv("GOOS", "")

	put(t, map[string]string{
		"golyze.yaml": "rules:\n  govet/unusedresult: error\nignores: [\"skip/**\"]\noverrides:\n  - { files: [\"off/**\", \"**/*_test.go\"], rules: { govet/unusedresult: off } }\n  - { files: [\"low/**\"], rules: { govet/unusedresult: shadow } }\n",
		"typed/t.go":  files["typed/t.go"] + "\nvar x int = \"\"\n",
		"gen/g.go":    "// Code generated by x. DO NOT EDIT.\n\n" + files["gen/g.go"],
	})
	want := ""
	for _, e := range []string{"gen:A", "low:A", "off:A", "os:A", "os:B", "part:A", "part:B", "skip:A", "typed:A", "user:A"} {
		want += "  \"" + e + ":govet/unusedresult\": 2\n"
	}
	if got := compacted(t, "folded in 2 approval files; the baseline has 20 findings, 0 fewer than before\nkept 12 findings"+unseen); got != want {
		t.Errorf("snapshots:\n%swant:\n%s", got, want)
	}
	// Of the same packages, what the run sees is lowered.
	put(t, map[string]string{"os/x.go": "package os\n", "part/a.go": "package part\n"})
	want = strings.NewReplacer("  \"os:B:govet/unusedresult\": 2\n", "", "  \"part:A:govet/unusedresult\": 2\n", "").Replace(want)
	if got := compacted(t, "folded in 0 approval files; the baseline has 16 findings, 4 fewer than before\nkept 12 findings"+unseen); got != want {
		t.Errorf("snapshots:\n%swant:\n%s", got, want)
	}
	// Once it compiles again and everything is on, the record still holds.
	put(t, map[string]string{"golyze.yaml": files["golyze.yaml"], "typed/t.go": files["typed/t.go"], "gen/g.go": files["gen/g.go"]})
	wantRun(t, "as before", 0, "0 findings (14 in the baseline not shown)\n")
	t.Setenv("GOOS", other)
	wantRun(t, "for "+other, 0, "0 findings (16 in the baseline not shown)\n")
}

// A rule that is off everywhere is one that the run cannot see either.
func TestBaselineCompactWithARuleOff(t *testing.T) {
	textFormat(t)
	module(t, map[string]string{"go.mod": goMod, "a.go": removeA, "golyze.yaml": "rules:\n  gomoddirectives/go-mod-directive: error\n  govet/unusedresult: error\n"})
	put(t, map[string]string{"go.mod": goMod + "\nreplace example.com/x => ../x\n"})
	record(t, 0, "recorded 3 findings in FILE\n")
	const all = "  \".:@go.mod:gomoddirectives/go-mod-directive\": 1\n  \".:A:govet/unusedresult\": 2\n"
	if got := compacted(t, "folded in 1 approval file; the baseline has 3 findings, 0 fewer than before\nkept 3 findings"+unseen, "--config", noRules(t)); got != all {
		t.Errorf("snapshots:\n%swant:\n%s", got, all)
	}
	put(t, map[string]string{"go.mod": goMod})
	if got := compacted(t, "folded in 0 approval files; the baseline has 2 findings, 1 fewer than before\n"); got != "  \".:A:govet/unusedresult\": 2\n" {
		t.Errorf("snapshots:\n%s", got)
	}
}

// A rule whose premise does not hold reports nothing, as one that is off.
func TestBaselineCompactWithARuleNotNeeded(t *testing.T) {
	gomod := func(version string) string { return "module example.com/m\n\ngo " + version + "\n" }
	module(t, map[string]string{
		"go.mod": gomod("1.21"), "a.go": anyParam,
		"golyze.yaml":          "rules:\n  local/r: error\n",
		".golyze/rules/r.yaml": "message: m\nhint: h\npattern: interface{}\npremise:\n  go: \"<1.22\"\n",
	})
	record(t, 0, "recorded 1 finding in FILE\n")
	put(t, map[string]string{"go.mod": gomod("1.24")})
	if code, stdout, stderr := run("baseline", "compact"); code != 0 || !strings.Contains(stdout, "the baseline has 1 finding, 0 fewer than before\n") {
		t.Fatalf("exit %d, %s%s", code, stdout, stderr)
	}
	put(t, map[string]string{"go.mod": gomod("1.21")})
	if code, stdout, stderr := run("run"); code != 0 {
		t.Errorf("exit %d, %s%s", code, stdout, stderr)
	}
}

// Analyzers learn from the packages that one imports, so a type error in those
// can hide findings.
func TestBaselineCompactWithATypeErrorInAnImport(t *testing.T) {
	const lib = "package lib\n\n// Old is old.\n//\n// Deprecated: use New.\nfunc Old() {}\n\nfunc Name() string { return \"lib\" }\n"
	module(t, map[string]string{
		"go.mod": goMod, "lib/lib.go": lib, "golyze.yaml": "rules:\n  staticcheck/SA1019: error\n",
		"mid/mid.go": "package mid\n\nimport \"example.com/m/lib\"\n\nfunc Use() { lib.Old() }\n",
	})
	record(t, 0, "recorded 1 finding in FILE\n")
	put(t, map[string]string{"lib/lib.go": strings.Replace(lib, "return \"lib\"", "return 1", 1)})
	compacted(t, "folded in 1 approval file; the baseline has 1 finding, 0 fewer than before\nkept 1 finding"+unseen)
	put(t, map[string]string{"lib/lib.go": lib})
	wantRun(t, "repaired", 0, "0 findings (1 in the baseline not shown)\n")

	// With a test, golyze lints another variant than the one that mid imports.
	put(t, map[string]string{
		"lib/lib.go": strings.Replace(lib, "return \"lib\"", "return 1", 1), "lib/lib_test.go": "package lib\n",
		"mid/mid.go": "package mid\n\nimport \"example.com/m/lib\"\n\nfunc Use() { lib.Name() }\n",
	})
	compacted(t, "nothing to compact: the baseline has 1 finding\nkept 1 finding"+unseen)

	// mid's external test imports a variant of via, since via imports mid.
	const via, uses = "package via\n\nimport \"example.com/m/mid\"\n\n// Old is old.\n//\n// Deprecated: use New.\nfunc Old() { mid.Use() }\n\nfunc New() int { return 1 }\n", "package mid_test\n\nimport \"example.com/m/via\"\n\nfunc use() { via.Old() }\n"
	module(t, map[string]string{
		"go.mod": goMod, "golyze.yaml": "rules:\n  staticcheck/SA1019: error\n",
		"mid/mid.go": "package mid\n\nfunc Use() {}\n", "mid/mid_test.go": "package mid\n", "mid/x_test.go": uses, "via/via.go": via,
	})
	record(t, 0, "recorded 1 finding in FILE\n")
	put(t, map[string]string{"via/via.go": strings.Replace(via, "return 1", "return \"\"", 1), "mid/x_test.go": strings.Replace(uses, "Old", "New", 1)})
	compacted(t, "folded in 1 approval file; the baseline has 1 finding, 0 fewer than before\nkept 1 finding"+unseen)
}

// A package that is not checked, as nothing uses it but bodies of dependencies,
// is none with errors, on the first run or the next.
func TestBaselineCompactWithASkippedPackage(t *testing.T) {
	const old = "package m\n\nimport \"example.com/dep/d\"\n\nfunc F() { d.Old() }\n"
	module(t, map[string]string{
		"dep/go.mod":       "module example.com/dep\n\ngo 1.25\n",
		"dep/d/d.go":       "package d\n\nimport \"example.com/dep/body\"\n\n// Old is old.\n//\n// Deprecated: use New.\nfunc Old() { body.Do() }\n\nfunc New() {}\n",
		"dep/body/body.go": "package body\n\nfunc Do() {}\n",
		"go.mod":           goMod + "\nrequire example.com/dep v0.0.0\n\nreplace example.com/dep => ./dep\n",
		"golyze.yaml":      "rules:\n  staticcheck/SA1019: error\n",
		"a.go":             old,
	})
	record(t, 0, "recorded 1 finding in FILE\n")
	t.Setenv("GOLYZE_CACHE", t.TempDir())
	put(t, map[string]string{"a.go": strings.Replace(old, "Old", "New", 1)})
	compacted(t, "folded in 1 approval file; the baseline has 0 findings, 1 fewer than before\n")
}

// Whether a suppression is unused shows only while its rule is at warning or error.
func TestBaselineCompactOfAnUnusedSuppression(t *testing.T) {
	const on = "rules:\n  golyze/unused-suppression: warning\n  govet/unusedresult: "
	module(t, map[string]string{"go.mod": goMod, "golyze.yaml": on + "error\n", "a.go": "package m\n\nfunc F() int {\n\treturn 1 //golyze:ignore govet/unusedresult // x\n}\n"})
	record(t, 0, "recorded 1 finding in FILE\n")
	put(t, map[string]string{"golyze.yaml": on + "shadow\n"})
	wantRun(t, "at shadow", 0, "")
	compacted(t, "folded in 1 approval file; the baseline has 1 finding, 0 fewer than before\nkept 1 finding"+unseen)
	put(t, map[string]string{"golyze.yaml": on + "off\n"})
	compacted(t, "nothing to compact: the baseline has 1 finding\nkept 1 finding"+unseen)
	put(t, map[string]string{"golyze.yaml": on + "error\n"})
	wantRun(t, "on again", 0, "0 findings (1 in the baseline not shown)\n")
	put(t, map[string]string{"a.go": "package m\n\nfunc F() int { return 1 }\n"})
	compacted(t, "folded in 0 approval files; the baseline has 0 findings, 1 fewer than before\n")
}

func noRules(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "none.yaml")
	if err := os.WriteFile(path, []byte("rules: {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// A branch with an approval passes when it is merged after a compact on the
// default branch, also when both are about one entry.
func TestBaselineCompactAndABranchWithAnApproval(t *testing.T) {
	changedRepo(t)
	const lib = "package lib\n\nimport \"errors\"\n\nfunc One() {\n\terrors.New(\"1\")\n\n\tprintln()\n\n\tprintln()\n\terrors.New(\"2\")\n}\n\nfunc Load() {}\n"
	put(t, map[string]string{"lib/lib.go": lib})
	record(t, 0, "recorded 2 findings in FILE\n")
	git(t, "add", "-A")
	git(t, "commit", "-q", "-m", "record")

	git(t, "switch", "-q", "-c", "add")
	put(t, map[string]string{"lib/lib.go": strings.Replace(lib, "One() {\n", "One() {\n\terrors.New(\"0\")\n", 1)})
	record(t, 0, "recorded 1 finding in FILE\n")
	git(t, "add", "-A")
	git(t, "commit", "-q", "-m", "add")

	git(t, "switch", "-q", "feature")
	put(t, map[string]string{"lib/lib.go": strings.Replace(lib, "\terrors.New(\"2\")", "\t_ = errors.New(\"2\")", 1)})
	if got := compacted(t, "folded in 1 approval file; the baseline has 1 finding, 1 fewer than before\n"); got != "  \"lib:One:govet/unusedresult\": 1\n" {
		t.Errorf("snapshots:\n%s", got)
	}
	git(t, "add", "-A")
	git(t, "commit", "-q", "-m", "compact")
	git(t, "merge", "-q", "--no-edit", "add")
	wantRun(t, "merged", 0, "0 findings (2 in the baseline not shown)\n")
	compacted(t, "folded in 1 approval file; the baseline has 2 findings, 0 fewer than before\n")
}

// git does not take the directory of the approvals for renamed when one large
// file of it becomes the snapshot of one package.
func TestBaselineCompactIsNoRenamedDirectory(t *testing.T) {
	changedRepo(t)
	src := "package lib\n\nimport \"errors\"\n\nfunc Load() {}\n"
	for i := range 40 {
		src += fmt.Sprintf("\nfunc F%d() {\n\terrors.New(\"a\")\n}\n", i)
	}
	put(t, map[string]string{"lib/lib.go": src})
	record(t, 0, "recorded 40 findings in FILE\n")
	commitAll(t)
	git(t, "switch", "-q", "-c", "add")
	put(t, map[string]string{"lib/new.go": "package lib\n\nimport \"errors\"\n\nfunc New() {\n\terrors.New(\"a\")\n}\n"})
	record(t, 0, "recorded 1 finding in FILE\n")
	commitAll(t)
	git(t, "switch", "-q", "feature")
	compacted(t, "folded in 1 approval file; the baseline has 40 findings, 0 fewer than before\n")
	commitAll(t)
	git(t, "merge", "-q", "--no-edit", "add")
	wantRun(t, "merged", 0, "0 findings (41 in the baseline not shown)\n")
}

func TestBaselineCompactThatFails(t *testing.T) {
	module(t, map[string]string{"go.mod": goMod, "a.go": removeA, ".golyze/approvals/1.yaml": "violations: 3\n"})
	if code, stdout, stderr := run("baseline", "compact"); code != 2 || stdout != "" || !strings.Contains(stderr, "1.yaml: ") {
		t.Errorf("unreadable: exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	put(t, map[string]string{".golyze/approvals/1.yaml": "violations:\n  \".:A:govet/unusedresult\": 3\n", "golyze.yaml": "rules: { no/such: error }\n"})
	before := tree(t)
	if code, stdout, stderr := run("baseline", "compact"); code != 2 || stdout != "" || !strings.Contains(stderr, "no/such") || !maps.Equal(tree(t), before) {
		t.Errorf("configuration: exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	if code, _, stderr := run("baseline", "compact", "./..."); code != 2 || !strings.Contains(stderr, "usage: golyze baseline compact") {
		t.Errorf("with a target: exit %d, stderr %q", code, stderr)
	}
	t.Chdir(t.TempDir())
	if code, _, stderr := run("baseline", "compact"); code != 2 || !strings.Contains(stderr, "there is no go.mod") {
		t.Errorf("without a module: exit %d, stderr %q", code, stderr)
	}
}
