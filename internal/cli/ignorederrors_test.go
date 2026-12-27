package cli

import (
	"strings"
	"testing"
)

// What `ignores` hides of a package must not let the run pass on another one that it
// could not analyze.
func TestRunImportsAnIgnoredSyntaxError(t *testing.T) {
	const imports = "package a\n\nimport \"example.com/m/b\"\n\nfunc G() { b.F() }\n"
	module(t, map[string]string{
		"go.mod": goMod, ".golyze.yaml": "rules:\n  govet/printf: error\nignores: [\"b/b.go\"]\n",
		"a/a.go": imports, "b/b.go": "package b\n\nfunc F( {}\n",
	})
	wantRun(t, "ignored", 1, "a/a.go:3 golyze/typecheck\n")
	// The error is in the files of the test too, which are not ignored.
	put(t, map[string]string{"b/b_test.go": "package b\n"})
	wantRun(t, "with a test", 1, "b/b.go:3 golyze/syntax\n")
	put(t, map[string]string{"b/b_test.go": "package b_test\n"})
	wantRun(t, "with an external test", 1, "a/a.go:3 golyze/typecheck\n")
	put(t, map[string]string{"b/b.go": "package b\n\nfunc F() {}\n"})
	wantRun(t, "fixed", 0, "")
}

// go refuses a package for the name in a test file, whether tests are linted or not.
func TestRunIgnoredTestWithAnotherPackageName(t *testing.T) {
	module(t, map[string]string{
		"go.mod": goMod, ".golyze.yaml": "rules:\n  govet/printf: error\nignores: [\"**/*_test.go\"]\n",
		"a/a.go": "package a\n", "a/a_test.go": "package a_test\n",
	})
	wantRun(t, "the name of the package", 0, "")
	for _, name := range []string{"zz", "b_test"} {
		put(t, map[string]string{"a/a_test.go": "package " + name + "\n"})
		wantRun(t, name, 1, "a/a_test.go:1 golyze/typecheck\n")
	}
	// go names the directory after its first file.
	put(t, map[string]string{"a/0_test.go": "package zz\n", "a/a_test.go": "package a\n"})
	wantRun(t, "first", 1, "a/0_test.go:1 golyze/typecheck\n")
	put(t, map[string]string{"a/0_test.go": "package a\n\nfunc (\n"})
	wantRun(t, "a syntax error, which go build does not see", 0, "")
}

// A comment in go.mod hides nothing, and golyze says so instead of nothing.
func TestRunReportsACommentInGoMod(t *testing.T) {
	ownGit(t)
	const comment = "\n//golyze:ignore local/noreplace a local checkout\n"
	module(t, map[string]string{"go.mod": goMod + comment, "a.go": "package m\n", "b.go": "package m\n"})
	const want = "go.mod:5 golyze/invalid-suppression\n"
	for _, what := range []string{"first", "from the cache"} {
		wantRun(t, what, 1, want)
	}
	if code, stdout, _ := run("run", "a.go"); code != 0 || strings.Contains(stdout, "go.mod") {
		t.Errorf("a named file: exit %d, %s", code, stdout)
	}
	git(t, "init", "-q", "-b", "main")
	commitAll(t)
	wantSinceHead(t, 0, "0 new since HEAD (1 existing not shown)\n")
	put(t, map[string]string{"go.mod": goMod + "\n// Moved.\n" + comment})
	wantSinceHead(t, 0, "0 new since HEAD (1 existing not shown)\n")
	put(t, map[string]string{"go.mod": goMod + comment + comment})
	wantSinceHead(t, 1, "go.mod:7 golyze/invalid-suppression\n1 new since HEAD (1 existing not shown)\n")
	put(t, map[string]string{"go.mod": goMod + comment, ".golyze.yaml": "ignores: [go.mod]\n"})
	wantRun(t, "ignored", 0, "")
	put(t, map[string]string{"go.mod": goMod})
	wantRun(t, "removed", 0, "")
}
