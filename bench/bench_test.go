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

	"golang.org/x/mod/modfile"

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
	if !strings.Contains(before, "func A()") || !strings.HasPrefix(after, "type T") {
		t.Fatalf("marker not placed before the first declaration in the second half:\n%s", got)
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

func TestBenchLine(t *testing.T) {
	got := benchLine(Sample{Repo: "sys", Tool: "golyze", Scenario: "dev-cold", Procs: 2, WallSec: 0.097, UserSec: 0.2, SysSec: 0.05})
	want := "BenchmarkDevCold/repo=sys/procs=2 1 97000000 ns/op 250000000 cpu-ns/op"
	if got != want {
		t.Fatalf("benchLine = %q, want %q", got, want)
	}
}

func TestJudge(t *testing.T) {
	in := `,golyze-base,,golyze,,,
,sec/op,CI,sec/op,CI,vs base,P
DevCold/repo=sys/procs=0,0.43,1%,0.44,2%,~,p=0.739 n=10
EditAppend/repo=sys/procs=0,0.0713,2%,0.0722,1%,+1.28%,p=0.029 n=10
Warm/repo=lo/procs=0,0.027,3%,0.030,3%,+11.00%,p=0.000 n=10
geomean,0.248,,0.250,,+0.80%,

,golyze-base,,golyze,,,
,cpu-sec/op,CI,cpu-sec/op,CI,vs base,P
DevCold/repo=sys/procs=0,0.9,1%,0.8,1%,-11.11%,p=0.000 n=10
geomean,0.9,,0.8,,-11.11%,
`
	changes, geomeans, err := judge(strings.NewReader(in), 3)
	if err != nil {
		t.Fatal(err)
	}
	want := []Change{
		{Unit: "sec/op", Name: "Warm/repo=lo/procs=0", DeltaPct: 11, P: "p=0.000 n=10"},
		{Unit: "cpu-sec/op", Name: "DevCold/repo=sys/procs=0", DeltaPct: -11.11, P: "p=0.000 n=10"},
	}
	if !reflect.DeepEqual(changes, want) {
		t.Fatalf("changes = %+v, want %+v", changes, want)
	}
	if g := geomeans["sec/op"]; math.Abs(g-0.806) > 0.01 {
		t.Fatalf("geomean sec/op = %v", g)
	}
	var out strings.Builder
	if !writeJudgement(&out, changes, geomeans, 3) {
		t.Fatalf("a slower wall-time row must count as a regression:\n%s", out.String())
	}
	if writeJudgement(&out, changes[1:], geomeans, 3) {
		t.Fatal("a faster row alone must not count as a regression")
	}
	slowerCPU := []Change{{Unit: "cpu-sec/op", Name: "DevCold/repo=sys/procs=0", DeltaPct: 9, P: "p=0.000 n=10"}}
	if writeJudgement(&out, slowerCPU, geomeans, 3) {
		t.Fatal("a slower CPU-time row must only be reported")
	}
}

func TestJudgeAgain(t *testing.T) {
	rows := func() []Change {
		return []Change{
			{Unit: "sec/op", Name: "EditAppend/repo=lo/procs=0", DeltaPct: 6, P: "p=0.019 n=10"},
			{Unit: "cpu-sec/op", Name: "Warm/repo=lo/procs=0", DeltaPct: 6, P: "p=0.019 n=10"},
		}
	}
	if got := slowerScenarios(rows(), "lo"); !reflect.DeepEqual(got, []string{"edit-append"}) {
		t.Fatalf("scenarios to measure again = %v", got)
	}
	if got := slowerScenarios(rows(), "sys"); got != nil {
		t.Fatalf("scenarios to measure again for a repository that is not slower = %v", got)
	}
	for _, tc := range []struct {
		name     string
		scenario string // "" for a run without a second measurement
		head     float64
		fails    bool
	}{
		{"not measured again", "", 0, true},
		{"another row measured again", "warm", 1, true},
		{"slower again", "edit-append", 1.02, true},
		{"not slower again", "edit-append", 1.01, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if tc.scenario != "" {
				var in strings.Builder
				for tool, wall := range map[string]float64{"golyze": tc.head, "golyze-base": 1} {
					b, _ := json.Marshal(Sample{Repo: "lo", Tool: tool, Scenario: tc.scenario, WallSec: wall})
					in.Write(append(b, '\n'))
				}
				if err := os.Mkdir(filepath.Join(dir, againDir), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, againDir, "samples.jsonl"), []byte(in.String()), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			changes := rows()
			if err := addAgain(dir, changes); err != nil {
				t.Fatal(err)
			}
			var out strings.Builder
			if got := writeJudgement(&out, changes, nil, 3); got != tc.fails {
				t.Fatalf("fails = %v, want %v:\n%s", got, tc.fails, out.String())
			}
		})
	}
}

func TestRatios(t *testing.T) {
	line := func(tool string, i int, wall, cpu float64, issues int, errText string) string {
		b, _ := json.Marshal(Sample{Repo: "r", Tool: tool, Scenario: "dev-cold", Index: i, WallSec: wall, UserSec: cpu, Issues: issues, Error: errText})
		return string(b) + "\n"
	}
	var in strings.Builder
	// The machine slows down by half for sample 1; pairing keeps the ratio.
	in.WriteString(line("golyze", 0, 1, 2, 7, ""))
	in.WriteString(line("guff", 0, 2, 2, 9, ""))
	in.WriteString(line("golyze", 1, 1.5, 3, 7, ""))
	in.WriteString(line("guff", 1, 3, 3, 9, ""))
	in.WriteString(line("golyze", 2, 1, 2, 0, "boom"))
	in.WriteString(line("guff", 2, 2, 2, 9, ""))
	rs, err := ratios(strings.NewReader(in.String()), []string{"guff", "golangci-lint"})
	if err != nil {
		t.Fatal(err)
	}
	if len(rs) != 1 {
		t.Fatalf("want one cell (no golangci-lint samples), got %+v", rs)
	}
	r := rs[0]
	if r.Pairs != 2 || r.Failed != 1 || r.Wall != 0.5 || r.WallLo != 0.5 || r.WallHi != 0.5 || r.CPUTime != 1 {
		t.Fatalf("got %+v", r)
	}
	if !reflect.DeepEqual(r.GolyzeIssues, []int{7}) || !reflect.DeepEqual(r.AgainstIssues, []int{9}) {
		t.Fatalf("issues: got %v / %v", r.GolyzeIssues, r.AgainstIssues)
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
	want := "\n// GolyzeBench120golyze is a golyze bench edit.\nfunc GolyzeBench120golyze() {}\n"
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
			{Repo: "r", Tool: "guff", Scenario: "warm", Index: i, WallSec: 9},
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

func TestAlignVersionsGivesGolangciGolyzesVersions(t *testing.T) {
	out, err := alignVersions([]byte(`module golangci-lint

require (
	example.com/newer v1.3.0
	example.com/older v1.0.0
	example.com/unknown v1.0.0
)
`), []byte(`module golyze

require (
	example.com/copied v1.1.0
	example.com/newer v1.2.0
	example.com/older v1.1.0 // indirect
)

replace example.com/copied => ./copied
`), map[string]string{"example.com/older": "v1.2.0", "example.com/linter": "v1.0.0"})
	if err != nil {
		t.Fatal(err)
	}
	mod, err := modfile.Parse("go.mod", out, nil)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, r := range mod.Replace {
		got[r.Old.String()] = r.New.String()
	}
	want := map[string]string{
		"example.com/copied": "example.com/copied@v1.1.0",
		"example.com/newer":  "example.com/newer@v1.2.0",
		"example.com/older":  "example.com/older@v1.2.0",
		"example.com/linter": "example.com/linter@v1.0.0",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("replaced %v, want %v", got, want)
	}
}

func TestMoreCountsRepeatedFindings(t *testing.T) {
	a, b, c := scheduled.Finding{Repo: "a"}, scheduled.Finding{Repo: "b"}, scheduled.Finding{Repo: "c"}
	got := more(map[scheduled.Finding]int{b: 3, a: 1, c: 1}, map[scheduled.Finding]int{b: 1, c: 2})
	if want := []scheduled.Finding{a, b, b}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}
