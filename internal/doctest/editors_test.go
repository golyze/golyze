package doctest

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/golyze/golyze/internal/linters"
)

// The page has users turn off in gopls what `golyze:recommended` reports too, in
// a list for each editor. A name that is missing is shown twice, and one too many
// is shown by neither.
func TestEditorsPageTurnsOffWhatRecommendedRepeats(t *testing.T) {
	page, err := os.ReadFile(filepath.Join(root, "docs", "editors.md"))
	if err != nil {
		t.Fatal(err)
	}
	// Analyzers of gopls that report what a rule of another name does. Its
	// deprecated, nilness and unusedwrite do too, but report more than the rules.
	repeats := map[string]string{
		"staticcheck/S1005":  "simplifyrange",
		"staticcheck/S1010":  "simplifyslice",
		"staticcheck/SA1027": "atomicalign",
		"staticcheck/SA1028": "sortslice",
	}
	var want []string
	for _, l := range linters.All() {
		for _, c := range l.Checks {
			if !c.Recommended() {
				continue
			}
			if linter, name, _ := strings.Cut(c.ID(), "/"); linter == "govet" || linter == "modernize" {
				want = append(want, name)
			} else if name := repeats[c.ID()]; name != "" {
				want = append(want, name)
			}
		}
	}
	slices.Sort(want)
	for editor, list := range map[string]struct{ block, name string }{
		"Neovim":  {`(?s)local repeated = \{(.*?)\n\}`, `"([^"]+)"`},
		"VS Code": {`(?s)"analyses": \{(.*?)\n    \}`, `"([^"]+)": false`},
	} {
		block := regexp.MustCompile(list.block).FindSubmatch(page)
		if block == nil {
			t.Errorf("docs/editors.md has no list for %s", editor)
			continue
		}
		var got []string
		for _, m := range regexp.MustCompile(list.name).FindAllSubmatch(block[1], -1) {
			got = append(got, string(m[1]))
		}
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Errorf("docs/editors.md turns off for %s\n%q\nand golyze:recommended reports again\n%q", editor, got, want)
		}
	}
}
