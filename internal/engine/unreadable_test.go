package engine

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"

	"github.com/golyze/golyze/internal/config"
)

// A run fails for a Go file that go may not read, not for one that go never
// opens or that no permission keeps it from.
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
	socket := func(t *testing.T, dir string) {
		// The whole path can be too long for a socket.
		t.Chdir(dir)
		l, err := net.Listen("unix", "x.go")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = l.Close() })
	}
	both := []string{"a.go:3:5 local/bad bad1", "b/b.go:3:5 local/bad bad2"}
	for _, tc := range []struct {
		name string
		add  func(*testing.T, string) // to the directory of b
		// twoNames gives go another error for b.
		twoNames bool
		ignores  string
		fails    bool
	}{
		{name: "dangling link", add: link("x.go", "nowhere")},
		{name: "link to itself", add: link("x.go", "x.go")},
		{name: "socket", add: socket},
		{name: "dangling link that the name leaves out", add: link("x_windows.go", "nowhere"), twoNames: true},
		{name: "unreadable file that the name leaves out", add: locked("x_windows.go"), twoNames: true},
		{name: "unreadable file", add: locked("x.go"), fails: true},
		{name: "unreadable file that ignores names", add: locked("x.go"), ignores: "ignores: [b/x.go]\n", fails: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			files := map[string]string{
				"go.mod":      "module example.com/m\n\ngo 1.25\n",
				"golyze.yaml": identRules + tc.ignores,
				"a.go":        "package m\n\nvar bad1 int\n",
				"b/b.go":      "package b\n\nvar bad2 int\n",
			}
			if tc.twoNames {
				files["b/other.go"] = "package other\n"
			}
			writeTree(t, dir, files)
			tc.add(t, filepath.Join(dir, "b"))
			cfg, err := config.Load(filepath.Join(dir, "golyze.yaml"), Presets)
			if err != nil {
				t.Fatal(err)
			}
			res, err := Run(Options{Dir: dir, Patterns: []string{"./..."}, Config: cfg})
			if (err != nil) != tc.fails {
				t.Fatalf("error %v, want one: %v", err, tc.fails)
			}
			if err != nil {
				return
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
