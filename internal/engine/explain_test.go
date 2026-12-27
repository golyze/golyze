package engine

import (
	"os"
	"path/filepath"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/linters"
)

// Every option that Explain lists is one .golyze.yaml takes.
func TestExplainedOptionsAreAccepted(t *testing.T) {
	c, err := config.Default(t.TempDir(), Presets)
	if err != nil {
		t.Fatal(err)
	}
	rules := map[string]any{}
	for _, l := range linters.All() {
		for _, chk := range l.Checks {
			x, err := Explain(t.TempDir(), c, chk.ID())
			if err != nil {
				t.Fatalf("%s: %v", chk.ID(), err)
			}
			if len(x.Options) == 0 || !x.Settable {
				continue
			}
			options := map[string]any{}
			for _, o := range x.Options {
				options[o.Name] = o.Default
			}
			rules[chk.ID()] = map[string]any{"level": "error", "options": options}
		}
	}
	data, err := yaml.Marshal(map[string]any{"rules": rules})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), ".golyze.yaml")
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	if c, err = config.Load(path, Presets); err != nil {
		t.Fatal(err)
	}
	if _, err := Checks(c); err != nil {
		t.Error(err)
	}
}
