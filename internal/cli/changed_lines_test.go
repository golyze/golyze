package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"

	"golang.org/x/tools/go/analysis"

	"github.com/golyze/golyze/internal/engine"
	"github.com/golyze/golyze/internal/report"
)

func TestRunChangedListsAddedSuppressions(t *testing.T) {
	changedRepo(t)
	const kept = "package lib\n\nimport \"errors\"\n\nfunc Old() {\n\terrors.New(\"a\") //golyze:ignore govet/unusedresult why\n}\n\nfunc Load() {}\n"
	put(t, map[string]string{"lib/lib.go": kept})
	git(t, "commit", "-q", "-a", "-m", "old suppression")
	wantChanged(t, 0, "0 new since HEAD (0 existing not shown)\n", "--new=HEAD")

	// A comment that moved with its code, also to another file, is not new.
	put(t, map[string]string{
		"lib/lib.go":   "package lib\n\nfunc Load() {}\n",
		"lib/moved.go": "package lib\n\nimport \"errors\"\n\nfunc Old() {\n\terrors.New(\"a\") //golyze:ignore govet/unusedresult why\n}\n",
	})
	wantChanged(t, 0, "0 new since HEAD (0 existing not shown)\n", "--new=HEAD")
	const summary = "0 new since origin/main (0 existing not shown)\n"
	git(t, "reset", "-q", "origin/main")
	put(t, map[string]string{"lib/moved.go": "package lib\n\nimport \"errors\"\n\nfunc Old() {\n\terrors.New(\"a\")\n}\n"})
	wantChanged(t, 0, "0 new since origin/main (1 existing not shown)\n")

	// A comment that hides its finding leaves none to show. One for an analyzer is
	// listed as well, also when no such rule is there to go by it.
	put(t, map[string]string{"lib/moved.go": "package lib\n\nimport \"errors\"\n\nfunc Old() {\n\terrors.New(\"a\") //golyze:ignore govet/unusedresult why\n\t//golyze:ignore govet/unusedresult it is fine\n\terrors.New(\"b\")\n\terrors.New(\"c\") // #nosec G104\n\t//golyze:ignore\n}\n"})
	code, stdout, stderr := run("run", "--new")
	for _, want := range []string{
		"new suppression: lib/moved.go:6: //golyze:ignore govet/unusedresult why\n",
		"new suppression: lib/moved.go:7: //golyze:ignore govet/unusedresult it is fine\n",
		"new suppression: lib/moved.go:9: // #nosec G104 (a suppression comment of gosec)\n",
	} {
		if !strings.Contains(stdout, want) {
			t.Errorf("missing %q in %q", want, stdout)
		}
	}
	// The comment without a rule suppresses nothing, and is a finding.
	if code != 1 || strings.Count(stdout, "new suppression:") != 3 || !strings.Contains(stdout, "golyze/invalid-suppression") {
		t.Errorf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	put(t, map[string]string{"lib/moved.go": "package lib\n\nimport \"errors\"\n\nfunc Old() {\n\terrors.New(\"a\") //golyze:ignore govet/unusedresult why\n}\n"})
	wantChanged(t, 0, "new suppression: lib/moved.go:6: //golyze:ignore govet/unusedresult why\n"+summary)
	// Targets narrow the comments too.
	wantChanged(t, 0, "0 new since origin/main (0 existing not shown)\n", "./app")
	t.Chdir("lib")
	wantChanged(t, 0, "new suppression: moved.go:6: //golyze:ignore govet/unusedresult why\n"+summary)
}

// A comment that stays in a file outside the targets does not stand for the
// same one added inside them.
func TestRunChangedListsASuppressionLikeOneElsewhere(t *testing.T) {
	changedRepo(t)
	const src = "package lib\n\nimport \"errors\"\n\nfunc Old() {\n\terrors.New(\"a\") //golyze:ignore govet/unusedresult why\n}\n"
	put(t, map[string]string{"lib/lib.go": src})
	commitAll(t)
	put(t, map[string]string{
		"lib/lib.go": src + "\nfunc Load() {}\n",
		"app/new.go": strings.Replace(src, "package lib", "package app", 1),
	})
	wantSinceHead(t, 0, "new suppression: app/new.go:6: //golyze:ignore govet/unusedresult why\n0 new since HEAD (0 existing not shown)\n", "./app")
}

// A comment above one statement that is moved above a function hides more.
func TestRunChangedListsAWidenedSuppression(t *testing.T) {
	changedRepo(t)
	const head = "package lib\n\nimport \"errors\"\n\nfunc Load() {}\n\n"
	put(t, map[string]string{"lib/lib.go": head + "func Old() {\n\t//golyze:ignore govet/unusedresult why\n\terrors.New(\"a\")\n}\n"})
	commitAll(t)
	put(t, map[string]string{"lib/lib.go": head + "func Old() {\n\t_ = errors.New(\"a\")\n}\n\n//golyze:ignore govet/unusedresult why\nfunc Big() {\n\t_ = errors.New(\"b\")\n}\n"})
	wantSinceHead(t, 0, "new suppression: lib/lib.go:11: //golyze:ignore govet/unusedresult why\n0 new since HEAD (0 existing not shown)\n")
}

// A comment of golangci-lint hides nothing, so an added one is no suppression but
// a finding. Its message names the findings under it, and an old one stays old
// when those change.
func TestRunChangedReportsForeignSuppressions(t *testing.T) {
	changedRepo(t)
	const src = "package lib\n\nimport \"errors\"\n\nfunc Old() {\n\terrors.New(\"a\") //nolint\n}\n"
	put(t, map[string]string{"lib/lib.go": src + "\nfunc Load() {}\n"})
	commitAll(t)
	put(t, map[string]string{"lib/lib.go": strings.Replace(src, "errors.New", "_ = errors.New", 1) + "\nfunc Load() {}\n"})
	if _, stdout, _ := run("run"); !strings.Contains(stdout, "that it is for; remove it if the repository runs") {
		t.Fatalf("the message is as before:\n%s", stdout)
	}
	wantSinceHead(t, 0, "0 new since HEAD (1 existing not shown)\n")

	put(t, map[string]string{"lib/lib.go": src + "\nfunc Load() {\n\terrors.New(\"b\") //nolint:govet\n\terrors.New(\"c\") //nolint:errcheck\n}\n"})
	wantSinceHead(t, 1, "lib/lib.go:10 govet/unusedresult\nlib/lib.go:10 golyze/foreign-suppression\n"+
		"lib/lib.go:11 govet/unusedresult\nlib/lib.go:11 golyze/foreign-suppression\n4 new since HEAD (2 existing not shown)\n")

	// One that goes does not stand for another above other code.
	put(t, map[string]string{"lib/lib.go": strings.Replace(src, " //nolint", "", 1) + "\n//nolint\nfunc Load() {}\n"})
	wantSinceHead(t, 1, "lib/lib.go:9 golyze/foreign-suppression\n1 new since HEAD (1 existing not shown)\n")
	put(t, map[string]string{"lib/lib.go": strings.Replace(src, "func Old", "func Load() {}\n\nfunc Old", 1)})
	wantSinceHead(t, 0, "0 new since HEAD (2 existing not shown)\n")
}

// They are read without types, so a package that did not type-check hides no
// added one. One that did not parse has none to compare with.
func TestRunChangedReportsForeignSuppressionsOfUntypedPackages(t *testing.T) {
	changedRepo(t)
	const old = "package p\n\nvar A = 1 //nolint\n"
	put(t, map[string]string{"typed/a.go": old, "typed/t.go": "package p\n\nvar X int = \"s\"\n", "syntax/a.go": old, "syntax/t.go": "// Code generated by x. DO NOT EDIT.\n\npackage p\n\nfunc {\n"})
	commitAll(t)
	const added = "package p\n\nvar X = 1 //nolint\n"
	put(t, map[string]string{"typed/t.go": added, "syntax/t.go": added})
	wantSinceHead(t, 1, "typed/t.go:3 golyze/foreign-suppression\n"+
		"not compared: syntax (does not type-check at HEAD)\nnot compared: typed (does not type-check at HEAD)\n1 new since HEAD (2 existing not shown)\n")
}

// Only the files of the package that did not type-check are left out: not
// those of the package its external test is about, nor of one that a file of
// a broken package moved to.
func TestRunChangedComparesTheRestOfAPackage(t *testing.T) {
	changedRepo(t)
	const moving = "import \"errors\"\n\nfunc U() {\n\terrors.New(\"u\")\n}\n\nfunc V() {}\n\nfunc W() {}\n"
	put(t, map[string]string{
		"lib/x_test.go": "package lib_test\n\nvar X int = \"s\"\n",
		"typed/t.go":    "package typed\n\nvar X int = \"s\"\n",
		"typed/u.go":    "package typed\n\n" + moving,
	})
	commitAll(t)
	put(t, map[string]string{"lib/new.go": "package lib\n\nimport \"errors\"\n\nfunc New() {\n\terrors.New(\"c\")\n}\n"})
	if err := os.Rename("typed/u.go", "app/u.go"); err != nil {
		t.Fatal(err)
	}
	put(t, map[string]string{
		"app/u.go":   "package app\n\n" + moving,
		"app/new.go": "package app\n\nimport \"errors\"\n\nfunc New() {\n\terrors.New(\"d\")\n}\n",
	})
	code, stdout, stderr := run("run", "--new=HEAD")
	// A package that only received a file is not named as one that failed.
	if strings.Contains(stdout, "not compared: app") || !strings.Contains(stdout, "not compared: typed (") || strings.Contains(stdout, "app/u.go") {
		t.Errorf("stdout %q", stdout)
	}
	if code != 1 || !strings.Contains(stdout, "lib/new.go:6") || !strings.Contains(stdout, "app/new.go:6") {
		t.Errorf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
}

// A directory pattern stops at another module of the workspace, also for the
// files that the build leaves out.
func TestRunChangedPatternStopsAtANestedModule(t *testing.T) {
	changedRepo(t)
	put(t, map[string]string{
		"go.work":    "go 1.25\n\nuse (\n\t.\n\t./sub\n)\n",
		"sub/go.mod": "module example.com/sub\n\ngo 1.25\n",
		"sub/s.go":   "package sub\n",
	})
	commitAll(t)
	put(t, map[string]string{"sub/x_plan9.go": "package sub\n"})
	const none = "0 new since HEAD (1 existing not shown)\n"
	wantSinceHead(t, 0, none, "./...")
	const line = "not checked: sub/x_plan9.go (excluded by its build constraints)\n0 new since HEAD (0 existing not shown)\n"
	wantSinceHead(t, 0, line, "./sub/...")
	wantSinceHead(t, 0, line, "example.com/sub")
}

// An ignored file moves with its package, which git does not tell.
func TestRunChangedNamesAMovedPackageWithIgnoredFiles(t *testing.T) {
	changedRepo(t)
	const rest = "func A() {}\n\nfunc B() {}\n\nfunc C() {}\n"
	put(t, map[string]string{"typed/t.go": "package typed\n\nvar X int = \"s\"\n\n" + rest})
	commitAll(t)
	put(t, map[string]string{"typed/x.gen.go": "package typed\n\nimport \"errors\"\n\nfunc G() {\n\terrors.New(\"g\")\n}\n"})
	if err := os.Rename("typed", "renamed"); err != nil {
		t.Fatal(err)
	}
	put(t, map[string]string{"renamed/t.go": "package typed\n\nvar X int = 1\n\n" + rest})
	wantSinceHead(t, 0, "not compared: renamed (does not type-check at HEAD)\n0 new since HEAD (1 existing not shown)\n")
}

func TestRunChangedNamesTheBrokenPackageOfANamedFile(t *testing.T) {
	changedRepo(t)
	put(t, map[string]string{"typed/b.go": "package typed\n\nvar X int = \"s\"\n"})
	commitAll(t)
	put(t, map[string]string{"typed/a.go": "package typed\n\nimport \"errors\"\n\nfunc A() {\n\terrors.New(\"a\")\n}\n"})
	wantSinceHead(t, 0, "not compared: typed (does not type-check at HEAD)\n0 new since HEAD (1 existing not shown)\n", "typed/a.go")
}

// A comment that hides its whole file hides other code in another one.
func TestRunChangedListsAMovedWholeFileSuppression(t *testing.T) {
	changedRepo(t)
	put(t, map[string]string{"lib/a.go": "//golyze:ignore-file govet/unusedresult why\npackage lib\n", "lib/b.go": "package lib\n"})
	commitAll(t)
	put(t, map[string]string{"lib/a.go": "package lib\n", "lib/b.go": "//golyze:ignore-file govet/unusedresult why\npackage lib\n"})
	wantSinceHead(t, 0, "new suppression: lib/b.go:1: //golyze:ignore-file govet/unusedresult why\n0 new since HEAD (1 existing not shown)\n")
}

func TestRunChangedNamesFilesOutsideTheBuild(t *testing.T) {
	changedRepo(t)
	put(t, map[string]string{
		"lib/old_test.go":          "//go:build integration\n\npackage lib\n",
		"e2e/e2e_test.go":          "//go:build integration\n\npackage e2e\n",
		"lib/lib_plan9.go":         "package lib\n",
		"lib/testdata/broken.go":   "//go:build integration\n\npackage testdata\n",
		"lib/_skipped.go":          "package lib\n",
		"vendor/x/x.go":            "//go:build integration\n\npackage x\n",
		"gen/gen.go":               "// Code generated by x. DO NOT EDIT.\n\n//go:build integration\n\npackage gen\n",
		"other/go.mod":             "module example.com/other\n\ngo 1.25\n",
		"other/o.go":               "//go:build integration\n\npackage other\n",
		".golyze.yaml":             "ignores:\n  - ignored/**\nrules:\n  govet/unusedresult: error\n",
		"ignored/ignored_plan9.go": "package ignored\n",
	})
	line := func(name string) string {
		return "not checked: " + name + " (excluded by its build constraints)\n"
	}
	const summary = "0 new since origin/main (1 existing not shown)\n"
	const none = "0 new since origin/main (0 existing not shown)\n"
	all := line("e2e/e2e_test.go") + line("lib/lib_plan9.go") + line("lib/old_test.go")
	wantChanged(t, 0, all+summary)
	wantChanged(t, 0, line("lib/lib_plan9.go")+line("lib/old_test.go")+summary, "./lib")
	wantChanged(t, 0, line("e2e/e2e_test.go")+none, "example.com/m/app", "e2e/e2e_test.go")
	wantChanged(t, 0, none, "./app")
	t.Setenv("GOFLAGS", "-tags=integration")
	wantChanged(t, 0, line("lib/lib_plan9.go")+summary)
}

func TestRunChangedDoesNotCompareWhatDidNotTypeCheck(t *testing.T) {
	changedRepo(t)
	const violation = "import \"errors\"\n\nfunc Old() {\n\terrors.New(\"a\")\n}\n"
	put(t, map[string]string{
		"broken/b.go": "package broken\n\n" + violation + "\nfunc F() {\n",
		"user/u.go":   "package user\n\nimport (\n\t\"errors\"\n\n\t\"example.com/m/broken\"\n)\n\nfunc G() {\n\tbroken.Old()\n\terrors.New(\"b\")\n}\n",
		"typed/t.go":  "package typed\n\n" + violation + "\nvar X int = \"s\"\n",
	})
	git(t, "add", "-A")
	git(t, "commit", "-q", "-m", "broken")
	put(t, map[string]string{
		"broken/b.go": "package broken\n\n" + violation,
		"typed/t.go":  "package typed\n\n" + violation,
		"app/new.go":  "package app\n\nimport \"errors\"\n\nfunc New() {\n\terrors.New(\"c\")\n}\n",
	})
	line := func(name string) string {
		return "not compared: " + name + " (does not type-check at HEAD)\n"
	}
	want := "app/new.go:6 govet/unusedresult\n" + line("broken") + line("typed") + line("user") + "1 new since HEAD (1 existing not shown)\n"
	wantChanged(t, 1, want, "--new=HEAD")
	wantChanged(t, 1, want, "--new=HEAD") // from the cache
	wantChanged(t, 0, line("typed")+"0 new since HEAD (0 existing not shown)\n", "--new=HEAD", "./typed")

	// A package that moved is named where it is now.
	if err := os.Rename("typed", "renamed"); err != nil {
		t.Fatal(err)
	}
	wantChanged(t, 0, line("renamed")+"0 new since HEAD (0 existing not shown)\n", "--new=HEAD", "./renamed")
}

func TestRunChangedJSON(t *testing.T) {
	changedRepo(t)
	put(t, map[string]string{
		"lib/lib.go":       strings.Replace(oldViolation, "func Load() {}", "func Load() {}\n\nfunc New() {\n\terrors.New(\"b\") //golyze:ignore govet/unusedresult why\n}", 1),
		"lib/lib_plan9.go": "package lib\n",
		"bad/b.go":         "package bad\n\nvar X int = \"s\"\n",
	})
	git(t, "add", "-A")
	git(t, "commit", "-q", "-m", "bad")
	put(t, map[string]string{"lib/lib_plan9.go": "package lib\n\nvar Y int\n"})
	code, stdout, stderr := run("run", "--new", "--format", "json")
	var got struct {
		Issues []struct{ Rule string }
		report.Changes
	}
	if err := json.Unmarshal([]byte(stdout), &got); err != nil {
		t.Fatalf("%v: %q, stderr %q", err, stdout, stderr)
	}
	if code != 1 || len(got.Issues) != 1 || got.Reference.Name != "origin/main" || len(got.Reference.Commit) != 40 || got.Existing != 1 {
		t.Errorf("exit %d, %s", code, stdout)
	}
	if len(got.NewSuppressions) != 1 || got.NewSuppressions[0].Text != "//golyze:ignore govet/unusedresult why" || got.NewSuppressions[0].Pos.Line != 12 {
		t.Errorf("suppressions: %+v", got.NewSuppressions)
	}
	if len(got.NotChecked) != 1 || !strings.HasSuffix(got.NotChecked[0].Filename, "lib_plan9.go") {
		t.Errorf("not checked: %+v", got.NotChecked)
	}
	if len(got.NotCompared) != 0 || !strings.Contains(stdout, `"NotCompared":[]`) {
		t.Errorf("not compared: %s", stdout)
	}
	if _, stdout, _ := run("run", "--format", "json"); strings.Contains(stdout, "Reference") {
		t.Errorf("without --new: %s", stdout)
	}
}

// An edited comment of another tool stays old while it names no more linters and
// the code at it is the same.
func TestRunChangedForeignSuppressionThatWasEdited(t *testing.T) {
	const old = "0 new since HEAD (2 existing not shown)\n"
	added := func(line int) string {
		return fmt.Sprintf("a/a.go:%d golyze/foreign-suppression\n1 new since HEAD (1 existing not shown)\n", line)
	}
	for name, test := range map[string]struct {
		before, after string // the body of a function
		code          int
		want          string
	}{
		"fewer linters":           {before: "x := 2 //nolint:errcheck,gosec", after: "x := 2 //nolint:errcheck", want: old},
		"fewer than all":          {before: "x := 2 //nolint", after: "x := 2 //nolint:errcheck", want: old},
		"another reason":          {before: "x := 2 //nolint:errcheck", after: "x := 2 //nolint:errcheck // why", want: old},
		"above the code":          {before: "//nolint:errcheck,gosec\nx := 2", after: "//nolint:errcheck\nx := 2", want: old},
		"fewer checks":            {before: "//lint:ignore SA1019,SA4006 why\nx := 2", after: "//lint:ignore SA1019 why\nx := 2", want: old},
		"more linters":            {before: "x := 2 //nolint:errcheck", after: "x := 2 //nolint:errcheck,gosec", code: 1, want: added(4)},
		"another linter":          {before: "x := 2 //nolint:errcheck", after: "x := 2 //nolint:gosec", code: 1, want: added(4)},
		"at other code":           {before: "x := 2 //nolint\nx++", after: "x := 2\nx++ //nolint:errcheck", code: 1, want: added(5)},
		"above other code":        {before: "//nolint\nx := 2\nx++", after: "x := 2\n//nolint:errcheck\nx++", code: 1, want: added(5)},
		"at code that is now two": {before: "x := 2\nx++ //nolint", after: "x := 2\nx++ //nolint:errcheck\nx++ //nolint:errcheck", code: 1, want: "a/a.go:6 golyze/foreign-suppression\n1 new since HEAD (2 existing not shown)\n"},
	} {
		t.Run(name, func(t *testing.T) {
			changedRepo(t)
			in := func(body string) map[string]string {
				return map[string]string{"a/a.go": "package a\n\nfunc F() int {\n" + body + "\nreturn x\n}\n"}
			}
			put(t, in(test.before))
			commitAll(t)
			put(t, in(test.after))
			wantSinceHead(t, test.code, test.want)
		})
	}
}

// A comment of another tool that does not cover its file moves with the code
// below it, also over empty lines. Without code there, another file's comment
// is not taken for it.
func TestRunChangedForeignSuppressionThatMoved(t *testing.T) {
	const comment = "//nolint:errcheck"
	const branches = "\tif a {\n\t\tprintln(1)\n\t" + comment + "\n\t} else if b {\n\t\tprintln(2)\n\t}\n"
	for name, test := range map[string]struct {
		before, after map[string]string
		code          int
		want          string
	}{
		"with its function": {
			before: map[string]string{"a/a.go": "package a\n\n" + comment + "\n\nfunc F() {}\n", "a/b.go": "package a\n"},
			after:  map[string]string{"a/a.go": "package a\n", "a/b.go": "package a\n\n" + comment + "\n\nfunc F() {}\n"},
			want:   "0 new since HEAD (2 existing not shown)\n",
		},
		"removed, and one added above another function": {
			before: map[string]string{"a/a.go": "package a\n\n" + comment + "\n\nfunc F() {}\n", "a/b.go": "package a\n"},
			after:  map[string]string{"a/a.go": "package a\n", "a/b.go": "package a\n\n" + comment + "\n\nfunc G() int { return 1 }\n"},
			code:   1,
			want:   "a/b.go:3 golyze/foreign-suppression\n1 new since HEAD (1 existing not shown)\n",
		},
		"at the end of a file": {
			before: map[string]string{"a/a.go": "package a\n\n" + comment + "\n", "a/b.go": "package a\n"},
			after:  map[string]string{"a/a.go": "package a\n", "a/b.go": "package a\n\n" + comment + "\n"},
			code:   1,
			want:   "a/b.go:3 golyze/foreign-suppression\n1 new since HEAD (1 existing not shown)\n",
		},
		"at the end of a block": {
			before: map[string]string{"a/a.go": "package a\n\nfunc F() {\n\t" + comment + "\n}\n", "a/b.go": "package a\n\nfunc G() {\n}\n"},
			after:  map[string]string{"a/a.go": "package a\n\nfunc F() {\n}\n", "a/b.go": "package a\n\nfunc G() {\n\t" + comment + "\n}\n"},
			code:   1,
			want:   "a/b.go:4 golyze/foreign-suppression\n1 new since HEAD (1 existing not shown)\n",
		},
		"above an else, into another declaration": {
			before: map[string]string{"a/a.go": "package a\n\nfunc F(a, b bool) {\n" + branches + "}\n", "a/b.go": "package a\n\nfunc G(a, b bool) {\n\tprintln()\n}\n"},
			after:  map[string]string{"a/a.go": "package a\n\nfunc F(a, b bool) {\n\tprintln(a, b)\n}\n", "a/b.go": "package a\n\nfunc G(a, b bool) {\n\tprintln()\n" + branches + "}\n"},
			want:   "0 new since HEAD (2 existing not shown)\n",
		},
		"above the package clause": {
			before: map[string]string{"a/a.go": comment + "\n\npackage a\n", "a/b.go": "package a\n"},
			after:  map[string]string{"a/a.go": "package a\n", "a/b.go": comment + "\n\npackage a\n"},
			code:   1,
			want:   "a/b.go:1 golyze/foreign-suppression\n1 new since HEAD (1 existing not shown)\n",
		},
	} {
		t.Run(name, func(t *testing.T) {
			changedRepo(t)
			put(t, test.before)
			commitAll(t)
			put(t, test.after)
			wantSinceHead(t, test.code, test.want)
		})
	}
}

// A comment that an analyzer reads by itself is listed whatever the configuration says of
// golyze/foreign-suppression, and moves with its code.
func TestRunChangedListsCommentsForAnalyzers(t *testing.T) {
	const exhaustive = "\t//exhaustive:ignore\n\tswitch x {\n\t}\n"
	in := func(body string) string { return "package a\n\nfunc F(x int) {\n" + body + "}\n" }
	const none = "0 new since HEAD (0 existing not shown)\n"
	for name, test := range map[string]struct {
		config        string // instead of the rule at error
		before, after map[string]string
		want          string
	}{
		"each of them": {
			before: map[string]string{"a/a.go": in("")},
			after:  map[string]string{"a/a.go": in(exhaustive + "\tprint(x) // #nosec G104 -- why\n\tprint(x) //permit:print\n\tprint(x) // +checklocksignore\n")},
			want: "new suppression: a/a.go:4: //exhaustive:ignore (a suppression comment of exhaustive)\n" +
				"new suppression: a/a.go:7: // #nosec G104 -- why (a suppression comment of gosec)\n" +
				"new suppression: a/a.go:8: //permit:print (a suppression comment of forbidigo)\n" +
				"new suppression: a/a.go:9: // +checklocksignore (a suppression comment of checklocks)\n" + none,
		},
		"allowed": {
			config: "{ level: error, options: { allow: [nolint, lint] } }",
			before: map[string]string{"a/a.go": in("")},
			after:  map[string]string{"a/a.go": in("\t//lint:ignore SA1019,nilerr why\n\tprint(x) //nolint:gosec\n")},
			want:   "new suppression: a/a.go:4: //lint:ignore SA1019,nilerr why (a suppression comment of nilerr)\n" + none,
		},
		"off": {
			config: "off",
			before: map[string]string{"a/a.go": in("")},
			after:  map[string]string{"a/a.go": in("\tprint(x) // #nosec\n\tprint(x) //nolint\n")},
			want:   "new suppression: a/a.go:4: // #nosec (a suppression comment of gosec)\n" + none,
		},
		"moved in its file": {
			before: map[string]string{"a/a.go": in("\tprint(x) // #nosec\n" + exhaustive + "\tprint(1)\n")},
			after:  map[string]string{"a/a.go": in("\tprint(1)\n" + exhaustive + "\tprint(x) // #nosec\n")},
			want:   none,
		},
		"moved to another file": {
			before: map[string]string{"a/a.go": in(exhaustive + "\tprint(x) // #nosec\n"), "a/b.go": "package a\n"},
			after:  map[string]string{"a/a.go": "package a\n", "a/b.go": in(exhaustive + "\tprint(x) // #nosec\n")},
			want:   none,
		},
		"moved to other code": {
			before: map[string]string{"a/a.go": in(exhaustive + "\tprint(x)\n")},
			after:  map[string]string{"a/a.go": in("\tswitch x {\n\t}\n\t//exhaustive:ignore\n\tprint(x)\n")},
			want:   "new suppression: a/a.go:6: //exhaustive:ignore (a suppression comment of exhaustive)\n" + none,
		},
	} {
		t.Run(name, func(t *testing.T) {
			changedRepo(t)
			put(t, map[string]string{"lib/lib.go": "package lib\n\nfunc Load() {}\n"})
			if test.config != "" {
				put(t, map[string]string{".golyze.yaml": dropped + "  golyze/foreign-suppression: " + test.config + "\n"})
			}
			put(t, test.before)
			commitAll(t)
			put(t, test.after)
			wantSinceHead(t, 0, test.want)
		})
	}
}

// golangci-lint and contextcheck both read a //nolint:contextcheck, so it depends on the
// rules of the repository which of them it is for.
func TestRunChangedListsANolintThatARuleReads(t *testing.T) {
	changedRepo(t)
	put(t, map[string]string{"lib/lib.go": "package lib\n\nfunc Load() {}\n"})
	commitAll(t)
	put(t, map[string]string{"lib/lib.go": "package lib\n\nfunc Load() {} //nolint:contextcheck\n"})
	wantSinceHead(t, 1, "lib/lib.go:3 golyze/foreign-suppression\n1 new since HEAD (0 existing not shown)\n")

	engine.IsWorker, engine.GoRules = true, []*analysis.Analyzer{{Name: "contextcheck", Doc: "contextcheck", Run: func(*analysis.Pass) (any, error) { return nil, nil }}}
	t.Cleanup(func() { engine.IsWorker, engine.GoRules = false, nil })
	put(t, map[string]string{".golyze.yaml": dropped + "  golyze/foreign-suppression: error\n  local/contextcheck: error\n"})
	wantSinceHead(t, 0, "new suppression: lib/lib.go:3: //nolint:contextcheck (a suppression comment of contextcheck)\n0 new since HEAD (0 existing not shown)\n")
	_, stdout, _ := run("run", "--new=HEAD", "--format", "json")
	var got struct{ report.Changes }
	if err := json.Unmarshal([]byte(stdout), &got); err != nil || len(got.NewSuppressions) != 1 || strings.Join(got.NewSuppressions[0].Of, " ") != "contextcheck" {
		t.Errorf("%v: %s", err, stdout)
	}
}
