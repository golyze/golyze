package cli

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const unreadNote = "golyze: golyze.yaml is not read: rename it to .golyze.yaml\n"

func TestCommandsNameAConfigurationThatIsNotRead(t *testing.T) {
	repository(t, map[string]string{
		"go.mod":      "module example.com/m\n\ngo 1.27\n",
		"golyze.yaml": "rules: {staticcheck/S1002: error}\n",
		"a.go":        "package m\n\n" + boolComparison,
	})
	for _, args := range [][]string{{"config", "show", "a.go"}, {"explain", "staticcheck/S1002"}, {"baseline"}, {"baseline", "update"}} {
		if code, _, stderr := run(args...); code != 0 || strings.Count(stderr, unreadNote) != 1 {
			t.Errorf("%v: exit %d, stderr %q", args, code, stderr)
		}
	}
	if err := os.Rename("golyze.yaml", "other.yaml"); err != nil {
		t.Fatal(err)
	}
	put(t, map[string]string{"golyze.yaml": "rules: {}\n"})
	if _, _, stderr := run("config", "show", "--config=other.yaml", "a.go"); strings.Contains(stderr, "is not read") {
		t.Errorf("with --config: %q", stderr)
	}
}

func TestInitRefusesBesideAConfigurationThatIsNotRead(t *testing.T) {
	initRepo(t, map[string]string{"golyze.yml": "rules: {}\n", "sub/go.mod": goMod, "sub/a.go": "package m\n"})
	t.Chdir("sub")
	wantInit(t, 2, "golyze: ../golyze.yml is not read: rename it to .golyze.yaml, or remove it; nothing was written\n")
	if _, err := os.Stat(".golyze.yaml"); err == nil {
		t.Error("golyze init wrote a .golyze.yaml")
	}
	if code, _, stderr := run("init", "--own-config"); code != 0 {
		t.Errorf("--own-config: exit %d, %s", code, stderr)
	}
}

func TestMissingExtendsNamesItsEntry(t *testing.T) {
	module(t, map[string]string{
		"go.mod": "module example.com/m\n\ngo 1.27\n", "a.go": "package m\n",
		".golyze.yaml": "extends:\n  - ./base.yaml\n", "base.yaml": "extends:\n  - golyze:recommended\n  - ./gone.yaml\n",
	})
	code, _, stderr := run("run")
	if want := `base.yaml:3: extends "./gone.yaml": open `; code != 2 || !strings.Contains(stderr, want) || strings.Count(stderr, "extends") != 1 {
		t.Errorf("exit %d, stderr %q, want %q", code, stderr, want)
	}
}

func TestInitUpdatesTheSkillsOfAnEarlierGolyze(t *testing.T) {
	old := string(oldInitSkill)
	if !strings.Contains(old, "or changing golyze.yaml.") {
		t.Fatalf("not the skill of v0.0.7:\n%s", old)
	}
	initRepo(t, map[string]string{"go.mod": goMod, "a.go": "package m\n", ".golyze.yaml": "rules: {}\n", claudeSkill: old})
	out := wantInit(t, 0, "Updated "+claudeSkill+", which was from an older golyze.\nDid nothing else, because .golyze.yaml applies here already.\n")
	if strings.Contains(out, "Wrote") || read(t, claudeSkill) != string(initSkill) {
		t.Errorf("%s\n%s", out, read(t, claudeSkill))
	}
	wantInit(t, 2, ".golyze.yaml already exists")

	put(t, map[string]string{claudeSkill: old})
	if err := os.Remove(".golyze.yaml"); err != nil {
		t.Fatal(err)
	}
	wantInit(t, 0, "Wrote .golyze.yaml.", "Updated "+claudeSkill+", which was from an older golyze.\n")
}

func TestBaselineUpdateNamesWhatGitIgnores(t *testing.T) {
	const two = "package m\n\nfunc F(b bool) bool { return b == true }\n\nfunc G(x interface{}) {}\n"
	for name, tc := range map[string]struct{ ignore, want string }{
		"one rule": {"staticcheck/\n", "git ignores .golyze/baseline/staticcheck/S1002.yaml, by the pattern staticcheck/ in .gitignore:1. Without it, golyze run reports"},
		"files":    {"*.yaml\n!/.golyze.yaml\n", "git ignores .golyze/baseline/modernize/any.yaml and 1 other file of the record, by the pattern *.yaml in .gitignore:1."},
		"all":      {".golyze/\n", "git ignores .golyze/baseline, by the pattern .golyze/ in .gitignore:1."},
	} {
		t.Run(name, func(t *testing.T) {
			repository(t, map[string]string{"go.mod": goMod, "a.go": two, ".gitignore": tc.ignore, ".golyze.yaml": "rules: {staticcheck/S1002: error, modernize/any: error}\n"})
			code, stdout, stderr := run("baseline", "update")
			if code != 0 || strings.Count(stderr, "git ignores") != 1 || !strings.Contains(stderr, tc.want) {
				t.Errorf("exit %d\n%s%s", code, stdout, stderr)
			}
			// It has written nothing.
			if _, _, stderr := run("baseline", "update"); strings.Contains(stderr, "git ignores") {
				t.Errorf("again: %s", stderr)
			}
		})
	}
}

func TestLSPNamesAConfigurationThatIsNotRead(t *testing.T) {
	module(t, map[string]string{"go.mod": goMod, "sub/a.go": "package sub\n", "golyze.yaml": "rules: {}\n"})
	dir := workingDir(t)
	path := filepath.Join(dir, "sub/a.go")
	e := startEditor(t, "", false, dir)
	e.opens(path, "package sub\n")
	e.settle()
	want := "golyze: " + filepath.Join(dir, "golyze.yaml") + " is not read: rename it to .golyze.yaml"
	if !slices.Contains(e.messages, want) {
		t.Errorf("messages %q, want %q", e.messages, want)
	}
	n := len(e.messages)
	e.saves(path, "package sub\n")
	e.settle()
	if len(e.messages) != n {
		t.Errorf("said again: %q", e.messages)
	}
}
