package cli

import (
	"strings"
	"testing"
)

// Every command that takes targets takes internal/... for the directory, and not
// for the packages of the standard library.
func TestTargetsArePathsInEveryCommand(t *testing.T) {
	const fixed = "package net\n\nfunc F(x any) {}\n"
	violation := strings.Replace(fixed, "any", "interface{}", 1)
	const finding = "net/n.go:3:10: " + anyText + " (modernize/any)\n"
	files := map[string]string{
		"go.mod":           "module example.com/m\n\ngo 1.27\n",
		".golyze.yaml":     "rules:\n  modernize/any: error\n",
		"net/n.go":         violation,
		"internal/db/d.go": strings.Replace(violation, "package net", "package db", 1),
	}
	t.Run("run", func(t *testing.T) {
		textModule(t, files)
		wantFixRun(t, "net/...", 1, finding+"1 finding can be fixed with --fix\n", "")
		wantFixRun(t, "net", 1, finding+"1 finding can be fixed with --fix\n", "")
	})
	t.Run("run --fix", func(t *testing.T) {
		textModule(t, files)
		code, stdout, stderr := run("run", "--fix", "net/...")
		if code != 0 || stderr != "" {
			t.Errorf("exit %d\n%s%s", code, stdout, stderr)
		}
		wantFiles(t, map[string]string{"net/n.go": fixed, "internal/db/d.go": files["internal/db/d.go"]})
	})
	t.Run("run --new", func(t *testing.T) {
		ownGit(t)
		textModule(t, map[string]string{"go.mod": files["go.mod"], ".golyze.yaml": files[".golyze.yaml"]})
		git(t, "init", "-q", "-b", "main")
		git(t, "add", "-A")
		git(t, "commit", "-q", "-m", "base")
		put(t, files)
		wantFixRun(t, "--new=HEAD net/...", 1, finding+"1 new since HEAD (0 existing not shown)\n", "")
		wantFixRun(t, "--new=HEAD internal/db net", 1, "internal/db/d.go:3:10: "+anyText+" (modernize/any)\n"+finding+"2 new since HEAD (0 existing not shown)\n", "")
	})
}

// A directory that was named and that the build leaves out is a usage error. The
// directory of a named file, which some commands lint in its place, is none.
func TestUnbuiltDirectoryTargetInEveryCommand(t *testing.T) {
	ownGit(t)
	textModule(t, map[string]string{
		"go.mod":       "module example.com/m\n\ngo 1.27\n",
		".golyze.yaml": "rules:\n  modernize/any: error\n",
		"a/a.go":       "package a\n",
		"w/w.go":       "//go:build never\n\npackage w\n",
	})
	git(t, "init", "-q", "-b", "main")
	git(t, "add", "-A")
	git(t, "commit", "-q", "-m", "base")
	const reason = "matches no packages: build constraints exclude all of its Go files"
	// A run that names the file must not leave its result to one that names the
	// directory, which has the same patterns with --new.
	if code, stdout, stderr := run("run", "--new=HEAD", "w/w.go"); code != 0 {
		t.Fatalf("exit %d\n%s%s", code, stdout, stderr)
	}
	for _, command := range [][]string{
		{"run", "w", "a"},
		{"run", "--new=HEAD", "w"},
		{"run", "--fix", "w"},
		{"baseline", "w"},
		{"baseline", "update", "w"},
	} {
		if code, stdout, stderr := run(command...); code != 2 || !strings.Contains(stderr, reason) {
			t.Errorf("%v: exit %d, want 2\n%s%s", command, code, stdout, stderr)
		}
	}
	for _, command := range [][]string{
		{"run", "w/w.go"},
		{"run", "--new=HEAD", "w/w.go"},
		{"run", "--fix", "w/w.go"},
		{"baseline", "w/w.go"},
		{"baseline", "update", "w/w.go"},
	} {
		if code, stdout, stderr := run(command...); code != 0 {
			t.Errorf("%v: exit %d, want 0\n%s%s", command, code, stdout, stderr)
		}
	}
}
