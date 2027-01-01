package load

import (
	gobuild "go/build"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func writeTestFile(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestSharedDirs(t *testing.T) {
	dir := t.TempDir()
	base := gobuild.Default
	base.GOOS, base.GOARCH, base.CgoEnabled = "linux", "amd64", true
	base.BuildTags, base.ToolTags, base.ReleaseTags = nil, nil, nil
	var s sharedDirs
	files := func(ctxt gobuild.Context) []string {
		t.Helper()
		bp, err := s.reader(ctxt)(dir, 0)
		if err != nil {
			t.Fatal(err)
		}
		got := bp.GoFiles
		bp.GoFiles = nil // like load, which clears the C files
		return got
	}

	if _, err := s.reader(base)(dir, 0); err == nil {
		t.Fatal("no error for a directory without Go files")
	}
	writeTestFile(t, filepath.Join(dir, "a.go"), "package p\n")
	if got, want := files(base), []string{"a.go"}; !slices.Equal(got, want) {
		t.Errorf("after a failed read: %v, want %v", got, want)
	}

	writeTestFile(t, filepath.Join(dir, "b.go"), "package p\n")
	if got, want := files(base), []string{"a.go"}; !slices.Equal(got, want) {
		t.Errorf("the second read is not shared: %v, want %v", got, want)
	}

	for name, change := range map[string]func(*gobuild.Context){
		"GOROOT":       func(c *gobuild.Context) { c.GOROOT = t.TempDir() },
		"GOOS":         func(c *gobuild.Context) { c.GOOS = "darwin" },
		"GOARCH":       func(c *gobuild.Context) { c.GOARCH = "arm64" },
		"cgo":          func(c *gobuild.Context) { c.CgoEnabled = false },
		"build tags":   func(c *gobuild.Context) { c.BuildTags = []string{"x"} },
		"tool tags":    func(c *gobuild.Context) { c.ToolTags = []string{"x"} },
		"release tags": func(c *gobuild.Context) { c.ReleaseTags = []string{"x"} },
	} {
		ctxt := base
		change(&ctxt)
		if got, want := files(ctxt), []string{"a.go", "b.go"}; !slices.Equal(got, want) {
			t.Errorf("with another %s: %v, want %v", name, got, want)
		}
	}
}

// Sharing the packages of a module would hide its edits from the tests that
// compare a cached run with a fresh one.
func TestOnlyStandardLibraryIsShared(t *testing.T) {
	dir := t.TempDir()
	for name, text := range map[string]string{
		"go.mod":     "module example.com/m\n\ngo 1.27\n\nrequire example.com/dep v0.0.0\n\nreplace example.com/dep => ./dep\n",
		"m.go":       "package m\n\nimport (\n\t_ \"errors\"\n\n\t_ \"example.com/dep\"\n)\n",
		"dep/go.mod": "module example.com/dep\n\ngo 1.27\n",
		"dep/dep.go": "package dep\n",
	} {
		writeTestFile(t, filepath.Join(dir, name), text)
	}
	list := func() map[string][]string {
		t.Helper()
		o := Options{Dir: dir, Patterns: []string{"."}}
		env := ReadGoEnv(o)
		out, err := listOwn(o, env)
		if err != nil {
			t.Fatal(err)
		}
		files := map[string][]string{}
		for _, p := range out {
			files[p.ImportPath] = p.GoFiles
		}
		return files
	}

	list()
	writeTestFile(t, filepath.Join(dir, "added.go"), "package m\n")
	writeTestFile(t, filepath.Join(dir, "dep/added.go"), "package dep\n")
	got := list()
	if len(got["errors"]) == 0 {
		t.Error("errors is not listed")
	}
	if want := []string{"added.go", "m.go"}; !slices.Equal(got["example.com/m"], want) {
		t.Errorf("the matched package: %v, want %v", got["example.com/m"], want)
	}
	if want := []string{"added.go", "dep.go"}; !slices.Equal(got["example.com/dep"], want) {
		t.Errorf("a dependency: %v, want %v", got["example.com/dep"], want)
	}
}

// The next listing of the process can find other files than the one before.
func TestSharedDirsHas(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "p")
	file := filepath.Join(dir, "a.go")
	var s sharedDirs
	want := func(when string, want bool) {
		t.Helper()
		if got := s.has(dir); got != want {
			t.Errorf("%s: %v, want %v", when, got, want)
		}
	}
	// A time long ago, so that the next change cannot leave it as it is.
	old := time.Now().Add(-time.Hour)
	age := func() {
		t.Helper()
		if err := os.Chtimes(dir, old, old); err != nil {
			t.Fatal(err)
		}
	}
	remove := func(path string) {
		t.Helper()
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	want("no directory", false)
	writeTestFile(t, filepath.Join(dir, "a.txt"), "")
	want("no Go file", false)
	writeTestFile(t, file, "package p\n")
	age()
	want("a Go file was added", true)
	remove(file)
	want("the Go file was removed", false)
	writeTestFile(t, file, "package p\n")
	age()
	want("the Go file is back", true)
	remove(file)
	age()
	want("the same directory with the same time, which is not read again", true)
	remove(filepath.Join(dir, "a.txt"))
	remove(dir)
	want("the directory was removed", false)
}
