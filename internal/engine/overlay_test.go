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

// overlaid has a finding of every linter that reads files from the disk by
// itself, in files whose lines the overlay moves.
var overlaid = map[string]string{
	"go.mod": "module example.com/m\n\ngo 1.27\n\nrequire example.com/dep v0.0.0\n\nreplace example.com/dep => ./dep\n",
	"golyze.yaml": `rules:
  bodyclose/unclosed-body: error
  dupl/duplicate-code: { level: error, options: { threshold: 20 } }
  errcheck/unchecked-error: error
  exhaustruct_v5/missing-struct-fields: error
  gocritic/uncheckedInlineErr: error
  godot/comment-period: error
  gomodguard/blocked-import: { level: error, options: { blocked: { modules: [{ example.com/dep: { reason: no } }] } } }
  lll/long-line: { level: error, options: { line-length: 60 } }
  local/c-call: error
`,
	".golyze/rules/c-call.yaml": "{ message: '{x}', hint: h, pattern: int($x) }\n",
	"dep/go.mod":                "module example.com/dep\n\ngo 1.27\n",
	"dep/dep.go":                "package dep\n\nfunc F() {}\n",
	"a.go": `package m

import (
	"net/http"
	"os"

	"example.com/dep"
)

type t struct{ a, b int }

const long = "this is a line that is longer than the limit of 60 allows"

// F has no period
func F(name string, other error) error {
	dep.F()
	_ = t{a: 1}
	os.Remove("y")
	os.Remove("x") //nolint:errcheck
	if err := os.Remove(name); other != nil {
		return err
	}
	return nil
}

//bodyclose:handled
func handled(url string) { _, _ = http.Get(url) }

func open(url string) { _, _ = http.Get(url) }
`,
	"b.go": "package m\n\nfunc a" + duplicated + "\nfunc b" + duplicated,
	"c.go": "package m\n\n/*\nstatic int one(void) { return 1; }\n*/\nimport \"C\"\n\nimport \"os\"\n\nfunc one() int {\n\tos.Remove(\"one\")\n\treturn int(C.one())\n}\n",
}

const duplicated = "(n int) int {\n\tif n > 1 {\n\t\tn = n * 2\n\t}\n\tfor i := 0; i < n; i++ {\n\t\tn = n - i\n\t}\n\treturn n\n}\n"

// A run with an overlay reports what one does with the same files on disk, and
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
		res, err := Run(Options{Dir: dir, Config: cfg, CacheDir: cacheDir, Overlay: overlay})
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
	for _, name := range []string{"a.go", "b.go", "c.go"} {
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
	for _, linter := range []string{"bodyclose", "dupl", "errcheck", "exhaustruct_v5", "gocritic", "godot", "gomodguard", "lll", "local"} {
		if !slices.ContainsFunc(with, func(s string) bool { return strings.Contains(s, " "+linter+"/") }) {
			t.Errorf("no finding of %s", linter)
		}
	}
}
