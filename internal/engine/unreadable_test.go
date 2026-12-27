package engine

import (
	"fmt"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/golyze/golyze/internal/config"
)

// A run fails for a Go file that go cannot read, and names it, but not for one
// that go never opens. Below a directory, go says other things about files that
// were not just written.
func TestUnreadableGoFiles(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("permissions do not keep this user from reading")
	}
	useIdentRules(t)
	link := func(name, to string) func(*testing.T, string) {
		return func(t *testing.T, dir string) {
			if err := os.Symlink(to, filepath.Join(dir, name)); err != nil {
				t.Fatal(err)
			}
		}
	}
	locked := func(name string) func(*testing.T, string) {
		return func(t *testing.T, dir string) {
			if err := os.WriteFile(filepath.Join(dir, name), []byte("package b\n"), 0); err != nil {
				t.Fatal(err)
			}
		}
	}
	source := func(name, content string) func(*testing.T, string) {
		return func(t *testing.T, dir string) { writeTree(t, dir, map[string]string{name: content}) }
	}
	const malformed = "//go:build linux ||\n\npackage b\n\nvar bad3 int\n"
	socket := func(t *testing.T, dir string) {
		// The whole path can be too long for a socket.
		t.Chdir(dir)
		l, err := net.Listen("unix", "x.go")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = l.Close() })
	}
	stopOnMemory(t)
	both := []string{"a.go:3:5 local/bad bad1", "b/b.go:3:5 local/bad bad2"}
	for _, tc := range []struct {
		name string
		add  func(*testing.T, string) // to the directory of b
		// twoNames gives go another error for b.
		twoNames bool
		goflags  string
		ignores  string
		// fails is what the error has to contain, with ROOT for the module.
		fails string
	}{
		{name: "dangling link", add: link("x.go", "nowhere"), fails: "open ROOT/b/x.go: "},
		{name: "dangling link beside another error", add: link("x.go", "nowhere"), twoNames: true, fails: "open ROOT/b/x.go: "},
		{name: "link to itself", add: link("x.go", "x.go"), fails: "open ROOT/b/x.go: "},
		{name: "link to a directory", add: link("x.go", ".")},
		{name: "socket", add: socket, fails: "open ROOT/b/x.go: "},
		{name: "device", add: link("x.go", "/dev/zero"), fails: "read ROOT/b/x.go: unexpected NUL"},
		{name: "device in a test", add: link("x_test.go", "/dev/zero"), fails: "read ROOT/b/x_test.go: unexpected NUL"},
		{name: "device beside another error", add: link("x.go", "/dev/zero"), twoNames: true, fails: "read ROOT/b/x.go: unexpected NUL"},
		{name: "device that the name leaves out", add: link("x_windows.go", "/dev/zero")},
		{name: "malformed build constraint", add: source("x.go", malformed), fails: "go list: b/x.go: parsing //go:build line: "},
		{name: "malformed build constraint of a test", add: source("x_test.go", malformed), fails: "go list: b/x_test.go: parsing //go:build line: "},
		{name: "malformed build constraint of the only file", add: source("b.go", malformed), fails: "go list: b/b.go: parsing //go:build line: "},
		{name: "malformed build constraint that ignores names", add: source("x.go", malformed), ignores: "ignores: [b/x.go]\n", fails: "go list: b/x.go: parsing //go:build line: "},
		{name: "malformed build constraint that the name leaves out", add: source("x_windows.go", malformed), twoNames: true},
		{name: "NUL", add: source("x.go", "package b\n\nimport \"os\"\x00\n"), fails: "read ROOT/b/x.go: unexpected NUL"},
		{name: "dangling link that the name leaves out", add: link("x_windows.go", "nowhere"), twoNames: true},
		{name: "unreadable file that the name leaves out", add: locked("x_windows.go"), twoNames: true},
		{name: "unreadable file that a tag of GOFLAGS puts in by its name", add: locked("x_windows.go"), goflags: "-tags=windows", fails: "open ROOT/b/x_windows.go: permission denied"},
		{name: "unreadable only file that a tag of GOFLAGS puts in by its name", add: func(t *testing.T, dir string) {
			if err := os.Remove(filepath.Join(dir, "b.go")); err != nil {
				t.Fatal(err)
			}
			locked("x_windows.go")(t, dir)
		}, goflags: "-tags=windows", fails: "open ROOT/b/x_windows.go: permission denied"},
		{name: "unreadable file", add: locked("x.go"), fails: "open ROOT/b/x.go: permission denied"},
		{name: "unreadable file that ignores names", add: locked("x.go"), ignores: "ignores: [b/x.go]\n", fails: "open ROOT/b/x.go: permission denied"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			files := map[string]string{
				"go.mod":       "module example.com/m\n\ngo 1.25\n",
				".golyze.yaml": identRules + tc.ignores,
				"a.go":         "package m\n\nvar bad1 int\n",
				"b/b.go":       "package b\n\nvar bad2 int\n",
			}
			if tc.twoNames {
				files["b/other.go"] = "package other\n"
			}
			writeTree(t, dir, files)
			tc.add(t, filepath.Join(dir, "b"))
			if tc.goflags != "" {
				t.Setenv("GOFLAGS", tc.goflags)
			}
			cfg, err := config.Load(filepath.Join(dir, ".golyze.yaml"), Presets)
			if err != nil {
				t.Fatal(err)
			}
			res, err := Run(Options{Dir: dir, Patterns: []string{"./..."}, Config: cfg})
			// After its index has the package, too.
			old := time.Now().Add(-time.Hour)
			if err := filepath.WalkDir(dir, func(name string, _ fs.DirEntry, _ error) error {
				_ = os.Chtimes(name, old, old) // a link can lead nowhere
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			if _, later := Run(Options{Dir: dir, Patterns: []string{"./..."}, Config: cfg}); fmt.Sprint(later) != fmt.Sprint(err) {
				t.Errorf("error %v with files that were just written, and %v later", err, later)
			}
			if tc.fails != "" {
				if want := strings.ReplaceAll(tc.fails, "ROOT", dir); err == nil || !strings.Contains(err.Error(), want) {
					t.Errorf("error %v, want one with %q", err, want)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, is := range res.Issues {
				if is.Linter != "typecheck" {
					rel, _ := filepath.Rel(dir, is.Pos.Filename)
					got = append(got, fmt.Sprintf("%s:%d:%d %s %s", filepath.ToSlash(rel), is.Pos.Line, is.Pos.Column, is.Rule, is.Text))
				}
			}
			slices.Sort(got)
			if !tc.twoNames && !slices.Equal(got, both) {
				t.Errorf("got %q, want %q", got, both)
			}
		})
	}
}

// A device can be the target itself, and one that the build leaves out is named
// as such.
func TestDeviceAsTarget(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no /dev/zero")
	}
	stopOnMemory(t)
	dir := t.TempDir()
	writeTree(t, dir, map[string]string{"go.mod": "module example.com/m\n\ngo 1.25\n", "a.go": "package m\n"})
	for _, name := range []string{"x.go", "x_windows.go"} {
		if err := os.Symlink("/dev/zero", filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	cfg, err := config.Default(dir, Presets)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Run(Options{Dir: dir, Patterns: []string{"x.go"}, Config: cfg}); err == nil || !strings.Contains(err.Error(), "x.go: unexpected NUL") {
		t.Errorf("error %v, want one that names x.go", err)
	}
	if err := os.Remove(filepath.Join(dir, "x.go")); err != nil {
		t.Fatal(err)
	}
	res, err := Run(Options{Dir: dir, Patterns: []string{"x_windows.go"}, Config: cfg})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Unlinted) != 1 || filepath.Base(res.Unlinted[0].Filename) != "x_windows.go" {
		t.Errorf("unlinted %v, want x_windows.go", res.Unlinted)
	}
}

// go lists no package in a directory where the build leaves every file out. A run
// with a cache hashes these files, to see an edit that brings the package back.
func TestDeviceWithoutPackage(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no /dev/zero")
	}
	stopOnMemory(t)
	dir := t.TempDir()
	writeTree(t, dir, map[string]string{"go.mod": "module example.com/m\n\ngo 1.25\n", "a.go": "package m\n", "b/y_windows.go": "package b\n"})
	device := filepath.Join(dir, "b", "x_windows.go")
	if err := os.Symlink("/dev/zero", device); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Default(dir, Presets)
	if err != nil {
		t.Fatal(err)
	}
	o := Options{Dir: dir, Patterns: []string{"./..."}, Config: cfg, CacheDir: t.TempDir()}
	for range 2 {
		if _, err := Run(o); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Remove(device); err != nil {
		t.Fatal(err)
	}
	writeTree(t, dir, map[string]string{"b/x.go": "package b\n\nvar x int = \"a\"\n"})
	res, err := Run(o)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Issues) != 1 {
		t.Errorf("issues %v, want the type error of the file that came instead of the device", res.Issues)
	}
}

// stopOnMemory ends the tests when they take memory as reading /dev/zero does,
// several GB per second, before the machine runs out of it.
func stopOnMemory(t *testing.T) {
	var before runtime.MemStats
	runtime.ReadMemStats(&before)
	done := make(chan struct{})
	t.Cleanup(func() { close(done) })
	go func() {
		for {
			select {
			case <-done:
				return
			case <-time.After(20 * time.Millisecond):
			}
			var now runtime.MemStats
			if runtime.ReadMemStats(&now); now.Sys > before.Sys+4<<30 {
				panic("a file is read without end")
			}
		}
	}()
}
