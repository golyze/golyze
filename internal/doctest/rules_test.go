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
	// The examples register the rules of the repository they are from.
	builtIn := slices.DeleteFunc(linters.All(), func(l *linters.Linter) bool { return l.Name == "local" })
	for name, want := range map[string]string{
		"rules.md":             rulesPage(builtIn),
		"recommended-rules.md": recommendedPage(builtIn),
	} {
		path := filepath.Join(root, "docs", name)
		if *update {
			if err := os.WriteFile(path, []byte(want), 0o644); err != nil {
				t.Fatal(err)
			}
			continue
		}
		got, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != want {
			t.Errorf("docs/%s does not have the rules of golyze. Write it again and commit it:\n\t%s", name, updateRules)
		}
	}
}

const recommendedIntro = `# Recommended rules

These rules are in ` + "`golyze:recommended`" + `, which applies without a ` + "`.golyze.yaml`" + `. Each is about a mistake, and this page shows code with it and without. [` + "`golyze explain <rule>`" + `](cli-explain.md) prints the same. [Presets](configuration.md#presets) says how the rules were chosen, and [Rules](rules.md) lists every rule of golyze.
`

// recommendedPage is the text of docs/recommended-rules.md.
func recommendedPage(all []*linters.Linter) string {
	var out strings.Builder
	fmt.Fprintf(&out, "<!-- Generated, do not edit: %s -->\n\n%s", updateRules, recommendedIntro)
	for _, l := range all {
		for _, c := range l.Checks {
			e := c.Example()
			if !c.Recommended() || e == nil {
				continue
			}
			lang := "go"
			if e.Assembly {
				lang = "text"
			}
			fmt.Fprintf(&out, "\n## `%s`\n\n%s.\n\n%s\n", c.ID(), strings.TrimSuffix(cell(upperFirst(c.Doc)), "."), e.Why)
			if !c.RecommendedInTests() {
				out.WriteString("\nThe preset leaves the rule out of test files.\n")
			}
			fmt.Fprintf(&out, "\nReported:\n\n```%s\n%s```\n\nNot reported:\n\n```%s\n%s```\n", lang, e.Bad, lang, e.Good)
		}
	}
	return out.String()
}

func upperFirst(s string) string { return strings.ToUpper(s[:1]) + s[1:] }

// recommendedLink leads to the rule in docs/recommended-rules.md.
func recommendedLink(c *linters.Check) string {
	return "[recommended](recommended-rules.md#" + strings.ToLower(strings.ReplaceAll(c.ID(), "/", "")) + ")"
}

const rulesIntro = `# Rules

These are the rules built into golyze on ` + "`main`" + `. For the version you have installed, ` + "`golyze rule list`" + ` lists the rules, and [` + "`golyze explain <rule>`" + `](cli-explain.md) prints the options of one and its level.

- **Preset:** ` + "`" + `recommended` + "`" + ` is ` + "`" + `golyze:recommended` + "`" + `, whose rules also apply without a ` + "`" + `.golyze.yaml` + "`" + `, and ` + "`" + `modern` + "`" + ` is ` + "`" + `golyze:modern` + "`" + `. See [Presets](configuration.md#presets). A rule without one is off until its ID is in ` + "`" + `rules` + "`" + `.
- **Fix:** the rule can offer a [fix](fixes.md).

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
		preset = recommendedLink(c) + ", not in tests"
	case c.Recommended():
		preset = recommendedLink(c)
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

// TestAllChecks checks that docs/golangci-lint.md names every check that
// `checks: [all]` of staticcheck and `enable-all` of govet turn on. A reader who
// copies the lists gets no message about one that is not there.
func TestAllChecks(t *testing.T) {
	text, err := os.ReadFile(filepath.Join(root, "docs", "golangci-lint.md"))
	if err != nil {
		t.Fatal(err)
	}
	named := map[string]bool{"govet/sqlrowserr": true} // golangci-lint 2.16.0 does not have it
	_, list, _ := strings.Cut(string(text), "\n## The default checks of golangci-lint\n")
	for _, m := range regexp.MustCompile(`(?m)^  (\S+/\S+): error$`).FindAllStringSubmatch(list, -1) {
		named[m[1]] = true
	}
	_, more, _ := strings.Cut(string(text), "\n### Settings that choose checks\n")
	more, _, _ = strings.Cut(more, "\n### ")
	for _, m := range regexp.MustCompile("`((?:govet|staticcheck)/\\w+)`").FindAllStringSubmatch(more, -1) {
		named[m[1]] = true
	}
	for _, l := range linters.All() {
		if l.Name != "govet" && l.Name != "staticcheck" {
			continue
		}
		for _, c := range l.Checks {
			if id := l.Name + "/" + c.Name; !c.Recommended() && !named[id] {
				t.Errorf("docs/golangci-lint.md does not name %s: add it to the list of the default checks, or to \"Settings that choose checks\" when golangci-lint has it off by default", id)
			}
		}
	}
}
