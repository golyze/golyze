package cli

import (
	"os"
	"path/filepath"
	"testing"
)

// VS Code reports a directory that is renamed, deleted or moved in as one event
// for the directory, without one for a file in it.
func TestLSPEventsOfDirectories(t *testing.T) {
	module(t, map[string]string{
		"go.mod":       "module example.com/m\n\ngo 1.27\n",
		"golyze.yaml":  "rules:\n  modernize/any: warning\n",
		"main.go":      "package main\n\nfunc main() {}\n",
		"greet/g.go":   "package greet\n\nvar V interface{}\n",
		"util/u.go":    "package util\n\nvar V interface{}\n",
		"clean/c.go":   "package clean\n",
		"README.md":    "Read me.\n",
		"notes/a.txt":  "a\n",
		".hidden/h.go": "package hidden\n",
	})
	dir := workingDir(t)
	at := func(name string) string { return filepath.Join(dir, name) }
	e := startEditor(t, "", false, dir)
	e.opens(at("main.go"), "package main\n\nfunc main() {}\n")
	e.settle()
	e.wantRun(dir, nil)

	rename := func(from, to string) {
		t.Helper()
		if err := os.Rename(at(from), at(to)); err != nil {
			t.Fatal(err)
		}
	}
	rename("greet", "hello")
	e.sees(at("greet"), at("hello"))
	e.settle()
	e.wantRun(dir, nil)

	// One that golyze has no finding in and no open file of.
	checks := e.checks
	if err := os.RemoveAll(at("clean")); err != nil {
		t.Fatal(err)
	}
	e.sees(at("clean"))
	e.settle()
	if e.checks == checks {
		t.Error("no check after a package without findings was deleted")
	}

	rename("util", "../moved")
	e.sees(at("util"))
	e.settle()
	e.wantRun(dir, nil)

	rename("../moved", "back")
	e.sees(at("back"))
	e.settle()
	e.wantRun(dir, nil)

	// Nothing in these can change a finding.
	checks = e.checks
	if err := os.MkdirAll(at(".git/refs"), 0o755); err != nil {
		t.Fatal(err)
	}
	e.sees(at("README.md"), at("notes"), at(".git/refs"), at(".git/index.lock"), at(".hidden"), at("gone.txt"))
	e.settle()
	if e.checks != checks {
		t.Errorf("%d checks after changes of files that golyze does not read", e.checks-checks)
	}
	e.quit()
}
