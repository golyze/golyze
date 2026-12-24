package doctest

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"slices"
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

- **` + "`recommended`" + `:** the rule is in ` + "`golyze:recommended`" + `. Without a ` + "`golyze.yaml`" + `, the same rules apply, except those that need [a record](configuration.md#approving-new-suppressions).
- **` + "`golyze:<linter>`" + `:** the rule is in the preset of its linter, such as ` + "`golyze:gosec`" + `. ` + "`golyze:<linter>/all`" + ` has every rule of the linter. See [Presets](configuration.md#presets).
- **Fix:** the rule can offer a [fix](cli.md#fixes).

`

// rulesPage is the text of docs/rules.md. Most linters have a single rule, so
// those share a table. It says nowhere how many rules there are: two branches
// that each add one would write the same number, and git would merge them into
// a page that is wrong.
func rulesPage(all []*linters.Linter) string {
	const head = "| Rule | What it reports | `recommended` | `golyze:<linter>` | Fix |\n|---|---|:-:|:-:|:-:|\n"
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
	recommended := mark(c.Recommended())
	if c.Recommended() && !c.RecommendedInTests() {
		recommended += " not in tests"
	}
	return fmt.Sprintf("| %s | %s | %s | %s | %s |\n", id, cell(c.Doc), recommended, mark(c.Default && !c.AlwaysOn), mark(c.Fixable))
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
