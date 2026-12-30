package cli

import (
	"path/filepath"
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

func TestTargetPathThroughLinks(t *testing.T) {
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	repo, entry := filepath.Join(top, "repo"), filepath.Join(top, "entry")
	t.Chdir(top)
	put(t, map[string]string{
		"repo/.git/HEAD": "", "repo/go.mod": "module m\n", "repo/lib/a/a.go": "package a\n", "repo/f/f.go": "package f\n",
		"repo/other/go.mod": "module other\n", "repo/other/x/x.go": "package x\n", "outside/o.go": "package o\n",
		"ws/.git/HEAD": "", "ws/go.work": "go 1.27\n\nuse ./w\n", "ws/w/go.mod": "module w.test\n", "ws/w/a/a.go": "package a\n",
	})
	link(t, map[string]string{
		entry:         "repo",
		"repo/al":     "lib",
		"repo/oa":     "lib/a",
		"repo/lib/up": "..",
		"repo/g/g.go": "../f/f.go",
		"repo/ox":     "other/x",
		"repo/out":    "../outside",
		"repo/loop":   "loop",
		"ws/w/al":     "a",
	})
	ws := filepath.Join(top, "ws")
	t.Setenv("GOWORK", "")
	for _, tc := range []struct{ dir, arg, want string }{
		{repo, "al", "./lib"},
		{repo, "al/a", "./lib/a"},
		{repo, "./al/a/", "./lib/a"},
		{repo, "al/...", "./lib/..."},
		{repo, "al/a...", "./lib/a..."},
		{repo, "al/.../b", "./lib/.../b"},
		{repo, "al/a/a.go", "./lib/a/a.go"},
		{repo, "lib/up/...", "./..."},
		{repo, "lib/up/al/a", "./lib/a"},
		{repo, "ox/...", "./other/x/..."},
		{repo, filepath.Join(repo, "al", "a"), "./lib/a"},
		{repo, filepath.Join(entry, "lib", "a"), "./lib/a"},
		{filepath.Join(repo, "f"), "../al/...", "../lib/..."},
		{entry, "al/a", "./lib/a"},
		{entry, filepath.Join(repo, "al", "a"), "./lib/a"},
		{filepath.Join(entry, "f"), "../al/a", "../lib/a"},
		{filepath.Join(repo, "al"), "a", "../lib/a"},
		{filepath.Join(repo, "al"), "./...", "../lib/..."},
		{filepath.Join(repo, "oa"), "a.go", filepath.Join(repo, "lib", "a") + "/a.go"},
		{repo, "m/al", "./lib"},
		{repo, "m/al/a", "./lib/a"},
		{repo, "m/al/...", "./lib/..."},
		{repo, "m/al/a...", "./lib/a..."},
		{repo, "m/ox", "./other/x"},
		{filepath.Join(repo, "f"), "m/al/a", "../lib/a"},
		{entry, "m/al/a", "./lib/a"},
		{ws, "w.test/al", "./w/a"},
		{filepath.Join(ws, "w", "a"), "w.test/al", "."},

		// As they were typed.
		{repo, "", ""},
		{repo, ".", "."},
		{repo, "./...", "./..."},
		{repo, "...", "..."},
		{repo, "al...", "al..."},
		{repo, "lib/a/", "lib/a/"},
		{repo, filepath.Join(repo, "lib") + "/...", filepath.Join(repo, "lib") + "/..."},
		{repo, "m/lib/a", "m/lib/a"},
		{entry, "m/lib/a", "m/lib/a"},
		{repo, "m/lib/...", "m/lib/..."},
		{repo, "m/...", "m/..."},
		{repo, "m", "m"},
		{repo, "m/al...", "m/al..."},
		{repo, "m/al/a/a.go", "m/al/a/a.go"},
		{repo, "m/none", "m/none"},
		{repo, "m/out", "m/out"},
		{repo, "n/al/a", "n/al/a"},
		{ws, "w.test/a", "w.test/a"},
		{ws, "work", "work"},
		{repo, "std", "std"},
		{repo, "loop", "loop"},
		{repo, "g/g.go", "g/g.go"},
		{repo, "out", "out"},
		{repo, "out/...", "out/..."},
		{repo, "out/o.go", "out/o.go"},
		{entry, "lib/a", "lib/a"},
		{entry, "./...", "./..."},
		{filepath.Join(repo, "al", "a"), "...", "..."},
	} {
		if got := targetPath(tc.dir, tc.arg); got != tc.want {
			t.Errorf("in %s, %q: got %q, want %q", tc.dir, tc.arg, got, tc.want)
		}
	}
}

// A target that goes through a link to a directory of the repository is that
// directory, by the path that git, the globs and the record have.
func TestLinkToADirectoryAsTargetInEveryCommand(t *testing.T) {
	const old = "func Old(x interface{}) {}\n"
	const added = "\nfunc New(x interface{}) {}\n"
	const code = "package a\n\nimport _ \"example.com/m/lib/internal/x\"\n\n" + old
	record := filepath.FromSlash(".golyze/baseline/modernize/any.yaml")
	ownGit(t)
	textModule(t, map[string]string{
		"go.mod":              "module example.com/m\n\ngo 1.27\n",
		".golyze.yaml":        "rules:\n  modernize/any: error\n",
		"lib/a/a.go":          code,
		"lib/internal/x/x.go": "package x\n",
		"f/f.go":              "package f\n\n" + old,
		"beside/.golyze.yaml": "rules:\n  modernize/any: warning\n",
		"other/go.mod":        "module example.com/other\n\ngo 1.27\n",
		"other/x/x.go":        "package x\n",
	})
	link(t, map[string]string{
		"al":       "lib",
		"beside/s": "../lib/a",
		"ox":       "other/x",
		"g/g.go":   "../f/f.go",
	})
	git(t, "init", "-q", "-b", "main")
	commitAll(t)
	if code, stdout, stderr := run("baseline", "update"); code != 0 {
		t.Fatalf("exit %d\n%s%s", code, stdout, stderr)
	}
	commitAll(t)
	was := read(t, record)

	const hidden = "0 findings (1 in the baseline not shown)\n"
	wantRun(t, "a pattern", 0, hidden, "al/...")
	wantRun(t, "a file", 0, hidden, "al/a/a.go")
	wantRun(t, "a link beside another configuration", 0, hidden, "beside/s")
	wantRun(t, "a link to a file", 0, hidden, "g/g.go")
	wantRun(t, "an import path", 0, hidden, "example.com/m/al/a")
	wantSinceHead(t, 0, "0 new since HEAD (1 existing not shown)\n", "al/...")
	for _, target := range []string{"al/...", "al/a", "example.com/m/al/a"} {
		if code, stdout, stderr := run("baseline", "update", target); code != 0 || read(t, record) != was {
			t.Errorf("baseline update %s: exit %d\n%s%srecord\n%s", target, code, stdout, stderr, read(t, record))
		}
	}
	for _, args := range [][]string{{"run"}, {"run", "--new=HEAD"}, {"baseline", "update"}} {
		code, stdout, stderr := run(append(args, "ox/...")...)
		if code != 2 || !strings.Contains(stderr, "(it is in another module: run golyze in other)") {
			t.Errorf("%v ox/...: exit %d\n%s%s", args, code, stdout, stderr)
		}
	}

	put(t, map[string]string{"lib/a/a.go": code + added, "f/f.go": "package f\n\n" + old + added})
	wantSinceHead(t, 1, "lib/a/a.go:7 modernize/any\n1 new since HEAD (1 existing not shown)\n", "al/...")
	wantSinceHead(t, 1, "lib/a/a.go:7 modernize/any\n1 new since HEAD (1 existing not shown)\n", "example.com/m/al/a")
	// Both names of the file changed, and only one is the target.
	wantSinceHead(t, 1, "g/g.go:5 modernize/any\n1 new since HEAD (1 existing not shown)\n", "g/g.go")
	wantSinceHead(t, 1, "f/f.go:5 modernize/any\n1 new since HEAD (1 existing not shown)\n", "f/f.go")
	// The run after the fixes gets the targets as they were typed.
	if code, stdout, stderr := run("run", "--fix", "al/..."); code != 0 || strings.Contains(stdout, "typecheck") {
		t.Errorf("run --fix al/...: exit %d\n%s%s", code, stdout, stderr)
	}
	wantFiles(t, map[string]string{"lib/a/a.go": code + strings.Replace(added, "interface{}", "any", 1)})
}
