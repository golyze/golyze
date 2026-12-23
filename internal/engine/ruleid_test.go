package engine

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/golyze/golyze/internal/config"
)

func TestRuleIDs(t *testing.T) {
	const module = ".golyze/rules/go.mod"
	const pattern = ".golyze/rules/clock.yaml"
	for name, tc := range map[string]struct {
		yaml   string
		files  map[string]string
		worker bool
		want   string // the error, "" for none
	}{
		"typo off":               {yaml: "rules:\n  govet/prinft: off\n", want: `unknown rule "govet/prinft" (did you mean govet/printf?)`},
		"typo off in override":   {yaml: "overrides:\n  - files: [\"**\"]\n    rules:\n      govet/prinft: off\n", want: `unknown rule "govet/prinft" (did you mean govet/printf?)`},
		"typo off in extended":   {yaml: "extends: [./base.yaml]\n", files: map[string]string{"base.yaml": "rules:\n  govet/prinft: off\n"}, want: `unknown rule "govet/prinft" (did you mean govet/printf?)`},
		"alias off":              {yaml: "rules:\n  vet/printf: off\n", want: `unknown linter "vet" in rule ID "vet/printf" (did you mean govet/printf?)`},
		"alias error":            {yaml: "rules:\n  vet/printf: error\n", want: `unknown linter "vet" in rule ID "vet/printf" (did you mean govet/printf?)`},
		"alias far from name":    {yaml: "rules:\n  stylecheck/ST1003: off\n", want: `unknown linter "stylecheck" in rule ID "stylecheck/ST1003" (did you mean staticcheck/ST1003?)`},
		"alias and typo":         {yaml: "rules:\n  vetshadow/shadw: warn\n", want: `unknown linter "vetshadow" in rule ID "vetshadow/shadw" (did you mean govet/shadow?)`},
		"alias preset":           {yaml: "extends: [golyze:gosimple]\n", want: `unknown preset "golyze:gosimple" (did you mean golyze:staticcheck?)`},
		"alias preset all":       {yaml: "extends: [golyze:vet/all]\n", want: `unknown preset "golyze:vet/all" (did you mean golyze:govet/all?)`},
		"existing off":           {yaml: "rules:\n  govet/printf: off\n"},
		"local off":              {yaml: "rules:\n  local/clock: off\n", files: map[string]string{pattern: "message: m\nhint: h\npattern: time.Now()\n"}},
		"local unknown, pattern": {yaml: "rules:\n  local/nosuch: off\n", want: `unknown rule "local/nosuch"`},
		"local unknown, module":  {yaml: "rules:\n  local/nosuch: off\n", files: map[string]string{module: "module r\n"}},
		"local unknown, worker":  {yaml: "rules:\n  local/nosuch: off\n", files: map[string]string{module: "module r\n"}, worker: true, want: `unknown rule "local/nosuch"`},
		"local enabled, unbuilt": {yaml: "rules:\n  local/nosuch: error\n", files: map[string]string{module: "module r\n"}, want: "which this golyze was not built with"},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			files := map[string]string{"golyze.yaml": tc.yaml}
			for p, s := range tc.files {
				files[p] = s
			}
			writeTree(t, dir, files)
			t.Cleanup(func() { IsWorker, GoRuleModules = false, nil })
			if tc.worker {
				IsWorker, GoRuleModules = true, []string{filepath.Join(dir, ".golyze", "rules")}
			}
			c, err := config.Load(filepath.Join(dir, "golyze.yaml"), Presets)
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
