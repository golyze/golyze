package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/golyze/golyze/internal/benchpage"
	"github.com/golyze/golyze/internal/scheduled"
)

// writePageRun writes what a Bench tools run leaves for the repositories.
func writePageRun(t *testing.T, golyze string, wall float64, repos ...string) string {
	t.Helper()
	dir := t.TempDir()
	var samples strings.Builder
	for _, repo := range repos {
		for _, c := range benchpage.Columns() {
			b, _ := json.Marshal(Sample{Repo: repo, Tool: c.Tool, Scenario: c.Scenario, WallSec: wall})
			samples.Write(append(b, '\n'))
		}
		m := meta{Started: time.Date(2026, 12, 29, 0, 0, 0, 0, time.UTC), Go: "1.27.5", Host: map[string]string{
			"cpu": "fast", "golyze": golyze, staticcheckTool: "staticcheck 2026.2.2 (0.8.2)",
		}}
		if err := writeJSON(filepath.Join(dir, "meta-"+repo+".json"), m); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "samples.jsonl"), []byte(samples.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestUpdatePage(t *testing.T) {
	name := filepath.Join(t.TempDir(), "benchmarks.json")
	check := func(golyze string, want map[string]float64) {
		t.Helper()
		d, err := benchpage.Read(name)
		if err != nil {
			t.Fatal(err)
		}
		got := map[string]float64{}
		for _, r := range d.Repos {
			got[r.Name] = r.Seconds["golyze"][scenarioWarm][0]
		}
		if d.Golyze != golyze || d.Go != "1.27.5" || d.Staticcheck != "v0.8.2" || fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("got %s, %s, %s with %v; want golyze %s with %v", d.Golyze, d.Go, d.Staticcheck, got, golyze, want)
		}
	}
	update := func(dir string) {
		t.Helper()
		if err := updatePage(dir, "https://example.com/run", name); err != nil {
			t.Fatal(err)
		}
	}
	update(writePageRun(t, "golyze v0.1.0", 1, "a", "b"))
	check("v0.1.0", map[string]float64{"a": 1, "b": 1})
	update(writePageRun(t, "golyze v0.1.0", 2, "b"))
	check("v0.1.0", map[string]float64{"a": 1, "b": 2})
	update(writePageRun(t, "golyze v0.2.0", 3, "b"))
	check("v0.2.0", map[string]float64{"b": 3})

	refuse := func(what, dir, want string) {
		t.Helper()
		if err := updatePage(dir, "u", name); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", what, err)
		}
	}
	refuse("a version that is no release", writePageRun(t, "golyze v0.2.1-0.20261229012546-d6936d5bb3fa", 4, "b"), "-f head=<tag>")
	rewrite := func(old, new string) string {
		dir := writePageRun(t, "golyze v0.2.0", 4, "b")
		file := filepath.Join(dir, "samples.jsonl")
		text, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(text), old) {
			t.Fatalf("no %s in the samples", old)
		}
		if err := os.WriteFile(file, []byte(strings.Replace(string(text), old, new, 1)), 0o644); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	refuse("a failed sample", rewrite(`"issues":0}`, `"issues":0,"error":"no space left"}`), "no space left")
	refuse("a missing column", rewrite(`"scenario":"edit-shift"`, `"scenario":"other"`), "no times of b")
	mixed := writePageRun(t, "golyze v0.2.0", 4, "a", "b")
	if err := os.Rename(filepath.Join(writePageRun(t, "golyze v0.1.0", 4, "b"), "meta-b.json"), filepath.Join(mixed, "meta-b.json")); err != nil {
		t.Fatal(err)
	}
	refuse("two versions", mixed, "other versions")
	check("v0.2.0", map[string]float64{"b": 3})
}

func TestStale(t *testing.T) {
	page := &benchpage.Data{Golyze: "v0.1.0", Go: "1.27.5", Staticcheck: "v0.8.2", Repos: []benchpage.Repo{{Name: "a"}, {Name: "b"}}}
	const csv = `,golyze-base,,golyze,,,
,sec/op,CI,sec/op,CI,vs base,P
Warm/repo=a/procs=0,0.1,1%%,0.1,1%%,%s,p=0.000 n=10
EditApi/repo=b/procs=0,0.1,1%%,0.1,1%%,%s,p=0.000 n=10
CiCold/repo=a/procs=0,0.1,1%%,0.2,1%%,+100.00%%,p=0.000 n=10
geomean,0.1,,0.1,,+0.00%%,
`
	run := func(warm, api string, again float64, repos ...string) string {
		t.Helper()
		dir := t.TempDir()
		write := func(name string, samples []Sample) {
			var b strings.Builder
			for _, s := range samples {
				line, _ := json.Marshal(s)
				b.Write(append(line, '\n'))
			}
			if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, name), []byte(b.String()), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		var samples []Sample
		for _, repo := range repos {
			for _, s := range pageScenarios() {
				samples = append(samples, Sample{Repo: repo, Tool: "golyze", Scenario: s, WallSec: 1}, Sample{Repo: repo, Tool: "golyze-base", Scenario: s, WallSec: 1})
			}
		}
		write("samples.jsonl", samples)
		write("again/samples.jsonl", []Sample{
			{Repo: "a", Tool: "golyze", Scenario: scenarioWarm, WallSec: again}, {Repo: "a", Tool: "golyze-base", Scenario: scenarioWarm, WallSec: 1},
		})
		if err := os.WriteFile(filepath.Join(dir, "benchstat.csv"), fmt.Appendf(nil, csv, warm, api), 0o644); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	for _, tt := range []struct {
		name            string
		dir             string
		goVersion       string
		want            []string // lines of the issue, none when it is not to be open
		failed, keeping bool
	}{
		{name: "nothing moved", dir: run("+9.00%", "~", 1, "a", "b"), goVersion: "1.27.5"},
		{name: "slower twice", dir: run("+12.00%", "~", 1.11, "a", "b"), goVersion: "1.27.5", want: []string{"- a, warm: +12%"}},
		{name: "slower once", dir: run("+12.00%", "~", 1.05, "a", "b"), goVersion: "1.27.5"},
		{name: "slower and not measured again", dir: run("~", "+12.00%", 1, "a", "b"), goVersion: "1.27.5", failed: true, keeping: true},
		{name: "faster", dir: run("~", "-30.00%", 1, "a", "b"), goVersion: "1.27.5", want: []string{"- b, edit-api: -30%"}},
		{name: "another Go", dir: run("~", "~", 1, "a", "b"), goVersion: "1.28.0", want: []string{"- The page has the go vet of Go 1.27.5, and the corpus is on Go 1.28.0."}},
		{name: "one repository missing", dir: run("~", "~", 1, "a"), goVersion: "1.27.5", failed: true, keeping: true},
		{name: "one missing and one moved", dir: run("-12.00%", "~", 1, "a"), goVersion: "1.27.5", want: []string{"- a, warm: -12%"}, failed: true},
		{name: "nothing measured", dir: t.TempDir(), goVersion: "1.27.5", failed: true, keeping: true},
	} {
		out := filepath.Join(t.TempDir(), "report.json")
		o := staleOpts{repos: []Repo{{Name: "a"}, {Name: "b"}, {Name: "not on the page"}}, goVersion: tt.goVersion, staticcheck: "v0.8.2", dir: tt.dir, out: out}
		if err := stale(page, o, io.Discard); err != nil {
			t.Errorf("%s: %v", tt.name, err)
			continue
		}
		r, err := scheduled.ReadReport(out)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, i := range r.Issues {
			for line := range strings.SplitSeq(i.Body, "\n") {
				if strings.HasPrefix(line, "- ") {
					got = append(got, line)
				}
			}
		}
		if !slices.Equal(got, tt.want) || (len(r.Failed) > 0) != tt.failed || (len(r.Keep) > 0) != tt.keeping {
			t.Errorf("%s: got %q, failed %v, keep %v", tt.name, got, r.Failed, r.Keep)
		}
	}
}
