package cli

import (
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const (
	noExit = "message: no exit\nhint: return an error\npattern: os.Exit($code)\n"
	// weakerExit is what an agent makes of it that wants to pass.
	weakerExit = noExit + "not-inside: [\"func main() { $*_ }\"]\n"
	ownRule    = guarded + "rules:\n  local/no-exit: error\n"
	ruleFile   = ".golyze/rules/no-exit.yaml"
	quietFile  = ".golyze/rules/quiet.yaml"
)

// While a rule is at warning or error, each part of what it detects is one that the
// record beside it accepts, or new with the rule.
func TestChangedRules(t *testing.T) {
	textFormat(t)
	const quiet = "message: x\nhint: x\npattern: println($x)\n"
	const withPremise = guarded + "rules:\n  local/no-exit:\n    level: error\n    premise: {go: \"<1.99\"}\n"
	for _, tc := range []struct {
		name string
		was  map[string]string
		now  map[string]string
		// want has the file and line of each finding, with what to approve.
		want []string
	}{
		{"the pattern", nil, map[string]string{ruleFile: strings.Replace(noExit, "$code", "1", 1)}, []string{ruleFile + ":1 local/no-exit"}},
		{"an exclusion", nil, map[string]string{ruleFile: noExit + "not-has: [$x]\n"}, []string{ruleFile + ":1 local/no-exit"}},
		{"a condition", nil, map[string]string{ruleFile: noExit + "where:\n  code: {type: int}\n"}, []string{ruleFile + ":1 local/no-exit"}},
		{"a premise in the rule", nil, map[string]string{ruleFile: noExit + "premise: {go: \"<1.99\"}\n"}, []string{ruleFile + ":1 local/no-exit"}},
		{"a fix", nil, map[string]string{ruleFile: noExit + "fix: panic($code)\n"}, []string{ruleFile + ":1 local/no-exit"}},
		{
			"another fix", map[string]string{ruleFile: noExit + "fix: panic($code)\n"},
			map[string]string{ruleFile: noExit + "fix: panic(1)\n"}, []string{ruleFile + ":1 local/no-exit"},
		},
		{
			"a fix that is declared safe", map[string]string{ruleFile: noExit + "fix: panic($code)\n"},
			map[string]string{ruleFile: noExit + "fix: panic($code)\nfix-safety: safe\n"}, []string{ruleFile + ":1 local/no-exit"},
		},
		{
			"a fix that is declared safe at shadow", map[string]string{"golyze.yaml": ownRule + "  local/quiet: shadow\n"},
			map[string]string{quietFile: quiet + "fix: print($x)\nfix-safety: safe\n"}, nil,
		},
		{"a new rule with a fix that is declared safe", nil, map[string]string{".golyze/rules/new.yaml": quiet + "fix: print($x)\nfix-safety: safe\n", "golyze.yaml": ownRule + "  local/new: error\n"}, nil},
		{"the mark of a style rule", nil, map[string]string{ruleFile: noExit + "style: true\n"}, []string{ruleFile + ":1 local/no-exit style"}},
		{
			"the mark of a style rule at warning", map[string]string{"golyze.yaml": ownRule + "  local/quiet: warning\n"},
			map[string]string{quietFile: quiet + "style: true\n"}, []string{quietFile + ":1 local/quiet style"},
		},
		{"no mark any more", map[string]string{ruleFile: noExit + "style: true\n"}, map[string]string{ruleFile: noExit}, nil},
		{"a mark that says no", nil, map[string]string{ruleFile: noExit + "style: false\n"}, nil},
		{"a new rule with the mark", nil, map[string]string{".golyze/rules/new.yaml": quiet + "style: true\n", "golyze.yaml": ownRule + "  local/new: error\n"}, nil},
		{
			"the mark at shadow", map[string]string{"golyze.yaml": ownRule + "  local/quiet: shadow\n"},
			map[string]string{quietFile: quiet + "style: true\n"}, nil,
		},
		{
			"a rule that is raised with the mark", map[string]string{"golyze.yaml": ownRule + "  local/quiet: shadow\n"},
			map[string]string{quietFile: quiet + "style: true\n", "golyze.yaml": ownRule + "  local/quiet: error\n"}, nil,
		},
		{"a premise in golyze.yaml", nil, map[string]string{"golyze.yaml": withPremise}, []string{"golyze.yaml:4 golyze.yaml:local/no-exit premise"}},
		{
			"another premise in golyze.yaml", map[string]string{"golyze.yaml": withPremise},
			map[string]string{"golyze.yaml": strings.Replace(withPremise, "1.99", "1.98", 1)}, []string{"golyze.yaml:4 golyze.yaml:local/no-exit premise"},
		},
		{"no premise any more", map[string]string{"golyze.yaml": withPremise}, map[string]string{"golyze.yaml": ownRule}, nil},
		{"the message, the hint and an example", nil, map[string]string{ruleFile: "# x\npattern: 'os.Exit($code)'\nhint: x\nmessage: y\n"}, nil},
		{
			"a rule at shadow", map[string]string{"golyze.yaml": ownRule + "  local/quiet: shadow\n"},
			map[string]string{quietFile: strings.Replace(quiet, "println", "print", 1)}, nil,
		},
		{"a rule that is off", nil, map[string]string{quietFile: strings.Replace(quiet, "println", "print", 1)}, nil},
		{
			"a rule at warning", map[string]string{"golyze.yaml": ownRule + "  local/quiet: warning\n"},
			map[string]string{quietFile: strings.Replace(quiet, "println", "print", 1)}, []string{quietFile + ":1 local/quiet"},
		},
		{
			"a rule at warning for some files", map[string]string{"golyze.yaml": ownRule + "overrides:\n  - files: [sub/**]\n    rules: {local/quiet: warning}\n"},
			map[string]string{quietFile: strings.Replace(quiet, "println", "print", 1)}, []string{quietFile + ":1 local/quiet"},
		},
		{
			"a rule at error in a nested configuration only", map[string]string{"sub/golyze.yaml": "extends: [../golyze.yaml]\nrules: {local/quiet: error}\n"},
			map[string]string{quietFile: strings.Replace(quiet, "println", "print", 1)}, []string{quietFile + ":1 local/quiet"},
		},
		{"a new rule", nil, map[string]string{".golyze/rules/new.yaml": quiet, "golyze.yaml": ownRule + "  local/new: error\n"}, nil},
		{"a rule that is raised", nil, map[string]string{"golyze.yaml": ownRule + "  local/quiet: error\n"}, nil},
		{
			"a rule that takes the place of one", map[string]string{"shared/golyze.yaml": "{}\n"},
			map[string]string{"golyze.yaml": "extends: [golyze:recommended, ./shared/golyze.yaml]\nrules:\n  local/no-exit: error\n", "shared/" + ruleFile: weakerExit, ruleFile: ""},
			[]string{"shared/" + ruleFile + ":1 local/no-exit"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			module(t, map[string]string{"go.mod": goMod, "golyze.yaml": ownRule, ruleFile: noExit, quietFile: quiet, "a.go": cleanA, "sub/a.go": "package sub\n"})
			put(t, tc.was)
			if code, stdout, stderr := run("baseline", "record", "--rules", recordGuard); code != 0 {
				t.Fatalf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
			}
			wantFindings(t, "recorded", 0, "")
			put(t, tc.now)
			if tc.now[ruleFile] == "" && slices.Contains(slices.Collect(maps.Keys(tc.now)), ruleFile) {
				removed(t, ruleFile)
			}
			if len(tc.want) == 0 {
				wantFindings(t, "needs no approval", 0, "")
				if code, stdout, stderr := run("baseline", "compact"); code != 0 || strings.Contains(stdout, "kept") {
					t.Errorf("compact: exit %d, stdout %q, stderr %q", code, stdout, stderr)
				}
				wantFindings(t, "compacted", 0, "")
				return
			}
			var findings, keys []string
			for _, w := range tc.want {
				at, key, _ := strings.Cut(w, " ")
				findings, keys = append(findings, at+" golyze/weakened-config\n"), append(keys, key)
			}
			wantFindings(t, "changed", 1, strings.Join(findings, ""))
			if code, stdout, stderr := run("baseline", "compact"); code != 0 || strings.Count(stdout, "kept what") != len(keys) {
				t.Errorf("compact: exit %d, stdout %q, stderr %q", code, stdout, stderr)
			}
			wantFindings(t, "changed, and compacted", 1, strings.Join(findings, ""))
			commands := approveCommands(t)
			for i, key := range keys {
				if !strings.Contains(commands[i], "golyze approve '"+key+"' --reason '...'") {
					t.Fatalf("commands %q, want one for %s", commands, key)
				}
				inShell(t, commands[i])
			}
			wantFindings(t, "approved", 0, "")
			if code, stdout, stderr := run("baseline", "compact"); code != 0 || strings.Contains(stdout, "kept") {
				t.Errorf("compact: exit %d, stdout %q, stderr %q", code, stdout, stderr)
			}
			wantFindings(t, "approved and compacted", 0, "")
		})
	}
}

// inShell runs a command that golyze printed, with the cd that it can have.
func inShell(t *testing.T, command string) {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if to, rest, ok := strings.Cut(strings.TrimPrefix(command, "(cd '"), "' && "); ok {
		t.Chdir(to)
		defer t.Chdir(dir)
		command = strings.TrimSuffix(rest, ")")
	}
	if code, stdout, stderr := paste(t, command); code != 0 {
		t.Fatalf("%s: exit %d, stdout %q, stderr %q", command, code, stdout, stderr)
	}
}

func TestChangedRuleCannotBeHidden(t *testing.T) {
	textFormat(t)
	for name, files := range map[string]map[string]string{
		"a comment in it":       {ruleFile: "#golyze:ignore golyze/weakened-config x\n" + weakerExit},
		"feedback":              {".golyze/feedback/1.yaml": "rules:\n  \"local/no-exit\": \"aaaaaaaaaaaaaaaa\"\n"},
		"ignores":               {"golyze.yaml": ownRule + "ignores: [\"**\"]\n"},
		"the rule at warning":   {"golyze.yaml": guarded + "rules:\n  local/no-exit: warning\n"},
		"the guard at shadow":   {"golyze.yaml": ownRule + "  golyze/weakened-config: shadow\n"},
		"an approval of old":    {".golyze/approvals/1.yaml": "rules:\n  \"local/no-exit\": \"aaaaaaaaaaaaaaaa\"\n"},
		"a violation":           {".golyze/approvals/1.yaml": "violations:\n  \".golyze/rules:@no-exit.yaml:golyze/weakened-config\": 9\n"},
		"a record without rule": {".golyze/approvals/README.md": "x\n"},
	} {
		t.Run(name, func(t *testing.T) {
			module(t, map[string]string{"go.mod": goMod, "golyze.yaml": ownRule, ruleFile: noExit, "a.go": cleanA})
			record(t, 0, "recorded 1 configuration and 1 rule in FILE\n", "--rules", recordGuard)
			compacted(t, "folded in 1 approval file; the baseline has 0 findings, 0 fewer than before\nupdated the summary of the configurations\nupdated the summary of the rules in .golyze\n")
			put(t, map[string]string{ruleFile: weakerExit})
			put(t, files)
			if name == "a record without rule" {
				data, err := os.ReadFile(".golyze/config/summary.yaml")
				if err != nil {
					t.Fatal(err)
				}
				text, _, _ := strings.Cut(string(data), "rules:\n  \"local/")
				put(t, map[string]string{".golyze/config/summary.yaml": text})
			}
			if code, stdout, stderr := run("run"); code != 1 || !strings.Contains(stdout, "what local/no-exit detects") {
				t.Errorf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
			}
		})
	}
}

// One approval beside the rule is for all modules that use it, also where there is
// no go.mod.
func TestChangedSharedRule(t *testing.T) {
	textFormat(t)
	const nested = "extends: [golyze:recommended, ../golyze.yaml]\nrules:\n  local/no-exit: error\n"
	module(t, map[string]string{
		"golyze.yaml": "{}\n", ruleFile: noExit,
		"a/go.mod": "module example.com/a\n\ngo 1.24\n", "a/golyze.yaml": nested, "a/a.go": "package a\n",
		"b/go.mod": "module example.com/b\n\ngo 1.24\n", "b/golyze.yaml": nested, "b/b.go": "package b\n",
	})
	top, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	in := func(dir string) { t.Helper(); t.Chdir(filepath.Join(top, dir)) }
	for _, m := range []string{"a", "b"} {
		in(m)
		if code, stdout, stderr := run("baseline", "record", "--rules", recordGuard); code != 0 || !strings.Contains(stdout, "configuration in .golyze/approvals/") || strings.Contains(stdout, "rule") != (m == "a") {
			t.Fatalf("%s: exit %d, stdout %q, stderr %q", m, code, stdout, stderr)
		}
		wantFindings(t, "recorded in "+m, 0, "")
	}
	put(t, map[string]string{"../" + ruleFile: weakerExit})
	want := "../" + ruleFile + ":1 golyze/weakened-config\n"
	wantFindings(t, "b", 1, want)
	in("a")
	wantFindings(t, "a", 1, want)
	commands := approveCommands(t)
	// The rule is found from here.
	if want := "golyze approve 'local/no-exit' --reason '...'"; !slices.Equal(commands, []string{want}) {
		t.Fatalf("commands %q, want %q", commands, want)
	}
	if code, stdout, stderr := paste(t, commands[0]); code != 0 || !strings.HasPrefix(stdout, "approved local/no-exit in ../.golyze/approvals/") {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	wantFindings(t, "a, approved", 0, "")
	if code, stdout, stderr := run("baseline", "compact"); code != 0 || !strings.Contains(stdout, "updated the summary of the rules in ../.golyze\n") {
		t.Errorf("compact: exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	if left, err := filepath.Glob("../.golyze/approvals/*.yaml"); err != nil || len(left) > 0 {
		t.Errorf("left %q, %v", left, err)
	}
	wantFindings(t, "a, compacted", 0, "")
	in("b")
	wantFindings(t, "b, compacted", 0, "")
	put(t, map[string]string{"../" + ruleFile: noExit})
	wantFindings(t, "b, changed again", 1, want)
}

func TestChangedRulesSinceHead(t *testing.T) {
	textFormat(t)
	module(t, map[string]string{"go.mod": goMod, "golyze.yaml": ownRule, ruleFile: noExit, "a.go": cleanA, "sub/a.go": "package sub\n"})
	record(t, 0, "recorded 1 configuration and 1 rule in FILE\n", "--rules", recordGuard)
	gitCommit := func() {
		t.Helper()
		for _, args := range [][]string{{"add", "-A"}, {"-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-qm", "x"}} {
			if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
				t.Fatalf("%v:\n%s", err, out)
			}
		}
	}
	if out, err := exec.Command("git", "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("%v:\n%s", err, out)
	}
	gitCommit()
	put(t, map[string]string{ruleFile: weakerExit})
	const found = ruleFile + ":1 golyze/weakened-config\n"
	wantGuardsSinceHead(t, 1, found+"1 new since HEAD (0 existing not shown)\n")
	wantGuardsSinceHead(t, 1, found+"1 new since HEAD (0 existing not shown)\n", "./sub")
	wantGuardsSinceHead(t, 1, found+"1 new since HEAD (0 existing not shown)\n", ruleFile)
	gitCommit()
	wantGuardsSinceHead(t, 0, "0 new since HEAD (1 existing not shown)\n")
	put(t, map[string]string{ruleFile: noExit + "not-has: [$x]\n"})
	wantGuardsSinceHead(t, 1, found+"1 new since HEAD (0 existing not shown)\n")
	approved(t, "local/no-exit", "--reason", "x")
	wantGuardsSinceHead(t, 0, "0 new since HEAD (0 existing not shown)\n")
}

func TestApproveRule(t *testing.T) {
	textFormat(t)
	module(t, map[string]string{"go.mod": goMod, "golyze.yaml": ownRule, ruleFile: noExit, "a.go": cleanA, "sub/a.go": "package sub\n"})
	record(t, 0, "recorded 1 configuration and 1 rule in FILE\n", "--rules", recordGuard)
	record(t, 0, "nothing to record: no finding at the error or warning level and no suppression and no weaker configuration and no change to a rule is outside the baseline\n", "--rules", recordGuard)
	notApproved(t, "nothing to approve", "local/no-exit", "--reason", "x")
	notApproved(t, `there is no "local/nothing"`, "local/nothing", "--reason", "x")
	notApproved(t, `there is no "local/*.go"`, "local/*.go", "--reason", "x")
	notApproved(t, `there is no "golyze.yaml:local/no-exit premise"`, "golyze.yaml:local/no-exit premise", "--reason", "x")
	notApproved(t, "say with --reason", "local/no-exit")
	put(t, map[string]string{ruleFile: weakerExit})
	t.Chdir("sub")
	code, stdout, stderr := run("approve", "local/no-exit", "--reason", "main may exit")
	path, ok := strings.CutPrefix(strings.TrimSpace(stdout), "approved local/no-exit in ")
	if code != 0 || !ok {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	text, err := os.ReadFile(path)
	if want := "\"\nat: \".golyze/rules/no-exit.yaml\"\nreason: \"main may exit\"\n"; err != nil || !strings.HasPrefix(string(text), "# What a rule detects, as `golyze approve` allows it.\nrules:\n  \"local/no-exit\": \"") || !strings.HasSuffix(string(text), want) {
		t.Errorf("%v: the approval is\n%s", err, text)
	}
	t.Chdir("..")
	wantFindings(t, "approved", 0, "")
	// What is recorded together: a change to a rule with everything else.
	put(t, map[string]string{ruleFile: noExit + "not-has: [$x]\n"})
	record(t, 0, "recorded 1 rule in FILE\n", "--rules", "golyze/weakened-config")
	wantFindings(t, "recorded", 0, "")
}

// A new configuration is approved with the rules that nobody knew before. Without
// them, they would be reported once the record has the configuration.
func TestApproveNewConfigurationWithRules(t *testing.T) {
	textFormat(t)
	module(t, map[string]string{"go.mod": goMod, "golyze.yaml": guarded, "a.go": cleanA, "sub/a.go": "package sub\n"})
	record(t, 0, "recorded 1 configuration in FILE\n", "--rules", recordGuard)
	put(t, map[string]string{"sub/golyze.yaml": ownRule, "sub/" + ruleFile: noExit})
	wantFindings(t, "a new configuration", 1, "sub/golyze.yaml:1 golyze/weakened-config\n")
	approved(t, "sub/golyze.yaml", "--reason", "x")
	wantFindings(t, "approved", 0, "")
	put(t, map[string]string{"sub/" + ruleFile: weakerExit})
	wantFindings(t, "a rule of it changed", 1, "sub/"+ruleFile+":1 golyze/weakened-config\n")
}

// The approval of a configuration is none of a change to a rule that golyze
// reports for another one.
func TestApproveNewConfigurationWithAChangedRule(t *testing.T) {
	textFormat(t)
	module(t, map[string]string{"go.mod": goMod, "golyze.yaml": ownRule, ruleFile: noExit, "a.go": cleanA, "sub/a.go": "package sub\n"})
	record(t, 0, "recorded 1 configuration and 1 rule in FILE\n", "--rules", recordGuard)
	files, err := filepath.Glob(".golyze/approvals/*.yaml")
	if err != nil || len(files) != 1 {
		t.Fatal(files, err)
	}
	data, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatal(err)
	}
	before, _, ok := strings.Cut(string(data), "\nrules:\n")
	if !ok {
		t.Fatalf("no rules in\n%s", data)
	}
	const unapproved = ruleFile + ":1 golyze/weakened-config\n"
	put(t, map[string]string{files[0]: before + "\n", ruleFile: weakerExit, "sub/golyze.yaml": "extends: [../golyze.yaml]\n"})
	wantFindings(t, "a new configuration, and a rule without a record", 1, unapproved+"sub/golyze.yaml:1 golyze/weakened-config\n")
	approved(t, "sub/golyze.yaml", "--reason", "x")
	wantFindings(t, "the configuration approved", 1, unapproved)
}

// A rule that is gone for a while is no new one, also when a module that does not
// use it compacts meanwhile.
func TestCompactKeepsARuleThatIsGone(t *testing.T) {
	textFormat(t)
	module(t, map[string]string{"go.mod": goMod, "golyze.yaml": ownRule, ruleFile: noExit, "a.go": cleanA})
	record(t, 0, "recorded 1 configuration and 1 rule in FILE\n", "--rules", recordGuard)
	if err := os.Remove(ruleFile); err != nil {
		t.Fatal(err)
	}
	put(t, map[string]string{"golyze.yaml": guarded})
	approved(t, "golyze.yaml:local/no-exit", "--reason", "x")
	if code, stdout, stderr := run("baseline", "compact"); code != 0 {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	put(t, map[string]string{"golyze.yaml": ownRule, ruleFile: weakerExit})
	wantFindings(t, "the rule is back and weaker", 1, ruleFile+":1 golyze/weakened-config\n")
}

func TestChangedGoRules(t *testing.T) {
	source := callRule("println", "no println")
	bin := goRuleModule(t, source)
	golyze := func(want int, text string, args ...string) string {
		t.Helper()
		cmd := exec.Command(bin, args...)
		raw, err := cmd.CombinedOutput()
		out := summarized(string(raw))
		if code := cmd.ProcessState.ExitCode(); code != want || !strings.Contains(out, text) {
			t.Fatalf("golyze %q: exit %d, want %d with %q, %v:\n%s", args, code, want, text, err, out)
		}
		return out
	}
	put(t, map[string]string{
		"golyze.yaml":                 "rules:\n  local/call: error\n  local/quiet: shadow\n  golyze/weakened-config: error\n",
		quietFile:                     noExit,
		".golyze/rules/rules_test.go": "package rules\n",
	})
	golyze(0, "recorded 1 configuration and 1 rule in", "baseline", "record", "--rules", "golyze/weakened-config")
	golyze(0, "", "run")
	put(t, map[string]string{".golyze/rules/rules_test.go": "package rules\n\nfunc init() {}\n", quietFile: weakerExit})
	golyze(0, "", "run")
	put(t, map[string]string{".golyze/rules/rules.go": strings.Replace(source, `"println"`, `"nothing"`, 1)})
	for range 2 {
		golyze(1, ".golyze/rules/go.mod:1:1: the source of the Go rules here changed, which is not approved (golyze/weakened-config)", "run")
	}
	golyze(0, "kept what the summary has for local/*.go", "baseline", "compact")
	golyze(1, "golyze approve 'local/*.go' --reason '...'", "run")
	golyze(0, "approved local/*.go in", "approve", "local/*.go", "--reason", "x")
	golyze(0, "", "run")
	// A file that this build leaves out counts, and a cached answer knows of it.
	put(t, map[string]string{".golyze/rules/other.go": "//go:build never\n\npackage rules\n"})
	golyze(1, "the source of the Go rules here changed", "run")
}

// The mark of a Go rule is next to its level.
func TestMarkedGoRule(t *testing.T) {
	bin := goRuleModule(t, callRule("println", "no println"))
	golyze := func(want int, text string, args ...string) {
		t.Helper()
		cmd := exec.Command(bin, args...)
		raw, err := cmd.CombinedOutput()
		if code := cmd.ProcessState.ExitCode(); code != want || !strings.Contains(string(raw), text) {
			t.Fatalf("golyze %q: exit %d, want %d with %q, %v:\n%s", args, code, want, text, err, raw)
		}
	}
	const config = "rules:\n  golyze/weakened-config: error\n  local/call: "
	const marked = config + "{ level: error, style: true }\n"
	const finding = "golyze.yaml:3:1: error: local/call is marked as a style rule, so that golyze rule demote can lower it without asking, which is not approved (golyze/weakened-config)"
	put(t, map[string]string{"golyze.yaml": config + "shadow\n"})
	golyze(0, "", "baseline", "record", "--rules", "golyze/weakened-config")
	put(t, map[string]string{"golyze.yaml": marked})
	golyze(0, "", "run")

	put(t, map[string]string{"golyze.yaml": config + "error\n"})
	golyze(0, "", "baseline", "compact")
	put(t, map[string]string{"golyze.yaml": marked})
	golyze(1, finding, "run")
	golyze(0, "", "approve", "golyze.yaml:local/call style", "--reason", "x")
	golyze(0, "", "run")
	golyze(0, "", "baseline", "compact")
	golyze(0, "", "run")
	put(t, map[string]string{"golyze.yaml": config + "error\n"})
	golyze(0, "", "run")
	golyze(0, "", "baseline", "compact")
	put(t, map[string]string{"golyze.yaml": marked})
	golyze(1, finding, "run")

	// The entry goes with its mark, and another file still sets the rule.
	golyze(0, "", "approve", "golyze.yaml:local/call style", "--reason", "x")
	put(t, map[string]string{"lint/base.yaml": "rules:\n  local/call: error\n", "golyze.yaml": "extends: [./lint/base.yaml]\nrules:\n  golyze/weakened-config: error\n"})
	golyze(0, "", "baseline", "compact")
	put(t, map[string]string{"golyze.yaml": "extends: [./lint/base.yaml]\n" + marked})
	golyze(1, strings.Replace(finding, ":3:1:", ":4:1:", 1), "run")

	golyze(0, "", "approve", "golyze.yaml:local/call style", "--reason", "x")
	put(t, map[string]string{"golyze.yaml": "rules:\n  golyze/weakened-config: error\noverrides:\n  - files: [\"**\"]\n    rules:\n      local/call: error\n"})
	golyze(0, "", "baseline", "compact")
	put(t, map[string]string{"golyze.yaml": marked})
	golyze(1, finding, "run")

	// The mark is in a file of another directory, whose record has its approval.
	const below = "lint/base.yaml:2:1: error: local/call is marked as a style rule"
	put(t, map[string]string{"lint/base.yaml": "rules:\n  local/call: { level: error, style: true }\n", "golyze.yaml": "extends: [./lint/base.yaml]\nrules:\n  golyze/weakened-config: error\n"})
	golyze(1, below, "run")
	t.Chdir("lint")
	golyze(0, "", "approve", "base.yaml:local/call style", "--reason", "x")
	t.Chdir("..")
	golyze(0, "", "run")
	put(t, map[string]string{"lint/base.yaml": "rules:\n  local/call: error\n"})
	golyze(0, "", "baseline", "compact")
	put(t, map[string]string{"lint/base.yaml": "rules:\n  local/call: { level: error, style: true }\n"})
	golyze(1, below, "run")
}

// A mark that a person took away does not come back without an approval.
func TestMarkComesBack(t *testing.T) {
	textFormat(t)
	marked := noExit + "style: true\n"
	module(t, map[string]string{"go.mod": goMod, "golyze.yaml": ownRule, ruleFile: marked, "a.go": cleanA})
	succeed(t, "baseline", "record", "--rules", recordGuard)
	wantFindings(t, "recorded", 0, "")
	removed(t, ruleFile)
	put(t, map[string]string{"golyze.yaml": guarded})
	succeed(t, "approve", "golyze.yaml:local/no-exit", "--reason", "x")
	succeed(t, "baseline", "compact")
	put(t, map[string]string{"golyze.yaml": ownRule, ruleFile: marked})
	wantFindings(t, "the whole rule is back", 0, "")
	succeed(t, "baseline", "compact")
	put(t, map[string]string{ruleFile: noExit})
	succeed(t, "baseline", "compact")
	wantFindings(t, "the mark is gone", 0, "")
	put(t, map[string]string{ruleFile: marked})
	wantFindings(t, "the mark is back", 1, ruleFile+":1 golyze/weakened-config\n")
}

// Writing a rule asks for no approval.
func TestRuleTryAndTestAskForNoApproval(t *testing.T) {
	textFormat(t)
	module(t, map[string]string{"go.mod": goMod, "golyze.yaml": ownRule, ruleFile: noExit, "a.go": "package m\n\nimport \"os\"\n\nfunc A() { os.Exit(1) }\n"})
	record(t, 0, "recorded 1 configuration and 1 rule in FILE\n", "--rules", recordGuard)
	put(t, map[string]string{ruleFile: weakerExit + "examples:\n  invalid: [\"func f() { os.Exit(1) }\"]\n  valid: [\"func f() {}\"]\n"})
	if code, stdout, stderr := run("run"); code != 1 || !strings.Contains(stdout, "golyze approve") {
		t.Fatalf("golyze run asks for no approval: exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	for _, tc := range []struct {
		args   []string
		code   int
		stdout string
	}{
		{[]string{"rule", "test"}, 0, "ok   local/no-exit (1 invalid, 1 valid)\n"},
		{[]string{"rule", "try", ruleFile, "a.go"}, 0, "a.go:5:12: no exit\n"},
	} {
		if code, stdout, stderr := run(tc.args...); code != tc.code || stdout != tc.stdout || stderr != "" {
			t.Errorf("golyze %q: exit %d, stdout %q, stderr %q, want %d and %q", tc.args, code, stdout, stderr, tc.code, tc.stdout)
		}
	}
}

func TestMoveKeepsRules(t *testing.T) {
	textFormat(t)
	module(t, map[string]string{"go.mod": goMod, "golyze.yaml": ownRule, ruleFile: noExit, "a.go": "package m\n\nimport \"errors\"\n\nfunc A() { errors.New(\"a\") }\n"})
	record(t, 0, "recorded 1 finding and 1 configuration and 1 rule in FILE\n", "--rules", recordGuard+",govet/unusedresult")
	put(t, map[string]string{"a.go": "package m\n\nimport \"errors\"\n\nfunc B() { errors.New(\"a\") }\n"})
	if code, stdout, stderr := run("baseline", "move", ".:A:govet/unusedresult", ".:B:govet/unusedresult"); code != 0 {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	wantFindings(t, "moved", 0, "0 findings (1 in the baseline not shown)\n")
	put(t, map[string]string{ruleFile: weakerExit})
	wantFindings(t, "changed", 1, ruleFile+":1 golyze/weakened-config\n1 finding (1 in the baseline not shown)\n")
}
