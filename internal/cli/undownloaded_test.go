package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/golyze/golyze/internal/cachetest"
)

// offline makes go find only the modules in the module cache that it returns.
func offline(t *testing.T) (modcache string) {
	t.Helper()
	modcache = filepath.Join(t.TempDir(), "modcache")
	for name, value := range map[string]string{"GOMODCACHE": modcache, "GOFLAGS": "-mod=mod", "GOPROXY": "off", "GOSUMDB": "off"} {
		t.Setenv(name, value)
	}
	return modcache
}

const (
	lookup   = "golyze/typecheck\n\tgo could not download example.com/dep@"
	download = " needs\n\tnext: run go mod download example.com/dep@"
	works    = ", and golyze again once that works\n"
)

// What go cannot download, it can download for the code before the change neither, and
// then no run would say that golyze checks nothing of the packages.
func TestRunNewReportsAModuleThatGoCannotDownload(t *testing.T) {
	offline(t)
	uses := func(name string) string {
		return "package " + name + "\n\nimport \"example.com/dep\"\n\nfunc Use() { dep.F() }\n"
	}
	repository(t, map[string]string{
		"go.mod":      goMod + "\nrequire (\n\texample.com/dep v1.0.0\n\texample.com/tagged v1.0.0\n)\n",
		"p/p.go":      uses("p"),
		"q/q.go":      "package q\n",
		"q/q_test.go": uses("q"),
		"r/r.go":      "package r\n\nimport \"example.com/m/p\"\n\nfunc Use() { p.Use() }\n",
		"other/o.go":  "package other\n",
		"other/t.go":  "//go:build tagged\n\npackage other\n\nimport _ \"example.com/tagged\"\n",
	})
	const two = lookup + "v1.0.0, which 2 packages need\n\tnext: run go mod download example.com/dep@v1.0.0" + works
	const one = lookup + "v1.0.0, which 1 package" + download + "v1.0.0" + works
	const last = "1 new since HEAD (0 existing not shown)\n"
	for _, change := range []map[string]string{{}, {"p/b.go": "package p" + badF}} {
		put(t, change)
		wantOutput(t, places, 1, "p/p.go:3 "+two+last, "run", "--new=HEAD")
		wantOutput(t, places, 1, "p/p.go:3 "+two+last, "run", "--new=HEAD", "--fix")
		wantOutput(t, places, 1, "q/q_test.go:3 "+one+last, "run", "--new=HEAD", "./q")
	}
	wantOutput(t, places, 0, "0 new since HEAD (0 existing not shown)\n", "run", "--new=HEAD", "./other")
}

// So it is for a module that a replace directive takes from a directory, until it is there.
func TestRunNewReportsAReplacedModuleThatIsNotThere(t *testing.T) {
	offline(t)
	const uses = "\n\nimport \"example.com/dep\"\n\nfunc Use() { dep.F() }\n"
	repository(t, map[string]string{
		"go.mod": goMod + "\nrequire example.com/dep v1.0.0\n\nreplace example.com/dep => ./sub/dep\n",
		"p/p.go": "package p" + uses, "q/q.go": "package q" + uses,
	})
	put(t, map[string]string{"p/b.go": "package p\n"})
	const want = "p/p.go:3 golyze/typecheck\n\tgo.mod or go.work takes a module from ./sub/dep, which has no go.mod file, and which 2 packages need\n\tnext: check the module out there, and run golyze again\n1 new since HEAD (0 existing not shown)\n"
	wantOutput(t, places, 1, want, "run", "--new=HEAD")
	// As git leaves a submodule that is not checked out.
	if err := os.MkdirAll("sub/dep", 0o755); err != nil {
		t.Fatal(err)
	}
	wantOutput(t, places, 1, want, "run", "--new=HEAD")
	put(t, map[string]string{"sub/dep/go.mod": "module example.com/dep\n\ngo 1.27\n", "sub/dep/dep.go": "package dep\n\nfunc F() {}\n"})
	wantOutput(t, places, 0, "", "run")
}

// Only the code before the change needs the module that go cannot download.
func TestRunNewNamesAModuleThatOnlyTheOldCodeNeeds(t *testing.T) {
	modcache := offline(t)
	files := map[string]string{".golyze.yaml": "rules:\n  staticcheck/SA4000: error\n", "go.mod": goMod + "\nrequire example.com/dep v1.0.0\n"}
	for _, name := range []string{"a", "b", "c", "d", "e"} {
		files[name+"/"+name+".go"] = "package " + name + "\n\nimport \"example.com/dep\"\n\nfunc Use() { dep.F() }\n"
	}
	repository(t, files)
	intoModuleCache(t, modcache, "example.com/dep", "v1.1.0", cachetest.Files{"go.mod": "module example.com/dep\n\ngo 1.27\n", "dep.go": "package dep\n\nfunc F() {}\n"})
	put(t, map[string]string{"go.mod": strings.Replace(files["go.mod"], "v1.0.0", "v1.1.0", 1), "a/a.go": files["a/a.go"] + "\n" + "func G(x int) bool { return x == x }\n"})
	const command = "run go mod download example.com/dep@v1.0.0, and "
	wantOutput(t, places, 0, "not compared: a, b, c and 2 more packages (go could not download example.com/dep@v1.0.0, which they need at HEAD): "+command+"golyze again\n0 new since HEAD (0 existing not shown)\n", "run", "--new=HEAD")
	wantOutput(t, places, 0, "not compared: a (go could not download example.com/dep@v1.0.0, which it needs at HEAD): "+command+"golyze again\n0 new since HEAD (0 existing not shown)\n", "run", "--new=HEAD", "./a")
	before := tree(t)
	code, stdout, stderr := run("baseline", "update", "--base=HEAD")
	if code != 2 || stdout != "" || !strings.Contains(stderr, "so nothing was written: go could not download example.com/dep@v1.0.0, which the code at HEAD needs; "+command+"this command again\n") {
		t.Errorf("baseline update: exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	if after := tree(t); len(after) != len(before) {
		t.Errorf("baseline update wrote: %v", after)
	}
}
