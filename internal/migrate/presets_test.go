package migrate_test

import (
	"maps"
	"math/rand/v2"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/engine"
	"github.com/golyze/golyze/internal/linters"
	"github.com/golyze/golyze/internal/migrate"
)

func TestConvertUsesPresets(t *testing.T) {
	for name, tc := range map[string]struct{ yml, want string }{
		"golangci-lint's defaults": {
			"version: \"2\"\n",
			`extends:
  - golyze:govet
  - golyze:staticcheck
rules:
  errcheck/unchecked-error: error
  ineffassign/ineffectual-assignment: error
  unused/unused-object: error
`,
		},
		"a check less, and one with options": {
			`version: "2"
linters:
  default: none
  enable: [govet]
  settings:
    govet:
      disable: [composites]
      settings:
        printf: { funcs: [Infof] }
`,
			`extends:
  - golyze:govet
rules:
  govet/composites: "off"
  govet/printf:
    level: error
    options:
      funcs:
        - Infof
`,
		},
		// golangci-lint does not have sqlrowserr.
		"all checks": {
			"version: \"2\"\nlinters:\n  default: none\n  enable: [govet]\n  settings:\n    govet: { enable-all: true }\n",
			"extends:\n  - golyze:govet/all\nrules:\n  govet/sqlrowserr: \"off\"\n",
		},
		"few checks": {
			"version: \"2\"\nlinters:\n  default: none\n  enable: [govet]\n  settings:\n    govet: { disable-all: true, enable: [printf, assign] }\n",
			"rules:\n  govet/assign: error\n  govet/printf: error\n",
		},
	} {
		t.Run(name, func(t *testing.T) {
			g, err := migrate.Parse([]byte(tc.yml))
			if err != nil {
				t.Fatal(err)
			}
			res, err := migrate.Convert(g, migrate.Options{})
			if err != nil {
				t.Fatal(err)
			}
			var got strings.Builder
			for line := range strings.Lines(string(res.YAML)) {
				if text := strings.TrimSpace(line); !strings.HasPrefix(text, "#") && !strings.HasPrefix(text, "golyze/") {
					got.WriteString(line)
				}
			}
			if got.String() != tc.want {
				t.Errorf("got\n%s\nwant\n%s", got.String(), tc.want)
			}
		})
	}
}

// TestPresetsKeepTheRules compares the file with presets with the rules it was
// made from, for random choices of rules and levels.
func TestPresetsKeepTheRules(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	path, short := filepath.Join(t.TempDir(), "golyze.yaml"), 0
	on := func(file map[string]any) (map[string]config.Rule, int) {
		data, err := yaml.Marshal(file)
		if err != nil {
			t.Fatal(err)
		}
		c, err := config.Parse(path, data, engine.Presets)
		if err != nil {
			t.Fatalf("%v\n%s", err, data)
		}
		maps.DeleteFunc(c.Rules, func(_ string, r config.Rule) bool { return r.Level == config.Off })
		for id, r := range c.Rules {
			c.Rules[id] = config.Rule{Level: r.Level, Options: r.Options}
		}
		return c.Rules, strings.Count(string(data), "\n")
	}
	for range 100 {
		rules := map[string]any{}
		for _, l := range linters.All() {
			share := []float64{0, 0.1, 0.5, 0.9, 1}[r.IntN(5)]
			for _, c := range l.Checks {
				if c.AlwaysOn || r.Float64() >= share {
					continue
				}
				rules[c.ID()] = []any{"error", "error", "error", "error", "warning", "off"}[r.IntN(6)]
			}
		}
		rules["gocyclo/high-complexity"] = map[string]any{"level": "error", "options": map[string]any{"min-complexity": 15}}
		extends, rest := migrate.UsePresets(rules)
		want, before := on(map[string]any{"rules": rules})
		got, after := on(map[string]any{"extends": extends, "rules": rest})
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("extends %q turns %d rules on, want %d", extends, len(got), len(want))
		}
		if after > before+1 { // the line of extends
			t.Errorf("extends %q: %d lines, and %d without", extends, after, before)
		}
		if len(extends) > 0 {
			short++
		}
	}
	if short == 0 {
		t.Error("no choice of rules used a preset")
	}
}
