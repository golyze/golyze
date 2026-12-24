package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/golyze/golyze/internal/scheduled"
	"github.com/golyze/golyze/internal/upstream"
	"github.com/golyze/golyze/internal/upstream/findings"
)

func TestNightly(t *testing.T) {
	const m = "example.com/up"
	finding := func(line int, text string) findings.Finding {
		return findings.Finding{Rule: "up/naming", File: "x.go", Line: line, Text: text}
	}
	twice := func(fs ...findings.Finding) []findings.Run {
		r := findings.Run{Output: &findings.Output{Rules: []string{"up/naming"}, Findings: fs}}
		return []findings.Run{r, r}
	}
	one, two := finding(1, "bad name"), finding(2, "say ``` @someone")
	same := findings.Input{Name: "same", Base: twice(one), Head: twice(one)}
	more := findings.Input{Name: "more", Base: twice(one), Head: twice(one, two)}
	broken := findings.Input{Name: "broken", Base: twice(one), Head: []findings.Run{{Error: "exit 2: panic\nmore"}, {Error: "exit 2: panic"}}}
	untyped := func(name string) findings.Input {
		r := findings.Run{Output: &findings.Output{Rules: []string{"up/naming"}, Untyped: []string{"a.go"}}}
		return findings.Input{Name: name, Base: []findings.Run{r, r}, Head: []findings.Run{r, r}}
	}
	explained := map[string][]upstream.FindingRecord{"up/naming": {{Module: upstream.Module{Module: m, Version: "v1.1.0"}, Rule: "up/naming", Reason: "Also reports constants."}}}
	changed := Plan{Linters: []string{"up"}, Changes: []upstream.Change{{Module: m, Base: "v1.0.0", Head: "v1.1.0", Linters: []string{"up"}}}}
	with := func(edit func(*Plan)) Plan {
		p := changed
		edit(&p)
		return p
	}

	for _, tt := range []struct {
		name    string
		plan    Plan
		repos   []string
		in      []findings.Input
		title   string   // of the issue, if there is one
		body    []string // what it contains
		failed  []scheduled.Failure
		keep    []string
		settled bool
	}{
		{name: "no linter changed", settled: true},
		{name: "no difference", plan: changed, repos: []string{"same"}, in: []findings.Input{same}, settled: true},
		{
			name: "a rule changed", plan: changed, repos: []string{"same", "more"}, in: []findings.Input{same, more},
			title: "Explain why findings changed: up/naming",
			body: []string{
				"than at abc123, the last commit", "| example.com/up | v1.0.0 | v1.1.0 | up |", "      up/naming: \"\"\n",
				"| up/naming | 2 | 3 | 1 | 0 | 0 |", "- `more x.go:2`: ```` say ``` @someone ````",
			},
		},
		{
			name: "explained", plan: with(func(p *Plan) { p.Explained = explained }), repos: []string{"more"}, in: []findings.Input{more},
			settled: true,
		},
		{
			name: "a record of an earlier update was rewritten", plan: with(func(p *Plan) { p.Problems = []string{"wrong version"} }), repos: []string{"same"}, in: []findings.Input{same},
			settled: true,
		},
		{
			name: "a rule went silent, with a record", plan: with(func(p *Plan) { p.Explained = explained }), repos: []string{"more"},
			in:    []findings.Input{{Name: "more", Base: twice(one, two), Head: twice()}},
			title: "Explain why findings changed: up/naming",
			body:  []string{"up/naming lost all of its 2 findings", "Also reports constants."},
		},
		{
			name: "a repository could not be linted", plan: changed, repos: []string{"same", "broken"}, in: []findings.Input{same, broken},
			failed: []scheduled.Failure{{Key: "broken", Error: "golyze from the head commit: exit 2: panic"}},
			keep:   []string{changedKey},
		},
		{
			name: "a repository does not type-check", plan: with(func(p *Plan) { p.TestCode = []findings.TestCode{{Name: "test code"}} }), repos: []string{"untyped"},
			in:     []findings.Input{untyped("untyped"), untyped("test code")},
			failed: []scheduled.Failure{{Key: "untyped", Error: "1 files do not type-check, so no rule looked at them"}},
			keep:   []string{changedKey},
		},
		{
			name: "one job failed, and the other saw files that do not type-check", plan: changed, repos: []string{"broken"},
			in:     []findings.Input{broken, untyped("broken")},
			failed: []scheduled.Failure{{Key: "broken", Error: "golyze from the head commit: exit 2: panic; 1 files do not type-check, so no rule looked at them"}},
			keep:   []string{changedKey},
		},
		{
			name: "two jobs with a part of the linters each", plan: changed, repos: []string{"broken", "same"}, in: []findings.Input{broken, same, broken},
			failed: []scheduled.Failure{{Key: "broken", Error: "golyze from the head commit: exit 2: panic; golyze from the head commit: exit 2: panic"}},
			keep:   []string{changedKey},
		},
		{
			name: "results are missing",
			plan: with(func(p *Plan) { p.TestCode = []findings.TestCode{{Name: m + "@v1.1.0/a (2)"}} }), repos: []string{"more", "gone"}, in: []findings.Input{more},
			title: "Explain why findings changed: up/naming",
			failed: []scheduled.Failure{
				{Key: "gone", Error: "golyze from the base commit: the job that lints it did not finish; golyze from the head commit: the job that lints it did not finish"},
				{Key: m + "@v1.1.0/a-(2)", Error: "golyze from the base commit: the job that lints it did not finish; golyze from the head commit: the job that lints it did not finish"},
			},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			o := nightlyOpts{plan: filepath.Join(dir, "plan"), results: filepath.Join(dir, "results"), repos: tt.repos, base: "abc123", out: filepath.Join(dir, "out")}
			if err := writeJSON(filepath.Join(o.plan, planFile), tt.plan); err != nil {
				t.Fatal(err)
			}
			for i, in := range tt.in {
				if err := writeJSON(filepath.Join(o.results, fmt.Sprintf("findings-%d", i), in.Name+".json"), in); err != nil {
					t.Fatal(err)
				}
			}
			var out bytes.Buffer
			if err := nightly(o, &out); err != nil {
				t.Fatal(err)
			}
			if out.Len() == 0 {
				t.Error("it prints nothing")
			}
			if _, err := os.Stat(filepath.Join(o.out, "settled")); (err == nil) != tt.settled {
				t.Errorf("settled: %v, want %t", err, tt.settled)
			}
			got, err := scheduled.ReadReport(filepath.Join(o.out, "report.json"))
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(got.Advice, "#the-nightly-comparison") {
				t.Errorf("the advice is %q", got.Advice)
			}
			if !reflect.DeepEqual(got.Failed, tt.failed) || !slices.Equal(got.Keep, tt.keep) {
				t.Errorf("failed %q and kept %q, want %q and %q", got.Failed, got.Keep, tt.failed, tt.keep)
			}
			if tt.title == "" {
				if len(got.Issues) > 0 {
					t.Errorf("it asks for the issue %q", got.Issues[0].Title)
				}
				return
			}
			if len(got.Issues) != 1 || got.Issues[0].Title != tt.title {
				t.Fatalf("it asks for the issues %+v, want one with the title %q", got.Issues, tt.title)
			}
			for _, text := range tt.body {
				if !strings.Contains(got.Issues[0].Body, text) {
					t.Errorf("the issue lacks %q:\n%s", text, got.Issues[0].Body)
				}
			}
		})
	}

	t.Run("nothing was linted", func(t *testing.T) {
		dir := t.TempDir()
		if err := writeJSON(filepath.Join(dir, planFile), changed); err != nil {
			t.Fatal(err)
		}
		if err := nightly(nightlyOpts{plan: dir, results: dir + "/results", base: "abc123", out: dir}, &bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), "nothing was linted") {
			t.Errorf("got the error %v", err)
		}
	})
}
