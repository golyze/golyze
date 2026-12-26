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

// ruleName is a word that can be the ID of a rule, and not part of a path or URL.
var ruleName = regexp.MustCompile(`(?:^|[^\w/.:-])([a-z]\w*/[A-Za-z][\w-]*)(?:[^\w/]|$)`)

// notRules look like rules that golyze lacks.
var notRules = []string{
	"golyze/golyze", "golyze/homebrew-tap", "golyze/infra", "golyze/release-action", // repositories
	"golyze/syntax", "golyze/typecheck", // findings without a rule
	"govet/prinft", // the misspelled name in an example of an error
	// Rules that the design document says why golyze no longer has.
	"golyze/nil-wrap", "golyze/late-header", "golyze/new-pointer-comparison", "golyze/scanner-err-in-loop", "golyze/local-time-as-utc",
	"golyze/new-suppression", "golyze/weakened-config", "golyze/missing-baseline",
}

// TestRuleNames checks the names of rules in texts, where TestExamples does not
// look. The performance log is left out, because it is about the rules of its time.
func TestRuleNames(t *testing.T) {
	rules, names := map[string]bool{}, map[string]bool{}
	for _, l := range linters.All() {
		names[l.Name] = l.Name != "local"
		for _, c := range l.Checks {
			rules[c.ID()] = true
		}
	}
	var files []string
	for _, pattern := range []string{"*.md", "docs/*.md", "internal/skill/*.md", "bench/README.md"} {
		found, err := filepath.Glob(filepath.Join(root, pattern))
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, found...)
	}
	checked := 0
	for _, f := range files {
		if slices.Contains([]string{"performance-log.md", "third-party-licenses.md"}, filepath.Base(f)) {
			continue
		}
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for i, line := range strings.Split(string(data), "\n") {
			for _, m := range ruleName.FindAllStringSubmatch(line, -1) {
				linter, _, _ := strings.Cut(m[1], "/")
				if !names[linter] || slices.Contains(notRules, m[1]) {
					continue
				}
				checked++
				if !rules[m[1]] {
					t.Errorf("%s:%d: golyze has no rule %s. Correct the name, or add it to notRules if it is not meant as a rule", f, i+1, m[1])
				}
			}
		}
	}
	if checked == 0 {
		t.Fatal("found no names of rules")
	}
}
