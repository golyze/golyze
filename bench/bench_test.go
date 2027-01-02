package main

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/golyze/golyze/internal/scheduled"
)

func TestMedian(t *testing.T) {
	for _, tc := range []struct {
		in   []float64
		want float64
	}{
		{[]float64{3, 1, 2}, 2},
		{[]float64{4, 1, 3, 2}, 2.5},
		{[]float64{7}, 7},
	} {
		if got := median(tc.in); got != tc.want {
			t.Errorf("median(%v) = %v, want %v", tc.in, got, tc.want)
		}
	}
	if !math.IsNaN(median(nil)) {
		t.Error("median(nil) should be NaN")
	}
}

func TestMedianCIIsStableAndBracketsMedian(t *testing.T) {
	xs := []float64{1.0, 1.1, 0.9, 1.05, 0.95, 1.2, 0.8}
	lo1, hi1 := medianCI(xs)
	lo2, hi2 := medianCI(xs)
	if lo1 != lo2 || hi1 != hi2 {
		t.Fatalf("interval changed between calls: (%v,%v) vs (%v,%v)", lo1, hi1, lo2, hi2)
	}
	if m := median(xs); lo1 > m || hi1 < m {
		t.Fatalf("interval (%v,%v) does not contain median %v", lo1, hi1, m)
	}
}

func TestHalfSplitNoise(t *testing.T) {
	if got := halfSplitNoise([]float64{1, 1, 1, 1}); got != 0 {
		t.Errorf("identical samples: got %v, want 0", got)
	}
	if got := halfSplitNoise([]float64{1, 2, 1, 2}); math.Abs(got-1/1.5) > 1e-9 {
		t.Errorf("alternating samples: got %v, want %v", got, 1/1.5)
	}
	if !math.IsNaN(halfSplitNoise([]float64{1, 2, 3})) {
		t.Error("fewer than 4 samples should be NaN")
	}
}

const editSrc = `package p

import "fmt"

func A() { fmt.Println("a") }

type T struct{}

func B() {}

func C() {}
`

func TestAppendCommentMovesNothing(t *testing.T) {
	got := string(appendComment([]byte(editSrc), "n1"))
	if !strings.HasPrefix(got, editSrc) || !strings.HasSuffix(got, "// golyze-bench n1\n") {
		t.Fatalf("unexpected result:\n%s", got)
	}
}

func TestInsertMiddleShiftsLaterDeclarations(t *testing.T) {
	got := string(insertMiddle([]byte(editSrc), "n2"))
	before, after, ok := strings.Cut(got, "// golyze-bench n2\n")
	if !ok {
		t.Fatalf("marker missing:\n%s", got)
	}
	if !strings.Contains(before, "func A()") || !strings.HasPrefix(after, "\ntype T") {
		t.Fatalf("marker not placed before the first declaration in the second half:\n%s", got)
	}
}

func TestInsertMiddleKeepsDocComment(t *testing.T) {
	const doc = "// T is a type.\n//\n// Since: 2.8\ntype T struct{}\n"
	src := "package p\n\nfunc A() {}\n\n" + doc
	if got, want := string(insertMiddle([]byte(src), "n3")), "package p\n\nfunc A() {}\n\n// golyze-bench n3\n\n"+doc; got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestEnvOverridesInheritedGoVariables(t *testing.T) {
	t.Setenv("GOFLAGS", "-mod=vendor")
	t.Setenv("GOCACHE", "/somewhere")
	c := &Corpus{Env: map[string]string{"CGO_ENABLED": "0"}}
	r := Repo{Name: "x", Env: map[string]string{"CGO_ENABLED": "1"}}
	env := c.env(Workdir("/w"), r, map[string]string{"GOCACHE": "/c"})
	want := map[string]string{"GOFLAGS": "", "GOCACHE": "/c", "CGO_ENABLED": "1", "GOWORK": "off", "GOTOOLCHAIN": "local"}
	got := map[string]string{}
	for _, kv := range env {
		k, v, _ := strings.Cut(kv, "=")
		if _, dup := got[k]; dup {
			t.Fatalf("duplicate %s in env", k)
		}
		got[k] = v
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %q, want %q", k, got[k], v)
		}
	}
}

func TestLookPathUsesChildPath(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "go")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := lookPath("go", []string{"PATH=" + dir}); got != bin {
		t.Fatalf("lookPath = %q, want %q", got, bin)
	}
	if got := lookPath("/abs/go", []string{"PATH=" + dir}); got != "/abs/go" {
		t.Fatalf("absolute path changed to %q", got)
	}
}

func TestTimes(t *testing.T) {
	dir := t.TempDir()
	var in strings.Builder
	add := func(repo, tool, scenario string, wall float64, errText string) {
		b, _ := json.Marshal(Sample{Repo: repo, Tool: tool, Scenario: scenario, WallSec: wall, Error: errText})
		in.Write(append(b, '\n'))
	}
	for _, wall := range []float64{0.1, 0.3, 0.2} {
		add("a", "golyze", scenarioEditAppend, wall, "")
		add("a", staticcheckTool, scenarioEditAppend, 10*wall, "")
		add("a", "golyze", publishedPrefix+scenarioEditAppend, 2*wall, "")
	}
	add("a", staticcheckTool, scenarioEditAppend, 9, "boom")
	add("b", "golyze", scenarioEditAppend, 0.4, "")
	add("b", "golyze", scenarioDevCold, 1.5, "")
	if err := os.WriteFile(filepath.Join(dir, "samples.jsonl"), []byte(in.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := writeJSON(filepath.Join(dir, "meta-a.json"), map[string]any{"host": map[string]string{"cpu": "fast"}}); err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	if err := timesCmd(dir, &out); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	for _, want := range []string{
		"| a | 200ms | – | 2.00s (1 failed) | 400ms | fast |",
		"| b | 400ms | – | – | – |  |",
		"| **median** | 300ms | – | 2.00s | 400ms | |",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in\n%s", want, got)
		}
	}
	if strings.Index(got, scenarioDevCold) > strings.Index(got, scenarioEditAppend) {
		t.Errorf("the scenarios are out of order:\n%s", got)
	}
}

func TestLintAddsTheHeadDelay(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "golyze")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\nsleep 0.05\necho '{\"Issues\":[]}'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	c := &Corpus{}
	r := Repo{Name: "r"}
	w := Workdir(dir)
	if err := os.MkdirAll(w.repo(r), 0o755); err != nil {
		t.Fatal(err)
	}
	run := func(delay float64) time.Duration {
		headDelay = delay
		defer func() { headDelay = 0 }()
		res, err := lint(c, w, linter{name: "golyze", bin: bin}, r, runOpts{cache: filepath.Join(dir, "cache")})
		if err != nil {
			t.Fatal(err)
		}
		return res.Usage.Wall
	}
	run(0) // the first exec of the script is slower
	plain, delayed := run(0), run(1)
	if delayed < plain*3/2 {
		t.Errorf("wall %v with the run's own time added, %v without", delayed, plain)
	}
}

func TestAddExportedFuncChangesTheAPI(t *testing.T) {
	got := string(addExportedFunc([]byte(editSrc), "12-0-golyze"))
	want := "\n// GolyzeBench120golyze is a golyze bench edit.\nfunc GolyzeBench120golyze(x int) int { return x + 1 }\n"
	if !strings.HasPrefix(got, editSrc) || !strings.HasSuffix(got, want) {
		t.Fatalf("unexpected result:\n%s", got)
	}
}

func TestPercentile(t *testing.T) {
	xs := []float64{5, 1, 4, 2, 3, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20}
	for p, want := range map[float64]float64{50: 10, 95: 19, 100: 20, 0: 1} {
		if got := percentile(xs, p); got != want {
			t.Errorf("percentile(%v) = %v, want %v", p, got, want)
		}
	}
	if !math.IsNaN(percentile(nil, 95)) {
		t.Error("percentile(nil) should be NaN")
	}
}

func TestLatencyTable(t *testing.T) {
	dir := t.TempDir()
	var lines []string
	for i, w := range []float64{0.05, 0.06, 0.2} {
		for _, s := range []Sample{
			{Repo: "r", Tool: "golyze", Scenario: "warm", Index: i, WallSec: w},
			{Repo: "r", Tool: "golyze", Scenario: "edit-api", Index: i, WallSec: 1},
			{Repo: "r", Tool: staticcheckTool, Scenario: "warm", Index: i, WallSec: 9},
		} {
			b, _ := json.Marshal(s)
			lines = append(lines, string(b))
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "samples.jsonl"), []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "meta-r.json"), []byte(`{"host":{"cpu":"M1"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	if err := latencyCmd(dir, &b); err != nil {
		t.Fatal(err)
	}
	out := b.String()
	for _, want := range []string{
		"| r | warm | 3 | 60ms | 200ms | 200ms | 100ms ✗ | M1 |",
		"| r | edit-api | 3 | 1.00s | 1.00s | 1.00s | – | M1 |",
		"| M1 | warm | 0/1 | 2.00 |",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
}

func TestSaveFileRenamesOverThePath(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "a.go")
	if err := os.WriteFile(path, []byte("package a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := saveFile(path, []byte("package a\n\n// x\n")); err != nil {
		t.Fatal(err)
	}
	after, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if os.SameFile(before, after) {
		t.Error("saveFile wrote in place; want a new file renamed over the path")
	}
	if b, _ := os.ReadFile(path); string(b) != "package a\n\n// x\n" {
		t.Errorf("content %q", b)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Errorf("directory holds %d entries, want 1", len(entries))
	}
}

func TestMoreCountsRepeatedFindings(t *testing.T) {
	a, b, c := scheduled.Finding{Repo: "a"}, scheduled.Finding{Repo: "b"}, scheduled.Finding{Repo: "c"}
	got := more(map[scheduled.Finding]int{b: 3, a: 1, c: 1}, map[scheduled.Finding]int{b: 1, c: 2})
	if want := []scheduled.Finding{a, b, b}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}
