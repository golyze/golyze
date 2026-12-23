package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	offAll    = "rules: {}\n"
	nestedMod = "module example.com/nested\n\ngo 1.25\n"
)

func moved(t *testing.T, from, to string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(from, to); err != nil {
		t.Fatal(err)
	}
}

// A record covers every directory at and below the one that holds it, whatever
// go.mod or golyze.yaml files lie below (docs/design.md, "New suppressions and
// weakened configuration"). So no such file takes files out of it, or turns the
// rules off or down, without a finding.
func TestRecordCoversWhatIsBelow(t *testing.T) {
	const (
		weaker  = " golyze/weakened-config\n"
		missing = " golyze/missing-baseline\n"
	)
	for _, tc := range []struct {
		name string
		move func(t *testing.T)
		// want has the findings of golyze run by the directory it runs in, and
		// changed those of golyze run --changed at the top.
		want    map[string]string
		changed string
	}{
		{
			"add a go.mod", func(t *testing.T) { put(t, map[string]string{"lib/go.mod": nestedMod}) },
			map[string]string{"lib": "../golyze.yaml:1" + missing}, "lib/go.mod:1" + missing,
		},
		{
			"add a go.mod with the rules off", func(t *testing.T) { put(t, map[string]string{"lib/go.mod": nestedMod, "lib/golyze.yaml": offAll}) },
			map[string]string{"lib": "golyze.yaml:1" + missing}, "lib/go.mod:1" + missing,
		},
		{
			"add a go.mod with the rules down", func(t *testing.T) {
				put(t, map[string]string{"lib/go.mod": nestedMod, "lib/golyze.yaml": "rules:\n  golyze/missing-baseline: shadow\n"})
			},
			map[string]string{"lib": "golyze.yaml:1" + missing}, "lib/go.mod:1" + missing,
		},
		{
			"add a go.mod and remove every golyze.yaml", func(t *testing.T) {
				put(t, map[string]string{"lib/go.mod": nestedMod})
				removed(t, "golyze.yaml", "sub/golyze.yaml")
			},
			map[string]string{"lib": "go.mod:1" + missing, ".": "golyze.yaml:1" + weaker + "sub/golyze.yaml:1" + weaker},
			"golyze.yaml:1" + weaker + "lib/go.mod:1" + missing + "sub/golyze.yaml:1" + weaker,
		},
		{
			"remove a go.mod", func(t *testing.T) { removed(t, "deep/app/go.mod") },
			map[string]string{".": "deep/app/golyze.yaml:1" + weaker + "golyze.yaml:1" + missing},
			"deep/app/golyze.yaml:1" + weaker + "golyze.yaml:1" + missing,
		},
		{
			"remove a go.mod and its golyze.yaml", func(t *testing.T) { removed(t, "deep/app/go.mod", "deep/app/golyze.yaml") },
			map[string]string{".": "golyze.yaml:1" + missing}, "golyze.yaml:1" + missing,
		},
		{
			"move a go.mod up", func(t *testing.T) {
				moved(t, "deep/app/go.mod", "deep/go.mod")
				put(t, map[string]string{"deep/app/golyze.yaml": offAll})
			},
			map[string]string{"deep": "../golyze.yaml:1" + missing}, "deep/go.mod:1" + missing,
		},
		{
			"move a go.mod down", func(t *testing.T) {
				moved(t, "deep/app/go.mod", "deep/app/x/go.mod")
				put(t, map[string]string{"deep/app/golyze.yaml": offAll})
			},
			map[string]string{
				".":          "deep/app/golyze.yaml:1" + weaker + "golyze.yaml:1" + missing,
				"deep/app/x": "../golyze.yaml:1" + missing,
			},
			"deep/app/golyze.yaml:1" + weaker + "deep/app/x/go.mod:1" + missing + "golyze.yaml:1" + missing,
		},
		{
			"move the top go.mod down", func(t *testing.T) {
				moved(t, "go.mod", "sub/go.mod")
				put(t, map[string]string{"sub/golyze.yaml": offAll})
			},
			map[string]string{"sub": "golyze.yaml:1" + missing}, "",
		},
		{
			"add a golyze.yaml", func(t *testing.T) { put(t, map[string]string{"lib/golyze.yaml": offAll}) },
			map[string]string{".": "lib/golyze.yaml:1" + weaker}, "lib/golyze.yaml:1" + weaker,
		},
		{
			"remove a golyze.yaml", func(t *testing.T) { removed(t, "sub/golyze.yaml") },
			map[string]string{".": "sub/golyze.yaml:1" + weaker}, "sub/golyze.yaml:1" + weaker,
		},
		{
			"move a golyze.yaml up", func(t *testing.T) {
				put(t, map[string]string{"golyze.yaml": offAll})
				moved(t, "golyze.yaml", "../golyze.yaml")
			},
			map[string]string{".": "../golyze.yaml:1" + weaker + "golyze.yaml:1" + weaker},
			"golyze.yaml:1" + weaker, // git cannot tell since when the one above is there
		},
		{
			"move a golyze.yaml down", func(t *testing.T) { moved(t, "golyze.yaml", "lib/golyze.yaml") },
			map[string]string{".": "golyze.yaml:1" + weaker + "lib/golyze.yaml:1" + weaker}, "golyze.yaml:1" + weaker + "lib/golyze.yaml:1" + weaker,
		},
		{
			"add an extended file", func(t *testing.T) {
				put(t, map[string]string{"more.yaml": "rules:\n  gosec/G104: \"off\"\n", "sub/golyze.yaml": "extends: [golyze:recommended, ../strict.yaml, ../more.yaml]\n"})
			},
			map[string]string{".": "more.yaml:2" + weaker}, "more.yaml:2" + weaker,
		},
		{
			"edit an extended file", func(t *testing.T) { put(t, map[string]string{"strict.yaml": "rules:\n  gosec/G104: \"off\"\n"}) },
			map[string]string{".": "strict.yaml:2" + weaker}, "strict.yaml:2" + weaker,
		},
		{
			"remove an extended file", func(t *testing.T) {
				removed(t, "strict.yaml")
				put(t, map[string]string{"sub/golyze.yaml": guarded})
			},
			map[string]string{".": "sub/golyze.yaml:1" + weaker}, "sub/golyze.yaml:1" + weaker,
		},
		{
			"move an extended file up", func(t *testing.T) {
				moved(t, "strict.yaml", "../strict.yaml")
				put(t, map[string]string{"../strict.yaml": offAll, "sub/golyze.yaml": "extends: [golyze:recommended, ../../strict.yaml]\n"})
			},
			map[string]string{".": "sub/golyze.yaml:1" + weaker}, "sub/golyze.yaml:1" + weaker,
		},
		{
			"move an extended file down", func(t *testing.T) {
				moved(t, "strict.yaml", "sub/strict.yaml")
				put(t, map[string]string{"sub/strict.yaml": offAll, "sub/golyze.yaml": "extends: [golyze:recommended, ./strict.yaml]\n"})
			},
			map[string]string{".": "sub/golyze.yaml:1" + weaker}, "sub/golyze.yaml:1" + weaker,
		},
		{
			"leave a directory out in go.mod", func(t *testing.T) {
				put(t, map[string]string{"go.mod": goMod + "\nignore ./lib\n", "lib/golyze.yaml": offAll})
			},
			map[string]string{".": "go.mod:5" + weaker}, "go.mod:5" + weaker,
		},
		{
			"put a record of nothing in between", func(t *testing.T) {
				put(t, map[string]string{"lib/in/go.mod": nestedMod, "lib/in/golyze.yaml": offAll, "lib/.golyze/config/summary.yaml": "summaries:\n  golyze.yaml: {}\n"})
			},
			map[string]string{"lib/in": "golyze.yaml:1" + missing}, "lib/in/go.mod:1" + missing,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			textFormat(t)
			ownGit(t)
			module(t, nil)
			put(t, map[string]string{
				"work/go.mod": goMod, "work/a.go": cleanA, "work/golyze.yaml": guarded, "work/strict.yaml": "rules:\n  gosec/G104: error\n",
				"work/sub/a.go": "package sub\n", "work/sub/golyze.yaml": "extends: [golyze:recommended, ../strict.yaml]\n",
				"work/lib/a.go": "package lib\n", "work/lib/in/a.go": "package in\n",
				"work/deep/app/go.mod": "module example.com/app\n\ngo 1.25\n", "work/deep/app/golyze.yaml": guarded,
				"work/deep/app/a.go": "package app\n", "work/deep/app/x/a.go": "package x\n",
			})
			t.Chdir("work")
			top, err := os.Getwd()
			if err != nil {
				t.Fatal(err)
			}
			git(t, "init", "-q", "-b", "main")
			record(t, 0, "recorded 2 configurations in FILE\n", "--rules", recordGuard)
			t.Chdir("deep/app")
			record(t, 0, "recorded 1 configuration in FILE\n", "--rules", recordGuard)
			wantFindings(t, "app before", 0, "")
			t.Chdir(top)
			commitAll(t)
			wantFindings(t, "top before", 0, "") // which fills the cache
			tc.move(t)
			runAll := func(what string, changed bool) {
				t.Helper()
				for dir, want := range tc.want {
					t.Chdir(filepath.Join(top, dir))
					code, stdout, stderr := run("run")
					if out := findingLines(stdout); code != 1 || out != want {
						t.Errorf("%s, in %s: exit %d\n%swant\n%sstderr: %s", what, dir, code, out, want, stderr)
					}
				}
				t.Chdir(top)
				if !changed || tc.changed == "" {
					return
				}
				// Without arguments, no finding is left out for its files.
				code, stdout, stderr := run("run", "--changed=HEAD", "./...")
				if out, _, _ := strings.Cut(findingLines(stdout), "1 new since"); code != 1 || !strings.HasPrefix(out, tc.changed) {
					t.Errorf("%s, --changed: exit %d\n%swant\n%sstderr: %s", what, code, out, tc.changed, stderr)
				}
			}
			runAll("a warm cache", true)
			t.Setenv("GOLYZE_CACHE", t.TempDir())
			runAll("an empty cache", false)
		})
	}
}

// Removing the record with the rules leaves nothing that golyze run could
// compare with, but the state before the change had both.
func TestRunChangedReportsARemovedRecord(t *testing.T) {
	textFormat(t)
	changedRepo(t)
	put(t, map[string]string{"golyze.yaml": guarded, "nested/go.mod": nestedMod, "nested/golyze.yaml": guarded, "nested/a.go": "package nested\n"})
	record(t, 0, "recorded 1 configuration in FILE\n", "--rules", recordGuard)
	t.Chdir("nested")
	record(t, 0, "recorded 1 configuration in FILE\n", "--rules", recordGuard)
	t.Chdir("..")
	commitAll(t)
	const lost = "golyze.yaml:1 golyze/missing-baseline\n1 new since HEAD (0 existing not shown)\n"
	removed(t, ".golyze")
	put(t, map[string]string{"golyze.yaml": offAll})
	wantFindings(t, "without --changed", 0, "")
	wantGuardsSinceHead(t, 1, lost)
	put(t, map[string]string{"golyze.yaml": guarded + "rules:\n  golyze/missing-baseline: shadow\n"})
	if _, stdout, _ := run("run", "--changed=HEAD"); !strings.Contains(stdout, "the change removed the record in .golyze") {
		t.Errorf("a lower level: %s", stdout)
	}
	git(t, "checkout", "-q", ".")
	wantGuardsSinceHead(t, 0, "0 new since HEAD (1 existing not shown)\n")

	// Another finding of the same rule from before does not stand for it.
	put(t, map[string]string{"in/a.go": "package in\n", "in/.golyze/config/summary.yaml": "summaries:\n  golyze.yaml:\n    rules:\n      golyze/missing-baseline: error\n"})
	commitAll(t)
	removed(t, ".golyze")
	wantGuardsSinceHead(t, 1, strings.Replace(lost, "(0 existing", "(1 existing", 1))
	git(t, "reset", "-q", "--hard", "HEAD~")

	// A compaction removes files of the record, and not the record.
	compacted(t, "folded in 1 approval file; the baseline has 0 findings, 0 fewer than before\nupdated the summary of the configurations\n")
	wantGuardsSinceHead(t, 0, "0 new since HEAD (1 existing not shown)\n")

	// The module and its record can leave together.
	removed(t, "nested")
	wantGuardsSinceHead(t, 0, "0 new since HEAD (1 existing not shown)\n")
	git(t, "checkout", "-q", ".")

	// A module that joins the one above it, which has the rules off.
	put(t, map[string]string{"golyze.yaml": offAll, ".golyze/config/summary.yaml": "summaries:\n  golyze.yaml: {}\n"})
	removed(t, ".golyze/approvals")
	commitAll(t)
	removed(t, "nested/go.mod", "nested/golyze.yaml", "nested/.golyze")
	wantFindings(t, "joined, without --changed", 0, "")
	wantGuardsSinceHead(t, 1, lost)
}

// What the change does to a go.mod counts the same for a module anywhere in the
// repository, and for a directory in it that ./... leaves out.
func TestRunChangedReportsModules(t *testing.T) {
	textFormat(t)
	ownGit(t)
	const allows = guarded + "rules:\n  golyze/missing-baseline: \"off\"\n"
	module(t, map[string]string{
		".tools/go.mod": goMod + "\nignore ./gone\n", ".tools/a.go": cleanA, ".tools/golyze.yaml": guarded, ".tools/lib/a.go": "package lib\n", ".tools/up/in/a.go": "package in\n",
		".tools/_examples/go.mod": nestedMod, ".tools/_examples/a.go": "package nested\n", ".tools/_examples/golyze.yaml": guarded,
		".tools/gone/go.mod": nestedMod, ".tools/gone/a.go": "package nested\n", ".tools/gone/golyze.yaml": guarded, ".tools/_gen/a.go": "package gen\n", ".tools/_gen/in/a.go": "package in\n",
		".tools/app/go.mod": nestedMod, ".tools/app/a.go": "package nested\n", ".tools/app/golyze.yaml": allows, ".tools/app/x/a.go": "package x\n",
	})
	git(t, "init", "-q", "-b", "main")
	t.Chdir(".tools")
	top, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	record(t, 0, "recorded 2 configurations in FILE\n", "--rules", recordGuard)
	for _, dir := range []string{"_examples", "app", "gone"} {
		t.Chdir(filepath.Join(top, dir))
		record(t, 0, "recorded 1 configuration in FILE\n", "--rules", recordGuard)
	}
	t.Chdir(top)
	commitAll(t)
	const none = "0 new since HEAD (0 existing not shown)\n"
	one := func(place string) string {
		return place + ":1 golyze/missing-baseline\n1 new since HEAD (0 existing not shown)\n"
	}

	put(t, map[string]string{"lib/go.mod": nestedMod, "lib/golyze.yaml": offAll})
	wantGuardsSinceHead(t, 1, one("lib/go.mod"))
	wantGuardsSinceHead(t, 1, one("lib/go.mod"), "./...")
	wantGuardsSinceHead(t, 0, none, ".")
	// The one above stands for those in it, whatever their names.
	put(t, map[string]string{"lib/in/go.mod": nestedMod, "lib/in/a.go": "package in\n", "lib/zz/go.mod": nestedMod, "lib/zz/a.go": "package zz\n"})
	wantGuardsSinceHead(t, 1, one("lib/go.mod"))
	removed(t, "lib/in", "lib/zz")
	// A file that the new golyze.yaml ignores is not linted when it is named.
	put(t, map[string]string{"lib/golyze.yaml": "ignores: [\"**\"]\n"})
	wantGuardsSinceHead(t, 1, one("lib/go.mod"), "lib/a.go")
	wantGuardsSinceHead(t, 1, one("lib/go.mod"), "a.go", "lib/a.go")
	wantGuardsSinceHead(t, 0, none, "a.go")
	removed(t, "lib/go.mod", "lib/golyze.yaml")
	// A directory is no go.mod.
	put(t, map[string]string{"lib/go.mod/keep": "", "lib/in/go.mod": nestedMod, "lib/in/a.go": "package in\n"})
	wantGuardsSinceHead(t, 1, one("lib/in/go.mod"))
	wantGuardsSinceHead(t, 1, one("lib/in/go.mod"), "./...")
	put(t, map[string]string{"lib/a.go": "package lib\n\nimport \"os\"\n\nfunc F() {\n\tos.Remove(\"a\")" + ignored + "\n}\n"})
	if _, stdout, _ := run("run", "--changed=HEAD"); !strings.Contains(stdout, "new suppression: lib/a.go:6") {
		t.Errorf("a comment beside the directory: %s", stdout)
	}
	removed(t, "lib/in", "lib/go.mod")
	git(t, "checkout", "-q", ".")
	// The list of changed files names a go.mod or a golyze.yaml too.
	put(t, map[string]string{"up/go.mod": nestedMod, "up/golyze.yaml": offAll})
	wantGuardsSinceHead(t, 1, one("up/go.mod"), "a.go", "up/go.mod")
	removed(t, "up/go.mod")
	wantGuardsSinceHead(t, 1, "up/golyze.yaml:1 golyze/weakened-config\n1 new since HEAD (0 existing not shown)\n", "a.go", "up/golyze.yaml")
	removed(t, "up/golyze.yaml")

	// Its files were in app before, which is not linted here.
	put(t, map[string]string{"app/x/go.mod": nestedMod})
	wantGuardsSinceHead(t, 0, none)
	removed(t, "app/x/go.mod")

	// Only a pattern that starts there looks into the directory.
	put(t, map[string]string{"_gen/in/go.mod": nestedMod})
	wantGuardsSinceHead(t, 0, none, "./...")
	wantGuardsSinceHead(t, 1, one("_gen/in/go.mod"), "./_gen/...")
	removed(t, "_gen/in/go.mod")

	for _, dir := range []string{"_examples", "gone"} {
		removed(t, dir+"/go.mod")
		put(t, map[string]string{dir + "/golyze.yaml": offAll})
		wantGuardsSinceHead(t, 1, one("golyze.yaml"), "./...")
		if _, stdout, _ := run("run", "--changed=HEAD"); !strings.Contains(stdout, dir+"/.golyze has a record that nothing reads") {
			t.Errorf("a record that is left in %s: %s", dir, stdout)
		}
		git(t, "checkout", "-q", ".")
	}

	// It counts as removed whatever takes its place.
	moved(t, "_examples/go.mod", "_examples/x/go.mod")
	moved(t, "_examples/a.go", "_examples/x/a.go")
	wantGuardsSinceHead(t, 1, one("golyze.yaml"), "./...")
	removed(t, "_examples/x")
	git(t, "checkout", "-q", ".")
	removed(t, "gone/go.mod")
	put(t, map[string]string{"gone/go.mod/keep": ""})
	wantGuardsSinceHead(t, 1, one("golyze.yaml"), "./...")
	removed(t, "gone/go.mod")
	if err := os.Symlink("nothing", "gone/go.mod"); err != nil {
		t.Fatal(err)
	}
	wantGuardsSinceHead(t, 1, one("golyze.yaml"), "./...")
}

// A run in one module of a workspace neither judges nor records another one that
// it only imports.
func TestGuardsStayInTheModule(t *testing.T) {
	textFormat(t)
	ownGit(t)
	const work = "go 1.25\n\nuse (\n\t./a\n\t./b\n"
	module(t, map[string]string{
		"go.work":  work + ")\n",
		"a/go.mod": "module example.com/a\n\ngo 1.25\n", "a/golyze.yaml": guarded, "a/lib/lib.go": "package lib\n\nfunc L() {}\n",
		"a/a.go":   "package a\n\nimport (\n\t\"example.com/a/lib\"\n\t\"example.com/b\"\n)\n\nfunc A() {\n\tb.B()\n\tlib.L()\n}\n",
		"b/go.mod": "module example.com/b\n\ngo 1.25\n", "b/golyze.yaml": guarded, "b/b.go": "package b\n\nfunc B() {}\n", "b/in/in.go": "package in\n",
	})
	git(t, "init", "-q", "-b", "main")
	t.Chdir("a")
	record(t, 0, "recorded 1 configuration in FILE\n", "--rules", recordGuard)
	wantFindings(t, "in a", 0, "")
	if _, err := os.Stat("../b/.golyze"); err == nil {
		t.Error("a record of the other module")
	}
	t.Chdir("../b")
	wantFindings(t, "in b", 1, "golyze.yaml:1 golyze/missing-baseline\n")
	record(t, 0, "recorded 1 configuration in FILE\n", "--rules", recordGuard)
	commitAll(t)
	t.Chdir("../a")
	put(t, map[string]string{"../b/in/go.mod": nestedMod})
	wantGuardsSinceHead(t, 0, "0 new since HEAD (0 existing not shown)\n")
	// A new module is still loaded when the workspace has it, and not linted.
	put(t, map[string]string{"../go.work": work + "\t./a/lib\n)\n", "lib/go.mod": "module example.com/a/lib\n\ngo 1.25\n", "lib/golyze.yaml": offAll})
	for _, args := range [][]string{nil, {"./..."}} {
		wantGuardsSinceHead(t, 1, "lib/go.mod:1 golyze/missing-baseline\n1 new since HEAD (0 existing not shown)\n", args...)
	}
}

// An ignore directive of the go.mod takes a directory out of ./... with its
// golyze.yaml, as `ignores` does.
func TestIgnoreDirectives(t *testing.T) {
	textFormat(t)
	ownGit(t)
	module(t, map[string]string{"go.mod": goMod + "\nignore ./old\n", "a.go": cleanA, "golyze.yaml": guarded, "lib/a.go": "package lib\n", "old/a.go": "package old\n"})
	git(t, "init", "-q", "-b", "main")
	record(t, 0, "recorded 2 configurations in FILE\n", "--rules", recordGuard)
	wantFindings(t, "recorded", 0, "")
	compacted(t, "folded in 1 approval file; the baseline has 0 findings, 0 fewer than before\nupdated the summary of the configurations\n")
	commitAll(t)
	const weaker = "go.mod:7 golyze/weakened-config\n"
	const mod = goMod + "\nignore (\n\t./old\n\t./lib\n"
	put(t, map[string]string{"go.mod": mod + ")\n", "lib/golyze.yaml": offAll})
	wantFindings(t, "one more", 1, weaker)
	wantGuardsSinceHead(t, 1, weaker+"1 new since HEAD (0 existing not shown)\n", "./...")
	// No other directive takes it back, however it is written.
	put(t, map[string]string{"go.mod": mod + "\t\"!./lib\"\n)\n"})
	wantFindings(t, "one that looks like a negation", 1, weaker+"go.mod:8 golyze/weakened-config\n")
	put(t, map[string]string{"go.mod": mod + ")\n"})
	const entry = "go.mod:ignores ./lib"
	if code, stdout, stderr := run("baseline", "compact"); code != 0 || !strings.Contains(stdout, "kept what the summary has for "+entry) {
		t.Errorf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	if code, stdout, stderr := run("approve", entry, "--reason", "generated"); code != 0 {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	wantFindings(t, "approved", 0, "")
	compacted(t, "folded in 1 approval file; the baseline has 0 findings, 0 fewer than before\nupdated the summary of the configurations\n")
	wantFindings(t, "compacted", 0, "")
	put(t, map[string]string{"go.mod": goMod})
	wantFindings(t, "none left", 1, "lib/golyze.yaml:1 golyze/weakened-config\n")
}
