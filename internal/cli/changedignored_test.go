package cli

import (
	"os"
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
			name: "with a generated package and embedded files below it",
			before: map[string]string{
				"app/app.go":         "package app\n\nimport (\n\t\"embed\"\n\n\t\"example.com/m/app/sub\"\n)\n\n//go:embed static\nvar Static embed.FS\n\nfunc Run() { sub.S() }\n",
				"app/sub/s.gen.go":   "package sub\n\nfunc S() {}\n",
				"app/static/a/v.dat": "v",
			},
			after: map[string]string{"app/go.mod": nested},
			want:  compared,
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
