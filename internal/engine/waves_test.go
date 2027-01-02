package engine

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/mod/sumdb/dirhash"
	"golang.org/x/tools/go/analysis"

	"github.com/golyze/golyze/internal/cachetest"
	"github.com/golyze/golyze/internal/rulescan"
)

// TestCertainMissesJoinAWave changes a type that packages refer to that also import each
// other. All of them are computed at once, and none that may keep its entry.
func TestCertainMissesJoinAWave(t *testing.T) {
	dir := t.TempDir()
	lib := "package lib\n\ntype S struct{ A int }\n\ntype Other int\n"
	writeTree(t, dir, map[string]string{
		"go.mod":       "module example.com/m\n\ngo 1.27\n",
		".golyze.yaml": "rules:\n  staticcheck/SA4017: error\n",
		"lib/lib.go":   lib,
		"a/a.go":       "package a\n\nimport \"example.com/m/lib\"\n\nfunc A() { var s lib.S; _ = s }\n",
		"b/b.go":       "package b\n\nimport (\n\t\"example.com/m/a\"\n\t\"example.com/m/lib\"\n)\n\nfunc B(lib.S) { a.A() }\n",
		"c/c.go":       "package c\n\nimport (\n\t\"example.com/m/b\"\n\t\"example.com/m/lib\"\n)\n\nfunc C() { b.B(lib.S{}) }\n",
		// It can keep its entry, and so can what imports it.
		"d/d.go": "package d\n\nimport \"example.com/m/a\"\n\nfunc D() { a.A() }\n",
		"e/e.go": "package e\n\nimport (\n\t\"example.com/m/d\"\n\t\"example.com/m/lib\"\n)\n\nfunc E(lib.Other) { d.D() }\n",
	})
	cache, run := t.TempDir(), loggedRun(t, dir)
	run(cache)
	writeTree(t, dir, map[string]string{"lib/lib.go": strings.Replace(lib, "A int", "A, B int", 1)})
	_, log := cachetest.Check(t, "", cache, run)
	if n := computed(log); n != 4 {
		t.Errorf("computed %d packages, want lib, a, b and c", n)
	}
	if strings.Contains(log, "wave 3:") || !strings.Contains(log, "wave 2: computed 3 packages") {
		t.Errorf("a, b and c are not computed together:\n%s", log)
	}
}

// TestReferencesOfTestsAlone has a package that is checked for its importer, with the
// references of its tests: they are to a package that its own imports hold no types of.
func TestReferencesOfTestsAlone(t *testing.T) {
	dir := t.TempDir()
	p := "package p\n\nimport \"example.com/m/mid\"\n\nfunc P() int { return mid.F() }\n"
	q := "package q\n\ntype T struct{ N int }\n\nfunc New() *T { return &T{} }\n"
	writeTree(t, dir, map[string]string{
		"go.mod":       "module example.com/m\n\ngo 1.27\n",
		".golyze.yaml": "rules:\n  staticcheck/SA4006: error\n",
		"q/q.go":       q,
		"mid/mid.go":   "package mid\n\nimport \"example.com/m/q\"\n\nfunc F() int { return q.New().N }\n",
		"p/p.go":       p,
		"p/p_test.go": `package p

import (
	"testing"

	"example.com/m/q"
)

func TestP(t *testing.T) {
	if P() != q.New().N {
		t.Fatal("P")
	}
}
`,
		"r/r.go": "package r\n\nimport \"example.com/m/p\"\n\nfunc R() int { return p.P() }\n",
	})
	cache, run := t.TempDir(), loggedRun(t, dir)
	run(cache)
	writeTree(t, dir, map[string]string{"p/p.go": p + "\nfunc Q() {}\n"})
	_, log := cachetest.Check(t, "after an edit of p", cache, run)
	if strings.Contains(log, "not found in the graph") {
		t.Errorf("the entry of p can never hold:\n%s", log)
	}
	writeTree(t, dir, map[string]string{"q/q.go": q + "\ntype U int\n"})
	_, log = cachetest.Check(t, "with a type in q that nothing refers to", cache, run)
	if n := computed(log); n != 1 {
		t.Errorf("computed %d packages, want q alone:\n%s", n, log)
	}
}

// TestNewVersionTakesOneWave has go.mod name another version of a module that others in the
// module cache import, one behind the other. What they have to do with the change is known
// before any of them is computed, so all are in one wave.
func TestNewVersionTakesOneWave(t *testing.T) {
	const goMod = "module example.com/m\n\ngo 1.27\n\nrequire (\n\texample.com/leaf v1.0.0\n\texample.com/mid v1.0.0\n\texample.com/top v1.0.0\n)\n"
	root := t.TempDir()
	modcache := filepath.Join(root, "modcache")
	for _, v := range []string{"v1.0.0", "v1.1.0"} {
		intoModuleCache(t, modcache, "leaf", v, "type T int\n\n// "+v+"\nfunc Get() T { return 0 }\n")
	}
	intoModuleCache(t, modcache, "mid", "v1.0.0", "import \"example.com/leaf\"\n\nfunc Get() leaf.T { return leaf.Get() }\n")
	intoModuleCache(t, modcache, "top", "v1.0.0", "import \"example.com/mid\"\n\nvar Get = mid.Get\n")
	t.Setenv("GOMODCACHE", modcache)
	t.Setenv("GOFLAGS", "-mod=mod")
	t.Setenv("GOPROXY", "off")
	t.Setenv("GOSUMDB", "off")
	dir := filepath.Join(root, "m")
	for name, tc := range map[string]struct {
		rules   string
		follows rulescan.Follows
		want    int
	}{
		// c refers to nothing that changed.
		"built-in rules": {want: 5},
		// It can find the changed package through a.
		"a rule that follows imports": {"  local/none: error\n", rulescan.Follows{Imports: true}, 6},
	} {
		t.Run(name, func(t *testing.T) {
			if tc.rules != "" {
				GoRules, IsWorker = []*analysis.Analyzer{identRule("none", "none", func(*analysis.Pass) bool { return true })}, true
				GoRulesFollow = tc.follows
				t.Cleanup(func() { GoRules, GoRulesFollow, IsWorker = nil, rulescan.Follows{}, false })
			}
			writeTree(t, dir, map[string]string{
				"go.mod":       goMod,
				".golyze.yaml": "rules:\n  staticcheck/SA4017: error\n" + tc.rules,
				"a/a.go":       "package a\n\nimport \"example.com/top\"\n\nfunc A() { _ = top.Get() }\n",
				"b/b.go":       "package b\n\nimport (\n\t\"example.com/leaf\"\n\t\"example.com/m/a\"\n)\n\nfunc B() leaf.T { a.A(); return leaf.Get() }\n",
				"c/c.go":       "package c\n\nimport \"example.com/m/a\"\n\nfunc C() { a.A() }\n",
			})
			cache, run := t.TempDir(), loggedRun(t, dir)
			run(cache)
			writeTree(t, dir, map[string]string{"go.mod": strings.Replace(goMod, "leaf v1.0.0", "leaf v1.1.0", 1)})
			_, log := cachetest.Check(t, "with another version", cache, run)
			if !strings.Contains(log, fmt.Sprintf("wave 1: computed %d packages", tc.want)) || strings.Contains(log, "wave 2:") {
				t.Errorf("not %d packages in one wave:\n%s", tc.want, log)
			}
			writeTree(t, dir, map[string]string{"go.mod": goMod})
			if _, log = cachetest.Check(t, "with the first version again", cache, run); strings.Contains(log, "wave 1:") {
				t.Errorf("the entries of the first version are not used:\n%s", log)
			}
		})
	}
}

// TestNewVersionBelowBody changes the version of a module that another one refers to only in
// the body of a function. What is found in a depends on that body, and in d too, through two
// packages of the main module.
func TestNewVersionBelowBody(t *testing.T) {
	root := t.TempDir()
	modcache := filepath.Join(root, "modcache")
	intoModuleCache(t, modcache, "leaf", "v1.0.0", "import \"os\"\n\nfunc Stop() { os.Exit(1) }\n")
	intoModuleCache(t, modcache, "leaf", "v1.1.0", "func Stop() {}\n")
	intoModuleCache(t, modcache, "mid", "v1.0.0", "import \"example.com/leaf\"\n\nfunc Stop() { leaf.Stop() }\n")
	t.Setenv("GOMODCACHE", modcache)
	t.Setenv("GOFLAGS", "-mod=mod")
	t.Setenv("GOPROXY", "off")
	t.Setenv("GOSUMDB", "off")
	dir := filepath.Join(root, "m")
	caller := func(name, path, pkg string) string {
		return fmt.Sprintf("package %s\n\nimport (\n\t\"context\"\n\n\t\"%s\"\n)\n\nfunc F(ctx context.Context) {\n\tctx, cancel := context.WithCancel(ctx)\n\tif ctx == nil {\n\t\tcancel()\n\t}\n\t%s.Stop()\n}\n", name, path, pkg)
	}
	writeTree(t, dir, map[string]string{
		".golyze.yaml": "rules:\n  govet/lostcancel: error\n",
		"a/a.go":       caller("a", "example.com/mid", "mid"),
		"b/b.go":       "package b\n\nimport \"example.com/m/c\"\n\nfunc Stop() { c.Stop() }\n",
		"c/c.go":       "package c\n\nimport \"example.com/mid\"\n\nfunc Stop() { mid.Stop() }\n",
		"d/d.go":       caller("d", "example.com/m/b", "b"),
	})
	cache, run := t.TempDir(), loggedRun(t, dir)
	for _, v := range []string{"v1.0.0", "v1.1.0", "v1.0.0"} {
		writeTree(t, dir, map[string]string{"go.mod": "module example.com/m\n\ngo 1.27\n\nrequire (\n\texample.com/leaf " + v + "\n\texample.com/mid v1.0.0\n)\n"})
		found, _ := cachetest.Check(t, "with leaf "+v, cache, run)
		want := 0
		if v == "v1.1.0" {
			want = 4 // two in each of a and d
		}
		if len(found) != want {
			t.Errorf("with leaf %s: found %v, want %d", v, found, want)
		}
	}
}

// intoModuleCache writes a version of example.com/name as go keeps it once downloaded.
func intoModuleCache(t *testing.T, modcache, name, version, src string) {
	t.Helper()
	at := "example.com/" + name + "@" + version
	goMod := "module example.com/" + name + "\n\ngo 1.27\n"
	writeTree(t, filepath.Join(modcache, at), map[string]string{"go.mod": goMod, name + ".go": "package " + name + "\n\n" + src})
	sum, err := dirhash.HashDir(filepath.Join(modcache, at), at, dirhash.Hash1)
	if err != nil {
		t.Fatal(err)
	}
	download := "cache/download/example.com/" + name + "/@v/" + version
	writeTree(t, modcache, map[string]string{download + ".mod": goMod, download + ".info": `{"Version":"` + version + `"}`, download + ".ziphash": sum})
}
