package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/golyze/golyze/internal/baseline"
)

const (
	atErrorIn = "extends: [golyze:recommended]\nrules:\n  # printing\n  local/noprintln: { level: error, style: true } # everywhere\n"
	unmarked  = "extends: [golyze:recommended]\nrules:\n  local/noprintln: error\n"
)

// demotable is a repository in which local/noprintln is at error, as config says, with
// n judged findings of its sample, of which wrong are not useful. All is committed, and
// the findings are in the baseline.
func demotable(t *testing.T, config string, n, wrong int, extra map[string]string) {
	t.Helper()
	printlns(t, 40)
	put(t, map[string]string{".golyze.yaml": config})
	put(t, extra)
	judgeMore(t, n, wrong)
	ownGit(t)
	git(t, "init", "-q", "-b", "main")
	if code, stdout, stderr := update(t); code != 0 {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	commitAll(t)
}

// judgeMore writes judgments as golyze feedback does, which takes a lint for each.
func judgeMore(t *testing.T, n, wrong int) {
	t.Helper()
	places := samplePlace.FindAllString(succeed(t, "rule", "sample", "local/noprintln"), -1)
	succeed(t, "feedback", "local/noprintln", places[0], "--useful")
	first := judgments(t)[0]
	if err := os.Remove(first.Path); err != nil {
		t.Fatal(err)
	}
	for i := range n {
		g := first
		// More than the sample stand for findings that were fixed since.
		line := 100 + i
		if i < len(places) {
			if _, err := fmt.Sscanf(places[i], "a.go:%d", &line); err != nil {
				t.Fatal(err)
			}
		}
		g.At, g.Code = fmt.Sprintf("a.go:%d", line), fmt.Sprintf("println(%d)", line-4)
		if g.Useful = i >= wrong; !g.Useful {
			g.Reason = "meant"
		}
		if _, err := baseline.AddJudgment(".", g); err != nil {
			t.Fatal(err)
		}
	}
}

// demote runs the command and returns its output.
func demote(t *testing.T, args ...string) string {
	t.Helper()
	return succeed(t, append([]string{"rule", "demote"}, args...)...)
}

func status(t *testing.T) string {
	t.Helper()
	out, err := exec.Command("git", "status", "--porcelain", "-uall").Output()
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

func wantText(t *testing.T, what, got, want string) {
	t.Helper()
	if got != want {
		t.Errorf("%s:\n%s\nwant:\n%s", what, got, want)
	}
}

const nothingToLower = "nothing to lower: that takes a style rule at error with at least 30 committed judgments of its sample, more than 10% of them not useful\n"

func TestRuleDemote(t *testing.T) {
	demotable(t, atErrorIn, 31, 9, nil)
	before := succeed(t, "run")
	wantText(t, "output", demote(t), "local/noprintln: error -> warning (9 of 31 judged findings are not useful)\n  .golyze.yaml:4\n")
	wantText(t, ".golyze.yaml", read(t, ".golyze.yaml"), strings.Replace(atErrorIn, "level: error", "level: warning", 1))
	wantText(t, "status", status(t), " M .golyze.yaml\n")
	wantText(t, "golyze run", succeed(t, "run"), before)
	wantText(t, "again", demote(t), nothingToLower)
}

func TestRuleDemoteLeavesAlone(t *testing.T) {
	for name, tc := range map[string]struct {
		config   string
		n, wrong int
		want     string
	}{
		"unmarked": {unmarked, 31, 9, "local/noprintln: stays at error, although 9 of 31 judged findings are not useful: it is not marked as a style rule\nnothing to lower\n"},
		"too few":  {atErrorIn, 29, 29, nothingToLower},
		"at 10%":   {atErrorIn, 30, 3, nothingToLower},
		"warning":  {"rules:\n  local/noprintln: { level: warning, style: true }\n", 31, 9, nothingToLower},
	} {
		t.Run(name, func(t *testing.T) {
			demotable(t, tc.config, tc.n, tc.wrong, nil)
			wantText(t, "output", demote(t), tc.want)
			wantText(t, "status", status(t), "")
		})
	}
}

// Only what is committed counts, whatever the working tree has.
func TestRuleDemoteCountsCommittedJudgments(t *testing.T) {
	demotable(t, atErrorIn, 29, 9, nil)
	run1 := succeed(t, "run")
	judgeMore(t, 31, 9)
	wantText(t, "golyze run with more judgments", succeed(t, "run"), run1)
	wantText(t, "not committed", demote(t), nothingToLower)
	commitAll(t)
	if err := os.RemoveAll(".golyze/feedback"); err != nil {
		t.Fatal(err)
	}
	if got := demote(t); !strings.HasPrefix(got, "local/noprintln: error -> warning (") {
		t.Errorf("deleted in the working tree only: %s", got)
	}

	printlns(t, 1)
	if code, _, stderr := run("rule", "demote"); code != 2 || !strings.Contains(stderr, "git finds no working tree here") {
		t.Errorf("outside git: exit %d, %s", code, stderr)
	}
	git(t, "init", "-q")
	wantText(t, "before the first commit", demote(t), nothingToLower)
}

func TestRuleDemoteWhereItIsSet(t *testing.T) {
	const base = "rules:\n  local/noprintln: { level: 'error', style: true }\n"
	config := "extends: [golyze:recommended, ./lint/base.yaml]\noverrides:\n  - files: [\"b/**\"]\n    rules:\n      local/noprintln:\n        level: error\n  - files: [\"c/**\"]\n    rules:\n      local/noprintln: off\n"
	demotable(t, config, 31, 9, map[string]string{"lint/base.yaml": base})
	wantText(t, "output", demote(t), "local/noprintln: error -> warning (9 of 31 judged findings are not useful)\n  .golyze.yaml:5\n  lint/base.yaml:2\n")
	wantText(t, "base.yaml", read(t, "lint/base.yaml"), strings.Replace(base, "error", "warning", 1))
	wantText(t, ".golyze.yaml", read(t, ".golyze.yaml"), strings.Replace(config, "level: error", "level: warning", 1))
	succeed(t, "run", "--deny-warnings")
}

// A file that is lowered is also read through a link to it.
func TestRuleDemoteThroughALink(t *testing.T) {
	demotable(t, atErrorIn, 31, 9, map[string]string{"sub/.golyze.yaml": "extends: [../.golyze.yaml, ./base.yaml]\n", "sub/base.yaml": atErrorIn, "sub/a.go": "package sub\n"})
	removed(t, "sub/base.yaml")
	if err := os.Symlink("../.golyze.yaml", "sub/base.yaml"); err != nil {
		t.Fatal(err)
	}
	commitAll(t)
	if got := demote(t); !strings.HasPrefix(got, "local/noprintln: error -> warning (9 of 31 judged findings are not useful)\n  .golyze.yaml:4\n") {
		t.Errorf("output:\n%s", got)
	}
}

func TestRuleDemoteCannot(t *testing.T) {
	const why = "local/noprintln: stays at error, although 9 of 31 judged findings are not useful: "
	t.Run("alias", func(t *testing.T) {
		config := "rules:\n  local/noprintln: { level: &l error, style: true }\n  govet/unusedresult: *l\n"
		demotable(t, config, 31, 9, nil)
		wantText(t, "output", demote(t), why+".golyze.yaml:2 sets it: the level is written in a way that golyze cannot edit: write it plainly\nnothing to lower\n")
		wantText(t, "status", status(t), "")
	})
	t.Run("alias in a mapping", func(t *testing.T) {
		config := "rules:\n  govet/unusedresult: &l error\n  local/noprintln: { level: *l, style: true }\n"
		demotable(t, config, 31, 9, nil)
		wantText(t, "output", demote(t), why+".golyze.yaml:3 sets it: the level is written in a way that golyze cannot edit: write it plainly\nnothing to lower\n")
		wantText(t, "status", status(t), "")
	})
	t.Run("a symbolic link", func(t *testing.T) {
		const base = "rules:\n  local/noprintln: { level: error, style: true }\n"
		demotable(t, "extends: [./lint/base.yaml]\n", 31, 9, map[string]string{"lint/base.yaml": base, "lint/real.yaml": base})
		removed(t, "lint/base.yaml")
		if err := os.Symlink("real.yaml", "lint/base.yaml"); err != nil {
			t.Fatal(err)
		}
		commitAll(t)
		wantText(t, "output", demote(t), why+"lint/base.yaml:2 sets it, and golyze writes no file through a symbolic link\nnothing to lower\n")
		wantText(t, "status", status(t), "")
	})
	t.Run("another module", func(t *testing.T) {
		demotable(t, "extends: [./sub/base.yaml]\noverrides:\n  - files: [\"b/**\"]\n    rules:\n      local/noprintln: error\n", 31, 9, map[string]string{
			"sub/go.mod": "module example.com/m/sub\n\ngo 1.25\n", "sub/base.yaml": "rules:\n  local/noprintln: { level: error, style: true }\n",
		})
		wantText(t, "output", demote(t), why+"sub/base.yaml:2 sets it, which is outside this module\nnothing to lower\n")
		wantText(t, "status", status(t), "")
	})
}

// golyze:recommended leaves ST1008 out of test files, and an entry would end that.
func TestRuleDemoteKeepsTestFilesOut(t *testing.T) {
	const config = "extends: [golyze:recommended]\n"
	var code strings.Builder
	code.WriteString("package m\n")
	for i := range 40 {
		fmt.Fprintf(&code, "\nfunc F%d() (error, int) { return nil, 0 }\n", i)
	}
	demotableBuiltIn(t, config, code.String(), "staticcheck/ST1008")
	const numbers = "31 of 31 judged findings are not useful"
	wantText(t, "output", demote(t), "staticcheck/ST1008: stays at error, although "+numbers+": golyze:recommended sets it for all files but tests, which one entry in .golyze.yaml cannot say: write the level and an override there\nnothing to lower\n")
	wantText(t, "status", status(t), "")
	put(t, map[string]string{".golyze.yaml": config + "rules:\n  staticcheck/ST1008: error\n"})
	wantText(t, "with an entry", demote(t), "staticcheck/ST1008: error -> warning ("+numbers+")\n  .golyze.yaml:3\n")
}

// The lines of a refusal are those of the files as they are, whatever was lowered in
// memory before.
func TestRuleDemoteNamesTheLineOnDisk(t *testing.T) {
	var code strings.Builder
	code.WriteString("package m\n\nimport \"fmt\"\n")
	for i := range 40 {
		fmt.Fprintf(&code, "\nvar V_%d =\n\tfmt.Sprintf(\"x\")\n", i)
	}
	const why = ": stays at error, although 31 of 31 judged findings are not useful: .golyze.yaml:%d sets it: the level is written in a way that golyze cannot edit: write it plainly\n"
	const shared = "      govet/unusedresult: &l error\n"
	t.Run("the same rule", func(t *testing.T) {
		demotableBuiltIn(t, "extends: [golyze:recommended]\nrules:\n  govet/printf: error\noverrides:\n  - files: [\"b/**\"]\n    rules:\n"+shared+"      staticcheck/S1039: *l\n", code.String(), "staticcheck/S1039")
		wantText(t, "output", demote(t), "staticcheck/S1039"+fmt.Sprintf(why, 8)+"nothing to lower\n")
	})
	t.Run("another rule", func(t *testing.T) {
		demotableBuiltIn(t, "extends: [golyze:recommended]\nrules:\n  govet/printf: &l error\n  staticcheck/ST1003: *l\n", code.String(), "staticcheck/S1039", "staticcheck/ST1003")
		wantText(t, "output", demote(t), "staticcheck/ST1003"+fmt.Sprintf(why, 4)+"staticcheck/S1039: error -> warning (31 of 31 judged findings are not useful)\n  .golyze.yaml:3\n")
	})
}

// demotableBuiltIn is a repository with code that built-in rules report, each judged as
// demotable does, and committed.
func demotableBuiltIn(t *testing.T, config, code string, rules ...string) {
	t.Helper()
	module(t, map[string]string{"go.mod": goMod, ".golyze.yaml": config, "a.go": code})
	t.Setenv("GOLYZE_STATE", t.TempDir())
	for _, rule := range rules {
		places := samplePlace.FindAllString(succeed(t, "rule", "sample", rule), -1)
		succeed(t, "feedback", rule, places[0], "--not-useful", "--reason", "meant")
		all := judgments(t)
		first := all[slices.IndexFunc(all, func(j baseline.Judgment) bool { return j.Rule == rule })]
		for i := range 30 {
			first.Code, first.At, first.Entry = fmt.Sprintf("fixed %d", i), "a.go:1", fmt.Sprintf(".:W%d:%s", i, rule)
			if _, err := baseline.AddJudgment(".", first); err != nil {
				t.Fatal(err)
			}
		}
	}
	ownGit(t)
	git(t, "init", "-q", "-b", "main")
	if code, stdout, stderr := update(t); code != 0 {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	commitAll(t)
}

func TestRuleDemoteFromAPreset(t *testing.T) {
	const config = "extends: [golyze:recommended]\n"
	var code strings.Builder
	code.WriteString("package m\n\nimport \"fmt\"\n")
	for i := range 40 {
		fmt.Fprintf(&code, "\nvar V%d = fmt.Sprintf(\"x\")\n", i)
	}
	demotableBuiltIn(t, config, code.String(), "staticcheck/S1039")
	wantText(t, "output", demote(t), "staticcheck/S1039: error -> warning (31 of 31 judged findings are not useful)\n  .golyze.yaml:3\n")
	wantText(t, ".golyze.yaml", read(t, ".golyze.yaml"), config+"rules:\n  staticcheck/S1039: warning\n")
	succeed(t, "run")
}

// A Go rule has its mark in .golyze.yaml, and every configuration that has it at error
// has to have it.
func TestRuleDemoteAGoRule(t *testing.T) {
	bin := goRuleModule(t, callRule("panic", "no panic"))
	t.Setenv("GOLYZE_STATE", t.TempDir())
	config := "rules:\n  local/call: { level: error, style: true }\n"
	put(t, map[string]string{".golyze.yaml": config, "main.go": "package main\n\nfunc main() { panic(1) }\n"})
	golyze := func(args ...string) string {
		out, err := exec.Command(bin, args...).CombinedOutput()
		if err != nil {
			t.Fatalf("golyze %v: %v\n%s", args, err, out)
		}
		return string(out)
	}
	golyze("feedback", "local/call", "main.go:3", "--not-useful", "--reason", "meant")
	g := judgments(t)[0]
	for i := range 30 {
		g.Code = fmt.Sprintf("panic(%d)", i+2)
		if _, err := baseline.AddJudgment(".", g); err != nil {
			t.Fatal(err)
		}
	}
	ownGit(t)
	git(t, "init", "-q")
	commitAll(t)
	if out := golyze("explain", "local/call"); !strings.Contains(out, "\nAbout style: golyze rule demote can lower it from error to warning\n") {
		t.Errorf("golyze explain:\n%s", out)
	}
	put(t, map[string]string{"sub/.golyze.yaml": "extends: [../.golyze.yaml]\nrules:\n  local/call: error\n", "sub/a.go": "package sub\n"})
	const numbers = "31 of 31 judged findings are not useful"
	wantText(t, "unmarked below", golyze("rule", "demote"), "local/call: stays at error, although "+numbers+": sub/.golyze.yaml:3 sets it without style: true\nnothing to lower\n")
	if err := os.RemoveAll("sub"); err != nil {
		t.Fatal(err)
	}
	wantText(t, "marked", golyze("rule", "demote"), "local/call: error -> warning ("+numbers+")\n  .golyze.yaml:2\n")
	wantText(t, ".golyze.yaml", read(t, ".golyze.yaml"), strings.Replace(config, "error", "warning", 1))
}

func TestRuleDemoteNamesEntriesWithoutTheMark(t *testing.T) {
	bin := goRuleModule(t, callRule("panic", "no panic"))
	t.Setenv("GOLYZE_STATE", t.TempDir())
	const marked = "rules:\n  local/call: { level: error, style: true }\n"
	put(t, map[string]string{".golyze.yaml": marked, "main.go": "package main\n\nfunc main() { panic(1) }\n"})
	golyze := func(args ...string) string {
		out, err := exec.Command(bin, args...).CombinedOutput()
		if err != nil {
			t.Fatalf("golyze %v: %v\n%s", args, err, out)
		}
		return string(out)
	}
	golyze("feedback", "local/call", "main.go:3", "--not-useful", "--reason", "meant")
	g := judgments(t)[0]
	for i := range 30 {
		g.Code = fmt.Sprintf("panic(%d)", i+2)
		if _, err := baseline.AddJudgment(".", g); err != nil {
			t.Fatal(err)
		}
	}
	ownGit(t)
	git(t, "init", "-q")
	commitAll(t)
	const why = "local/call: stays at error, although 31 of 31 judged findings are not useful: "
	check := func(name, want string, files map[string]string) {
		t.Helper()
		put(t, files)
		wantText(t, name, golyze("rule", "demote"), why+want+"\nnothing to lower\n")
	}
	const again = "extends: [../.golyze.yaml]\nrules:\n  local/call: error\n"
	check("two entries, one of them shared", "a/.golyze.yaml:3 and base.yaml:2 set it without style: true", map[string]string{
		"a/.golyze.yaml": again, "a/a.go": "package a\n",
		"base.yaml": "rules:\n  local/call: error\n", "b/.golyze.yaml": "extends: [../base.yaml]\n", "b/a.go": "package b\n",
		"c/.golyze.yaml": "extends: [../base.yaml]\n", "c/a.go": "package c\n",
	})
	for _, dir := range []string{"a", "b", "c"} {
		if err := os.RemoveAll(dir); err != nil {
			t.Fatal(err)
		}
	}
	check("overrides alone", "d/.golyze.yaml:5 sets it in overrides, with no entry under rules that has style: true", map[string]string{
		"empty.yaml": "", "d/.golyze.yaml": "extends: [../empty.yaml]\noverrides:\n  - files: [\"**\"]\n    rules:\n      local/call: error\n", "d/a.go": "package d\n",
	})
	if err := os.RemoveAll("d"); err != nil {
		t.Fatal(err)
	}
	check("a mark that the same file chain replaces", ".golyze.yaml:3 sets it without style: true", map[string]string{
		"base.yaml": marked, ".golyze.yaml": "extends: [./base.yaml]\nrules:\n  local/call: error\n",
	})
}

func TestExplainStyle(t *testing.T) {
	demotable(t, atErrorIn, 1, 0, nil)
	const mark = "\nAbout style: golyze rule demote can lower it"
	for rule, want := range map[string]bool{"local/noprintln": true, "staticcheck/S1039": true, "staticcheck/ST1003": true, "govet/unusedresult": false} {
		if out := succeed(t, "explain", rule); strings.Contains(out, mark) != want {
			t.Errorf("golyze explain %s:\n%s", rule, out)
		}
	}
}

// Two directories of rules that do not see each other can each have a rule with
// one ID. Each rule has its own sample and numbers, and is lowered on its own.
func TestRuleDemoteOfTwoRulesWithOneID(t *testing.T) {
	const config = "rules:\n  local/noprintln: { level: error, style: true }\n"
	const printing = "rules:\n  local/noprintln: { level: error, style: true } # shared\n"
	for name, tc := range map[string]struct {
		files map[string]string
		want  string
	}{
		"own entries": {
			map[string]string{".golyze.yaml": config, "sub/.golyze.yaml": config},
			"local/noprintln: error -> warning (30 of 30 judged findings are not useful)\n  sub/.golyze.yaml:2\n",
		},
		"an entry for both": {
			map[string]string{"base/levels.yaml": printing, ".golyze.yaml": "extends: [./base/levels.yaml]\n", "sub/.golyze.yaml": "extends: [../base/levels.yaml]\n"},
			"local/noprintln: stays at error, although 30 of 30 judged findings are not useful: base/levels.yaml:2 sets it for another rule with this ID too\nnothing to lower\n",
		},
	} {
		t.Run(name, func(t *testing.T) {
			printlns(t, 40)
			put(t, tc.files)
			put(t, map[string]string{
				"sub/.golyze/rules/go.mod": "module example.com/sub\n\ngo 1.27\n",
				"sub/" + rulesFile:         noCalls("noprintln", "println"),
				"sub/a.go":                 strings.Replace(read(t, "a.go"), "package m", "package sub", 1),
			})
			sample := succeed(t, "rule", "sample", "local/noprintln")
			if want := "60 of 80 findings, 0 judged\n"; !strings.Contains(sample, want) {
				t.Errorf("no %q in:\n%s", want, sample)
			}
			// Both have one level, findings and no judgment yet, the one in the root
			// first, as the directories of the rules sort.
			stats := succeed(t, "rule", "stats")
			if rows := regexp.MustCompile(`(?m)^local/noprintln \([^)]+\) +error +(\d+) `).FindAllStringSubmatch(stats, -1); len(rows) != 2 || rows[0][1] != "40" || rows[1][1] != "40" {
				t.Errorf("stats:\n%s", stats)
			}
			for _, place := range regexp.MustCompile(`(?m)^sub/a\.go:\d+`).FindAllString(sample, -1) {
				succeed(t, "feedback", "local/noprintln", place, "--not-useful", "--reason", "meant")
			}
			ownGit(t)
			git(t, "init", "-q", "-b", "main")
			commitAll(t)
			sample = succeed(t, "rule", "sample", "local/noprintln")
			if want := "60 of 80 findings, 30 judged\n"; !strings.Contains(sample, want) {
				t.Errorf("no %q in:\n%s", want, sample)
			}
			for range 3 {
				wantText(t, "stats", succeed(t, "rule", "stats"), "rule                                 level  findings  judged  not useful  suppressed  other reports\n"+
					"local/noprintln (.golyze/rules)      error        40       0     too few           0              0\n"+
					"local/noprintln (sub/.golyze/rules)  error        40      30   30 (100%)           0              0\n"+
					"\nlocal/noprintln (sub/.golyze/rules): 30 of 30 judged findings are not useful, above 10%. Narrow the rule or turn it off.\n")
				var got ruleStats
				if err := json.Unmarshal([]byte(succeed(t, "rule", "stats", "--format", "json")), &got); err != nil {
					t.Fatal(err)
				}
				if len(got.Rules) != 2 || got.Rules[0].Rule != "local/noprintln" || got.Rules[1].Rule != "local/noprintln" || got.Rules[0].Judged != 0 || got.Rules[1].Judged != 30 ||
					got.Rules[0].Dir != filepath.FromSlash(".golyze/rules") || got.Rules[1].Dir != filepath.FromSlash("sub/.golyze/rules") {
					t.Errorf("json: %+v", got.Rules)
				}
			}
			// The directories are named from the module root, wherever the run is.
			text, inJSON := succeed(t, "rule", "stats"), succeed(t, "rule", "stats", "--format", "json")
			top, err := os.Getwd()
			if err != nil {
				t.Fatal(err)
			}
			t.Chdir("sub")
			wantText(t, "stats from sub", succeed(t, "rule", "stats"), text)
			wantText(t, "json from sub", succeed(t, "rule", "stats", "--format", "json"), inJSON)
			t.Chdir(top)
			wantText(t, "output", demote(t), tc.want)
		})
	}
}
