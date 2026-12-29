package cli

import (
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/golyze/golyze/internal/skill"
)

const (
	claudeSkill = ".claude/skills/golyze/SKILL.md"
	codexSkill  = ".agents/skills/golyze/SKILL.md"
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

// The stub does not say what to do, but has the description that decides when an
// agent reads it.
func TestInitSkillStub(t *testing.T) {
	skills, err := skill.All()
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range skills {
		if s.Name != "golyze" {
			continue
		}
		want := "---\nname: golyze\ndescription: " + s.Description + "\n---\n"
		if stub := string(initSkill); !strings.HasPrefix(stub, want) || !strings.Contains(stub, "`golyze skill get golyze`") {
			t.Errorf("initskill.md is\n%swant it to start with\n%sand to name golyze skill get golyze", stub, want)
		}
		return
	}
	t.Error("there is no skill golyze")
}

// golyze run passes right after golyze init, whatever the code already has, and
// still reports what is added.
func TestInit(t *testing.T) {
	old := "package m\n\nimport \"errors\"\n\nfunc A() {\n\terrors.New(\"a\")\n\terrors.New(\"b\") //golyze:ignore staticcheck/SA4017 old\n\terrors.New(\"c\") //nolint:govet\n}\n"
	initRepo(t, map[string]string{
		"go.mod": goMod,
		"a.go":   old,
		// A rule of its own, which a .golyze.yaml below turns on.
		"sub/.golyze.yaml": "extends: [golyze:recommended]\nrules:\n  local/nonow: error\n",
		"sub/now.go":       "package sub\n\nimport \"time\"\n\nfunc Now() time.Time { return time.Now() }\n",
		"sub/" + rulesFile: noCalls("nonow", "time.Now"),
	})
	wantInit(t, 0, "Wrote .golyze.yaml.", "Wrote "+claudeSkill, "Wrote "+codexSkill, "Wrote AGENTS.md.",
		"Recorded 4 findings in .golyze/baseline")
	wantFile(t, ".golyze.yaml", "extends: [golyze:recommended]\n")
	wantFile(t, claudeSkill, string(initSkill))
	wantFile(t, codexSkill, string(initSkill))
	wantFile(t, "AGENTS.md", initAgentsLine+"\n")
	wantRun(t, "after init", 0, "0 findings (4 in the baseline not shown)\n")

	wantRefused(t, 2, ".golyze.yaml already exists", "nothing was written")

	put(t, map[string]string{"a.go": old + "\nfunc B() {\n\terrors.New(\"d\")\n}\n"})
	if code, stdout, _ := run("run"); code != 1 || !strings.Contains(stdout, "a.go:12") {
		t.Errorf("a new finding: exit %d, %s", code, stdout)
	}
}

// The configuration of golangci-lint is none of golyze's business, so both can
// run side by side.
func TestInitBesideGolangciLint(t *testing.T) {
	yml := "version: \"2\"\nlinters:\n  disable: [govet]\n"
	initRepo(t, map[string]string{
		"go.mod":        goMod,
		"a.go":          "package m\n\nimport \"errors\"\n\nfunc A() {\n\terrors.New(\"a\")\n}\n",
		".golangci.yml": yml,
	})
	out := wantInit(t, 0, "Wrote .golyze.yaml.", "Recorded 1 finding in .golyze/baseline")
	if strings.Contains(out, "golangci") {
		t.Errorf("golyze init printed\n%swant no word of golangci-lint", out)
	}
	wantFile(t, ".golangci.yml", yml)
	wantRun(t, "after init", 0, "0 findings (1 in the baseline not shown)\n")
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
	wantInit(t, 0, "Wrote .golyze.yaml.")
	wantRun(t, "after init", 0, "")
}

func TestInitInASecondModule(t *testing.T) {
	code := "package p\n\nimport \"errors\"\n\nfunc A() {\n\terrors.New(\"a\")\n}\n"
	initRepo(t, map[string]string{
		"one/go.mod": goMod, "one/a.go": code,
		"two/go.mod": goMod, "two/a.go": code,
	})
	root, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir("one")
	wantInit(t, 0, "Wrote .golyze.yaml.", "Wrote ../"+claudeSkill, "Wrote ../AGENTS.md.")
	t.Chdir(filepath.Join(root, "two"))
	if out := wantInit(t, 0, "Wrote .golyze.yaml.", "Recorded 1 finding"); strings.Count(out, "Wrote ")+strings.Count(out, "Added ") != 1 {
		t.Errorf("the second module got more than a .golyze.yaml:\n%s", out)
	}
	wantRun(t, "the second module", 0, "0 findings (1 in the baseline not shown)\n")
}

// What a record leaves out, somebody decided about.
func TestInitRecordsNothingBesideARecord(t *testing.T) {
	initRepo(t, map[string]string{
		"go.mod": goMod, "a.go": "package m\n\nimport \"errors\"\n\nfunc A() {\n\terrors.New(\"a\")\n}\n",
		".golyze/baseline/staticcheck/SA4017.yaml": "\".:B@a.go\": 1\n",
	})
	wantInit(t, 0, "Wrote .golyze.yaml.", "Recorded nothing, because there is a record in .golyze already")
	if code, stdout, _ := run("run"); code != 1 || !strings.Contains(stdout, "staticcheck/SA4017") {
		t.Errorf("golyze run: exit %d, %s", code, stdout)
	}
}

// initGit is initRepo with a repository that git can read.
func initGit(t *testing.T, files map[string]string) {
	t.Helper()
	ownGit(t)
	module(t, files)
	textFormat(t)
	git(t, "init", "-q")
}

func TestInitNamesWhatGitIgnores(t *testing.T) {
	old := "package m\n\nimport \"errors\"\n\nfunc A() {\n\terrors.New(\"a\")\n}\n"
	initGit(t, map[string]string{"go.mod": goMod, "a.go": old, ".gitignore": "/*.yaml\n!/other.yaml\n.claude/\n"})
	out := wantInit(t, 0,
		"git ignores .golyze.yaml, by the pattern /*.yaml in .gitignore:1. Other machines, such as CI, run without it",
		"git ignores "+claudeSkill+", by the pattern .claude/ in .gitignore:3.\n")
	if n := strings.Count(out, "git ignores"); n != 2 {
		t.Errorf("%d lines about git, want 2:\n%s", n, out)
	}

	initGit(t, map[string]string{"go.mod": goMod, "a.go": old + "\nfunc B() {\n\terrors.New(\"b\") //nolint\n}\n", ".gitignore": ".golyze\n"})
	out = wantInit(t, 0, "git ignores these files of the record, by the pattern .golyze in .gitignore:1, so they will not be committed. Without them, golyze run reports the recorded findings on other machines",
		"\n  .golyze/baseline/golyze/foreign-suppression.yaml\n", "\n  .golyze/baseline/staticcheck/SA4017.yaml\n")
	if n := strings.Count(out, "git ignores"); n != 1 {
		t.Errorf("%d lines about git for the files of two rules, want 1:\n%s", n, out)
	}

	initGit(t, map[string]string{"go.mod": goMod, "a.go": old, ".gitignore": "*.yaml\n!*.yaml\n"})
	if out := wantInit(t, 0); strings.Contains(out, "git ignores") {
		t.Errorf("git ignores nothing, but golyze init printed\n%s", out)
	}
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
func TestInitCountsForeignComments(t *testing.T) {
	const comments = "package m\n\nfunc A() int { return 1 } //nolint:gosec\n"
	initRepo(t, map[string]string{"go.mod": goMod, "a.go": comments, "b.go": "package m\n\nimport \"errors\"\n\nfunc B() {\n\terrors.New(\"a\")\n}\n"})
	wantInit(t, 0, "Recorded 2 findings", "\n1 of them is a comment for another linter, such as //nolint, and golyze run reports each new one.", "golyze explain golyze/foreign-suppression describes it.\n")
	initRepo(t, map[string]string{"go.mod": goMod, "a.go": comments + "\nfunc C() int { return 1 } //nolint:gosec\n"})
	wantInit(t, 0, "Recorded 2 findings", "\n2 of them are comments for other linters, such as //nolint")
}

func TestInitNamesOtherModules(t *testing.T) {
	code := func(pkg string) string {
		return "package " + pkg + "\n\nimport \"errors\"\n\nfunc A() {\n\terrors.New(\"a\")\n}\n"
	}
	mod := func(name string) string { return "module example.com/" + name + "\n\ngo 1.27\n" }
	initGit(t, map[string]string{
		"go.work": "go 1.27\n\nuse (\n\t.\n\t./api\n\t./server\n\t./server/sub\n\t./clean\n)\n",
		"go.mod":  goMod, "a.go": "package m\n",
		"api/go.mod": mod("api"), "api/a.go": code("api"),
		"server/go.mod": mod("server"), "server/a.go": code("server"),
		"server/sub/go.mod": mod("sub"), "server/sub/a.go": code("sub"),
		"clean/go.mod": mod("clean"), "clean/a.go": "package clean\n",
		"own/go.mod": mod("own"), "own/a.go": code("own"), "own/.golyze.yaml": "extends: [golyze:recommended]\n",
		"empty/go.mod": mod("empty"),
	})
	commitAll(t)
	const command = "golyze baseline update './api/...' './server/...' './server/sub/...'\n"
	out := wantInit(t, 0, "of which golyze recorded nothing:\n  api: 1 finding\n  server: 1 finding\n  server/sub: 1 finding\nTo record what is there, run:\n  "+command)
	if strings.Contains(out, "own") || strings.Contains(out, "clean") || strings.Contains(out, "empty") {
		t.Errorf("golyze init named a module with nothing to do:\n%s", out)
	}
	if code, stdout, stderr := run("baseline", "update", "./api/...", "./server/...", "./server/sub/..."); code != 0 {
		t.Errorf("exit %d, %s%s", code, stdout, stderr)
	}
	wantRun(t, "after the command", 0, "0 findings (3 in the baseline not shown)\n", "./...", "./api/...", "./server/...", "./server/sub/...")

	// The workspace does not have own2, which go only loads without it.
	initGit(t, map[string]string{
		"go.work": "go 1.27\n\nuse .\n", "go.mod": goMod, "a.go": "package m\n",
		"own2/go.mod": mod("own2"), "own2/a.go": code("own2"),
	})
	wantInit(t, 0, "  own2: 1 finding\nTo record what is there, run:\n  (cd 'own2' && GOWORK=off golyze baseline update)\n")
	if v, set := os.LookupEnv("GOWORK"); set {
		t.Errorf("golyze init left GOWORK=%s", v)
	}

	// Without the workspace, each module has a command of its own.
	initGit(t, map[string]string{"go.mod": goMod, "a.go": "package m\n", "tools/go.mod": mod("tools"), "tools/a.go": code("tools")})
	wantInit(t, 0, "  tools: 1 finding\nTo record what is there, run:\n  (cd 'tools' && golyze baseline update)\n")
}

// golyze run does not name these modules, but CI can lint them on their own.
func TestInitNamesModulesOutsidePatterns(t *testing.T) {
	const code = "package p\n\nimport \"errors\"\n\nfunc A() {\n\terrors.New(\"a\")\n}\n"
	files := map[string]string{
		"go.work": workspaceOf(".", "./_examples"), "go.mod": goMod + "\nignore ./left\n", "a.go": "package m\n",
		".gitignore": ".cache/\n",
	}
	for _, dir := range []string{
		"_examples", "_examples/in", ".ci/tool", "api",
		"testdata/_a", "_b/testdata/c", "vendor/_d", ".golyze/rules", "left/_e", ".cache/f",
	} {
		files[dir+"/go.mod"], files[dir+"/a.go"] = "module example.com/"+strings.NewReplacer("/", "", "_", "", ".", "").Replace(dir)+"\n\ngo 1.27\n", code
	}
	initGit(t, files)
	wantInit(t, 0, `of which golyze recorded nothing:
  .ci/tool: 1 finding
  _examples: 1 finding
  _examples/in: 1 finding
  api: 1 finding
To record what is there, run:
  golyze baseline update './_examples/...'
  (cd '.ci/tool' && GOWORK=off golyze baseline update)
  (cd '_examples/in' && GOWORK=off golyze baseline update)
  (cd 'api' && GOWORK=off golyze baseline update)
`)
	commitAll(t)
	if code, stdout, stderr := run("baseline", "update", "./_examples/..."); code != 0 {
		t.Errorf("exit %d, %s%s", code, stdout, stderr)
	}
	wantRun(t, "after the command", 0, "0 findings (1 in the baseline not shown)\n", "./_examples/...")
}

// workspaceOf is a go.work that uses these directories.
func workspaceOf(dirs ...string) string {
	return "go 1.27\n\nuse (\n\t" + strings.Join(dirs, "\n\t") + "\n)\n"
}

// The root of a workspace can be in no module.
func TestInitAboveTheModulesOfAWorkspace(t *testing.T) {
	const code = "package p\n\nimport \"errors\"\n\nfunc A() {\n\terrors.New(\"a\")\n}\n"
	mod := func(name string) string { return "module example.com/" + name + "\n\ngo 1.27\n" }
	two := func(more map[string]string) map[string]string {
		out := map[string]string{
			"go.work": workspaceOf("./a", "./b"), "docs/x.md": "",
			"a/go.mod": mod("a"), "a/a.go": code, "b/go.mod": mod("b"), "b/b.go": code,
		}
		maps.Copy(out, more)
		return out
	}
	both := []string{"Recorded 1 finding in a/.golyze/baseline", "Recorded 1 finding in b/.golyze/baseline"}

	t.Run("both modules", func(t *testing.T) {
		initRepo(t, two(nil))
		out := wantInit(t, 0, append(both, "Wrote .golyze.yaml.", "Wrote AGENTS.md.")...)
		if strings.Contains(out, "applies to") {
			t.Errorf("golyze init named a module that it set up:\n%s", out)
		}
		wantRun(t, "after init", 0, "0 findings (2 in the baseline not shown)\n", "./a/...", "./b/...")
	})
	t.Run("from a directory in no module", func(t *testing.T) {
		initRepo(t, two(nil))
		t.Chdir("docs")
		wantInit(t, 0, "Wrote ../.golyze.yaml.", "Recorded 1 finding in ../a/.golyze/baseline", "Recorded 1 finding in ../b/.golyze/baseline")
	})
	t.Run("a module without Go code", func(t *testing.T) {
		initRepo(t, two(map[string]string{"go.work": workspaceOf("./a", "./b", "./c"), "c/go.mod": mod("c")}))
		wantInit(t, 0, both...)
	})
	t.Run("a record and a configuration", func(t *testing.T) {
		initRepo(t, two(map[string]string{
			"go.work": workspaceOf("./a", "./b", "./c"),
			"a/.golyze/baseline/govet/unusedresult.yaml": "\".:B@a.go\": 1\n",
			"c/go.mod": mod("c"), "c/c.go": code, "c/.golyze.yaml": "extends: [golyze:recommended]\n",
		}))
		out := wantInit(t, 0, "Recorded nothing of a, because there is a record in a/.golyze already.", both[1])
		if strings.Contains(out, "c/") {
			t.Errorf("golyze init named a module with a .golyze.yaml of its own:\n%s", out)
		}
	})
	t.Run("a module that go.work does not use", func(t *testing.T) {
		initRepo(t, two(map[string]string{"tools/go.mod": mod("tools"), "tools/a.go": code}))
		wantInit(t, 0, append(both, "applies to modules that go.work does not use, of which golyze recorded nothing:\n  tools: 1 finding\nTo record what is there, run:\n  (cd 'tools' && GOWORK=off golyze baseline update)\n")...)
	})
	t.Run("a module outside", func(t *testing.T) {
		initRepo(t, two(map[string]string{"go.work": "", "w/go.work": workspaceOf("./c", "../b"), "w/c/go.mod": mod("c"), "w/c/c.go": code}))
		if err := os.Remove("go.work"); err != nil {
			t.Fatal(err)
		}
		t.Chdir("w")
		wantInit(t, 0, "Recorded 1 finding in c/.golyze/baseline", "No .golyze.yaml applies to these modules of the workspace:\n  ../b\nTo set them up, run:\n  (cd '../b' && golyze init)\n")
	})
	t.Run("a type error in one", func(t *testing.T) {
		initRepo(t, two(map[string]string{"b/c.go": "package p\n\nfunc F() { x() }\n"}))
		wantInit(t, 1, both[0], "could not analyze 1 package (b) because of the errors above. Once the code compiles, commit it to Git and run golyze baseline update ./b/... to record")
	})
	t.Run("a module that is not there", func(t *testing.T) {
		initRepo(t, two(map[string]string{"go.work": workspaceOf("./a", "./c")}))
		wantRefused(t, 2, "nothing was written")
	})
	t.Run("below a configuration", func(t *testing.T) {
		initRepo(t, map[string]string{
			".golyze.yaml": "rules: {govet/unusedresult: error}\n", "w/go.work": workspaceOf("./a"), "w/a/go.mod": mod("a"), "w/a/a.go": code,
		})
		t.Chdir("w")
		wantRefused(t, 2, "../.golyze.yaml applies to this workspace already: run golyze baseline update './a/...' to record")
	})
}

// What golyze init sets up in one module leaves the others as they were.
func TestInitNamesModulesThatAreNotSetUp(t *testing.T) {
	const code = "package p\n\nimport \"errors\"\n\nfunc A() {\n\terrors.New(\"a\")\n}\n"
	initRepo(t, map[string]string{
		"go.work":  workspaceOf("./a", "./a/in", "./b", "./c"),
		"a/go.mod": "module example.com/a\n\ngo 1.27\n", "a/a.go": code,
		"a/in/go.mod": "module example.com/in\n\ngo 1.27\n", "a/in/a.go": "package in\n",
		"b/go.mod": "module example.com/b\n\ngo 1.27\n", "b/b.go": code,
		"c/go.mod": "module example.com/c\n\ngo 1.27\n", "c/c.go": code, "c/.golyze.yaml": "extends: [golyze:recommended]\n",
	})
	root, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir("a")
	wantInit(t, 0, "No .golyze.yaml applies to these modules of the workspace:\n  ../b\nTo set them up, run:\n  (cd '..' && golyze init)\n")
	t.Chdir(root)
	if out := wantInit(t, 0, "Recorded 1 finding in b/.golyze/baseline"); strings.Count(out, "Recorded") != 1 {
		t.Errorf("golyze init recorded a module again:\n%s", out)
	}
	wantRun(t, "after the command", 0, "0 findings (2 in the baseline not shown)\n", "./a/...", "./b/...")
}

// A .golyze.yaml of its own would drop the rules of the one above.
func TestInitBelowAConfiguration(t *testing.T) {
	initRepo(t, map[string]string{".golyze.yaml": "rules: {govet/unusedresult: error}\n", "sub/go.mod": goMod, "sub/a.go": "package m\n"})
	t.Chdir("sub")
	wantRefused(t, 2, "../.golyze.yaml applies to this module already: run golyze baseline update to record what is there", "nothing was written")
	if code, stdout, stderr := run("init", "--own-config"); code != 0 || !strings.Contains(stdout, "Until now ../.golyze.yaml applied to this module") {
		t.Errorf("exit %d, %s%s", code, stdout, stderr)
	}
	wantFile(t, ".golyze.yaml", initConfig)
}

func TestInitRefuses(t *testing.T) {
	with := func(more map[string]string) map[string]string {
		out := map[string]string{"go.mod": goMod, "a.go": "package m\n", "AGENTS.md": "# A\n"}
		maps.Copy(out, more)
		return out
	}
	for _, c := range []struct {
		name  string
		files map[string]string
		code  int
		want  string
	}{
		{"a .golyze.yaml", with(map[string]string{".golyze.yaml": ""}), 2, ".golyze.yaml already exists"},
		{"another skill", with(map[string]string{codexSkill: "mine\n"}), 2, codexSkill + " exists with other content"},
		{"a type error", with(map[string]string{"b.go": "package m\n\nfunc F() { x() }\n"}), 2, "nothing was written"},
		{"a syntax error", with(map[string]string{"b.go": "package m\n\nfunc (\n"}), 2, "golyze/syntax"},
		{"a file for a directory", with(map[string]string{".agents": ""}), 2, "nothing was written"},
		{"a record that cannot be read", with(map[string]string{".golyze/baseline/govet/unusedresult.yaml": "x: 1\n"}), 2, "nothing was written"},
		{"a rule that cannot be read", with(map[string]string{".golyze/rules/a.yaml": "x: 1\n"}), 2, "nothing was written"},
	} {
		t.Run(c.name, func(t *testing.T) {
			initRepo(t, c.files)
			wantRefused(t, c.code, c.want)
		})
	}
	t.Run("outside a module", func(t *testing.T) {
		initRepo(t, map[string]string{"a.txt": ""})
		wantRefused(t, 2, "there is no go.mod")
	})
	t.Run("a record that cannot be written", func(t *testing.T) {
		if runtime.GOOS == "windows" || os.Geteuid() == 0 {
			t.Skip("the mode of a directory does not stop writes")
		}
		initRepo(t, with(map[string]string{
			"a.go": "package m\n\nimport \"errors\"\n\nfunc A() {\n\terrors.New(\"a\")\n}\n", ".golyze/baseline/.keep": "",
		}))
		if err := os.Chmod(".golyze/baseline", 0o500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(".golyze/baseline", 0o700) })
		wantRefused(t, 2, "nothing was written, so run golyze init again")
	})
}

// The rest is set up and recorded, and golyze baseline update records the package once
// it compiles.
func TestInitWithCodeThatDoesNotCompile(t *testing.T) {
	const old = "package p\n\nimport \"errors\"\n\nfunc A() {\n\terrors.New(\"a\")\n}\n"
	with := func(more map[string]string) map[string]string {
		out := map[string]string{"go.mod": goMod, "ok/a.go": old, "bad/a.go": old, "bad/b.go": "package p\n\nfunc B() { x() }\n"}
		maps.Copy(out, more)
		return out
	}
	const notRecorded = "\ngolyze: fail: errors in the code are not recorded, and golyze run reports them until they are fixed\n"
	const of = "Recorded 1 finding in .golyze/baseline"

	t.Run("a type error", func(t *testing.T) {
		initGit(t, with(nil))
		commitAll(t)
		wantInit(t, 1, "are not recorded, and hide other findings of their packages:\nbad/b.go:3:12: undefined: x",
			"Wrote .golyze.yaml.", "Wrote "+claudeSkill, "Wrote "+codexSkill, "Wrote AGENTS.md.", of,
			"\nNot all is recorded: golyze could not analyze 1 package (bad) because of the errors above. Once the code compiles, run golyze baseline update to record what is there."+notRecorded)
		if code, stdout, _ := run("run"); code != 1 || !strings.Contains(stdout, "undefined: x") {
			t.Errorf("golyze run after init: exit %d\n%s", code, stdout)
		}
		if err := os.WriteFile("bad/b.go", []byte("package p\n\nfunc B() {}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if code, stdout, stderr := run("baseline", "update"); code != 0 {
			t.Errorf("exit %d, %s%s", code, stdout, stderr)
		}
		wantRun(t, "after the update", 0, "0 findings (2 in the baseline not shown)\n", "./...")
	})
	t.Run("before the first commit", func(t *testing.T) {
		initGit(t, with(nil))
		wantInit(t, 1, "Once the code compiles, commit it to Git and run golyze baseline update to record")
	})
	t.Run("only in tests", func(t *testing.T) {
		initGit(t, with(map[string]string{"bad/b.go": "package p\n", "bad/b_test.go": "package p_test\n\nfunc B() { x() }\n"}))
		wantInit(t, 1, "Recorded 2 findings", "could not analyze 1 package (tests of bad)")
	})
	// golyze analyzes such a package all the same.
	t.Run("an embedded file that is not there", func(t *testing.T) {
		initGit(t, with(map[string]string{"bad/b.go": "package p\n\nimport _ \"embed\"\n\n//go:embed dist\nvar B string\n"}))
		out := wantInit(t, 1, "golyze: errors in the code are not recorded:\nbad/b.go:5:12: pattern dist: no matching files found", "Recorded 2 findings", notRecorded)
		if strings.Contains(out, "Not all is recorded") {
			t.Errorf("golyze init names a package that it recorded:\n%s", out)
		}
		commitAll(t)
		if code, stdout, stderr := run("baseline", "update"); code != 1 || stdout != "golyze: fail: errors in the code are not recorded\n" {
			t.Errorf("exit %d, %s%s", code, stdout, stderr)
		}
	})
	t.Run("a build tag that is not set", func(t *testing.T) {
		initGit(t, with(map[string]string{"bad/x.go": "//go:build e2e\n\npackage p\n\nfunc x() {}\n"}))
		wantRefused(t, 2, "nothing was written; run golyze init again with the build tags named above")
	})
}

func TestInitAgents(t *testing.T) {
	for _, c := range []struct{ name, before, after string }{
		{"a paragraph", "# A\n\ntext\n", "# A\n\ntext\n" + initAgentsLine + "\n"},
		{"no last newline", "text", "text\n" + initAgentsLine},
		{"CRLF", "# A\r\ntext\r\n", "# A\r\ntext\r\n" + initAgentsLine + "\r\n"},
		{"CRLF and no last newline", "# A\r\ntext", "# A\r\ntext\r\n" + initAgentsLine},
		{"empty", "", initAgentsLine + "\n"},
		{"the line", "a\n" + initAgentsLine + "\r\nb\n", "a\n" + initAgentsLine + "\r\nb\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			initRepo(t, map[string]string{"go.mod": goMod, "a.go": "package m\n", "AGENTS.md": c.before})
			wantInit(t, 0)
			wantFile(t, "AGENTS.md", c.after)
		})
	}
}

// A skill that git checked out with other line endings is the same skill.
func TestInitSkillWithCRLF(t *testing.T) {
	crlf := strings.ReplaceAll(string(initSkill), "\n", "\r\n")
	initRepo(t, map[string]string{"go.mod": goMod, "a.go": "package m\n", claudeSkill: crlf})
	wantInit(t, 0, "Wrote "+codexSkill)
	wantFile(t, claudeSkill, crlf)
}

func TestInitWritesNothingThroughALink(t *testing.T) {
	link := func(t *testing.T, to, name string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(to, name); err != nil {
			t.Skip(err)
		}
	}
	code := map[string]string{"go.mod": goMod, "a.go": "package m\n"}
	t.Run("AGENTS.md", func(t *testing.T) {
		initRepo(t, code)
		put(t, map[string]string{"CLAUDE.md": "c\n"})
		link(t, "CLAUDE.md", "AGENTS.md")
		wantInit(t, 0, "Did not add a line to AGENTS.md, because it is a symbolic link", initAgentsLine)
		wantFile(t, "CLAUDE.md", "c\n")
	})
	t.Run("AGENTS.md outside, nowhere", func(t *testing.T) {
		initRepo(t, code)
		out := filepath.Join(t.TempDir(), "AGENTS.md")
		link(t, out, "AGENTS.md")
		wantInit(t, 0, "Did not add a line")
		if _, err := os.Lstat(out); err == nil {
			t.Error("golyze init wrote through the link")
		}
	})
	// The skills of one agent are often a link to those of the other.
	for _, c := range []struct{ to, name, written string }{
		{"../.agents/skills", ".claude/skills", codexSkill},
		{"../.claude/skills", ".agents/skills", claudeSkill},
	} {
		t.Run(c.name+" to the other", func(t *testing.T) {
			initRepo(t, code)
			link(t, c.to, c.name)
			if out := wantInit(t, 0, "Wrote "+c.written); strings.Contains(out, "symbolic link") {
				t.Errorf("golyze init printed\n%s", out)
			}
			wantFile(t, claudeSkill, string(initSkill))
			wantFile(t, codexSkill, string(initSkill))
		})
	}
	t.Run("skills elsewhere", func(t *testing.T) {
		initRepo(t, code)
		out := t.TempDir()
		link(t, out, ".claude")
		wantInit(t, 0, "Did not write "+claudeSkill+", because .claude is a symbolic link", "Wrote "+codexSkill)
		if got := files(t, out); len(got) != 1 {
			t.Errorf("golyze init wrote through the link: %q", got)
		}
	})
	t.Run(".golyze", func(t *testing.T) {
		initRepo(t, map[string]string{"go.mod": goMod, "a.go": "package m\n\nimport \"errors\"\n\nfunc A() {\n\terrors.New(\"a\")\n}\n"})
		link(t, t.TempDir(), ".golyze")
		wantRefused(t, 2, "nothing was written")
	})
	t.Run(".golyze.yaml", func(t *testing.T) {
		initRepo(t, code)
		link(t, "nowhere", ".golyze.yaml")
		wantRefused(t, 2, ".golyze.yaml already exists")
	})
}

// Between the checks and the writes is the lint, in which anything can happen.
func TestInitWriteChecksAgain(t *testing.T) {
	for _, c := range []struct {
		name   string
		change func(t *testing.T)
		want   string
	}{
		{"AGENTS.md has grown", func(t *testing.T) { put(t, map[string]string{"AGENTS.md": "a\nb\n"}) }, "AGENTS.md changed while golyze ran"},
		{"a file is there", func(t *testing.T) { put(t, map[string]string{".golyze.yaml": "mine\n"}) }, ".golyze.yaml exists already"},
		{"AGENTS.md is a link", func(t *testing.T) {
			out := filepath.Join(t.TempDir(), "out")
			put(t, map[string]string{out: "a\n"})
			if err := os.Remove("AGENTS.md"); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(out, "AGENTS.md"); err != nil {
				t.Skip(err)
			}
		}, "AGENTS.md is no regular file"},
		{"a directory is a link", func(t *testing.T) {
			if err := os.Symlink(t.TempDir(), ".claude"); err != nil {
				t.Skip(err)
			}
		}, ".claude is no directory, and golyze writes through no symbolic link"},
	} {
		t.Run(c.name, func(t *testing.T) {
			initRepo(t, map[string]string{"go.mod": goMod, "AGENTS.md": "a\n"})
			root, err := os.Getwd()
			if err == nil {
				root, err = filepath.EvalSymlinks(root)
			}
			if err != nil {
				t.Fatal(err)
			}
			plan, err := planInit(initPlace{top: root, modules: []string{root}}, root, relativeTo(root), false)
			if err != nil {
				t.Fatal(err)
			}
			c.change(t)
			before := files(t, ".")
			if err := plan.write(nil); err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("write: %v, want %q", err, c.want)
			}
			if after := files(t, "."); !maps.Equal(before, after) {
				t.Errorf("write changed the files:\n%q\nbefore\n%q", after, before)
			}
		})
	}
}

// The golyze with the Go rules lints all of the module, wherever in it golyze
// init runs.
func TestInitWithGoRulesFromASubdirectory(t *testing.T) {
	bin := goRuleModule(t, `package rules

import "golang.org/x/tools/go/analysis"

var Analyzers = []*analysis.Analyzer{{Name: "r", Doc: "r", Run: func(p *analysis.Pass) (any, error) {
	for _, f := range p.Files {
		p.Reportf(f.Package, "found")
	}
	return nil, nil
}}}
`)
	if err := os.MkdirAll("sub", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(".golyze", "sub/.golyze"); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(".golyze.yaml", "sub/.golyze.yaml"); err != nil {
		t.Fatal(err)
	}
	put(t, map[string]string{"sub/s.go": "package sub\n", "other/o.go": "package other\n"})
	t.Chdir("other")
	for _, args := range [][]string{{"init"}, {"run"}} {
		if out, err := exec.Command(bin, args...).CombinedOutput(); err != nil {
			t.Fatalf("golyze %s: %v\n%s", args[0], err, out)
		}
	}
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
			wantInit(t, 0, "Recorded 1 finding")
			wantRun(t, "after init", 0, "0 findings (1 in the baseline not shown)\n")
		})
	}
}
