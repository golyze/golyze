package rulemod

import (
	"flag"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/mod/modfile"

	"github.com/golyze/golyze/internal/load"
)

var update = flag.Bool("update", false, "write honnef.txt from the copy")

func TestCopyPackages(t *testing.T) {
	dir := filepath.FromSlash("../third_party/honnef")
	var dirs []string
	err := filepath.WalkDir(dir, func(p string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if e.IsDir() {
			if p != dir && load.SkippedDir(e.Name()) {
				return fs.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(dir, filepath.Dir(p))
		if err != nil {
			return err
		}
		if rel != "." && strings.HasSuffix(p, ".go") && !strings.HasSuffix(p, "_test.go") {
			dirs = append(dirs, path.Clean(filepath.ToSlash(rel)))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(dirs)
	dirs = slices.Compact(dirs)
	if *update {
		if err := os.WriteFile("honnef.txt", []byte(strings.Join(dirs, "\n")+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	if !slices.Equal(dirs, copied) {
		t.Error("honnef.txt is not the packages of the copy: run `go test ./internal/rulemod -run TestCopyPackages -update`")
	}
	b, err := os.ReadFile(filepath.FromSlash("../../go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	mod, err := modfile.Parse("go.mod", b, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range mod.Require {
		if r.Mod.Path == copyModule && r.Mod.Version != copyVersion {
			t.Errorf("copyVersion is %s, and go.mod requires %s", copyVersion, r.Mod.Version)
		}
	}
}

// A package that the copy leaves out builds in the rule module, and not in
// golyze.
func TestAddLeftOutOfCopy(t *testing.T) {
	out := proxy(t)
	wraps := map[string]string{
		"go.mod":      "module example.com/wraps\n\ngo 1.26\n\nrequire (\n\tgolang.org/x/tools v0.54.0\n\t" + copyModule + " " + copyVersion + "\n)\n",
		"left/l.go":   declare("left", "import _ \""+copyModule+"/analysis/dfa/sparse\"\n\nvar Analyzer = ANALYZER"),
		"uses/u.go":   declare("uses", "import _ \"example.com/wraps/helper\"\n\nvar Analyzer = ANALYZER"),
		"helper/h.go": "package helper\n\nimport _ \"" + copyModule + "/analysis/dfa/sparse\"\n",
	}
	publish(t, out, "wraps", map[string]map[string]string{"v1.0.0": wraps, "v1.1.0": wraps})
	for query, want := range map[string]string{
		copyModule + "/staticcheck/sa5011@" + copyVersion: "golyze cannot build the rules with " + copyModule + "/staticcheck/sa5011:\n",
		"example.com/wraps/left":                          "example.com/wraps/left, which needs " + copyModule + "/analysis/dfa/sparse:",
		"example.com/wraps/uses":                          "example.com/wraps/uses, which needs " + copyModule + "/analysis/dfa/sparse:",
	} {
		dir := filepath.Join(t.TempDir(), "rules")
		_, _, err := addOne(Module{Dir: dir, Path: "example.com/m/rules", Tools: "v0.54.0"}, query)
		if err == nil || !strings.Contains(err.Error(), want) || !strings.Contains(err.Error(), "its own copy of "+copyModule+" "+copyVersion) {
			t.Errorf("%s: %v", query, err)
		}
		unchanged(t, dir, nil)
	}

	dir := filepath.Join(t.TempDir(), "rules")
	_, added, err := addOne(Module{Dir: dir, Path: "example.com/m/rules", Tools: "v0.54.0"}, copyModule+"/staticcheck/sa1000@"+copyVersion)
	if err != nil || added.Name != "SA1000" {
		t.Errorf("sa1000: %+v %v", added, err)
	}
}

// The packages below the path that was asked for come first, and none that
// golyze cannot build.
func TestListOfChecks(t *testing.T) {
	proxy(t)
	_, _, err := addOne(Module{Dir: filepath.Join(t.TempDir(), "rules"), Path: "example.com/m/rules", Tools: "v0.54.0"}, copyModule+"/staticcheck@"+copyVersion)
	if err == nil {
		t.Fatal("no error")
	}
	want := "have:\n  " + copyModule + "/staticcheck/sa1000\n  " + copyModule + "/staticcheck/sa1001\n"
	if !strings.Contains(err.Error(), want) {
		t.Errorf("no %q in: %v", want, err)
	}
	// The count has what the list cuts off, so it shows that the packages which
	// the copy leaves out are not in it.
	if count := "and 157 more"; !strings.Contains(err.Error(), count) {
		t.Errorf("no %q in: %v", count, err)
	}
}
