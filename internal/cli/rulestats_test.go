package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/golyze/golyze/internal/baseline"
)

// printlns is a module in which local/noprintln finds n calls.
func printlns(t *testing.T, n int) {
	t.Helper()
	var code strings.Builder
	code.WriteString("package m\n\nfunc F() {\n")
	for i := range n {
		fmt.Fprintf(&code, "\tprintln(%d)\n", i)
	}
	code.WriteString("}\n")
	module(t, map[string]string{
		"go.mod":       goMod,
		".golyze.yaml": "rules:\n  local/noprintln: shadow\n",
		rulesFile:      printlnRule,
		"a.go":         code.String(),
	})
	t.Setenv("GOLYZE_STATE", t.TempDir())
}

var samplePlace = regexp.MustCompile(`(?m)^a\.go:\d+`)

// judgeSample is judgeSamples in the module here.
func judgeSample(t *testing.T, n, wrong int) {
	t.Helper()
	judgeSamples(t, map[string][2]int{".": {n, wrong}})
}

// judgeSamples writes judgments as golyze feedback does, which lints for each: as many as
// judged has for a module with the code and the rule that this one has, of which the
// second number are not useful.
func judgeSamples(t *testing.T, judged map[string][2]int) {
	t.Helper()
	places := samplePlace.FindAllString(succeed(t, "rule", "sample", "local/noprintln"), -1)
	wrote := succeed(t, "feedback", "local/noprintln", places[0], "--useful")
	path := strings.TrimSuffix(strings.TrimPrefix(wrote, "wrote "), "\n")
	first, err := baseline.ReadJudgment(path)
	if err != nil {
		t.Fatal(err)
	}
	removed(t, path)
	root, _, _ := strings.Cut(filepath.ToSlash(path), ".golyze/")
	file, _ := first.Place()
	for dir, n := range judged {
		for i := range n[0] {
			g := first
			// More than the sample stand for findings that were fixed since.
			line := 100 + i
			if i < len(places) {
				if _, err := fmt.Sscanf(places[i], "a.go:%d", &line); err != nil {
					t.Fatal(err)
				}
			}
			g.At, g.Code = fmt.Sprintf("%s:%d", file, line), fmt.Sprintf("println(%d)", line-4)
			if g.Useful = i >= n[1]; !g.Useful {
				g.Reason = "meant"
			}
			if _, err := baseline.AddJudgment(filepath.Join(root, dir), g); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func stats(t *testing.T, args ...string) ruleStats {
	t.Helper()
	var out ruleStats
	data := succeed(t, append([]string{"rule", "stats", "--format=json"}, args...)...)
	if err := json.Unmarshal([]byte(data), &out); err != nil {
		t.Fatalf("%v: %s", err, data)
	}
	return out
}

func wantStats(t *testing.T, want string) {
	t.Helper()
	if out := succeed(t, "rule", "stats"); out != want {
		t.Errorf("golyze rule stats:\n%s\nwant:\n%s", out, want)
	}
}

const statsHeader = "rule             level   findings  judged  not useful  suppressed  other reports\n"

func TestRuleStatsNamesARule(t *testing.T) {
	const named = "\nlocal/noprintln: 4 of 30 judged findings are not useful, above 10%. Narrow the rule or turn it off.\n"
	for wrong, want := range map[int]string{
		3: statsHeader + "local/noprintln  shadow        40      30     3 (10%)           0              0\n",
		4: statsHeader + "local/noprintln  shadow        40      30     4 (13%)           0              0\n" + named,
		2: statsHeader + "local/noprintln  shadow        40      30      2 (7%)           0              0\n\nlocal/noprintln: meets the 10% bar.\n",
	} {
		t.Run(fmt.Sprint(wrong), func(t *testing.T) {
			printlns(t, 40)
			judgeSample(t, 30, wrong)
			wantStats(t, want)
		})
	}
}

func TestRuleStatsTooFew(t *testing.T) {
	printlns(t, 40)
	judgeSample(t, 29, 29)
	wantStats(t, statsHeader+"local/noprintln  shadow        40      29     too few           0              0\n")

	printlns(t, 12)
	judgeSample(t, 11, 11)
	wantStats(t, statsHeader+"local/noprintln  shadow        12      11     too few           0              0\n")
	printlns(t, 12)
	judgeSample(t, 12, 1)
	if got := stats(t).Rules[0]; got.TooFew || got.Judged != 12 || got.NotUseful != 1 || got.AboveBar || !got.MeetsBar {
		t.Errorf("12 of 12: %+v", got)
	}
	// Fixing what is right leaves its judgments, or only the wrong ones would be
	// left of the rule.
	change(t, "a.go", "\tprintln(11)\n", "")
	change(t, "a.go", "\tprintln(10)\n", "")
	if got := stats(t).Rules[0]; got.Findings != 10 || got.Judged != 12 || got.NotUseful != 1 || got.TooFew {
		t.Errorf("after two were fixed: %+v", got)
	}
}

func TestRuleStatsOtherReportsAndChanges(t *testing.T) {
	printlns(t, 40)
	judgeSample(t, 30, 4)
	sample := succeed(t, "rule", "sample", "local/noprintln")
	var other string
	for i := range 40 {
		if place := fmt.Sprintf("a.go:%d", 4+i); !strings.Contains(sample, place+":") {
			other = place
			break
		}
	}
	succeed(t, "feedback", "local/noprintln", other, "--not-useful", "--reason", "seen in review")
	got := stats(t, "local/noprintln").Rules[0]
	if got.Judged != 30 || got.NotUseful != 4 || got.OtherReports != 1 || len(got.Reasons) != 5 {
		t.Errorf("with a report on its own: %+v", got)
	}
	if out := succeed(t, "rule", "stats", "local/noprintln"); !strings.Contains(out, other+" (reported on its own): seen in review\n") {
		t.Errorf("the reasons:\n%s", out)
	}
	if got := stats(t).Rules[0]; got.Reasons != nil {
		t.Errorf("reasons without a rule: %+v", got.Reasons)
	}

	put(t, map[string]string{"b.go": "package m\n"})
	change(t, rulesFile, "is for debugging", "is for tests")
	if got := stats(t).Rules[0]; got.Judged != 0 || got.OtherReports != 0 || got.Outdated != 31 {
		t.Errorf("after the rule changed: %+v", got)
	}
}

func TestRuleStatsOutdatedJudgments(t *testing.T) {
	const inRules = " in .golyze/feedback no longer counts, since the source of the rules in .golyze/rules has changed."
	printlns(t, 2)
	change(t, ".golyze.yaml", "shadow\n", "shadow\n  govet/unusedresult: error\n")
	put(t, map[string]string{
		"b.go":   "package m\n\nimport \"errors\"\n\nfunc G() {\n\terrors.New(\"x\")\n}\n",
		"c/c.go": "package c\n\nfunc F() {\n\tprintln()\n}\n",
	})
	rows := func(judged, wrong, errors string) string {
		return "rule                level   findings  judged  not useful  suppressed  other reports\n" +
			"govet/unusedresult  error          1       " + errors + "           0              0\n" +
			"local/noprintln     shadow         3       " + judged + wrong + "           0              0\n\n"
	}
	succeed(t, "feedback", "local/noprintln", "c/c.go:4", "--not-useful", "--reason", "meant")
	succeed(t, "feedback", "govet/unusedresult", "b.go:6", "--useful")
	change(t, rulesFile, "is for debugging", "is for tests")
	again := "local/noprintln: 1 judgment" + inRules + " To judge the findings again, run golyze rule sample local/noprintln\n"
	wantStats(t, rows("0", "     too few", "1      0 (0%)")+"govet/unusedresult: meets the 10% bar.\n"+again)

	// The judgment is of the options too. The line goes once the finding was judged
	// again, though the file is still there.
	change(t, ".golyze.yaml", "unusedresult: error\n", "unusedresult: {level: error, options: {funcs: [errors.New]}}\n")
	judgeSample(t, 2, 0)
	succeed(t, "feedback", "local/noprintln", "c/c.go:4", "--useful")
	wantStats(t, rows("3", "      0 (0%)", "0     too few")+"local/noprintln: meets the 10% bar.\n"+
		"govet/unusedresult: 1 judgment in .golyze/feedback no longer counts, since the options of the rule have changed. To judge the findings again, run golyze rule sample govet/unusedresult\n")

	// With the --config that the row is about, and also for a rule that finds nothing now.
	put(t, map[string]string{"ci/ci.yaml": "extends: [../.golyze.yaml]\n"})
	if out := succeed(t, "rule", "stats", "--config", "ci/ci.yaml"); !strings.Contains(out, "golyze rule sample govet/unusedresult --config ci/ci.yaml\n") {
		t.Errorf("with --config:\n%s", out)
	}
	change(t, rulesFile, "is for tests", "is for debugging and tests")
	put(t, map[string]string{"a.go": "package m\n", "c/c.go": "package c\n"})
	if got := stats(t).Rules; len(got) != 2 || got[1].Findings != 0 || got[1].Outdated != 4 {
		t.Errorf("without findings: %+v", got)
	}
	if out := succeed(t, "rule", "stats", "local/noprintln"); !strings.HasSuffix(out, "\nlocal/noprintln: 4 judgments in .golyze/feedback no longer count, since the source of the rules in .golyze/rules has changed. The rule finds nothing now, so there is nothing to judge.\n") {
		t.Errorf("without findings:\n%s", out)
	}

	// Turned off, the rule is as it was.
	change(t, ".golyze.yaml", "noprintln: shadow", "noprintln: off")
	if got := stats(t, "local/noprintln").Rules; len(got) != 1 || got[0].Outdated != 0 {
		t.Errorf("off: %+v", got)
	}
}

func TestRuleStatsWhileFindingsAreJudgedAgain(t *testing.T) {
	outdated := func(want int, line string) {
		t.Helper()
		if got := stats(t).Rules[0].Outdated; got != want {
			t.Errorf("Outdated = %d, want %d", got, want)
		}
		if out := succeed(t, "rule", "stats"); strings.Contains(out, "no longer count") != (want > 0) || !strings.Contains(out, line) {
			t.Errorf("golyze rule stats:\n%s\nwant: %s", out, line)
		}
	}
	const sample = "To judge the findings again, run golyze rule sample local/noprintln\n"
	printlns(t, 3)
	judgeSample(t, 3, 0)
	change(t, rulesFile, "is for debugging", "is for tests")
	outdated(3, sample)
	// The first is fixed, and the others move.
	change(t, "a.go", "\tprintln(0)\n", "\n\n\n")
	succeed(t, "feedback", "local/noprintln", "a.go:7", "--useful")
	outdated(1, sample)
	succeed(t, "feedback", "local/noprintln", "a.go:8", "--useful")
	outdated(0, "")
	// A finding that nobody judged brings none of them back.
	change(t, "a.go", "\tprintln(2)\n", "\tprintln(2)\n\tprintln(3)\n")
	outdated(0, "")

	// golyze rule sample does not list each finding that was judged.
	printlns(t, 31)
	listed := succeed(t, "rule", "sample", "local/noprintln")
	var other string
	for i := range 31 {
		if place := fmt.Sprintf("a.go:%d", 4+i); !strings.Contains(listed, place+":") {
			other = place
		}
	}
	succeed(t, "feedback", "local/noprintln", other, "--useful")
	change(t, rulesFile, "is for debugging", "is for tests")
	outdated(1, "golyze rule sample does not list the findings: "+other+". To judge them again, run golyze feedback local/noprintln <file>:<line> --useful, or --not-useful --reason \"...\"\n")
	succeed(t, "feedback", "local/noprintln", other, "--useful")
	outdated(0, "")
}

func TestRuleStatsSuppressedAndLevel(t *testing.T) {
	judgedModule(t, map[string]string{
		".golyze.yaml": "rules:\n  local/noprintln: shadow\n  golyze/foreign-suppression: error\n  govet/unusedresult: warning\noverrides:\n  - files: [\"c/**\"]\n    rules:\n      local/noprintln: error\n",
		"c/c.go":       "package c\n\nfunc G() {\n\tprintln() //golyze:ignore local/noprintln -- meant\n\t//golyze:ignore local/noprintln,govet/unusedresult -- nothing here\n\tprint()\n}\n",
		"a_test.go":    "package m\n\nimport (\n\t\"errors\"\n\t\"testing\"\n)\n\nfunc TestF(t *testing.T) {\n\terrors.New(\"t\") //golyze:ignore govet/unusedresult -- meant\n}\n",
	})
	t.Setenv("GOLYZE_STATE", t.TempDir())
	// A rule about golyze's comments has no row, even with a suppression.
	change(t, "c/c.go", "\tprint()\n", "\tprint() //golyze:ignore golyze/foreign-suppression -- meant\n\t//nolint\n\tprint()\n")
	// The second run has the packages from the cache.
	for range 2 {
		got := stats(t)
		want := []ruleNumbers{
			{Rule: "govet/unusedresult", Level: "warning", Findings: 1, Suppressed: 1, TooFew: true},
			{Rule: "local/noprintln", Level: "error", Findings: 2, Suppressed: 1, TooFew: true},
		}
		if fmt.Sprintf("%+v", got.Rules) != fmt.Sprintf("%+v", want) || got.Local != nil {
			t.Errorf("golyze rule stats: %+v, want %+v", got, want)
		}
	}
}

func TestRuleStatsOfTheMachine(t *testing.T) {
	shopRepo(t, map[string]string{"shop.go": listed, "fetch.go": fetched})
	out := succeed(t, "rule", "stats")
	if strings.Contains(out, "On this machine") {
		t.Errorf("without a log:\n%s", out)
	}
	runNew(t, 1)
	edit(t, "shop.go", "\tfmt.Sprint(f)\n", "\t_ = fmt.Sprint(f)\n")
	runNew(t, 1)
	out = succeed(t, "rule", "stats")
	const want = "\nOn this machine, from golyze run --new:\n" +
		"rule                  new  fixed*  line unchanged  removed  suppressed  open  runs until gone (median)\n" +
		"govet/unusedresult      1       1               0        0           0     0                         1\n" +
		"unused/unused-object    1       0               0        0           0     1                         -\n" +
		"* Its line changed, which can have another reason: in merged commits, 60 of 98 such changes were fixes.\n" +
		"  A fix on another line is under \"line unchanged\".\n"
	if !strings.HasSuffix(out, want) {
		t.Errorf("golyze rule stats:\n%s\nwant at its end:\n%s", out, want)
	}
	if got := stats(t, "govet/unusedresult").Local; len(got) != 1 || got[0].Fixed != 1 || *got[0].RunsUntilGone != 1 {
		t.Errorf("golyze rule stats govet/unusedresult: %+v", got)
	}
}

func TestRuleStatsCountsACommentOnce(t *testing.T) {
	printlns(t, 1)
	change(t, "a.go", "println(0)", "println(0) //golyze:ignore local/noprintln,local/noprintln -- meant")
	if got := stats(t).Rules; len(got) != 1 || got[0].Suppressed != 1 {
		t.Errorf("golyze rule stats: %+v", got)
	}
}

func TestRuleStatsOfARuleThatIsOff(t *testing.T) {
	printlns(t, 1)
	put(t, map[string]string{
		".golyze.yaml": "rules:\n  local/noprintln: off\noverrides:\n  - files: [\"c/**\"]\n    rules:\n      local/noprintln: error\n",
		"c/c.go":       "package c\n\nfunc G() {\n\tprintln()\n}\n",
	})
	succeed(t, "feedback", "local/noprintln", "c/c.go:4", "--not-useful", "--reason", "meant")
	if err := os.RemoveAll("c"); err != nil {
		t.Fatal(err)
	}
	if got := stats(t, "local/noprintln").Rules; len(got) != 1 || got[0].Level != "off" || got[0].Judged != 1 || len(got[0].Reasons) != 1 {
		t.Errorf("golyze rule stats local/noprintln: %+v", got)
	}
}

func TestRuleStatsLevelOfTheLintedFiles(t *testing.T) {
	printlns(t, 1)
	put(t, map[string]string{
		// go.mod matches no override, and the build leaves out the other file.
		".golyze.yaml": "rules:\n  local/noprintln: error\noverrides:\n  - files: [\"**/*.go\"]\n    rules:\n      local/noprintln: shadow\n  - files: [\"b.go\"]\n    rules:\n      local/noprintln: warning\n",
		"b.go":         "//go:build never\n\npackage m\n",
	})
	if got := stats(t).Rules[0]; got.Level != "shadow" {
		t.Errorf("level = %s", got.Level)
	}
}

func TestRuleStatsWithCodeThatDoesNotCompile(t *testing.T) {
	printlns(t, 2)
	judgeSample(t, 2, 1)
	put(t, map[string]string{"b/b.go": "package b\n\nvar X int = \"\"\n"})
	if got := stats(t).Rules[0]; !got.TooFew || got.Judged != 2 {
		t.Errorf("golyze rule stats: %+v", got)
	}
}

func TestRuleStatsUsage(t *testing.T) {
	printlns(t, 1)
	for _, args := range [][]string{{"local/nope"}, {"golyze/syntax"}, {"nope"}, {""}, {"--format=xml"}} {
		if code, stdout, stderr := printed(append([]string{"rule", "stats"}, args...)...); code != 2 || stdout != "" {
			t.Errorf("golyze rule stats %q: exit %d\n%s%s", args, code, stdout, stderr)
		}
	}
}

func TestMedian(t *testing.T) {
	if got := *median([]int{3, 1, 2, 9}); got != 2.5 {
		t.Errorf("median = %v", got)
	}
}
