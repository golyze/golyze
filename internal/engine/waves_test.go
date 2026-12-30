package engine

import (
	"strings"
	"testing"

	"github.com/golyze/golyze/internal/cachetest"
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
		"p/p_test.go":  "package p\n\nimport (\n\t\"testing\"\n\n\t\"example.com/m/q\"\n)\n\nfunc TestP(t *testing.T) {\n\tif P() != q.New().N {\n\t\tt.Fatal(\"P\")\n\t}\n}\n",
		"r/r.go":       "package r\n\nimport \"example.com/m/p\"\n\nfunc R() int { return p.P() }\n",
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
