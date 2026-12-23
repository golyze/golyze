package baseline

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/golyze/golyze/internal/config"
)

// readsOnly has now for golyze.yaml, and a go.mod with these ignore directives.
func readsOnly(now *config.Config, ignores ...string) func(string) (*config.Config, error) {
	return func(file string) (*config.Config, error) {
		if file != GoMod {
			return now, nil
		}
		c := &config.Config{}
		for _, pattern := range ignores {
			c.Ignores = append(c.Ignores, config.Glob{Pattern: pattern})
		}
		return c, nil
	}
}

func TestCompactGoMod(t *testing.T) {
	const approved = "config:\n  \"go.mod:ignores ./a\": ignored\n"
	now := configured(map[string]config.Level{"l/a": config.Error, "l/b": config.Error})
	for _, tc := range []struct {
		name    string
		files   map[string]string
		ignores []string
		want    string
		left    []string
	}{
		{"not approved", nil, []string{"./a"}, strict, []string{"go.mod:ignores ./a"}},
		{"approved", map[string]string{"approvals/1.yaml": approved}, []string{"./a"}, "summaries:\n  go.mod:\n    ignores:\n      - ./a\n" + strings.TrimPrefix(strict, "summaries:\n"), nil},
		{"one of two approved", map[string]string{"approvals/1.yaml": approved}, []string{"./a", "./b"}, strings.Replace(approved, "ignored", "\"ignored\"", 1) + strict, []string{"go.mod:ignores ./b"}},
		{"approved, and gone", map[string]string{"approvals/1.yaml": approved}, nil, strict, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := map[string]string{"config/summary.yaml": strict}
			for name, text := range tc.files {
				files[name] = text
			}
			root := tree(t, files)
			c, err := load(t, root).Compact(Counts{}, func(Entry, bool) bool { return false }, Configs{Read: readsOnly(now, tc.ignores...), Known: every})
			if err != nil {
				t.Fatal(err)
			}
			if err := c.Write(); err != nil {
				t.Fatal(err)
			}
			if got := strings.TrimPrefix(committed(t, root)["config/summary.yaml"], summaryComment); got != tc.want {
				t.Errorf("the summary is\n%swant\n%s", got, tc.want)
			}
			if left := entriesOfChanges(c.Weaker); !slices.Equal(left, tc.left) {
				t.Errorf("left %q, want %q", left, tc.left)
			}
		})
	}
}

// LookAround goes up to the nearest module that has the summary of a
// configuration, and past every other record.
func TestLookAround(t *testing.T) {
	top := t.TempDir()
	write := func(name, text string) {
		t.Helper()
		path := filepath.Join(top, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	around := func() []string {
		t.Helper()
		r := load(t, filepath.Join(top, "a/b/c"))
		if err := r.LookAround(nil); err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, dir := range r.AroundDirs() {
			rel, err := filepath.Rel(top, dir)
			if err != nil {
				t.Fatal(err)
			}
			out = append(out, filepath.ToSlash(rel))
		}
		return out
	}
	write("go.mod", "module m\n")
	write(".golyze/config/summary.yaml", strict)
	write("a/go.mod", "module m/a\n")
	write("a/b/.golyze/config/summary.yaml", strict)
	write("a/b/c/go.mod", "module m/a/b/c\n")
	for _, step := range []struct {
		name string
		do   func()
		want []string
	}{
		{"a record without a go.mod adds to that of the module above", func() {}, []string{"a/b", "."}},
		{"a record without a summary covers nothing", func() { write("a/.golyze/approvals/1.yaml", "violations:\n  \".:A:l/a\": 1\n") }, []string{"a/b", "."}},
		{"the nearest module with a summary is the last", func() { write("a/.golyze/config/summary.yaml", strict) }, []string{"a/b", "a"}},
		{"its own summary takes the place of those above", func() { write("a/b/c/.golyze/config/summary.yaml", strict) }, nil},
	} {
		step.do()
		if got := around(); !slices.Equal(got, step.want) {
			t.Errorf("%s: %q, want %q", step.name, got, step.want)
		}
	}
}
