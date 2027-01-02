package cli

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// updateTarget is what follows the command that golyze prints, which repeats the targets.
var updateTarget = regexp.MustCompile(`(golyze baseline update)[^;)\n]*`)

// Every way to name the same code gives the same result: the findings, the notes, the
// exit code and the record. In the change, a recorded finding of a is gone and another
// one has moved, and b and c have a new one each. go.work names c by a link.
func TestSpellingsOfTheSameCode(t *testing.T) {
	const recorded = "import \"errors\"\n\nfunc Old() { errors.New(\"old\") }\n"
	added := recorded + "\nfunc New() { errors.New(\"new\") }\n"
	files := map[string]string{"go.work": "go 1.25\n\nuse (\n\t./a\n\t./b\n\t./c\n)\n"}
	for name, dir := range map[string]string{"a": "a", "b": "b", "c": "dirs/c"} {
		files[dir+"/go.mod"] = "module example.com/" + name + "\n\ngo 1.25\n"
		files[dir+"/.golyze.yaml"] = "rules:\n  govet/unusedresult: error\n"
		files[dir+"/x.go"] = "package x\n\n" + recorded
		files[dir+"/p/p.go"] = "package p\n\n" + recorded
	}
	module(t, files)
	t.Setenv("GOWORK", "")
	t.Setenv("GOLYZE_STATE", t.TempDir())
	git(t, "init", "-q", "-b", "main")
	link(t, map[string]string{"c": "dirs/c"})
	root, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a", "b", "dirs/c"} {
		t.Chdir(filepath.Join(root, name))
		if code, stdout, stderr := run("baseline", "update"); code != 0 && code != 2 {
			t.Fatalf("exit %d\n%s%s", code, stdout, stderr)
		}
	}
	t.Chdir(root)
	commitAll(t)
	for _, name := range []string{"a", "b", "c"} {
		t.Chdir(filepath.Join(root, name))
		if code, stdout, stderr := run("baseline", "update", "--base=HEAD"); code != 0 {
			t.Fatalf("exit %d\n%s%s", code, stdout, stderr)
		}
	}
	t.Chdir(root)
	commitAll(t)
	above := t.TempDir()
	link(t, map[string]string{filepath.Join(above, "module"): filepath.Join(root, "a")})
	put(t, map[string]string{
		"a/x.go": "package x\n", "a/p/p.go": "package p\n\n" + strings.Replace(recorded, "Old", "Renamed", 1),
		"b/x.go": "package x\n\n" + added, "dirs/c/p/p.go": "package p\n\n" + added,
	})

	const (
		findings   = "run"
		sinceHead  = "run --new=HEAD"
		ofBaseline = "baseline --findings"
		update     = "baseline update --base=HEAD"
	)
	type spelling struct{ dir, targets string }
	in := func(dir string, targets ...string) (out []spelling) {
		for _, t := range targets {
			out = append(out, spelling{dir, t})
		}
		return out
	}
	// The slow commands are only where one of them was wrong when run was not.
	for name, same := range map[string]struct {
		commands  []string
		spellings []spelling
	}{
		"workspace":         {[]string{findings, ofBaseline}, in(root, "work", "./a/... ./b/... ./c/...", "example.com/a/... example.com/b/... example.com/c/...")},
		"module":            {[]string{findings, sinceHead}, in(root, "./a/...", "a/...", "example.com/a/...")},
		"linked":            {[]string{findings, sinceHead}, in(root, "./c/...", "example.com/c/...", "dirs/c/...")},
		"package":           {[]string{findings}, in(root, "./a/p", "a/p/", "example.com/a/p", root+"/a/p")},
		"file":              {[]string{findings}, in(root, "./b/x.go", "b/x.go", root+"/b/x.go", "./a/../b/x.go")},
		"working directory": {[]string{findings, sinceHead, update}, []spelling{{root + "/a", ""}, {above + "/module", ""}}},
	} {
		for _, command := range same.commands {
			var want string
			for i, s := range same.spellings {
				t.Chdir(s.dir)
				_, stdout, stderr := run(append(strings.Fields(command), strings.Fields(s.targets)...)...)
				got := updateTarget.ReplaceAllString(stdout+stderr, "$1")
				t.Chdir(root)
				if command == update {
					for _, name := range []string{"a", "b", "dirs/c"} {
						record := filepath.Join(name, ".golyze", "baseline", "govet", "unusedresult.yaml")
						data, err := os.ReadFile(record)
						if err != nil {
							t.Fatal(err)
						}
						got += record + "\n" + string(data)
					}
					git(t, "checkout", "-q", "--", "a/.golyze", "b/.golyze", "dirs/c/.golyze")
				}
				if i == 0 {
					want = got
				} else if got != want {
					t.Errorf("%s: golyze %s %s in %s:\n%s\nbut with %s in %s:\n%s", name, command, s.targets, s.dir, got, same.spellings[0].targets, same.spellings[0].dir, want)
				}
			}
		}
	}
}
