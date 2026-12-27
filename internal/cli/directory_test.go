package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A cached run says what one without the cache does, wherever the run that
// filled the cache was started and whatever changed since.
func TestCachedRunFromAnotherDirectory(t *testing.T) {
	module(t, map[string]string{
		"go.mod":       goMod,
		".golyze.yaml": "rules:\n  staticcheck/SA5005: error\n",
		"sub/a.go":     "package sub\n\n" + finalizer,
	})
	root, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{".", "sub"} {
		t.Chdir(filepath.Join(root, dir))
		wantSameWithoutCache(t, dir, "(at ")
	}
}

// finalizer has a finding of staticcheck/SA5005, whose message names a place.
const finalizer = "import \"runtime\"\n\nfunc F() {\n\tvar x *int\n\tfoo := func(*int) { println(x) }\n\truntime.SetFinalizer(x, foo)\n}\n"

// Whether the checks that need Go 1.22 run depends on the module of a package,
// and not on the module that the run is started in.
func TestLoopChecksGoByTheirOwnModule(t *testing.T) {
	module(t, map[string]string{
		"go.work":      "go 1.25\n\nuse (\n\t./new\n\t./old\n)\n",
		".golyze.yaml": "rules:\n  modernize/rangeint: error\n",
		"new/go.mod":   "module example.com/new\n\ngo 1.25\n",
		"new/n.go":     "package n\n\nfunc F() (s int) {\n\tfor i := 0; i < 10; i++ {\n\t\ts++\n\t}\n\treturn s\n}\n",
		"old/go.mod":   "module example.com/old\n\ngo 1.21\n",
		"old/o.go":     "package o\n",
	})
	t.Chdir("old")
	const want = "modernize/rangeint"
	wantSameWithoutCache(t, "from a module with go 1.21", want, "../new/...")
	put(t, map[string]string{"go.mod": "module example.com/old\n\ngo 1.25\n"})
	wantSameWithoutCache(t, "after an edit of its go line", want, "../new/...")
}

// A //line directive can name a file of another module, whose go.mod the cache
// does not know.
func TestLoopChecksInAFileGeneratedFromAnotherModule(t *testing.T) {
	module(t, map[string]string{
		"go.mod":       goMod,
		".golyze.yaml": "rules:\n  modernize/rangeint: error\n",
		"a.go":         "//line old/a.tmpl.go:1\npackage m\n",
		"b.go":         "package m\n\nfunc F() (s int) {\n\tfor i := 0; i < 10; i++ {\n\t\ts++\n\t}\n\treturn s\n}\n",
		"old/go.mod":   "module example.com/old\n\ngo 1.21\n",
		"old/o.go":     "package old\n",
	})
	wantSameWithoutCache(t, "beside a module with go 1.21", "modernize/rangeint")
}

func wantSameWithoutCache(t *testing.T, what, want string, args ...string) {
	t.Helper()
	code, cached, stderr := run(append([]string{"run"}, args...)...)
	freshCode, fresh, _ := run(append([]string{"run", "--no-cache"}, args...)...)
	if code != freshCode || cached != fresh {
		t.Errorf("%s: with the cache, exit %d:\n%s%swithout, exit %d:\n%s", what, code, cached, stderr, freshCode, fresh)
	}
	if !strings.Contains(fresh, want) {
		t.Errorf("%s: want %q in\n%s", what, want, fresh)
	}
}

// The first file of the package is one that cgo wrote.
func TestPathsInMessages(t *testing.T) {
	module(t, map[string]string{
		"go.mod":       goMod,
		".golyze.yaml": "rules:\n  staticcheck/SA5005: error\n",
		"sub/a.go":     "package sub\n\nimport \"C\"\n\n" + finalizer,
	})
	wantSameWithoutCache(t, "cgo", "(at sub/a.go:9:9)")
}

// The cgo tool resolves the links of the directory it runs in unless told its name,
// which put the files that import "C" outside the directory of the run.
func TestCgoFilesThroughALink(t *testing.T) {
	src := func(imports string) string {
		return "package p\n\n" + imports + "import \"errors\"\n\nfunc F() {\n\terrors.New(\"a\")\n}\n"
	}
	module(t, map[string]string{
		"real/go.mod": goMod,
		"real/p/c.go": src("import \"C\"\n"),
		"real/p/p.go": strings.ReplaceAll(src(""), "F()", "G()"),
	})
	if err := os.Symlink("real", "link"); err != nil {
		t.Skip(err)
	}
	top, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	const cgo, plain = "p/c.go:7 govet/unusedresult\n", "p/p.go:6 govet/unusedresult\n"
	for _, tt := range []struct{ name, config, want string }{
		{"no globs", "rules:\n  govet/unusedresult: error\n", cgo + plain},
		{"ignored", "rules:\n  govet/unusedresult: error\nignores: [\"p/c.go\"]\n", plain},
		{"turned on", "rules:\n  govet/unusedresult: off\noverrides:\n  - files: [\"p/c.go\"]\n    rules:\n      govet/unusedresult: error\n", cgo},
		{"turned off", "rules:\n  govet/unusedresult: error\noverrides:\n  - files: [\"p/c.go\"]\n    rules:\n      govet/unusedresult: off\n", plain},
	} {
		for _, from := range []string{"real", "link"} {
			t.Run(tt.name+" in "+from, func(t *testing.T) {
				dir := filepath.Join(top, from)
				t.Chdir(dir)
				put(t, map[string]string{".golyze.yaml": tt.config})
				wantRun(t, tt.name, 1, tt.want, "./...")
				_, stdout, stderr := run("run", "--format", "json", "./...")
				for line := range strings.Lines(tt.want) {
					name, _, _ := strings.Cut(line, ":")
					if path, _ := json.Marshal(filepath.Join(dir, name)); !strings.Contains(stdout, string(path)) {
						t.Errorf("want %s in\n%s%s", path, stdout, stderr)
					}
				}
			})
		}
	}
}
