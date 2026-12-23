package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/golyze/golyze/internal/upstream"
	"github.com/golyze/golyze/internal/upstream/findings"
)

func TestReport(t *testing.T) {
	const m = "example.com/up"
	at := func(rule string, line int, text string) findings.Finding {
		return findings.Finding{Rule: rule, File: "x.go", Line: line, Text: text}
	}
	twice := func(fs ...findings.Finding) []findings.Run {
		r := findings.Run{Output: &findings.Output{Rules: []string{"up/naming", "up/layout"}, Findings: fs}}
		return []findings.Run{r, r}
	}
	explained := func(rules ...string) map[string][]upstream.FindingRecord {
		out := map[string][]upstream.FindingRecord{}
		for _, r := range rules {
			out[r] = []upstream.FindingRecord{{Module: upstream.Module{Module: m, Version: "v1.1.0"}, Rule: r, Reason: "Also reports constants; intended upstream."}}
		}
		return out
	}
	one, two := at("up/naming", 1, "bad name"), at("up/naming", 2, "bad name")
	for _, tt := range []struct {
		name string
		plan Plan
		in   findings.Input
		open []string // what each line under Open contains
		text []string // of the Markdown
	}{
		{
			name: "no difference",
			in:   findings.Input{Base: twice(one), Head: twice(one)},
			text: []string{"No difference in 1 rules", "before or after: up/layout"},
		},
		{
			name: "new finding",
			in:   findings.Input{Base: twice(one), Head: twice(one, two)},
			open: []string{"does not explain why the findings of these rules changed: up/naming"},
			text: []string{"`` repo x.go:2 ``: `` bad name ``", "  example.com/up:\n    v1.1.0:\n      up/naming: \"\"\n"},
		},
		{
			name: "explained",
			plan: Plan{Explained: explained("up/naming")},
			in:   findings.Input{Base: twice(one), Head: twice(one, two)},
			text: []string{"| up/naming | 1 | 2 | 1 | 0 | 0 | Also reports constants; intended upstream. |"},
		},
		{
			name: "another message",
			in:   findings.Input{Base: twice(one), Head: twice(at("up/naming", 1, "worse name"))},
			open: []string{"up/naming"},
			text: []string{"| up/naming | 1 | 1 | 0 | 0 | 1 |", "before: `` bad name ``\n  - after: `` worse name ``"},
		},
		{
			name: "a rule went silent, with a record",
			plan: Plan{Explained: explained("up/naming")},
			in:   findings.Input{Base: twice(one, two), Head: twice()},
			open: []string{"up/naming lost all of its 2 findings"},
		},
		{
			name: "a removed rule",
			in: findings.Input{
				Base: []findings.Run{{Output: &findings.Output{Rules: []string{"up/gone", "up/naming"}}}, {Output: &findings.Output{Rules: []string{"up/gone", "up/naming"}}}},
				Head: twice(),
			},
			open: []string{"golyze no longer has the rules up/gone"},
			text: []string{"New: up/layout. Removed: up/gone.", "      up/gone: \"\"\n"},
		},
		{
			name: "one side failed",
			in:   findings.Input{Base: twice(one), Head: []findings.Run{{Error: "exit 1: panic\nmore"}, {Error: "exit 1: panic"}}},
			open: []string{"repo could not be linted with golyze from the head commit: exit 1: panic"},
		},
		{
			name: "an option without a decision, and a record for another version",
			plan: Plan{
				Items:    []upstream.ItemDifference{{Module: m, Added: []upstream.ItemChange{{Item: "flag new", Golyze: "not decided"}}, Problems: []string{"example.com/up has flag new"}}},
				Problems: []string{"wrong version"},
			},
			in:   findings.Input{Base: twice(one), Head: twice(one)},
			open: []string{"example.com/up has flag new", "wrong version"},
			text: []string{"| example.com/up | added | flag new | not decided |"},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			tt.plan.Changes = []upstream.Change{{Module: "example.com/lib", Head: "v0.1.0", Linters: []string{"other"}}, {Module: m, Base: "v1.0.0", Head: "v1.1.0", Linters: []string{"up"}}}
			tt.in.Name = "repo"
			for name, v := range map[string]any{"plan/plan.json": tt.plan, "results/repo.json": tt.in} {
				data, err := json.Marshal(v)
				if err != nil {
					t.Fatal(err)
				}
				if err := writeFile(filepath.Join(dir, name), data); err != nil {
					t.Fatal(err)
				}
			}
			var out bytes.Buffer
			err := report(filepath.Join(dir, "plan"), filepath.Join(dir, "results"), filepath.Join(dir, "result.json"), &out)
			if len(tt.open) == 0 && err != nil || len(tt.open) > 0 && !errors.Is(err, errOpen) {
				t.Errorf("got the error %v with %d things open", err, len(tt.open))
			}
			var got Result
			if err := readJSON(filepath.Join(dir, "result.json"), &got); err != nil {
				t.Fatal(err)
			}
			ok := len(got.Open) == len(tt.open)
			for i := range min(len(got.Open), len(tt.open)) {
				ok = ok && strings.Contains(got.Open[i], tt.open[i])
			}
			if !ok {
				t.Errorf("open %q, want %q", got.Open, tt.open)
			}
			for _, text := range append(tt.text, tt.open...) {
				if !strings.Contains(out.String(), text) {
					t.Errorf("the report lacks %q:\n%s", text, out.String())
				}
			}
		})
	}

	t.Run("no results", func(t *testing.T) {
		dir := t.TempDir()
		if err := writeFile(filepath.Join(dir, planFile), []byte("{}")); err != nil {
			t.Fatal(err)
		}
		if err := report(dir, filepath.Join(dir, "results"), "", &bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), "nothing was linted") {
			t.Errorf("got the error %v", err)
		}
	})
}
