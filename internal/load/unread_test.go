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
