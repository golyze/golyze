package cli

import "testing"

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
