package cli

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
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
				"golyze.yaml":   dropsErrors,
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
	const call = "\n\nimport \"os\"\n\nfunc F() { os.Remove(\"new\") }\n"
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
			put(t, map[string]string{".gitignore": "*.gen.go\nscratch/\n", "golyze.yaml": dropsErrors})
			put(t, tc.before)
			commitAll(t)
			put(t, tc.after)
			put(t, map[string]string{"new/new.go": "package new" + call})
			wantSinceHead(t, 1, "new/new.go:5 errcheck/unchecked-error\n1 new since HEAD (1 existing not shown)\n")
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
		".gitignore":  "*.gen.go\n*.dat\n*.c\n.env\n_*\n",
		"golyze.yaml": dropsErrors,
		"app/e.go":    "package app\n\nimport \"embed\"\n\n//go:embed static\nvar Static embed.FS\n",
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
	const moved = "\nimport \"os\"\n\nfunc M() {\n\tos.Remove(\"moved\")\n}\n"
	changedRepo(t)
	if err := os.Remove("app/x.gen.go"); err != nil {
		t.Fatal(err)
	}
	put(t, map[string]string{
		"golyze.yaml": dropsErrors,
		"app/app.go":  "package app\n" + moved + "\nfunc Run() { generated() }\n",
		"app/gen.go":  generated,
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
