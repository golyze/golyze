package engine

import (
	"flag"
	"path/filepath"
	"testing"

	"golang.org/x/tools/go/analysis"

	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/linters"
)

// TestHeldOptions: golyze rule held runs a rule also where it is off, with the options
// that it has where it is on, as they cannot differ.
func TestHeldOptions(t *testing.T) {
	rule := &analysis.Analyzer{Name: "says", Doc: "says"}
	rule.Flags.Init("says", flag.ContinueOnError)
	text := rule.Flags.String("text", "default", "")
	rule.Run = func(pass *analysis.Pass) (any, error) {
		pass.Reportf(pass.Files[0].Package, "%s", *text)
		return nil, nil
	}
	GoRules, GoRuleModules = []*analysis.Analyzer{rule}, nil
	t.Cleanup(func() { GoRules, GoRuleModules = nil, nil })

	const on, other = "{ level: error, options: { text: on } }", "{ level: off, options: { text: other } }"
	rules := func(value string) string { return "rules:\n  local/says: " + value + "\n" }
	in := func(dir, value string) string {
		return "overrides:\n  - files: [\"" + dir + "/**\"]\n    rules:\n      local/says: " + value + "\n"
	}
	const extends = "extends: [../.golyze.yaml]\n"
	for name, tc := range map[string]struct {
		root, sub, base string // .golyze.yaml, sub/.golyze.yaml and lint/base.yaml, "" for none
		want            string // what the rule says in both packages
		held            int
	}{
		"off in a nested configuration":    {root: rules(on), sub: extends + rules("off"), want: "on", held: 1},
		"off with other options":           {root: rules(on), sub: extends + rules(other), want: "on", held: 1},
		"off in an override":               {root: rules(on) + in("sub", "off"), want: "on", held: 1},
		"off in an override, others":       {root: rules(on) + in("sub", other), want: "on", held: 1},
		"on in an override":                {root: rules("off") + in("sub", on), want: "on", held: 1},
		"on in a nested configuration":     {root: rules("off"), sub: extends + rules(on), want: "on", held: 1},
		"on with the default options":      {root: rules(other), sub: extends + rules("error"), want: "default", held: 1},
		"off everywhere, options in one":   {root: rules("off"), sub: extends + rules(other), want: "other", held: 2},
		"options relative to another file": {root: "extends: [./lint/base.yaml]\n" + in("sub", "off"), base: rules("{ level: error, options: { text: \"${configDir}\" } }"), want: "lint", held: 1},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			files := map[string]string{"go.mod": "module m\n\ngo 1.25\n", "a.go": "package m\n", "sub/a.go": "package sub\n", ".golyze.yaml": tc.root}
			if tc.sub != "" {
				files["sub/.golyze.yaml"] = tc.sub
			}
			if tc.base != "" {
				files["lint/base.yaml"], tc.want = tc.base, filepath.Join(dir, tc.want)
			}
			writeTree(t, dir, files)
			lookups := []*config.Lookup{config.Nearest(Presets)}
			if tc.sub == "" { // --config says the same
				c, err := config.Load(filepath.Join(dir, config.FileName), Presets)
				if err != nil {
					t.Fatal(err)
				}
				lookups = append(lookups, config.Every(c))
			}
			for _, lookup := range lookups {
				res, err := Run(Options{Dir: dir, Config: lookup.Every(), Configs: lookup, Compare: true, Held: true, Rules: []string{"local/says", linters.InvalidSuppression}})
				if err != nil {
					t.Fatal(err)
				}
				held, others, err := res.HeldBack(lookup, "local/says")
				if err != nil || len(held) != tc.held || len(held)+len(others) != 2 {
					t.Fatalf("holds back %v, and not %v: %v", held, others, err)
				}
				for _, h := range held {
					others = append(others, h.Issue)
				}
				for _, is := range others {
					if is.Text != tc.want {
						t.Errorf("%s: %q, want %q", is.Pos.Filename, is.Text, tc.want)
					}
				}
			}
		})
	}

	// golyze run still refuses options that differ where the rule is on.
	dir := t.TempDir()
	writeTree(t, dir, map[string]string{"go.mod": "module m\n\ngo 1.25\n", "a.go": "package m\n", "sub/a.go": "package sub\n", ".golyze.yaml": rules(on) + in("sub", "error")})
	for _, held := range []bool{false, true} {
		if _, err := Run(Options{Dir: dir, Configs: config.Nearest(Presets), Held: held, Rules: []string{"local/says"}}); err == nil {
			t.Errorf("held %v: no error for options that differ", held)
		}
	}
}
