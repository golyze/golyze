package scheduled

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// Findings is what a linter reports at one version and not at another.
type Findings struct {
	// Repos are the repositories that the linters ran on.
	Repos     []string
	New, Gone []Finding
	// Total is the number of findings at the new version.
	Total int
	// Error is why they could not be compared.
	Error string `json:",omitempty"`
}

// Finding is one report of a linter.
type Finding struct {
	Repo, File string
	Line       int
	Linter     string
	Text       string
}

// shown is the number of findings of a rule that the issue quotes per direction.
const shown = 3

// maxRules is the number of rules that the issue lists.
const maxRules = 50

// rulePrefix is how linters with several rules start a message.
var rulePrefix = regexp.MustCompile(`^([A-Za-z0-9_./-]+): `)

func (f Finding) rule() string {
	if m := rulePrefix.FindStringSubmatch(f.Text); m != nil {
		return f.Linter + "/" + m[1]
	}
	return f.Linter
}

// Compare orders findings by place.
func (f Finding) Compare(g Finding) int {
	return cmp.Or(
		cmp.Compare(f.Repo, g.Repo), cmp.Compare(f.File, g.File), cmp.Compare(f.Line, g.Line),
		cmp.Compare(f.Linter, g.Linter), cmp.Compare(f.Text, g.Text),
	)
}

func (f Findings) on() string {
	if len(f.Repos) == 1 {
		return Code(f.Repos[0])
	}
	return fmt.Sprintf("%d repositories (%s)", len(f.Repos), Code(strings.Join(f.Repos, ", ")))
}

// readFindings reads the findings named name in dir. The job that writes them
// runs code of other projects, so nothing in the file is taken for Markdown.
func readFindings(dir, name string) Findings {
	data, err := os.ReadFile(filepath.Join(dir, filepath.Base(name)+".json"))
	if err != nil {
		return Findings{Error: "the job that compares them did not finish"}
	}
	var f Findings
	if err := json.Unmarshal(data, &f); err != nil {
		return Findings{Error: "the job that compares them wrote a file that cannot be read"}
	}
	if len(f.Repos) == 0 && f.Error == "" {
		f.Error = "the job that compares them ran on nothing"
	}
	return f
}

// Markdown describes the findings for an issue.
func (f Findings) Markdown() string {
	if f.Error != "" {
		return "**The findings could not be compared**, so they may differ: " + Code(Shorten(f.Error, 600))
	}
	if len(f.New)+len(f.Gone) == 0 {
		if f.Total == 0 {
			return fmt.Sprintf("**The linters find nothing on %s with either version**, so this does not show whether they changed.", f.on())
		}
		return fmt.Sprintf("None of the %d findings on %s differs.", f.Total, f.on())
	}
	var b strings.Builder
	fmt.Fprintf(&b, "On %s, %d findings are new and %d are gone. By rule, with up to %d of each:\n", f.on(), len(f.New), len(f.Gone), shown)

	type rule struct{ added, gone []Finding }
	rules := map[string]rule{}
	for _, x := range f.New {
		r := rules[x.rule()]
		r.added = append(r.added, x)
		rules[x.rule()] = r
	}
	for _, x := range f.Gone {
		r := rules[x.rule()]
		r.gone = append(r.gone, x)
		rules[x.rule()] = r
	}
	names := slices.Sorted(maps.Keys(rules))
	for _, name := range names[:min(len(names), maxRules)] {
		r := rules[name]
		fmt.Fprintf(&b, "\n- %s: %d new, %d gone", Code(name), len(r.added), len(r.gone))
		for _, list := range []struct {
			label    string
			findings []Finding
		}{{"new", r.added}, {"gone", r.gone}} {
			for _, x := range list.findings[:min(len(list.findings), shown)] {
				fmt.Fprintf(&b, "\n  - %s: %s %s", list.label, Code(fmt.Sprintf("%s/%s:%d", x.Repo, x.File, x.Line)), Code(Shorten(x.Text, 200)))
			}
		}
	}
	if len(names) > maxRules {
		fmt.Fprintf(&b, "\n- %d more rules", len(names)-maxRules)
	}
	return b.String()
}
