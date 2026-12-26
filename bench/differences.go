package main

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/golyze/golyze/internal/scheduled"
)

// knownDifference is why golyze and another tool do not report the same. An
// empty field stands for any value.
type knownDifference struct {
	Rule   string `yaml:"rule"`
	Only   string `yaml:"only"`
	Repo   string `yaml:"repo"`
	File   string `yaml:"file"`
	Text   string `yaml:"text"` // a part of it
	Reason string `yaml:"reason"`
}

func (k knownDifference) covers(d difference) bool {
	is := func(want, got string) bool { return want == "" || want == got }
	return is(k.Rule, d.Rule) && is(k.Only, d.Only) && is(k.Repo, d.Repo) && is(k.File, d.File) && strings.Contains(d.Text, k.Text)
}

func loadKnown(name string) ([]knownDifference, error) {
	data, err := os.ReadFile(name)
	if err != nil {
		return nil, err
	}
	var file struct{ Differences []knownDifference }
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&file); err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	for i, k := range file.Differences {
		if k.Rule == "" || k.Reason == "" {
			return nil, fmt.Errorf("%s: entry %d needs a rule and a reason", name, i+1)
		}
	}
	return file.Differences, nil
}

func compareDifferences(a, b difference) int {
	return cmp.Or(cmp.Compare(a.Rule, b.Rule), cmp.Compare(a.Only, b.Only), cmp.Compare(a.Repo, b.Repo),
		cmp.Compare(a.File, b.File), cmp.Compare(a.Line, b.Line), cmp.Compare(a.Text, b.Text))
}

// readDiffs reads what diffRepos wrote for the repositories. One without a
// result is there with an error.
func readDiffs(dir string, repos []Repo) ([]repoDiff, error) {
	var all []repoDiff
	for _, r := range repos {
		var d repoDiff
		if err := readJSON(filepath.Join(dir, r.Name+".json"), &d); errors.Is(err, os.ErrNotExist) {
			d = repoDiff{Repo: r.Name, Error: "the job that compares it did not finish"}
		} else if err != nil {
			return nil, err
		}
		all = append(all, d)
	}
	return all, nil
}

// unexplained returns the differences that no entry covers, and the entries that
// cover none.
func unexplained(all []repoDiff, known []knownDifference) ([]difference, []knownDifference) {
	var open []difference
	used := make([]bool, len(known))
	for _, r := range all {
		for _, d := range r.Differences {
			i := slices.IndexFunc(known, func(k knownDifference) bool { return k.covers(d) })
			if i < 0 {
				open = append(open, d)
			} else {
				used[i] = true
			}
		}
	}
	slices.SortFunc(open, compareDifferences)
	var unused []knownDifference
	for i, k := range known {
		if !used[i] {
			unused = append(unused, k)
		}
	}
	return open, unused
}

// differencesKey is the key of the issue with the differences.
const differencesKey = "differences"

// differencesDoc says what to do about an issue.
const differencesDoc = "https://github.com/golyze/golyze/blob/main/CONTRIBUTING.md#the-comparison-with-go-vet-and-staticcheck"

func differencesReport(all []repoDiff, known []knownDifference) *scheduled.Report {
	report := &scheduled.Report{
		Check: "differences", Subject: "repositories of the comparison with go vet and staticcheck",
		Advice: "do what [CONTRIBUTING.md](" + differencesDoc + ") says about it.",
	}
	for _, r := range all {
		if r.Error != "" {
			report.Failed = append(report.Failed, scheduled.Failure{Key: r.Repo, Error: r.Error})
		}
	}
	open, _ := unexplained(all, known)
	switch {
	case len(open) > 0:
		var b strings.Builder
		fmt.Fprintf(&b, "golyze does not report the same as go vet and staticcheck, with the same versions of the rules. Either golyze has a bug, or `bench/differences.yaml` has to say why the difference is right: see [CONTRIBUTING.md](%s).\n\n", differencesDoc)
		writeDifferences(&b, open)
		report.Issues = []scheduled.Issue{{Key: differencesKey, Title: "golyze does not report the same as go vet and staticcheck", Body: strings.TrimSpace(b.String())}}
	case len(report.Failed) > 0:
		// The repositories with the difference may be among them.
		report.Keep = []string{differencesKey}
	}
	return report
}

// An issue has a limited length, and a few examples are enough to start from.
const (
	maxDifferenceRules    = 30
	maxDifferenceExamples = 5
)

func writeDifferences(out io.Writer, open []difference) {
	type kind struct{ Rule, Only string }
	var kinds []kind
	byKind := map[kind][]difference{}
	for _, d := range open {
		k := kind{d.Rule, d.Only}
		if byKind[k] == nil {
			kinds = append(kinds, k)
		}
		byKind[k] = append(byKind[k], d)
	}
	for i, k := range kinds {
		if i == maxDifferenceRules {
			fmt.Fprintf(out, "\nAnd %d more.\n", len(kinds)-i)
			break
		}
		ds := byKind[k]
		fmt.Fprintf(out, "- %s, only in %s: %d\n", scheduled.Code(k.Rule), k.Only, len(ds))
		for _, d := range ds[:min(len(ds), maxDifferenceExamples)] {
			fmt.Fprintf(out, "  - %s %s: %s\n", scheduled.Code(d.Repo), scheduled.Code(fmt.Sprintf("%s:%d", d.File, d.Line)), scheduled.Code(scheduled.Shorten(d.Text, 200)))
		}
	}
}

func writeDiffs(out io.Writer, all []repoDiff, known []knownDifference) {
	fmt.Fprintln(out, "| Repo | The same | Different | In generated files | Error |")
	fmt.Fprintln(out, "|---|---|---|---|---|")
	var same, different, generated int
	for _, d := range all {
		same, different, generated = same+d.Same, different+len(d.Differences), generated+d.Generated
		text := ""
		if d.Error != "" {
			text = strings.ReplaceAll(scheduled.Code(scheduled.Shorten(d.Error, 300)), "|", `\|`)
		}
		fmt.Fprintf(out, "| %s | %d | %d | %d | %s |\n", d.Repo, d.Same, len(d.Differences), d.Generated, text)
	}
	fmt.Fprintf(out, "| **total** | %d | %d | %d | |\n\n", same, different, generated)
	open, unused := unexplained(all, known)
	fmt.Fprintf(out, "%d differences have no reason in `bench/differences.yaml`.\n\n", len(open))
	writeDifferences(out, open)
	for _, k := range unused {
		fmt.Fprintf(out, "- The entry for %s in `bench/differences.yaml` covers nothing here: %s\n", scheduled.Code(k.Rule), k.Reason)
	}
}
