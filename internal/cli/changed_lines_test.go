package cli

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/golyze/golyze/internal/report"
)

func TestRunChangedListsAddedSuppressions(t *testing.T) {
	changedRepo(t)
	const kept = "package lib\n\nimport \"os\"\n\nfunc Old() {\n\tos.Remove(\"a\") //golyze:ignore errcheck/unchecked-error\n}\n\nfunc Load() {}\n"
	put(t, map[string]string{"lib/lib.go": kept})
	git(t, "commit", "-q", "-a", "-m", "old suppression")
	wantChanged(t, 0, "0 new since HEAD (0 existing not shown)\n", "--changed=HEAD")

	// A comment that moved with its code, also to another file, is not new.
	put(t, map[string]string{
		"lib/lib.go":   "package lib\n\nfunc Load() {}\n",
		"lib/moved.go": "package lib\n\nimport \"os\"\n\nfunc Old() {\n\tos.Remove(\"a\") //golyze:ignore errcheck/unchecked-error\n}\n",
	})
	wantChanged(t, 0, "0 new since HEAD (0 existing not shown)\n", "--changed=HEAD")
	const summary = "0 new since origin/main (0 existing not shown)\n"
	git(t, "reset", "-q", "origin/main")
	put(t, map[string]string{"lib/moved.go": "package lib\n\nimport \"os\"\n\nfunc Old() {\n\tos.Remove(\"a\")\n}\n"})
	wantChanged(t, 0, "0 new since origin/main (1 existing not shown)\n")

	// A comment that hides its finding leaves none to show. The one of another
	// tool is a finding instead.
	put(t, map[string]string{"lib/moved.go": "package lib\n\nimport \"os\"\n\nfunc Old() {\n\tos.Remove(\"a\") //golyze:ignore errcheck/unchecked-error\n\t//golyze:ignore errcheck/unchecked-error it is fine\n\tos.Remove(\"b\")\n\tos.Remove(\"c\") // #nosec G104\n\t//golyze:ignore\n}\n"})
	code, stdout, stderr := run("run", "--changed")
	for _, want := range []string{
		"new suppression: lib/moved.go:6: //golyze:ignore errcheck/unchecked-error\n",
		"new suppression: lib/moved.go:7: //golyze:ignore errcheck/unchecked-error it is fine\n",
		"golyze does not honor #nosec; write //golyze:ignore <rule> <reason> (golyze/foreign-suppression)\n",
	} {
		if !strings.Contains(stdout, want) {
			t.Errorf("missing %q in %q", want, stdout)
		}
	}
	// The comment without a rule suppresses nothing, and is a finding.
	if code != 1 || strings.Count(stdout, "new suppression:") != 2 || !strings.Contains(stdout, "golyze/invalid-suppression") {
		t.Errorf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	put(t, map[string]string{"lib/moved.go": "package lib\n\nimport \"os\"\n\nfunc Old() {\n\tos.Remove(\"a\") //golyze:ignore errcheck/unchecked-error\n}\n"})
	wantChanged(t, 0, "new suppression: lib/moved.go:6: //golyze:ignore errcheck/unchecked-error\n"+summary)
	// Targets narrow the comments too.
	wantChanged(t, 0, "0 new since origin/main (0 existing not shown)\n", "./app")
	t.Chdir("lib")
	wantChanged(t, 0, "new suppression: moved.go:6: //golyze:ignore errcheck/unchecked-error\n"+summary)
}

// Migrating makes no old finding new, but for those about its own comments.
func TestRunChangedAfterMigrating(t *testing.T) {
	changedRepo(t)
	const yml = "version: \"2\"\nlinters:\n  default: none\n  enable: [errcheck]\n"
	put(t, map[string]string{
		".golangci.yml": yml,
		"lib/moved.go":  "package lib\n\nimport \"os\"\n\n//nolint:errcheck // cleaning up\nfunc Moved() {\n\tos.Remove(\"a\")\n}\n\nfunc None() {} //nolint:errcheck // nothing\n",
	})
	commitAll(t)
	const listed = "new suppression: lib/moved.go:6: //golyze:ignore errcheck/unchecked-error cleaning up\n" +
		"new suppression: lib/moved.go:9: //golyze:ignore errcheck/unchecked-error nothing\n"
	migrate := func() {
		t.Helper()
		if code, _, stderr := run("migrate", "golangci-lint"); code != 0 {
			t.Fatalf("migrate: exit %d, stderr %q", code, stderr)
		}
	}
	migrate()
	wantSinceHead(t, 0, listed+"0 new since HEAD (1 existing not shown)\n")

	git(t, "checkout", "-q", "HEAD", "--", ".")
	if err := os.Remove("golyze.yaml"); err != nil {
		t.Fatal(err)
	}
	put(t, map[string]string{".golangci.yml": strings.Replace(yml, "errcheck]", "errcheck, nolintlint]", 1)})
	migrate()
	wantSinceHead(t, 1, "lib/moved.go:9 golyze/unused-suppression\n"+listed+"1 new since HEAD (1 existing not shown)\n")
}

// A comment that stays in a file outside the targets does not stand for the
// same one added inside them.
func TestRunChangedListsASuppressionLikeOneElsewhere(t *testing.T) {
	changedRepo(t)
	const src = "package lib\n\nimport \"os\"\n\nfunc Old() {\n\tos.Remove(\"a\") //golyze:ignore errcheck/unchecked-error\n}\n"
	put(t, map[string]string{"lib/lib.go": src})
	commitAll(t)
	put(t, map[string]string{
		"lib/lib.go": src + "\nfunc Load() {}\n",
		"app/new.go": strings.Replace(src, "package lib", "package app", 1),
	})
	wantSinceHead(t, 0, "new suppression: app/new.go:6: //golyze:ignore errcheck/unchecked-error\n0 new since HEAD (0 existing not shown)\n", "./app")
}

// A comment above one statement that is moved above a function hides more.
func TestRunChangedListsAWidenedSuppression(t *testing.T) {
	changedRepo(t)
	const head = "package lib\n\nimport \"os\"\n\nfunc Load() {}\n\n"
	put(t, map[string]string{"lib/lib.go": head + "func Old() {\n\t//golyze:ignore errcheck/unchecked-error\n\tos.Remove(\"a\")\n}\n"})
	commitAll(t)
	put(t, map[string]string{"lib/lib.go": head + "func Old() {\n\t_ = os.Remove(\"a\")\n}\n\n//golyze:ignore errcheck/unchecked-error\nfunc Big() {\n\t_ = os.Remove(\"b\")\n}\n"})
	wantSinceHead(t, 0, "new suppression: lib/lib.go:11: //golyze:ignore errcheck/unchecked-error\n0 new since HEAD (0 existing not shown)\n")
}

// A comment of another tool hides nothing, so an added one is no suppression but
// a finding. Its message names the findings under it, and an old one stays old
// when those change.
func TestRunChangedReportsForeignSuppressions(t *testing.T) {
	changedRepo(t)
	const src = "package lib\n\nimport \"os\"\n\nfunc Old() {\n\tos.Remove(\"a\") //nolint\n}\n"
	put(t, map[string]string{"lib/lib.go": src + "\nfunc Load() {}\n"})
	commitAll(t)
	put(t, map[string]string{"lib/lib.go": strings.Replace(src, "os.Remove", "_ = os.Remove", 1) + "\nfunc Load() {}\n"})
	if _, stdout, _ := run("run"); !strings.Contains(stdout, "write //golyze:ignore <rule> <reason>") {
		t.Fatalf("the message is as before:\n%s", stdout)
	}
	wantSinceHead(t, 0, "0 new since HEAD (1 existing not shown)\n")

	put(t, map[string]string{"lib/lib.go": src + "\nfunc Load() {\n\tos.Remove(\"b\") //nolint:errcheck\n\tos.Remove(\"c\") // #nosec G104\n}\n"})
	wantSinceHead(t, 1, "lib/lib.go:10 errcheck/unchecked-error\nlib/lib.go:10 golyze/foreign-suppression\n"+
		"lib/lib.go:11 errcheck/unchecked-error\nlib/lib.go:11 golyze/foreign-suppression\n4 new since HEAD (2 existing not shown)\n")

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
	const added = "package p\n\nvar X = 1 // #nosec\n"
	put(t, map[string]string{"typed/t.go": added, "syntax/t.go": added})
	wantSinceHead(t, 1, "typed/t.go:3 golyze/foreign-suppression\n"+
		"not compared: syntax (does not type-check at HEAD)\nnot compared: typed (does not type-check at HEAD)\n1 new since HEAD (2 existing not shown)\n")
}

// Only the files of the package that did not type-check are left out: not
// those of the package its external test is about, nor of one that a file of
// a broken package moved to.
func TestRunChangedComparesTheRestOfAPackage(t *testing.T) {
	changedRepo(t)
	const moving = "import \"os\"\n\nfunc U() {\n\tos.Remove(\"u\")\n}\n\nfunc V() {}\n\nfunc W() {}\n"
	put(t, map[string]string{
		"lib/x_test.go": "package lib_test\n\nvar X int = \"s\"\n",
		"typed/t.go":    "package typed\n\nvar X int = \"s\"\n",
		"typed/u.go":    "package typed\n\n" + moving,
	})
	commitAll(t)
	put(t, map[string]string{"lib/new.go": "package lib\n\nimport \"os\"\n\nfunc New() {\n\tos.Remove(\"c\")\n}\n"})
	if err := os.Rename("typed/u.go", "app/u.go"); err != nil {
		t.Fatal(err)
	}
	put(t, map[string]string{
		"app/u.go":   "package app\n\n" + moving,
		"app/new.go": "package app\n\nimport \"os\"\n\nfunc New() {\n\tos.Remove(\"d\")\n}\n",
	})
	code, stdout, stderr := run("run", "--changed=HEAD")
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
	put(t, map[string]string{"typed/x.gen.go": "package typed\n\nimport \"os\"\n\nfunc G() {\n\tos.Remove(\"g\")\n}\n"})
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
	put(t, map[string]string{"typed/a.go": "package typed\n\nimport \"os\"\n\nfunc A() {\n\tos.Remove(\"a\")\n}\n"})
	wantSinceHead(t, 0, "not compared: typed (does not type-check at HEAD)\n0 new since HEAD (1 existing not shown)\n", "typed/a.go")
}

// A comment that hides its whole file hides other code in another one.
func TestRunChangedListsAMovedWholeFileSuppression(t *testing.T) {
	changedRepo(t)
	put(t, map[string]string{"lib/a.go": "//golyze:ignore-file errcheck/unchecked-error\npackage lib\n", "lib/b.go": "package lib\n"})
	commitAll(t)
	put(t, map[string]string{"lib/a.go": "package lib\n", "lib/b.go": "//golyze:ignore-file errcheck/unchecked-error\npackage lib\n"})
	wantSinceHead(t, 0, "new suppression: lib/b.go:1: //golyze:ignore-file errcheck/unchecked-error\n0 new since HEAD (1 existing not shown)\n")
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
		"golyze.yaml":              "ignores:\n  - ignored/**\nrules:\n  errcheck/unchecked-error: error\n",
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
	const violation = "import \"os\"\n\nfunc Old() {\n\tos.Remove(\"a\")\n}\n"
	put(t, map[string]string{
		"broken/b.go": "package broken\n\n" + violation + "\nfunc F() {\n",
		"user/u.go":   "package user\n\nimport (\n\t\"os\"\n\n\t\"example.com/m/broken\"\n)\n\nfunc G() {\n\tbroken.Old()\n\tos.Remove(\"b\")\n}\n",
		"typed/t.go":  "package typed\n\n" + violation + "\nvar X int = \"s\"\n",
	})
	git(t, "add", "-A")
	git(t, "commit", "-q", "-m", "broken")
	put(t, map[string]string{
		"broken/b.go": "package broken\n\n" + violation,
		"typed/t.go":  "package typed\n\n" + violation,
		"app/new.go":  "package app\n\nimport \"os\"\n\nfunc New() {\n\tos.Remove(\"c\")\n}\n",
	})
	line := func(name string) string {
		return "not compared: " + name + " (does not type-check at HEAD)\n"
	}
	want := "app/new.go:6 errcheck/unchecked-error\n" + line("broken") + line("typed") + line("user") + "1 new since HEAD (1 existing not shown)\n"
	wantChanged(t, 1, want, "--changed=HEAD")
	wantChanged(t, 1, want, "--changed=HEAD") // from the cache
	wantChanged(t, 0, line("typed")+"0 new since HEAD (0 existing not shown)\n", "--changed=HEAD", "./typed")

	// A package that moved is named where it is now.
	if err := os.Rename("typed", "renamed"); err != nil {
		t.Fatal(err)
	}
	wantChanged(t, 0, line("renamed")+"0 new since HEAD (0 existing not shown)\n", "--changed=HEAD", "./renamed")
}

func TestRunChangedJSON(t *testing.T) {
	changedRepo(t)
	put(t, map[string]string{
		"lib/lib.go":       strings.Replace(oldViolation, "func Load() {}", "func Load() {}\n\nfunc New() {\n\tos.Remove(\"b\") //golyze:ignore errcheck/unchecked-error\n}", 1),
		"lib/lib_plan9.go": "package lib\n",
		"bad/b.go":         "package bad\n\nvar X int = \"s\"\n",
	})
	git(t, "add", "-A")
	git(t, "commit", "-q", "-m", "bad")
	put(t, map[string]string{"lib/lib_plan9.go": "package lib\n\nvar Y int\n"})
	code, stdout, stderr := run("run", "--changed", "--format", "json")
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
	if len(got.NewSuppressions) != 1 || got.NewSuppressions[0].Text != "//golyze:ignore errcheck/unchecked-error" || got.NewSuppressions[0].Pos.Line != 12 {
		t.Errorf("suppressions: %+v", got.NewSuppressions)
	}
	if len(got.NotChecked) != 1 || !strings.HasSuffix(got.NotChecked[0].Filename, "lib_plan9.go") {
		t.Errorf("not checked: %+v", got.NotChecked)
	}
	if len(got.NotCompared) != 0 || !strings.Contains(stdout, `"NotCompared":[]`) {
		t.Errorf("not compared: %s", stdout)
	}
	if _, stdout, _ := run("run", "--format", "json"); strings.Contains(stdout, "Reference") {
		t.Errorf("without --changed: %s", stdout)
	}
}
