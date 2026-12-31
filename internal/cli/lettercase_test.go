package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/golyze/golyze/internal/lettercase/lettercasetest"
)

// caseless skips a test where the file system tells letter cases apart, as most do
// that are not of macOS or Windows.
func caseless(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	lettercasetest.Need(t, filepath.Join(dir, "A"))
}

func renameTo(t *testing.T, names ...string) {
	t.Helper()
	for i := range names[1:] {
		if err := os.Rename(names[i], names[i+1]); err != nil {
			t.Fatal(err)
		}
	}
}

// importRenamedLib has app import lib as Lib: go refuses a module that has a
// package under one letter case and imports it under another.
func importRenamedLib(t *testing.T) {
	t.Helper()
	src, err := os.ReadFile("app/app.go")
	if err != nil {
		t.Fatal(err)
	}
	put(t, map[string]string{"app/app.go": strings.Replace(string(src), "example.com/m/lib", "example.com/m/Lib", 1)})
}

// A path is the same in every letter case that finds it.
func TestRunInAnotherLetterCase(t *testing.T) {
	caseless(t)
	recordedRepo(t, remove("A", "a"), 1)
	const hidden = "0 findings (1 in the baseline not shown)\n"
	wantRun(t, "a directory", 0, hidden, "./LIB")
	wantRun(t, "a file", 0, hidden, "Lib/LIB.go")
	wantRun(t, "a pattern", 0, hidden, "./LIB/...")
	put(t, map[string]string{"lib/new.go": "package lib\n\nimport \"errors\"\n" + remove("New", "x")})
	wantSinceHead(t, 1, "lib/new.go:6 govet/unusedresult\n1 new since HEAD (1 existing not shown)\n", "./LIB")
	t.Chdir("LIB")
	wantSinceHead(t, 1, "new.go:6 govet/unusedresult\n1 new since HEAD (1 existing not shown)\n")
}

// The record of a directory moves with a rename that changes its letter case only.
func TestBaselineUpdateAfterAnotherLetterCase(t *testing.T) {
	caseless(t)
	recordedRepo(t, remove("A", "a"), 1)
	git(t, "mv", "lib", "tmp")
	git(t, "mv", "tmp", "Lib")
	importRenamedLib(t)
	updates(t, 0, lowered+"1 moved\n"+matches, "Lib:A@lib.go:govet/unusedresult 1\n")
}

// git shows a file by the name of its index, which can have another letter case.
func TestRunNewAfterAnotherLetterCase(t *testing.T) {
	caseless(t)
	recordedRepo(t, remove("A", "a"), 1)
	put(t, map[string]string{"lib/lib.go": libHead + remove("A", "a") + remove("B", "b")})
	renameTo(t, "lib/lib.go", "lib/LIB.go")
	renameTo(t, "lib", "tmp", "Lib")
	importRenamedLib(t)
	wantSinceHead(t, 1, "Lib/LIB.go:12 govet/unusedresult\n"+
		uncovered+inOldElsewhere("1 finding", "govet/unusedresult 1")+
		"1 new since HEAD (1 existing not shown)\n")
}

// A configuration is compared with its own from before, however it is named.
func TestWeakerInAnotherLetterCase(t *testing.T) {
	caseless(t)
	ownGit(t)
	const on, off = "rules:\n  govet/assign: error\n", "rules:\n  govet/assign: off\n"
	weaker := func(want string, args ...string) {
		t.Helper()
		code, stdout, stderr := run(append([]string{"run", "--new=HEAD"}, args...)...)
		var got []string
		for line := range strings.Lines(stdout) {
			if strings.HasPrefix(line, "weaker: ") {
				got = append(got, line)
			}
		}
		if out := strings.Join(got, ""); code != 0 || out != want {
			t.Errorf("exit %d\n%swant\n%sstderr: %s", code, out, want, stderr)
		}
	}
	module(t, map[string]string{
		"go.mod": goMod, "a.go": "package m\n", ".golyze.yaml": "extends: [./CI/base.yaml]\n", "ci/base.yaml": on,
		"Util/.golyze.yaml": on, "Util/a.go": "package util\n",
	})
	git(t, "init", "-q")
	commitAll(t)
	renameTo(t, "Util", "tmp", "util")
	weaker("")
	put(t, map[string]string{"ci/base.yaml": off})
	const line = "weaker: ci/base.yaml:2: govet/assign went from error to off\n"
	weaker(line)
	weaker(line, "--config", "CI/Base.yaml")
}

// A Go file that is a link changes with the file that it leads to.
func TestRunNewThroughALinkedFile(t *testing.T) {
	ownGit(t)
	const old = "package m\n\nimport \"errors\"\n\nfunc Old() { errors.New(\"a\") }\n"
	module(t, map[string]string{"go.mod": goMod, ".golyze.yaml": "rules:\n  govet/unusedresult: error\n", "shared/impl.txt": old})
	if err := os.Symlink("shared/impl.txt", "a.go"); err != nil {
		t.Fatal(err)
	}
	git(t, "init", "-q")
	commitAll(t)
	put(t, map[string]string{"shared/impl.txt": strings.Replace(old, "func Old", "func New() { errors.New(\"b\") }\n\nfunc Old", 1)})
	wantSinceHead(t, 1, "a.go:5 govet/unusedresult\n1 new since HEAD (1 existing not shown)\n")
}
