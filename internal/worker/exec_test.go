package worker

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/golyze/golyze/internal/cache"
)

// A golyze that is about to start another keeps its binary, of however many.
func TestHold(t *testing.T) {
	dir := t.TempDir()
	var bins []string
	for _, digit := range []string{"0", "1", "2"} {
		bin := filepath.Join(cache.Worker.In(dir), strings.Repeat(digit, 32), binFile)
		if err := os.MkdirAll(filepath.Dir(bin), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(bin, nil, 0o755); err != nil {
			t.Fatal(err)
		}
		bins = append(bins, bin)
	}
	for _, bin := range []string{bins[0], bins[0], bins[1]} {
		if !hold(bin) {
			t.Fatal("not found")
		}
		old := time.Now().Add(-10 * 24 * time.Hour)
		if err := os.Chtimes(filepath.Dir(bin), old, old); err != nil {
			t.Fatal(err)
		}
	}
	cache.Worker.KeepLast(dir, "", 1)
	cache.Trim(dir, time.Minute)
	for i, bin := range bins {
		if _, err := os.Stat(bin); (err == nil) != (i < 2) {
			t.Errorf("%s: %v", bin, err)
		}
	}
	if gone := filepath.Join(cache.Worker.In(dir), strings.Repeat("3", 32), binFile); hold(gone) {
		t.Error("holds a binary that is not there")
	}
}
