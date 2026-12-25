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

// The page has users turn off in gopls what `golyze:recommended` reports too. A
// name that is missing is shown twice, and one too many is shown by neither.
func TestEditorsPageTurnsOffWhatRecommendedRepeats(t *testing.T) {
	page, err := os.ReadFile(filepath.Join(root, "docs", "editors.md"))
	if err != nil {
		t.Fatal(err)
	}
	list := regexp.MustCompile(`(?s)local repeated = \{(.*?)\n\}`).FindSubmatch(page)
	if list == nil {
		t.Fatal("docs/editors.md has no list `local repeated`")
	}
	var got, want []string
	for _, m := range regexp.MustCompile(`"([^"]+)"`).FindAllSubmatch(list[1], -1) {
		got = append(got, string(m[1]))
	}
	for _, l := range linters.All() {
		for _, c := range l.Checks {
			if linter, name, _ := strings.Cut(c.ID(), "/"); c.Recommended() && (linter == "govet" || linter == "modernize") {
				want = append(want, name)
			}
		}
	}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("docs/editors.md turns off\n%q\nand golyze:recommended has, of govet and modernize,\n%q", got, want)
	}
}
