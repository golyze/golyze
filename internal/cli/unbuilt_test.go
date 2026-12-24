package cli

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/golyze/golyze/internal/engine"
)

// TestUnbuiltFileWithGoRules checks a run that another golyze lints a part of:
// that one must leave out the file too, or it fails.
func TestUnbuiltFileWithGoRules(t *testing.T) {
	src, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	// The test binary has no golyzemain, which would tell it.
	was := engine.SourceDir
	t.Cleanup(func() { engine.SourceDir = was })
	engine.SourceDir = func() string { return src }
	goRuleModule(t, strings.Replace(callRule("println", "found"), `Name: "call"`, `Name: "r"`, 1))
	// This process holds the golyze that it builds, so the check that trimming
	// empties the cache of the module would fail.
	t.Setenv("GOLYZE_CACHE", t.TempDir())
	put(t, map[string]string{"x_windows.go": "package main\n"})
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	lookup, err := configs("")
	if err != nil {
		t.Fatal(err)
	}
	unbuilt := filepath.Join(dir, "x_windows.go")
	// The other golyze takes the files only from a directory of this name.
	temp, err := os.MkdirTemp(t.TempDir(), tempPrefix)
	if err != nil {
		t.Fatal(err)
	}
	res, err := engine.Run(engine.Options{
		Dir: dir, Patterns: []string{"./..."}, Configs: lookup, CacheDir: t.TempDir(), Golyzes: &golyzes{stderr: os.Stderr},
		Edited: map[string][]byte{
			filepath.Join(dir, "new.go"): []byte("package main\n\nfunc F() { println() }\n"),
			unbuilt:                      []byte("package main\n\n// Unsaved.\n"),
		},
		LeaveOutUnbuilt: true, TempDir: temp,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(res.LeftOut, []string{unbuilt}) {
		t.Errorf("left out %q, want %q", res.LeftOut, unbuilt)
	}
	if len(res.Issues) != 1 || res.Issues[0].Rule != "local/r" || res.Issues[0].Pos.Filename != filepath.Join(dir, "new.go") {
		t.Errorf("got %v, want one finding of local/r in new.go", res.Issues)
	}
}
