package cli

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func requireC(t *testing.T) {
	t.Helper()
	out, err := exec.Command("go", "env", "CC").Output()
	if err == nil {
		_, err = exec.LookPath(strings.TrimSpace(string(out)))
	}
	if err != nil {
		t.Skip("no C compiler:", err)
	}
	t.Setenv("CGO_ENABLED", "1")
}

// The code before a change has the headers from before it, also when the
// environment names their directory by its absolute path.
func TestRunNewWithHeadersOfAnAbsolutePath(t *testing.T) {
	requireC(t)
	ownGit(t)
	const (
		old  = "typedef int num;\n"
		code = "package m\n\n// #include \"h.h\"\nimport \"C\"\n\nimport \"fmt\"\n\nfunc F() {\n\tvar n C.num\n\tfmt.Printf(\"%d\\n\", n)\n}\n"
	)
	module(t, map[string]string{"go.mod": goMod, ".golyze.yaml": "rules:\n  govet/printf: error\n", "m.go": code, "include/h.h": old})
	git(t, "init", "-q")
	commitAll(t)
	include := filepath.Join(workingDir(t), "include")
	for _, env := range [][2]string{
		{"CGO_CFLAGS", "-O1 -I" + include}, {"CGO_CPPFLAGS", "'-isystem' '" + include + "'"}, {"CPATH", "/nowhere:" + include},
	} {
		t.Run(env[0], func(t *testing.T) {
			t.Setenv(env[0], env[1])
			put(t, map[string]string{"include/h.h": "typedef double num;\n"})
			wantSinceHead(t, 1, "m.go:10 govet/printf\n"+unedited("golyze baseline update", "m.go:10")+"1 new since HEAD (0 existing not shown)\n")
			put(t, map[string]string{"include/h.h": old, "m.go": code + "\n// F2 is new.\nfunc F2() {}\n"})
			wantSinceHead(t, 0, "0 new since HEAD (0 existing not shown)\n")
			put(t, map[string]string{"m.go": code})
		})
	}
}

// The copy of the code before a change has the headers of a submodule, those that
// git ignores, and those that a relative path finds beside the repository.
func TestRunNewWithHeadersThatGitDoesNotHave(t *testing.T) {
	requireC(t)
	ownGit(t)
	for name, dir := range map[string]string{"submodule": "lib/include", "ignored": "gen/include", "beside the repository": "../ext/include"} {
		t.Run(name, func(t *testing.T) {
			top := t.TempDir()
			t.Setenv("GOLYZE_CACHE", t.TempDir())
			t.Chdir(top)
			put(t, map[string]string{"sub/include/lib.h": "#include \"deep/size.h\"\n", "sub/include/deep/size.h": "#define SIZE 4\n"})
			git(t, "init", "-q", "sub")
			git(t, "-C", "sub", "add", "-A")
			git(t, "-C", "sub", "commit", "-q", "-m", "sub")
			git(t, "init", "-q", "m")
			t.Chdir("m")
			switch name {
			case "submodule":
				git(t, "-c", "protocol.file.allow=always", "submodule", "add", "-q", "../sub", "lib")
			default:
				if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.CopyFS(dir, os.DirFS("../sub/include")); err != nil {
					t.Fatal(err)
				}
			}
			put(t, map[string]string{
				".gitignore": "/gen/\n", "go.mod": goMod, ".golyze.yaml": "rules:\n  govet/printf: error\n",
				"c.go": "package m\n\n// #cgo CFLAGS: -I${SRCDIR}/" + dir + "\n// #include \"lib.h\"\nimport \"C\"\n\nvar Buf [C.SIZE]byte\n",
				"g.go": "package m\n\nfunc G() {}\n",
			})
			commitAll(t)
			put(t, map[string]string{"g.go": "package m\n\nimport \"fmt\"\n\nfunc G() { fmt.Printf(\"%d\", \"x\") }\n"})
			// The second run takes the headers from the cache.
			for range 2 {
				wantSinceHead(t, 1, "g.go:5 govet/printf\n1 new since HEAD (0 existing not shown)\n")
			}
		})
	}
}

// A link with an absolute path into the repository leads the code before a change
// to its own files.
func TestRunNewWithAnAbsoluteLinkIntoTheRepository(t *testing.T) {
	ownGit(t)
	module(t, map[string]string{"go.mod": goMod, ".golyze.yaml": "rules:\n  govet/assign: error\n", "shared/f.src": "package pkg\n\nfunc F(x int) int {\n\treturn x\n}\n", "pkg/p.go": "package pkg\n"})
	if err := os.Symlink(filepath.Join(workingDir(t), "shared", "f.src"), filepath.Join("pkg", "f.go")); err != nil {
		t.Skip(err)
	}
	git(t, "init", "-q")
	commitAll(t)
	put(t, map[string]string{"shared/f.src": "package pkg\n\nfunc F(x int) int {\n\tx = x\n\treturn x\n}\n"})
	wantSinceHead(t, 1, "pkg/f.go:4 govet/assign\n1 new since HEAD (0 existing not shown)\n")
	commitAll(t)
	wantSinceHead(t, 0, "0 new since HEAD (1 existing not shown)\n")
}

// A relative link that leads out of the repository leads the code before a change to
// the same place, or that code would not type-check.
func TestRunNewWithARelativeLinkOutOfTheRepository(t *testing.T) {
	const (
		file   = "package m\n\nvar _ = Shared\n"
		module = "package m\n\nimport \"example.com/l\"\n\nvar _ = l.Shared\n"
		added  = "\nfunc A(x int) int {\n\tx = x\n\treturn x\n}\n"
	)
	for name, tc := range map[string]struct {
		link, to, use string
		files         map[string]string
	}{
		"a file": {"shared.go", "../shared/shared.go", file, nil},
		"a file through a link to the repository": {"shared.go", "../alias/inside.src", file, nil},
		"a replaced module":                       {"l", "../l", module, map[string]string{"go.mod": goMod + "\nrequire example.com/l v0.0.0\n\nreplace example.com/l => ./l\n"}},
		"a module of the workspace":               {"l", "../l", module, map[string]string{"go.work": "go 1.27\n\nuse (\n\t.\n\t./l\n)\n"}},
	} {
		t.Run(name, func(t *testing.T) {
			ownGit(t)
			t.Setenv("GOWORK", "")
			t.Chdir(t.TempDir())
			put(t, map[string]string{
				"shared/shared.go": "package m\n\nfunc Shared() {}\n",
				"l/go.mod":         "module example.com/l\n\ngo 1.25\n", "l/l.go": "package l\n\nfunc Shared() {}\n",
				"repo/go.mod": goMod, "repo/.golyze.yaml": "rules:\n  govet/assign: error\n", "repo/use.go": tc.use,
				"repo/inside.src": "package m\n\nfunc Shared() {}\n",
			})
			if err := os.Symlink("repo", "alias"); err != nil {
				t.Skip(err)
			}
			t.Chdir("repo")
			put(t, tc.files)
			if err := os.Symlink(filepath.FromSlash(tc.to), tc.link); err != nil {
				t.Skip(err)
			}
			git(t, "init", "-q")
			commitAll(t)
			put(t, map[string]string{"use.go": tc.use + added})
			line := strings.Count(tc.use, "\n") + 3
			wantSinceHead(t, 1, fmt.Sprintf("use.go:%d govet/assign\n1 new since HEAD (0 existing not shown)\n", line))
			commitAll(t)
			wantSinceHead(t, 0, "0 new since HEAD (1 existing not shown)\n")
		})
	}
}

// A link that leads back into the repository by way of another link must not lead the
// code before a change to the files as they are now.
func TestRunNewWithALinkBackIntoTheRepository(t *testing.T) {
	for _, absolute := range []bool{false, true} {
		t.Run(fmt.Sprintf("absolute %t", absolute), func(t *testing.T) {
			ownGit(t)
			t.Chdir(t.TempDir())
			put(t, map[string]string{"repo/go.mod": goMod, "repo/.golyze.yaml": "rules:\n  govet/assign: error\n", "repo/s/f.src": "package m\n\nfunc F(x int) int {\n\treturn x\n}\n"})
			to := filepath.Join("..", "alias")
			if absolute {
				to = filepath.Join(workingDir(t), "alias")
			}
			for link, to := range map[string]string{"alias": "repo", "repo/self": to, "repo/f.go": "self/s/f.src"} {
				if err := os.Symlink(filepath.FromSlash(to), filepath.FromSlash(link)); err != nil {
					t.Skip(err)
				}
			}
			t.Chdir("repo")
			git(t, "init", "-q")
			commitAll(t)
			put(t, map[string]string{"s/f.src": "package m\n\nfunc F(x int) int {\n\tx = x\n\treturn x\n}\n"})
			wantSinceHead(t, 1, "f.go:4 govet/assign\n1 new since HEAD (0 existing not shown)\n")
		})
	}
}

// The import path of a package that moved, of one that was renamed too, and of a
// module with another path stands for the old one in messages.
func TestRunNewWithRenamedImportPaths(t *testing.T) {
	const (
		util = "// Package util has helpers.\npackage util\n\n// Old is old.\n//\n// Deprecated: use New.\nfunc Old() {}\n\n// New is new.\nfunc New() {}\n\n// T is a type.\ntype T struct{ S string }\n"
		uses = "package a\n\nimport (\n\t\"fmt\"\n\n\t\"example.com/m/util\"\n)\n\nfunc Use() {\n\tutil.Old()\n\tfmt.Printf(\"%d\", util.T{})\n}\n"
		none = "0 new since HEAD (2 existing not shown)\n"
	)
	for name, tc := range map[string]struct {
		change func(t *testing.T)
		code   int
		want   string
	}{
		"renamed": {func(t *testing.T) {
			git(t, "mv", "util", "helpers")
			put(t, map[string]string{
				"helpers/util.go": strings.Replace(util, "util has helpers.\npackage util", "helpers has helpers.\npackage helpers", 1),
				"a/a.go":          strings.NewReplacer("m/util", "m/helpers", "util.", "helpers.").Replace(uses),
			})
		}, 0, none},
		"moved": {func(t *testing.T) {
			if err := os.Mkdir("internal", 0o755); err != nil {
				t.Fatal(err)
			}
			git(t, "mv", "util", "internal/util")
			put(t, map[string]string{"a/a.go": strings.NewReplacer("m/util", "m/internal/util", "util.Old()", "util.Old() // edited", "T{})", "T{}) // edited").Replace(uses)})
		}, 0, none},
		"module": {func(t *testing.T) {
			put(t, map[string]string{"go.mod": strings.Replace(goMod, "example.com/m", "example.org/other", 1), "a/a.go": strings.Replace(uses, "example.com/m", "example.org/other", 1)})
		}, 0, none},
		"with a new use": {func(t *testing.T) {
			git(t, "mv", "util", "helpers")
			put(t, map[string]string{
				"helpers/util.go": strings.Replace(util, "package util", "package helpers", 1),
				"a/a.go":          strings.NewReplacer("m/util", "m/helpers", "util.", "helpers.").Replace(uses) + "\nfunc More() {\n\thelpers.Old()\n}\n",
			})
		}, 1, "a/a.go:15:2: SA1019: example.com/m/helpers.Old is deprecated: use New. (staticcheck/SA1019)\n1 new since HEAD (2 existing not shown)\n"},
	} {
		t.Run(name, func(t *testing.T) {
			ownGit(t)
			module(t, map[string]string{"go.mod": goMod, ".golyze.yaml": "rules:\n  staticcheck/SA1019: error\n  govet/printf: error\n", "util/util.go": util, "a/a.go": uses})
			git(t, "init", "-q")
			commitAll(t)
			tc.change(t)
			wantSinceHead(t, tc.code, message.ReplaceAllString(tc.want, "$1 $2"))
		})
	}
}

// A link to a directory stands for the directory, which has the names that the
// repository knows.
func TestRunNewWithALinkToADirectoryAsTarget(t *testing.T) {
	ownGit(t)
	module(t, map[string]string{"go.mod": goMod, ".golyze.yaml": "rules:\n  govet/printf: error\n", "a/a.go": "package a\n\nimport \"fmt\"\n\nfunc F() { fmt.Printf(\"%d\\n\", \"x\") }\n", "b/b.go": "package b\n"})
	if err := os.Symlink("a", "al"); err != nil {
		t.Skip(err)
	}
	git(t, "init", "-q")
	commitAll(t)
	put(t, map[string]string{"a/b.go": "package a\n\nimport \"fmt\"\n\nfunc N() { fmt.Printf(\"%d\\n\", \"new\") }\n"})
	wantSinceHead(t, 1, "a/b.go:5 govet/printf\n1 new since HEAD (1 existing not shown)\n", "al")
	wantSinceHead(t, 1, "a/b.go:5 govet/printf\n1 new since HEAD (0 existing not shown)\n", "al/b.go")
	wantSinceHead(t, 1, "a/b.go:5 govet/printf\n1 new since HEAD (1 existing not shown)\n", filepath.Join(workingDir(t), "al"))
	t.Chdir("b")
	wantSinceHead(t, 1, "../a/b.go:5 govet/printf\n1 new since HEAD (1 existing not shown)\n", "../al")
}

// A golyze that a signal stops leaves no temporary directory.
func TestStoppedWithATemporaryDirectory(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(t *testing.T)
		args  []string
		made  string // sent once this is there
		gone  string
	}{
		{
			name: "copy of the repository",
			setup: func(t *testing.T) {
				changedRepo(t)
				put(t, map[string]string{"app/bad.go": "package app" + badF})
			},
			args: []string{"run", "--new=HEAD", "--no-cache"}, made: "golyze-changed-*", gone: "golyze-*",
		},
		{
			name: "output of cgo",
			setup: func(t *testing.T) {
				t.Setenv("CGO_ENABLED", "1")
				module(t, map[string]string{"go.mod": goMod, "m.go": "package m\n\n// #include <stdio.h>\nimport \"C\"\n\nvar X C.int\n"})
			},
			args: []string{"run", "--no-cache"}, made: "golyze-cgo-*", gone: "*",
		},
		{
			name:  "draft of the rules",
			setup: func(t *testing.T) { module(t, map[string]string{"go.mod": goMod, ".golyze.yaml": "rules: {}\n"}) },
			args:  []string{"rule", "add", "golang.org/x/tools/go/analysis/passes/nilness@" + toolsVersion()}, made: "golyze-rules-*", gone: "*",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.setup(t)
			for _, sig := range []syscall.Signal{syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP} {
				if ignoredAtStart[sig] {
					t.Logf("%v: ignored, not sent", sig)
					continue
				}
				temp := t.TempDir()
				cmd := exec.Command(os.Args[0], tc.args...)
				cmd.Env = append(os.Environ(), asGolyze+"=1", "TMPDIR="+temp, "GOTMPDIR=")
				cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
				if err := cmd.Start(); err != nil {
					t.Fatal(err)
				}
				left := func(name string) []string {
					found, _ := filepath.Glob(filepath.Join(temp, name))
					return found
				}
				for deadline := time.Now().Add(time.Minute); left(tc.made) == nil; time.Sleep(time.Millisecond) {
					if time.Now().After(deadline) {
						_ = cmd.Process.Kill()
						_ = cmd.Wait()
						t.Fatalf("golyze made no %s", tc.made)
					}
				}
				if err := cmd.Process.Signal(sig); err != nil {
					t.Fatal(err)
				}
				_ = cmd.Wait()
				if status, ok := cmd.ProcessState.Sys().(syscall.WaitStatus); !ok || !status.Signaled() || status.Signal() != sig {
					t.Errorf("%v: %v", sig, cmd.ProcessState)
				}
				// The go env that golyze ran can outlive it for a moment, and makes a
				// directory in temp while the test removes that.
				wantGone(t, -cmd.Process.Pid)
				if got := left(tc.gone); got != nil {
					t.Errorf("%v: left %q", sig, got)
				}
			}
		})
	}
}
