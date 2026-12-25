package engine

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/golyze/golyze/internal/config"
)

// overlaid has findings that golyze places by the text of a file, in files
// whose lines the overlay moves.
var overlaid = map[string]string{
	"go.mod": "module example.com/m\n\ngo 1.27\n",
	"golyze.yaml": `rules:
  golyze/unused-suppression: error
  govet/assign: error
  modernize/any: error
  staticcheck/SA4000: error
  staticcheck/SA4017: error
  staticcheck/ST1005: error
  unused/unused-object: error
  local/c-call: error
`,
	".golyze/rules/c-call.yaml": "{ message: '{x}', hint: h, pattern: int($x) }\n",
	"a.go": `package m

import (
	"errors"
	"strings"
)

var errNo = errors.New("No.")

func F(name string) (interface{}, error) {
	name = name
	strings.ToUpper(name)
	strings.ToLower(name) //golyze:ignore staticcheck/SA4017 -- on purpose
	//golyze:ignore staticcheck/SA4017 -- nothing is here
	return name == name, errNo
}

func unused() {}
`,
	"c.go": "package m\n\n/*\nstatic int one(void) { return 1; }\n*/\nimport \"C\"\n\nimport \"strings\"\n\nfunc one() int {\n\tstrings.ToUpper(\"one\")\n\treturn int(C.one())\n}\n",
}

// A run with Edited reports what one does with the same files on disk, and
// leaves nothing in the cache that a run without it would report.
func TestOverlay(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	write := func(name, content string) {
		t.Helper()
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for name, content := range overlaid {
		write(name, content)
	}
	cacheDir := t.TempDir()
	run := func(cacheDir string, overlay map[string][]byte) []string {
		t.Helper()
		cfg, err := config.Load(filepath.Join(dir, "golyze.yaml"), Presets)
		if err != nil {
			t.Fatal(err)
		}
		res, err := Run(Options{Dir: dir, Config: cfg, CacheDir: cacheDir, Edited: overlay})
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Errors) > 0 {
			t.Fatal(res.Errors)
		}
		var out []string
		for _, is := range res.Issues {
			out = append(out, fmt.Sprintf("%s:%d:%d %s %s", filepath.Base(is.Pos.Filename), is.Pos.Line, is.Pos.Column, is.Rule, is.Text))
		}
		slices.Sort(out)
		return out
	}
	const added = "// One.\n// Two.\n// Three.\n\n"
	overlay := map[string][]byte{}
	for _, name := range []string{"a.go", "c.go"} {
		overlay[filepath.Join(dir, name)] = []byte(added + overlaid[name])
	}

	before := run(cacheDir, nil)
	with := run(cacheDir, overlay)
	if after := run(cacheDir, nil); !slices.Equal(before, after) {
		t.Errorf("a run without the overlay reports %s\nbefore it, one did %s", strings.Join(after, "\n"), strings.Join(before, "\n"))
	}
	for name, content := range overlay {
		write(strings.TrimPrefix(name, dir), string(content))
	}
	// First with the cache that the overlay ran with.
	for _, cacheDir := range []string{cacheDir, ""} {
		if want := run(cacheDir, nil); !slices.Equal(with, want) {
			t.Errorf("with the overlay:\n%s\nwith the files on disk (cache %q):\n%s", strings.Join(with, "\n"), cacheDir, strings.Join(want, "\n"))
		}
	}
	for _, linter := range []string{"golyze", "govet", "local", "modernize", "staticcheck", "unused"} {
		if !slices.ContainsFunc(with, func(s string) bool { return strings.Contains(s, " "+linter+"/") }) {
			t.Errorf("no finding of %s", linter)
		}
	}
}
