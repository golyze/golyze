package engine

import (
	"errors"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/load"
)

// goSource returns the source tree of the go command.
func goSource(t *testing.T) string {
	t.Helper()
	out, err := exec.Command("go", "env", "GOROOT").Output()
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Join(strings.TrimSpace(string(out)), "src")
}

// TestStandardLibraryIsNoTarget checks which targets golyze refuses since they name
// packages of the standard library, and that none of them is linted.
func TestStandardLibraryIsNoTarget(t *testing.T) {
	src := goSource(t)
	dir := t.TempDir()
	writeTree(t, dir, map[string]string{
		"m/go.mod":      "module example.com/m\n\ngo 1.27\n\nrequire example.com/dep v0.0.0\n\nreplace example.com/dep => ../dep\n",
		"m/m.go":        "package m\n\nimport _ \"example.com/dep\"\n",
		"m/time/t.go":   "package time\n",
		"m/x/http/h.go": "package http\n",
		"dep/go.mod":    "module example.com/dep\n\ngo 1.27\n",
		"dep/d.go":      "package dep\n",
	})
	cfg, err := config.Parse(filepath.Join(dir, ".golyze.yaml"), []byte("rules:\n  govet/printf: error\n"), Presets)
	if err != nil {
		t.Fatal(err)
	}
	lint := func(from string, patterns ...string) error {
		res, err := Run(Options{Dir: from, Patterns: patterns, Config: cfg})
		if err == nil && res.Checked == 0 {
			t.Errorf("%q in %s: nothing linted", patterns, from)
		}
		return err
	}
	text := func(err error) string {
		if err == nil {
			return ""
		}
		return err.Error()
	}
	in := filepath.Join(dir, "m")
	no := func(word, at string) string {
		return "there is no path " + word + " here, and golyze does not lint the standard library (to lint it on purpose, run golyze in " + at + ", with --config for the .golyze.yaml of another module)"
	}
	cmd := filepath.Join(src, "cmd")
	sets := func(word string) string {
		return word + " can mean the standard library too, which golyze does not lint (for all packages of the module, use ./...)"
	}
	for _, tc := range []struct {
		patterns string
		want     string
	}{
		{"net/http", no("net/http", src)},
		{"container/...", no("container/...", src)},
		{"internal/race/...", no("internal/race/...", src)},
		{"std", no("std", src)},
		{"cmd", no("cmd", cmd)},
		{"cmd/internal/bio", no("cmd/internal/bio", cmd)},
		{"vendor/golang.org/x/net/idna", no("vendor/golang.org/x/net/idna", src)},
		{"unsafe", no("unsafe", src)},
		{"expv...", no("expv...", src)},
		{".../heap", no(".../heap", src)},
		{"./... errors", no("errors", src)},
		{"errors bufio", no("errors", src) + "\n" + no("bufio", src)},
		{"all", sets("all")},
		{"...", sets("...")},
		{"net/htp", "net/htp matches no packages: there is no such path (a target is a file, a directory, or a directory with /... for all below it)"},
		{"net/htp errors", no("errors", src) + "\nnet/htp matches no packages: there is no such path (a target is a file, a directory, or a directory with /... for all below it)"},
		{"./...", ""},
		{"time", ""},
		{"example.com/m", ""},
		{"example.com/m/...", ""},
		{"example.com/dep", ""},
		{"work", ""},
		{filepath.Join(src, "errors"), ""},
	} {
		// Not in parallel: the options of a linter are those of the process.
		t.Run(tc.patterns, func(t *testing.T) {
			err := lint(in, strings.Fields(tc.patterns)...)
			_, usage := errors.AsType[*UsageError](err)
			if got := text(err); got != tc.want || usage != (tc.want != "") {
				t.Errorf("got %q\nwant %q", got, tc.want)
			}
		})
	}
	t.Run("vendor", func(t *testing.T) {
		m := t.TempDir()
		writeTree(t, m, map[string]string{
			"go.mod":             "module example.com/m\n\ngo 1.27\n\nrequire example.com/dep v1.0.0\n",
			"m.go":               "package m\n\nimport _ \"example.com/dep\"\n",
			"vendor/modules.txt": "# example.com/dep v1.0.0\n## explicit; go 1.27\nexample.com/dep\n", "vendor/example.com/dep/d.go": "package dep\n",
		})
		const want = "nosuch.go matches no packages: there is no such path (a target is a file, a directory, or a directory with /... for all below it)"
		if got := text(lint(m, "nosuch.go")); got != want {
			t.Errorf("got %q\nwant %q", got, want)
		}
	})
	for _, tc := range []struct{ dir, pattern string }{
		{src, "errors"}, {src, "container/heap"}, {filepath.Join(src, "container"), "errors"}, {filepath.Join(src, "container"), "./..."}, {cmd, "cmd/internal/bio"},
	} {
		if err := lint(tc.dir, tc.pattern); err != nil {
			t.Errorf("%s in %s: %v", tc.pattern, tc.dir, err)
		}
	}
	for _, set := range []string{"std", "all", "cmd", "..."} {
		if err := (&targets{whole: []string{set}}).refusedSets(load.Options{Dir: src}); err != nil {
			t.Errorf("%s in the source tree: %v", set, err)
		}
	}
}
