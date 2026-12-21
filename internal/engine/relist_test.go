package engine

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/wadackel/golyze/internal/cache"
	"github.com/wadackel/golyze/internal/config"
	"github.com/wadackel/golyze/internal/load"
)

// TestListingReuse checks that a content-only edit reuses the previous go
// list output, that edits which change the listing do not, and that both
// give the issues of a run without a cache.
func TestListingReuse(t *testing.T) {
	dir := t.TempDir()
	writeTree(t, dir, map[string]string{
		"go.mod":      "module example.com/m\n\ngo 1.27\n",
		"golyze.yaml": "extends: [golyze:recommended]\n",
		"a/a.go":      "package a\n\nimport \"os\"\n\nfunc F() { os.Remove(\"x\") }\n",
		"b/b.go":      "package b\n\nimport \"example.com/m/a\"\n\nfunc G() { a.F() }\n",
		"e/e.go":      "package e\n\nimport _ \"embed\"\n\n//go:embed data.txt\nvar D string\n",
		"e/f.go":      "package e\n\nfunc F() int { return 1 }\n",
		"e/data.txt":  "data\n",
		"e/other.txt": "other\n",
	})
	cache := t.TempDir()
	run := func(cacheDir string) (issues []string, log string) {
		t.Helper()
		cfg, err := config.Load(filepath.Join(dir, "golyze.yaml"), Presets)
		if err != nil {
			t.Fatal(err)
		}
		var buf bytes.Buffer
		res, err := Run(Options{Dir: dir, Patterns: []string{"./..."}, Config: cfg, CacheDir: cacheDir, Log: &buf})
		if err != nil {
			t.Fatal(err)
		}
		for _, is := range res.Issues {
			issues = append(issues, fmt.Sprintf("%s %s %s", is.Pos, is.Rule, is.Text))
		}
		slices.Sort(issues)
		return issues, buf.String()
	}
	run(cache)
	for _, tc := range []struct {
		name  string
		files map[string]string
		reuse bool
		// rename saves the files as editors and agents do: a temporary
		// file renamed over each.
		rename bool
	}{
		{"body edit", map[string]string{"a/a.go": "package a\n\nimport \"os\"\n\nfunc F() { os.Remove(\"x\"); os.Chdir(\"y\") }\n"}, true, false},
		{"body edit saved by rename", map[string]string{"a/a.go": "package a\n\nimport \"os\"\n\nfunc F() { os.Remove(\"x\"); os.Chdir(\"z\") }\n"}, true, true},
		{"backup file left beside", map[string]string{"a/a.go~": "package a\n"}, false, false},
		{"new import", map[string]string{"a/a.go": "package a\n\nimport (\n\t\"os\"\n\t\"strings\"\n)\n\nfunc F() { os.Remove(strings.ToLower(\"x\")) }\n"}, false, false},
		{"import moved between files", map[string]string{"a/a.go": "package a\n\nimport \"os\"\n\nfunc F() { os.Remove(\"x\") }\n", "a/b.go": "package a\n"}, false, false},
		{"new file with a build constraint", map[string]string{"a/c.go": "// Header.\n\n//go:build !never\n\npackage a\n\nfunc H() {}\n"}, false, false},
		{"body edit under a build constraint", map[string]string{"a/c.go": "// Header.\n\n//go:build !never\n\npackage a\n\nfunc H() { _ = 1 }\n"}, true, false},
		{"header comment edit", map[string]string{"a/c.go": "// Header, edited.\n\n//go:build !never\n\npackage a\n\nfunc H() { _ = 1 }\n"}, false, false},
		{"constraint edit", map[string]string{"a/c.go": "// Header, edited.\n\n//go:build !other\n\npackage a\n\nfunc H() { _ = 1 }\n"}, false, false},
		{"constraint dropped", map[string]string{"a/c.go": "package a\n\nfunc H() { _ = 1 }\n"}, true, false},
		{"build constraint", map[string]string{"a/b.go": "//go:build ignore\n\npackage a\n"}, false, false},
		{"package rename", map[string]string{"a/b.go": "package c\n"}, false, false},
		{"body edit beside an embed", map[string]string{"e/f.go": "package e\n\nfunc F() int { return 2 }\n"}, true, true},
		{"embed pattern edited", map[string]string{"e/e.go": "package e\n\nimport _ \"embed\"\n\n//go:embed other.txt\nvar D string\n"}, false, false},
		{"embed line added", map[string]string{"e/f.go": "package e\n\nimport _ \"embed\"\n\n//go:embed data.txt\nvar G string\n\nfunc F() int { return 2 }\n"}, false, false},
		{"embed line dropped", map[string]string{"e/f.go": "package e\n\nimport _ \"embed\"\n\nvar G string\n\nfunc F() int { return 2 }\n"}, false, false},
	} {
		if tc.rename {
			for name, content := range tc.files {
				writeTree(t, dir, map[string]string{name + ".tmp": content})
				if err := os.Rename(filepath.Join(dir, name+".tmp"), filepath.Join(dir, name)); err != nil {
					t.Fatal(err)
				}
			}
		} else {
			writeTree(t, dir, tc.files)
		}
		got, log := run(cache)
		if reused := strings.Contains(log, "reused the package listing"); reused != tc.reuse {
			t.Errorf("%s: reused = %v, want %v\n%s", tc.name, reused, tc.reuse, log)
		}
		want, _ := run("")
		if !slices.Equal(got, want) {
			t.Errorf("%s: issues %q, want %q", tc.name, got, want)
		}
	}
}

// TestSourceHash checks that a package's key changes with the content of
// every kind of file it lists, and with which file holds which content.
func TestSourceHash(t *testing.T) {
	dir := t.TempDir()
	base := map[string]string{
		"go.mod":         "module example.com/m\n\ngo 1.27\n",
		"a.go":           "package a\n\nfunc A() {}\n",
		"b.go":           "package a\n\nfunc B() {}\n",
		"c_plan9.go":     "package a\n\nfunc C() {}\n",
		"asm_arm64.s":    "TEXT ·D(SB),0,$0\n",
		"data/embed.txt": "x\n",
	}
	writeTree(t, dir, base)
	abs := func(names ...string) []string {
		out := make([]string, len(names))
		for i, n := range names {
			out[i] = filepath.Join(dir, n)
		}
		return out
	}
	p := &load.Package{ID: "example.com/m", Dir: dir, Sources: abs("a.go", "b.go"), OtherFiles: abs("asm_arm64.s"),
		Ignored: abs("c_plan9.go"), Embed: abs("data/embed.txt"), Module: &load.Module{Path: "example.com/m", Dir: dir, Main: true}}
	g := &load.Graph{GoEnv: map[string]string{}}
	key := func(f *files) cache.Key {
		t.Helper()
		k, ok := sourceHash(p, g, f)
		if !ok {
			t.Fatal("sourceHash failed")
		}
		return k
	}
	k0 := key(newFiles(nil))
	if k := key(newFiles(nil)); k != k0 {
		t.Fatal("the key of unchanged files changed")
	}
	for _, tc := range []struct {
		name  string
		files map[string]string
	}{
		{"source edited", map[string]string{"b.go": "package a\n\nfunc B() { _ = 1 }\n"}},
		{"sources swapped", map[string]string{"a.go": base["b.go"], "b.go": base["a.go"]}},
		{"ignored file edited", map[string]string{"c_plan9.go": "package a\n\nfunc C() { _ = 1 }\n"}},
		{"other file edited", map[string]string{"asm_arm64.s": "TEXT ·E(SB),0,$0\n"}},
		{"embedded file edited", map[string]string{"data/embed.txt": "y\n"}},
		{"go.mod edited", map[string]string{"go.mod": "module example.com/m\n\ngo 1.26\n"}},
	} {
		writeTree(t, dir, tc.files)
		if key(newFiles(nil)) == k0 {
			t.Errorf("%s: key unchanged", tc.name)
		}
		writeTree(t, dir, base)
	}

	// Packages that share files and hash them together, as a package and
	// its test variant do, get the key of a run that hashes them alone.
	f := newFiles(nil)
	keys := make([]cache.Key, 8)
	var wg sync.WaitGroup
	for i := range keys {
		wg.Go(func() { keys[i], _ = sourceHash(p, g, f) })
	}
	wg.Wait()
	for i, k := range keys {
		if k != k0 {
			t.Errorf("concurrent hash %d differs", i)
		}
	}

	// The previous run's hash stands for a file only while its size and
	// modification time are as recorded.
	prev := &manifest{Written: time.Now().Add(time.Hour).UnixNano(), Files: f.stamps()}
	if len(prev.Files) != len(base) {
		t.Fatalf("recorded %d stamps, want %d", len(prev.Files), len(base))
	}
	if k := key(newFiles(prev)); k != k0 {
		t.Error("the key from the previous run's stamps differs")
	}
	old := time.Now().Add(-time.Hour)
	for _, name := range []string{"a.go", "b.go"} {
		if err := os.Chtimes(filepath.Join(dir, name), old, old); err != nil {
			t.Fatal(err)
		}
	}
	f = newFiles(nil)
	k1 := key(f)
	prev = &manifest{Written: time.Now().UnixNano(), Files: f.stamps()}
	writeTree(t, dir, map[string]string{"a.go": "package a\n\nfunc X() {}\n"}) // same size
	if key(newFiles(prev)) == k1 {
		t.Error("an edit that keeps the size kept the key")
	}
}

// TestEditInvalidates checks that edits like the bench's edit-append and
// edit-shift, and one that keeps the file's size, give the issues of a run
// without a cache.
func TestEditInvalidates(t *testing.T) {
	dir := t.TempDir()
	src := "package a\n\nimport \"os\"\n\nfunc F() {\n\tos.Remove(\"x\")\n}\n\nfunc G() {\n\tos.Chdir(\"y\")\n}\n"
	writeTree(t, dir, map[string]string{
		"go.mod":       "module example.com/m\n\ngo 1.27\n",
		"golyze.yaml":  "extends: [golyze:recommended]\n",
		"a/a.go":       src,
		"a/a_test.go":  "package a\n\nimport \"testing\"\n\nfunc TestF(t *testing.T) { F() }\n",
		"a/b_plan9.go": "package a\n",
		"b/b.go":       "package b\n\nimport \"example.com/m/a\"\n\nfunc H() { a.F() }\n",
	})
	cacheDir := t.TempDir()
	run := func(cacheDir string) (issues []string, log string) {
		t.Helper()
		cfg, err := config.Load(filepath.Join(dir, "golyze.yaml"), Presets)
		if err != nil {
			t.Fatal(err)
		}
		var buf bytes.Buffer
		res, err := Run(Options{Dir: dir, Patterns: []string{"./..."}, Config: cfg, CacheDir: cacheDir, Log: &buf})
		if err != nil {
			t.Fatal(err)
		}
		for _, is := range res.Issues {
			issues = append(issues, fmt.Sprintf("%s %s %s", is.Pos, is.Rule, is.Text))
		}
		slices.Sort(issues)
		return issues, buf.String()
	}
	if first, _ := run(cacheDir); len(first) == 0 {
		t.Fatal("no issues to compare")
	}
	for _, tc := range []struct{ name, src string }{
		{"edit-append", src + "// appended\n"},
		{"edit-shift", strings.Replace(src, "func G", "// inserted\n\nfunc G", 1)},
		{"same size", strings.Replace(src, "\"y\"", "\"z\"", 1)},
		{"back to the original", src},
	} {
		writeTree(t, dir, map[string]string{"a/a.go": tc.src})
		got, log := run(cacheDir)
		want, _ := run("")
		if !slices.Equal(got, want) {
			t.Errorf("%s: issues %q, want %q\n%s", tc.name, got, want, log)
		}
		if strings.Contains(log, "no change since the last run") {
			t.Errorf("%s: served the previous run's result", tc.name)
		}
	}
}
