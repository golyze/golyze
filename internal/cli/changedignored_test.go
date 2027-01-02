package cli

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/golyze/golyze/internal/report"
)

// The state before the change can need ignored files that the run on the
// working tree does not read.
func TestRunChangedCopiesTheIgnoredFilesOfWhatLeftTheBuild(t *testing.T) {
	const compared = "0 new since HEAD (1 existing not shown)\n"
	const lost = "not compared: app (does not type-check at HEAD)\n" + compared
	const nested = "module example.com/app\n\ngo 1.25\n"
	const root = "module example.com/m\n\ngo 1.25\n"
	const libMod = "module example.com/lib\n\ngo 1.25\n"
	const usesLib = "package app\n\nimport \"example.com/lib\"\n\nfunc Run() { lib.L() }\n"
	for _, tc := range []struct {
		name          string
		before, after map[string]string
		want          string
	}{
		{
			name:  "a package that got a go.mod",
			after: map[string]string{"app/go.mod": nested},
			want:  compared,
		},
		{
			name: "with embedded files below it",
			before: map[string]string{
				"app/e.go":           "package app\n\nimport \"embed\"\n\n//go:embed static\nvar Static embed.FS\n",
				"app/static/a/v.dat": "v",
			},
			after: map[string]string{"app/go.mod": nested},
			want:  compared,
		},
		{
			// Nothing of git says that there is a package.
			name: "with a package that git ignores below it",
			before: map[string]string{
				"app/app.go":       "package app\n\nimport \"example.com/m/app/sub\"\n\nfunc Run() { sub.S() }\n",
				"app/sub/s.gen.go": "package sub\n\nfunc S() {}\n",
			},
			after: map[string]string{"app/go.mod": nested},
			want:  lost,
		},
		{
			name: "a module that is imported no more",
			before: map[string]string{
				"go.mod": root + "\nrequire example.com/lib v0.0.0\n\nreplace example.com/lib => ./lib\n",
				"go.sum": "", "lib/go.mod": libMod, "lib/l.go": "package lib\n", "lib/l.gen.go": "package lib\n\nfunc L() {}\n",
				"app/app.go": usesLib,
			},
			after: map[string]string{"app/app.go": "package app\n"},
			want:  "0 new since HEAD (1 existing not shown)\n",
		},
		{
			name: "a module that left the workspace",
			before: map[string]string{
				"go.work": "go 1.25\n\nuse (\n\t.\n\t./lib\n)\n", "lib/go.mod": libMod, "lib/l.go": "package lib\n", "lib/l.gen.go": "package lib\n\nfunc L() {}\n",
				"app/app.go": usesLib,
			},
			after: map[string]string{"go.work": "go 1.25\n\nuse .\n", "app/app.go": "package app\n"},
			want:  compared,
		},
		{
			name:   "a package that did not type-check",
			before: map[string]string{"app/bad.go": "package app\n\nfunc Bad() { missing() }\n"},
			after:  map[string]string{"app/go.mod": nested},
			want:   lost,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			changedRepo(t)
			if err := os.RemoveAll("app"); err != nil {
				t.Fatal(err)
			}
			put(t, map[string]string{
				".gitignore":    "*.gen.go\n*.dat\n",
				".golyze.yaml":  callerRules,
				"app/app.go":    "package app\n\nfunc Run() { generated() }\n",
				"app/x.gen.go":  "package app\n\nfunc generated() {}\n",
				"other/old.go":  "package other" + badF,
				"other/go.keep": "",
			})
			if err := os.RemoveAll("lib"); err != nil {
				t.Fatal(err)
			}
			put(t, tc.before)
			commitAll(t)
			put(t, tc.after)
			for range 2 { // the second time with the copy that is there
				wantSinceHead(t, 0, tc.want)
			}
		})
	}
}

// The files that only the old code needs can hide no finding that the change
// added: not one that they have themselves, and none of a module that git
// ignores.
func TestRunChangedKeepsFindingsBesideIgnoredFiles(t *testing.T) {
	const call = "\n\nimport \"errors\"\n\nfunc F() { errors.New(\"new\") }\n"
	for _, tc := range []struct {
		name          string
		before, after map[string]string
	}{
		{
			name:   "a module that git ignores",
			before: map[string]string{"magefile.go": "//go:build mage\n\npackage main\n"},
			after:  map[string]string{"scratch/go.mod": "module scratch\n\ngo 1.25\n", "scratch/s.go": "package s" + call},
		},
		{
			name:   "a module that git ignores where the package was",
			before: map[string]string{"old/old.go": "package old\n", "old/s.gen.go": "package old" + call},
			after:  map[string]string{"old/go.mod": "module example.com/old\n\ngo 1.25\n", ".git/info/exclude": "go.mod\n"},
		},
		{
			name:   "an ignored file of a package that got a go.mod",
			before: map[string]string{"old/old.go": "package old\n", "old/s.gen.go": "package old" + call},
			after:  map[string]string{"old/go.mod": "module example.com/old\n\ngo 1.25\n"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			changedRepo(t)
			put(t, map[string]string{".gitignore": "*.gen.go\nscratch/\n", ".golyze.yaml": callerRules})
			put(t, tc.before)
			commitAll(t)
			put(t, tc.after)
			put(t, map[string]string{"new/new.go": "package new" + call})
			wantSinceHead(t, 1, "new/new.go:5 govet/unusedresult\n1 new since HEAD (1 existing not shown)\n")
		})
	}
}

// The copy gets what go would read for the old code, and no more: no secret
// that a go:embed pattern leaves out, and nothing through a link.
func TestRunChangedCopiesNoMoreThanGoReads(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "outside")
	put(t, map[string]string{outside: "secret", filepath.Join(filepath.Dir(outside), "d", "f.dat"): "secret"})
	changedRepo(t)
	put(t, map[string]string{
		".gitignore":   "*.gen.go\n*.dat\n*.c\n.env\n_*\n",
		".golyze.yaml": callerRules,
		"app/e.go":     "package app\n\nimport \"embed\"\n\n//go:embed static\nvar Static embed.FS\n",
	})
	commitAll(t)
	put(t, map[string]string{
		"app/go.mod":          "module example.com/app\n\ngo 1.25\n",
		"app/static/v.dat":    "embedded",
		"app/static/.env":     "secret",
		"app/static/_v.dat":   "secret",
		"app/static/m/go.mod": "module m\n",
		"app/static/m/v.dat":  "secret",
		"app/x.c":             "secret",
		"app/sub/y.gen.go":    "// secret\npackage sub\n",
		"app/_z.gen.go":       "// secret\npackage app\n",
	})
	for link, to := range map[string]string{"app/static/l.dat": outside, "app/static/d": filepath.Join(filepath.Dir(outside), "d"), "app/l.gen.go": outside} {
		if err := os.Symlink(to, link); err != nil {
			t.Skip(err)
		}
	}
	wantSinceHead(t, 0, "0 new since HEAD (1 existing not shown)\n")
	var copied []string
	err := filepath.WalkDir(os.Getenv("GOLYZE_CACHE"), func(file string, e fs.DirEntry, err error) error {
		_, name, inCopy := strings.Cut(filepath.ToSlash(file), "/work/app/")
		if err == nil && inCopy && !e.IsDir() {
			copied = append(copied, name)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"app.go", "e.go", "static/v.dat", "x.gen.go"}; !slices.Equal(copied, want) {
		t.Errorf("app of the copy has %v, want %v", copied, want)
	}
}

// An ignored file can take the place of one that git had, as after generated
// code is no longer committed. Beside it, the old code would declare
// everything twice.
func TestRunChangedCopiesNoIgnoredFileInPlaceOfATrackedOne(t *testing.T) {
	const generated = "package app\n\nfunc generated() {}\n"
	const moved = "\nimport \"errors\"\n\nfunc M() {\n\terrors.New(\"moved\")\n}\n"
	changedRepo(t)
	if err := os.Remove("app/x.gen.go"); err != nil {
		t.Fatal(err)
	}
	put(t, map[string]string{
		".golyze.yaml": callerRules,
		"app/app.go":   "package app\n" + moved + "\nfunc Run() { generated() }\n",
		"app/gen.go":   generated,
	})
	commitAll(t)
	if err := os.Rename("app/gen.go", "app/x.gen.go"); err != nil {
		t.Fatal(err)
	}
	put(t, map[string]string{
		"app/go.mod":     "module example.com/app\n\ngo 1.25\n",
		"app/app.go":     "package app\n\nfunc Run() { generated() }\n",
		"other/moved.go": "package other\n" + moved,
	})
	wantSinceHead(t, 0, "0 new since HEAD (2 existing not shown)\n")
}

// An ignored file that is copied only for the old code to type-check can break
// it instead. The package is then taken without what was copied into it.
func TestRunChangedIsNotBrokenByItsIgnoredFiles(t *testing.T) {
	const removes = "\nimport \"errors\"\n\nfunc M() {\n\terrors.New(\"moved\")\n}\n"
	const suppressed = "\nimport \"errors\"\n\nfunc M() {\n\terrors.New(\"moved\") //golyze:ignore govet/unusedresult // x\n}\n"
	const nested = "module example.com/app\n\ngo 1.25\n"
	const libMod = "module example.com/lib\n\ngo 1.25\n"
	const junk = "package app\n\nfunc J() { missing() }\n"
	const broken = "package lib\n\nfunc {\n"
	const compared = "0 new since HEAD (2 existing not shown)\n"
	for _, tc := range []struct {
		name          string
		before, after map[string]string
		remove        string
		moved         string
		cache         string
	}{
		{
			name:  "by a leftover",
			after: map[string]string{"app/go.mod": nested, "app/junk.gen.go": junk},
		},
		{
			name:   "by a file that was split into ignored ones",
			before: map[string]string{"app/gen.go": "package app\n\nfunc generated() {}\n"},
			remove: "app/gen.go",
			after: map[string]string{
				"app/go.mod":   nested,
				"app/x.gen.go": "package app\n\nfunc generated() {}\n\nfunc helper() {}\n",
				"app/y.gen.go": "package app\n\nfunc other() { helper() }\n",
			},
		},
		{
			name: "while another package needs its ignored file",
			before: map[string]string{
				"app/gen.go":   "package app\n\nfunc generated() {}\n",
				"gen/g.go":     "package gen\n\nfunc G() { made() }\n",
				"gen/h.gen.go": "package gen\n\nfunc made() {}\n",
			},
			after: map[string]string{"app/go.mod": nested, "app/junk.gen.go": junk, "gen/go.mod": "module example.com/gen\n\ngo 1.25\n"},
		},
		{
			name: "where it imports a package that needs its ignored file",
			before: map[string]string{
				"app/gen.go":   "package app\n\nimport \"example.com/m/gen\"\n\nfunc generated() { gen.G() }\n",
				"gen/g.go":     "package gen\n\nfunc G() { made() }\n",
				"gen/h.gen.go": "package gen\n\nfunc made() {}\n",
			},
			after: map[string]string{"app/go.mod": nested, "app/junk.gen.go": junk, "gen/go.mod": "module example.com/gen\n\ngo 1.25\n"},
		},
		{
			name: "in a module that it imported",
			before: map[string]string{
				"go.mod":     "module example.com/m\n\ngo 1.25\n\nrequire example.com/lib v0.0.0\n\nreplace example.com/lib => ./lib\n",
				"go.sum":     "",
				"lib/go.mod": libMod, "lib/l.go": "package lib\n\nfunc L() {}\n",
				"app/gen.go": "package app\n\nimport \"example.com/lib\"\n\nfunc generated() { lib.L() }\n",
			},
			after: map[string]string{"app/gen.go": "package app\n\nfunc generated() {}\n", "lib/junk.gen.go": broken},
		},
		{
			// JSON escapes some of these. The finding in a line that changed
			// is old only if it is known to be in the same file.
			name:   "with a cache whose path has unusual characters",
			cache:  `R&D <é> "q"`,
			before: map[string]string{"use/u.go": "package use\n\nimport \"errors\"\n\nfunc U() { errors.New(\"x\") }\n"},
			after:  map[string]string{"app/go.mod": nested, "app/junk.gen.go": junk, "use/u.go": "package use\n\nimport \"errors\"\n\nfunc U() { errors.New(\"x2\") }\n"},
		},
		{
			name:  "with a suppression that moved",
			moved: suppressed,
			after: map[string]string{"app/go.mod": nested, "app/junk.gen.go": junk},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			changedRepo(t)
			if tc.cache != "" {
				t.Setenv("GOLYZE_CACHE", filepath.Join(t.TempDir(), tc.cache))
			}
			if err := os.Remove("app/x.gen.go"); err != nil {
				t.Fatal(err)
			}
			code := removes
			if tc.moved != "" {
				code = tc.moved
			}
			gen := "package app\n\nfunc generated() {}\n"
			put(t, map[string]string{
				".gitignore":   "*.gen.go\n",
				".golyze.yaml": callerRules,
				"app/app.go":   "package app\n" + code + "\nfunc Run() { generated() }\n",
				"app/gen.go":   gen,
			})
			put(t, tc.before)
			commitAll(t)
			if tc.remove != "" {
				if err := os.Remove(tc.remove); err != nil {
					t.Fatal(err)
				}
			}
			put(t, tc.after)
			put(t, map[string]string{
				"app/app.go":     "package app\n\nfunc Run() { generated() }\n",
				"other/moved.go": "package other\n" + code,
			})
			// lib/lib.go is in the module or not, and the comment hides what moved.
			want := compared
			if tc.moved != "" || tc.before["lib/go.mod"] != "" {
				want = "0 new since HEAD (1 existing not shown)\n"
			}
			if tc.cache != "" {
				want = "0 new since HEAD (3 existing not shown)\n"
			}
			for range 2 { // the second time with what is cached
				wantSinceHead(t, 0, want)
			}
		})
	}
}

// Without the settings of the run, the command would check another build, or by other
// rules, and pass.
func TestTheCommandForAnIgnoredFileListsItsFindings(t *testing.T) {
	named := regexp.MustCompile(`: see (.*)|findings: (.*) lists them`)
	for _, tc := range []struct {
		name string
		env  string // GOFLAGS
		args []string
		want string // in front of the file
	}{
		{name: "a tag", env: "-tags=integration", want: "GOFLAGS=-tags=integration golyze run"},
		{name: "a configuration", args: []string{"--config", "strict.yaml"}, want: "golyze run --config strict.yaml"},
		{name: "both", env: "-tags=integration", args: []string{"--config", "strict.yaml"}, want: "GOFLAGS=-tags=integration golyze run --config strict.yaml"},
	} {
		for _, files := range []int{1, 5} {
			t.Run(fmt.Sprintf("%s, %d files", tc.name, files), func(t *testing.T) {
				t.Setenv("GOFLAGS", "")
				repository(t, map[string]string{
					"go.mod": withGo("1.27"), ".gitignore": "local*\n", "m.go": "package m\n",
					".golyze.yaml": "rules: {modernize/any: " + map[bool]string{true: "off", false: "error"}[tc.args != nil] + "}\n", "strict.yaml": anyRule,
				})
				t.Setenv("GOFLAGS", tc.env)
				for i := range files {
					text := "package m\n" + anyIn(fmt.Sprintf("F%d", i))
					if tc.env != "" {
						text = "//go:build integration\n\n" + text
					}
					put(t, map[string]string{fmt.Sprintf("local%d.go", i): text})
				}
				for _, command := range []struct {
					args []string
					want string
				}{
					{append([]string{"run", "--new=HEAD"}, tc.args...), tc.want},
					{append([]string{"baseline", "update", "--base=HEAD"}, tc.args...), strings.Replace(tc.want, "golyze run", "golyze baseline --findings", 1)},
				} {
					code, stdout, stderr := run(command.args...)
					lines := named.FindAllStringSubmatch(stdout, -1)
					if code != 0 || len(lines) != min(files, 4) {
						t.Fatalf("%q: exit %d\n%s%s", command.args, code, stdout, stderr)
					}
					for i, l := range lines {
						want, finds := fmt.Sprintf("%s local%d.go", command.want, i), 1
						if i == 3 {
							want, finds = command.want, files
						}
						got := l[1] + l[2]
						if got != want {
							t.Errorf("%q names %q, want %q", command.args, got, want)
						}
						if stdout := follow(t, got); strings.Count(stdout, "(modernize/any)") != finds {
							t.Errorf("%s: want %d findings\n%s", got, finds, stdout)
						}
					}
				}
			})
		}
	}
}

// Every finding of an ignored file matches itself in the code before the change.
// A hand-written file is named, so that the run does not pass without a word.
func TestRunChangedNamesTheIgnoredFilesWithFindings(t *testing.T) {
	const nothing = "nothing to compare: no file differs from HEAD; --new=REV compares with an earlier commit\n"
	const nothingElse = "nothing to compare: no other file differs from HEAD; --new=REV compares with an earlier commit\n"
	passed := func(existing int) string {
		return fmt.Sprintf("0 new since HEAD (%d existing not shown)\n", existing)
	}
	line := func(name string) string {
		return fmt.Sprintf("not compared: %s (git ignores it, by the pattern local* in .gitignore:2, so its 1 finding can be new): see golyze run %[1]s\n", name)
	}
	for _, tc := range []struct {
		name  string
		files map[string]string
		do    [][]string // git
		args  []string
		want  string
	}{
		{
			name:  "a new file",
			files: map[string]string{"app/local.go": "package app" + badF},
			want:  line("app/local.go") + nothingElse + passed(1),
		},
		{
			name:  "a file with a type error",
			files: map[string]string{"app/local.go": "package app\n\nfunc F() { missing() }\n"},
			want: "not compared: app (does not type-check at HEAD)\n" + line("app/local.go") + nothingElse +
				passed(1),
		},
		{
			name:  "a file without findings",
			files: map[string]string{"app/local.go": "package app\n"},
			want:  nothing + passed(1),
		},
		{
			name:  "generated code",
			files: map[string]string{"app/y.gen.go": "// Code generated by x. DO NOT EDIT.\n\npackage app" + badF},
			want:  nothing + passed(1),
		},
		{
			name:  "generated code that does not parse",
			files: map[string]string{"app/y.gen.go": "// Code generated by x. DO NOT EDIT.\n\npackage app\n\nfunc F( {\n"},
			want: "not compared: app (does not type-check at HEAD)\n" + nothing +
				passed(2),
		},
		{
			name:  "a file outside the targets",
			files: map[string]string{"app/local.go": "package app" + badF},
			args:  []string{"./lib"},
			want:  nothing + passed(1),
		},
		{
			name:  "a file with findings of other rules",
			files: map[string]string{"app/local.go": "package app" + badF},
			args:  []string{"--rules", "govet/asmdecl"},
			want:  nothing + passed(0),
		},
		{
			name:  "a file that git tracks although a pattern matches it",
			files: map[string]string{"app/local.go": "package app" + badF},
			do:    [][]string{{"add", "-f", "app/local.go"}, {"commit", "-q", "-m", "local"}},
			want:  nothing + passed(2),
		},
		{
			name:  "a file that git no longer tracks",
			files: map[string]string{"app/local.go": "package app" + badF},
			do:    [][]string{{"add", "-f", "app/local.go"}, {"commit", "-q", "-m", "local"}, {"rm", "-q", "--cached", "app/local.go"}},
			want:  passed(2),
		},
		{
			name: "more than four files",
			files: map[string]string{
				"app/local1.go": "package app" + strings.Replace(badF, "F()", "F1()", 1),
				"app/local2.go": "package app" + strings.Replace(badF, "F()", "F2()", 1),
				"app/local3.go": "package app" + strings.Replace(badF, "F()", "F3()", 1),
				"app/local4.go": "package app" + strings.Replace(badF, "F()", "F4()", 1),
				"app/local5.go": "package app" + strings.Replace(badF, "F()", "F5()", 1),
			},
			want: line("app/local1.go") + line("app/local2.go") + line("app/local3.go") +
				"not compared: 2 more files that git ignores, with 2 findings: golyze run lists them\n" + nothingElse + passed(1),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			textFormat(t)
			changedRepo(t)
			put(t, map[string]string{
				".gitignore":   "*.gen.go\nlocal*\n",
				".golyze.yaml": "rules:\n  govet/unusedresult: error\n  govet/asmdecl: error\n",
			})
			commitAll(t)
			put(t, tc.files)
			for _, args := range tc.do {
				git(t, args...)
			}
			code, stdout, stderr := run(append([]string{"run", "--new=HEAD"}, tc.args...)...)
			if code != 0 || stdout != tc.want || stderr != "" {
				t.Errorf("exit %d\n%swant\n%sstderr: %s", code, stdout, tc.want, stderr)
			}
		})
	}
}

// A finding that the baseline allows is none for golyze run, so its file needs no
// line. The others of the file are counted.
func TestRunChangedCountsNoRecordedFindingOfAnIgnoredFile(t *testing.T) {
	changedRepo(t)
	put(t, map[string]string{".gitignore": "*.gen.go\nlocal*\n", ".golyze.yaml": callerRules, "app/local.go": "package app" + badF})
	if code, stdout, stderr := run("baseline", "update"); code != 0 {
		t.Fatalf("exit %d\n%s%s", code, stdout, stderr)
	}
	commitAll(t)
	wantSinceHead(t, 0, "0 new since HEAD (2 existing not shown)\n")
	put(t, map[string]string{"app/local2.go": "package app" + strings.Replace(badF, "F()", "G()", 1)})
	wantSinceHead(t, 0, "not compared: app/local2.go (git ignores it, by the pattern local* in .gitignore:2, so its 1 finding can be new): see golyze run app/local2.go\n0 new since HEAD (2 existing not shown)\n")
}

// golyze cannot tell whether the change wrote what such a file has, so --new does not say
// that it did not, and the update says what it recorded there.
func TestTheUpdateNamesIgnoredFilesThatItRecords(t *testing.T) {
	line := func(file, n string) string {
		return fmt.Sprintf("not compared: %s (git ignores it, by the pattern local* in .gitignore:2, so the %s recorded in it now can be new): see golyze baseline --findings %[1]s\n", file, n)
	}
	branch(t, map[string]string{
		"go.mod": withGo("1.25"), ".golyze.yaml": callerRules, ".gitignore": "*.gen.go\nlocal*\n",
		"lib/lib.go": loads, "app/app.go": loader("app", "A"), "app/doc.go": "package app\n",
	})
	put(t, map[string]string{
		"lib/lib.go": deprecated, "app/y.gen.go": "// Code generated by x. DO NOT EDIT.\n\n" + loader("app", "Y"),
		"app/local.go": `package app

import (
	"errors"

	"example.com/m/lib"
)

func L() {
	errors.New("x")
	lib.Load()
}
`,
	})
	_, stdout, stderr := run("run", "--new")
	if want := unedited("golyze baseline update", "app/app.go:5"); !strings.Contains(stdout, want) || !strings.Contains(stdout, "not compared: app/local.go (git ignores it") {
		t.Fatalf("got\n%swant\n%sstderr: %s", stdout, want, stderr)
	}
	const recorded = lowered + "1 more\nstaticcheck/SA1019: 2 more\n"
	if code, stdout, stderr := run("baseline", "update"); code != 0 || stdout != recorded+line("app/local.go", "2 findings")+matches {
		t.Errorf("exit %d\n%s%s", code, stdout, stderr)
	}
	if code, stdout, stderr := run("baseline", "--findings", "app/local.go"); code != 0 || strings.Count(stdout, "app/local.go:") != 2 {
		t.Errorf("the command that lists them: exit %d\n%s%s", code, stdout, stderr)
	}
	if code, stdout, stderr := run("baseline", "update"); code != 0 || stdout != matches {
		t.Errorf("again: exit %d\n%s%s", code, stdout, stderr)
	}
	// Those that the record had do not count.
	put(t, map[string]string{"app/local.go": `package app

import (
	"errors"

	"example.com/m/lib"
)

func L() {
	errors.New("x")
	lib.Load()
	lib.Load()
}
`})
	if code, stdout, stderr := run("baseline", "update"); code != 0 || stdout != "staticcheck/SA1019: 1 more\n"+line("app/local.go", "1 finding")+matches {
		t.Errorf("one more in it: exit %d\n%s%s", code, stdout, stderr)
	}
}

// A submodule has a repository of its own, where git answers for no other.
func TestRunChangedNamesIgnoredFilesBesideASubmodule(t *testing.T) {
	changedRepo(t)
	put(t, map[string]string{"../sub/s.go": "package sub" + badF, "../sub/.gitignore": "x.go\n"})
	git(t, "-C", "../sub", "init", "-q")
	git(t, "-C", "../sub", "add", "-A")
	git(t, "-C", "../sub", "commit", "-q", "-m", "sub")
	git(t, "-c", "protocol.file.allow=always", "submodule", "add", "-q", "../sub", "sub")
	put(t, map[string]string{".gitignore": "*.gen.go\nlocal*\n", ".golyze.yaml": callerRules})
	commitAll(t)
	put(t, map[string]string{"sub/x.go": "package sub" + strings.Replace(badF, "F()", "G()", 1), "app/local.go": "package app" + badF})
	wantSinceHead(t, 0, "not compared: app/local.go (git ignores it, by the pattern local* in .gitignore:2, so its 1 finding can be new): see golyze run app/local.go\n0 new since HEAD (3 existing not shown)\n")
}

func TestRunChangedIgnoredFileJSON(t *testing.T) {
	changedRepo(t)
	put(t, map[string]string{".gitignore": "*.gen.go\nlocal*\n", ".golyze.yaml": callerRules})
	commitAll(t)
	put(t, map[string]string{"app/local.go": "package app" + badF})
	code, stdout, stderr := run("run", "--new=HEAD", "--format", "json")
	var got report.Changes
	if err := json.Unmarshal([]byte(stdout), &got); err != nil {
		t.Fatalf("%v: %q, stderr %q", err, stdout, stderr)
	}
	if code != 0 || got.Existing != 1 || len(got.NotCompared) != 1 {
		t.Fatalf("exit %d, %s", code, stdout)
	}
	n := got.NotCompared[0]
	if filepath.Base(n.Filename) != "local.go" || n.Dir != filepath.Dir(n.Filename) || n.Reason != "git ignores it, by the pattern local* in .gitignore:2, so its 1 finding can be new" {
		t.Errorf("not compared: %+v", n)
	}
}

// Generated assembly is linted, but it is ignored on purpose as generated Go code is.
func TestRunChangedNamesIgnoredAssembly(t *testing.T) {
	asmModule(t, asmGood)
	put(t, map[string]string{".gitignore": "local_*\n"})
	git(t, "init", "-q", "-b", "main")
	commitAll(t)
	local := strings.Replace(asmBad, "·Add", "·Local", 1)
	put(t, map[string]string{"local_amd64.s": local, "local_amd64.go": "package m\n\nfunc Local(a, b int64) int64\n"})
	wantSinceHead(t, 0, "not compared: local_amd64.s (git ignores it, by the pattern local_* in .gitignore:1, so its 1 finding can be new): see GOARCH=amd64 golyze run local_amd64.s\n0 new since HEAD (0 existing not shown)\n")
	put(t, map[string]string{"local_amd64.s": "// Code generated by command: go run asm.go. DO NOT EDIT.\n\n" + local})
	wantSinceHead(t, 0, "0 new since HEAD (1 existing not shown)\n")
}

// git names only the directory of another repository, and would add no file of it.
func TestFindingsInAnotherRepositoryAreNamed(t *testing.T) {
	changedRepo(t)
	git(t, "init", "-q", "clone")
	put(t, map[string]string{"clone/c.go": "package clone\n\nimport \"errors\"\n\nfunc C() { errors.New(\"c\") }\n"})
	const which = "not compared: clone/c.go (it is in another git repository, clone, which is no submodule of this one, so "
	wantSinceHead(t, 0, which+"its 1 finding can be new): see golyze run clone/c.go\n0 new since HEAD (1 existing not shown)\n")
	git(t, "-C", "clone", "add", ".")
	git(t, "-C", "clone", "commit", "-qm", "c")
	wantSinceHead(t, 0, which+"its 1 finding can be new): see golyze run clone/c.go\n0 new since HEAD (1 existing not shown)\n")
	code, stdout, stderr := run("baseline", "update")
	if want := which + "the 1 finding recorded in it now can be new): see golyze baseline --findings clone/c.go\n"; code != 0 || !strings.Contains(stdout, want) {
		t.Errorf("golyze baseline update: exit %d, want 0 and\n%s\ngot\n%s%s", code, want, stdout, stderr)
	}
}
