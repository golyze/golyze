package load

import (
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
)

// Those who take the entries read each Go file whole, beside go list.
func TestPatternDirsLeaveOutDevices(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no /dev/zero")
	}
	root := t.TempDir()
	writeFiles(t, root, map[string]string{"go.mod": "module example.com/m\n\ngo 1.21\n", "a/a.go": "package a\n", "b/b.go": "package b\n"})
	for name, to := range map[string]string{"a/zero.go": "/dev/zero", "a/zero.txt": "/dev/zero", "a/linked.go": "a.go", "a/nowhere.go": "nowhere"} {
		if err := os.Symlink(to, filepath.Join(root, name)); err != nil {
			t.Fatal(err)
		}
	}
	var mu sync.Mutex
	var got []string
	PatternDirs(Options{Dir: root}, func(dir string, entries []fs.DirEntry) {
		mu.Lock()
		defer mu.Unlock()
		for _, e := range entries {
			if strings.HasSuffix(e.Name(), ".go") {
				got = append(got, e.Name())
			}
		}
	})
	slices.Sort(got)
	// A link that leads nowhere stays: a later run looks for its target.
	if want := []string{"a.go", "b.go", "linked.go", "nowhere.go"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

// LeavesOut agrees with go list, which has the files of a directory that it can
// import a package from.
func TestLeavesOut(t *testing.T) {
	for _, tc := range []struct {
		name, text string
		tags       []string
		goflags    string
		cgo        string
		want       bool
	}{
		{name: "a.go", text: "package m\n"},
		{name: "a_plan9.go", text: "package m\n", want: true},
		{name: "a.go", text: "//go:build special\n\npackage m\n", want: true},
		{name: "a.go", text: "//go:build special\n\npackage m\n", tags: []string{"special"}},
		{name: "a.go", text: "//go:build special\n\npackage m\n", goflags: "-tags=special"},
		{name: "a.go", text: "package m\n\nimport \"C\"\n", cgo: "0", want: true},
		{name: "a.go", text: "package m\n\nimport \"C\"\n", cgo: "1"},
		{name: "a_test.go", text: "package m\n"},
		{name: "a.go", text: "package m\n\nfunc {\n"},
	} {
		dir := t.TempDir()
		for name, text := range map[string]string{"go.mod": "module example.com/m\n\ngo 1.25\n", tc.name: tc.text, "b.go": "package other\n"} {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		t.Setenv("GOFLAGS", tc.goflags)
		t.Setenv("CGO_ENABLED", tc.cgo)
		o := Options{Dir: dir, Patterns: []string{"."}, Tags: tc.tags}
		listed, problem, err := FileStatus(o, tc.name)
		if err != nil {
			t.Fatal(err)
		}
		if got := LeavesOut(ReadGoEnv(o), tc.tags, filepath.Join(dir, tc.name)); got != tc.want || got != listed {
			t.Errorf("%+v: %v, go list says %v %s", tc, got, listed, problem)
		}
	}
}
