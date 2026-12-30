package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/golyze/golyze/internal/engine"
	"github.com/golyze/golyze/internal/pathname"
	"github.com/golyze/golyze/internal/report"
)

// oldReads fails a run on the old code that read a file of the working tree, whose
// findings then pass for old ones. It covers every test that compares.
func oldReads(res *engine.Result, tree, dir string) error {
	tree, err := filepath.EvalSymlinks(tree)
	if err != nil {
		return err
	}
	if dir, err = filepath.EvalSymlinks(dir); err != nil {
		return err
	}
	top := ""
	for at := strings.TrimPrefix(dir, tree); at != filepath.Dir(at); at = filepath.Dir(at) {
		if _, err := os.Stat(filepath.Join(at, ".git")); err == nil {
			top = at // the outermost, for a submodule
		}
	}
	if top == "" {
		return nil
	}
	// The others are configurations, which can have any name, and go.mod files: the
	// rules and go lines of today judge the old code too.
	sources := slices.DeleteFunc(slices.Clone(res.Files), func(name string) bool {
		return filepath.Ext(name) != ".go" && !report.IsAssembly(name)
	})
	for _, name := range append(sources, res.Headers...) {
		real, err := filepath.EvalSymlinks(name)
		if err == nil && pathname.Within(top, real) && !pathname.Within(tree, real) {
			return fmt.Errorf("the run on the old code read %s of the working tree", real)
		}
	}
	return nil
}

func TestOldReads(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(root)
	repo, tree := filepath.Join(root, "repo"), filepath.Join(root, "tree")
	was := filepath.Join(tree, repo)
	put(t, map[string]string{
		"repo/.git/HEAD": "", "repo/a.go": "", "repo/a.h": "", "repo/shared.conf": "", "repo/go.mod": "", "other/a.go": "",
		filepath.Join("tree", repo, "a.go"): "",
	})
	if err := os.Symlink(filepath.Join(repo, "a.go"), filepath.Join(was, "link.go")); err != nil {
		t.Fatal(err)
	}
	for name, bad := range map[string]bool{
		filepath.Join(was, "a.go"): false, filepath.Join(was, "gone.go"): false, filepath.Join(root, "other", "a.go"): false,
		filepath.Join(repo, "shared.conf"): false, filepath.Join(repo, "go.mod"): false,
		filepath.Join(repo, "a.go"): true, filepath.Join(was, "link.go"): true,
	} {
		if err := oldReads(&engine.Result{Files: []string{name}}, tree, was); (err != nil) != bad {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := oldReads(&engine.Result{Headers: []string{filepath.Join(repo, "a.h")}}, tree, was); err == nil {
		t.Error("a header of the working tree passes")
	}
}
