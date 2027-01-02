package cli

import (
	"encoding/json"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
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
	module(t, map[string]string{
		"go.mod":       "module example.com/shop\n\ngo 1.25\n",
		".golyze.yaml": "rules:\n  govet/unusedresult: error\n  unused/unused-object: error\n",
		"shop.go":      "package shop\n",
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
	all := numbersOfRules(t, state)
	if len(all) != 1 {
		t.Fatalf("%q", all)
	}
	for n := range maps.Values(all) {
		return n
	}
	return ""
}

func numbersOfRules(t *testing.T, state string) map[string]string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(state, "example.com", "*", "outcomes.json"))
	if err != nil || len(files) != 1 {
		t.Fatalf("%q: %v", files, err)
	}
	var all map[string]json.RawMessage
	if err := json.Unmarshal([]byte(read(t, files[0])), &all); err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for rule, n := range all {
		out[rule] = strings.Trim(regexp.MustCompile(`"[a-z-]+":(0|\[\]),?`).ReplaceAllString(string(n), ""), "{},")
	}
	return out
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

// Each case has a directory and a rule of its own, since the numbers are by rule.
func TestOutcomes(t *testing.T) {
	const opened = `"new":1`
	ended := func(how string) string { return `"new":1,"` + how + `":1,"runs-until-gone":[1]` }
	change := func(old, now string) func(*testing.T, string) {
		return func(t *testing.T, file string) { edit(t, file, old, now) }
	}
	config := func(old, now string) func(*testing.T, string) {
		return func(t *testing.T, _ string) { edit(t, ".golyze.yaml", old, now) }
	}
	cases := map[string]struct {
		change func(t *testing.T, file string)
		want   string
	}{
		"fixed":            {change("\tfixed(f)", "\tif s := f.Name(); s == \"\" {\n\t\treturn nil\n\t}"), ended("fixed")},
		"function_deleted": {func(t *testing.T, file string) { put(t, map[string]string{file: "package p\n"}) }, ended("removed")},
		"file_deleted":     {func(t *testing.T, file string) { removed(t, file) }, ended("removed")},
		"one_of_two":       {change("\tone_of_two(f)\n\tprintln()\n", "\tprintln()\n"), `"new":2,"removed":1,"runs-until-gone":[1]`},
		"leaves_f_unused":  {change("\tleaves_f_unused(f)\n\treturn nil", "\treturn nil\n}\n\nfunc use(f *os.File) {"), opened},
		"ignored_on_line":  {change("ignored_on_line(f)", "ignored_on_line(f) //golyze:ignore local/ignored_on_line // x"), ended("suppressed")},
		"ignored_above":    {change("\tignored_above(f)", "\t//golyze:ignore local/ignored_above // x\n\tignored_above(f)"), ended("suppressed")},
		"ignored_in_file":  {change("package p", "//golyze:ignore-file local/ignored_in_file // x\n\npackage p"), ended("suppressed")},
		"off":              {config("local/off: error", "local/off: off"), ended("rule-changed")},
		"at_shadow":        {config("local/at_shadow: error", "local/at_shadow: shadow"), ended("rule-changed")},
		"file_ignored":     {config("rules:", "ignores: [file_ignored/list.go]\nrules:"), ended("rule-changed")},
		"line_edited":      {change("line_edited(f)", "line_edited((f))"), opened},
		"moved_below":      {change("// List lists.", "// List lists\n// all."), opened},
		"function_renamed": {change("func List", "func Lists"), opened},
		"in_another_function": {func(t *testing.T, file string) {
			put(t, map[string]string{file: "package p\n\nfunc G(f int) {\n\tprintln(1)\n\tin_another_function(f)\n\tprintln(2)\n}\n"})
		}, opened},
		"file_renamed": {func(t *testing.T, file string) {
			if err := os.Rename(file, filepath.Join(filepath.Dir(file), "lists.go")); err != nil {
				t.Fatal(err)
			}
		}, opened},
		"does_not_type_check": {change("does_not_type_check(f)", "does_not_type_chec(f)"), opened},
		"does_not_parse":      {change("does_not_parse(f)", "does_not_parse(f"), opened},
	}
	levels, files := "rules:\n  govet/unusedresult: error\n", map[string]string{"options/list.go": listed}
	var rules []callsRule
	for _, name := range slices.Sorted(maps.Keys(cases)) {
		rules = append(rules, callsRule{Name: name, Func: name, Message: "no " + name})
		levels += "  local/" + name + ": error\n"
		call := "\t" + name + "(f)\n"
		if name == "one_of_two" {
			call += "\tprintln()\n" + call
		}
		files[name+"/list.go"] = strings.NewReplacer("package shop", "package p", "\t\"fmt\"\n", "", "\tfmt.Sprint(f)\n", call).Replace(listed)
		files[name+"/func.go"] = "package p\n\nfunc " + name + "(any) {}\n"
	}
	files[rulesFile], files[".golyze.yaml"] = rulesOf(rules...), levels
	state := shopRepo(t, files)
	runNew(t, 1)
	for name, tc := range cases {
		tc.change(t, name+"/list.go")
	}
	edit(t, ".golyze.yaml", "result: error", "result:\n    level: error\n    options: {funcs: [fmt.Errorf]}")
	runNew(t, 1)
	all := numbersOfRules(t, state)
	if got, want := all["govet/unusedresult"], ended("rule-changed"); got != want {
		t.Errorf("options changed: %s, want %s", got, want)
	}
	for name, tc := range cases {
		if got := all["local/"+name]; got != tc.want {
			t.Errorf("%s: %s, want %s", name, got, tc.want)
		}
	}
}

// What a rule of the repository detects is part of it.
func TestOutcomesOfAGoRule(t *testing.T) {
	repository(t, map[string]string{"go.mod": goMod, ".golyze.yaml": "rules:\n  local/r: error\n", rulesFile: noCalls("r", "println"), "m.go": "package m\n"})
	state := t.TempDir()
	t.Setenv("GOLYZE_STATE", state)
	want := func(code int, want string) {
		t.Helper()
		runNew(t, code)
		if got := numbers(t, state); got != want {
			t.Errorf("%s, want %s", got, want)
		}
	}
	put(t, map[string]string{"m.go": "package m\n\nfunc F() {\n\tprintln(1)\n\tprintln(2)\n}\n"})
	want(1, `"new":2`)
	edit(t, "m.go", "println(1)", "print(1)")
	want(1, `"new":2,"fixed":1,"runs-until-gone":[1]`)
	edit(t, rulesFile, `"println"`, `"printed"`)
	want(0, `"new":2,"fixed":1,"rule-changed":1,"runs-until-gone":[1,2]`)
}

func TestOutcomeOfAFixOnAnotherLine(t *testing.T) {
	state := shopRepo(t, map[string]string{"fetch.go": fetched})
	edit(t, ".golyze.yaml", "  govet/unusedresult: error\n", "")
	runNew(t, 1)
	runNew(t, 1)
	edit(t, "fetch.go", "func Fetch() {\n", "func Fetch() {\n\tfetch()\n")
	runNew(t, 0)
	if got, want := numbers(t, state), `"new":1,"line-unchanged":1,"runs-until-gone":[2]`; got != want {
		t.Errorf("%s, want %s", got, want)
	}
}

// What a run did not look for has not ended, and stays open for the next.
func TestOutcomesOfRunsThatDoNotLook(t *testing.T) {
	const opened = `"new":1`
	const ended = `"new":1,"fixed":1,"runs-until-gone":[1]`
	const oneOfThree = `"new":3,"fixed":1,"runs-until-gone":[2]`
	fix := func(t *testing.T) { edit(t, "list.go", "fmt.Sprint(f)", "_ = fmt.Sprint(f)") }
	// Beside what is fixed, one finding stays, and the function of another is renamed.
	several := func(t *testing.T) {
		put(t, map[string]string{"stays.go": strings.ReplaceAll(listed, "List", "Stays"), "was.go": strings.ReplaceAll(listed, "List", "Was")})
		runNew(t, 1)
		fix(t)
		edit(t, "was.go", "func Was", "func Is")
	}
	for name, tc := range map[string]struct {
		change     func(t *testing.T)
		args       []string
		want, then string
	}{
		// Such runs look for every finding of the module, and only show less.
		"another rule": {several, []string{"--rules", "unused/unused-object"}, oneOfThree, oneOfThree},
		"another path": {several, []string{"./sub"}, oneOfThree, oneOfThree},
		"another configuration": {func(t *testing.T) {
			put(t, map[string]string{"other.yaml": "rules:\n  unused/unused-object: error\n"})
		}, []string{"--config", "other.yaml"}, opened, opened},
		"another build": {func(t *testing.T) {
			t.Setenv("GOFLAGS", "-tags=other")
			edit(t, "list.go", "package shop", "//go:build !other\n\npackage shop")
		}, nil, opened, opened},
		"a diff": {fix, []string{"--fix", "--diff"}, opened, ended},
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
		".golyze.yaml": "rules:\n  govet/printf: error\n",
		"a.go":         "//go:build !other\n\npackage shop\n\nconst v = \"s\"\n",
		"b.go":         "//go:build other\n\npackage shop\n\nconst v = 1\n",
		"list.go":      "package shop\n\nimport \"fmt\"\n\nfunc A() {\n\tfmt.Printf(\"%d\", v)\n}\n",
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
	want := func(what string, code int, want string) {
		t.Helper()
		runNew(t, code)
		if got := numbers(t, state); got != want {
			t.Errorf("%s: %s, want %s", what, got, want)
		}
	}
	runNew(t, 1)
	commitAll(t)
	want("committed", 1, `"new":1`)
	git(t, "branch", "-f", "main", "HEAD")
	want("merged", 0, `"new":1`)
	edit(t, "list.go", "func List", "func Lists")
	want("renamed", 0, `"new":1`)
	edit(t, "list.go", "fmt.Sprint(f)", "_ = fmt.Sprint(f)")
	want("fixed", 0, `"new":1,"fixed":1,"runs-until-gone":[2]`)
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

// The same in a module that go.work names by a symbolic link.
func TestOutcomeBesideAnOldFindingInALinkedModule(t *testing.T) {
	const old = "package shop\n\nimport (\n\t\"fmt\"\n\t\"os\"\n)\n\nfunc Old(f *os.File) {\n\tprintln()\n\tfmt.Sprint(f)\n}\n"
	state := shopRepo(t, map[string]string{"m/go.mod": "module example.com/m\n\ngo 1.25\n", "m/old.go": old, "go.work": workspaceOf(".", "./l")})
	link(t, map[string]string{"l": "m"})
	commitAll(t)
	git(t, "branch", "-f", "main", "HEAD")
	t.Chdir(filepath.Join(workingDir(t), "l"))
	put(t, map[string]string{"list.go": listed})
	runNew(t, 1)
	put(t, map[string]string{"list.go": "package shop\n\nfunc Other() {}\n"})
	runNew(t, 0)
	if got, want := numbers(t, state), `"new":1,"removed":1,"runs-until-gone":[1]`; got != want {
		t.Errorf("%s, want %s", got, want)
	}
}

// A run of a whole module can tell, however its target is written.
func TestOutcomeWithEachTargetForAnotherModule(t *testing.T) {
	for _, target := range []string{"./m/...", "work", "example.com/m/..."} {
		t.Run(target, func(t *testing.T) {
			state := shopRepo(t, map[string]string{"m/list.go": listed, "m/go.mod": "module example.com/m\n\ngo 1.25\n", "go.work": workspaceOf(".", "./m")})
			runNew(t, 1, target)
			edit(t, "m/list.go", "fmt.Sprint(f)", "_ = fmt.Sprint(f)")
			runNew(t, 0, target)
			if got := numbers(t, state); !strings.Contains(got, `"runs-until-gone":[1]`) {
				t.Errorf("the finding is still open: %s", got)
			}
		})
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
	for _, args := range [][]string{{"run"}, {"run", "--rules", "govet/unusedresult"}, {"rule", "sample", "govet/unusedresult"}, {"baseline"}, {"baseline", "update"}} {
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
