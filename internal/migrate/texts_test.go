package migrate_test

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/engine"
	"github.com/golyze/golyze/internal/migrate"
)

// textsConfig enables the rules whose options ignore what a text names.
const textsConfig = `version: "2"
linters:
  default: none
  enable: [gosec, govet, noctx, staticcheck]
  settings:
    gosec: { includes: [G115] }
    govet: { disable-all: true, enable: [shadow] }
    staticcheck: { checks: [SA1019] }
`

var textsModule = map[string]string{
	"go.mod":     "module example.com/m\n\ngo 1.27\n",
	"old/old.go": "// Package old is old.\n//\n// Deprecated: Use new.\npackage old\n\ntype T struct{}\n",
	"api/api.go": `package api

type T struct {
	// Deprecated: Use G.
	F int
}

// Deprecated: Use N.
func (*T) M() {}

// Deprecated: Use Another.
func Other() {}
`,
	"main.go": `package m

import (
	"archive/tar"
	"net/http"
	"os/exec"
	"strings"

	"example.com/m/api"
	"example.com/m/old"
)

var _ old.T

func shadowed(n int) {
	user, err := n, error(nil)
	if n > 1 {
		user := n + 1
		err := error(nil)
		_, _ = user, err
	}
	_, _ = user, err
}

func deprecated(t *api.T, h tar.Header) string {
	_ = t.F
	t.M()
	api.Other()
	_ = h.Xattrs
	return strings.Title("x")
}

func contexts() {
	_, _ = http.Get("http://localhost")
	_, _ = http.DefaultClient.Get("http://localhost")
	_ = exec.Command("true")
}

func converts(n int, u uint64) {
	_ = uint8(n)
	_ = int32(n)
	_ = int(u)
}
`,
}

// TestTextsHide excludes each finding of a module by its message, and
// expects the converted configuration to hide what the text matches and
// nothing else, both everywhere and in one file.
func TestTextsHide(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{"main2.go": strings.NewReplacer("shadowed", "shadowed2", "deprecated(", "deprecated2(", "contexts", "contexts2", "converts", "converts2").Replace(textsModule["main.go"])}
	for name, content := range textsModule {
		files[name] = content
	}
	for name, content := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// lint returns the findings as "file: message".
	lint := func(cfg string) []string {
		t.Helper()
		g, err := migrate.Parse([]byte(cfg))
		if err != nil {
			t.Fatal(err)
		}
		res, err := migrate.Convert(g, migrate.Options{ConfigDir: dir, OutDir: dir})
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Report) > 0 {
			t.Errorf("not converted: %q", res.Report)
		}
		out := filepath.Join(dir, "golyze.yaml")
		if err := os.WriteFile(out, res.YAML, 0o644); err != nil {
			t.Fatal(err)
		}
		c, err := config.Load(out, engine.Presets)
		if err != nil {
			t.Fatal(err)
		}
		found, err := engine.Run(engine.Options{Dir: dir, Patterns: []string{"./..."}, Config: c})
		if err != nil {
			t.Fatal(err)
		}
		var lines []string
		for _, is := range found.Issues {
			lines = append(lines, fmt.Sprintf("%s: %s", filepath.Base(is.Pos.Filename), is.Text))
		}
		slices.Sort(lines)
		return lines
	}
	all := lint(textsConfig)
	rules := map[string]int{}
	line := regexp.MustCompile(` at line \d+$`)
	seen := map[string]bool{}
	for _, finding := range all {
		file, text, _ := strings.Cut(finding, ": ")
		// An option cannot tell the lines apart.
		text = line.ReplaceAllString(text, "")
		if file != "main.go" || seen[text] {
			continue
		}
		seen[text] = true
		rules[strings.Fields(text)[0]]++
		expr := regexp.QuoteMeta(text)
		for _, path := range []string{"", `^main\.go$`} {
			want := slices.DeleteFunc(slices.Clone(all), func(f string) bool {
				name, msg, _ := strings.Cut(f, ": ")
				return strings.Contains(msg, text) && (path == "" || name == "main.go")
			})
			got := lint(fmt.Sprintf("%s  exclusions:\n    rules:\n      - { text: %q, path: %q, linters: [gosec, govet, noctx, staticcheck] }\n", textsConfig, expr, path))
			if !slices.Equal(got, want) {
				t.Errorf("%s in %q: got\n%s\nwant\n%s", expr, path, strings.Join(got, "\n"), strings.Join(want, "\n"))
			}
		}
	}
	if len(seen) != 14 {
		t.Errorf("%d different messages, want 14: %q", len(seen), all)
	}
}
