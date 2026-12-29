package engine

import (
	"context"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/golyze/golyze/internal/config"
)

// editingGolyze lints nothing, and a file changes after it has read it.
type editingGolyze struct {
	edit func()
	runs int
}

func (*editingGolyze) Find([]string) (string, error) { return "golyze", nil }

func (e *editingGolyze) Run(context.Context, string, Options) (*Part, error) {
	e.runs++
	e.edit()
	return &Part{Packages: map[string]storedOutcome{"example.com/m/a": {Outcome: outcome{Standing: analyzed}}}}, nil
}

// The next run must see an edit made while another golyze lints the file.
func TestEditDuringPart(t *testing.T) {
	dir, cacheDir := t.TempDir(), t.TempDir()
	writeTree(t, dir, map[string]string{
		"go.mod":                 "module example.com/m\n\ngo 1.27\n",
		".golyze.yaml":           "rules: {}\n",
		"m.go":                   "package m\n",
		"a/a.go":                 "package a\n",
		"a/.golyze.yaml":         "rules:\n  local/r: error\n",
		"a/.golyze/rules/go.mod": "module r\n",
	})
	other := &editingGolyze{edit: func() {}}
	run := func() {
		t.Helper()
		if _, err := Run(Options{Dir: dir, Configs: config.Nearest(Presets), CacheDir: cacheDir, Golyzes: other}); err != nil {
			t.Fatal(err)
		}
	}
	for want, edit := range []string{"package a\n\nvar first int\n", "package a\n\nvar second int\n"} {
		other.edit = func() { writeTree(t, dir, map[string]string{filepath.Join("a", "a.go"): edit}) }
		run()
		if other.runs != want+1 {
			t.Fatalf("%d runs of the other golyze, want %d", other.runs, want+1)
		}
	}
	other.edit = func() {}
	run()
	if other.runs != 3 {
		t.Error("the edit made during the second run is lost")
	}
	run()
	if other.runs != 3 {
		t.Error("a run without changes ran the other golyze")
	}
}

// slowGolyze finds nothing in a, which is an error, while the one for b runs.
type slowGolyze struct {
	started chan struct{}
	ended   atomic.Bool
}

func (*slowGolyze) Find(dirs []string) (string, error) { return dirs[0], nil }

func (s *slowGolyze) Run(ctx context.Context, bin string, _ Options) (*Part, error) {
	if strings.Contains(filepath.ToSlash(bin), "/a/") {
		<-s.started
		return &Part{}, nil
	}
	close(s.started)
	<-ctx.Done()
	time.Sleep(100 * time.Millisecond)
	s.ended.Store(true)
	return nil, ctx.Err()
}

// What the golyzes read can change as soon as the run is over.
func TestFailedRunWaitsForItsParts(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{"go.mod": "module example.com/m\n\ngo 1.27\n"}
	for _, name := range []string{"a", "b"} {
		files[name+"/x.go"] = "package " + name + "\n"
		files[name+"/.golyze.yaml"] = "rules:\n  local/r: error\n"
		files[name+"/.golyze/rules/go.mod"] = "module r\n"
	}
	writeTree(t, dir, files)
	other := &slowGolyze{started: make(chan struct{})}
	_, err := Run(Options{Dir: dir, Configs: config.Nearest(Presets), Golyzes: other, Procs: 8})
	if err == nil || !strings.Contains(err.Error(), "did not lint") {
		t.Errorf("got %v", err)
	}
	if !other.ended.Load() {
		t.Error("a golyze of the run was still running")
	}
}
