package cli

import (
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
	styleRule = printlnRule + "style: true\n"
	atErrorIn = "extends: [golyze:recommended]\nrules:\n  # printing\n  local/no-println: error # everywhere\n"
)

// demotable is a repository in which local/no-println is at error, as config says, with
// n judged findings of its sample, of which wrong are not useful. All is committed, and
// the findings are in the baseline.
func demotable(t *testing.T, rule, config string, n, wrong int, extra map[string]string) {
	t.Helper()
	printlns(t, 40)
	put(t, map[string]string{".golyze/rules/no-println.yaml": rule, "golyze.yaml": config})
	put(t, extra)
	judgeMore(t, n, wrong)
	ownGit(t)
	git(t, "init", "-q", "-b", "main")
	succeed(t, "baseline", "record")
	succeed(t, "baseline", "record", "--rules", "golyze/new-suppression,golyze/weakened-config")
	commitAll(t)
}

// judgeMore writes judgments as golyze feedback does, which takes a lint for each.
func judgeMore(t *testing.T, n, wrong int) {
	t.Helper()
	places := samplePlace.FindAllString(succeed(t, "rule", "sample", "local/no-println"), -1)
	succeed(t, "feedback", "local/no-println", places[0], "--useful")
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

var approvalPath = regexp.MustCompile(`\.golyze/approvals/[0-9a-f]{12}\.yaml`)

// demote runs the command and returns its output, with the names of approvals as X.
func demote(t *testing.T, args ...string) string {
	t.Helper()
	return approvalPath.ReplaceAllString(succeed(t, append([]string{"rule", "demote"}, args...)...), "X")
}

func status(t *testing.T) string {
	t.Helper()
	out, err := exec.Command("git", "status", "--porcelain", "-uall").Output()
	if err != nil {
		t.Fatal(err)
	}
	return approvalPath.ReplaceAllString(string(out), "X")
}

func wantText(t *testing.T, what, got, want string) {
	t.Helper()
	if got != want {
		t.Errorf("%s:\n%s\nwant:\n%s", what, got, want)
	}
}

const nothingToLower = "nothing to lower: that takes a style rule at error with at least 30 committed judgments of its sample, more than 10% of them not useful\n"

func TestRuleDemote(t *testing.T) {
	demotable(t, styleRule, atErrorIn, 31, 9, nil)
	before := succeed(t, "run")
	wantText(t, "output", demote(t), "local/no-println: error -> warning (9 of 31 judged findings are not useful)\n  golyze.yaml:4\n  X\n")
	wantText(t, "golyze.yaml", read(t, "golyze.yaml"), strings.Replace(atErrorIn, "println: error", "println: warning", 1))
	wantText(t, "status", status(t), " M golyze.yaml\n?? X\n")
	files, _ := filepath.Glob(".golyze/approvals/*.yaml")
	var text string
	for _, f := range files {
		if data := read(t, f); strings.Contains(data, "demote") {
			text = data
		}
	}
	wantText(t, "approval", text, "# A lower level that `golyze rule demote` wrote. Who merges it approves it.\nconfig:\n  \"golyze.yaml:local/no-println\": \"warning\"\nat: \"golyze.yaml:4\"\nreason: \"9 of 31 judged findings are not useful\"\n")
	wantText(t, "golyze run", succeed(t, "run"), before)
	wantText(t, "again", demote(t), nothingToLower)
}

func TestRuleDemoteLeavesAlone(t *testing.T) {
	for name, tc := range map[string]struct {
		rule, config string
		n, wrong     int
		want         string
	}{
		"unmarked": {printlnRule, atErrorIn, 31, 9, "local/no-println: stays at error, although 9 of 31 judged findings are not useful: it is not marked as a style rule\nnothing to lower\n"},
		"too few":  {styleRule, atErrorIn, 29, 29, nothingToLower},
		"at 10%":   {styleRule, atErrorIn, 30, 3, nothingToLower},
		"warning":  {styleRule, "rules:\n  local/no-println: warning\n", 31, 9, nothingToLower},
	} {
		t.Run(name, func(t *testing.T) {
			demotable(t, tc.rule, tc.config, tc.n, tc.wrong, nil)
			wantText(t, "output", demote(t), tc.want)
			wantText(t, "status", status(t), "")
		})
	}
}

// Only what is committed counts, whatever the working tree has.
func TestRuleDemoteCountsCommittedJudgments(t *testing.T) {
	demotable(t, styleRule, atErrorIn, 29, 9, nil)
	run1 := succeed(t, "run")
	judgeMore(t, 31, 9)
	wantText(t, "golyze run with more judgments", succeed(t, "run"), run1)
	wantText(t, "not committed", demote(t), nothingToLower)
	commitAll(t)
	if err := os.RemoveAll(".golyze/feedback"); err != nil {
		t.Fatal(err)
	}
	if got := demote(t); !strings.HasPrefix(got, "local/no-println: error -> warning (") {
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
	const base = "rules:\n  local/no-println: { level: 'error' }\n"
	config := "extends: [golyze:recommended, ./lint/base.yaml]\noverrides:\n  - files: [\"b/**\"]\n    rules:\n      local/no-println:\n        level: error\n  - files: [\"c/**\"]\n    rules:\n      local/no-println: off\n"
	demotable(t, styleRule, config, 31, 9, map[string]string{"lint/base.yaml": base})
	wantText(t, "output", demote(t), "local/no-println: error -> warning (9 of 31 judged findings are not useful)\n  golyze.yaml:5\n  lint/base.yaml:2\n  X\n")
	wantText(t, "base.yaml", read(t, "lint/base.yaml"), strings.Replace(base, "error", "warning", 1))
	wantText(t, "golyze.yaml", read(t, "golyze.yaml"), strings.Replace(config, "level: error", "level: warning", 1))
	succeed(t, "run", "--deny-warnings")
}

// A file that is lowered is also read through a link to it.
func TestRuleDemoteThroughALink(t *testing.T) {
	demotable(t, styleRule, atErrorIn, 31, 9, map[string]string{"sub/golyze.yaml": "extends: [../golyze.yaml, ./base.yaml]\n", "sub/base.yaml": atErrorIn, "sub/a.go": "package sub\n"})
	removed(t, "sub/base.yaml")
	if err := os.Symlink("../golyze.yaml", "sub/base.yaml"); err != nil {
		t.Fatal(err)
	}
	commitAll(t)
	if got := demote(t); !strings.HasPrefix(got, "local/no-println: error -> warning (9 of 31 judged findings are not useful)\n  golyze.yaml:4\n") {
		t.Errorf("output:\n%s", got)
	}
}

func TestRuleDemoteCannot(t *testing.T) {
	const why = "local/no-println: stays at error, although 9 of 31 judged findings are not useful: "
	t.Run("alias", func(t *testing.T) {
		config := "rules:\n  local/no-println: &l error\n  errcheck/unchecked-error: *l\n"
		demotable(t, styleRule, config, 31, 9, nil)
		wantText(t, "output", demote(t), why+"golyze.yaml:2 sets it: the level is written in a way that golyze cannot edit: write it plainly\nnothing to lower\n")
		wantText(t, "status", status(t), "")
	})
	t.Run("alias in a mapping", func(t *testing.T) {
		config := "rules:\n  errcheck/unchecked-error: &l error\n  local/no-println: { level: *l }\n"
		demotable(t, styleRule, config, 31, 9, nil)
		wantText(t, "output", demote(t), why+"golyze.yaml:3 sets it: the level is written in a way that golyze cannot edit: write it plainly\nnothing to lower\n")
		wantText(t, "status", status(t), "")
	})
	t.Run("a symbolic link", func(t *testing.T) {
		const base = "rules:\n  local/no-println: error\n"
		demotable(t, styleRule, "extends: [./lint/base.yaml]\n", 31, 9, map[string]string{"lint/base.yaml": base, "lint/real.yaml": base})
		removed(t, "lint/base.yaml")
		if err := os.Symlink("real.yaml", "lint/base.yaml"); err != nil {
			t.Fatal(err)
		}
		commitAll(t)
		wantText(t, "output", demote(t), why+"lint/base.yaml:2 sets it, and golyze writes no file through a symbolic link\nnothing to lower\n")
		wantText(t, "status", status(t), "")
	})
	t.Run("another module", func(t *testing.T) {
		demotable(t, styleRule, "extends: [./sub/base.yaml]\noverrides:\n  - files: [\"b/**\"]\n    rules:\n      local/no-println: error\n", 31, 9, map[string]string{
			"sub/go.mod": "module example.com/m/sub\n\ngo 1.25\n", "sub/base.yaml": "rules:\n  local/no-println: error\n",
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
	wantText(t, "output", demote(t), "staticcheck/ST1008: stays at error, although "+numbers+": golyze:recommended sets it for all files but tests, which one entry in golyze.yaml cannot say: write the level and an override there\nnothing to lower\n")
	wantText(t, "status", status(t), "")
	put(t, map[string]string{"golyze.yaml": config + "rules:\n  staticcheck/ST1008: error\n"})
	wantText(t, "with an entry", demote(t), "staticcheck/ST1008: error -> warning ("+numbers+")\n  golyze.yaml:3\n  X\n")
}

// The lines of a refusal are those of the files as they are, whatever was lowered in
// memory before.
func TestRuleDemoteNamesTheLineOnDisk(t *testing.T) {
	var code strings.Builder
	code.WriteString("package m\n")
	for i := range 40 {
		fmt.Fprintf(&code, "\n// V%d is reciev%s\nvar V%d int\n", i, "ed", i)
	}
	const why = ": stays at error, although 31 of 31 judged findings are not useful: golyze.yaml:%d sets it: the level is written in a way that golyze cannot edit: write it plainly\n"
	const shared = "      errcheck/unchecked-error: &l error\n"
	t.Run("the same rule", func(t *testing.T) {
		demotableBuiltIn(t, "extends: [golyze:recommended, golyze:godot]\nrules:\n  govet/printf: error\noverrides:\n  - files: [\"b/**\"]\n    rules:\n"+shared+"      godot/comment-period: *l\n", code.String(), "godot/comment-period")
		wantText(t, "output", demote(t), "godot/comment-period"+fmt.Sprintf(why, 8)+"nothing to lower\n")
	})
	t.Run("another rule", func(t *testing.T) {
		demotableBuiltIn(t, "extends: [golyze:recommended, golyze:godot]\nrules:\n  govet/printf: &l error\n  misspell/misspelling: *l\n", code.String(), "godot/comment-period", "misspell/misspelling")
		wantText(t, "output", demote(t), "misspell/misspelling"+fmt.Sprintf(why, 4)+"godot/comment-period: error -> warning (31 of 31 judged findings are not useful)\n  golyze.yaml:3\n  X\n")
	})
}

// The change that somebody else made is for a person to approve.
func TestRuleDemoteApprovesOnlyItsOwnChange(t *testing.T) {
	config := "extends: [golyze:recommended]\nrules:\n  local/no-println: error\noverrides:\n  - files: [\"b/**\"]\n    rules:\n      local/no-println: error\n"
	demotable(t, styleRule, config, 31, 9, nil)
	change(t, "golyze.yaml", "    rules:\n      local/no-println: error", "    rules:\n      local/no-println: warning")
	if got := demote(t); !strings.Contains(got, "  golyze.yaml:3\n  X\n") {
		t.Errorf("output:\n%s", got)
	}
	code, stdout, _ := run("run")
	if code != 1 || !strings.Contains(stdout, "local/no-println went from error to warning in b/**, which is not approved") || strings.Count(stdout, "golyze/weakened-config") != 1 {
		t.Errorf("exit %d:\n%s", code, stdout)
	}
}

// demotableBuiltIn is a repository with code that built-in rules report, each judged as
// demotable does, and committed.
func demotableBuiltIn(t *testing.T, config, code string, rules ...string) {
	t.Helper()
	module(t, map[string]string{"go.mod": goMod, "golyze.yaml": config, "a.go": code})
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
	succeed(t, "baseline", "record")
	succeed(t, "baseline", "record", "--rules", "golyze/new-suppression,golyze/weakened-config")
	commitAll(t)
}

func TestRuleDemoteFromAPreset(t *testing.T) {
	const config = "extends: [golyze:recommended, golyze:godot]\n"
	var code strings.Builder
	code.WriteString("package m\n")
	for i := range 40 {
		fmt.Fprintf(&code, "\n// V%d is one\nvar V%d int\n", i, i)
	}
	demotableBuiltIn(t, config, code.String(), "godot/comment-period")
	wantText(t, "output", demote(t), "godot/comment-period: error -> warning (31 of 31 judged findings are not useful)\n  golyze.yaml:3\n  X\n")
	wantText(t, "golyze.yaml", read(t, "golyze.yaml"), config+"rules:\n  godot/comment-period: warning\n")
	succeed(t, "run")
}

// A Go rule has its mark in golyze.yaml, and every configuration that has it at error
// has to have it.
func TestRuleDemoteAGoRule(t *testing.T) {
	bin := goRuleModule(t, callRule("panic", "no panic"))
	t.Setenv("GOLYZE_STATE", t.TempDir())
	config := "rules:\n  local/call: { level: error, style: true }\n"
	put(t, map[string]string{"golyze.yaml": config, "main.go": "package main\n\nfunc main() { panic(1) }\n"})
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
	put(t, map[string]string{"sub/golyze.yaml": "extends: [../golyze.yaml]\nrules:\n  local/call: error\n", "sub/a.go": "package sub\n"})
	const numbers = "31 of 31 judged findings are not useful"
	wantText(t, "unmarked below", golyze("rule", "demote"), "local/call: stays at error, although "+numbers+": it is not marked as a style rule\nnothing to lower\n")
	if err := os.RemoveAll("sub"); err != nil {
		t.Fatal(err)
	}
	wantText(t, "marked", golyze("rule", "demote"), "local/call: error -> warning ("+numbers+")\n  golyze.yaml:2\n")
	wantText(t, "golyze.yaml", read(t, "golyze.yaml"), strings.Replace(config, "error", "warning", 1))
}

// Otherwise the approval would stay after the mark is taken away again.
func TestRuleDemoteNeedsAnApprovedMark(t *testing.T) {
	demotable(t, printlnRule, atErrorIn, 31, 9, nil)
	put(t, map[string]string{".golyze/rules/no-println.yaml": styleRule})
	wantText(t, "output", demote(t), "local/no-println: stays at error, although 9 of 31 judged findings are not useful: its mark as a style rule is not approved, which golyze run reports\nnothing to lower\n")
	wantText(t, "status", status(t), " M .golyze/rules/no-println.yaml\n")
	succeed(t, "approve", "local/no-println style", "--reason", "x")
	if got := demote(t); !strings.HasPrefix(got, "local/no-println: error -> warning (") {
		t.Errorf("approved: %s", got)
	}
}

func TestExplainStyle(t *testing.T) {
	demotable(t, styleRule, atErrorIn, 1, 0, nil)
	const mark = "\nAbout style: golyze rule demote can lower it"
	for rule, want := range map[string]bool{"local/no-println": true, "godot/comment-period": true, "funlen/long-function": true, "errcheck/unchecked-error": false} {
		if out := succeed(t, "explain", rule); strings.Contains(out, mark) != want {
			t.Errorf("golyze explain %s:\n%s", rule, out)
		}
	}
}
