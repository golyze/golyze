package engine

import (
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"golang.org/x/tools/go/analysis"

	"github.com/golyze/golyze/internal/cachetest"
	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/report"
)

// A second checkout finds what golyze knows of the files of the first, with the names
// that they have there, whichever of the two a run was in last.
func TestCheckoutsShareEntries(t *testing.T) {
	root := t.TempDir()
	one, two := filepath.Join(root, "one"), filepath.Join(root, "other", "two")
	files := map[string]string{
		".git/HEAD":    "",
		".golyze.yaml": "rules:\n  modernize/any: error\n  staticcheck/SA4006: error\n  golyze/unused-suppression: error\n  golyze/foreign-suppression: error\noverrides:\n  - files: [\"gen/**\"]\n    rules:\n      modernize/any: \"off\"\n",
		"go.mod":       "module example.com/m\n\ngo 1.27\n",
		"lib/lib.go":   "package lib\n\nfunc F(x interface{}) int { return 1 } //nolint:x\n",
		"gen/gen.go":   "package gen\n\nimport \"example.com/m/lib\"\n\nvar X interface{} = lib.F(1)\n",
		"a/a.go":       "package a\n\nimport \"example.com/m/lib\"\n\nfunc G() {\n\tx := lib.F(2)\n\tx = 3 //golyze:ignore staticcheck/SA4006 why\n\t_ = 1 //golyze:ignore modernize/any why\n}\n",
		"bad/bad.go":   "package bad\n\nvar N int = \"" + one + "/x\"\n",
		// What applies to gen.go decides about its finding, so the entry holds only here.
		"line/line.go": "package line\n\n//line ../gen/gen.go:5\nvar Y interface{}\n",
	}
	writeTree(t, one, files)
	writeTree(t, two, files)
	cache, runs := t.TempDir(), map[string]cachetest.Runner{one: loggedRun(t, one), two: loggedRun(t, two)}
	check := func(step, dir string, want ...string) {
		t.Helper()
		t.Setenv("GOLYZE_DEBUG_CACHE", "1")
		// Without an edit, the result of the last run in dir would do.
		writeTree(t, dir, map[string]string{"edited/edited.go": "package edited // " + step + "\n"})
		_, log := cachetest.Check(t, step, cache, runs[dir])
		var got []string
		for line := range strings.Lines(log) {
			if _, miss, ok := strings.Cut(line, "miss example.com/m/"); ok {
				p, _, _ := strings.Cut(miss, ":")
				if p != "edited" {
					got = append(got, p)
				}
			}
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: computed %q, want %q:\n%s", step, got, want, log)
		}
	}
	if _, log := cachetest.Check(t, "first", cache, runs[one]); !strings.Contains(log, "wave 1") {
		t.Fatalf("nothing was computed:\n%s", log)
	}
	// The error quotes a text that is no name of a file here.
	check("second", two, "bad", "line")
	check("first again", one)
	check("second again", two)
	writeTree(t, two, map[string]string{"a/a.go": strings.Replace(files["a/a.go"], "x = 3", "x = 4", 1)})
	check("edit", two, "a")
	writeTree(t, one, map[string]string{"a/a.go": strings.Replace(files["a/a.go"], "x = 3", "x = 4", 1)})
	check("same edit", one)
	writeTree(t, one, map[string]string{".golyze.yaml": strings.Replace(files[".golyze.yaml"], "gen/**", "lib/**", 1)})
	check("other globs", one, "lib", "gen", "line")
}

// What a finding says of a name outside the repository, or by the absolute name in a
// //line directive, is for one checkout.
func TestEntriesOfOneCheckout(t *testing.T) {
	root, cache := t.TempDir(), t.TempDir()
	lint := func(dir, cacheDir string) []report.Issue {
		t.Helper()
		cfg, err := config.Load(filepath.Join(dir, ".golyze.yaml"), Presets)
		if err != nil {
			t.Fatal(err)
		}
		res, err := Run(Options{Dir: dir, Patterns: []string{"./..."}, Config: cfg, CacheDir: cacheDir})
		if err != nil {
			t.Fatal(err)
		}
		return res.Issues
	}
	for _, name := range []string{"one", "two"} {
		dir := filepath.Join(root, name, "app")
		writeTree(t, filepath.Join(root, name), map[string]string{
			"lib/go.mod":        "module example.com/lib\n\ngo 1.27\n",
			"lib/lib.go":        "package lib\n\nfunc X() {}\n",
			"lib/only.go":       "//go:build extra\n\npackage lib\n\nfunc Only() {}\n",
			"app/.git/HEAD":     "",
			"app/go.mod":        "module example.com/app\n\ngo 1.27\n\nrequire example.com/lib v0.0.0\n\nreplace example.com/lib => ../lib\n",
			"app/.golyze.yaml":  "rules:\n  modernize/any: error\n",
			"app/a/a.go":        "package a\n\nimport \"example.com/lib\"\n\nfunc F() {\n\tlib.X()\n\tlib.Only()\n}\n",
			"app/line/line.go":  "package line\n",
			"app/line/other.go": "package line\n\n//line " + filepath.Join(root, "one", "app", "line", "line.go") + ":3\nvar X interface{}\n",
		})
		cached, fresh := lint(dir, cache), lint(dir, t.TempDir())
		if !reflect.DeepEqual(cached, fresh) {
			t.Errorf("%s: with the cache\n%+v\nwithout\n%+v", name, cached, fresh)
		}
		if !slices.ContainsFunc(fresh, func(is report.Issue) bool { return strings.HasPrefix(is.Undefined, filepath.Join(root, name, "lib")) }) {
			t.Errorf("%s: no finding names the directory of lib: %+v", name, fresh)
		}
	}
}

// A text can have the name of the checkout's directory without those above it.
func TestNameOfTheCheckoutInAText(t *testing.T) {
	root, cache := t.TempDir(), t.TempDir()
	for _, name := range []string{"proj", "fix-login"} {
		dir := filepath.Join(root, name)
		writeTree(t, dir, map[string]string{
			".git/HEAD": "", "go.mod": "module example.com/m\n\ngo 1.27\n", ".golyze.yaml": "rules:\n  modernize/any: error\n",
			"p/a.go": "package p\n\n//line ../expr.go:5\nvar X int\n", "p/b.go": "package p\n\nvar X int\n",
		})
		issues, _ := cachetest.Check(t, name, cache, loggedRun(t, dir))
		if !strings.Contains(strings.Join(issues, "\n"), " "+name+"/expr.go:5") {
			t.Errorf("%s: no finding names its directory: %q", name, issues)
		}
	}
}

// An entry that holds only in its checkout also stays while one for another version of a
// dependency is used.
func TestSwitchingBackInOneCheckout(t *testing.T) {
	dir, cache := t.TempDir(), t.TempDir()
	t.Setenv("GOLYZE_DEBUG_CACHE", "1")
	writeTree(t, dir, map[string]string{
		".git/HEAD": "", "go.mod": "module example.com/m\n\ngo 1.27\n", ".golyze.yaml": "rules:\n  modernize/any: error\n",
		"a/a.go": "package a\n\nimport \"example.com/m/lib\"\n\nvar N int = \"" + dir + "/x\"\n\nfunc G() { lib.F() }\n",
	})
	for step, lib := range []string{"func F() {}", "func F() int { return 1 }", "func F() {}", "func F() int { return 1 }", "func F() {}"} {
		writeTree(t, dir, map[string]string{"lib/lib.go": "package lib\n\n" + lib + "\n", "edited/edited.go": "package edited\n" + strings.Repeat("\n", step)})
		_, log := cachetest.Check(t, lib, cache, loggedRun(t, dir))
		if computed := strings.Contains(log, "miss example.com/m/a:"); computed != (step < 2) {
			t.Errorf("step %d: a is computed = %v:\n%s", step, computed, log)
		}
	}
}

// The edits of a fix are in the checkout of the run.
func TestFixesOfAnotherCheckout(t *testing.T) {
	root, cache := t.TempDir(), t.TempDir()
	for _, name := range []string{"one", "two"} {
		dir := filepath.Join(root, name)
		writeTree(t, dir, map[string]string{".git/HEAD": "", "go.mod": "module example.com/m\n\ngo 1.27\n", "a.go": "package m\n\nvar X interface{}\n", ".golyze.yaml": "rules:\n  modernize/any: error\n"})
		cfg, err := config.Load(filepath.Join(dir, ".golyze.yaml"), Presets)
		if err != nil {
			t.Fatal(err)
		}
		var log strings.Builder
		res, err := Run(Options{Dir: dir, Patterns: []string{"./..."}, Config: cfg, CacheDir: cache, Fixes: true, Log: &log})
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(log.String(), "wave 1") != (name == "one") {
			t.Errorf("%s:\n%s", name, &log)
		}
		for _, is := range res.Issues {
			if f := is.OfferedFix(); f == nil || len(f.Edits) != 1 || f.Edits[0].File != filepath.Join(dir, "a.go") {
				t.Errorf("%s: the fix is %+v", name, f)
			}
		}
		if len(res.Issues) != 1 {
			t.Errorf("%s: %d issues", name, len(res.Issues))
		}
	}
}

// A Go rule can read a file that no key has.
func TestCheckoutsWithGoRulesShareNothing(t *testing.T) {
	GoRules = []*analysis.Analyzer{{Name: "one", Doc: "one", Run: func(*analysis.Pass) (any, error) { return nil, nil }}}
	t.Cleanup(func() { GoRules = nil })
	root, cache := t.TempDir(), t.TempDir()
	for _, name := range []string{"one", "two"} {
		dir := filepath.Join(root, name)
		writeTree(t, dir, map[string]string{".git/HEAD": "", "go.mod": "module example.com/m\n\ngo 1.27\n", "a.go": "package m\n", ".golyze.yaml": "rules:\n  local/one: error\n"})
		if _, log := loggedRun(t, dir)(cache); !strings.Contains(log, "wave 1") {
			t.Errorf("%s computed nothing:\n%s", name, log)
		}
	}
}

// moveTo changes only the start of a name, and an entry with the directory elsewhere is
// not shareable. It knows every kind of value that an outcome has.
func TestMoveTo(t *testing.T) {
	entry := func(name string) *cachedPackage {
		return &cachedPackage{pkgEntry{Checkout: "/a/b"}, outcome{Issues: []report.Issue{{ReportedIn: name}}}}
	}
	for _, c := range []struct{ name, want string }{
		{"/a/b/x.go", "/c/x.go"}, {"/a/b", "/c"}, {"", ""}, {"/a/b/x\x00/a/b/y", "/c/x\x00/c/y"}, {"see /d/a", "see /d/a"}, {"//nolint:x", "//nolint:x"},
	} {
		e := entry(c.name)
		shareable := e.shareable(e.outcome)
		if e.moveTo("/c"); !shareable || e.Checkout != "/c" || e.outcome.Issues[0].ReportedIn != c.want {
			t.Errorf("%q: shareable %v, moved to %q, want %q", c.name, shareable, e.outcome.Issues[0].ReportedIn, c.want)
		}
	}
	for _, name := range []string{"/a/bc/x.go", "see /a/b/x.go", "/a/b/x.go: see /a/b/y.go", "d\x00see /a/b", "/d/a", "/a/b/x\x00/d/y"} {
		if e := entry(name); e.shareable(e.outcome) {
			t.Errorf("%q is shareable", name)
		}
	}
	// The source can have such a text, in every checkout.
	quoted := report.Issue{}
	quoted.SetFix(&report.Fix{Edits: []report.Edit{{File: "/a/b/x.go", Text: "/a/b/data"}}})
	for _, is := range []report.Issue{{Text: "/a/b/data is no number"}, {Note: "/a/b/data"}, {Text: "declared at b/x.go:5"}, quoted} {
		if e := entry(""); e.shareable(outcome{Issues: []report.Issue{is}}) {
			t.Errorf("%+v is shareable", is)
		}
	}
	e := entry("")
	e.Facts.Encoded = []byte("x/a/b/x")
	if e.shareable(e.outcome) {
		t.Error("an entry with the directory in a fact is shareable")
	}
	// The root of the file system is the start of no other name, so nothing is shared there.
	if got := (checkout{dir: "/"}).name("/x.go"); got != "/x.go" {
		t.Errorf("below the root, a key has %q", got)
	}
	atRoot := entry("/x.go")
	atRoot.Checkout = "/"
	if atRoot.shareable(atRoot.outcome) {
		t.Error("an entry of the root is shareable")
	}
	var kinds func(path string, of reflect.Type, seen map[reflect.Type]bool)
	kinds = func(path string, of reflect.Type, seen map[reflect.Type]bool) {
		switch of.Kind() {
		case reflect.Map, reflect.Interface, reflect.Func, reflect.Chan, reflect.UnsafePointer:
			t.Errorf("moveTo does not go into %s, a %s", path, of)
		case reflect.Slice, reflect.Array, reflect.Pointer:
			kinds(path, of.Elem(), seen)
		case reflect.Struct:
			if seen[of] {
				return
			}
			seen[of] = true
			for f := range of.Fields() {
				if f.IsExported() {
					kinds(path+"."+f.Name, f.Type, seen)
				} else if f.Name != "fix" { // which it takes from OfferedFix
					t.Errorf("moveTo does not see %s.%s", path, f.Name)
				}
			}
		}
	}
	kinds("outcome", reflect.TypeFor[outcome](), map[reflect.Type]bool{})
}
