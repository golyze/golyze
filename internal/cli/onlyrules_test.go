package cli

import (
	"os"
	"strings"
	"testing"
)

const twoRules = "package m\n\nimport \"os\"\n\nfunc F(v interface{}) { os.Remove(\"x\") }\n\nfunc G() {\n\tos.Remove(\"y\") //golyze:ignore errcheck/unchecked-error fine\n}\n"

func onlyRulesModule(t *testing.T) {
	t.Helper()
	module(t, map[string]string{
		"go.mod": goMod,
		"golyze.yaml": "rules:\n  modernize/any: error\n  errcheck/unchecked-error: error\n  golyze/unused-suppression: error\n" +
			"  modernize/forvar: shadow\n  staticcheck/SA4006: off\n  bodyclose/unclosed-body: off\n" +
			"overrides:\n  - files: [\"b/*.go\"]\n    rules:\n      bodyclose/unclosed-body: error\n",
		"a.go":      twoRules,
		"b/b.go":    "package b\n",
		"README.md": "hi\n",
	})
}

func TestRunOnlyRules(t *testing.T) {
	onlyRulesModule(t)
	wantOutcome(t, 1, "golyze: fail: 1 error in 2 packages") // errcheck hides modernize/any
	// The second run finds no change.
	for range 2 {
		stdout := wantOutcome(t, 1, "golyze: fail: 1 error in 2 packages; only modernize/any", "--rules", "modernize/any")
		if !strings.Contains(stdout, "a.go:5:10: error: any: ") {
			t.Errorf("the finding that shares its line is not listed: %q", stdout)
		}
		// The comment of errcheck is not unused.
		wantOutcome(t, 0, "golyze: pass: 0 findings in 2 packages; only golyze/unused-suppression", "--rules", "golyze/unused-suppression")
		wantOutcome(t, 0, "golyze: pass: 0 findings in 2 packages; only modernize/forvar (at shadow)", "--rules", "modernize/forvar")
		wantOutcome(t, 1, "golyze: fail: 1 error in 2 packages; only errcheck/unchecked-error, modernize/any", "--rules", "modernize/any,errcheck/unchecked-error,modernize/any")
		wantOutcome(t, 0, "golyze: pass: 0 findings in 2 packages; only bodyclose/unclosed-body", "--rules", "bodyclose/unclosed-body")
		wantOutcome(t, 0, "golyze: pass: nothing to lint: README.md is not a Go file; only modernize/any", "--rules", "modernize/any", "README.md")
		for args, want := range map[string]string{
			"staticcheck/SA4006":               "--rules: staticcheck/SA4006 is off for every linted file",
			"modernize/any,staticcheck/SA4006": "--rules: staticcheck/SA4006 is off for every linted file",
			"modernize/any,modernize/anyy":     `unknown rule "modernize/anyy"`,
			"local/nope":                       `unknown rule "local/nope"`,
			"bodyclose/unclosed-body a.go":     "--rules: bodyclose/unclosed-body is off for every linted file",
			"nope/x README.md":                 `unknown linter "nope"`,
			"modernize/any,nope":               `"nope" is no rule ID`,
		} {
			code, stdout, stderr := printed(append([]string{"run", "--rules"}, strings.Fields(args)...)...)
			if code != 2 || !strings.Contains(stderr, want) {
				t.Errorf("golyze run --rules %s: exit %d, want 2 with %q\n%s%s", args, code, want, stdout, stderr)
			}
		}
	}
}

func TestRunOnlyRulesFixes(t *testing.T) {
	onlyRulesModule(t)
	wantOutcome(t, 0, "golyze: pass: 0 findings in 1 package; only errcheck/unchecked-error", "--rules", "errcheck/unchecked-error", "b", "--fix-suggestions")
	code, stdout, stderr := printed("run", "--rules", "modernize/any", "--fix")
	want := "a.go:5:10: fixed: any: interface{} can be replaced by any (modernize/any)\ngolyze: pass: 0 findings in 2 packages; only modernize/any\n"
	if code != 0 || stdout != want {
		t.Errorf("exit %d, stdout %q\n%s", code, stdout, stderr)
	}
	src, err := os.ReadFile("a.go")
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Replace(twoRules, "interface{}", "any", 1); string(src) != got {
		t.Errorf("a.go is %q, want %q", src, got)
	}
}

func TestRunOnlyRulesNew(t *testing.T) {
	ownGit(t)
	onlyRulesModule(t)
	git(t, "init", "-q")
	commitAll(t)
	put(t, map[string]string{"c.go": "package m\n\nimport \"os\"\n\nfunc N(v interface{}) { os.Remove(\"n\") }\n"})
	stdout := wantOutcome(t, 1, "golyze: fail: 1 error in 2 packages; only modernize/any; new since HEAD (1 existing not shown)", "--new=HEAD", "--rules", "modernize/any")
	if !strings.Contains(stdout, "c.go:5:10: error: any: ") {
		t.Errorf("stdout %q", stdout)
	}
	// bodyclose is on for b alone, which the targets leave out or in.
	for range 2 {
		code, _, stderr := printed("run", "--new=HEAD", "--rules", "bodyclose/unclosed-body", "a.go")
		if code != 2 || !strings.Contains(stderr, "is off for every linted file") {
			t.Errorf("exit %d\n%s", code, stderr)
		}
		wantOutcome(t, 0, "golyze: pass: 0 findings in 1 package; only bodyclose/unclosed-body; new since HEAD (0 existing not shown)", "--new=HEAD", "--rules", "bodyclose/unclosed-body", "b")
	}
	// A file that is never linted leaves no file to judge the rule in.
	for _, args := range [][]string{{"README.md"}, nil, {"README.md"}} {
		code, _, stderr := printed(append([]string{"run", "--new=HEAD", "--rules", "staticcheck/SA4006"}, args...)...)
		if want := 2 * (1 - len(args)); code != want {
			t.Errorf("%q: exit %d, want %d\n%s", args, code, want, stderr)
		}
	}
	code, stdout, stderr := printed("run", "--new=HEAD", "--rules", "modernize/any", "--fix")
	if code != 0 || !strings.HasPrefix(stdout, "c.go:5:10: fixed: any: ") {
		t.Errorf("exit %d, stdout %q\n%s", code, stdout, stderr)
	}
}

func TestRunOnlyRulesFixesInLaterPasses(t *testing.T) {
	const src = "package m\n\nfunc F(v interface{}) {\n\tfor _, x := range []int{1} {\n\t\tx := x\n\t\t_ = x\n\t}\n}\n"
	module(t, map[string]string{
		"go.mod":      goMod,
		"golyze.yaml": "rules:\n  modernize/any: error\n  modernize/forvar: error\n",
		"a.go":        src,
	})
	code, stdout, stderr := printed("run", "--rules", "modernize/any", "--fix-suggestions")
	got, err := os.ReadFile("a.go")
	if want := strings.Replace(src, "interface{}", "any", 1); code != 0 || err != nil || string(got) != want {
		t.Errorf("exit %d, a.go %q, want %q\n%s%s", code, got, want, stdout, stderr)
	}
}

func TestRunOnlyRulesBaseline(t *testing.T) {
	onlyRulesModule(t)
	if code, stdout, stderr := printed("baseline", "record"); code != 0 {
		t.Fatalf("exit %d\n%s%s", code, stdout, stderr)
	}
	wantOutcome(t, 0, "golyze: pass: 0 findings in 2 packages; only modernize/any; 1 in the baseline not shown", "--rules", "modernize/any")
}

// The level of golyze/weakened-config is also that of the record.
func TestRunOnlyRulesWeakenedConfig(t *testing.T) {
	module(t, map[string]string{
		"go.mod":      goMod,
		"golyze.yaml": "rules:\n  golyze/weakened-config: error\n  modernize/any: error\n",
		"a.go":        "package m\n",
	})
	if code, stdout, stderr := printed("baseline", "record", "--rules", "golyze/weakened-config"); code != 0 {
		t.Fatalf("exit %d\n%s%s", code, stdout, stderr)
	}
	wantOutcome(t, 0, "golyze: pass: 0 findings in 1 package; only golyze/weakened-config", "--rules", "golyze/weakened-config")
	for _, level := range []string{"off", "shadow"} {
		write(t, "golyze.yaml", "rules:\n  golyze/weakened-config: "+level+"\n  modernize/any: error\n")
		wantOutcome(t, 1, "golyze: fail: 1 error in 1 package; only golyze/weakened-config", "--rules", "golyze/weakened-config")
	}
}

// The level of golyze/missing-baseline can be that of a record above the module.
func TestRunOnlyRulesMissingBaselineAbove(t *testing.T) {
	ownGit(t)
	module(t, map[string]string{
		"go.mod":      goMod,
		"golyze.yaml": "rules:\n  golyze/missing-baseline: error\n  golyze/weakened-config: error\n",
		"a.go":        "package m\n",
		"sub/a.go":    "package sub\n",
	})
	if code, stdout, stderr := printed("baseline", "record", "--rules", "golyze/weakened-config"); code != 0 {
		t.Fatalf("exit %d\n%s%s", code, stdout, stderr)
	}
	put(t, map[string]string{"sub/go.mod": "module example.com/sub\n", "sub/golyze.yaml": "rules:\n  modernize/any: error\n"})
	git(t, "init", "-q")
	commitAll(t)
	t.Chdir("sub")
	wantOutcome(t, 1, "golyze: fail: 1 error in 1 package; only golyze/missing-baseline", "--rules", "golyze/missing-baseline")
	wantOutcome(t, 0, "golyze: pass: 0 findings in 1 package; only golyze/missing-baseline; new since HEAD (1 existing not shown)", "--new=HEAD", "--rules", "golyze/missing-baseline")
}
