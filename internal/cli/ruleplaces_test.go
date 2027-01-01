package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/golyze/golyze/internal/cachetest"
)

// golyze rule held says where its list says nothing, since no run runs the rule.
func TestRuleHeldNamesWhereTheRuleDoesNotRun(t *testing.T) {
	const call = "\n\nfunc F() {\n\tprint(1)\n}\n"
	module(t, map[string]string{
		"go.mod":           goMod,
		rulesFile:          noCalls("call", "print"),
		".golyze.yaml":     "rules:\n  local/call: error\nignores: [\"ignored/**\"]\n",
		"main.go":          "package main\n\nfunc main() {}\n",
		"sub/.golyze.yaml": "extends: [golyze:recommended]\n",
		"sub/a.go":         "package sub" + call,
		"tagged.go":        "//go:build integration\n\npackage main" + call,
		"tagged_test.go":   "package main\n",
		"alone/a.go":       "//go:build integration\n\npackage alone" + call,
		"ignored/a.go":     "package ignored\n",
		"ignored/tag.go":   "//go:build integration\n\npackage ignored\n",
	})
	held := func(want string) {
		t.Helper()
		code, stdout, stderr := printed("rule", "held", "local/call")
		if want = "golyze holds back no finding of local/call\n" + want; code != 0 || stdout+cachetest.Untimed(stderr) != want {
			t.Errorf("exit %d:\n%s%s\nwant:\n%s", code, stdout, stderr, want)
		}
	}
	held("not run in sub: sub/.golyze.yaml does not have it\nnot run in alone/a.go, tagged.go: the build leaves it out; set GOFLAGS=-tags=... or GOOS=... to look there\n")
	put(t, map[string]string{".golyze.yaml": "rules:\n  local/call: {level: error, premise: {go: \"<1.20\"}}\n"})
	code, stdout, stderr := printed("rule", "held", "local/call")
	if want := "not run in this module: it applies to go <1.20, and go.mod has 1."; code != 0 || !strings.Contains(stdout+stderr, want) || strings.Contains(stdout+stderr, "not run in sub") {
		t.Errorf("exit %d:\n%s%s\nwant %q", code, stdout, stderr, want)
	}
}

func TestRuleNewSaysWhichJudgmentsItEnds(t *testing.T) {
	judgedModule(t, nil)
	ownGit(t)
	git(t, "init", "-q")
	succeed(t, "feedback", "local/noprintln", "a.go:6", "--useful")
	succeed(t, "feedback", "govet/unusedresult", "a.go:7", "--useful")
	code, _, stderr := run("rule", "new", "other")
	if want := "all rules in .golyze/rules stays as it is: local/noprintln (1)\n"; code != 0 || !strings.HasSuffix(stderr, want) {
		t.Errorf("exit %d, stderr %q, want %q", code, stderr, want)
	}
	// They have ended already.
	if code, _, stderr := run("rule", "new", "third"); code != 0 || strings.Contains(stderr, "judgments") {
		t.Errorf("exit %d, stderr %q", code, stderr)
	}
}

func TestRuleRenameKeepsOpenFindings(t *testing.T) {
	state := shopRepo(t, map[string]string{
		rulesFile:      rulesOf(callsRule{Name: "noprintln", Func: "println", Message: "no println"}, callsRule{Name: "noprint", Func: "print", Message: "no print"}),
		".golyze.yaml": "rules:\n  local/noprintln: error\n  local/noprint: error\n",
		"shop.go":      "package shop\n\nfunc F() {\n\tprintln(1)\n\tprintln(2)\n\tprint(3)\n}\n",
	})
	totals := func() map[string]map[string]any {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(state, "example.com/shop/outcomes.json"))
		var out map[string]map[string]any
		if err == nil {
			err = json.Unmarshal(data, &out)
		}
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	want := func(rule, outcome string, n float64) {
		t.Helper()
		got, _ := totals()[rule][outcome].(float64)
		if got != n {
			t.Errorf("%s: %s is %v, want %v: %v", rule, outcome, got, n, totals())
		}
	}
	if code, _, stderr := run("run", "--new=main"); code != 1 {
		t.Fatalf("exit %d, %s", code, stderr)
	}
	edit(t, rulesFile, `"noprintln"`, `"quiet"`)
	succeed(t, "rule", "rename", "local/noprintln", "local/quiet")
	// Fixed before any run that knows the new ID, of the renamed rule and another.
	edit(t, "shop.go", "println(1)", "F()")
	edit(t, "shop.go", "print(3)", "F()")
	run("run", "--new=main")
	want("local/noprintln", "new", 2)
	want("local/noprintln", "rule-changed", 0)
	want("local/quiet", "new", 0)
	want("local/quiet", "fixed", 1)
	want("local/noprint", "fixed", 1)
	want("local/noprint", "rule-changed", 0)
}
