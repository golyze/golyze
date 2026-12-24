package engine

import (
	"path/filepath"
	"testing"

	"github.com/golyze/golyze/internal/config"
)

// TestShadowAcrossFiles checks a finding that depends on a test file coming
// after the file it tests: shadow reports the inner limit only while the
// outer one is in use, and its last use is in the test. contextcheck also
// analyzes m/p without its tests, as the dependency of m/q, and one worker
// does that first.
func TestShadowAcrossFiles(t *testing.T) {
	dir := t.TempDir()
	writeTree(t, dir, map[string]string{
		"go.mod":        "module m\n\ngo 1.27\n",
		"golyze.yaml":   "rules:\n  govet/shadow: error\n  contextcheck/non-inherited-context: error\n",
		"p/p.go":        "package p\n\nvar limit = 1\n\nfunc F() int {\n\tlimit := 2\n\treturn limit\n}\n",
		"p/use_test.go": "package p\n\nfunc use() int { return limit }\n",
		"q/q.go":        "package q\n\nimport \"m/p\"\n\nfunc G() int { return p.F() }\n",
	})
	cfg, err := config.Load(filepath.Join(dir, "golyze.yaml"), Presets)
	if err != nil {
		t.Fatal(err)
	}
	res, err := Run(Options{Dir: dir, Patterns: []string{"./..."}, Config: cfg, CacheDir: t.TempDir(), Procs: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Issues) != 1 || res.Issues[0].Rule != "govet/shadow" {
		t.Errorf("got %v, want one finding of govet/shadow", res.Issues)
	}
}

// TestShadowWithAnEditedFile checks that a file whose text a fix changed
// keeps its place among the files of the package: the last use of the outer
// limit is in it, ahead of the inner one.
func TestShadowWithAnEditedFile(t *testing.T) {
	dir := t.TempDir()
	const use = "package p\n\nfunc Use() int { return limit }\n"
	writeTree(t, dir, map[string]string{
		"go.mod":      "module m\n\ngo 1.27\n",
		"golyze.yaml": "rules:\n  govet/shadow: error\n",
		"a.go":        "package p\n\nvar limit = 1\n",
		"b.go":        use,
		"c.go":        "package p\n\nfunc F() int {\n\tlimit := 2\n\treturn limit\n}\n",
	})
	cfg, err := config.Load(filepath.Join(dir, "golyze.yaml"), Presets)
	if err != nil {
		t.Fatal(err)
	}
	for _, edited := range []map[string][]byte{nil, {filepath.Join(dir, "b.go"): []byte(use + "\n// Fixed.\n")}} {
		res, err := Run(Options{Dir: dir, Patterns: []string{"./..."}, Config: cfg, Edited: edited})
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Issues) != 0 {
			t.Errorf("with %d edited files: got %v, want no finding", len(edited), res.Issues)
		}
	}
}
