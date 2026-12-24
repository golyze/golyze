package engine

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/golyze/golyze/internal/baseline"
	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/report"
)

// A Go rule stands for the module that has it, and for all that a configuration
// sees when no golyze of the run told which that is.
func TestPartsOfGoRules(t *testing.T) {
	top := t.TempDir()
	put := func(name, text string) string {
		t.Helper()
		path := filepath.Join(top, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		return path
	}
	put(".golyze/rules/go.mod", "module example.com/a\n")
	put("in/.golyze/rules/go.mod", "module example.com/b\n")
	put("golyze.yaml", "rules:\n  local/one: error\n  local/two: shadow\n")
	c, err := config.Load(put("in/golyze.yaml", "extends: [../golyze.yaml]\nrules:\n  local/three: shadow\n"), Presets)
	if err != nil {
		t.Fatal(err)
	}
	a, b := filepath.Join(top, ".golyze", "rules"), filepath.Join(top, "in", ".golyze", "rules")
	for _, tc := range []struct {
		name string
		with []golyzeWith
		want []string
	}{
		{"not known", nil, []string{".", "in"}},
		{"in the first", []golyzeWith{{Dirs: []string{a, b}, Rules: []string{"one", "two", "three"}, Counts: []int{2, 1}}}, []string{"."}},
		{"in the second", []golyzeWith{{Dirs: []string{b, a}, Rules: []string{"one", "two", "three"}, Counts: []int{1, 2}}}, []string{"in"}},
		{"in both", []golyzeWith{{Dirs: []string{a}, Rules: []string{"one"}, Counts: []int{1}}, {Dirs: []string{b}, Rules: []string{"one"}, Counts: []int{1}}}, []string{".", "in"}},
		{"another number of them", []golyzeWith{{Dirs: []string{a, b}, Rules: []string{"one"}, Counts: []int{2, 1}}}, []string{".", "in"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got []string
			for _, p := range readerFor(tc.with).partsOf(top, c) {
				dir, err := filepath.Rel(top, p.Dir)
				if err != nil || p.Rule != "local/one" {
					t.Fatalf("%v: %+v", err, p)
				}
				got = append(got, dir)
			}
			slices.Sort(got)
			if fmt.Sprint(got) != fmt.Sprint(tc.want) {
				t.Errorf("the rules in %q count, want %q", got, tc.want)
			}
		})
	}
}

// Without a golyze that tells which module has a rule, a record of one of them
// does.
func TestGuessedGoRules(t *testing.T) {
	top := t.TempDir()
	files := map[string]string{
		".golyze/rules/go.mod":           "module example.com/a\n",
		"in/.golyze/rules/go.mod":        "module example.com/b\n",
		"golyze.yaml":                    "rules:\n  local/one: error\n",
		"in/golyze.yaml":                 "extends: [../golyze.yaml]\n",
		"in/.golyze/config/summary.yaml": "summaries:\n  golyze.yaml:\n    rules:\n      local/one: error\n",
	}
	put := func() {
		for name, text := range files {
			path := filepath.Join(top, name)
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	found := func() []string {
		t.Helper()
		put()
		c, err := config.Load(filepath.Join(top, "in", "golyze.yaml"), Presets)
		if err != nil {
			t.Fatal(err)
		}
		record, err := baseline.Load(filepath.Join(top, "in"))
		if err != nil {
			t.Fatal(err)
		}
		all, err := NewRuleReader().changedRules(Options{Dir: top}, baseline.RecordsWith(record), record, "golyze.yaml", c, config.Error)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, f := range all {
			out = append(out, f.Text)
		}
		return out
	}
	const changed, missing = "the source of the Go rules here changed, which is not approved", "the source of the Go rules here is not approved"
	if got := found(); !slices.Equal(got, []string{missing, missing}) {
		t.Errorf("without a record: %q", got)
	}
	hash := NewRuleReader().goRules(filepath.Join(top, ".golyze", "rules"))
	files[".golyze/config/summary.yaml"] = "rules:\n  \"local/*.go\": \"" + hash + "\"\n"
	if got := found(); len(got) != 0 {
		t.Errorf("with a record of the first: %q", got)
	}
	files[".golyze/rules/a.go"] = "package a\n"
	if got := found(); !slices.Equal(got, []string{changed}) {
		t.Errorf("with a change to the first: %q", got)
	}
}

func TestDistinctIssues(t *testing.T) {
	a := report.Issue{Rule: "golyze/weakened-config", Text: "x", Hint: "approve in a", Level: "warning"}
	b, worse := a, a
	b.Hint, worse.Level = "approve in b", "error"
	if got := DistinctIssues([]report.Issue{a, b, worse}); !slices.EqualFunc(got, []report.Issue{worse, b}, func(x, y report.Issue) bool { return x.Hint == y.Hint && x.Level == y.Level }) {
		t.Errorf("%+v", got)
	}
}

// Another configuration of the module has a rule in the first of two Go modules.
// That the second has no record says nothing about it.
func TestNewRulesInAnotherGoModule(t *testing.T) {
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
	write(".golyze/rules/go.mod", "module example.com/a\n")
	write("m/.golyze/rules/go.mod", "module example.com/b\n")
	write("golyze.yaml", "rules: {}\n")
	write("m/golyze.yaml", "extends: [../golyze.yaml]\nrules:\n  local/one: error\n")
	write("m/sub/golyze.yaml", "extends: [../golyze.yaml]\nrules:\n  local/two: error\n")
	rr, module := NewRuleReader(), filepath.Join(top, "m")
	write(".golyze/config/summary.yaml", "rules:\n  \"local/*.go\": \""+rr.goRules(filepath.Join(top, ".golyze", "rules"))+"\"\n")
	write("m/.golyze/config/summary.yaml", "summaries:\n  golyze.yaml:\n    rules:\n      local/one: error\n")
	record, err := baseline.Load(module)
	if err != nil {
		t.Fatal(err)
	}
	c, err := config.Load(filepath.Join(module, "sub", "golyze.yaml"), Presets)
	if err != nil {
		t.Fatal(err)
	}
	parts, err := rr.NewRules(Options{Dir: module, Configs: config.Nearest(Presets)}, module, record, "sub/golyze.yaml", c)
	if err != nil || len(parts) == 0 {
		t.Fatalf("%v, %v", parts, err)
	}
	for _, p := range parts {
		if !sameDir(p.Dir, module) {
			t.Errorf("%+v", p)
		}
	}
}
