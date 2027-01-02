package cli

import (
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// initRepo makes a Git working tree with these files, and leaves the test in it.
func initRepo(t *testing.T, files map[string]string) {
	t.Helper()
	module(t, files)
	textFormat(t)
	if err := os.Mkdir(".git", 0o755); err != nil {
		t.Fatal(err)
	}
}

// files returns the files and links below a directory, with their content.
func files(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return err
		case d.Type()&fs.ModeSymlink != 0:
			to, err := os.Readlink(path)
			out[path] = "-> " + to
			return err
		case d.IsDir():
			out[path+"/"] = ""
			return nil
		}
		data, err := os.ReadFile(path)
		out[path] = string(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func wantInit(t *testing.T, code int, wants ...string) string {
	t.Helper()
	got, stdout, stderr := run("init")
	out := filepath.ToSlash(stdout + stderr)
	if got != code {
		t.Fatalf("golyze init: exit %d, want %d\n%s", got, code, out)
	}
	for _, want := range wants {
		if !strings.Contains(out, want) {
			t.Errorf("golyze init printed\n%swant in it %q", out, want)
		}
	}
	return out
}

// wantRefused checks that golyze init fails and leaves everything as it was.
func wantRefused(t *testing.T, code int, wants ...string) {
	t.Helper()
	before := files(t, ".")
	wantInit(t, code, wants...)
	if after := files(t, "."); !maps.Equal(before, after) {
		t.Errorf("golyze init changed the files:\n%q\nbefore\n%q", after, before)
	}
}

func wantFile(t *testing.T, path, want string) {
	t.Helper()
	if data, err := os.ReadFile(path); err != nil || string(data) != want {
		t.Errorf("%s: %q, %v, want %q", path, data, err, want)
	}
}

// golyze init writes the configuration alone. The record is for golyze baseline update,
// after which golyze run passes and still reports what is added.
func TestInit(t *testing.T) {
	const old = "package m\n\nimport \"errors\"\n\nfunc A() {\n\terrors.New(\"a\")\n}\n"
	const agents = "# A\n"
	initGit(t, map[string]string{"go.mod": goMod, "a.go": old, "AGENTS.md": agents, "sub/s.go": "package sub\n"})
	commitAll(t)
	before := files(t, ".")
	out := wantInit(t, 0, `Wrote .golyze.yaml, which applies to this module.
To see what the code breaks, run:
  golyze run
To record what you do not fix now, run:
  golyze baseline update
`+initSkills)
	if strings.Contains(out, "finding") {
		t.Errorf("golyze init linted:\n%s", out)
	}
	wantFile(t, ".golyze.yaml", initConfig)
	after := files(t, ".")
	delete(after, ".golyze.yaml")
	if !maps.Equal(before, after) {
		t.Errorf("golyze init changed the files:\n%q\nbefore\n%q", after, before)
	}
	if code, stdout, _ := run("run"); code != 1 || !strings.Contains(stdout, "a.go:6") {
		t.Errorf("after init: exit %d, %s", code, stdout)
	}
	put(t, map[string]string{"b.go": "package m\n\nimport \"errors\"\n\nfunc B() {\n\terrors.New(\"b\")\n}\n"})
	if code, stdout, stderr := run("baseline", "update"); code != 1 || !strings.Contains(stdout, "b.go:6") {
		t.Errorf("a new finding: exit %d, %s%s", code, stdout, stderr)
	}
	if err := os.Remove("b.go"); err != nil {
		t.Fatal(err)
	}
	wantRun(t, "after the update", 0, "0 findings (1 in the baseline not shown)\n")

	wantRefused(t, 2, ".golyze.yaml already exists", "nothing was written")
}

// An agent that goes on with the setup runs golyze init again for the modules and the
// commands, of which golyze run in the root tells only a part.
func TestInitAgainPrintsTheCommands(t *testing.T) {
	const code = "package p\n"
	for name, tc := range map[string]map[string]string{
		"a module":          {"go.mod": goMod, "a.go": code},
		"modules below":     {"a/go.mod": goMod, "a/a.go": code, "b/go.mod": goMod, "b/b.go": code},
		"a module and more": {"go.mod": goMod, "a.go": code, "b/go.mod": goMod, "b/b.go": code},
		"outside a workspace": {
			"go.work": workspaceOf(".", "./a"), "go.mod": goMod, "a.go": code,
			"a/go.mod": "module example.com/a\n\ngo 1.25\n", "a/a.go": code, "b/go.mod": "module example.com/b\n\ngo 1.25\n", "b/b.go": code,
		},
	} {
		t.Run(name, func(t *testing.T) {
			initRepo(t, tc)
			first := wantInit(t, 0, "Wrote .golyze.yaml, which applies to ")
			want := strings.Replace(strings.TrimSuffix(first, initSkills), "Wrote .golyze.yaml, which", ".golyze.yaml", 1)
			put(t, map[string]string{".golyze.yaml": "extends: [golyze:recommended]\nrules:\n  govet/printf: error\n"})
			wantRefused(t, 2, want, ".golyze.yaml already exists")
		})
	}
	t.Run("no module left", func(t *testing.T) {
		own := initConfig
		initRepo(t, map[string]string{".golyze.yaml": own, "a/go.mod": goMod, "a/a.go": code, "a/.golyze.yaml": own})
		if out := wantInit(t, 2, ".golyze.yaml already exists"); strings.Contains(out, "applies to") {
			t.Errorf("golyze init printed\n%s", out)
		}
	})
}

func TestInitFromASubdirectory(t *testing.T) {
	initRepo(t, map[string]string{"go.mod": goMod, "sub/s.go": "package sub\n"})
	t.Chdir("sub")
	wantInit(t, 0, "Wrote ../.golyze.yaml, which applies to this module.", "\n  golyze run\n", "\n  golyze baseline update\n")
}

// The configuration of golangci-lint is none of golyze's business, so both can
// run side by side.
func TestInitBesideGolangciLint(t *testing.T) {
	yml := "version: \"2\"\nlinters:\n  disable: [govet]\n"
	initRepo(t, map[string]string{"go.mod": goMod, "a.go": "package m\n", ".golangci.yml": yml})
	if out := wantInit(t, 0, "Wrote .golyze.yaml"); strings.Contains(out, "golangci") {
		t.Errorf("golyze init printed\n%swant no word of golangci-lint", out)
	}
	wantFile(t, ".golangci.yml", yml)
}

// The cache tells runs apart by the directory, which golyze init resolves.
func chdirResolved(t *testing.T) {
	t.Helper()
	wd, err := os.Getwd()
	if err == nil {
		wd, err = filepath.EvalSymlinks(wd)
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(wd)
}

// The runs before golyze init, with no .golyze.yaml, are not those of the one it
// writes.
func TestInitAfterRuns(t *testing.T) {
	initRepo(t, map[string]string{"go.mod": goMod, "a.go": "package m\n"})
	chdirResolved(t)
	record(t, 0, next)
	wantInit(t, 0, "Wrote .golyze.yaml")
	wantRun(t, "after init", 0, "")
}

// initGit is initRepo with a repository that git can read.
func initGit(t *testing.T, files map[string]string) {
	t.Helper()
	module(t, files)
	textFormat(t)
	git(t, "init", "-q")
}

func TestInitSaysThatGitIgnoresTheFile(t *testing.T) {
	const line = "git ignores .golyze.yaml, by the pattern /*.yaml in .gitignore:1. Other machines, such as CI, run without it"
	initGit(t, map[string]string{"go.mod": goMod, "a.go": "package m\n", ".gitignore": "/*.yaml\n!/other.yaml\n"})
	wantInit(t, 0, line)
	initGit(t, map[string]string{"go.mod": goMod, "a.go": "package m\n", ".gitignore": "*.yaml\n!*.yaml\n"})
	if out := wantInit(t, 0); strings.Contains(out, "git ignores") {
		t.Errorf("git ignores nothing, but golyze init printed\n%s", out)
	}
}

// golyze baseline update compares with a commit.
func TestInitBeforeTheFirstCommit(t *testing.T) {
	const want = "To record what you do not fix now, commit the code to Git and run:\n  golyze baseline update\n"
	initGit(t, map[string]string{"go.mod": goMod, "a.go": "package m\n"})
	wantInit(t, 0, want)
	module(t, map[string]string{"go.mod": goMod, "a.go": "package m\n"})
	wantInit(t, 0, want)
}

// A pattern such as local/ ignores the records of the repository's own rules alone.
func TestBaselineUpdateNamesIgnoredRecord(t *testing.T) {
	old := "package m\n\nimport \"errors\"\n\nfunc A() {\n\terrors.New(\"a\")\n}\n"
	initGit(t, map[string]string{
		"go.mod": goMod, "a.go": old, ".golyze.yaml": dropped,
		".gitignore": "govet/\n",
	})
	git(t, "add", "-A")
	git(t, "commit", "-qm", "init")
	const line = "git ignores .golyze/baseline/govet/unusedresult.yaml, by the pattern govet/ in .gitignore:1, so it will not be committed."
	code, stdout, stderr := run("baseline", "update")
	if code != 0 || !strings.Contains(stdout, line) {
		t.Errorf("golyze baseline update: exit %d, want %q in\n%s%s", code, line, stdout, stderr)
	}
}

// A repository that keeps the other linter has to list its comments.
func TestBaselineUpdateNamesTheOptionForForeignComments(t *testing.T) {
	const comment = "package m\n\nfunc A() int { return 1 } //nolint:gosec\n"
	const says = "golyze run reports each new comment for golangci-lint or staticcheck, such as //nolint;"
	initGit(t, map[string]string{"go.mod": goMod, "a.go": comment, ".golyze.yaml": initConfig})
	commitAll(t)
	for _, want := range []bool{true, false} { // and nothing once they are recorded
		code, stdout, stderr := run("baseline", "update")
		if code != 0 || strings.Contains(stdout, says) != want {
			t.Errorf("exit %d, want %v\n%s%s", code, want, stdout, stderr)
		}
	}
	initGit(t, map[string]string{"go.mod": goMod, "a.go": "package m\n\nimport \"errors\"\n\nfunc A() {\n\terrors.New(\"a\")\n}\n", ".golyze.yaml": initConfig})
	commitAll(t)
	if code, stdout, stderr := run("baseline", "update"); code != 0 || strings.Contains(stdout, says) {
		t.Errorf("without such a comment: exit %d\n%s%s", code, stdout, stderr)
	}
}

// workspaceOf is a go.work that uses these directories.
func workspaceOf(dirs ...string) string {
	return "go 1.27\n\nuse (\n\t" + strings.Join(dirs, "\n\t") + "\n)\n"
}

// Where golyze init writes, what the file applies to, and commands that work there.
func TestInitPlaces(t *testing.T) {
	const code = "package p\n\nimport \"errors\"\n\nfunc A() {\n\terrors.New(\"a\")\n}\n"
	modules := func(more map[string]string, dirs ...string) map[string]string {
		out := map[string]string{}
		for _, dir := range dirs {
			name := strings.NewReplacer("/", "", "_", "", ".", "").Replace(dir)
			out[filepath.Join(dir, "go.mod")] = "module example.com/m" + name + "\n\ngo 1.27\n"
			out[filepath.Join(dir, "a.go")] = code
		}
		maps.Copy(out, more)
		return out
	}
	own := "extends: [golyze:recommended]\n"
	// Every command is compared in full, so one of each form is enough to follow.
	followed, into := map[string]bool{}, regexp.MustCompile("cd '[^']+'")
	for _, c := range []struct {
		name  string
		files map[string]string
		in    string // where golyze init runs
		wrote string // the first line, without "Wrote "
		runs  string // the commands, with golyze run
		// noCode: they fail until there is some.
		noCode bool
	}{
		{
			name:  "the root of a workspace",
			files: modules(map[string]string{"go.work": workspaceOf("./a", "./b")}, "a", "b"),
			wrote: ".golyze.yaml, which applies to 2 modules: a and b.",
			runs:  "  golyze run\n",
		},
		{
			name:  "a directory of a workspace that is in no module",
			files: modules(map[string]string{"go.work": workspaceOf("./a", "./b"), "docs/x.md": ""}, "a", "b"),
			in:    "docs",
			wrote: "../.golyze.yaml, which applies to 2 modules: ../a and ../b.",
			runs:  "  golyze run\n",
		},
		{
			name:  "a module with others in the workspace",
			files: modules(map[string]string{"go.work": workspaceOf(".", "./api")}, ".", "api"),
			wrote: ".golyze.yaml, which applies to 2 modules: this one and api.",
			runs:  "  golyze run work\n",
		},
		{
			name:  "a path with the name work",
			files: modules(map[string]string{"go.work": workspaceOf(".", "./api"), "work/x.txt": ""}, ".", "api"),
			wrote: ".golyze.yaml, which applies to 2 modules: this one and api.",
			runs:  "  golyze run ./... ./api/...\n",
		},
		{
			name:  "a module of a workspace, beside one that is not set up",
			files: modules(map[string]string{"go.work": workspaceOf("./a", "./a/in", "./b")}, "a", "a/in", "b"),
			in:    "a",
			wrote: ".golyze.yaml, which applies to 2 modules: this one and in.",
			runs:  "  golyze run ./... ./in/...\n",
		},
		{
			name:  "a module that go.work does not use",
			files: modules(map[string]string{"go.work": workspaceOf("./a")}, "a", "tools"),
			wrote: ".golyze.yaml, which applies to 2 modules: a and tools.",
			runs:  "  golyze run\n  (cd 'tools' && GOWORK=off golyze run)\n",
		},
		{
			name:  "no workspace",
			files: modules(nil, "a", "b", "c", "d", "e"),
			wrote: ".golyze.yaml, which applies to 5 modules: a, b, c, d and e.",
			runs:  "  (cd 'a' && golyze run)\n  (cd 'b' && golyze run)\n  (cd 'c' && golyze run)\nand the same for the other 2 modules\n",
		},
		{
			name:  "a workspace of many",
			files: modules(map[string]string{"go.work": workspaceOf("./a", "./b", "./c", "./d", "./e")}, "a", "b", "c", "d", "e"),
			wrote: ".golyze.yaml, which applies to 5 modules: a, b, c, d and e.",
			runs:  "  golyze run\n",
		},
		{
			name:  "many modules that go.work does not use",
			files: modules(map[string]string{"go.work": workspaceOf("./b", "./f")}, "a", "b", "c", "d", "e", "f"),
			wrote: ".golyze.yaml, which applies to 6 modules: a, b, c, d, e and f.",
			runs:  "  golyze run\n  (cd 'a' && GOWORK=off golyze run)\n  (cd 'c' && GOWORK=off golyze run)\nand the same for the other 2 modules: d and e\n",
		},
		{
			name:  "a module with another below",
			files: modules(nil, ".", "tools"),
			wrote: ".golyze.yaml, which applies to 2 modules: this one and tools.",
			runs:  "  golyze run\n  (cd 'tools' && golyze run)\n",
		},
		{
			// With a go.mod, the go command stays out of web.
			name: "beside TypeScript",
			files: modules(map[string]string{
				"package.json": "{}\n", "web/a.ts": "export {}\n", "web/go.mod": "module web\n", ".gitignore": "node_modules\n",
			}, "svc/api", "node_modules/x"),
			wrote: ".golyze.yaml, which applies to 1 module: svc/api.",
			runs:  "  (cd 'svc/api' && golyze run)\n",
		},
		{
			name:  "modules that golyze run does not name",
			files: modules(nil, "_examples", ".ci/tool", "testdata/x", "vendor/y"),
			wrote: ".golyze.yaml, which applies to 2 modules: .ci/tool and _examples.",
			runs:  "  (cd '.ci/tool' && golyze run)\n  (cd '_examples' && golyze run)\n",
		},
		{
			name:  "a module with a .golyze.yaml of its own",
			files: modules(map[string]string{"b/.golyze.yaml": own}, "a", "b"),
			wrote: ".golyze.yaml, which applies to 1 module: a.",
			runs:  "  (cd 'a' && golyze run)\n",
		},
		{
			name:   "no code yet",
			files:  map[string]string{"a/go.mod": goMod},
			wrote:  ".golyze.yaml, which applies to 1 module: a.",
			runs:   "  (cd 'a' && golyze run)\n",
			noCode: true,
		},
		{
			// golyze run finds no package in any of the others.
			name: "a module beside some without packages",
			files: modules(map[string]string{
				"site/go.mod":  "module example.com/site\n\ngo 1.27\n",
				"tools/go.mod": "module example.com/tools\n\ngo 1.27\n", "tools/tools.go": "//go:build tools\n\npackage tools\n",
				"data/go.mod": "module example.com/data\n\ngo 1.27\n\nignore ./gen\n", "data/testdata/d.go": code, "data/gen/g.go": code,
			}, "."),
			wrote: ".golyze.yaml, which applies to this module.",
			runs:  "  golyze run\n",
		},
		{
			name:  "a module without packages above another",
			files: modules(map[string]string{"go.mod": goMod}, "a"),
			wrote: ".golyze.yaml, which applies to 1 module: a.",
			runs:  "  (cd 'a' && golyze run)\n",
		},
		{
			name:   "a module without code above one with a .golyze.yaml of its own",
			files:  modules(map[string]string{"go.mod": goMod, "a/.golyze.yaml": own}, "a"),
			wrote:  ".golyze.yaml, which applies to this module.",
			runs:   "  golyze run\n",
			noCode: true,
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			initGit(t, c.files)
			commitAll(t)
			if c.in != "" {
				t.Chdir(c.in)
			}
			updates := strings.ReplaceAll(c.runs, "golyze run", "golyze baseline update")
			wantInit(t, 0, "Wrote "+c.wrote+"\nTo see what the code breaks, run:\n"+c.runs+
				"To record what you do not fix now, run:\n"+updates+initSkills)
			for _, command := range namedUpdates(updates) {
				if form := c.in + into.ReplaceAllString(command, "cd"); !c.noCode && !followed[form] {
					followed[form] = true
					follow(t, command)
				}
			}
		})
	}
}

// Without Git, nothing but the place tells which modules belong together.
func TestInitOutsideGit(t *testing.T) {
	const code = "package p\n"
	module(t, map[string]string{
		"a/go.mod": goMod, "a/a.go": code, "web/go.mod": "module web\n", "web/a.ts": "",
		"other/.git/HEAD": "", "other/go.mod": goMod, "other/a.go": code,
		"tools/go.mod": goMod, "tools/t.go": "//go:build tools\n\npackage tools\n",
	})
	wantInit(t, 0, "Wrote .golyze.yaml, which applies to 1 module: a.")
}

func TestInitRefuses(t *testing.T) {
	const own = "extends: [golyze:recommended]\n"
	for _, c := range []struct {
		name, in string
		files    map[string]string
		want     string
	}{
		{"a .golyze.yaml", "", map[string]string{"go.mod": goMod, ".golyze.yaml": ""}, ".golyze.yaml already exists"},
		{"one above a module", "sub", map[string]string{".golyze.yaml": own, "sub/go.mod": goMod}, "../.golyze.yaml applies to this module already: run golyze baseline update to record what is there; nothing was written"},
		{"one above a workspace", "w", map[string]string{".golyze.yaml": own, "w/go.work": workspaceOf("./a"), "w/a/go.mod": goMod}, "../.golyze.yaml applies to this workspace already: run golyze baseline update to record what is there; nothing was written"},
		{"one above several modules", "w", map[string]string{".golyze.yaml": own, "w/a/go.mod": goMod, "w/b/go.mod": goMod}, "../.golyze.yaml applies to the modules below already: run golyze baseline update in each of them to record what is there; nothing was written"},
		{"one in each module", "", map[string]string{"a/go.mod": goMod, "a/.golyze.yaml": own}, "has a .golyze.yaml already; nothing was written"},
		{"no module", "", map[string]string{"a.txt": ""}, "found no go.mod in"},
		{"a module elsewhere", "docs", map[string]string{"docs/a.txt": "", "svc/go.mod": goMod}, "found no go.mod in"},
	} {
		t.Run(c.name, func(t *testing.T) {
			initRepo(t, c.files)
			if c.in != "" {
				t.Chdir(c.in)
			}
			wantRefused(t, 2, c.want)
		})
	}
	t.Run("a link", func(t *testing.T) {
		initRepo(t, map[string]string{"go.mod": goMod})
		if err := os.Symlink("nowhere", ".golyze.yaml"); err != nil {
			t.Skip(err)
		}
		wantRefused(t, 2, ".golyze.yaml already exists")
	})
}

func TestInitNamesModulesThatGitIgnores(t *testing.T) {
	initGit(t, map[string]string{"a/go.mod": goMod, "a/a.go": "package m\n", "b/go.mod": goMod, ".gitignore": "/a/\ngo.mod\n"})
	wantRefused(t, 2, " or above it, and Git ignores those below it, such as a/go.mod: to set one up all the same, run: (cd 'a' && golyze init)\n")
	t.Chdir("a")
	wantInit(t, 0, "Wrote .golyze.yaml, which applies to this module.\ngit ignores .golyze.yaml, by the pattern /a/ in ../.gitignore:1.")
	t.Chdir("../b")
	wantInit(t, 0, "Wrote .golyze.yaml, which applies to this module.\nTo see")
}

// A .golyze.yaml that was empty when golyze run cached its results is not the one
// that golyze init writes, also for one that extends it.
func TestInitAfterRunsWithAnEmptyConfiguration(t *testing.T) {
	code := "package p\n\nimport \"errors\"\n\nfunc A() {\n\terrors.New(\"a\")\n}\n"
	for _, c := range []struct {
		name  string
		files map[string]string
	}{
		{"its own files", map[string]string{"a.go": code}},
		{"files of one that extends it", map[string]string{"sub/.golyze.yaml": "extends: [../.golyze.yaml]\n", "sub/a.go": code}},
	} {
		t.Run(c.name, func(t *testing.T) {
			c.files["go.mod"], c.files[".golyze.yaml"] = goMod, ""
			// It turns the rules with facts on both times. The facts are keyed by
			// those, so that only a configuration tells the runs of a package apart.
			c.files["other/.golyze.yaml"], c.files["other/o.go"] = "extends: [golyze:recommended]\n", "package other\n"
			initRepo(t, c.files)
			chdirResolved(t)
			run("run")
			if err := os.Remove(".golyze.yaml"); err != nil {
				t.Fatal(err)
			}
			wantInit(t, 0, "Wrote .golyze.yaml")
			if code, stdout, stderr := run("run"); code != 1 || !strings.Contains(stdout, "staticcheck/SA4017") {
				t.Errorf("after init: exit %d\n%s%s", code, stdout, stderr)
			}
		})
	}
}
