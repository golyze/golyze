package cli

import (
	"maps"
	"strings"
	"testing"
)

// An undefined name that a file outside the build declares comes with that file,
// what leaves it out and, where a build tag is all that is missing, how to set it.
func TestUndefinedNameOfAFileThatTheBuildLeavesOut(t *testing.T) {
	textFormat(t)
	const (
		config = "extends: [golyze:recommended]\n"
		use    = "package p\n\nvar V = name\n"
		error  = "p/p.go:3:9: undefined: name (golyze/typecheck)\n"
	)
	inYAML := func(tags string) string {
		return "\tnext: set `builds: { default: { tags: [" + strings.ReplaceAll(tags, ",", ", ") + "] } }` in .golyze.yaml, or run golyze with GOFLAGS=-tags=" + tags + "\n"
	}
	for _, tc := range []struct {
		name    string
		files   map[string]string
		goflags string
		want    string
		args    []string
	}{
		{
			name:  "a tag",
			files: map[string]string{"p/p.go": use, "p/x.go": "//go:build e2e\n\npackage p\n\nconst name = 1\n"},
			want:  error + "\tp/x.go declares name, but //go:build e2e leaves it out of this build\n" + inYAML("e2e"),
		},
		{
			name:  "no configuration to change",
			files: map[string]string{".golyze.yaml": "", "p/p.go": use, "p/x.go": "//go:build e2e\n\npackage p\n\nconst name = 1\n"},
			want:  error + "\tp/x.go declares name, but //go:build e2e leaves it out of this build\n\tnext: run golyze with GOFLAGS=-tags=e2e\n",
		},
		{
			name: "beside other tags, and the fewest that do",
			files: map[string]string{
				".golyze.yaml": config + "builds: { dev: { tags: [dev] } }\n",
				"p/p.go":       use, "p/x.go": "//go:build dev && (a && b || c)\n\npackage p\n\nfunc name() {}\n",
			},
			want: error + "\tp/x.go declares name, but //go:build dev && (a && b || c) leaves it out of this build\n" + inYAML("dev,c"),
		},
		{
			name: "GOFLAGS sets tags in place of the configuration", goflags: "-mod=mod -tags=dev",
			files: map[string]string{".golyze.yaml": config + "builds: { dev: { tags: [other] } }\n", "p/p.go": use, "p/x.go": "//go:build e2e\n\npackage p\n\ntype name int\n"},
			want:  error + "\tp/x.go declares name, but //go:build e2e leaves it out of this build\n\tnext: run golyze with GOFLAGS='-mod=mod -tags=dev,e2e'\n",
		},
		{
			name: "several configurations",
			files: map[string]string{
				"p/p.go": use, "p/x.go": "//go:build e2e\n\npackage p\n\nvar name int\n",
				"q/q.go": "package q\n", "q/.golyze.yaml": config,
			},
			want: error + "\tp/x.go declares name, but //go:build e2e leaves it out of this build\n" +
				strings.Replace(inYAML("e2e"), " in .golyze.yaml", " in each .golyze.yaml of the run", 1),
		},
		{
			name: "one next step for each tag",
			files: map[string]string{
				"q/x.go": "//go:build e2e\n\npackage q\n\nvar A, B int\n\ntype T struct{}\n", "q/y.go": "//go:build other\n\npackage q\n\nvar C int\n", "q/q.go": "package q\n",
				"p/p.go": "package p\n\nimport \"example.com/m/q\"\n\nvar _ = q.A\nvar _ = q.B\nvar _ = q.C\n",
			},
			want: "p/p.go:5:11: undefined: q.A (golyze/typecheck)\n\tq/x.go declares A, but //go:build e2e leaves it out of this build\n" + inYAML("e2e") +
				"p/p.go:6:11: undefined: q.B (golyze/typecheck)\n\tq/x.go declares B, but //go:build e2e leaves it out of this build\n" +
				"p/p.go:7:11: undefined: q.C (golyze/typecheck)\n\tq/y.go declares C, but //go:build other leaves it out of this build\n" + inYAML("other"),
		},
		{
			name: "a method",
			files: map[string]string{
				"q/q.go": "package q\n\ntype T[P any] struct{}\n", "q/x.go": "//go:build e2e\n\npackage q\n\nfunc (*T[P]) Hook() {}\n",
				"p/p.go": "package p\n\nimport \"example.com/m/q\"\n\nfunc F(t *q.T[int]) { t.Hook() }\n",
			},
			want: "p/p.go:5:25: t.Hook undefined (type *q.T[int] has no field or method Hook) (golyze/typecheck)\n\tq/x.go declares Hook, but //go:build e2e leaves it out of this build\n" + inYAML("e2e"),
		},
		{
			name: "of several files, one that a tag brings in",
			files: map[string]string{
				"p/p.go": use, "p/a_plan9.go": "package p\n\nvar name int\n", "p/x.go": "//go:build e2e\n\npackage p\n\nvar name int\n",
			},
			want: error + "\tp/x.go declares name, but //go:build e2e leaves it out of this build; 1 other file declares it too\n" + inYAML("e2e"),
		},
		{
			name:  "another system",
			files: map[string]string{"p/p.go": use, "p/x_plan9.go": "//go:build e2e\n\npackage p\n\nvar name int\n"},
			want:  error + "\tp/x_plan9.go declares name, but its file name and //go:build e2e leave it out of this build\n",
		},
		{
			name:  "a system as a tag",
			files: map[string]string{"p/p.go": use, "p/x.go": "//go:build plan9\n\npackage p\n\nvar name int\n"},
			want:  error + "\tp/x.go declares name, but //go:build plan9 leaves it out of this build\n",
		},
		{
			name:  "ignore is no tag to set",
			files: map[string]string{"p/p.go": use, "p/x.go": "//go:build ignore\n\npackage p\n\nvar name int\n"},
			want:  error + "\tp/x.go declares name, but //go:build ignore leaves it out of this build\n",
		},
		{
			name: "files that cannot declare it",
			files: map[string]string{
				"p/p.go": use + "\nvar name2 = 1\n",
				// Another package, a test file, one that no build has, and no declaration of it.
				"p/gen.go": "//go:build e2e\n\npackage main\n\nvar name int\n", "p/x_test.go": "//go:build e2e\n\npackage p\n\nvar name int\n",
				"p/_x.go": "package p\n\nvar name int\n", "p/y.go": "//go:build e2e\n\npackage p\n\ntype T struct{ name int }\n\nfunc (T) name() {}\n",
			},
			want: error,
		},
		{
			name: "a test may use a test file",
			files: map[string]string{
				"p/p.go": "package p\n", "p/x_test.go": "//go:build e2e\n\npackage p\n\nvar Name int\n",
				"p/p_test.go": "package p_test\n\nimport \"example.com/m/p\"\n\nvar V = p.Name\n",
			},
			want: "p/p_test.go:5:11: undefined: p.Name (golyze/typecheck)\n\tp/x_test.go declares Name, but //go:build e2e leaves it out of this build\n" + inYAML("e2e"),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := map[string]string{"go.mod": goMod, ".golyze.yaml": config}
			maps.Copy(files, tc.files)
			if files[".golyze.yaml"] == "" {
				delete(files, ".golyze.yaml")
			}
			module(t, files)
			if tc.goflags != "" {
				t.Setenv("GOFLAGS", tc.goflags)
			}
			for _, from := range []string{"the code", "the cache"} {
				if code, stdout, stderr := run("run"); code != 1 || stdout != tc.want {
					t.Errorf("from %s: exit %d\n%swant\n%sstderr: %s", from, code, stdout, tc.want, stderr)
				}
			}
		})
	}
}

// The note is about the files as they are now, whatever the cache has.
func TestUndefinedNameWhenTheOtherFileChanges(t *testing.T) {
	textFormat(t)
	module(t, map[string]string{"go.mod": goMod, "p/p.go": "package p\n\nvar V = name\n", "p/x.go": "//go:build e2e\n\npackage p\n"})
	want := func(declared bool) {
		t.Helper()
		if _, stdout, _ := run("run"); strings.Contains(stdout, "p/x.go declares name") != declared {
			t.Errorf("declared %v:\n%s", declared, stdout)
		}
	}
	want(false)
	put(t, map[string]string{"p/x.go": "//go:build e2e\n\npackage p\n\nvar name int\n"})
	want(true)
	put(t, map[string]string{"p/x.go": "//go:build e2e\n\npackage p\n"})
	want(false)
}

// What each command says to run works.
func TestUndefinedNameInOtherCommands(t *testing.T) {
	files := map[string]string{"go.mod": goMod, "p/x.go": "//go:build e2e\n\npackage p\n\nconst name = 1\n", "p/p.go": "package p\n\nconst V = name\n"}
	const says = "\tp/x.go declares name, but //go:build e2e leaves it out of this build\n\tnext: "

	t.Run("init", func(t *testing.T) {
		initRepo(t, files)
		wantRefused(t, 2, says+"run GOFLAGS=-tags=e2e golyze init\n", "so nothing was written; run golyze init again with the build tags named above, or fix the errors first\n")
		t.Setenv("GOFLAGS", "-tags=e2e")
		wantInit(t, 0, "The build tags of GOFLAGS (e2e) are in builds of .golyze.yaml, so that golyze run without GOFLAGS checks the same code.\n")
		wantFile(t, ".golyze.yaml", initConfig+"\nbuilds:\n  default: { tags: [e2e] }\n")
		t.Setenv("GOFLAGS", "")
		if code, stdout, stderr := run("run"); code != 0 {
			t.Errorf("exit %d\n%s%s", code, stdout, stderr)
		}
	})
	t.Run("since a commit, and the baseline", func(t *testing.T) {
		ownGit(t)
		textFormat(t)
		module(t, files)
		put(t, map[string]string{".golyze.yaml": initConfig, "p/p.go": "package p\n"})
		git(t, "init", "-q")
		commitAll(t)
		put(t, map[string]string{"p/p.go": files["p/p.go"]})
		for _, args := range []string{"run --new=HEAD", "baseline", "baseline update --base=HEAD"} {
			_, stdout, stderr := run(strings.Fields(args)...)
			if !strings.Contains(stdout+stderr, says+"set `builds: ") {
				t.Errorf("golyze %s\n%s%s", args, stdout, stderr)
			}
		}
	})
}

// golyze init sets the tags only where the later runs can have them.
func TestInitWithBuildTags(t *testing.T) {
	t.Run("several", func(t *testing.T) {
		initRepo(t, map[string]string{"go.mod": goMod, "a.go": "package m\n"})
		t.Setenv("GOFLAGS", "-mod=mod -tags=a,b,c]")
		wantInit(t, 0, "The build tags of GOFLAGS (a, b) are in builds")
		wantFile(t, ".golyze.yaml", initConfig+"\nbuilds:\n  default: { tags: [a, b] }\n")
	})
	t.Run("none", func(t *testing.T) {
		initRepo(t, map[string]string{"go.mod": goMod, "a.go": "package m\n"})
		t.Setenv("GOFLAGS", "-mod=mod -tags=")
		if out := wantInit(t, 0); strings.Contains(out, "build tags") {
			t.Errorf("golyze init printed\n%s", out)
		}
		wantFile(t, ".golyze.yaml", initConfig)
	})
	// Runs of two .golyze.yaml files with different tags fail.
	t.Run("beside another configuration", func(t *testing.T) {
		initRepo(t, map[string]string{"go.mod": goMod, "a.go": "package m\n", "sub/a.go": "package sub\n", "sub/.golyze.yaml": initConfig})
		t.Setenv("GOFLAGS", "-tags=e2e")
		wantInit(t, 0, "The build tags of GOFLAGS (e2e) are not in .golyze.yaml, because one run also reads sub/.golyze.yaml, and all have to set the same ones. To have golyze run without GOFLAGS check the same code, add this to each:\nbuilds:\n  default: { tags: [e2e] }\n")
		wantFile(t, ".golyze.yaml", initConfig)
		t.Setenv("GOFLAGS", "")
		if code, stdout, stderr := run("run"); code != 0 {
			t.Errorf("exit %d\n%s%s", code, stdout, stderr)
		}
	})
}
