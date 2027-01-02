package cli

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/tools/go/analysis"

	"github.com/golyze/golyze/internal/engine"
	"github.com/golyze/golyze/internal/uncached"
	"github.com/golyze/golyze/internal/worker"
)

// The test binary stands in for golyze when a comparison starts it.
func TestMain(m *testing.M) {
	if os.Getenv(asGolyze) != "" {
		worker.KeepHeld()
		if err := carryRules(); err != nil {
			fmt.Fprintln(os.Stderr, err.Error())
			os.Exit(2)
		}
	}
	if len(os.Args) > 1 && (os.Args[1] == passName || os.Args[1] == fixedName) {
		os.Exit(Main(os.Args[1:], worker.Stdout(os.Stdout), os.Stderr))
	}
	if len(os.Args) > 1 && os.Args[1] == findingsCommand.name {
		checkOld = oldReads
		if os.Getenv("TEST_SLOW_RULE") != "" {
			carrySlowRule()
		}
		os.Exit(Main(os.Args[1:], worker.Stdout(os.Stdout), os.Stderr))
	}
	if os.Getenv(asGolyze) != "" {
		signalWhenHeld()
		os.Exit(Main(os.Args[1:], worker.Stdout(os.Stdout), os.Stderr))
	}
	// No test may write among the user's files, where golyze run --new does.
	state, err := os.MkdirTemp("", "golyze-state-")
	if err == nil {
		err = os.Setenv("GOLYZE_STATE", state)
	}
	if err == nil {
		err = ownGit()
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err.Error())
		os.Exit(1)
	}
	code := uncached.Run(m)
	_ = os.RemoveAll(state)
	if builtGolyze.bin != "" {
		_ = os.RemoveAll(filepath.Dir(builtGolyze.bin))
	}
	os.Exit(code)
}

// ownGit keeps the git that the tests run from the configuration of the machine,
// which can sign commits, and in CI has no identity to commit with. It also turns
// off the maintenance that git leaves running in the background after a commit,
// which changes .git while a test compares the files of a repository or removes
// it. Neither does git wait for the disk: these repositories need not outlive a crash.
func ownGit() error {
	var errs []error
	for k, v := range map[string]string{
		"GIT_CONFIG_GLOBAL": os.DevNull, "GIT_CONFIG_NOSYSTEM": "1", "GIT_AUTHOR_NAME": "t", "GIT_AUTHOR_EMAIL": "t@example.com",
		"GIT_COMMITTER_NAME": "t", "GIT_COMMITTER_EMAIL": "t@example.com", "GIT_CONFIG_COUNT": "2",
		"GIT_CONFIG_KEY_0": "maintenance.auto", "GIT_CONFIG_VALUE_0": "false", "GIT_CONFIG_KEY_1": "core.fsync", "GIT_CONFIG_VALUE_1": "none",
	} {
		errs = append(errs, os.Setenv(k, v))
	}
	return errors.Join(errs...)
}

const oldViolation = "package lib\n\nimport \"errors\"\n\nfunc Old() {\n\terrors.New(\"a\")\n}\n\nfunc Load() {}\n"

// callerRules has a rule about callers, for the tests in which what a
// finding depends on is in another package.
const callerRules = "rules:\n  govet/unusedresult: error\n  staticcheck/SA1019: error\n"

// changedRepo makes the clone of a repository the working directory, on a
// branch of its own.
func changedRepo(t *testing.T) {
	t.Helper()
	t.Setenv("GOWORK", "")
	cacheDir := t.TempDir()
	t.Setenv("GOLYZE_CACHE", cacheDir)
	t.Cleanup(func() { checkRemoval(t, cacheDir) })
	dir := t.TempDir()
	t.Chdir(dir)
	git(t, "init", "-q", "-b", "main", "origin")
	t.Chdir("origin")
	put(t, map[string]string{
		".golyze.yaml": dropped + "  golyze/foreign-suppression: error\n",
		".gitignore":   "*.gen.go\n",
		"go.mod":       "module example.com/m\n\ngo 1.25\n",
		"lib/lib.go":   oldViolation,
		"app/app.go":   "package app\n\nimport \"example.com/m/lib\"\n\nfunc Run() {\n\tlib.Load()\n\tgenerated()\n}\n",
	})
	commitAll(t)
	t.Chdir(dir)
	git(t, "clone", "-q", "origin", "work")
	t.Chdir("work")
	git(t, "switch", "-q", "-c", "feature")
	put(t, map[string]string{"app/x.gen.go": "package app\n\nfunc generated() {}\n"})
}

func git(t *testing.T, args ...string) {
	t.Helper()
	if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func put(t *testing.T, files map[string]string) {
	t.Helper()
	for name, text := range withRuleModules(t, files) {
		if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// message matches what follows the position and precedes the rule.
var message = regexp.MustCompile(`(?m)(:\d+):\d+: .* \(([a-z/-]+)\)$`)

// nothingNote is the line about a tree with no file that differs.
// TestRunNewSaysThereIsNothingToCompare says when it is there, and the other
// tests leave it out of what they compare.
var nothingNote = regexp.MustCompile(`(?m)^nothing to compare: .*\n`)

// weakerLine is what TestWeaker is about.
var weakerLine = regexp.MustCompile(`(?m)^weaker: .*\n`)

func withoutNote(stdout string) string {
	return weakerLine.ReplaceAllString(nothingNote.ReplaceAllString(stdout, ""), "")
}

// wantChanged runs golyze run --new and compares its output, with
// findings shortened to file:line rule.
func wantChanged(t *testing.T, code int, want string, args ...string) {
	t.Helper()
	wantOutput(t, placesWithoutNote, code, want, append([]string{"run", "--new"}, args...)...)
}

func placesWithoutNote(stdout string) string { return places(withoutNote(stdout)) }

func TestRunChanged(t *testing.T) {
	changedRepo(t)
	wantChanged(t, 0, "0 new since origin/main (1 existing not shown)\n")

	added := strings.Replace(oldViolation, "func Load", "func New() {\n\terrors.New(\"b\")\n}\n\nfunc Load", 1)
	put(t, map[string]string{"lib/lib.go": added})
	const one = "lib/lib.go:10 govet/unusedresult\n1 new since origin/main (1 existing not shown)\n"
	wantChanged(t, 1, one)
	wantChanged(t, 1, one, "--no-cache")
	git(t, "commit", "-q", "-a", "-m", "new")
	wantChanged(t, 1, one)
	if code, stdout, stderr := run("run", "--new=HEAD"); code != 0 || withoutNote(stdout) != "0 new since HEAD (2 existing not shown)\n" {
		t.Errorf("--new=HEAD: exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	code, stdout, _ := run("run", "--new", "--format", "json")
	if code != 1 || strings.Count(stdout, "FromLinter") != 1 || strings.Contains(stdout, "new since") {
		t.Errorf("json: exit %d, %s", code, stdout)
	}
	put(t, map[string]string{"lib/lib.go": strings.Replace(added, "errors.New(\"b\")", "_ = errors.New(\"b\")", 1)})
	wantChanged(t, 0, "0 new since origin/main (1 existing not shown)\n")
}

func TestRunNewRejectsARevisionAfterIt(t *testing.T) {
	changedRepo(t)
	put(t, map[string]string{"release/r.go": "package release\n"})
	commitAll(t)
	git(t, "branch", "release")
	const only = "golyze: HEAD is a revision, not a target: write --new=HEAD to compare with it\n"
	const both = "golyze: release is both a revision and a path: write --new=release to compare with the revision, or ./release to lint the path\n"
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"--new", "HEAD"}, only},
		{[]string{"-new", "HEAD", "./lib"}, only},
		{[]string{"--fix", "--new", "HEAD"}, only},
		{[]string{"--new", "release"}, both},
	} {
		if code, stdout, stderr := run(append([]string{"run"}, tc.args...)...); code != 2 || stdout != "" || stderr != tc.want {
			t.Errorf("%v: exit %d, stdout %q, stderr %q, want %q", tc.args, code, stdout, stderr, tc.want)
		}
	}
	const nothing = "0 new since origin/main (0 existing not shown)\n"
	for _, args := range [][]string{{"./release"}, {"--", "release/r.go"}} {
		wantChanged(t, 0, nothing, args...)
	}
	// Only the word directly after the flag can have been meant as its value.
	if code, _, stderr := run("run", "--new=HEAD", "./release"); code != 0 {
		t.Errorf("--new=HEAD ./release: exit %d, %s", code, stderr)
	}
}

func TestRunChangedDeniesOnlyAddedWarnings(t *testing.T) {
	changedRepo(t)
	put(t, map[string]string{".golyze.yaml": "rules:\n  govet/unusedresult: warning\n"})
	const none, one = "0 new since origin/main (1 existing not shown)\n", "lib/lib.go:10 govet/unusedresult\n1 new since origin/main (1 existing not shown)\n"
	wantChanged(t, 0, none, "--deny-warnings")
	put(t, map[string]string{"lib/lib.go": strings.Replace(oldViolation, "func Load", "func New() {\n\terrors.New(\"b\")\n}\n\nfunc Load", 1)})
	wantChanged(t, 0, one)
	wantChanged(t, 1, one, "--deny-warnings")
}

// The levels do not change which findings of a line are new.
func TestRunChangedWithOtherLevels(t *testing.T) {
	changedRepo(t)
	levels := func(assign, unused string) map[string]string {
		return map[string]string{".golyze.yaml": "rules:\n  govet/assign: " + assign + "\n  govet/unusedresult: " + unused + "\n"}
	}
	const opens = "package lib\n\nimport \"errors\"\n\nfunc Open(p string) { errors.New(p); p = p }\n\nfunc Load() {}\n"
	put(t, map[string]string{"lib/lib.go": opens})
	put(t, levels("error", "warning"))
	git(t, "add", "-A")
	git(t, "commit", "-q", "-m", "opens")
	raised := checksMore + inOldElsewhere("1 finding", "govet/unusedresult 1")
	for _, l := range []struct{ assign, unused, line, existing string }{{"error", "warning", "", "2"}, {"warning", "error", raised, "2"}, {"error", "shadow", "", "1"}, {"shadow", "error", raised, "1"}} {
		put(t, levels(l.assign, l.unused))
		wantChanged(t, 0, l.line+"0 new since HEAD ("+l.existing+" existing not shown)\n", "--new=HEAD")
	}

	// A new error stands on the line of an old warning.
	put(t, map[string]string{"lib/lib.go": strings.Replace(opens, "; p = p", "", 1)})
	put(t, levels("error", "warning"))
	git(t, "commit", "-q", "-a", "-m", "constant")
	put(t, map[string]string{"lib/lib.go": opens})
	wantChanged(t, 1, "lib/lib.go:5 govet/assign\n1 new since HEAD (1 existing not shown)\n", "--new=HEAD")
}

// Trying a rule at shadow makes no run fail because of the code before the
// change, and adds nothing to what the text formats print.
func TestRunChangedWithOnlyShadowFindings(t *testing.T) {
	const removes = "package lib\n\nimport \"errors\"\n\nfunc Load() { errors.New(\"a\") }\n"
	for name, before := range map[string]map[string]string{
		"go.mod does not parse": {"go.mod": "module example.com/m\n\nrequire (\n"},
		"a type error":          {"lib/lib.go": removes + "\nvar _ = missing\n"},
	} {
		t.Run(name, func(t *testing.T) {
			changedRepo(t)
			put(t, map[string]string{"lib/lib.go": removes, ".golyze.yaml": "rules:\n  govet/printf: error\n"})
			put(t, before)
			git(t, "commit", "-q", "-a", "-m", "broken")
			put(t, map[string]string{"go.mod": goMod, "lib/lib.go": removes})
			for _, rules := range []string{"  govet/unusedresult: shadow\n"} {
				for _, format := range []string{"text"} {
					put(t, map[string]string{".golyze.yaml": "rules:\n  govet/printf: error\n"})
					code, stdout, stderr := run("run", "--new=HEAD", "--format", format)
					put(t, map[string]string{".golyze.yaml": "rules:\n  govet/printf: error\n" + rules})
					if c, out, errs := run("run", "--new=HEAD", "--format", format); code != 0 || c != code || out != stdout || errs != stderr {
						t.Errorf("%s with\n%sexit %d, stdout %q, stderr %q\nwithout: exit %d, stdout %q, stderr %q", format, rules, c, out, errs, code, stdout, stderr)
					}
				}
			}
			put(t, map[string]string{".golyze.yaml": "rules:\n  govet/unusedresult: shadow\n"})
			code, stdout, stderr := run("run", "--new=HEAD", "--format", "json")
			if code != 0 || !strings.Contains(stdout, `"Issues":[]`) || strings.Count(stdout, `"Reason":`) != 1 {
				t.Errorf("json: exit %d, stdout %s, stderr %s", code, stdout, stderr)
			}
			git(t, "commit", "-q", "-a", "-m", "fixed")
			put(t, map[string]string{"lib/lib.go": removes + "\nfunc New() { errors.New(\"b\") }\n"})
			code, stdout, stderr = run("run", "--new=HEAD", "--format", "json")
			if code != 0 || strings.Count(stdout, `"shadow"`) != 1 || !strings.Contains(stdout, `"NotCompared":[]`) {
				t.Errorf("json with an added finding: exit %d, stdout %s, stderr %s", code, stdout, stderr)
			}
		})
	}
}

// carrySlowRule makes this process a golyze built with the Go rule
// local/slow, which is slow where the package has a file named slow and
// prints to standard output.
func carrySlowRule() {
	engine.IsWorker, engine.SlowAfter = true, 200*time.Millisecond
	engine.GoRules = []*analysis.Analyzer{{Name: "slow", Doc: "slow", Run: func(pass *analysis.Pass) (any, error) {
		file := pass.Fset.Position(pass.Files[0].Pos()).Filename
		if _, err := os.Stat(filepath.Join(filepath.Dir(file), "slow")); err == nil {
			time.Sleep(time.Second)
		}
		if len(os.Args) > 1 && os.Args[1] == findingsCommand.name {
			fmt.Println("{}")
		}
		pass.Reportf(pass.Files[0].Name.Pos(), "found")
		return nil, nil
	}}}
}

func TestRunChangedNamesASlowRuleOnce(t *testing.T) {
	after := engine.SlowAfter
	t.Cleanup(func() { engine.GoRules, engine.IsWorker, engine.SlowAfter = nil, false, after })
	carrySlowRule()
	changedRepo(t)
	t.Setenv("TEST_SLOW_RULE", "1")
	put(t, map[string]string{"lib/slow": "", ".golyze.yaml": "rules:\n  local/slow: warning\n"})
	git(t, "add", "-A")
	git(t, "commit", "-q", "-m", "slow")
	const slow = "local/slow has been running on example.com/m/lib for 200ms\n"
	want := func(want string) {
		t.Helper()
		code, stdout, stderr := runUnfiltered("run", "--new=HEAD", "--no-cache")
		if code != 0 || withoutNote(summarized(stdout)) != "0 new since HEAD (2 existing not shown)\n" || stderr != want {
			t.Errorf("exit %d, stdout %q, stderr %q, want %q", code, stdout, stderr, want)
		}
	}
	want("golyze: " + slow)
	if err := os.Remove("lib/slow"); err != nil {
		t.Fatal(err)
	}
	want("golyze: at HEAD: " + slow)
}

func TestRunChangedReportsACallerInAnUntouchedFile(t *testing.T) {
	changedRepo(t)
	put(t, map[string]string{".golyze.yaml": callerRules, "lib/lib.go": strings.Replace(oldViolation, "func Load", "// Deprecated: gone.\nfunc Load", 1)})
	const caller = "app/app.go:6:2: SA1019: example.com/m/lib.Load is deprecated: gone. (staticcheck/SA1019)\n"
	line := unedited("golyze baseline update", "app/app.go:6")
	wantChanged(t, 1, caller+line+"1 new since origin/main (1 existing not shown)\n")
	wantChanged(t, 1, caller+unedited("golyze baseline update ./app", "app/app.go:6")+"1 new since origin/main (0 existing not shown)\n", "./app")
	wantChanged(t, 1, caller+unedited("golyze baseline update app/app.go", "app/app.go:6")+"1 new since origin/main (0 existing not shown)\n", "app/app.go")
	wantChanged(t, 0, "0 new since origin/main (1 existing not shown)\n", "lib/lib.go")
	t.Chdir("lib")
	wantChanged(t, 1, "../"+caller+unedited("golyze baseline update", "../app/app.go:6")+"1 new since origin/main (1 existing not shown)\n")
}

func TestRunChangedKnowsWhatMoved(t *testing.T) {
	changedRepo(t)
	if err := os.Rename("lib/lib.go", "lib/renamed.go"); err != nil {
		t.Fatal(err)
	}
	const none = "0 new since origin/main (1 existing not shown)\n"
	wantChanged(t, 0, none)
	put(t, map[string]string{
		"lib/renamed.go": "package lib\n\nfunc Load() {}\n",
		"other/o.go":     "package other\n\nimport \"errors\"\n\nfunc Moved() {\n\terrors.New(\"a\")\n}\n",
	})
	wantChanged(t, 0, none)
	// Only what is reported is narrowed, so the old place is known.
	wantChanged(t, 0, none, "./other")
}

func TestRunChangedUsesTheCurrentConfiguration(t *testing.T) {
	changedRepo(t)
	put(t, map[string]string{
		"lib/old.go":   "package lib\n\nvar Ignored_var = 1\n",
		".golyze.yaml": "ignores: [\"lib/**\"]\n",
	})
	git(t, "add", "-A")
	git(t, "commit", "-q", "-m", "ignored")
	put(t, map[string]string{
		".golyze.yaml": "extends: [\"golyze:recommended\"]\nrules:\n  staticcheck/ST1003: error\noverrides:\n  - files: [\"app/**\"]\n    rules:\n      staticcheck/ST1003: off\n",
		"lib/new.go":   "package lib\n\nvar New_var = 1\n",
		"app/new.go":   "package app\n\nvar New_var = 1\n",
	})
	wantConfigured := "lib/new.go:3:5: ST1003: should not use underscores in Go names; var New_var should be NewVar (staticcheck/ST1003)\n" +
		checksMore + inOldElsewhere("2 findings", "staticcheck/SA4017 1, staticcheck/ST1003 1") + "1 new since HEAD (2 existing not shown)\n"
	wantOutput(t, places, 1, wantConfigured, "run", "--new=HEAD")
}

func TestRunChangedUsesTheOptionsOfOverrides(t *testing.T) {
	changedRepo(t)
	const abc = "Abc() {}\n"
	put(t, map[string]string{
		".golyze.yaml": "rules:\n  staticcheck/ST1003: error\noverrides:\n  - files: [\"lib/**\"]\n    rules:\n      staticcheck/ST1003: {level: error, options: {initialisms: [ABC]}}\n",
		"lib/old.go":   "package lib\n\nfunc Was" + abc,
		"app/other.go": "package app\n\nfunc Was" + abc,
	})
	commitAll(t)
	put(t, map[string]string{"lib/new.go": "package lib\n\nfunc New" + abc, "app/new.go": "package app\n\nfunc New" + abc})
	wantSinceHead(t, 1, "lib/new.go:3:6: ST1003: func NewAbc should be NewABC (staticcheck/ST1003)\n1 new since HEAD (1 existing not shown)\n")
}

func TestRunChangedInNewPackagesAndModules(t *testing.T) {
	changedRepo(t)
	const bad = "\n\nimport \"errors\"\n\nfunc F() { errors.New(\"x\") }\n"
	put(t, map[string]string{"np/n.go": "package np" + bad, "nm/go.mod": "module example.com/nm\n\ngo 1.25\n", "nm/n.go": "package nm" + bad})
	wantChanged(t, 1, "np/n.go:5 govet/unusedresult\n1 new since origin/main (0 existing not shown)\n", "./np")
	t.Chdir("nm")
	wantChanged(t, 1, "n.go:5 govet/unusedresult\n1 new since origin/main (0 existing not shown)\n")
}

func TestRunChangedErrors(t *testing.T) {
	changedRepo(t)
	for _, tc := range []struct{ arg, want string }{
		{"--new=nosuch", "unknown revision"},
		{"--new=", "needs a revision"},
		{"--new ./nosuch", "matches no packages"},
	} {
		code, stdout, stderr := run(append([]string{"run"}, strings.Fields(tc.arg)...)...)
		if code != 2 || stdout != "" || !strings.Contains(stderr, tc.want) {
			t.Errorf("%s: exit %d, stdout %q, stderr %q", tc.arg, code, stdout, stderr)
		}
	}
	put(t, map[string]string{"go.mod": "module example.com/m\n\ngo 1.25\n\nnonsense\n"})
	git(t, "commit", "-q", "-a", "-m", "broken")
	put(t, map[string]string{"go.mod": "module example.com/m\n\ngo 1.25\n"})
	code, stdout, stderr := run("run", "--new=HEAD")
	if code != 2 || stdout != "" || !strings.Contains(stderr, "cannot lint the code at HEAD") {
		t.Errorf("a reference that go cannot load: exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
}

// A Go file that go cannot read fails the run on the working tree, when the
// targets cover it. It does not in the state before the change, where the change
// can be what corrects it.
func TestRunChangedWithAFileThatGoCannotRead(t *testing.T) {
	changedRepo(t)
	const malformed = "//go:build linux ||\n\npackage lib\n"
	corrected := strings.Replace(oldViolation, "func Load() {}\n", "", 1)
	put(t, map[string]string{
		".golyze.yaml": "rules:\n  govet/unusedresult: error\n  modernize/any: error\n",
		"README.md":    "# m\n",
		"lib/more.go":  malformed,
	})
	commitAll(t)
	put(t, map[string]string{"lib/more.go": strings.ReplaceAll(corrected, "Old", "New")})
	const one = "lib/more.go:6 govet/unusedresult\n1 new since HEAD (1 existing not shown)\n"
	for range 2 { // the second time from the cache
		wantSinceHead(t, 1, one)
	}
	commitAll(t)
	put(t, map[string]string{"lib/more.go": malformed, "app/more.go": "package app\n\nvar more interface{}\n"})
	const (
		anyRule = "app/more.go:3:10: any: interface{} can be replaced by any (modernize/any)\n"
		named   = "golyze: go list: lib/more.go: parsing //go:build line: "
	)
	for _, tc := range []struct{ args, want string }{
		// It covers nothing, but lints the module as a run without targets does.
		{"README.md", "0 new since HEAD"},
		{"", named},
		{"./app", anyRule},
		{"app/more.go", anyRule},
		{"--fix --diff ./app", "\n+var more any\n"},
		{"./...", named},
		{"./lib", named},
		{"lib/lib.go", named},
	} {
		code, stdout, stderr := run(append([]string{"run", "--new=HEAD"}, strings.Fields(tc.args)...)...)
		if (code == 2) != (tc.want == named) || !strings.Contains(stdout+stderr, tc.want) {
			t.Errorf("%q: exit %d, want %q\nstdout: %s\nstderr: %s", tc.args, code, tc.want, stdout, stderr)
		}
	}
}

// Modules and workspaces outside the repository are found from the state
// before the change too.
func TestRunChangedWithModulesOutsideTheRepository(t *testing.T) {
	changedRepo(t)
	put(t, map[string]string{
		".golyze.yaml":   callerRules,
		"../ext/go.mod":  "module example.com/ext\n\ngo 1.25\n",
		"../ext/ext.go":  "package ext\n\n// Deprecated: gone.\nfunc E() {}\n",
		"app/ext.go":     "package app\n\nimport \"example.com/ext\"\n\nfunc e() { ext.E() }\n\nvar _ = e\n",
		"go.mod":         "module example.com/m\n\ngo 1.25\n\nrequire example.com/ext v0.0.0\n\nreplace example.com/ext => ../ext\n",
		"../ws/README":   "",
		"../ws/go.work":  "go 1.25\n\nuse (\n\t../work\n\t../ext\n)\n",
		"../ws/use/x.go": "package use\n",
	})
	git(t, "add", "-A")
	git(t, "commit", "-q", "-m", "ext")
	check := func(what string) {
		t.Helper()
		if code, stdout, stderr := run("run", "--new=HEAD"); code != 0 || withoutNote(stdout) != "0 new since HEAD (2 existing not shown)\n" {
			t.Errorf("%s: exit %d, stdout %q, stderr %q", what, code, stdout, stderr)
		}
	}
	check("replace")
	work, err := filepath.Abs("../ws/go.work")
	if err != nil {
		t.Fatal(err)
	}
	put(t, map[string]string{"go.mod": "module example.com/m\n\ngo 1.25\n"})
	git(t, "commit", "-q", "-a", "-m", "no replace")
	t.Setenv("GOWORK", work)
	check("GOWORK")
	t.Setenv("GOWORK", "")
	put(t, map[string]string{"../go.work": "go 1.25\n\nuse (\n\t./work\n\t./ext\n)\n"})
	check("go.work above")
}

const badF = "\n\nimport \"errors\"\n\nfunc F() { errors.New(\"x\") }\n"

// commitAll makes the working tree what HEAD holds.
func commitAll(t *testing.T) {
	t.Helper()
	git(t, "add", "-A")
	git(t, "commit", "-q", "-m", "all")
}

func wantSinceHead(t *testing.T, code int, want string, args ...string) {
	t.Helper()
	wantOutput(t, placesWithoutNote, code, want, append([]string{"run", "--new=HEAD"}, args...)...)
}

// Of a line, every finding that the change added is reported, and every other one
// counted.
func TestRunChangedWithSeveralFindingsOnALine(t *testing.T) {
	const old = "package m\n\nfunc Old(a bool, b interface{}) bool { return a || a || b == nil }\n"
	module(t, map[string]string{"go.mod": goMod, ".golyze.yaml": "rules:\n  govet/bools: error\n  modernize/any: error\n", "a.go": old})
	git(t, "init", "-q")
	commitAll(t)
	put(t, map[string]string{"a.go": strings.Replace(old, "b == nil", "b == interface{}(nil)", 1), "b.go": strings.ReplaceAll(old, "Old", "New")})
	wantSinceHead(t, 1, "a.go:3 modernize/any\nb.go:3 modernize/any\nb.go:3 govet/bools\n3 new since HEAD (2 existing not shown)\n")
}

// An error in a generated file, as goyacc writes it, is new like any other.
func TestRunChangedGeneratedCompileError(t *testing.T) {
	changedRepo(t)
	const head = "// Code generated by goyacc. DO NOT EDIT.\n\npackage "
	put(t, map[string]string{"gen/g.go": head + "gen\n", "syn/s.go": head + "syn\n"})
	commitAll(t)
	put(t, map[string]string{
		"gen/g.go": head + "gen\n\n//line gram.y:1\nfunc F() { undefined() }\n",
		"syn/s.go": head + "syn\n\n//line gram.y:1\nfunc F( {\n}\n",
	})
	for range 2 { // the second time from the cache
		wantSinceHead(t, 1, "gen/g.go:6 golyze/typecheck\nsyn/s.go:6 golyze/syntax\n2 new since HEAD (1 existing not shown)\n")
	}
}

// A package that the change left without a type, by an error in another
// package, must not look clean.
func TestRunChangedMissingType(t *testing.T) {
	changedRepo(t)
	const use = "func F() { _ = b.New()"
	put(t, map[string]string{
		"b/b.go":     "package b\n\ntype X struct{ Y int }\n\ntype T struct{ F X }\n\nfunc New() T { return T{} }\n",
		"use/u.go":   "package use\n\nimport \"example.com/m/b\"\n\n" + use + ".F.Y }\n",
		"other/o.go": "package other\n\nimport \"example.com/m/b\"\n\n" + use + " }\n",
	})
	commitAll(t)
	put(t, map[string]string{"b/b.go": "package b\n\ntype T struct{ F X }\n\nfunc New() T { return T{} }\n"})
	const user = "use/u.go:5 golyze/typecheck\n"
	for range 2 { // the second time from the cache
		wantSinceHead(t, 1, "b/b.go:3 golyze/typecheck\n"+user+"2 new since HEAD (1 existing not shown)\n")
		wantSinceHead(t, 1, user+"1 new since HEAD (0 existing not shown)\n", "./use")
		wantSinceHead(t, 1, user+"1 new since HEAD (0 existing not shown)\n", "use/u.go")
		wantSinceHead(t, 0, "0 new since HEAD (0 existing not shown)\n", "./other")
	}
}

// Once the type is back, neither the state before the change nor the one
// after it may still lack it. That b has a test makes use import a b that is
// not linted.
func TestRunChangedMissingTypeBack(t *testing.T) {
	changedRepo(t)
	put(t, map[string]string{
		"b/b.go":      "package b\n\nimport \"example.com/m/a\"\n\ntype T struct{ F a.X }\n\nfunc New() T { return T{} }\n",
		"b/b_test.go": "package b\n\nimport \"testing\"\n\nfunc TestNew(t *testing.T) { t.Log(New()) }\n",
		"use/u.go":    "package use\n\nimport \"example.com/m/b\"\n\nfunc F() { _ = b.New().F.Y }\n",
	})
	commitAll(t)
	const missing = "b/b.go:3 golyze/typecheck\nuse/u.go:5 golyze/typecheck\n"
	const none = "0 new since HEAD (0 existing not shown)\n"
	run("run", "./b", "./use")
	a := map[string]string{"a/a.go": "package a\n\ntype X struct{ Y int }\n"}
	put(t, a)
	wantSinceHead(t, 0, none, "./b", "./use")
	commitAll(t)
	put(t, map[string]string{"use/more.go": "package use\n"})
	wantSinceHead(t, 0, none, "./b", "./use")
	if err := os.Remove("a/a.go"); err != nil {
		t.Fatal(err)
	}
	wantSinceHead(t, 1, missing+"2 new since HEAD (0 existing not shown)\n", "./b", "./use")
	put(t, a)
	wantSinceHead(t, 0, none, "./b", "./use")
}

// The directory is named through a link, and git and the tree of the reference
// name it without one.
func TestRunChangedThroughASymbolicLink(t *testing.T) {
	changedRepo(t)
	put(t, map[string]string{"bad/b.go": "package bad\n\nvar X = = 1\n"})
	commitAll(t)
	put(t, map[string]string{"bad/b.go": "package bad\n\nvar X = = 2\n"})
	top, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(top, link); err != nil {
		t.Skip(err)
	}
	const none = "0 new since HEAD (1 existing not shown)\n"
	t.Chdir(link)
	wantSinceHead(t, 0, "not compared: bad (does not type-check at HEAD)\n"+none, "./bad")
	t.Chdir("bad")
	wantSinceHead(t, 0, "not compared: . (does not type-check at HEAD)\n"+none, ".")
}

func TestRunChangedWhereTheReferenceHasNoDirectory(t *testing.T) {
	changedRepo(t)
	target := t.TempDir()
	if err := os.Symlink(target, "link"); err != nil {
		t.Skip(err)
	}
	put(t, map[string]string{"file": "x\n"})
	commitAll(t)
	for _, name := range []string{"link", "file"} {
		if err := os.Remove(name); err != nil {
			t.Fatal(err)
		}
		put(t, map[string]string{name + "/sub/s.go": "package sub" + badF})
	}
	top, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"link", "file"} {
		t.Chdir(filepath.Join(top, name, "sub"))
		wantSinceHead(t, 1, "s.go:5 govet/unusedresult\n1 new since HEAD (0 existing not shown)\n", ".")
	}
	if left, err := os.ReadDir(target); err != nil || len(left) > 0 {
		t.Errorf("written outside the copy: %v, %v", left, err)
	}
}

// Modules outside the repository can contain each other and the repository.
func TestRunChangedWithNestedModulesOutsideTheRepository(t *testing.T) {
	changedRepo(t)
	const e = "\n\n// Deprecated: gone.\nfunc E() {}\n"
	put(t, map[string]string{
		".golyze.yaml": callerRules,
		"../go.mod":    "module example.com/up\n\ngo 1.25\n", "../up.go": "package up" + e,
		"../go.work":      "go 1.25\n\nuse (\n\t.\n\t./work\n)\n",
		"../ext/go.mod":   "module example.com/ext\n\ngo 1.25\n",
		"../ext/e.go":     "package ext" + e,
		"../ext/s/go.mod": "module example.com/ext/s\n\ngo 1.25\n",
		"../ext/s/s.go":   "package s" + e,
		"go.mod": "module example.com/m\n\ngo 1.25\n\nrequire (\n\texample.com/ext v0.0.0\n\texample.com/ext/s v0.0.0\n)\n\n" +
			"replace (\n\texample.com/ext/s => ../ext/s\n\texample.com/ext => ../ext\n)\n",
		"app/ext.go": `package app

import (
	"example.com/ext"
	"example.com/ext/s"
	"example.com/up"
)

func E() {
	ext.E()
	s.E()
	up.E()
}
`,
	})
	commitAll(t)
	wantSinceHead(t, 0, "0 new since HEAD (4 existing not shown)\n")
}

func TestRunChangedWithAnIgnoredWorkspace(t *testing.T) {
	changedRepo(t)
	put(t, map[string]string{
		".gitignore": "*.gen.go\ngo.work\n",
		"go.work":    "go 1.25\n\nuse (\n\t.\n\t./b\n\t./new\n)\n",
		"b/go.mod":   "module example.com/b\n\ngo 1.25\n",
		"b/b.go":     "package b" + badF,
	})
	commitAll(t)
	put(t, map[string]string{"new/go.mod": "module example.com/new\n\ngo 1.25\n", "new/n.go": "package new" + badF})
	wantSinceHead(t, 0, "0 new since HEAD (1 existing not shown)\n")
	b, err := filepath.Abs("b")
	if err != nil {
		t.Fatal(err)
	}
	wantSinceHead(t, 0, "0 new since HEAD (1 existing not shown)\n", "./b")
	wantSinceHead(t, 0, "0 new since HEAD (1 existing not shown)\n", b+"/...")
	t.Chdir("new")
	wantSinceHead(t, 1, "n.go:5 govet/unusedresult\n1 new since HEAD (0 existing not shown)\n")
}

// The vendor directory holds what the current code imports, which is less
// than the code before the change needs, whether or not the go.mod changed.
func TestRunChangedWithAnIgnoredVendorDirectory(t *testing.T) {
	changedRepo(t)
	put(t, map[string]string{
		".gitignore": "*.gen.go\nvendor\n",
		"ext/go.mod": "module example.com/ext\n\ngo 1.25\n",
		"ext/e.go":   "package ext\n",
		"ext/p/p.go": "package p\n\nfunc P() {}\n",
		"app/ext.go": "package app\n\nimport _ \"example.com/ext\"\n",
		"app/bad.go": "package app" + badF,
		"app/p.go":   "package app\n\nimport \"example.com/ext/p\"\n\nfunc UseP() { p.P() }\n",
	})
	vendor := func(version string, packages ...string) {
		t.Helper()
		if err := os.RemoveAll("vendor"); err != nil {
			t.Fatal(err)
		}
		put(t, map[string]string{
			"go.mod":                      "module example.com/m\n\ngo 1.25\n\nrequire example.com/ext " + version + "\n\nreplace example.com/ext => ./ext\n",
			"vendor/modules.txt":          "# example.com/ext " + version + " => ./ext\n## explicit; go 1.25\n" + strings.Join(packages, "\n") + "\n# example.com/ext => ./ext\n",
			"vendor/example.com/ext/e.go": "package ext\n",
		})
	}
	vendor("v1.0.0", "example.com/ext", "example.com/ext/p")
	put(t, map[string]string{"vendor/example.com/ext/p/p.go": "package p\n\nfunc P() {}\n"})
	commitAll(t)
	const none = "0 new since HEAD (2 existing not shown)\n"
	wantSinceHead(t, 0, none)
	if err := os.Remove("app/p.go"); err != nil {
		t.Fatal(err)
	}
	vendor("v1.0.0", "example.com/ext")
	wantSinceHead(t, 0, none)
	vendor("v1.1.0", "example.com/ext")
	wantSinceHead(t, 0, none)
	t.Setenv("GOFLAGS", "-mod=vendor")
	wantSinceHead(t, 0, none)
}

// golyze lints no vendored package, whatever the build, so no other build ends the line
// for a file that this one leaves out. The same holds for testdata that code imports.
func TestRunChangedSaysNothingOfCodeThatNoBuildLints(t *testing.T) {
	const left, none, comment = " (excluded by its build constraints)\n", "0 new since HEAD (0 existing not shown)\n", "\n//golyze:ignore govet/printf because\nfunc g() {}\n"
	for _, work := range []bool{false, true} {
		t.Run(fmt.Sprintf("go.work %t", work), func(t *testing.T) {
			changedRepo(t)
			const ext = " => ./ext\n"
			files := map[string]string{
				"go.mod":     "module example.com/m\n\ngo 1.27\n\nrequire example.com/ext v1.0.0\n\nreplace example.com/ext" + ext,
				"ext/go.mod": "module example.com/ext\n\ngo 1.27\n",
				"app/ext.go": "package app\n\nimport (\n\t_ \"example.com/ext\"\n\t_ \"example.com/m/testdata/h\"\n)\n",
				"cmd/a.go":   "package cmd\n", "testdata/h/h.go": "package h\n", "sub/vendor/y/y.go": "package y\n",
				"vendor/modules.txt":          "# example.com/ext v1.0.0" + ext + "## explicit; go 1.27\nexample.com/ext\n# example.com/ext" + ext,
				"vendor/example.com/ext/e.go": "package ext\n",
			}
			if work {
				files["go.work"] = "go 1.27\n\nuse .\n"
				files["vendor/modules.txt"] = "## workspace\n" + files["vendor/modules.txt"]
			}
			put(t, files)
			commitAll(t)
			put(t, map[string]string{
				"vendor/example.com/ext/e.go": "package ext\n" + comment, "vendor/example.com/ext/e_plan9.go": "package ext\n",
				"testdata/h/h.go": "package h\n" + comment, "testdata/h/h_plan9.go": "package h\n", "sub/vendor/y/y_plan9.go": "package y\n",
			})
			const one = "0 new since HEAD (1 existing not shown)\n" // that of changedRepo
			wantSinceHead(t, 0, one)
			put(t, map[string]string{"cmd/a_plan9.go": "package cmd\n"})
			wantSinceHead(t, 0, "not checked: cmd/a_plan9.go"+left+one)
			// As targets, they are linted.
			for _, target := range []string{"./vendor/example.com/ext", "example.com/ext"} {
				wantSinceHead(t, 0, "new suppression: vendor/example.com/ext/e.go:3: //golyze:ignore govet/printf because\nnot checked: vendor/example.com/ext/e_plan9.go"+left+none, target)
			}
			wantSinceHead(t, 0, "new suppression: testdata/h/h.go:3: //golyze:ignore govet/printf because\nnot checked: testdata/h/h_plan9.go"+left+none, "./testdata/...")
			wantSinceHead(t, 0, "not checked: sub/vendor/y/y_plan9.go"+left+none, "./sub/vendor/y")
		})
	}
}

func TestRunChangedFollowsAMovedModule(t *testing.T) {
	for _, work := range []string{"", "go 1.25\n\nuse ./new\n", "go 1.25\n\nuse (\n\t.\n\t./new\n)\n"} {
		t.Run(work, func(t *testing.T) {
			changedRepo(t)
			put(t, map[string]string{
				".gitignore":       "*.gen.go\ngo.work\n",
				"old/go.mod":       "module example.com/mod\n\ngo 1.25\n",
				"old/p/p.go":       "package p\n\nvar V_1 = 1" + "\n",
				"old/.golyze.yaml": "overrides:\n  - files: [\"p/**\"]\n    rules:\n      staticcheck/ST1003: error\n",
			})
			commitAll(t)
			git(t, "mv", "old", "new")
			if work != "" {
				put(t, map[string]string{"go.work": work})
			}
			t.Chdir("new/p")
			wantSinceHead(t, 0, "0 new since HEAD (1 existing not shown)\n")
		})
	}
}

func TestRunChangedWithTheCacheInTheRepository(t *testing.T) {
	changedRepo(t)
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("GOLYZE_CACHE", filepath.Join(dir, "cache"))
	put(t, map[string]string{"lib/lib.go": oldViolation + strings.Repeat("// more\n", 20)})
	commitAll(t)
	const none = "0 new since HEAD (1 existing not shown)\n"
	wantSinceHead(t, 0, none)
	if err := os.Remove("lib/lib.go"); err != nil {
		t.Fatal(err)
	}
	put(t, map[string]string{"lib/moved.go": strings.Replace(oldViolation, `"a"`, `"b"`, 1) + strings.Repeat("// more\n", 20)})
	wantSinceHead(t, 0, none)
}

func TestRunChangedOutsideTheRepositoryOfTheModule(t *testing.T) {
	changedRepo(t)
	put(t, map[string]string{"../go.mod": "module example.com/up\n\ngo 1.25\n"})
	if err := os.Remove("go.mod"); err != nil {
		t.Fatal(err)
	}
	code, stdout, stderr := run("run", "--new")
	if code != 2 || stdout != "" || !strings.Contains(stderr, "outside the git repository") {
		t.Errorf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
}

func TestRunChangedWithAnIgnoredModFile(t *testing.T) {
	changedRepo(t)
	put(t, map[string]string{".gitignore": "*.gen.go\nlocal.*\n", "local.mod": "module example.com/m\n\ngo 1.25\n"})
	commitAll(t)
	t.Setenv("GOFLAGS", "-modfile=local.mod")
	wantSinceHead(t, 0, "0 new since HEAD (1 existing not shown)\n")
}

// A finding outside the checkout must not stand for a new one inside it.
func TestRunChangedInASparseCheckout(t *testing.T) {
	changedRepo(t)
	put(t, map[string]string{"out/o.go": "package out" + badF})
	commitAll(t)
	git(t, "sparse-checkout", "set", "--cone", "lib", "app")
	put(t, map[string]string{"lib/new.go": "package lib" + badF})
	wantSinceHead(t, 1, "lib/new.go:5 govet/unusedresult\n1 new since HEAD (1 existing not shown)\n")
}

// The ignored files that a package needs move with it, and are looked for
// where the package was.
func TestRunChangedMovesGeneratedFilesBack(t *testing.T) {
	changedRepo(t)
	put(t, map[string]string{
		"app/bad.go":     "package app" + badF,
		"mod/go.mod":     "module example.com/mod\n\ngo 1.25\n",
		"mod/p/p.go":     "package p" + badF + "\nfunc G() { generated() }\n",
		"mod/p/x.gen.go": "package p\n\nfunc generated() {}\n",
	})
	commitAll(t)
	for _, names := range [][2]string{{"app", "svc"}, {"mod", "moved"}} {
		if err := os.Rename(names[0], names[1]); err != nil {
			t.Fatal(err)
		}
	}
	put(t, map[string]string{"svc/sub/README": "", "svc/x.gen.go": "package app\n\nfunc generated() {}\n"})
	const none = "0 new since HEAD (2 existing not shown)\n"
	wantSinceHead(t, 0, none)
	// The package has a new name too, also in what is generated again.
	for _, name := range []string{"app.go", "bad.go", "x.gen.go"} {
		b, err := os.ReadFile(filepath.Join("svc", name))
		if err != nil {
			t.Fatal(err)
		}
		put(t, map[string]string{"svc/" + name: strings.Replace(string(b), "package app", "package svc", 1)})
	}
	wantSinceHead(t, 0, none)
	t.Chdir("moved")
	wantSinceHead(t, 0, "0 new since HEAD (1 existing not shown)\n")
}

func TestRunChangedWithAWorkspaceOfNewModules(t *testing.T) {
	changedRepo(t)
	git(t, "rm", "-q", "go.mod")
	put(t, map[string]string{".gitignore": "*.gen.go\ngo.work\n"})
	commitAll(t)
	put(t, map[string]string{"go.work": "go 1.25\n\nuse ./new\n", "new/go.mod": "module example.com/new\n\ngo 1.25\n", "new/n.go": "package new" + badF})
	top, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for _, gowork := range []string{"", filepath.Join(top, "go.work")} {
		t.Setenv("GOWORK", gowork)
		t.Chdir(filepath.Join(top, "new"))
		wantSinceHead(t, 1, "n.go:5 govet/unusedresult\n1 new since HEAD (0 existing not shown)\n")
	}
}

// A run in the middle of a move leaves copies at the new place.
func TestRunChangedDuringAMove(t *testing.T) {
	changedRepo(t)
	put(t, map[string]string{"app/bad.go": "package app" + badF, "svc/README": ""})
	commitAll(t)
	for _, name := range []string{"app.go", "bad.go", "x.gen.go"} {
		b, err := os.ReadFile(filepath.Join("app", name))
		if err != nil {
			t.Fatal(err)
		}
		put(t, map[string]string{"svc/" + name: string(b)})
	}
	if code, stdout, stderr := run("run", "--new=HEAD"); code != 1 {
		t.Errorf("a copied package: exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	if err := os.RemoveAll("app"); err != nil {
		t.Fatal(err)
	}
	wantSinceHead(t, 0, "0 new since HEAD (2 existing not shown)\n")
}

func TestRunChangedMovesAnIgnoredWorkspaceBack(t *testing.T) {
	changedRepo(t)
	put(t, map[string]string{
		".gitignore":  "*.gen.go\ngo.work\n",
		"mod/go.mod":  "module example.com/mod\n\ngo 1.25\n",
		"mod/m.go":    "package mod" + badF,
		"libs/go.mod": "module example.com/libs\n\ngo 1.25\n",
	})
	commitAll(t)
	if err := os.MkdirAll("services", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename("mod", "services/mod"); err != nil {
		t.Fatal(err)
	}
	put(t, map[string]string{"services/mod/go.work": "go 1.25\n\nuse (\n\t.\n\t../../libs\n)\n"})
	t.Chdir("services/mod")
	wantSinceHead(t, 0, "0 new since HEAD (1 existing not shown)\n")
}

// The directory of a workspace need not be a module.
func TestRunChangedAboveTheModulesOfAWorkspace(t *testing.T) {
	changedRepo(t)
	git(t, "rm", "-qr", "go.mod", "app", "lib")
	put(t, map[string]string{
		"go.work":       "go 1.25\n\nuse (\n\t./a\n\t./b\n\t./.tools\n\t./none\n)\n",
		".tools/go.mod": "module example.com/tools\n\ngo 1.25\n", ".tools/t.go": "package tools\n",
		"none/go.mod": "module example.com/none\n\ngo 1.25\n", "none/n.go": "//go:build never\n\npackage none\n",
		".golyze.yaml": dropped,
		"a/go.mod":     "module example.com/a\n\ngo 1.25\n", "a/a.go": "package a" + badF,
		"b/go.mod": "module example.com/b\n\ngo 1.25\n", "b/b.go": "package b" + badF + "\nfunc Moved() { errors.New(\"m\") }\n",
	})
	commitAll(t)
	put(t, map[string]string{
		"a/n.go": "package a\n\nimport \"errors\"\n\nfunc Moved() { errors.New(\"m\") }\n\nfunc G() { errors.New(\"new\") }\n",
		"b/b.go": "package b" + badF,
	})
	const one = "a/n.go:7 govet/unusedresult\n"
	wantSinceHead(t, 1, one+"1 new since HEAD (2 existing not shown)\n", "./a/...")
	wantSinceHead(t, 1, one+"1 new since HEAD (3 existing not shown)\n", "./a", "./b")
	wantSinceHead(t, 0, "0 new since HEAD (1 existing not shown)\n", "b/b.go")
	git(t, "mv", "b", "c")
	put(t, map[string]string{"go.work": "go 1.25\n\nuse (\n\t./a\n\t./c\n)\n"})
	wantSinceHead(t, 0, "0 new since HEAD (1 existing not shown)\n", "./c/...")
	wantSinceHead(t, 1, one+"1 new since HEAD (3 existing not shown)\n")
	put(t, map[string]string{"new/go.mod": "module example.com/new\n\ngo 1.25\n", "new/n.go": "package new" + badF, "only.work": "go 1.25\n\nuse ./new\n", ".gitignore": "*.work\n"})
	top, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("GOWORK", filepath.Join(top, "only.work"))
	wantSinceHead(t, 1, "new/n.go:5 govet/unusedresult\n1 new since HEAD (0 existing not shown)\n", "./new")
}

func TestRunChangedAddsTheWorkspace(t *testing.T) {
	changedRepo(t)
	git(t, "rm", "-qr", "go.mod", "app", "lib")
	put(t, map[string]string{"a/go.mod": "module example.com/a\n\ngo 1.25\n", "a/a.go": "package a" + badF})
	commitAll(t)
	put(t, map[string]string{"go.work": "go 1.25\n\nuse ./a\n", "go.work.sum": "", "other.work": "go 1.25\n\nuse ./a\n"})
	wantSinceHead(t, 0, "0 new since HEAD (1 existing not shown)\n", "./a")
	other, err := filepath.Abs("other.work")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("GOWORK", other)
	wantSinceHead(t, 0, "0 new since HEAD (1 existing not shown)\n", "./a")
}

// The workspace stays where it is when a package moves to or from its
// directory.
func TestRunChangedMovesAPackageToTheTop(t *testing.T) {
	for _, work := range []string{"go.work", "other.work"} {
		t.Run(work, func(t *testing.T) { movePackageToTheTop(t, work) })
	}
}

func movePackageToTheTop(t *testing.T, work string) {
	changedRepo(t)
	if work != "go.work" {
		dir, err := os.Getwd()
		if err != nil {
			t.Fatal(err)
		}
		t.Setenv("GOWORK", filepath.Join(dir, work))
	}
	put(t, map[string]string{
		".golyze.yaml":   callerRules,
		".gitignore":     "*.gen.go\n*.work\n",
		work:             "go 1.25\n\nuse (\n\t.\n\t./b\n)\n",
		"b/go.mod":       "module example.com/b\n\ngo 1.25\n",
		"b/b.go":         "package b\n\n// Deprecated: gone.\nfunc B() {}\n",
		"app/b.go":       "package app\n\nimport \"example.com/b\"\n\nfunc B() { b.B() }\n",
		"cmd/m/main.go":  "package main" + badF + "\nfunc main() { generated() }\n",
		"cmd/m/m.gen.go": "package main\n\nfunc generated() {}\n",
	})
	commitAll(t)
	for _, name := range []string{"main.go", "m.gen.go"} {
		if err := os.Rename(filepath.Join("cmd", "m", name), name); err != nil {
			t.Fatal(err)
		}
	}
	wantSinceHead(t, 0, "0 new since HEAD (3 existing not shown)\n")
}

func TestRunChangedRenamesAPackageInPlace(t *testing.T) {
	changedRepo(t)
	put(t, map[string]string{"app/bad.go": "package app" + badF})
	commitAll(t)
	// A run when only the generated file has the new name must leave no copy
	// that the next one trusts.
	for i, name := range []string{"app/x.gen.go", "app/app.go", "app/bad.go"} {
		if i == 1 {
			run("run", "--new=HEAD")
		}
		b, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		put(t, map[string]string{name: strings.Replace(string(b), "package app", "package svc", 1)})
	}
	wantSinceHead(t, 0, "0 new since HEAD (2 existing not shown)\n")
}

// A file that joins a package says nothing about the name of the package.
func TestRunChangedAddsFilesToAPackage(t *testing.T) {
	changedRepo(t)
	const extra = "package lib\n\nfunc Extra() {}\n"
	put(t, map[string]string{
		"app/bad.go":   "package app" + badF,
		"lib/extra.go": extra,
		"app/gen.go":   "//go:build ignore\n\npackage main\n\nfunc main() {}\n",
	})
	commitAll(t)
	put(t, map[string]string{"app/gen.go": "package app\n\nfunc Gen() {}\n"})
	wantSinceHead(t, 0, "0 new since HEAD (2 existing not shown)\n")
	git(t, "checkout", "-q", ".")
	if err := os.Remove("lib/extra.go"); err != nil {
		t.Fatal(err)
	}
	put(t, map[string]string{"app/extra.go": strings.Replace(extra, "package lib", "package app", 1)})
	wantSinceHead(t, 0, "0 new since HEAD (2 existing not shown)\n")
}

// As ent has it: git has a generator and little else of the package.
func TestRunChangedKeepsGeneratedPackages(t *testing.T) {
	changedRepo(t)
	put(t, map[string]string{
		".golyze.yaml":    callerRules,
		".gitignore":      "*.gen.go\n",
		"ent/entc.go":     "//go:build ignore\n\npackage main\n\nfunc main() {}\n",
		"ent/generate.go": "package ent\n",
		"ent/a.gen.go":    "package ent\n\n// Deprecated: gone.\nfunc E() {}\n",
		"data/gen.go":     "//go:build ignore\n\npackage main\n\nfunc main() {}\n",
		"data/a.gen.go":   "package data\n\n// Deprecated: gone.\nfunc D() {}\n",
		"app/use.go":      "package app\n\nimport (\n\t\"example.com/m/data\"\n\t\"example.com/m/ent\"\n)\n\nfunc Use() {\n\tent.E()\n\tdata.D()\n}\n",
	})
	commitAll(t)
	put(t, map[string]string{"ent/generate.go": "package ent\n\n// changed\n", "data/gen.go": "//go:build ignore\n\n// changed\n\npackage main\n\nfunc main() {}\n"})
	wantSinceHead(t, 0, "not checked: data/gen.go (excluded by its build constraints)\n0 new since HEAD (3 existing not shown)\n")
}

func TestRunChangedAfterAllCodeLeftAModule(t *testing.T) {
	changedRepo(t)
	git(t, "rm", "-qr", "go.mod", "app", "lib")
	put(t, map[string]string{
		"go.work":  "go 1.25\n\nuse (\n\t./a\n\t./b\n)\n",
		"a/go.mod": "module example.com/a\n\ngo 1.25\n", "a/a.go": "package a\n",
		"b/go.mod": "module example.com/b\n\ngo 1.25\n", "b/p/p.go": "package p" + badF,
	})
	commitAll(t)
	if err := os.Rename("b/p", "a/p"); err != nil {
		t.Fatal(err)
	}
	wantSinceHead(t, 0, "0 new since HEAD (1 existing not shown)\n", "./a/...")
}

// With a module of its own, a run can still name packages of another one.
func TestRunChangedInAnotherModuleOfTheWorkspace(t *testing.T) {
	changedRepo(t)
	put(t, map[string]string{"b/go.mod": "module example.com/b\n\ngo 1.25\n", "b/b.go": "package b" + badF})
	commitAll(t)
	put(t, map[string]string{"go.work": "go 1.25\n\nuse (\n\t.\n\t./b\n)\n"})
	wantSinceHead(t, 0, "0 new since HEAD (1 existing not shown)\n", "./b/...")
	if err := os.Rename("b", "c"); err != nil {
		t.Fatal(err)
	}
	// Too short for git to see a rename in it.
	put(t, map[string]string{"go.work": "go 1.25\n\nuse (\n\t.\n\t./c\n)\n", "c/go.mod": "module example.com/c\n\ngo 1.25\n"})
	wantSinceHead(t, 0, "0 new since HEAD (1 existing not shown)\n", "./c/...")
}

// Everything that an ignored go.work names moves with it, or away from it.
func TestRunChangedMovesAWorkspace(t *testing.T) {
	changedRepo(t)
	put(t, map[string]string{
		".gitignore":      "go.work\n*.gen.go\n",
		"ws/go.work":      "go 1.25\n\nuse ./a\n\nreplace example.com/x => ./x\n",
		"ws/.golyze.yaml": callerRules,
		"ws/a/go.mod":     "module example.com/a\n\ngo 1.25\n\nrequire example.com/x v0.0.0\n",
		"ws/a/a.go":       "package a\n\nimport \"example.com/x\"\n\nfunc A() { x.E() }\n",
		"ws/x/go.mod":     "module example.com/x\n\ngo 1.25\n",
		"ws/x/x.go":       "package x\n\n// Deprecated: gone.\nfunc E() {}\n",
	})
	commitAll(t)
	if err := os.MkdirAll("ws/libs", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename("ws/x", "ws/libs/x"); err != nil {
		t.Fatal(err)
	}
	put(t, map[string]string{"ws/go.work": "go 1.25\n\nuse ./a\n\nreplace example.com/x => ./libs/x\n"})
	top, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	const none = "0 new since HEAD (1 existing not shown)\n"
	t.Chdir("ws")
	wantSinceHead(t, 0, none, "./a/...")
	t.Chdir("..")
	if err := os.Rename("ws", "srv"); err != nil {
		t.Fatal(err)
	}
	t.Chdir("srv")
	wantSinceHead(t, 0, none, "./a/...")
	t.Chdir("a")
	wantSinceHead(t, 0, none)
	t.Setenv("GOWORK", filepath.Join(top, "srv", "go.work"))
	wantSinceHead(t, 0, none)
}

// An ignored go.work can replace one version of a module and, by an absolute path, all
// others. Each replacement stays what it is in the old code.
func TestRunChangedWithAnAbsoluteReplaceBesideOneOfAVersion(t *testing.T) {
	const (
		mod    = "module example.com/x\n\ngo 1.25\n"
		plain  = "package x\n\nfunc E() {}\n"
		marked = "package x\n\n// Deprecated: gone.\nfunc E() {}\n"
		caller = "package m\n\nimport \"example.com/x\"\n\nfunc A() { x.E() }\n"
	)
	for name, test := range map[string]struct {
		one, all string // the code of the replacements before
		after    map[string]string
		code     int
		want     string
	}{
		"a new finding": {
			one: plain, all: marked,
			after: map[string]string{"one/x.go": marked},
			code:  1,
			want: "a.go:5:12: SA1019: example.com/x.E is deprecated: gone. (staticcheck/SA1019)\n" +
				"1 finding is in code that this change did not edit (a.go:5): fix it if you can; to accept it as an existing finding instead, run this and commit the files that it changes: golyze baseline update\n1 new since HEAD (0 existing not shown)\n",
		},
		"an old finding": {
			one: marked, all: plain,
			after: map[string]string{"a.go": caller + "\nfunc B() {}\n"},
			want:  "0 new since HEAD (1 existing not shown)\n",
		},
	} {
		t.Run(name, func(t *testing.T) {
			initGit(t, map[string]string{
				".gitignore": "go.work\n", ".golyze.yaml": callerRules,
				"go.mod": "module example.com/m\n\ngo 1.25\n\nrequire example.com/x v1.0.0\n", "a.go": caller,
				"one/go.mod": mod, "one/x.go": test.one, "all/go.mod": mod, "all/x.go": test.all,
			})
			dir, err := os.Getwd()
			if err != nil {
				t.Fatal(err)
			}
			put(t, map[string]string{"go.work": "go 1.25\n\nuse .\n\nreplace (\n\texample.com/x v1.0.0 => ./one\n\texample.com/x => " + filepath.ToSlash(dir) + "/all\n)\n"})
			commitAll(t)
			put(t, test.after)
			wantSinceHead(t, test.code, test.want)
		})
	}
}

func TestRunChangedFromAModuleWithoutPackages(t *testing.T) {
	changedRepo(t)
	git(t, "rm", "-qr", "app", "lib")
	put(t, map[string]string{
		"go.work":  "go 1.25\n\nuse (\n\t.\n\t./b\n)\n",
		"b/go.mod": "module example.com/b\n\ngo 1.25\n", "b/b.go": "package b" + badF,
	})
	commitAll(t)
	wantSinceHead(t, 0, "0 new since HEAD (1 existing not shown)\n", "./b/...")
}

// In a module without packages, targets such as work still reach the others.
func TestWorkspaceTargetsFromAModuleWithoutPackages(t *testing.T) {
	initGit(t, map[string]string{
		".golyze.yaml": "rules:\n  govet/unusedresult: error\n", "go.mod": goMod, "go.work": workspaceOf(".", "./b", "./tools"),
		"b/go.mod": "module example.com/b\n\ngo 1.27\n", "b/b.go": "package b" + badF,
		"tools/go.mod": "module example.com/tools\n\ngo 1.27\n", "tools/t.go": "//go:build tools\n\npackage tools\n",
	})
	commitAll(t)
	for _, dir := range []string{".", "tools"} {
		t.Run(dir, func(t *testing.T) {
			t.Chdir(dir)
			for _, target := range []string{"work", "example.com/b/..."} {
				wantSinceHead(t, 0, "0 new since HEAD (1 existing not shown)\n", target)
				if code, stdout, stderr := run("baseline", target); code != 0 || stdout != "no recorded violations\n" {
					t.Errorf("golyze baseline %s: exit %d\n%s%s", target, code, stdout, stderr)
				}
			}
			for _, args := range [][]string{{"run", "--new=HEAD"}, {"run", "--new=HEAD", "./..."}, {"baseline"}, {"baseline", "update"}, {"baseline", "update", "./..."}} {
				if code, _, stderr := run(args...); code != 2 || !strings.Contains(stderr, "./... matches no packages") {
					t.Errorf("golyze %s: exit %d\n%s", strings.Join(args, " "), code, stderr)
				}
			}
		})
	}
	if code, stdout, stderr := run("baseline", "update", "work"); code != 0 || !strings.Contains(stdout, "govet/unusedresult: 1 more in b\n") {
		t.Errorf("golyze baseline update work: exit %d\n%s%s", code, stdout, stderr)
	}
	wantRun(t, "after the update", 0, "0 findings (1 in the baseline not shown)\n", "work")
	if code, stdout, _ := run("baseline", "work"); code != 0 || !strings.Contains(stdout, "govet/unusedresult") {
		t.Errorf("golyze baseline work: exit %d\n%s", code, stdout)
	}

	put(t, map[string]string{"b/new.go": "package b\n\nimport \"errors\"\n\nfunc New() { errors.New(\"y\") }\n"})
	if code, stdout, stderr := run("run", "--new=HEAD", "work"); code != 1 || !strings.Contains(stdout, "b/new.go:5") || strings.Contains(stdout, "b/b.go") {
		t.Errorf("a new finding: exit %d\n%s%s", code, stdout, stderr)
	}
}

// The state before the change has the packages that the module lost with it.
func TestWorkspaceTargetsFromAModuleThatLostItsPackages(t *testing.T) {
	initGit(t, map[string]string{
		".golyze.yaml": "rules:\n  govet/unusedresult: error\n", "go.mod": goMod, "go.work": workspaceOf(".", "./b"), "p/p.go": "package p" + badF,
		"b/go.mod": "module example.com/b\n\ngo 1.27\n", "b/b.go": "package b\n",
	})
	commitAll(t)
	if err := os.Rename("p", "b/p"); err != nil {
		t.Fatal(err)
	}
	wantSinceHead(t, 0, "0 new since HEAD (1 existing not shown)\n", "work")
}

func TestRunChangedNamesAnotherModuleAfterAMove(t *testing.T) {
	changedRepo(t)
	git(t, "rm", "-qr", "go.mod", "app", "lib")
	put(t, map[string]string{
		".gitignore": "*.gen.go\ngo.work\n",
		// What is left of app has an unused function.
		".golyze.yaml": "rules:\n  govet/unusedresult: error\n  unused/unused-object: error\n",
		"back/go.mod":  "module example.com/back\n\ngo 1.25\n", "back/p.go": "package back" + badF,
		"b/go.mod": "module example.com/b\n\ngo 1.25\n", "b/b.go": "package b" + badF,
	})
	commitAll(t)
	for _, name := range []string{"go.mod", "p.go"} {
		if err := os.Rename(filepath.Join("back", name), name); err != nil {
			t.Fatal(err)
		}
	}
	put(t, map[string]string{"go.work": "go 1.25\n\nuse (\n\t.\n\t./b\n)\n"})
	const one = "0 new since HEAD (1 existing not shown)\n"
	const two = "not compared: app/x.gen.go (git ignores it, by the pattern *.gen.go in .gitignore:1, so its 1 finding can be new): see golyze run app/x.gen.go\n" + one
	wantSinceHead(t, 0, one, "./b/...")
	wantSinceHead(t, 0, two)
	top, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("GOWORK", filepath.Join(top, "go.work"))
	wantSinceHead(t, 0, one, "./b/...")
	wantSinceHead(t, 0, two)
}

// nothingSinceHead is what a run says when no file differs from HEAD.
const nothingSinceHead = "nothing to compare: no file differs from HEAD; --new=REV compares with an earlier commit\n"

// After a push to the default branch, the merge base is the commit itself, and
// a run that passes there must not look like a check.
func TestRunNewSaysThereIsNothingToCompare(t *testing.T) {
	textFormat(t)
	changedRepo(t)
	said := func(what string, want bool) {
		t.Helper()
		_, stdout, stderr := run("run", "--new=HEAD")
		if got := strings.Contains(stdout, nothingSinceHead); got != want {
			t.Errorf("%s: said %v, want %v\n%sstderr: %s", what, got, want, stdout, stderr)
		}
	}
	// The ignored file that the repository has is no difference.
	said("a clean tree", true)
	// Only the time of a file is new.
	later := time.Now().Add(time.Hour)
	if err := os.Chtimes("lib/lib.go", later, later); err != nil {
		t.Fatal(err)
	}
	said("a touched file", true)
	// stdout is one document there.
	code, stdout, stderr := run("run", "--new=HEAD", "--format", "json")
	if code != 0 || strings.Contains(stdout, "nothing to compare") || stderr != nothingSinceHead {
		t.Errorf("json: exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	put(t, map[string]string{"notes.txt": "x\n"})
	said("a new file that is no Go file", false)
	git(t, "add", "-A")
	git(t, "commit", "-q", "-m", "notes")
	said("committed", true)
	put(t, map[string]string{"notes.txt": "y\n"})
	said("an edited file that is no Go file", false)
	git(t, "checkout", "-q", "notes.txt")
	put(t, map[string]string{"lib/lib.go": oldViolation + "\nfunc More() {}\n"})
	said("an edited Go file", false)
	git(t, "checkout", "-q", "lib/lib.go")
	removed(t, "notes.txt")
	said("a removed file", false)

	// A link is compared as a link, also one to a directory.
	git(t, "checkout", "-q", "notes.txt")
	linkTo := func(target string) {
		t.Helper()
		if err := os.Symlink(target, "there"); err != nil {
			t.Fatal(err)
		}
	}
	linkTo("lib/lib.go")
	git(t, "add", "-A")
	git(t, "commit", "-q", "-m", "link")
	said("a committed link", true)
	removed(t, "there")
	linkTo("app")
	said("a retargeted link", false)
	git(t, "checkout", "-q", "there")
}

// --new lints the whole module, where a package that the change broke reports
// its error itself. A run on targets without that package must report it at
// their import, or it would pass without having analyzed them.
func TestRunChangedSyntaxErrorOutsideTargets(t *testing.T) {
	changedRepo(t)
	const sound = "package c\n\nfunc F() {}\n"
	put(t, map[string]string{
		"a/a.go": "package a\n\nimport \"example.com/m/b\"\n\nvar F = b.F\n",
		"b/b.go": "package b\n\nimport \"example.com/m/c\"\n\nvar F = c.F\n",
		"c/c.go": sound,
	})
	commitAll(t)
	put(t, map[string]string{"c/c.go": "package c\n\nfunc F( {}\n"})
	const atA = "a/a.go:3 golyze/typecheck\n1 new since HEAD (0 existing not shown)\n"
	for _, cache := range [][]string{nil, nil, {"--no-cache"}} { // the second from the cache
		for _, tc := range []struct{ targets, want string }{
			{"./a", atA},
			{"a/a.go", atA},
			{"", "c/c.go:3 golyze/syntax\n1 new since HEAD (1 existing not shown)\n"},
			{"./a ./c", "c/c.go:3 golyze/syntax\n1 new since HEAD (0 existing not shown)\n"},
			{"./a ./b", "b/b.go:3 golyze/typecheck\n1 new since HEAD (0 existing not shown)\n"},
		} {
			wantSinceHead(t, 1, tc.want, append(slices.Clone(cache), strings.Fields(tc.targets)...)...)
		}
	}
	// An error that was there before the change is not new.
	commitAll(t)
	put(t, map[string]string{"a/more.go": "package a\n"})
	wantSinceHead(t, 0, "not compared: a (does not type-check at HEAD)\n0 new since HEAD (1 existing not shown)\n", "./a")
}

// Like TestRunChangedSyntaxErrorOutsideTargets, for what go refuses to build.
func TestRunChangedRefusedOutsideTargets(t *testing.T) {
	changedRepo(t)
	put(t, map[string]string{
		"a/a.go": "package a\n\nimport _ \"example.com/m/b\"\n",
		"b/b.go": "package b\n\nimport _ \"example.com/m/c\"\n",
		"c/c.go": "package c\n",
	})
	commitAll(t)
	put(t, map[string]string{"c/c.go": "package c\n\nimport _ \"github.com/nope/nope\"\n"})
	for range 2 { // the second from the cache
		for _, tc := range []struct{ targets, want string }{
			{"./a", "a/a.go:3 golyze/typecheck\n1 new since HEAD (0 existing not shown)\n"},
			{"", "c/c.go:3 golyze/typecheck\n1 new since HEAD (1 existing not shown)\n"},
			{"./a ./c", "c/c.go:3 golyze/typecheck\n1 new since HEAD (0 existing not shown)\n"},
			{"./a ./b", "b/b.go:3 golyze/typecheck\n1 new since HEAD (0 existing not shown)\n"},
		} {
			wantSinceHead(t, 1, tc.want, strings.Fields(tc.targets)...)
		}
	}
}

// The error in c is in a function body, which golyze reads of a target alone,
// and b has a cache entry from before.
func TestRunChangedSyntaxErrorOutsideTargetsInABody(t *testing.T) {
	changedRepo(t)
	put(t, map[string]string{
		"b/b.go": "package b\n\nimport \"example.com/m/c\"\n\nvar F = c.F\n",
		"c/c.go": "package c\n\nfunc F() {}\n",
	})
	commitAll(t)
	wantSinceHead(t, 0, "0 new since HEAD (0 existing not shown)\n", "./b")
	put(t, map[string]string{"c/c.go": "package c\n\nfunc F() { x := }\n"})
	for _, args := range [][]string{{"./b"}, {"./b"}, {"--no-cache", "./b"}} {
		wantSinceHead(t, 1, "b/b.go:3 golyze/typecheck\n1 new since HEAD (0 existing not shown)\n", args...)
	}
	// baseline update has every package as a target.
	if code, stdout, stderr := run("baseline", "update"); code != 1 || strings.Contains(stdout+stderr, "could not import") {
		t.Errorf("baseline update: exit %d\nstdout: %s\nstderr: %s", code, stdout, stderr)
	}
}

// As above with another package between the target and the one that only the
// bodies of import c, which a later wave of a cached run reads again.
func TestRunChangedSyntaxErrorThroughAnImporterInABody(t *testing.T) {
	changedRepo(t)
	put(t, map[string]string{
		"a/a.go": "package a\n\nimport \"example.com/m/b\"\n\nvar V b.T\n",
		"b/b.go": "package b\n\nimport \"example.com/m/c\"\n\ntype T int\n\nfunc G() { c.F() }\n",
		"c/c.go": "package c\n\nfunc F() {}\n",
	})
	commitAll(t)
	wantSinceHead(t, 0, "0 new since HEAD (0 existing not shown)\n", "./a")
	put(t, map[string]string{"c/c.go": "package c\n\nfunc F() { x := }\n"})
	for _, args := range [][]string{{"./a"}, {"./a"}, {"--no-cache", "./a"}} {
		wantSinceHead(t, 1, "a/a.go:3 golyze/typecheck\n1 new since HEAD (0 existing not shown)\n", args...)
	}
}
