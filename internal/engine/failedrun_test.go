package engine

import (
	"fmt"
	"io/fs"
	"path/filepath"
	"testing"
	"time"

	"github.com/golyze/golyze/internal/config"
)

// A test that runs golyze in its process checks the cache right after a run,
// and a write that was still going on failed it now and then.
func TestFailedRunLeavesNoWrites(t *testing.T) {
	dir, cacheDir := t.TempDir(), t.TempDir()
	files := map[string]string{
		"go.mod":                            "module example.com/m\n\ngo 1.27\n",
		".golyze.yaml":                      "extends: [golyze:recommended]\n",
		".golyze/baseline/p0/snapshot.yaml": "no baseline\n",
	}
	for i := range 200 {
		files[fmt.Sprintf("p%d/p.go", i)] = fmt.Sprintf("package p%d\n", i)
	}
	writeTree(t, dir, files)
	cfg, err := config.Load(filepath.Join(dir, ".golyze.yaml"), Presets)
	if err != nil {
		t.Fatal(err)
	}
	stored := func() int {
		n := 0
		_ = filepath.WalkDir(filepath.Join(cacheDir, "pkg"), func(_ string, d fs.DirEntry, err error) error {
			if err == nil && !d.IsDir() {
				n++
			}
			return nil
		})
		return n
	}
	if _, err := Run(Options{Dir: dir, Patterns: []string{"./..."}, Config: cfg, CacheDir: cacheDir, Baseline: true}); err == nil {
		t.Fatal("the run did not fail on its baseline")
	}
	atEnd := stored()
	time.Sleep(200 * time.Millisecond)
	if later := stored(); atEnd != later || later == 0 {
		t.Errorf("%d entries when the run returned, %d later", atEnd, later)
	}
}
