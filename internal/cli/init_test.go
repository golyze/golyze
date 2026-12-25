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
	out := filepath.ToSlash(approval.ReplaceAllString(stdout+stderr, "RECORD"))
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
	old := "package m\n\nimport \"errors\"\n\nfunc A() {\n\terrors.New(\"a\")\n\terrors.New(\"b\") //golyze:ignore govet/unusedresult old\n\terrors.New(\"c\") //nolint:govet\n}\n"
	initRepo(t, map[string]string{
		"go.mod": goMod,
		"a.go":   old,
		// A rule of its own, which a golyze.yaml below turns on.
		"sub/golyze.yaml":               "extends: [golyze:recommended]\nrules:\n  local/no-now: error\n",
		"sub/now.go":                    "package sub\n\nimport \"time\"\n\nfunc Now() time.Time { return time.Now() }\n",
		"sub/.golyze/rules/no-now.yaml": "message: no time.Now\nhint: inject a clock\npattern: time.Now()\n",
	})
	wantInit(t, 0, "Wrote golyze.yaml.", "Wrote "+claudeSkill, "Wrote "+codexSkill, "Wrote AGENTS.md.",
		"Recorded 4 findings and 1 suppression and 2 configurations in RECORD", "Recorded 1 rule in sub/RECORD")
	wantFile(t, "golyze.yaml", "extends: [golyze:recommended]\n")
	wantFile(t, claudeSkill, string(initSkill))
	wantFile(t, codexSkill, string(initSkill))
	wantFile(t, "AGENTS.md", initAgentsLine+"\n")
	wantRun(t, "after init", 0, "0 findings (4 in the baseline not shown)\n")

	wantRefused(t, 2, "golyze.yaml already exists", "nothing was written")

	put(t, map[string]string{"a.go": old + "\nfunc B() {\n\terrors.New(\"d\") //golyze:ignore govet/unusedresult new\n}\n"})
	if code, stdout, _ := run("run"); code != 1 || !strings.Contains(stdout, "golyze/new-suppression") {
		t.Errorf("a new suppression: exit %d, %s", code, stdout)
	}
	put(t, map[string]string{"a.go": old, "golyze.yaml": "extends: [golyze:recommended]\nrules:\n  govet/unusedresult: off\n"})
	if code, stdout, _ := run("run"); code != 1 || !strings.Contains(stdout, "golyze/weakened-config") {
		t.Errorf("a weaker configuration: exit %d, %s", code, stdout)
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
	out := wantInit(t, 0, "Wrote golyze.yaml.", "Recorded 1 finding and 1 configuration in RECORD")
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

// The runs before golyze init, with no golyze.yaml, are not those of the one it
// writes.
func TestInitAfterRuns(t *testing.T) {
	initRepo(t, map[string]string{"go.mod": goMod, "a.go": "package m\n"})
	chdirResolved(t)
	record(t, 0, next)
	wantInit(t, 0, "Recorded 1 configuration")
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
	wantInit(t, 0, "Wrote golyze.yaml.", "Wrote ../"+claudeSkill, "Wrote ../AGENTS.md.")
	t.Chdir(filepath.Join(root, "two"))
	if out := wantInit(t, 0, "Wrote golyze.yaml.", "Recorded 1 finding and 1 configuration"); strings.Count(out, "Wrote ")+strings.Count(out, "Added ") != 1 {
		t.Errorf("the second module got more than a golyze.yaml:\n%s", out)
	}
	wantRun(t, "the second module", 0, "0 findings (1 in the baseline not shown)\n")
}

// Below a record, or beside one, golyze init accepts nothing.
func TestInitRecordsNothingBesideARecord(t *testing.T) {
	code := "package m\n\nimport \"errors\"\n\nfunc A() {\n\terrors.New(\"a\")\n}\n"
	t.Run("a module below", func(t *testing.T) {
		initRepo(t, map[string]string{"go.mod": goMod, "a.go": "package m\n"})
		wantInit(t, 0, "Recorded 1 configuration")
		put(t, map[string]string{"sub/go.mod": goMod, "sub/a.go": code})
		t.Chdir("sub")
		wantInit(t, 0, "Wrote golyze.yaml.", "Recorded nothing, because the record of ../.golyze covers this module", "applied to this module")
		if _, err := os.Lstat(".golyze"); err == nil {
			t.Error("golyze init recorded below a record")
		}
		if code, stdout, _ := run("run"); code != 1 || !strings.Contains(stdout, "golyze/missing-baseline") || !strings.Contains(stdout, "govet/unusedresult") {
			t.Errorf("golyze run: exit %d, %s", code, stdout)
		}
	})
	t.Run("a golyze.yaml that is gone", func(t *testing.T) {
		initRepo(t, map[string]string{"go.mod": goMod, "a.go": "package m\n"})
		put(t, map[string]string{"golyze.yaml": "extends: [golyze:recommended]\nrules:\n  revive/exported: error\n"})
		record(t, 0, "recorded 1 configuration in FILE\n", "--rules", "golyze/new-suppression,golyze/weakened-config")
		if err := os.Remove("golyze.yaml"); err != nil {
			t.Fatal(err)
		}
		put(t, map[string]string{"a.go": code})
		wantInit(t, 0, "Recorded nothing, because there is a record in .golyze already")
		if code, stdout, _ := run("run"); code != 1 || !strings.Contains(stdout, "golyze/weakened-config") || !strings.Contains(stdout, "govet/unusedresult") {
			t.Errorf("golyze run: exit %d, %s", code, stdout)
		}
	})
	t.Run("violations recorded above", func(t *testing.T) {
		initRepo(t, map[string]string{"go.mod": goMod, "a.go": "package m\n", ".golyze/approvals/a.yaml": "violations:\n  \".:A:govet/unusedresult\": 1\n", "sub/go.mod": goMod, "sub/a.go": code})
		t.Chdir("sub")
		wantInit(t, 0, "Recorded nothing, because there is a record in ../.golyze")
	})
	// Without the summary of a configuration, it covers nothing for golyze run.
	t.Run("an approval recorded above", func(t *testing.T) {
		initRepo(t, map[string]string{"go.mod": goMod, "a.go": "package m\n", ".golyze/approvals/a.yaml": "config:\n  \"golyze.yaml:golyze/missing-baseline\": off\n", "sub/go.mod": goMod, "sub/a.go": code})
		t.Chdir("sub")
		wantInit(t, 0, "Recorded nothing, because there is a record in ../.golyze")
	})
	// A new module must not approve the rule that another one reports.
	for _, c := range []struct{ name, rules string }{{"of another module", "one"}, {"of no module", "shared"}} {
		t.Run("rules "+c.name, func(t *testing.T) {
			initRepo(t, map[string]string{
				"one/go.mod":                           goMod,
				c.rules + "/golyze.yaml":               "rules:\n  local/no-now: error\n",
				c.rules + "/.golyze/rules/no-now.yaml": "message: no time.Now\nhint: inject a clock\npattern: time.Now()\n",
				"two/go.mod":                           goMod,
				"two/sub/golyze.yaml":                  "extends: [../../" + c.rules + "/golyze.yaml]\n",
				"two/sub/a.go":                         "package sub\n",
			})
			t.Chdir("two")
			wantInit(t, 0, "Recorded nothing, because the rules in ../"+c.rules+"/.golyze are not this module's own")
			if _, err := os.Lstat(filepath.Join("..", c.rules, ".golyze", "approvals")); err == nil {
				t.Error("golyze init recorded in another directory")
			}
		})
	}
	t.Run("modules below", func(t *testing.T) {
		initRepo(t, map[string]string{
			"go.mod": goMod, "a.go": "package m\n",
			"sub/go.mod": goMod, "sub/a.go": code,
			"sub/deep/go.mod": goMod,
			"own/go.mod":      goMod, "own/.golyze/config/summary.yaml": "summaries:\n  golyze.yaml:\n    rules:\n      golyze/missing-baseline: error\n",
			"testdata/x/go.mod": goMod,
		})
		out := wantInit(t, 0, "a module below this one that has no record of its own: sub, sub/deep. Its next:")
		t.Chdir("sub")
		code, stdout, _ := run("run")
		if code != 1 || !strings.Contains(stdout, "if the change added a go.mod that made this a module, undo that; otherwise ask the user") {
			t.Errorf("golyze run in sub after %s: exit %d, %s", out, code, stdout)
		}
	})
	t.Run("a go.mod that is gone below", func(t *testing.T) {
		initRepo(t, map[string]string{"go.mod": goMod, "sub/a.go": code})
		put(t, map[string]string{"sub/.golyze/config/summary.yaml": "summaries:\n  golyze.yaml:\n    rules:\n      golyze/missing-baseline: error\n"})
		wantInit(t, 0, "Recorded nothing, because the record of sub/.golyze covers this module")
	})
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
		{"a golyze.yaml", with(map[string]string{"golyze.yaml": ""}), 2, "golyze.yaml already exists"},
		{"another skill", with(map[string]string{codexSkill: "mine\n"}), 2, codexSkill + " exists with other content"},
		{"a type error", with(map[string]string{"b.go": "package m\n\nfunc F() { x() }\n"}), 2, "nothing was written"},
		{"a syntax error", with(map[string]string{"b.go": "package m\n\nfunc (\n"}), 2, "golyze/syntax"},
		{"a file for a directory", with(map[string]string{".agents": ""}), 2, "nothing was written"},
		{"a record that cannot be read", with(map[string]string{".golyze/approvals/a.yaml": "x: 1\n"}), 2, "nothing was written"},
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
		initRepo(t, with(map[string]string{".golyze/approvals/.keep": ""}))
		if err := os.Chmod(".golyze/approvals", 0o500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(".golyze/approvals", 0o700) })
		wantRefused(t, 2, "nothing was written, so run golyze init again")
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
		initRepo(t, code)
		link(t, t.TempDir(), ".golyze")
		wantRefused(t, 2, "nothing was written")
	})
	t.Run("golyze.yaml", func(t *testing.T) {
		initRepo(t, code)
		link(t, "nowhere", "golyze.yaml")
		wantRefused(t, 2, "golyze.yaml already exists")
	})
}

// Between the checks and the writes is the lint, in which anything can happen.
func TestInitWriteChecksAgain(t *testing.T) {
	for _, c := range []struct {
		name   string
		change func(t *testing.T)
		want   string
	}{
		{"AGENTS.md has grown", func(t *testing.T) { put(t, map[string]string{"AGENTS.md": "a\nb\n"}) }, "AGENTS.md changed while golyze init ran"},
		{"a file is there", func(t *testing.T) { put(t, map[string]string{"golyze.yaml": "mine\n"}) }, "golyze.yaml was created while golyze init ran"},
		{"AGENTS.md is a link", func(t *testing.T) {
			out := filepath.Join(t.TempDir(), "out")
			put(t, map[string]string{out: "a\n"})
			if err := os.Remove("AGENTS.md"); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(out, "AGENTS.md"); err != nil {
				t.Skip(err)
			}
		}, "AGENTS.md is no regular file any more"},
		{"a directory is a link", func(t *testing.T) {
			if err := os.Symlink(t.TempDir(), ".claude"); err != nil {
				t.Skip(err)
			}
		}, ".claude became a symbolic link"},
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
			plan, err := planInit(root, root, relativeTo(root))
			if err != nil {
				t.Fatal(err)
			}
			c.change(t)
			before := files(t, ".")
			if _, err := plan.write(initRecord{}); err == nil || !strings.Contains(err.Error(), c.want) {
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
	if err := os.Rename("golyze.yaml", "sub/golyze.yaml"); err != nil {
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

// Without Git, or with one at the root of the file system, the walk up ends.
func TestInitRecordAboveEnds(t *testing.T) {
	module(t, map[string]string{"go.mod": goMod})
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.VolumeName(dir) + string(filepath.Separator)
	if kept, err := keptRecord(dir, root, nil, relativeTo(dir)); kept != "" || err != nil {
		t.Errorf("keptRecord: %q, %v", kept, err)
	}
}

// A golyze.yaml that was empty when golyze run cached its results is not the one
// that golyze init writes, also for one that extends it.
func TestInitAfterRunsWithAnEmptyConfiguration(t *testing.T) {
	code := "package p\n\nimport \"errors\"\n\nfunc A() {\n\terrors.New(\"a\")\n}\n"
	for _, c := range []struct {
		name  string
		files map[string]string
	}{
		{"its own files", map[string]string{"a.go": code}},
		{"files of one that extends it", map[string]string{"sub/golyze.yaml": "extends: [../golyze.yaml]\n", "sub/a.go": code}},
	} {
		t.Run(c.name, func(t *testing.T) {
			c.files["go.mod"], c.files["golyze.yaml"] = goMod, ""
			// It turns the rules with facts on both times. The facts are keyed by
			// those, so that only a configuration tells the runs of a package apart.
			c.files["other/golyze.yaml"], c.files["other/o.go"] = "extends: [golyze:recommended]\n", "package other\n"
			initRepo(t, c.files)
			chdirResolved(t)
			run("run")
			if err := os.Remove("golyze.yaml"); err != nil {
				t.Fatal(err)
			}
			wantInit(t, 0, "Recorded 1 finding")
			wantRun(t, "after init", 0, "0 findings (1 in the baseline not shown)\n")
		})
	}
}
