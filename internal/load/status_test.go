package load

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// A file name with a line break does not decide the status of another file.
func TestFileStatusForgedName(t *testing.T) {
	dir := t.TempDir()
	for name, content := range map[string]string{
		"go.mod":          "module example.com/m\n\ngo 1.25\n",
		"f.go":            "package m\n",
		"a\nignored f.go": "//go:build never\n\npackage m\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	excluded, problem, err := FileStatus(Options{Dir: dir, Patterns: []string{"."}}, "f.go")
	if excluded || problem != "" || err != nil {
		t.Errorf("excluded %v, problem %q, %v", excluded, problem, err)
	}
}

// To find the version of a main package, go runs the version control program,
// which can run hooks that come with the repository.
func TestDirsRunsNoVersionControl(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs a shell script")
	}
	dir, bin := t.TempDir(), t.TempDir()
	ran := filepath.Join(bin, "ran")
	if err := os.WriteFile(filepath.Join(bin, "hg"), []byte("#!/bin/sh\ntouch '"+ran+"'\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	if err := os.Mkdir(filepath.Join(dir, ".hg"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{"go.mod": "module example.com/m\n\ngo 1.25\n", "main.go": "package main\n\nfunc main() {}\n"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	o := Options{Dir: dir, Patterns: []string{"."}}
	if _, err := Dirs(o); err != nil {
		t.Error(err)
	}
	if _, _, err := FileStatus(o, "main.go"); err != nil {
		t.Error(err)
	}
	if _, err := os.Stat(ran); err == nil {
		t.Error("go ran hg")
	}
}
