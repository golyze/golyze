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
				code, stdout, stderr := run("run", "--changed=HEAD")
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
