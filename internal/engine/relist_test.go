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

	"golang.org/x/tools/go/analysis"

	"github.com/golyze/golyze/internal/cache"
	"github.com/golyze/golyze/internal/cachetest"
	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/load"
	"github.com/golyze/golyze/internal/rulescan"
)

// TestListingReuse checks that a content-only edit reuses the previous go
// list output, that edits which change the listing do not, and that both
// give the issues of a run on an empty cache.
func TestListingReuse(t *testing.T) {
	dir := t.TempDir()
	writeTree(t, dir, map[string]string{
		"go.mod":       "module example.com/m\n\ngo 1.27\n",
		".golyze.yaml": "extends: [golyze:recommended]\nrules:\n  staticcheck/SA4017: error\n",
		"a/a.go":       "package a\n\nimport \"strings\"\n\nfunc F() { strings.ToUpper(\"x\") }\n",
		"b/b.go":       "package b\n\nimport \"example.com/m/a\"\n\nfunc G() { a.F() }\n",
		"e/e.go":       "package e\n\nimport _ \"embed\"\n\n//go:embed data.txt\nvar D string\n",
		"e/f.go":       "package e\n\nfunc F() int { return 1 }\n",
		"e/data.txt":   "data\n",
		"e/other.txt":  "other\n",
	})
	cache := t.TempDir()
	run := func(cacheDir string) (issues []string, log string) {
		t.Helper()
		cfg, err := config.Load(filepath.Join(dir, ".golyze.yaml"), Presets)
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
		{"body edit", map[string]string{"a/a.go": "package a\n\nimport \"strings\"\n\nfunc F() { strings.ToUpper(\"x\"); strings.ToLower(\"y\") }\n"}, true, false},
		{"body edit saved by rename", map[string]string{"a/a.go": "package a\n\nimport \"strings\"\n\nfunc F() { strings.ToUpper(\"x\"); strings.ToLower(\"z\") }\n"}, true, true},
		{"backup file left beside", map[string]string{"a/a.go~": "package a\n"}, false, false},
		{"new import", map[string]string{"a/a.go": "package a\n\nimport (\n\t\"os\"\n\t\"strings\"\n)\n\nfunc F() { strings.ToLower(os.Getenv(\"x\")) }\n"}, false, false},
		{"import moved between files", map[string]string{"a/a.go": "package a\n\nimport \"strings\"\n\nfunc F() { strings.ToUpper(\"x\") }\n", "a/b.go": "package a\n"}, false, false},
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
		_, log := cachetest.Check(t, tc.name, cache, run)
		if reused := strings.Contains(log, "reused the package listing"); reused != tc.reuse {
			t.Errorf("%s: reused = %v, want %v\n%s", tc.name, reused, tc.reuse, log)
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
		k, ok := sourceHash(p, g, f, true)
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

	// The file that -modfile names.
	writeTree(t, dir, map[string]string{"alt.mod": base["go.mod"]})
	p.Module.GoMod = filepath.Join(dir, "alt.mod")
	alt := key(newFiles(nil))
	writeTree(t, dir, map[string]string{"alt.mod": base["go.mod"] + "// edited\n"})
	if key(newFiles(nil)) == alt {
		t.Error("alt.mod edited: key unchanged")
	}
	p.Module.GoMod = ""

	// Without checks that read go.mod, only the module's identity and go
	// version count.
	bare := func() cache.Key {
		k, _ := sourceHash(p, g, newFiles(nil), false)
		return k
	}
	b0 := bare()
	writeTree(t, dir, map[string]string{"go.mod": base["go.mod"] + "// edited\n"})
	if bare() != b0 {
		t.Error("go.mod edited, no check reads it: key changed")
	}
	writeTree(t, dir, base)
	module := *p.Module
	for _, edit := range []func(m *load.Module){
		func(m *load.Module) { m.Path = "example.com/n" },
		func(m *load.Module) { m.Version = "v1.0.0" },
		func(m *load.Module) { m.GoVersion = "1.21" },
	} {
		edit(p.Module)
		if bare() == b0 {
			t.Errorf("module now %+v: key unchanged", *p.Module)
		}
		*p.Module = module
	}

	// Packages that share files and hash them together, as a package and
	// its test variant do, get the key of a run that hashes them alone.
	f := newFiles(nil)
	keys := make([]cache.Key, 8)
	var wg sync.WaitGroup
	for i := range keys {
		wg.Go(func() { keys[i], _ = sourceHash(p, g, f, true) })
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
// on an empty cache.
func TestEditInvalidates(t *testing.T) {
	dir := t.TempDir()
	src := "package a\n\nimport \"strings\"\n\nfunc F() {\n\tstrings.ToUpper(\"x\")\n}\n\nfunc G() {\n\tstrings.ToLower(\"y\")\n}\n"
	writeTree(t, dir, map[string]string{
		"go.mod":       "module example.com/m\n\ngo 1.27\n",
		".golyze.yaml": "extends: [golyze:recommended]\nrules:\n  staticcheck/SA4017: error\n",
		"a/a.go":       src,
		"a/a_test.go":  "package a\n\nimport \"testing\"\n\nfunc TestF(t *testing.T) { F() }\n",
		"a/b_plan9.go": "package a\n",
		"b/b.go":       "package b\n\nimport \"example.com/m/a\"\n\nfunc H() { a.F() }\n",
	})
	cacheDir := t.TempDir()
	run := func(cacheDir string) (issues []string, log string) {
		t.Helper()
		cfg, err := config.Load(filepath.Join(dir, ".golyze.yaml"), Presets)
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
		_, log := cachetest.Check(t, tc.name, cacheDir, run)
		if strings.Contains(log, "no change since the last run") {
			t.Errorf("%s: served the previous run's result", tc.name)
		}
	}
}

// TestGoModEdit edits go.mod and checks that a run through the cache gives
// the issues of a run on an empty one, and that an edit nothing depends on
// keeps every package's result unless an enabled check may read the file.
func TestGoModEdit(t *testing.T) {
	const (
		head = "module example.com/m\n\ngo 1.27\n\nrequire example.com/d v0.0.0\n\n"
		v1   = "replace example.com/d => ./d1\n"
	)
	files := map[string]string{
		"go.mod":       head + v1,
		".golyze.yaml": "extends: [golyze:recommended]\nrules:\n  govet/loopclosure: error\n  staticcheck/SA1019: error\n",
		"d1/go.mod":    "module example.com/d\n\ngo 1.27\n",
		"d1/d.go":      "package d\n\nfunc F() {}\n",
		"d2/go.mod":    "module example.com/d\n\ngo 1.27\n",
		"d2/d.go":      "package d\n\n// F is old.\n//\n// Deprecated: no.\nfunc F() {}\n",
		"a/a.go": "package a\n\nimport \"example.com/d\"\n\nfunc A(xs []int) {\n\td.F()\n" +
			"\tfor _, x := range xs {\n\t\tgo func() { println(x) }()\n\t}\n}\n",
	}
	for _, tc := range []struct {
		name, config, goMod string
		changes, keeps      bool
	}{
		{name: "comment", goMod: head + v1 + "// edited\n", keeps: true},
		{name: "comment, with a check that reads go.mod", config: "  local/gomod: error\n", goMod: head + v1 + "// edited\n"},
		{name: "go line", goMod: strings.Replace(head, "go 1.27", "go 1.21", 1) + v1, changes: true},
		{name: "dependency", goMod: head + "replace example.com/d => ./d2\n", changes: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// A Go rule that reads files can read go.mod.
			if tc.config != "" {
				GoRules, IsWorker = []*analysis.Analyzer{identRule("gomod", "none", func(*analysis.Pass) bool { return true })}, true
				GoRulesFollow = rulescan.Follows{Files: true}
				t.Cleanup(func() { GoRules, GoRulesFollow, IsWorker = nil, rulescan.Follows{}, false })
			}
			dir := t.TempDir()
			writeTree(t, dir, files)
			writeTree(t, dir, map[string]string{".golyze.yaml": files[".golyze.yaml"] + tc.config})
			cacheDir := t.TempDir()
			run := func(cacheDir string) (issues []string, log string) {
				t.Helper()
				cfg, err := config.Load(filepath.Join(dir, ".golyze.yaml"), Presets)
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
			before, _ := run(cacheDir)
			writeTree(t, dir, map[string]string{"go.mod": tc.goMod})
			want, log := cachetest.Check(t, "edited", cacheDir, run)
			if changed := !slices.Equal(before, want); changed != tc.changes {
				t.Errorf("the edit changed the issues: %v, want %v (%q, then %q)", changed, tc.changes, before, want)
			}
			if computed := strings.Contains(log, "computed "); computed == tc.keeps {
				t.Errorf("computed packages: %v, want %v\n%s", computed, !tc.keeps, log)
			}
		})
	}
}

// TestLinkTargetAppears generates the file that a symbolic link in a package
// leads to: the directory of the link does not change then. Until that, a run
// fails that go needs the target for, and another without a change is served from
// the cache.
func TestLinkTargetAppears(t *testing.T) {
	const ignored = "import \"strings\"\n\nfunc Gen() { strings.ToUpper(\"x\") }\n"
	for _, tc := range []struct {
		name, link, to, text string
		files                map[string]string
		fails                bool
	}{
		{name: "source", fails: true, link: "m/a/gen.go", to: "../../gen/x.go", text: "package a\n\n" + ignored},
		{name: "in a directory that is missing too", fails: true, link: "m/a/gen.go", to: "../../gen/late/x.go", text: "package a\n\n" + ignored},
		{name: "test", fails: true, link: "m/a/gen_test.go", to: "../../gen/x.go", text: "package a\n\n" + ignored},
		{name: "left out by its name", link: "m/a/gen_plan9.go", to: "../../gen/x.go", text: "//go:build linux ||\n\npackage a\n"},
		{name: "in a replaced module", link: "r/gen.go", to: "../gen/x.go", text: "package r\n\n// E is old.\n//\n// Deprecated: no.\nfunc E() {}\n", files: map[string]string{
			"m/go.mod": "module example.com/m\n\ngo 1.27\n\nrequire example.com/r v0.0.0\n\nreplace example.com/r => ../r\n",
			"m/b/b.go": "package b\n\nimport \"example.com/r\"\n\nfunc B() { r.E() }\n",
			"r/go.mod": "module example.com/r\n\ngo 1.27\n",
			"r/r.go":   "package r\n",
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, cacheDir := t.TempDir(), t.TempDir()
			writeTree(t, root, map[string]string{
				"m/go.mod":       "module example.com/m\n\ngo 1.27\n",
				"m/.golyze.yaml": "rules:\n  staticcheck/SA4017: error\n  staticcheck/SA1019: error\n  govet/buildtag: error\n",
				"m/a/a.go":       "package a\n",
				"gen/other.txt":  "",
			})
			writeTree(t, root, tc.files)
			if err := os.Symlink(filepath.FromSlash(tc.to), filepath.Join(root, filepath.FromSlash(tc.link))); err != nil {
				t.Fatal(err)
			}
			run := func(cacheDir string) ([]string, string) {
				got, log, err := tryTree(t, filepath.Join(root, "m"), cacheDir, "./...")
				if err != nil {
					return []string{err.Error()}, log
				}
				return got, log
			}
			link := filepath.Join(root, filepath.FromSlash(tc.link))
			failed := func(got []string) bool { return len(got) == 1 && strings.HasPrefix(got[0], "go list: open "+link+": ") }
			before, _ := run(cacheDir)
			if failed(before) != tc.fails {
				t.Errorf("got %q, want an error that names the link: %v", before, tc.fails)
			}
			if _, log := run(cacheDir); !tc.fails && !strings.Contains(log, "no change since the last run") {
				t.Errorf("linted again without a change:\n%s", log)
			}
			target := filepath.Join(filepath.Dir(tc.link), tc.to)
			writeTree(t, root, map[string]string{target: tc.text})
			after, _ := cachetest.Check(t, "target added", cacheDir, run)
			if slices.Equal(before, after) || failed(after) {
				t.Errorf("before the target %q, with it %q", before, after)
			}
			if err := os.Remove(filepath.Join(root, target)); err != nil {
				t.Fatal(err)
			}
			if gone, _ := cachetest.Check(t, "target deleted", cacheDir, run); failed(gone) != tc.fails {
				t.Errorf("without the target again: got %q, want an error that names the link: %v", gone, tc.fails)
			}
		})
	}
}

// TestConstraintCorrectedInDependency corrects a //go:build line that go cannot
// parse, in a package that is no target, so that the run does not fail. The
// files are old: go then does not list the one with the line.
func TestConstraintCorrectedInDependency(t *testing.T) {
	const p = "package p\n\n// E is old.\n//\n// Deprecated: no.\nfunc E() {}\n"
	dir, cacheDir := t.TempDir(), t.TempDir()
	writeTree(t, dir, map[string]string{
		"go.mod":       "module example.com/m\n\ngo 1.27\n",
		".golyze.yaml": "rules:\n  staticcheck/SA1019: error\n",
		"m.go":         "package m\n\nimport \"example.com/m/p\"\n\nfunc M() { p.E() }\n",
		"p/p.go":       "//go:build linux ||\n\n" + p,
	})
	old := time.Now().Add(-time.Hour)
	for _, name := range []string{"p/p.go", "p"} {
		if err := os.Chtimes(filepath.Join(dir, name), old, old); err != nil {
			t.Fatal(err)
		}
	}
	run := func(cacheDir string) ([]string, string) {
		got, log, err := tryTree(t, dir, cacheDir, ".")
		if err != nil {
			t.Fatal(err)
		}
		return got, log
	}
	if got, _ := run(cacheDir); len(got) != 1 || !strings.Contains(got[0], "p.go: parsing //go:build line") {
		t.Fatalf("got %q, want the import that go cannot build", got)
	}
	writeTree(t, dir, map[string]string{"p/p.go": p})
	if got, _ := cachetest.Check(t, "corrected", cacheDir, run); len(got) != 1 || !strings.Contains(got[0], "staticcheck/SA1019") {
		t.Errorf("got %q, want the finding in m.go", got)
	}
}

// TestCachedEmbeddedGoMod checks that a go.mod added to or removed from an
// embedded directory — including testdata, _ and . directories, subdirectories,
// test embeds, globs, and replaced modules — invalidates cached runs in both
// directions, also after a content-only edit that reuses the listing.
func TestCachedEmbeddedGoMod(t *testing.T) {
	const nestedMod = "module example.com/other\n\ngo 1.27\n"
	for _, tc := range []struct {
		name    string
		files   map[string]string
		pattern string // default: ./...
		goMod   string // relative to root
	}{
		{
			name: "testdata",
			files: map[string]string{
				"m/e/e.go":           "package e\n\nimport \"embed\"\n\n//go:embed testdata\nvar D embed.FS\n",
				"m/e/testdata/d.txt": "x\n",
			},
			goMod: "m/e/testdata/go.mod",
		},
		{
			name: "underscore directory",
			files: map[string]string{
				"m/e/e.go":          "package e\n\nimport \"embed\"\n\n//go:embed _assets\nvar D embed.FS\n",
				"m/e/_assets/d.txt": "x\n",
			},
			goMod: "m/e/_assets/go.mod",
		},
		{
			name: "dot directory",
			files: map[string]string{
				"m/e/e.go":          "package e\n\nimport \"embed\"\n\n//go:embed .assets\nvar D embed.FS\n",
				"m/e/.assets/d.txt": "x\n",
			},
			goMod: "m/e/.assets/go.mod",
		},
		{
			name: "subdirectory of testdata",
			files: map[string]string{
				"m/e/e.go":               "package e\n\nimport \"embed\"\n\n//go:embed testdata\nvar D embed.FS\n",
				"m/e/testdata/sub/d.txt": "x\n",
			},
			goMod: "m/e/testdata/sub/go.mod",
		},
		{
			name: "all hidden subdirectory",
			files: map[string]string{
				"m/e/e.go":              "package e\n\nimport \"embed\"\n\n//go:embed all:sub\nvar D embed.FS\n",
				"m/e/sub/.hidden/d.txt": "x\n",
			},
			goMod: "m/e/sub/.hidden/go.mod",
		},
		{
			name: "ancestor of embedded file in testdata",
			files: map[string]string{
				"m/e/e.go":               "package e\n\nimport \"embed\"\n\n//go:embed testdata/sub/d.txt\nvar D embed.FS\n",
				"m/e/testdata/sub/d.txt": "x\n",
			},
			goMod: "m/e/testdata/go.mod",
		},
		{
			name: "glob matching underscore directory",
			files: map[string]string{
				"m/e/e.go":          "package e\n\nimport \"embed\"\n\n//go:embed *\nvar D embed.FS\n",
				"m/e/_assets/d.txt": "x\n",
			},
			goMod: "m/e/_assets/go.mod",
		},
		{
			name: "internal test",
			files: map[string]string{
				"m/e/e.go":           "package e\n",
				"m/e/e_test.go":      "package e\n\nimport \"embed\"\n\n//go:embed testdata\nvar D embed.FS\n",
				"m/e/testdata/d.txt": "x\n",
			},
			goMod: "m/e/testdata/go.mod",
		},
		{
			name: "external test",
			files: map[string]string{
				"m/e/e_test.go":      "package e_test\n\nimport \"embed\"\n\n//go:embed testdata\nvar D embed.FS\n",
				"m/e/testdata/d.txt": "x\n",
			},
			goMod: "m/e/testdata/go.mod",
		},
		{
			name: "replaced module",
			files: map[string]string{
				"m/go.mod":           "module example.com/m\n\ngo 1.27\n\nrequire example.com/lib v0.0.0\n\nreplace example.com/lib => ../lib\n",
				"lib/go.mod":         "module example.com/lib\n\ngo 1.27\n",
				"lib/lib.go":         "package lib\n\nimport \"embed\"\n\n//go:embed testdata\nvar D embed.FS\n",
				"lib/testdata/d.txt": "x\n",
			},
			pattern: "example.com/lib",
			goMod:   "lib/testdata/go.mod",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, startWithMod := range []bool{false, true} {
				label := "add then remove"
				if startWithMod {
					label = "remove then add"
				}
				t.Run(label, func(t *testing.T) {
					root, cacheDir := t.TempDir(), t.TempDir()
					writeTree(t, root, map[string]string{
						"m/go.mod":       "module example.com/m\n\ngo 1.27\n",
						"m/.golyze.yaml": "extends: [golyze:recommended]\n",
					})
					writeTree(t, root, tc.files)
					if startWithMod {
						writeTree(t, root, map[string]string{tc.goMod: nestedMod})
					}
					// Backdate so the first run keeps its manifest instead of seeing
					// files written during the same tick as its start time.
					old := time.Now().Add(-time.Second)
					_ = filepath.WalkDir(root, func(p string, _ os.DirEntry, err error) error {
						if err == nil {
							_ = os.Chtimes(p, old, old)
						}
						return nil
					})
					pattern := tc.pattern
					if pattern == "" {
						pattern = "./..."
					}
					run := func(cacheDir string) ([]string, string) {
						got, log, err := tryTree(t, filepath.Join(root, "m"), cacheDir, pattern)
						if err != nil {
							t.Fatal(err)
						}
						return got, log
					}
					before, _ := run(cacheDir)
					if _, log := run(cacheDir); !startWithMod && !strings.Contains(log, "no change since the last run") {
						t.Fatalf("second run did not hit manifest cache:\n%s", log)
					}
					modPath := filepath.Join(root, filepath.FromSlash(tc.goMod))
					if startWithMod {
						if err := os.Remove(modPath); err != nil {
							t.Fatal(err)
						}
					} else {
						writeTree(t, root, map[string]string{tc.goMod: nestedMod})
					}
					after, _ := cachetest.Check(t, "after first change", cacheDir, run)
					if slices.Equal(before, after) {
						t.Fatalf("change had no effect on fresh run: %q", before)
					}
					if startWithMod {
						writeTree(t, root, map[string]string{tc.goMod: nestedMod})
					} else {
						if err := os.Remove(modPath); err != nil {
							t.Fatal(err)
						}
					}
					back, _ := cachetest.Check(t, "after undoing change", cacheDir, run)
					if !slices.Equal(before, back) {
						t.Errorf("after undo: got %q, want %q", back, before)
					}
				})
			}
		})
	}

	t.Run("after listing reuse", func(t *testing.T) {
		root, cacheDir := t.TempDir(), t.TempDir()
		writeTree(t, root, map[string]string{
			"go.mod":           "module example.com/m\n\ngo 1.27\n",
			".golyze.yaml":     "extends: [golyze:recommended]\n",
			"e/e.go":           "package e\n\nimport \"embed\"\n\n//go:embed testdata\nvar D embed.FS\n\nfunc F() int { return 1 }\n",
			"e/testdata/d.txt": "x\n",
		})
		run := func(cacheDir string) ([]string, string) {
			got, log, err := tryTree(t, root, cacheDir, "./...")
			if err != nil {
				t.Fatal(err)
			}
			return got, log
		}
		before, _ := run(cacheDir)
		// Body edit reuses the cached listing via load.Reload and writes a new manifest.
		writeTree(t, root, map[string]string{
			"e/e.go": "package e\n\nimport \"embed\"\n\n//go:embed testdata\nvar D embed.FS\n\nfunc F() int { return 2 }\n",
		})
		_, log := cachetest.Check(t, "body edit", cacheDir, run)
		if !strings.Contains(log, "reused the package listing") {
			t.Fatalf("body edit did not reuse listing:\n%s", log)
		}
		writeTree(t, root, map[string]string{"e/testdata/go.mod": nestedMod})
		after, _ := cachetest.Check(t, "go.mod added after reload", cacheDir, run)
		if slices.Equal(before, after) {
			t.Fatalf("adding go.mod had no effect: %q", after)
		}
	})
}
