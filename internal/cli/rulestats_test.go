package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"
)

// printlns is a module in which local/no-println finds n calls.
func printlns(t *testing.T, n int) {
	t.Helper()
	var code strings.Builder
	code.WriteString("package m\n\nfunc F() {\n")
	for i := range n {
		fmt.Fprintf(&code, "\tprintln(%d)\n", i)
	}
	code.WriteString("}\n")
	module(t, map[string]string{
		"go.mod":                        goMod,
		"golyze.yaml":                   "rules:\n  local/no-println: shadow\n",
		".golyze/rules/no-println.yaml": printlnRule,
		"a.go":                          code.String(),
	})
	t.Setenv("GOLYZE_STATE", t.TempDir())
}

var samplePlace = regexp.MustCompile(`(?m)^a\.go:\d+`)

// judgeSample judges the first n findings of the sample, of which wrong are not
// useful.
func judgeSample(t *testing.T, n, wrong int) {
	t.Helper()
	places := samplePlace.FindAllString(succeed(t, "rule", "sample", "local/no-println"), -1)
	for i, place := range places[:n] {
		if i < wrong {
			succeed(t, "feedback", "local/no-println", place, "--not-useful", "--reason", "meant")
		} else {
			succeed(t, "feedback", "local/no-println", place, "--useful")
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

const statsHeader = "rule              level   findings  judged  not useful  suppressed  other reports\n"

func TestRuleStatsNamesARule(t *testing.T) {
	const named = "\nlocal/no-println: 4 of 30 judged findings are not useful, above 10%. Narrow the rule or turn it off.\n"
	for wrong, want := range map[int]string{
		3: statsHeader + "local/no-println  shadow        40      30     3 (10%)           0              0\n",
		4: statsHeader + "local/no-println  shadow        40      30     4 (13%)           0              0\n" + named,
		2: statsHeader + "local/no-println  shadow        40      30      2 (7%)           0              0\n\nlocal/no-println: meets the 10% bar.\n",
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
	wantStats(t, statsHeader+"local/no-println  shadow        40      29     too few           0              0\n")

	printlns(t, 12)
	judgeSample(t, 11, 11)
	wantStats(t, statsHeader+"local/no-println  shadow        12      11     too few           0              0\n")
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
	sample := succeed(t, "rule", "sample", "local/no-println")
	var other string
	for i := range 40 {
		if place := fmt.Sprintf("a.go:%d", 4+i); !strings.Contains(sample, place+":") {
			other = place
			break
		}
	}
	succeed(t, "feedback", "local/no-println", other, "--not-useful", "--reason", "seen in review")
	got := stats(t, "local/no-println").Rules[0]
	if got.Judged != 30 || got.NotUseful != 4 || got.OtherReports != 1 || len(got.Reasons) != 5 {
		t.Errorf("with a report on its own: %+v", got)
	}
	if out := succeed(t, "rule", "stats", "local/no-println"); !strings.Contains(out, other+" (reported on its own): seen in review\n") {
		t.Errorf("the reasons:\n%s", out)
	}
	if got := stats(t).Rules[0]; got.Reasons != nil {
		t.Errorf("reasons without a rule: %+v", got.Reasons)
	}

	options := "rules:\n  local/no-println:\n    level: shadow\n    options: {x: 1}\n"
	rule := printlnRule + "options:\n  x:\n    type: int\n    default: 0\n"
	before, err := os.ReadFile(".golyze/rules/no-println.yaml")
	if err != nil {
		t.Fatal(err)
	}
	put(t, map[string]string{".golyze/rules/no-println.yaml": rule, "golyze.yaml": options})
	if got := stats(t).Rules[0]; got.Judged != 0 || got.OtherReports != 0 {
		t.Errorf("after the options changed: %+v", got)
	}
	put(t, map[string]string{".golyze/rules/no-println.yaml": string(before), "golyze.yaml": "rules:\n  local/no-println: shadow\n"})
	change(t, ".golyze/rules/no-println.yaml", "pattern: println($*_)", "pattern: println($x)")
	if got := stats(t).Rules[0]; got.Judged != 0 || got.OtherReports != 0 {
		t.Errorf("after the pattern changed: %+v", got)
	}
}

func TestRuleStatsSuppressedAndLevel(t *testing.T) {
	judgedModule(t, map[string]string{
		"golyze.yaml": "rules:\n  local/no-println: shadow\n  golyze/foreign-suppression: error\n  errcheck/unchecked-error: warning\noverrides:\n  - files: [\"c/**\"]\n    rules:\n      local/no-println: error\n",
		"c/c.go":      "package c\n\nfunc G() {\n\tprintln() //golyze:ignore local/no-println -- meant\n\t//golyze:ignore local/no-println,errcheck/unchecked-error -- nothing here\n\tprint()\n}\n",
		"a_test.go":   "package m\n\nimport (\n\t\"os\"\n\t\"testing\"\n)\n\nfunc TestF(t *testing.T) {\n\tos.Remove(\"t\") //golyze:ignore errcheck/unchecked-error -- meant\n}\n",
	})
	t.Setenv("GOLYZE_STATE", t.TempDir())
	// A rule about golyze's comments has no row, even with a suppression.
	change(t, "c/c.go", "\tprint()\n", "\tprint() //golyze:ignore golyze/foreign-suppression -- meant\n\t//nolint\n\tprint()\n")
	// The second run has the packages from the cache.
	for range 2 {
		got := stats(t)
		want := []ruleNumbers{
			{Rule: "errcheck/unchecked-error", Level: "warning", Findings: 1, Suppressed: 1, TooFew: true},
			{Rule: "local/no-println", Level: "error", Findings: 2, Suppressed: 1, TooFew: true},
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
	edit(t, "shop.go", "\tf.Close()\n", "\t_ = f.Close()\n")
	runNew(t, 1)
	out = succeed(t, "rule", "stats")
	const want = "\nOn this machine, from golyze run --new:\n" +
		"rule                      new  fixed*  line unchanged  removed  suppressed  open  runs until gone (median)\n" +
		"bodyclose/unclosed-body     1       0               0        0           0     1                         -\n" +
		"errcheck/unchecked-error    1       1               0        0           0     0                         1\n" +
		"* Its line changed, which can have another reason: in merged commits, 60 of 98 such changes were fixes.\n" +
		"  A fix on another line is under \"line unchanged\".\n"
	if !strings.HasSuffix(out, want) {
		t.Errorf("golyze rule stats:\n%s\nwant at its end:\n%s", out, want)
	}
	if got := stats(t, "errcheck/unchecked-error").Local; len(got) != 1 || got[0].Fixed != 1 || *got[0].RunsUntilGone != 1 {
		t.Errorf("golyze rule stats errcheck/unchecked-error: %+v", got)
	}
}

func TestRuleStatsCountsACommentOnce(t *testing.T) {
	printlns(t, 1)
	change(t, "a.go", "println(0)", "println(0) //golyze:ignore local/no-println,local/no-println -- meant")
	if got := stats(t).Rules; len(got) != 1 || got[0].Suppressed != 1 {
		t.Errorf("golyze rule stats: %+v", got)
	}
}

func TestRuleStatsOfARuleThatIsOff(t *testing.T) {
	printlns(t, 1)
	put(t, map[string]string{
		"golyze.yaml": "rules:\n  local/no-println: off\noverrides:\n  - files: [\"c/**\"]\n    rules:\n      local/no-println: error\n",
		"c/c.go":      "package c\n\nfunc G() {\n\tprintln()\n}\n",
	})
	succeed(t, "feedback", "local/no-println", "c/c.go:4", "--not-useful", "--reason", "meant")
	if err := os.RemoveAll("c"); err != nil {
		t.Fatal(err)
	}
	if got := stats(t, "local/no-println").Rules; len(got) != 1 || got[0].Level != "off" || got[0].Judged != 1 || len(got[0].Reasons) != 1 {
		t.Errorf("golyze rule stats local/no-println: %+v", got)
	}
}

func TestRuleStatsLevelOfTheLintedFiles(t *testing.T) {
	printlns(t, 1)
	put(t, map[string]string{
		// go.mod matches no override, and the build leaves out the other file.
		"golyze.yaml": "rules:\n  local/no-println: error\noverrides:\n  - files: [\"**/*.go\"]\n    rules:\n      local/no-println: shadow\n  - files: [\"b.go\"]\n    rules:\n      local/no-println: warning\n",
		"b.go":        "//go:build never\n\npackage m\n",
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
