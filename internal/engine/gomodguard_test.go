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

// guardedConfig is what migrate makes of the golangci-lint configuration of
// the fixture bench/compat/gomodguard-v2.
const guardedConfig = `rules:
  gomodguard_v2/blocked-import:
    level: error
    options:
      local-replace-directives: true
      allowed:
        - module: example.com/allowed
        - { module: example.com/ORG/, match-type: prefix }
        - { module: '^example\.com/re-', match-type: regex }
        - { module: example.com/fresh, match-type: exact, version: ">= 1.0.0" }
        - { module: example.com/stale, version: ">= 1.0.0" }
        - module: example.com/old
        - module: example.com/new
        - module: example.com/forked
      blocked:
        - { module: example.com/homedir, recommendations: [os], reason: os.UserHomeDir does the same. }
        - { module: example.com/banned/, match-type: prefix, recommendations: [errors, fmt] }
        - { module: 'legacy-[a-z]+$', match-type: regex, recommendations: [errors, fmt, os], reason: It is not maintained }
        - { module: example.com/old, version: "<= 1.1.0", reason: Fixed in 1.2.0 }
        - { module: example.com/new, version: "<= 1.1.0" }
        - { module: example.com/advised, recommendations: [example.com/guarded] }
`

// guarded copies the fixture and returns a function that lints it with the
// given golyze.yaml, returning "file:line message" per issue.
func guarded(t *testing.T) (dir string, lint func(yaml, cache string) []string) {
	t.Helper()
	dir = t.TempDir()
	if err := os.CopyFS(dir, os.DirFS(filepath.Join("..", "..", "bench", "compat", "gomodguard-v2"))); err != nil {
		t.Fatal(err)
	}
	return dir, func(yaml, cache string) []string {
		t.Helper()
		writeTree(t, dir, map[string]string{"golyze.yaml": yaml})
		cfg, err := config.Load(filepath.Join(dir, "golyze.yaml"), Presets)
		if err != nil {
			t.Fatal(err)
		}
		res, err := Run(Options{Dir: dir, Patterns: []string{"./..."}, Config: cfg, CacheDir: cache})
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, is := range res.Issues {
			rel, _ := filepath.Rel(dir, is.Pos.Filename)
			out = append(out, fmt.Sprintf("%s:%d %s", rel, is.Pos.Line, is.Text))
		}
		slices.Sort(out)
		return out
	}
}

// TestGomodguardV2 checks the findings on a fixture against those of
// golangci-lint, which `go run ./bench compat` compares on the same one.
func TestGomodguardV2(t *testing.T) {
	_, lint := guarded(t)
	blocked := func(line int, module, why string) string {
		return fmt.Sprintf("main.go:%d import of package `%s` is blocked because %s", line, module, why)
	}
	const listed, unlisted = "the module is in the blocked modules list. ", "the module is not in the allowed modules list."
	want := []string{
		blocked(5, "example.com/advised", unlisted),
		blocked(7, "example.com/banned/one", listed+"`errors` and `fmt` are recommended modules."),
		blocked(8, "example.com/forked", "the module has a local replace directive."),
		blocked(10, "example.com/homedir", listed+"`os` is a recommended module. os.UserHomeDir does the same."),
		blocked(11, "example.com/legacy-one", listed+"`errors`, `fmt` and `os` are recommended modules. It is not maintained."),
		blocked(13, "example.com/old", listed+"version `v1.1.0` is blocked because it does not meet the version constraint `<=1.1.0`. Fixed in 1.2.0."),
		blocked(16, "example.com/stale", "version `v0.5.0` does not meet the allowed version constraint `>=1.0.0`."),
		blocked(17, "example.com/unlisted", unlisted),
	}
	slices.Sort(want)
	if got := lint(guardedConfig, t.TempDir()); !slices.Equal(got, want) {
		t.Errorf("issues\n%q\nwant\n%q", got, want)
	}
}

// TestGomodguardV2Cache checks that a run with a warm cache sees an edit of
// go.mod, and one of the go.mod of a directory that replaces a module.
func TestGomodguardV2Cache(t *testing.T) {
	dir, lint := guarded(t)
	warm := t.TempDir()
	lint(guardedConfig, warm)
	edit := func(name, old, new string) {
		t.Helper()
		path := filepath.Join(dir, name)
		data, err := os.ReadFile(path)
		if err != nil || !strings.Contains(string(data), old) {
			t.Fatal(name, "has no", old, err)
		}
		writeTree(t, dir, map[string]string{name: strings.Replace(string(data), old, new, 1)})
	}
	for _, step := range []struct {
		file, old, new string
		findings       int
	}{
		{"go.mod", "example.com/new v1.2.0", "example.com/new v1.0.5", 9},
		{"deps/forked/go.mod", "module example.com/fork", "module example.com/forked", 8},
	} {
		edit(step.file, step.old, step.new)
		got, fresh := lint(guardedConfig, warm), lint(guardedConfig, t.TempDir())
		if !slices.Equal(got, fresh) || len(got) != step.findings {
			t.Errorf("after an edit of %s: warm\n%q\nfresh, with %d findings\n%q", step.file, got, step.findings, fresh)
		}
	}
}

// TestGomodguardV2Nested checks that of a blocked module and one nested in it,
// the nearer one reports, every time.
func TestGomodguardV2Nested(t *testing.T) {
	dir := t.TempDir()
	writeTree(t, dir, map[string]string{
		"go.mod": "module example.com/m\n\ngo 1.24\n\nrequire (\n\texample.com/sdk v1.0.0\n\texample.com/sdk/s3 v1.0.0\n)\n\n" +
			"replace (\n\texample.com/sdk => ./deps/sdk\n\texample.com/sdk/s3 => ./deps/s3\n)\n",
		"deps/sdk/go.mod": "module example.com/sdk\n\ngo 1.24\n",
		"deps/sdk/a/a.go": "package a\n",
		"deps/s3/go.mod":  "module example.com/sdk/s3\n\ngo 1.24\n",
		"deps/s3/s3.go":   "package s3\n",
		"m.go":            "package m\n\nimport (\n\t_ \"example.com/sdk/a\"\n\t_ \"example.com/sdk/s3\"\n)\n",
		"golyze.yaml": "rules:\n  gomodguard_v2/blocked-import:\n    level: error\n    options:\n      blocked:\n" +
			"        - { module: example.com/sdk, reason: outer }\n        - { module: example.com/sdk/s3, reason: inner }\n",
	})
	cfg, err := config.Load(filepath.Join(dir, "golyze.yaml"), Presets)
	if err != nil {
		t.Fatal(err)
	}
	for range 20 {
		res, err := Run(Options{Dir: dir, Patterns: []string{"./..."}, Config: cfg, CacheDir: t.TempDir()})
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, is := range res.Issues {
			got = append(got, is.Text[strings.LastIndex(is.Text, " ")+1:])
		}
		if want := []string{"outer.", "inner."}; !slices.Equal(got, want) {
			t.Fatalf("reasons %q, want %q", got, want)
		}
	}
}

// TestGomodguardV2ReplacementWithoutModule checks that a replacement by a
// directory whose go.mod has no module line does not make gomodguard panic.
func TestGomodguardV2ReplacementWithoutModule(t *testing.T) {
	dir := t.TempDir()
	writeTree(t, dir, map[string]string{
		"go.mod":       "module example.com/m\n\ngo 1.24\n\nreplace example.com/unused => ./empty\n",
		"empty/go.mod": "",
		"m.go":         "package m\n",
		"golyze.yaml":  "rules:\n  gomodguard_v2/blocked-import:\n    level: error\n    options: { local-replace-directives: true }\n",
	})
	cfg, err := config.Load(filepath.Join(dir, "golyze.yaml"), Presets)
	if err != nil {
		t.Fatal(err)
	}
	res, err := Run(Options{Dir: dir, Patterns: []string{"./..."}, Config: cfg, CacheDir: t.TempDir()})
	if err != nil || len(res.Errors) > 0 {
		t.Fatal(err, res.Errors)
	}
}
