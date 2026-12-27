package engine

import (
	"maps"
	"path/filepath"
	"strings"
	"testing"

	"github.com/golyze/golyze/internal/config"
)

func TestRuleIDs(t *testing.T) {
	const module = ".golyze/rules/go.mod"
	for name, tc := range map[string]struct {
		yaml   string
		files  map[string]string
		worker bool
		want   string // the error, "" for none
	}{
		"typo off":               {yaml: "rules:\n  govet/prinft: off\n", want: `unknown rule "govet/prinft" (did you mean govet/printf?)` + notBuiltIn},
		"typo off in override":   {yaml: "overrides:\n  - files: [\"**\"]\n    rules:\n      govet/prinft: off\n", want: `unknown rule "govet/prinft" (did you mean govet/printf?)` + notBuiltIn},
		"typo off in extended":   {yaml: "extends: [./base.yaml]\n", files: map[string]string{"base.yaml": "rules:\n  govet/prinft: off\n"}, want: `unknown rule "govet/prinft" (did you mean govet/printf?)` + notBuiltIn},
		"old name off":           {yaml: "rules:\n  vet/printf: off\n", want: `unknown linter "vet" in rule ID "vet/printf" (did you mean govet/printf?)` + notBuiltIn},
		"old name and typo":      {yaml: "rules:\n  vetshadow/shadw: warning\n", want: `unknown linter "vetshadow" in rule ID "vetshadow/shadw"` + notBuiltIn},
		"old preset":             {yaml: "extends: [golyze:gosimple]\n", want: `unknown preset "golyze:gosimple": there are golyze:recommended and golyze:modern, and every other rule is turned on by its ID` + notBuiltIn},
		"existing off":           {yaml: "rules:\n  govet/printf: off\n"},
		"local off":              {yaml: "rules:\n  local/clock: off\n", files: map[string]string{module: "module r\n"}},
		"rule in YAML":           {yaml: "rules: {}\n", files: map[string]string{".golyze/rules/clock.yaml": "x: y\n"}, want: "golyze reads no YAML files in .golyze/rules: write the rule in Go, which `golyze rule new <name>` starts, and delete the file"},
		"local unknown":          {yaml: "rules:\n  local/nosuch: off\n", want: `unknown rule "local/nosuch"`},
		"local unknown, module":  {yaml: "rules:\n  local/nosuch: off\n", files: map[string]string{module: "module r\n"}},
		"local unknown, worker":  {yaml: "rules:\n  local/nosuch: off\n", files: map[string]string{module: "module r\n"}, worker: true, want: `unknown rule "local/nosuch"`},
		"local enabled, unbuilt": {yaml: "rules:\n  local/nosuch: error\n", files: map[string]string{module: "module r\n"}, want: "which this golyze was not built with"},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			files := map[string]string{".golyze.yaml": tc.yaml}
			maps.Copy(files, tc.files)
			writeTree(t, dir, files)
			t.Cleanup(func() { IsWorker, GoRuleModules = false, nil })
			if tc.worker {
				IsWorker, GoRuleModules = true, []string{filepath.Join(dir, ".golyze", "rules")}
			}
			c, err := config.Load(filepath.Join(dir, ".golyze.yaml"), Presets)
			if err == nil {
				_, err = Checks(c)
			}
			switch {
			case tc.want == "" && err != nil:
				t.Fatal(err)
			case tc.want != "" && (err == nil || !strings.HasSuffix(err.Error(), tc.want)):
				t.Fatalf("got %v, want %s", err, tc.want)
			}
		})
	}
}
