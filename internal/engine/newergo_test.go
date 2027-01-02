package engine

import (
	"cmp"
	"go/parser"
	"go/token"
	"go/types"
	"path/filepath"
	"strings"
	"testing"

	"github.com/golyze/golyze/internal/check"
	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/load"
)

func setBuiltWith(t *testing.T, v string) {
	old := builtWith
	builtWith = v
	t.Cleanup(func() { builtWith = old })
}

// A run fails for code that needs a newer Go than golyze was built with, and
// again with what the run before stored.
func TestCodeNeedsNewerGo(t *testing.T) {
	setBuiltWith(t, "go1.21.0 X:loopvar")
	for _, tc := range []struct {
		name  string
		files map[string]string
		// fails is what the error has to contain, and nothing for a run that
		// has to succeed.
		fails string
	}{
		{
			name:  "go line",
			files: map[string]string{"go.mod": "module example.com/m\n\ngo 1.22\n", "a.go": "package m\n"},
			fails: "golyze was built with go1.21.0 X:loopvar and cannot check module example.com/m, which needs go1.22: install a golyze built with go1.22 or newer",
		},
		{
			name: "build constraint",
			files: map[string]string{
				"go.mod": "module example.com/m\n\ngo 1.21\n",
				"a.go":   "package m\n",
				"b/b.go": "//go:build go1.22\n\npackage b\n",
			},
			fails: "b.go, whose build constraint needs go1.22",
		},
		{
			name: "build constraint in a dependency that reads",
			files: map[string]string{
				"go.mod":   "module example.com/m\n\ngo 1.21\n\nrequire example.com/d v0.0.0\n\nreplace example.com/d => ./d\n",
				"a.go":     "package m\n\nimport \"example.com/d\"\n\nvar A = d.D\n",
				"d/go.mod": "module example.com/d\n\ngo 1.21\n",
				"d/d.go":   "package d\n",
				"d/new.go": "//go:build go1.22\n\npackage d\n\nconst D = 1\n",
			},
		},
		{
			// A dependency without a go line is checked with the installed
			// Go, which it does not ask for.
			name: "dependency without a go line",
			files: map[string]string{
				"go.mod":   "module example.com/m\n\ngo 1.21\n\nrequire example.com/d v0.0.0\n\nreplace example.com/d => ./d\n",
				"a.go":     "package m\n\nimport \"example.com/d\"\n\nvar A = d.D\n",
				"d/go.mod": "module example.com/d\n",
				"d/d.go":   "package d\n\nimport \"fmt\"\n\nconst D = 1\n\nfunc F() { fmt.Println() }\n",
			},
		},
		{
			// The standard library of the installed Go is newer than builtWith
			// here, and golyze reads it all the same.
			name:  "newer toolchain alone",
			files: map[string]string{"go.mod": "module example.com/m\n\ngo 1.21\n", "a.go": "package m\n\nimport \"fmt\"\n\nfunc F() { fmt.Println() }\n"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writeTree(t, dir, tc.files)
			cfg, err := config.Default(dir, Presets)
			if err != nil {
				t.Fatal(err)
			}
			o := Options{Dir: dir, Patterns: []string{"./..."}, Config: cfg, CacheDir: t.TempDir()}
			for run := range 2 {
				res, err := Run(o)
				switch {
				case tc.fails != "":
					if err == nil || !strings.Contains(err.Error(), tc.fails) {
						t.Errorf("run %d: error %v, want one with %q", run, err, tc.fails)
					}
				case err != nil:
					t.Errorf("run %d: %v", run, err)
				case len(res.Issues) != 0:
					t.Errorf("run %d: issues %v", run, res.Issues)
				}
			}
		})
	}
}

// Without the Go that the go line asks for, go lists nothing. A golyze that is too old as
// well says so, but not for a go line that only a go.work or another module has.
func TestUnlistedCodeNeedsNewerGo(t *testing.T) {
	t.Setenv("GOTOOLCHAIN", "local")
	const goFails = "requires go >= 1.99"
	module := map[string]string{"go.mod": "module example.com/m\n\ngo 1.99\n", "a.go": "package m\n"}
	workspace := map[string]string{
		"go.work":      "go 1.99\n\nuse (\n\t./old\n\t./new\n)\n",
		"old/go.mod":   "module example.com/old\n\ngo 1.21\n",
		"old/a.go":     "package old\n",
		"new/go.mod":   "module example.com/new\n\ngo 1.99\n",
		"new/sub/a.go": "package sub\n",
	}
	for _, tc := range []struct {
		name      string
		builtWith string // go1.27.5 if empty
		files     map[string]string
		dir       string
		patterns  []string
		module    string // that golyze cannot check, if any
	}{
		{name: "module", files: module, module: "example.com/m"},
		{name: "golyze is new enough", builtWith: "go1.99.1", files: module},
		{name: "workspace", files: workspace, patterns: []string{"work"}, module: "example.com/new"},
		{name: "directory of a workspace", files: workspace, patterns: []string{"./new/sub"}, module: "example.com/new"},
		{name: "all below a workspace", files: workspace, patterns: []string{"./..."}, module: "example.com/new"},
		{name: "older module of a workspace", files: workspace, dir: "old", patterns: []string{"./..."}},
		{name: "newer module of a workspace", files: workspace, dir: "new", module: "example.com/new"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setBuiltWith(t, cmp.Or(tc.builtWith, "go1.27.5"))
			root := t.TempDir()
			writeTree(t, root, tc.files)
			dir := filepath.Join(root, tc.dir)
			cfg, err := config.Default(dir, Presets)
			if err != nil {
				t.Fatal(err)
			}
			_, err = Run(Options{Dir: dir, Patterns: tc.patterns, Config: cfg})
			if err == nil || !strings.Contains(err.Error(), goFails) {
				t.Fatalf("error %v, want one with %q", err, goFails)
			}
			want := "golyze was built with go1.27.5 and cannot check module " + tc.module + ", which needs go1.99: install a golyze built with go1.99 or newer, or build golyze with that Go. The go command failed too:\ngo list: "
			if got := strings.HasPrefix(err.Error(), want); got != (tc.module != "") || !got && strings.Contains(err.Error(), "golyze") {
				t.Errorf("error %v, module %q", err, tc.module)
			}
		})
	}
}

// Only a golyze of a later release can read such a standard library, so the
// packages of one are made up here.
func TestUnreadableStandardLibrary(t *testing.T) {
	setBuiltWith(t, "go1.27.5")
	fset := token.NewFileSet()
	_, syntax := parser.ParseFile(fset, "server.go", "package http\n\nfunc (\n", 0)
	unit := func(id string, parse error, typed ...string) *check.Unit {
		u := &check.Unit{Pkg: &load.Package{ID: id, PkgPath: id, Standard: true}}
		if parse != nil {
			u.ParseErrors = []error{parse}
		}
		for _, msg := range typed {
			u.TypeErrors = append(u.TypeErrors, types.Error{Fset: fset, Msg: msg})
		}
		return u
	}
	const version = "package requires newer Go version go1.28 (application built with go1.27)"
	for _, tc := range []struct {
		name      string
		toolchain string
		units     []*check.Unit
		fails     string
	}{
		{name: "read", toolchain: "go1.28rc1", units: []*check.Unit{unit("fmt", nil, version)}},
		{name: "no newer", toolchain: "go1.27.9", units: []*check.Unit{unit("net/http", syntax)}},
		{
			name: "type error", toolchain: "go1.28rc1", units: []*check.Unit{unit("crypto/x509", nil, version, "undefined: url.URL")},
			fails: "cannot read package crypto/x509 of the standard library of go1.28rc1 (-: undefined: url.URL): install a golyze built with go1.28 or newer, or build golyze with that Go. To run it with the Go it has, set GOTOOLCHAIN=go1.27.5",
		},
		{
			// What another package misses follows from the syntax error.
			name: "syntax error before type error", toolchain: "go1.28rc1",
			units: []*check.Unit{unit("crypto/x509", nil, "undefined: url.URL"), unit("net/http", syntax), unit("net/url", syntax), unit("a", nil, "undefined: x")},
			fails: "cannot read package net/http of",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var cannot unreadable
			for _, u := range tc.units {
				cannot.add(u, tc.toolchain, fset)
			}
			err := cannot.err()
			switch {
			case tc.fails == "" && err != nil:
				t.Error(err)
			case tc.fails != "" && (err == nil || !strings.Contains(err.Error(), tc.fails)):
				t.Errorf("error %v, want one with %q", err, tc.fails)
			}
		})
	}
}

// The Go that a module selects does not build a golyze with Go rules, so the
// message has to name an edit that does.
func TestNewerGoWithGoRules(t *testing.T) {
	useIdentRules(t)
	setBuiltWith(t, "go1.27.5")
	old := GoRuleModules
	GoRuleModules = []string{filepath.Join("repo", ".golyze", "rules")}
	t.Cleanup(func() { GoRuleModules = old })
	for _, tc := range []struct{ needs, toolchain, line string }{
		{"go1.28rc1", "go1.28rc1", "1.28rc1"},
		// Go has no toolchain go1.28 to download.
		{"go1.28", "go1.28.3", "1.28.3"},
		{"go1.28", "go1.28rc1 X:jsonv2", "1.28rc1"},
		{"go1.28", "go1.28.3-vendor", "1.28.3"},
		{"go1.28.0", "devel go1.29-abcdef", "1.28.0"},
	} {
		err := newerGo("check module m", tc.needs, tc.toolchain, "")
		want := "set the go line of " + filepath.Join(GoRuleModules[0], "go.mod") + " to " + tc.line + ", and golyze"
		if !strings.Contains(err.Error(), want) {
			t.Errorf("%s with %s: error %v, want one with %q", tc.needs, tc.toolchain, err, want)
		}
	}
}
