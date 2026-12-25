package cli

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/golyze/golyze/internal/outcomes"
)

const listed = `package shop

import (
	"fmt"
	"os"
)

// List lists.
func List(p string) error {
	f, err := os.Open(p)
	if err != nil {
		return err
	}
	fmt.Sprint(f)
	return nil
}
`

const fetched = `package shop

func fetch() {}

// Fetch fetches.
func Fetch() {
}
`

// shopRepo makes a branch of the module example.com/shop the working directory,
// with files that no commit has, and gives it a state directory.
func shopRepo(t *testing.T, files map[string]string) (state string) {
	t.Helper()
	ownGit(t)
	module(t, map[string]string{
		"go.mod":      "module example.com/shop\n\ngo 1.25\n",
		"golyze.yaml": "rules:\n  govet/unusedresult: error\n  unused/unused-object: error\n",
		"shop.go":     "package shop\n",
	})
	git(t, "init", "-q", "-b", "main")
	commitAll(t)
	git(t, "switch", "-q", "-c", "feature")
	put(t, files)
	state = filepath.Join(t.TempDir(), "state")
	t.Setenv("GOLYZE_STATE", state)
	return state
}

// numbers returns those of the rule that is the only one with any, without zeros.
func numbers(t *testing.T, state string) string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(state, "example.com", "*", "outcomes.json"))
	if err != nil || len(files) != 1 {
		t.Fatalf("%q: %v", files, err)
	}
	data, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatal(err)
	}
	var all map[string]json.RawMessage
	if err := json.Unmarshal(data, &all); err != nil || len(all) != 1 {
		t.Fatalf("%v: %s", err, data)
	}
	for _, n := range all {
		return strings.Trim(regexp.MustCompile(`"[a-z-]+":(0|\[\]),?`).ReplaceAllString(string(n), ""), "{},")
	}
	return ""
}

func runNew(t *testing.T, code int, args ...string) {
	t.Helper()
	if got, stdout, stderr := printed(append([]string{"run", "--new=main"}, args...)...); got != code {
		t.Fatalf("golyze run --new=main %q: exit %d, want %d\n%s%s", args, got, code, stdout, stderr)
	}
}

func edit(t *testing.T, file, old, now string) {
	t.Helper()
	src, err := os.ReadFile(file)
	if err != nil || !strings.Contains(string(src), old) {
		t.Fatalf("%s has no %q: %v", file, old, err)
	}
	put(t, map[string]string{file: strings.Replace(string(src), old, now, 1)})
}

func TestOutcomes(t *testing.T) {
	const opened = `"new":1`
	ended := func(how string) string { return `"new":1,"` + how + `":1,"runs-until-gone":[1]` }
	change := func(old, now string) func(*testing.T) {
		return func(t *testing.T) { edit(t, "list.go", old, now) }
	}
	for name, tc := range map[string]struct {
		change func(t *testing.T)
		code   int
		want   string
	}{
		"fixed":                               {change("\tfmt.Sprint(f)", "\tif s := fmt.Sprint(f); s == \"\" {\n\t\treturn nil\n\t}"), 0, ended("fixed")},
		"function deleted":                    {func(t *testing.T) { put(t, map[string]string{"list.go": "package shop\n"}) }, 0, ended("removed")},
		"file deleted":                        {func(t *testing.T) { _ = os.Remove("list.go") }, 0, ended("removed")},
		"line deleted, which leaves f unused": {change("\tfmt.Sprint(f)\n\treturn nil", "\treturn nil\n}\n\nfunc use(f *os.File) {"), 1, opened},
		"ignored on its line":                 {change("fmt.Sprint(f)", "fmt.Sprint(f) //golyze:ignore govet/unusedresult // x"), 0, ended("suppressed")},
		"ignored above":                       {change("\tfmt.Sprint(f)", "\t//golyze:ignore govet/unusedresult // x\n\tfmt.Sprint(f)"), 0, ended("suppressed")},
		"ignored in the file":                 {change("package shop", "//golyze:ignore-file govet/unusedresult // x\n\npackage shop"), 0, ended("suppressed")},
		"rule off":                            {func(t *testing.T) { edit(t, "golyze.yaml", "result: error", "result: off") }, 0, ended("rule-changed")},
		"rule at shadow":                      {func(t *testing.T) { edit(t, "golyze.yaml", "result: error", "result: shadow") }, 0, ended("rule-changed")},
		"options changed": {func(t *testing.T) {
			edit(t, "golyze.yaml", "result: error", "result:\n    level: error\n    options: {funcs: [fmt.Errorf]}")
		}, 0, ended("rule-changed")},
		"file ignored":        {func(t *testing.T) { edit(t, "golyze.yaml", "rules:", "ignores: [list.go]\nrules:") }, 0, ended("rule-changed")},
		"line edited only":    {change("fmt.Sprint(f)", "(fmt.Sprint)(f)"), 1, opened},
		"moved below":         {change("// List lists.", "// List lists\n// all."), 1, opened},
		"function renamed":    {change("func List", "func Lists"), 1, opened},
		"file renamed":        {func(t *testing.T) { _ = os.Rename("list.go", "lists.go") }, 1, opened},
		"does not type-check": {change("fmt.Sprint(f)", "fmt.Sprin(f)"), 1, opened},
		"does not parse":      {change("fmt.Sprint(f)", "fmt.Sprint(f"), 1, opened},
		"committed":           {func(t *testing.T) { commitAll(t) }, 1, opened},
		"no longer new": {func(t *testing.T) {
			commitAll(t)
			git(t, "branch", "-f", "main", "HEAD")
		}, 0, opened},
	} {
		t.Run(name, func(t *testing.T) {
			state := shopRepo(t, map[string]string{"list.go": listed})
			runNew(t, 1)
			if got := numbers(t, state); got != opened {
				t.Fatalf("after the first run: %s", got)
			}
			tc.change(t)
			runNew(t, tc.code)
			if got := numbers(t, state); got != tc.want {
				t.Errorf("%s, want %s", got, tc.want)
			}
		})
	}
}

// What a rule of the repository detects is part of it.
func TestOutcomesOfAPatternRule(t *testing.T) {
	const rule = "message: no\nhint: other\npattern: os.Open($_)\n"
	state := shopRepo(t, map[string]string{
		"list.go": listed, "golyze.yaml": "rules:\n  local/no-open: error\n", ".golyze/rules/no-open.yaml": rule,
	})
	runNew(t, 1)
	edit(t, ".golyze/rules/no-open.yaml", "$_", `"x"`)
	runNew(t, 0)
	if got, want := numbers(t, state), `"new":1,"rule-changed":1,"runs-until-gone":[1]`; got != want {
		t.Errorf("%s, want %s", got, want)
	}
}

func TestOutcomesOfAGoRule(t *testing.T) {
	bin := goRuleModule(t, `package rules

import (
	"go/ast"

	"golang.org/x/tools/go/analysis"
)

var Analyzers = []*analysis.Analyzer{{Name: "r", Doc: "r", Run: func(pass *analysis.Pass) (any, error) {
	ast.Inspect(pass.Files[0], func(n ast.Node) bool {
		if id, ok := n.(*ast.Ident); ok && id.Name == "println" {
			pass.Reportf(id.Pos(), "found")
		}
		return true
	})
	return nil, nil
}}}
`)
	ownGit(t)
	git(t, "init", "-q", "-b", "main")
	commitAll(t)
	state := t.TempDir()
	t.Setenv("GOLYZE_STATE", state)
	run := func(code int, want string) {
		t.Helper()
		cmd := exec.Command(bin, "run", "--new=main")
		out, _ := cmd.CombinedOutput()
		if got := cmd.ProcessState.ExitCode(); got != code {
			t.Fatalf("exit %d, want %d\n%s", got, code, out)
		}
		if got := numbers(t, state); got != want {
			t.Errorf("%s, want %s", got, want)
		}
	}
	put(t, map[string]string{"main.go": "package main\n\nfunc main() {\n\tprintln(1)\n\tprintln(2)\n}\n"})
	run(1, `"new":2`)
	edit(t, "main.go", "println(1)", "print(1)")
	run(1, `"new":2,"fixed":1,"runs-until-gone":[1]`)
	edit(t, ".golyze/rules/rules.go", `"println"`, `"printed"`)
	run(0, `"new":2,"fixed":1,"rule-changed":1,"runs-until-gone":[1,2]`)
}

func TestOutcomeOfAFixOnAnotherLine(t *testing.T) {
	state := shopRepo(t, map[string]string{"fetch.go": fetched})
	edit(t, "golyze.yaml", "  govet/unusedresult: error\n", "")
	runNew(t, 1)
	runNew(t, 1)
	edit(t, "fetch.go", "func Fetch() {\n", "func Fetch() {\n\tfetch()\n")
	runNew(t, 0)
	if got, want := numbers(t, state), `"new":1,"line-unchanged":1,"runs-until-gone":[2]`; got != want {
		t.Errorf("%s, want %s", got, want)
	}
}

// One finding of a function goes while another with the same text stays.
func TestOutcomeBesideTheSameLine(t *testing.T) {
	state := shopRepo(t, map[string]string{"list.go": strings.Replace(listed, "\tfmt.Sprint(f)\n", "\tfmt.Sprint(f)\n\tprintln()\n\tfmt.Sprint(f)\n", 1)})
	runNew(t, 1)
	edit(t, "list.go", "\tfmt.Sprint(f)\n\tprintln()\n", "\tprintln()\n")
	runNew(t, 1)
	if got, want := numbers(t, state), `"new":2,"removed":1,"runs-until-gone":[1]`; got != want {
		t.Errorf("%s, want %s", got, want)
	}
}

// What a run did not look for has not ended, and stays open for the next.
func TestOutcomesOfRunsThatDoNotLook(t *testing.T) {
	const opened = `"new":1`
	const ended = `"new":1,"fixed":1,"runs-until-gone":[1]`
	fix := func(t *testing.T) { edit(t, "list.go", "fmt.Sprint(f)", "_ = fmt.Sprint(f)") }
	for name, tc := range map[string]struct {
		change     func(t *testing.T)
		args       []string
		want, then string
	}{
		"another rule, with the finding there": {func(*testing.T) {}, []string{"--rules", "unused/unused-object"}, opened, opened},
		"another path, with the finding there": {func(*testing.T) {}, []string{"./sub"}, opened, opened},
		// Such runs look for every finding of the module, and only show less.
		"another rule": {fix, []string{"--rules", "unused/unused-object"}, ended, ended},
		"another path": {fix, []string{"./sub"}, ended, ended},
		"another configuration": {func(t *testing.T) {
			put(t, map[string]string{"other.yaml": "rules:\n  unused/unused-object: error\n"})
		}, []string{"--config", "other.yaml"}, opened, opened},
		"another build": {func(t *testing.T) {
			t.Setenv("GOFLAGS", "-tags=other")
			edit(t, "list.go", "package shop", "//go:build !other\n\npackage shop")
		}, nil, opened, opened},
		"another rule, renamed": {func(t *testing.T) { edit(t, "list.go", "func List", "func Lists") }, []string{"--rules", "unused/unused-object"}, opened, opened},
		"another path, renamed": {func(t *testing.T) { edit(t, "list.go", "func List", "func Lists") }, []string{"./sub"}, opened, opened},
		"a diff":                {fix, []string{"--fix", "--diff"}, opened, ended},
		"another branch": {func(t *testing.T) {
			commitAll(t)
			git(t, "switch", "-q", "main")
		}, nil, opened, opened},
	} {
		t.Run(name, func(t *testing.T) {
			state := shopRepo(t, map[string]string{"list.go": listed, "sub/sub.go": "package sub\n"})
			runNew(t, 1)
			tc.change(t)
			runNew(t, 0, tc.args...)
			if got := numbers(t, state); got != tc.want {
				t.Errorf("%s, want %s", got, tc.want)
			}
			if err := os.Unsetenv("GOFLAGS"); err != nil {
				t.Fatal(err)
			}
			git(t, "switch", "-q", "feature")
			_, _, _ = printed("run", "--new=main", "./sub")
			if got := numbers(t, state); got != tc.then {
				t.Errorf("then %s, want %s", got, tc.then)
			}
		})
	}
}

func TestOutcomeOnAnAmendedCommit(t *testing.T) {
	state := shopRepo(t, map[string]string{"list.go": listed})
	commitAll(t)
	runNew(t, 1)
	git(t, "commit", "-q", "--amend", "-m", "other")
	edit(t, "list.go", "fmt.Sprint(f)", "_ = fmt.Sprint(f)")
	runNew(t, 0)
	if got, want := numbers(t, state), `"new":1,"fixed":1,"runs-until-gone":[1]`; got != want {
		t.Errorf("%s, want %s", got, want)
	}
}

// The branch of the work has the commit of the other one, which so has all of its
// history and none of its changes.
func TestOutcomeOfStashedWork(t *testing.T) {
	state := shopRepo(t, map[string]string{"old.go": strings.ReplaceAll(listed, "List", "Old")})
	commitAll(t)
	git(t, "branch", "-f", "main", "HEAD")
	put(t, map[string]string{"list.go": listed})
	want := func(want string) {
		t.Helper()
		if got := numbers(t, state); got != want {
			t.Errorf("%s, want %s", got, want)
		}
	}
	runNew(t, 1)
	git(t, "stash", "-q", "-u")
	git(t, "switch", "-q", "main")
	runNew(t, 0)
	want(`"new":1`)
	put(t, map[string]string{"more.go": "package shop\n\nfunc More() {}\n"}) // for a comparison
	runNew(t, 0)
	want(`"new":1`)
	_ = os.Remove("more.go")
	git(t, "switch", "-q", "feature")
	git(t, "stash", "pop", "-q")
	runNew(t, 1)
	want(`"new":1`)
	edit(t, "list.go", "fmt.Sprint(f)", "_ = fmt.Sprint(f)")
	runNew(t, 0)
	want(`"new":1,"fixed":1,"runs-until-gone":[2]`)
}

// A branch that takes the finding along has it once a run finds it there.
func TestOutcomeOnANewBranch(t *testing.T) {
	state := shopRepo(t, map[string]string{"list.go": listed})
	runNew(t, 1)
	git(t, "switch", "-q", "-c", "next")
	runNew(t, 1)
	edit(t, "list.go", "fmt.Sprint(f)", "_ = fmt.Sprint(f)")
	runNew(t, 0)
	if got, want := numbers(t, state), `"new":1,"fixed":1,"runs-until-gone":[2]`; got != want {
		t.Errorf("%s, want %s", got, want)
	}
}

// go env -w sets a build that no variable of the environment shows.
func TestOutcomeOfABuildOfTheGoCommand(t *testing.T) {
	state := shopRepo(t, map[string]string{
		"golyze.yaml": "rules:\n  govet/printf: error\n",
		"a.go":        "//go:build !other\n\npackage shop\n\nconst v = \"s\"\n",
		"b.go":        "//go:build other\n\npackage shop\n\nconst v = 1\n",
		"list.go":     "package shop\n\nimport \"fmt\"\n\nfunc A() {\n\tfmt.Printf(\"%d\", v)\n}\n",
	})
	t.Setenv("GOENV", filepath.Join(t.TempDir(), "env"))
	runNew(t, 1)
	put(t, map[string]string{os.Getenv("GOENV"): "GOFLAGS=-tags=other\n"})
	runNew(t, 0)
	if got, want := numbers(t, state), `"new":1`; got != want {
		t.Errorf("%s, want %s", got, want)
	}
}

func TestOutcomeOfARenameAfterAMerge(t *testing.T) {
	state := shopRepo(t, map[string]string{"list.go": listed})
	runNew(t, 1)
	commitAll(t)
	git(t, "branch", "-f", "main", "HEAD")
	edit(t, "list.go", "func List", "func Lists")
	runNew(t, 0)
	if got, want := numbers(t, state), `"new":1`; got != want {
		t.Errorf("%s, want %s", got, want)
	}
	edit(t, "list.go", "fmt.Sprint(f)", "_ = fmt.Sprint(f)")
	runNew(t, 0)
	if got, want := numbers(t, state), `"new":1,"fixed":1,"runs-until-gone":[1]`; got != want {
		t.Errorf("%s, want %s", got, want)
	}
}

// It can also be the function under another name.
func TestOutcomeBesideAFunctionLikeIt(t *testing.T) {
	state := shopRepo(t, map[string]string{"old.go": strings.ReplaceAll(listed, "List", "Old")})
	commitAll(t)
	git(t, "branch", "-f", "main", "HEAD")
	put(t, map[string]string{"list.go": listed})
	runNew(t, 1)
	put(t, map[string]string{"list.go": "package shop\n\nfunc Other() {}\n"})
	runNew(t, 0)
	edit(t, "old.go", "fmt.Sprint(f)", "_ = fmt.Sprint(f)")
	runNew(t, 0)
	if got, want := numbers(t, state), `"new":1,"removed":1,"runs-until-gone":[1]`; got != want {
		t.Errorf("%s, want %s", got, want)
	}
}

// Old code often has the line of a finding too.
func TestOutcomeBesideAnOldFinding(t *testing.T) {
	state := shopRepo(t, map[string]string{"old.go": "package shop\n\nimport (\n\t\"fmt\"\n\t\"os\"\n)\n\nfunc Old(f *os.File) {\n\tprintln()\n\tfmt.Sprint(f)\n}\n"})
	commitAll(t)
	git(t, "branch", "-f", "main", "HEAD")
	put(t, map[string]string{"list.go": listed})
	runNew(t, 1)
	put(t, map[string]string{"list.go": "package shop\n\nfunc Other() {}\n"})
	runNew(t, 0)
	if got, want := numbers(t, state), `"new":1,"removed":1,"runs-until-gone":[1]`; got != want {
		t.Errorf("%s, want %s", got, want)
	}
}

// A finding that a limit leaves out was not shown.
func TestOutcomesCountWhatIsShown(t *testing.T) {
	state := shopRepo(t, map[string]string{"list.go": listed, "more.go": strings.ReplaceAll(listed, "List", "More")})
	runNew(t, 1, "--max-diagnostics", "1")
	if got, want := numbers(t, state), `"new":1`; got != want {
		t.Errorf("%s, want %s", got, want)
	}
	runNew(t, 1)
	if got, want := numbers(t, state), `"new":2`; got != want {
		t.Errorf("%s, want %s", got, want)
	}
}

func TestOutcomesAreOnlyOfNew(t *testing.T) {
	state := shopRepo(t, map[string]string{"list.go": listed})
	for _, args := range [][]string{{"run"}, {"run", "--rules", "govet/unusedresult"}, {"rule", "sample", "govet/unusedresult"}, {"baseline", "record"}} {
		printed(args...)
		if _, err := os.Stat(state); err == nil {
			t.Errorf("golyze %q writes to the state directory", args)
		}
	}
	// Nor does one that has nothing to note.
	edit(t, "list.go", "fmt.Sprint(f)", "_ = fmt.Sprint(f)")
	runNew(t, 0)
	if _, err := os.Stat(state); err == nil {
		t.Error("a run without findings writes to the state directory")
	}
}

func TestOutcomesWithoutAWritableDirectory(t *testing.T) {
	state := shopRepo(t, map[string]string{"list.go": listed})
	code, stdout, stderr := printed("run", "--new=main")
	for name, make := range map[string]func(dir string) error{
		"read-only": func(dir string) error { return os.Mkdir(dir, 0o500) }, // but for root
		"a file":    func(dir string) error { return os.WriteFile(dir, nil, 0o600) },
	} {
		if err := os.RemoveAll(state); err != nil {
			t.Fatal(err)
		}
		if err := make(state); err != nil {
			t.Fatal(err)
		}
		if c, out, errs := printed("run", "--new=main"); c != code || out != stdout || errs != stderr {
			t.Errorf("%s: exit %d, want %d\n%s%s", name, c, code, out, errs)
		}
	}
}

func TestOutcomesOfTwoWorktrees(t *testing.T) {
	state := shopRepo(t, map[string]string{"list.go": listed})
	other := filepath.Join(t.TempDir(), "other")
	git(t, "worktree", "add", "-q", "-b", "other", other)
	put(t, map[string]string{filepath.Join(other, "list.go"): listed})
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	both := func(code int) {
		t.Helper()
		var cmds []*exec.Cmd
		for _, dir := range []string{".", other} {
			cmd := exec.Command(exe, "run", "--new=main")
			cmd.Dir, cmd.Env = dir, append(os.Environ(), "TEST_AS_GOLYZE=1")
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			cmds = append(cmds, cmd)
		}
		for _, cmd := range cmds {
			_ = cmd.Wait()
			if got := cmd.ProcessState.ExitCode(); got != code {
				t.Errorf("exit %d, want %d", got, code)
			}
		}
	}
	both(1)
	if got, want := numbers(t, state), `"new":2`; got != want {
		t.Errorf("%s, want %s", got, want)
	}
	for _, dir := range []string{".", other} {
		edit(t, filepath.Join(dir, "list.go"), "fmt.Sprint(f)", "_ = fmt.Sprint(f)")
	}
	both(0)
	if got, want := numbers(t, state), `"new":2,"fixed":2,"runs-until-gone":[1,1]`; got != want {
		t.Errorf("%s, want %s", got, want)
	}
}

func TestOutcomesAfter30Days(t *testing.T) {
	state := shopRepo(t, map[string]string{"list.go": listed})
	runNew(t, 1)
	files, err := filepath.Glob(filepath.Join(state, "example.com", "shop", "open-*.json"))
	if err != nil || len(files) != 1 {
		t.Fatal(files, err)
	}
	data, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatal(err)
	}
	var open []outcomes.Open
	if err := json.Unmarshal(data, &open); err != nil || len(open) != 1 {
		t.Fatalf("%v: %s", err, data)
	}
	if strings.Contains(string(data), "Close") {
		t.Errorf("it holds source code: %s", data)
	}
	put(t, map[string]string{files[0]: strings.Replace(string(data), open[0].Seen, "2020-01-01", 1)})
	edit(t, "list.go", "fmt.Sprint(f)", "_ = fmt.Sprint(f)")
	runNew(t, 0)
	if got, want := numbers(t, state), `"new":1`; got != want {
		t.Errorf("%s, want %s", got, want)
	}
	if _, err := os.Stat(files[0]); err == nil {
		t.Error("the finding is still open")
	}
}
