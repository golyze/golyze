package cli

import (
	"errors"
	"io/fs"
	"os"
	"testing"
)

// A target can name another module of the workspace by its import path, and only the run
// tells that golyze baseline is about the record of that module too.
func TestRecordOfAnImportPathLeftOutOfASparseCheckout(t *testing.T) {
	t.Setenv("GOWORK", "")
	module(t, map[string]string{
		"go.work":      "go 1.27\n\nuse (\n\t./app\n\t./lib\n)\n",
		".golyze.yaml": dropped,
		"app/go.mod":   "module example.com/app\n\ngo 1.27\n",
		"app/app.go":   "package app\n",
		"lib/go.mod":   "module example.com/lib\n\ngo 1.27\n",
		"lib/a/a.go":   "package a\n\nimport \"errors\"\n" + remove("A", "a"),
		"lib/b/b.go":   "package b\n\nimport \"errors\"\n" + remove("B", "b"),
	})
	git(t, "init", "-q", "-b", "main")
	commitAll(t)
	t.Chdir("app")
	succeed(t, "baseline", "update", "example.com/lib/...")
	commitAll(t)
	git(t, "-C", "..", "sparse-checkout", "set", "--no-cone", "/*", "!/lib/.golyze/")
	want := "golyze: git has ../lib/.golyze/baseline/govet/unusedresult.yaml, which the working tree leaves out, as in a sparse checkout, so the recorded findings are not known here: run git -C .. sparse-checkout add lib/.golyze\n"
	for _, command := range [][]string{{"baseline", "update", "example.com/lib/a"}, {"baseline", "example.com/lib/a"}} {
		if code, stdout, stderr := run(command...); code != 2 || stdout != "" || stderr != want {
			t.Errorf("%q: exit %d, stdout %q, stderr %q, want %q", command, code, stdout, stderr, want)
		}
	}
	if _, err := os.Stat("../lib/.golyze"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a record of the findings in one package was written: %v", err)
	}
}
