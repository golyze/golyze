package doctest

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/golyze/golyze/internal/linters"
)

var update = flag.Bool("update", false, "write the generated pages in docs")

const updateRules = "go test ./internal/doctest -run TestRulesPage -update"

func TestRulesPage(t *testing.T) {
	path := filepath.Join(root, "docs", "rules.md")
	// The examples register the rules of the repository they are from.
	builtIn := slices.DeleteFunc(linters.All(), func(l *linters.Linter) bool { return l.Name == "local" })
	want := rulesPage(builtIn)
	if *update {
		if err := os.WriteFile(path, []byte(want), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != want {
		t.Errorf("docs/rules.md does not list the rules golyze has. Write it again and commit it:\n\t%s", updateRules)
	}
}

const rulesIntro = `# Rules

These are the rules built into golyze on ` + "`main`" + `. For the version you have installed, ` + "`golyze rule list`" + ` lists the rules, and [` + "`golyze explain <rule>`" + `](cli.md#golyze-explain) prints the options of one and its level.

- **Preset:** ` + "`" + `recommended` + "`" + ` is ` + "`" + `golyze:recommended` + "`" + `, whose rules also apply without a ` + "`" + `.golyze.yaml` + "`" + `, and ` + "`" + `modern` + "`" + ` is ` + "`" + `golyze:modern` + "`" + `. See [Presets](configuration.md#presets). A rule without one is off until its ID is in ` + "`" + `rules` + "`" + `.
- **Fix:** the rule can offer a [fix](cli.md#fixes).

`

// rulesPage is the text of docs/rules.md. Most linters have a single rule, so
// those share a table. It says nowhere how many rules there are: two branches
// that each add one would write the same number, and git would merge them into
// a page that is wrong.
func rulesPage(all []*linters.Linter) string {
	const head = "| Rule | What it reports | Preset | Fix |\n|---|---|---|:-:|\n"
	var single, several strings.Builder
	var index []string
	for _, l := range all {
		if len(l.Checks) == 1 {
			single.WriteString(ruleRow(l.Checks[0]))
			continue
		}
		index = append(index, fmt.Sprintf("[%s](#%s)", l.Name, l.Name))
		fmt.Fprintf(&several, "\n## %s\n\n%s", l.Name, head)
		for _, c := range l.Checks {
			several.WriteString(ruleRow(c))
		}
	}
	var out strings.Builder
	fmt.Fprintf(&out, "<!-- Generated, do not edit: %s -->\n\n", updateRules)
	out.WriteString(rulesIntro)
	fmt.Fprintf(&out, "Linters with several rules: %s. The others are under [Linters with one rule](#linters-with-one-rule).\n", strings.Join(index, ", "))
	out.WriteString("\n## Linters with one rule\n\n" + head + single.String() + several.String())
	return out.String()
}

func ruleRow(c *linters.Check) string {
	id := "`" + c.ID() + "`"
	if c.Analyzer != nil && c.Analyzer.URL != "" {
		id = "[" + id + "](" + c.Analyzer.URL + ")"
	}
	mark := func(on bool) string {
		if on {
			return "✓"
		}
		return ""
	}
	preset := ""
	switch {
	case c.Recommended() && !c.RecommendedInTests():
		preset = "recommended, not in tests"
	case c.Recommended():
		preset = "recommended"
	case c.Modern():
		preset = "modern"
	}
	return fmt.Sprintf("| %s | %s | %s | %s |\n", id, cell(c.Doc), preset, mark(c.Fixable))
}

// cell escapes a description, which is plain text apart from its code spans,
// for a cell of a table.
func cell(doc string) string {
	parts := strings.Split(doc, "`")
	for i := range parts {
		// An unpaired backtick starts no code span.
		if i%2 == 0 || i == len(parts)-1 {
			parts[i] = strings.NewReplacer(`\`, `\\`, "*", `\*`, "_", `\_`, "<", "&lt;", "[", `\[`).Replace(parts[i])
		}
	}
	return strings.ReplaceAll(strings.Join(parts, "`"), "|", `\|`)
}

// TestDefaultCounts checks the table of docs/golangci-lint.md that says how much of
// golangci-lint's default golyze runs, which a change of the preset makes wrong.
func TestDefaultCounts(t *testing.T) {
	text, err := os.ReadFile(filepath.Join(root, "docs", "golangci-lint.md"))
	if err != nil {
		t.Fatal(err)
	}
	// Those of golyze:recommended that golangci-lint leaves off.
	off := map[string]int{"govet": 1, "staticcheck": 0} // govet/sortslice
	row := regexp.MustCompile(`(?m)^\| (\w+) \| (\d+) of its (\d+) default checks \| Turn on the other (\d+),`)
	rows := row.FindAllStringSubmatch(string(text), -1)
	if len(rows) != len(off) {
		t.Fatalf("%d rows with numbers, want %d", len(rows), len(off))
	}
	for _, r := range rows {
		var n [3]int
		for i := range n {
			n[i], _ = strconv.Atoi(r[i+2])
		}
		on := -off[r[1]]
		for _, l := range linters.All() {
			for _, c := range l.Checks {
				if l.Name == r[1] && c.Recommended() {
					on++
				}
			}
		}
		if n[0] != on || n[0]+n[2] != n[1] {
			t.Errorf("%s: golyze:recommended has %d of golangci-lint's default checks, but docs/golangci-lint.md says %d of %d and the other %d", r[1], on, n[0], n[1], n[2])
		}
	}
}
