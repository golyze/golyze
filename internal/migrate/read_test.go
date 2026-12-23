package migrate_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/engine"
	"github.com/golyze/golyze/internal/migrate"
)

func TestFind(t *testing.T) {
	dir := t.TempDir()
	if p, err := migrate.Find(dir); err == nil || !strings.Contains(err.Error(), "-config") {
		t.Errorf("empty directory: %q, %v", p, err)
	}
	// Each comes before the ones added earlier.
	for _, name := range []string{".golangci.yml", ".golangci.yaml", ".golangci.toml", ".golangci.json"} {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0o644); err != nil {
			t.Fatal(err)
		}
		if p, err := migrate.Find(dir); err != nil || filepath.Base(p) != name {
			t.Errorf("got %q, %v, want %s", p, err, name)
		}
	}
}

func TestReadSaysWhatToDoNext(t *testing.T) {
	for _, tc := range []struct{ name, content, want string }{
		{".golangci.toml", "version = \"2\"\n", "with -config .golangci.yml"},
		{".golangci.json", `{"version": "2"}`, "with -config .golangci.yml"},
		{".golangci.yml", "linters:\n  enable: [errcheck]\n", "`golangci-lint migrate`"},
		// Version 1 allowed other types, which must not be what fails.
		{".golangci.yaml", "run:\n  tests: 1\nlinters:\n  exclusions: []\n", "`golangci-lint migrate`"},
	} {
		p := filepath.Join(t.TempDir(), tc.name)
		if err := os.WriteFile(p, []byte(tc.content), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := migrate.Read(p); err == nil || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), tc.name) {
			t.Errorf("%s: %v, want it to mention %q", tc.name, err, tc.want)
		}
	}
}

// TestConvertExhaustructPatterns covers settings that made the conversion
// panic.
func TestConvertExhaustructPatterns(t *testing.T) {
	g, err := migrate.Parse([]byte(`version: "2"
linters:
  default: none
  enable: [exhaustruct_v5]
  settings:
    exhaustruct_v5:
      enforce-patterns: ['.+\.Config$']
      ignore-patterns: ['.+/cobra\.Command$']
`))
	if err != nil {
		t.Fatal(err)
	}
	res, err := migrate.Convert(g, migrate.Options{})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "golyze.yaml")
	if err := os.WriteFile(path, res.YAML, 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path, engine.Presets)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := engine.Checks(cfg); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`.+\.Config$`, `.+/cobra\.Command$`} {
		if !strings.Contains(string(res.YAML), want) {
			t.Errorf("%s is missing:\n%s", want, res.YAML)
		}
	}
	if len(notes(res, false)) > 0 {
		t.Errorf("report: %q", notes(res, false))
	}
}
