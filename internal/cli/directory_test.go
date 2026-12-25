package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A cached run says what one without the cache does, wherever the run that
// filled the cache was started and whatever changed since.
func TestCachedRunFromAnotherDirectory(t *testing.T) {
	loop := "\n\ts := 0\n\tfor i := 0; i < 10; i++ {\n\t\tif i > 2 {\n\t\t\ts += i\n\t\t} else {\n\t\t\ts -= i\n\t\t}\n\t}\n\treturn s\n}\n"
	depguard := func(glob string) string {
		return "rules:\n  depguard/import-not-allowed: { level: error, options: { rules: { main: { files: ['" + glob + "'], deny: [{ pkg: fmt, desc: no }] } } } }\n"
	}
	const fmtUser = "package sub\n\nimport \"fmt\"\n\nvar _ = fmt.Sprint\n"
	for _, tt := range []struct {
		name  string
		files map[string]string
		want  string // in the output of both directories
	}{
		{"dupl", map[string]string{
			"golyze.yaml": "rules:\n  dupl/duplicate-code: { level: error, options: { threshold: 10 } }\n",
			"sub/a.go":    "package sub\n\nfunc A() int {" + loop,
			"sub/b.go":    "package sub\n\nfunc B() int {" + loop,
		}, "duplicate of `sub/b.go:"},
		{"gochecksumtype", map[string]string{
			"golyze.yaml": "rules:\n  gochecksumtype/non-exhaustive-sumtype: error\n",
			"sub/a.go":    "package sub\n\n//sumtype:decl\ntype T interface{ t() }\n\ntype A struct{}\n\nfunc (A) t() {}\n\ntype B struct{}\n\nfunc (B) t() {}\n\nfunc F(x T) {\n\tswitch x.(type) {\n\tcase A:\n\t}\n}\n",
		}, "(from sub/a.go:4:6)"},
		{"depguard with a placeholder", map[string]string{"golyze.yaml": depguard("${base-path}/sub/*.go"), "sub/a.go": fmtUser}, "'fmt' is not allowed"},
		{"depguard with a relative glob", map[string]string{"golyze.yaml": depguard("sub/*.go"), "sub/a.go": fmtUser}, "'fmt' is not allowed"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			tt.files["go.mod"] = goMod
			module(t, tt.files)
			root, err := os.Getwd()
			if err != nil {
				t.Fatal(err)
			}
			for _, dir := range []string{".", "sub"} {
				t.Chdir(filepath.Join(root, dir))
				wantSameWithoutCache(t, dir, tt.want)
			}
		})
	}
}

// Whether the checks that need Go 1.22 run depends on the module of a package,
// and not on the module that the run is started in.
func TestLoopChecksGoByTheirOwnModule(t *testing.T) {
	module(t, map[string]string{
		"go.work":     "go 1.25\n\nuse (\n\t./new\n\t./old\n)\n",
		"golyze.yaml": "rules:\n  intrange/int-range: error\n",
		"new/go.mod":  "module example.com/new\n\ngo 1.25\n",
		"new/n.go":    "package n\n\nfunc F() (s int) {\n\tfor i := 0; i < 10; i++ {\n\t\ts++\n\t}\n\treturn s\n}\n",
		"old/go.mod":  "module example.com/old\n\ngo 1.21\n",
		"old/o.go":    "package o\n",
	})
	t.Chdir("old")
	const want = "intrange/int-range"
	wantSameWithoutCache(t, "from a module with go 1.21", want, "../new/...")
	put(t, map[string]string{"go.mod": "module example.com/old\n\ngo 1.25\n"})
	wantSameWithoutCache(t, "after an edit of its go line", want, "../new/...")
}

// A //line directive can name a file of another module, whose go.mod the cache
// does not know.
func TestLoopChecksInAFileGeneratedFromAnotherModule(t *testing.T) {
	module(t, map[string]string{
		"go.mod":      goMod,
		"golyze.yaml": "rules:\n  intrange/int-range: error\n",
		"a.go":        "//line old/a.tmpl.go:1\npackage m\n",
		"b.go":        "package m\n\nfunc F() (s int) {\n\tfor i := 0; i < 10; i++ {\n\t\ts++\n\t}\n\treturn s\n}\n",
		"old/go.mod":  "module example.com/old\n\ngo 1.21\n",
		"old/o.go":    "package old\n",
	})
	wantSameWithoutCache(t, "beside a module with go 1.21", "intrange/int-range")
}

func wantSameWithoutCache(t *testing.T, what, want string, args ...string) {
	t.Helper()
	code, cached, stderr := run(append([]string{"run"}, args...)...)
	freshCode, fresh, _ := run(append([]string{"run", "--no-cache"}, args...)...)
	if code != freshCode || cached != fresh {
		t.Errorf("%s: with the cache, exit %d:\n%s%swithout, exit %d:\n%s", what, code, cached, stderr, freshCode, fresh)
	}
	if !strings.Contains(fresh, want) {
		t.Errorf("%s: want %q in\n%s", what, want, fresh)
	}
}

// The files of the code before the change are in a copy, where the globs of the
// options have to match them too.
func TestRunChangedWithGlobsInOptions(t *testing.T) {
	const config = "rules:\n  depguard/import-not-allowed: { level: error, options: { rules: { main: { files: ['sub/*.go'], deny: [{ pkg: fmt, desc: no }] } } } }\n"
	const user = "package sub\n\nimport \"fmt\"\n\nvar _ = fmt.Sprint\n"
	const added = "package sub\n\nimport \"fmt\"\n\nvar _ = fmt.Sprintln\n"
	t.Run("through a symbolic link", func(t *testing.T) {
		changedRepo(t)
		put(t, map[string]string{"golyze.yaml": config, "sub/old.go": user})
		commitAll(t)
		put(t, map[string]string{"sub/new.go": added})
		dir, err := os.Getwd()
		if err != nil {
			t.Fatal(err)
		}
		link := filepath.Join(t.TempDir(), "link")
		if err := os.Symlink(dir, link); err != nil {
			t.Fatal(err)
		}
		for _, dir := range []string{dir, link} {
			t.Chdir(dir)
			wantSinceHead(t, 1, "sub/new.go:3 depguard/import-not-allowed\n1 new since HEAD (1 existing not shown)\n")
		}
	})
	t.Run("in a module that moved", func(t *testing.T) {
		changedRepo(t)
		put(t, map[string]string{"m/go.mod": "module example.com/n\n\ngo 1.25\n", "m/golyze.yaml": config, "m/sub/old.go": user})
		commitAll(t)
		git(t, "mv", "m", "n")
		put(t, map[string]string{"n/sub/new.go": added})
		t.Chdir("n")
		wantSinceHead(t, 1, "sub/new.go:3 depguard/import-not-allowed\n1 new since HEAD (1 existing not shown)\n")
	})
}

func TestPathsInMessages(t *testing.T) {
	const sum = "//sumtype:decl\ntype T interface{ t() }\n\ntype A struct{}\n\nfunc (A) t() {}\n\ntype B struct{}\n\nfunc (B) t() {}\n\nfunc F(x T) {\n\tswitch x.(type) {\n\tcase A:\n\t}\n}\n"
	for _, tt := range []struct{ name, src, want string }{
		// The first file of the package is one that cgo wrote.
		{"cgo", "package sub\n\nimport \"C\"\n\n" + sum, "(from sub/a.go:6:6)"},
		{"line directive without a column", "//line a.y:1\npackage sub\n\n" + sum, "(from sub/a.y:4)"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			module(t, map[string]string{
				"go.mod":      goMod,
				"golyze.yaml": "rules:\n  gochecksumtype/non-exhaustive-sumtype: error\n",
				"sub/a.go":    tt.src,
			})
			wantSameWithoutCache(t, tt.name, tt.want)
		})
	}
}

// The cgo tool resolves the links of the directory it runs in unless told its name,
// which put the files that import "C" outside the directory of the run.
func TestCgoFilesThroughALink(t *testing.T) {
	src := func(imports string) string {
		return "package p\n\n" + imports + "import \"errors\"\n\nfunc F() {\n\terrors.New(\"a\")\n}\n"
	}
	module(t, map[string]string{
		"real/go.mod": goMod,
		"real/p/c.go": src("import \"C\"\n"),
		"real/p/p.go": strings.ReplaceAll(src(""), "F()", "G()"),
	})
	if err := os.Symlink("real", "link"); err != nil {
		t.Skip(err)
	}
	top, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	const cgo, plain = "p/c.go:7 govet/unusedresult\n", "p/p.go:6 govet/unusedresult\n"
	for _, tt := range []struct{ name, config, want string }{
		{"no globs", "rules:\n  govet/unusedresult: error\n", cgo + plain},
		{"ignored", "rules:\n  govet/unusedresult: error\nignores: [\"p/c.go\"]\n", plain},
		{"turned on", "rules:\n  govet/unusedresult: off\noverrides:\n  - files: [\"p/c.go\"]\n    rules:\n      govet/unusedresult: error\n", cgo},
		{"turned off", "rules:\n  govet/unusedresult: error\noverrides:\n  - files: [\"p/c.go\"]\n    rules:\n      govet/unusedresult: off\n", plain},
	} {
		for _, from := range []string{"real", "link"} {
			t.Run(tt.name+" in "+from, func(t *testing.T) {
				dir := filepath.Join(top, from)
				t.Chdir(dir)
				put(t, map[string]string{"golyze.yaml": tt.config})
				wantRun(t, tt.name, 1, tt.want, "./...")
				_, stdout, stderr := run("run", "--format", "json", "./...")
				for line := range strings.Lines(tt.want) {
					name, _, _ := strings.Cut(line, ":")
					if path, _ := json.Marshal(filepath.Join(dir, name)); !strings.Contains(stdout, string(path)) {
						t.Errorf("want %s in\n%s%s", path, stdout, stderr)
					}
				}
			})
		}
	}
}

// The migration writes the placeholders of golangci-lint as relative globs.
func TestMigratedGlobsMatch(t *testing.T) {
	for _, glob := range []string{"${base-path}/*.go", "${config-path}/{a,b}.go"} {
		t.Run(glob, func(t *testing.T) {
			module(t, map[string]string{
				"go.mod":        goMod,
				".golangci.yml": "version: \"2\"\nlinters:\n  default: none\n  enable: [depguard]\n  settings:\n    depguard:\n      rules:\n        main:\n          files: ['" + glob + "']\n          deny: [{ pkg: fmt, desc: no }]\n",
				"a.go":          "package m\n\nimport \"fmt\"\n\nvar _ = fmt.Sprint\n",
			})
			code, converted, stderr := run("migrate", "golangci-lint", "-o", "-")
			if code != 0 {
				t.Fatalf("exit %d: %s", code, stderr)
			}
			put(t, map[string]string{"golyze.yaml": converted})
			wantSameWithoutCache(t, glob, "'fmt' is not allowed")
		})
	}
}
