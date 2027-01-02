package cli

import (
	"cmp"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/golyze/golyze/internal/cachetest"
)

// TestCachedEdits makes edits to the module of package cachetest and compares
// a run on the cache from before with one on an empty cache, after each edit
// and again after it is taken back. Each case has its rules alone, since others
// can hide that they are stale.
//
// `go run ./internal/cachetest/generate` looks for cases that are missing
// here. A case that needs a rule written in Go belongs in internal/worker or
// with the other tests of this package, because it builds golyze.
func TestCachedEdits(t *testing.T) {
	const deprecated = cachetest.Deprecated
	module := cachetest.Module()
	replaced := func(name, old, new string) cachetest.Files {
		if !strings.Contains(module[name], old) {
			t.Fatalf("%s does not have %q", name, old)
		}
		return cachetest.Files{name: strings.Replace(module[name], old, new, 1)}
	}
	appended := func(name, text string) cachetest.Files {
		return cachetest.Files{name: module[name] + "\n" + text + "\n"}
	}
	const workspace = "go 1.27\n\nuse ./m\n\nreplace example.com/lib => ./lib2\n"
	// Two modules can have the package example.com/lib/v.
	otherModule := replaced("m/go.mod", "replace", "require example.com/lib/v v0.0.0\n\nreplace example.com/lib/v => ../v\n\nreplace")
	otherModule["v/go.mod"], otherModule["v/v.go"] = "module example.com/lib/v\n\ngo 1.27\n", "package v\n"
	otherModule["m/a/uses.go"] = "package a\n\nimport _ \"example.com/lib/v\"\n"
	// In a workspace, a module decides versions also when nothing imports it.
	selected := replaced("m/go.mod", "replace", "require (\n\texample.com/tool v1.0.0\n\texample.com/v v1.0.0\n)\n\nreplace")
	maps.Copy(selected, cachetest.Files{
		"go.work":     "go 1.27\n\nuse ./m\n\nreplace example.com/tool => ./tool\n\nreplace example.com/v v1.0.0 => ./v1\n\nreplace example.com/v v1.5.0 => ./v5\n",
		"tool/go.mod": "module example.com/tool\n\ngo 1.27\n",
		"v1/go.mod":   "module example.com/v\n\ngo 1.27\n",
		"v1/v.go":     "package v\n\nfunc F() {}\n",
		"v5/go.mod":   "module example.com/v\n\ngo 1.27\n",
		"v5/v.go":     "package v\n\n// Deprecated: use another.\nfunc F() {}\n",
		"m/a/uses.go": "package a\n\nimport \"example.com/v\"\n\nfunc Uses() { v.F() }\n",
	})

	const added = "package added\n\nimport \"strings\"\n\nfunc F() string { return strings.Title(\"x\") }\n"
	const withC = "package added\n\n// int f(void) { return 1; }\nimport \"C\"\n\nimport \"strings\"\n\nfunc F() string { return strings.Title(\"x\") }\n\nvar V = C.f()\n"
	never := func(name string) cachetest.Files { return cachetest.Files{name: "//go:build never\n\n" + added} }
	// go walks no module in testdata, unless a pattern starts there.
	inside := replaced("m/go.mod", "../lib", "./testdata/lib")
	inside["m/testdata/lib/go.mod"], inside["m/testdata/lib/lib.go"] = module["lib/go.mod"], module["lib/lib.go"]
	inside["m/testdata/lib/b/"] = ""
	insideTagged := maps.Clone(inside)
	maps.Copy(insideTagged, never("m/testdata/lib/tag/tag.go"))
	ruleModule := cachetest.Files{"m/.golyze/rules/go.mod": "module example.com/m/rules\n\ngo 1.27\n", "m/.golyze/rules/r.go": "package rules\n", "m/.golyze/rules/added/": ""}
	// Whether Logf passes its arguments on to fmt.Printf is in the body of a function of
	// another package.
	wrapper := cachetest.Files{
		"lib/log.go":   "package lib\n\nimport \"example.com/lib/out\"\n\nfunc Logf(format string, args ...any) { out.Printf(format, args...) }\n",
		"lib/out/o.go": "package out\n\nimport \"fmt\"\n\nfunc Printf(format string, args ...any) { fmt.Printf(format, args...) }\n",
		"m/a/uses.go":  "package a\n\nimport \"example.com/lib\"\n\nfunc Uses() { lib.Logf(\"%d\", \"x\") }\n",
	}
	noWrapper := cachetest.Edit{Write: cachetest.Files{"lib/out/o.go": "package out\n\nfunc Printf(format string, args ...any) {}\n"}}
	embeds := func(pattern, file string) cachetest.Files {
		return cachetest.Files{file: "x\n", "m/embeds/e.go": "package embeds\n\nimport \"embed\"\n\n//go:embed " + pattern + "\nvar Files embed.FS\n"}
	}

	for _, tc := range []struct {
		name  string
		rules []string
		// files are there from the start, beside those of the module.
		files cachetest.Files
		args  string // default: ./...
		dir   string // of the run, default: cachetest.Main
		// earlier is made before edit, which comes in its place without a run
		// in between.
		earlier, edit cachetest.Edit
		// same: the edit is one that changes nothing for a fresh run.
		same bool
		// many: the case runs among many rules, too, which also pass on facts and
		// look at importers. It is for an edit that changes what a package sees of
		// another. Which packages and files a run has does not depend on rules.
		many bool
		// cgo: the case needs a C compiler.
		cgo bool
		// stale and staleUndone name the open issue when the run after the
		// edit, or after it is taken back, is known to be wrong. The fix of
		// the issue removes them.
		stale, staleUndone string
	}{
		// What decides which packages and files a run covers.
		{name: "file added", rules: []string{deprecated}, edit: cachetest.Edit{Write: cachetest.Files{"m/a/added.go": "package a\n\nimport \"strings\"\n\nfunc Added() string { return strings.Title(\"x\") }\n"}}},
		{name: "file renamed", rules: []string{deprecated}, files: cachetest.Files{"m/named/one.go": added}, edit: cachetest.Edit{Remove: []string{"m/named/one.go"}, Write: cachetest.Files{"m/named/two.go": added}}},
		{name: "cgo file renamed", cgo: true, rules: []string{deprecated}, files: cachetest.Files{"m/named/one.go": withC}, edit: cachetest.Edit{Remove: []string{"m/named/one.go"}, Write: cachetest.Files{"m/named/two.go": withC}}},
		{name: "file deleted", rules: []string{deprecated}, edit: cachetest.Edit{Remove: []string{"m/remove/r.go"}}},
		{name: "package added", rules: []string{deprecated}, edit: cachetest.Edit{Write: cachetest.Files{"m/added/added.go": "package added\n\nimport \"strings\"\n\nfunc F() string { return strings.Title(\"x\") }\n"}}},
		{name: "file added to a package in testdata that is imported", rules: []string{deprecated}, edit: cachetest.Edit{Write: cachetest.Files{"m/testdata/t/added.go": cachetest.Closer("t")}}},
		{name: "file added to a package in a directory with _ that is imported", rules: []string{deprecated}, edit: cachetest.Edit{Write: cachetest.Files{"m/_x/added.go": cachetest.Closer("x")}}},
		{name: "package added in testdata", rules: []string{deprecated}, args: "./testdata/...", edit: cachetest.Edit{Write: cachetest.Files{"m/testdata/added/added.go": "package added\n\nimport \"strings\"\n\nfunc F() string { return strings.Title(\"x\") }\n"}}},
		{name: "package added in testdata beside the only one", rules: []string{deprecated}, files: cachetest.Files{"m/testdata/s/a/a.go": added, "m/testdata/s/b/": ""}, args: "./testdata/s/...", edit: cachetest.Edit{Write: cachetest.Files{"m/testdata/s/b/b.go": added}}},
		{name: "only file back in a package in testdata", rules: []string{deprecated}, files: never("m/testdata/tag/tag.go"), args: "./testdata/...", edit: cachetest.Edit{Write: cachetest.Files{"m/testdata/tag/tag.go": added}}},
		{name: "package added in a module that is replaced by one in testdata", rules: []string{deprecated}, files: inside, args: "example.com/lib/...", edit: cachetest.Edit{Write: cachetest.Files{"m/testdata/lib/b/b.go": added}}},
		{name: "only file back in a module that is replaced by one in testdata", rules: []string{deprecated}, files: insideTagged, args: "example.com/lib/...", edit: cachetest.Edit{Write: cachetest.Files{"m/testdata/lib/tag/tag.go": added}}},
		{name: "package added in the module of the rules", rules: []string{deprecated}, files: ruleModule, dir: "m/.golyze/rules", edit: cachetest.Edit{Write: cachetest.Files{"m/.golyze/rules/added/added.go": added}}},
		{name: "file added to a replaced module", many: true, rules: []string{deprecated}, edit: cachetest.Edit{Write: cachetest.Files{"lib/added.go": cachetest.Closer("lib")}}},
		{name: "function body edited in a replaced module", many: true, rules: []string{"govet/printf: error"}, files: wrapper, edit: noWrapper},
		// The result from before the earlier edit is for the same API, but for another body.
		{name: "function body edited after another function had another API", rules: []string{"govet/printf: error"}, files: wrapper,
			earlier: cachetest.Edit{Write: cachetest.Files{"lib/log.go": strings.Replace(wrapper["lib/log.go"], "{ out.Printf(format, args...) }", "int { out.Printf(format, args...); return 0 }", 1)}}, edit: noWrapper},
		{name: "only file of a replaced module deleted", many: true, rules: []string{deprecated}, edit: cachetest.Edit{Remove: []string{"lib/lib.go"}}},
		{name: "only file of an imported package in a directory with _ deleted", rules: []string{deprecated}, edit: cachetest.Edit{Remove: []string{"m/_x/x.go"}}},
		{name: "replacement changed", many: true, rules: []string{deprecated}, edit: cachetest.Edit{Write: replaced("m/go.mod", "../lib", "../lib2")}},
		{name: "go.work created in a parent directory", rules: []string{deprecated}, edit: cachetest.Edit{Write: cachetest.Files{"go.work": workspace}}},
		{name: "go.work edited in a parent directory", rules: []string{deprecated}, files: cachetest.Files{"go.work": workspace}, edit: cachetest.Edit{Write: cachetest.Files{"go.work": strings.Replace(workspace, "./lib2", "./lib", 1)}}},
		{name: "go.work deleted in a parent directory", rules: []string{deprecated}, files: cachetest.Files{"go.work": workspace}, edit: cachetest.Edit{Remove: []string{"go.work"}}},
		{name: "only file of a package left out of the build", rules: []string{deprecated}, edit: cachetest.Edit{Write: cachetest.Files{"m/remove/r.go": "//go:build never\n\n" + module["m/remove/r.go"]}}},
		{name: "malformed build constraint corrected", rules: []string{deprecated}, files: cachetest.Files{"m/a/added.go": "//go:build linux ||\n\n" + added}, edit: cachetest.Edit{Write: cachetest.Files{"m/a/added.go": strings.Replace(added, "package added", "package a", 1)}}},
		{name: "package added that an import of a replaced module misses", many: true, rules: []string{deprecated}, files: cachetest.Files{"m/a/uses.go": "package a\n\nimport \"example.com/lib/x/y\"\n\nfunc Uses() { y.F() }\n"}, edit: cachetest.Edit{Write: cachetest.Files{"lib/x/y/y.go": "package y\n\n// Deprecated: use another.\nfunc F() {}\n"}}},
		{name: "package added at an import path of another module", rules: []string{deprecated}, files: otherModule, edit: cachetest.Edit{Write: cachetest.Files{"lib/v/v.go": "package v\n"}}},
		{name: "go.mod added above an imported package", rules: []string{deprecated}, files: cachetest.Files{"m/a/uses.go": "package a\n\nimport _ \"example.com/lib/x/y\"\n", "lib/x/y/y.go": "package y\n"}, edit: cachetest.Edit{Write: cachetest.Files{"lib/x/go.mod": "module example.com/x\n\ngo 1.27\n"}}},
		{name: "go.mod added above the directory of the rules", rules: []string{deprecated}, files: cachetest.Files{"m/.golyze/rules/x/x.go": added}, args: "./.golyze/rules/...", edit: cachetest.Edit{Write: cachetest.Files{"m/.golyze/go.mod": "module example.com/x\n\ngo 1.27\n"}}},
		{name: "go.mod added above where a pattern starts in testdata", rules: []string{deprecated}, files: cachetest.Files{"m/testdata/s/a/a.go": added}, args: "./testdata/s/a/...", edit: cachetest.Edit{Write: cachetest.Files{"m/testdata/s/go.mod": "module example.com/x\n\ngo 1.27\n"}}},
		{name: "go.mod added above where a pattern starts in a replaced module", rules: []string{deprecated}, files: cachetest.Files{"lib/x/y/y.go": added}, args: "../lib/x/y/...", edit: cachetest.Edit{Write: cachetest.Files{"lib/x/go.mod": "module example.com/x\n\ngo 1.27\n"}}},
		{name: "go.mod edited of a replaced module without a package in the run", rules: []string{deprecated}, files: selected, edit: cachetest.Edit{Write: cachetest.Files{"tool/go.mod": selected["tool/go.mod"] + "\nrequire example.com/v v1.5.0\n"}}},
		{name: "go.mod broken of a workspace module without a package in the run", rules: []string{deprecated}, files: cachetest.Files{"go.work": workspace + "\nuse ./lib3\n", "lib3/go.mod": "module example.com/lib3\n\ngo 1.27\n"}, edit: cachetest.Edit{Write: cachetest.Files{"lib3/go.mod": "nonsense\n"}}},
		{name: "ignore directive added to the go.mod of a nested module", rules: []string{deprecated}, files: cachetest.Files{"m/sub/go.mod": "module example.com/sub\n\ngo 1.27\n", "m/sub/in/go.mod": "module example.com/in\n\ngo 1.27\n"}, edit: cachetest.Edit{Write: cachetest.Files{"m/sub/go.mod": "module example.com/sub\n\ngo 1.27\n\nignore ./in\n"}}},
		{name: "vendor directory added to a workspace", rules: []string{deprecated}, files: cachetest.Files{"go.work": workspace}, edit: cachetest.Edit{Write: cachetest.Files{"vendor/modules.txt": "## workspace\n"}}},
		{name: "only file back in a package named by its import path", rules: []string{deprecated}, files: cachetest.Files{"m/remove/r.go": "//go:build never\n\n" + module["m/remove/r.go"]}, args: "example.com/m/...", edit: cachetest.Edit{Write: cachetest.Files{"m/remove/r.go": module["m/remove/r.go"]}}},
		{name: "embedded file edited", rules: []string{deprecated}, edit: cachetest.Edit{Write: appended("m/embed/data.txt", "more")}, same: true},
		{name: "go.mod added in an embedded directory called testdata", rules: []string{deprecated}, files: embeds("testdata", "m/embeds/testdata/sub/a.txt"), edit: cachetest.Edit{Write: cachetest.Files{"m/embeds/testdata/sub/go.mod": "module example.com/other\n"}}},
		{name: "only file of an embedded directory with _ deleted", rules: []string{deprecated}, files: embeds("_assets/*", "m/embeds/_assets/sub/a.txt"), edit: cachetest.Edit{Remove: []string{"m/embeds/_assets/sub/a.txt"}}},
		{name: "file added for a pattern of go:embed that had none", rules: []string{deprecated}, files: embeds(".dot/*.txt", "m/embeds/.dot/a.md"), edit: cachetest.Edit{Write: cachetest.Files{"m/embeds/.dot/a.txt": "a\n"}}},
		// golyze skips app.ts, but without it the arguments are wrong.
		{name: "skipped argument deleted", rules: []string{deprecated}, files: cachetest.Files{"m/_web/app.ts": ""}, args: "remove/r.go ./_web/app.ts", edit: cachetest.Edit{Remove: []string{"m/_web/app.ts"}}},

		// What a package depends on in others.
		{name: "comment added", many: true, rules: []string{deprecated}, edit: cachetest.Edit{Write: appended("m/a/a.go", "// The end.")}, same: true},
		// The rule does not run on a package with a broken import. Among many
		// rules, others make golyze check d again anyway.
		{name: "blank import broken", many: true, rules: []string{"staticcheck/SA4006: error"}, edit: cachetest.Edit{Write: appended("m/a/a.go", "func Broken(")}},
		// c does not import a, whose method it calls.
		{name: "method of an indirect import deprecated", many: true, rules: []string{deprecated}, edit: cachetest.Edit{Write: replaced("m/a/a.go", "func (X) Old()", "// Old is old.\n//\n// Deprecated: use another.\nfunc (X) Old()")}},
		// b has a test, and c calls a method of a type of a.
		{name: "indirect import deleted", many: true, rules: []string{deprecated}, edit: cachetest.Edit{Remove: []string{"m/a/a.go"}}},
	} {
		for _, config := range []struct{ name, text string }{
			{"alone", cachetest.Config(tc.rules...)},
			{"with many", cachetest.ManyConfig(tc.rules...)},
		} {
			if config.name == "with many" && !tc.many {
				continue
			}
			t.Run(tc.name+"/"+config.name, func(t *testing.T) {
				t.Parallel()
				env := []string{keptEnv + "=2"}
				if tc.cgo {
					cCompiler(t)
					env = append(env, "CGO_ENABLED=1")
				}
				dir, cache := t.TempDir(), t.TempDir()
				write := func(files cachetest.Files) {
					t.Helper()
					if err := files.Write(dir); err != nil {
						t.Fatal(err)
					}
				}
				write(module)
				write(tc.files)
				write(cachetest.Files{"m/.golyze.yaml": config.text})
				exe, err := os.Executable()
				if err != nil {
					t.Fatal(err)
				}
				args := strings.Fields(tc.args)
				if len(args) == 0 {
					args = []string{"./..."}
				}
				run := cachetest.Command{Exe: exe, Dir: filepath.Join(dir, cmp.Or(tc.dir, cachetest.Main)), Env: env, Args: args, Limit: time.Minute}.Run
				// The first run is one on an empty cache, for the files as they
				// are again after each undo.
				base, _ := run(cache)

				check := func(step, stale string, runs cachetest.Runs) {
					t.Helper()
					diff := runs.Diff()
					switch {
					case !runs.Ended():
						t.Errorf("%s:\n%s", step, diff)
					case stale != "" && diff == "":
						t.Errorf("%s: the cache no longer changes what golyze reports: remove the mark of %s from this case", step, stale)
					case stale == "" && diff != "":
						t.Errorf("%s: the cache changes what golyze reports\n%s", step, diff)
					}
				}
				change := func(e cachetest.Edit) (undo func()) {
					t.Helper()
					back, err := e.Apply(dir)
					if err != nil {
						t.Fatal(err)
					}
					return func() {
						t.Helper()
						if err := back(); err != nil {
							t.Fatal(err)
						}
					}
				}
				if len(tc.earlier.Write)+len(tc.earlier.Remove) > 0 {
					undo := change(tc.earlier)
					check("after the earlier edit", "", cachetest.Compare(cache, t.TempDir(), run))
					undo()
				}
				undo := change(tc.edit)
				edited := cachetest.Compare(cache, t.TempDir(), run)
				check("after the edit", tc.stale, edited)
				if same := slices.Equal(edited.Fresh, base); same != tc.same {
					t.Errorf("the edit leaves what a run on an empty cache reports as it was: %v, want %v\n%s", same, tc.same, strings.Join(base, "\n"))
				}
				undo()
				back, _ := run(cache)
				check("after undoing the edit", tc.staleUndone, cachetest.Runs{Cached: back, Fresh: base})
			})
		}
	}
}

// cCompiler returns the C compiler of go, and skips the test without one.
func cCompiler(t *testing.T) string {
	t.Helper()
	out, err := exec.Command("go", "env", "CC").Output()
	if err != nil {
		t.Fatal(err)
	}
	cc := strings.TrimSpace(string(out))
	if _, err := exec.LookPath(strings.Fields(cc)[0]); err != nil {
		t.Skip("no C compiler")
	}
	return cc
}

// TestCachedPermissions is TestCachedEdits for what may be read, which changes
// no modification time. A run that cannot read a part of the module fails, as
// go list does, and names it.
func TestCachedPermissions(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("permissions do not keep this user from reading")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	module := cachetest.Module()
	const added = "package added\n\nimport \"strings\"\n\nfunc F() string { return strings.Title(\"x\") }\n"
	// c imports b, which the runs of one package depend on.
	user := cachetest.Files{"m/c/user.go": "package c\n\nimport \"strings\"\n\nfunc R() string { return strings.Title(\"x\") }\n"}
	replaced := cachetest.Files{"lib/sub/s.go": "package sub\n", "m/c/user.go": "package c\n\nimport (\n\t\"strings\"\n\n\t_ \"example.com/lib/sub\"\n)\n\nfunc R() string { return strings.Title(\"x\") }\n"}
	// Sorted before most packages of the module, which go list then leaves out.
	dir := cachetest.Files{"m/aaa/added.go": added}
	for _, tc := range []struct {
		name  string
		files cachetest.Files
		args  string // default: ./...
		path  string // loses its permissions
		mode  os.FileMode
		// read: go does not read path, so the run does not fail.
		read bool
		// dependency: path is in a package that the run only imports, so
		// it reports the import.
		dependency bool
		// indexed: go has the files in the index of its build cache, and opens none.
		indexed bool
	}{
		{name: "directory", files: dir, path: "m/aaa"},
		{name: "directory without search permission", files: dir, path: "m/aaa", mode: 0o444},
		{name: "directory without read permission", files: dir, path: "m/aaa", mode: 0o111},
		{name: "directory without Go files", files: cachetest.Files{"m/aaa/data.txt": ""}, path: "m/aaa"},
		{name: "directory with a module pattern", files: dir, args: "example.com/m/...", path: "m/aaa"},
		{name: "directory without search permission with a module pattern", files: dir, args: "example.com/m/...", path: "m/aaa", mode: 0o444},
		{name: "directory in testdata that the pattern starts in", files: cachetest.Files{"m/testdata/s/a/a.go": added, "m/testdata/s/b/b.go": added}, args: "./testdata/s/...", path: "m/testdata/s/b"},
		{name: "one file of a package", files: cachetest.Files{"m/aaa/a.go": "package added\n", "m/aaa/added.go": added}, path: "m/aaa/added.go"},
		{name: "one file of a package in go's index", files: cachetest.Files{"m/aaa/a.go": "package added\n", "m/aaa/added.go": added}, path: "m/aaa/added.go", indexed: true},
		{name: "directory with _", files: cachetest.Files{"m/_aaa/added.go": added}, path: "m/_aaa", read: true},
		{name: "directory with .", files: cachetest.Files{"m/.aaa/added.go": added}, path: "m/.aaa", read: true},
		{name: "testdata", files: cachetest.Files{"m/testdata/aaa/added.go": added}, path: "m/testdata", read: true},
		{name: "directory in a nested module", files: cachetest.Files{"m/aaa/go.mod": "module example.com/aaa\n\ngo 1.27\n", "m/aaa/b/added.go": added}, path: "m/aaa/b", read: true},
		{name: "directory of a dependency", files: user, args: "./c", path: "m/b", dependency: true},
		{name: "file of a dependency", files: user, args: "./c", path: "m/b/b.go", dependency: true},
		{name: "file of a dependency in go's index", files: user, args: "./c", path: "m/b/b.go", dependency: true, indexed: true},
		{name: "directory of a dependency in a replaced module", files: replaced, path: "lib/sub", dependency: true},
		{name: "file of a dependency in a replaced module", files: replaced, path: "lib/sub/s.go", dependency: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			root, cache := t.TempDir(), t.TempDir()
			for _, files := range []cachetest.Files{module, tc.files, {"m/.golyze.yaml": cachetest.Config(cachetest.Deprecated)}} {
				if err := files.Write(root); err != nil {
					t.Fatal(err)
				}
			}
			path := filepath.Join(root, filepath.FromSlash(tc.path))
			fi, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			chmod := func(mode os.FileMode) {
				t.Helper()
				if err := os.Chmod(path, mode); err != nil {
					t.Fatal(err)
				}
			}
			t.Cleanup(func() { _ = os.Chmod(path, fi.Mode()) })
			args := strings.Fields(cmp.Or(tc.args, "./..."))
			run := cachetest.Command{Exe: exe, Dir: filepath.Join(root, cachetest.Main), Env: []string{keptEnv + "=2"}, Args: args, Limit: time.Minute}.Run
			check := func(step string, runs cachetest.Runs) {
				t.Helper()
				if diff := runs.Diff(); !runs.Ended() || diff != "" {
					t.Errorf("%s: the cache changes what golyze reports\n%s", step, diff)
				}
			}
			if tc.indexed {
				// go indexes no package with a file that is two seconds old or less.
				dir, old := filepath.Dir(path), time.Now().Add(-time.Hour)
				entries, err := os.ReadDir(dir)
				if err != nil {
					t.Fatal(err)
				}
				for _, e := range entries {
					if err := os.Chtimes(filepath.Join(dir, e.Name()), old, old); err != nil {
						t.Fatal(err)
					}
				}
				list := exec.Command("go", "list", ".")
				list.Dir = dir
				if out, err := list.CombinedOutput(); err != nil {
					t.Fatalf("%v: %s", err, out)
				}
			}
			// The first run on the cache is one that cannot read, then one that can.
			chmod(tc.mode)
			unreadable, _ := run(cache)
			all := strings.Join(unreadable, "\n")
			failed := strings.Contains(all, "permission denied") && strings.Contains(all, filepath.Base(path)) && !slices.Contains(unreadable, "exit code 1")
			switch {
			case tc.dependency:
				if !strings.Contains(all, "golyze/typecheck") || !strings.Contains(all, "permission denied") {
					t.Errorf("the import is not reported:\n%s", all)
				}
			case failed == tc.read:
				t.Errorf("the run failing for the permissions is %v, want %v:\n%s", failed, !tc.read, all)
			}
			chmod(fi.Mode())
			back := cachetest.Compare(cache, t.TempDir(), run)
			check("after the permissions came back", back)
			if !slices.Contains(back.Fresh, "exit code 1") {
				t.Errorf("the readable module reports nothing:\n%s", strings.Join(back.Fresh, "\n"))
			}
			// What a run on an empty cache reports for each of the two is known by now.
			chmod(tc.mode)
			again, _ := run(cache)
			check("after a run that read everything", cachetest.Runs{Cached: again, Fresh: unreadable})
			chmod(fi.Mode())
			again, _ = run(cache)
			check("after the permissions came back again", cachetest.Runs{Cached: again, Fresh: back.Fresh})
		})
	}
}

// TestCachedEnvironment is TestCachedEdits for the variables that decide what a
// run finds, and for the go.mod that one of them names.
func TestCachedEnvironment(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the compiler and pkg-config are shell scripts")
	}
	cc := cCompiler(t)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	// T is a number unless the compiler is told that it is a pointer.
	cgo := func(directive string) cachetest.Files {
		return cachetest.Files{"m/importer/i.go": "package importer\n\nimport \"example.com/m/cgo\"\n\nvar V = cgo.V\n", "m/cgo/c.go": "package cgo\n\n// " + directive + "\n// #ifdef POINTER\n// typedef int *T;\n// #else\n// typedef int T;\n// #endif\nimport \"C\"\n\nvar V C.T = 1\n"}
	}
	module := cachetest.Module()
	for _, tc := range []struct {
		name   string
		files  cachetest.Files
		edit   cachetest.Edit
		before string // DIR is the directory of the files
		after  string // default: before
		args   string // default: ./...
	}{
		{name: "CC", files: cgo("// See below."), before: "CC=" + cc, after: "CC=DIR/cc"},
		{name: "PKG_CONFIG", files: cgo("#cgo pkg-config: some"), before: "PKG_CONFIG=DIR/no-flags", after: "PKG_CONFIG=DIR/pointer"},
		{name: "PKG_CONFIG_PATH", files: cgo("#cgo pkg-config: some"), before: "PKG_CONFIG_PATH=DIR/number", after: "PKG_CONFIG_PATH=DIR/pointers"},
		{name: "file that pkg-config reads", files: cgo("#cgo pkg-config: some"), before: "PKG_CONFIG_PATH=DIR/number",
			edit: cachetest.Edit{Write: cachetest.Files{"number/some": "-DPOINTER\n"}}},
		{name: "pkg-config fails for an import", files: cgo("#cgo pkg-config: some"), before: "PKG_CONFIG_PATH=DIR/number", after: "PKG_CONFIG_PATH=DIR/nowhere", args: "./importer"},
		{name: "CPATH", files: cgo("#include <some.h>"), before: "CPATH=DIR/number", after: "CPATH=DIR/pointers"},
		{name: "C_INCLUDE_PATH", files: cgo("#include <some.h>"), before: "C_INCLUDE_PATH=DIR/number", after: "C_INCLUDE_PATH=DIR/pointers"},
		{name: "file that -modfile names", files: cachetest.Files{"other.mod": module["m/go.mod"]},
			edit:   cachetest.Edit{Write: cachetest.Files{"other.mod": strings.Replace(module["m/go.mod"], "../lib", "../lib2", 1)}},
			before: "GOFLAGS=-modfile=DIR/other.mod"},
		{name: "file that a quoted -modfile names", files: cachetest.Files{"other.mod": module["m/go.mod"]},
			edit:   cachetest.Edit{Write: cachetest.Files{"other.mod": strings.Replace(module["m/go.mod"], "../lib", "../lib2", 1)}},
			before: "GOFLAGS='-modfile=DIR/other.mod'"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir, cache := t.TempDir(), t.TempDir()
			for _, files := range []cachetest.Files{module, {
				"m/.golyze.yaml":  cachetest.Config(cachetest.Deprecated),
				"cc":              "#!/bin/sh\nexec " + cc + " -DPOINTER \"$@\"\n",
				"no-flags":        "#!/bin/sh\n",
				"pointer":         "#!/bin/sh\ncase $1 in --cflags) echo -DPOINTER ;; esac\n",
				"from-path":       "#!/bin/sh\ncase $1 in --cflags) cat \"$PKG_CONFIG_PATH/some\" ;; esac\n",
				"number/some":     "\n",
				"pointers/some":   "-DPOINTER\n",
				"number/some.h":   "\n",
				"pointers/some.h": "#define POINTER\n",
			}, tc.files} {
				if err := files.Write(dir); err != nil {
					t.Fatal(err)
				}
			}
			for _, name := range []string{"cc", "no-flags", "pointer", "from-path"} {
				if err := os.Chmod(filepath.Join(dir, name), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			// golyze keeps no result of a header that was written just before the run.
			old := time.Now().Add(-time.Hour)
			for _, name := range []string{"number/some.h", "pointers/some.h"} {
				if err := os.Chtimes(filepath.Join(dir, name), old, old); err != nil {
					t.Fatal(err)
				}
			}
			with := func(env string) cachetest.Runner {
				env = strings.ReplaceAll(env, "DIR", dir)
				return cachetest.Command{Exe: exe, Dir: filepath.Join(dir, cachetest.Main), Env: []string{keptEnv + "=2", "CGO_ENABLED=1", "PKG_CONFIG=" + filepath.Join(dir, "from-path"), env}, Args: []string{cmp.Or(tc.args, "./...")}, Limit: time.Minute}.Run
			}
			base, _ := with(tc.before)(cache)
			if _, err := tc.edit.Apply(dir); err != nil {
				t.Fatal(err)
			}
			runs := cachetest.Compare(cache, t.TempDir(), with(cmp.Or(tc.after, tc.before)))
			if diff := runs.Diff(); diff != "" {
				t.Errorf("the cache changes what golyze reports\n%s", diff)
			}
			if slices.Equal(runs.Fresh, base) {
				t.Errorf("the change leaves what golyze reports as it was:\n%s", strings.Join(base, "\n"))
			}
		})
	}
}

// TestCachedUserSettings is TestCachedEnvironment for the file of go env -w,
// which the go command finds by HOME, XDG_CONFIG_HOME or GOENV.
func TestCachedUserSettings(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	// The home directories of the test have caches of their own by default.
	out, err := exec.Command("go", "env", "GOCACHE", "GOMODCACHE").Output()
	if err != nil {
		t.Fatal(err)
	}
	caches := strings.Split(strings.TrimSpace(string(out)), "\n")
	for _, tc := range []struct {
		name          string
		before, after []string // DIR is the directory of the files
		// found is whether the second run finds what the first does not. If not,
		// cached is whether its result is that of the first.
		found, cached bool
		linux         bool // XDG_CONFIG_HOME counts only there
	}{
		{name: "HOME", found: true, before: []string{"HOME=DIR/empty"}, after: []string{"HOME=DIR/tagged"}},
		// GOPATH does not tell the two apart.
		{name: "HOME, one GOPATH", found: true, before: []string{"HOME=DIR/empty", "GOPATH=DIR/gopath"}, after: []string{"HOME=DIR/tagged", "GOPATH=DIR/gopath"}},
		{name: "XDG_CONFIG_HOME", found: true, linux: true, before: []string{"XDG_CONFIG_HOME=DIR/empty/.config"}, after: []string{"XDG_CONFIG_HOME=DIR/tagged/.config"}},
		{name: "GOENV", found: true, before: []string{"GOENV=DIR/untagged.env"}, after: []string{"GOENV=DIR/tagged/.config/go/env"}},
		{name: "HOME moves GOPATH", before: []string{"HOME=DIR/empty"}, after: []string{"HOME=DIR/other"}},
		{name: "HOME, GOPATH in the environment", cached: true, before: []string{"HOME=DIR/empty", "GOPATH=DIR/gopath"}, after: []string{"HOME=DIR/other", "GOPATH=DIR/gopath"}},
		{name: "HOME, the same file", cached: true, before: []string{"HOME=DIR/same1"}, after: []string{"HOME=DIR/same2"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.linux && runtime.GOOS != "linux" {
				t.Skip("go does not read XDG_CONFIG_HOME here")
			}
			t.Parallel()
			dir, cache := t.TempDir(), t.TempDir()
			files := cachetest.Files{
				"m/go.mod":       "module example.com/m\n\ngo 1.27\n",
				"m/.golyze.yaml": "rules:\n  modernize/any: error\n",
				"m/a.go":         "package m\n",
				"m/extra.go":     "//go:build extra\n\npackage m\n\nvar V interface{}\n",
				"untagged.env":   "",
			}
			// Where go has the file on Linux and on macOS.
			for _, config := range []string{".config/go", "Library/Application Support/go"} {
				for _, home := range []string{"empty", "other", "tagged", "same1", "same2"} {
					// Or go starts a process that writes to the directory after the test.
					files[home+"/"+config+"/telemetry/mode"] = "off"
				}
				files["tagged/"+config+"/env"] = "GOFLAGS=-tags=extra\n"
				for _, home := range []string{"same1", "same2"} {
					files[home+"/"+config+"/env"] = "GOFLAGS=-tags=extra\nGOPATH=" + filepath.Join(dir, "gopath") + "\n"
				}
			}
			if err := files.Write(dir); err != nil {
				t.Fatal(err)
			}
			with := func(env []string, args ...string) cachetest.Runner {
				all := []string{keptEnv + "=2", "GOENV=", "GOPATH=", "GOFLAGS=", "XDG_CONFIG_HOME=", "GOCACHE=" + caches[0], "GOMODCACHE=" + caches[1]}
				for _, kv := range env {
					all = append(all, strings.ReplaceAll(kv, "DIR", dir))
				}
				return cachetest.Command{Exe: exe, Dir: filepath.Join(dir, "m"), Env: all, Args: append(args, "./..."), Limit: time.Minute}.Run
			}
			base, _ := with(tc.before)(cache)
			if !tc.found {
				// As the home directory of an earlier CI job is.
				home := strings.TrimPrefix(tc.before[0], "HOME=DIR/")
				if err := os.RemoveAll(filepath.Join(dir, home)); err != nil {
					t.Fatal(err)
				}
				second, _ := with(tc.after, "-v")(cache)
				log := strings.Join(second, "\n")
				if got := strings.Contains(log, "no change since the last run"); got != tc.cached {
					t.Errorf("the second run comes from the cache: %v, want %v:\n%s", got, tc.cached, log)
				}
				return
			}
			runs := cachetest.Compare(cache, t.TempDir(), with(tc.after))
			if diff := runs.Diff(); diff != "" {
				t.Errorf("the cache changes what golyze reports\n%s", diff)
			}
			if slices.Equal(runs.Fresh, base) {
				t.Errorf("the change leaves what golyze reports as it was:\n%s", strings.Join(base, "\n"))
			}
		})
	}
}
