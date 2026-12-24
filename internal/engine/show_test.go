package engine

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/golyze/golyze/internal/config"
)

// TestShow compares what Show says of a file with what a run reports on it,
// for every rule of a configuration with extends and overrides, and checks
// the places it names.
func TestShow(t *testing.T) {
	dir := t.TempDir()
	const body = `import (
	"fmt"
	"os"
	"regexp"
	"time"
)

func %s(n int) {
	regexp.MustCompile("(")
	os.Remove("x")
	v := 1
	v = 2
	fmt.Println(v)
	fmt.Printf("%%d\n", "s")
	_ = time.Now()
	if n > 0 {
		return
	}
}
`
	writeTree(t, dir, map[string]string{
		"go.mod": "module example.com/m\n\ngo 1.25\n",
		"golyze.yaml": `extends:
  - golyze:recommended
  - ./lint/base.yaml
rules:
  errcheck/unchecked-error: error
  local/now: warning
  ineffassign/ineffectual-assignment: off
overrides:
  - files: ["**/*_test.go"]
    rules:
      errcheck/unchecked-error: off
      ineffassign/ineffectual-assignment: error
      local/now: shadow
      gocyclo/high-complexity: { level: warning, options: { min-complexity: 0 } }
ignores: [gen/**]
`,
		"lint/base.yaml": `rules:
  gocyclo/high-complexity:
    level: warning
    options: { min-complexity: 1 }
  govet/printf: shadow
`,
		".golyze/rules/now.yaml": "message: no time.Now\nhint: use a clock\npattern: time.Now()\n",
		"a.go":                   "package m\n\n" + fmt.Sprintf(body, "A"),
		"a_test.go":              "package m\n\n" + fmt.Sprintf(body, "B"),
		"gen/g.go":               "package gen\n",
	})
	cfg, err := config.Load(filepath.Join(dir, "golyze.yaml"), Presets)
	if err != nil {
		t.Fatal(err)
	}
	places := map[string]map[string]string{
		"a.go": {
			"errcheck/unchecked-error":           "golyze.yaml:5",
			"gocyclo/high-complexity":            "lint/base.yaml:2 extended",
			"govet/printf":                       "lint/base.yaml:5 extended",
			"ineffassign/ineffectual-assignment": "golyze.yaml:7",
			"local/now":                          "golyze.yaml:6",
			"staticcheck/SA1000":                 "golyze:recommended",
			"staticcheck/SA5009":                 "golyze:recommended",
		},
		"a_test.go": {
			"errcheck/unchecked-error":           "golyze.yaml:11 **/*_test.go",
			"gocyclo/high-complexity":            "golyze.yaml:14 **/*_test.go",
			"govet/printf":                       "lint/base.yaml:5 extended",
			"ineffassign/ineffectual-assignment": "golyze.yaml:12 **/*_test.go",
			"local/now":                          "golyze.yaml:13 **/*_test.go",
			"staticcheck/SA1000":                 "golyze:recommended **/*_test.go",
			"staticcheck/SA5009":                 "golyze:recommended",
		},
	}
	res, err := Run(Options{Dir: dir, Config: cfg})
	if err != nil {
		t.Fatal(err)
	}
	for file, want := range places {
		shown, err := Show(dir, cfg, filepath.Join(dir, file))
		if err != nil {
			t.Fatal(err)
		}
		reported := map[string]string{}
		for _, is := range res.Issues {
			if is.Pos.Filename == filepath.Join(dir, file) {
				reported[is.Rule] = is.Level
			}
		}
		for _, r := range shown.Rules {
			p, ok := want[r.ID]
			if !ok {
				continue
			}
			delete(want, r.ID)
			if got := placeText(dir, r.Place); got != p {
				t.Errorf("%s: %s set at %q, want %q", file, r.ID, got, p)
			}
			level := r.Level.String()
			if r.Level == config.Off {
				level = ""
			}
			if reported[r.ID] != level {
				t.Errorf("%s: %s shown at %q, reported at %q", file, r.ID, r.Level, reported[r.ID])
			}
			delete(reported, r.ID)
			if r.ID == "gocyclo/high-complexity" {
				limit := map[string]int{"a.go": 1, "a_test.go": 0}[file]
				if len(r.Options) != 1 || r.Options[0].Value != limit || placeText(dir, r.Options[0].Place) != p {
					t.Errorf("%s: gocyclo options %+v", file, r.Options)
				}
			}
		}
		if len(want) > 0 || len(reported) > 0 {
			t.Errorf("%s: not shown: %v, reported but not shown: %v", file, want, reported)
		}
	}
	shown, err := Show(dir, cfg, filepath.Join(dir, "gen", "g.go"))
	if err != nil {
		t.Fatal(err)
	}
	if want := `ignores "gen/**" (golyze.yaml:15)`; shown.NotLinted != want || len(shown.Rules) > 0 {
		t.Errorf("ignored file: %q with %d rules, want %q", shown.NotLinted, len(shown.Rules), want)
	}
}

// The places of a note are seen from the directory of the run.
func TestShowFromSubdirectory(t *testing.T) {
	dir := t.TempDir()
	writeTree(t, dir, map[string]string{
		"go.mod":      "module example.com/m\n\ngo 1.25\n\nignore ./tools\n",
		"golyze.yaml": "ignores: [gen/**]\n",
		"gen/g.go":    "package gen\n",
		"tools/t.go":  "package tools\n",

		"testdata/go.mod/x.go": "package x\n",
		"testdata/t.go":        "package testdata\n",
	})
	cfg, err := config.Load(filepath.Join(dir, "golyze.yaml"), Presets)
	if err != nil {
		t.Fatal(err)
	}
	shown, err := Show(filepath.Join(dir, "gen"), cfg, filepath.Join(dir, "gen", "g.go"))
	if err != nil {
		t.Fatal(err)
	}
	if want := `ignores "gen/**" (../golyze.yaml:1)`; shown.NotLinted != want {
		t.Errorf("ignored file: %q, want %q", shown.NotLinted, want)
	}
	// Reached through a symbolic link, the file is still the one ignored.
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	if shown, err = Show(dir, cfg, filepath.Join(link, "gen", "g.go")); err != nil {
		t.Fatal(err)
	}
	if want := `ignores "gen/**" (golyze.yaml:1)`; shown.NotLinted != want {
		t.Errorf("through a link: %q, want %q", shown.NotLinted, want)
	}
	if shown, err = Show(dir, cfg, filepath.Join(dir, "tools", "t.go")); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(shown.Note, "go.mod") {
		t.Errorf("note: %q", shown.Note)
	}
	// A directory named go.mod makes no module of testdata.
	if shown, err = Show(dir, cfg, filepath.Join(dir, "testdata", "t.go")); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(shown.Note, "testdata/") {
		t.Errorf("note beside a directory named go.mod: %q", shown.Note)
	}
}

func placeText(dir string, p Place) string {
	out := p.Source
	if p.Line > 0 {
		rel, _ := filepath.Rel(dir, p.Source)
		out = fmt.Sprintf("%s:%d", filepath.ToSlash(rel), p.Line)
	}
	if p.Extended {
		out += " extended"
	}
	if len(p.Overrides) > 0 {
		out += " " + strings.Join(p.Overrides, ",")
	}
	return out
}
