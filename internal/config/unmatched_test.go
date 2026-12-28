package config

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestUnmatchedGlobs(t *testing.T) {
	const every = "ignores: [\"**/*.go\"]\n"
	for name, tc := range map[string]struct {
		files map[string]string
		links map[string]string
		// config is that of --config.
		config string
		want   []string
	}{
		"a directory without Go files": {
			files: map[string]string{".golyze.yaml": "extends: [./lint/base.yaml]\n", "lint/README.md": "", "lint/base.yaml": every},
			want:  []string{`lint/base.yaml:1 **/*.go ../**/*.go`},
		},
		"the glob to write leads to the files of the configuration": {
			files: map[string]string{".golyze.yaml": "extends: [./tools/lint/base.yaml]\n", "tools/lint/base.yaml": "ignores:\n  - ./api/gen/\n  - \"!api/gen/{a,b}.go\"\n  - \"**/x.go\"\n"},
			want: []string{
				`tools/lint/base.yaml:2 ./api/gen/ ../../api/gen/`,
				`tools/lint/base.yaml:3 !api/gen/a.go !../../api/gen/a.go`,
				`tools/lint/base.yaml:3 !api/gen/b.go !../../api/gen/b.go`,
				`tools/lint/base.yaml:4 **/x.go ../**/x.go`,
			},
		},
		"some match": {
			files: map[string]string{
				".golyze.yaml": "extends: [./lint/base.yaml]\n",
				"lint/a.go":    "", "lint/asm/a.s": "", "lint/go.mod": "", "lint/gen/g.go": "", "lint/api/a.txt": "",
				"lint/base.yaml": "ignores: [\"**/*.go\", \"*.go\", \"*/*.s\", go.mod, gen, gen/, \"gen/*\", api, \"**/*_test.go\", \"\"]\n",
			},
			want: []string{`lint/base.yaml:1 api ../api`, `lint/base.yaml:1 **/*_test.go ../**/*_test.go`},
		},
		"with ../": {
			files: map[string]string{".golyze.yaml": "extends: [./lint/base.yaml]\n", "lint/base.yaml": "ignores: [\"../api/**\", \"../**/*.go\", \"**/*.go\"]\n"},
		},
		"taken out of what ../ matches": {
			files: map[string]string{".golyze.yaml": "extends: [./lint/base.yaml]\n", "lint/base.yaml": "ignores: [\"../**\", \"!**/*_test.go\"]\n"},
			want:  []string{`lint/base.yaml:1 !**/*_test.go !../**/*_test.go`},
		},
		"directories that ./... leaves out": {
			files: map[string]string{
				".golyze.yaml":             "extends: [./lint/base.yaml]\n",
				"lint/.golyze/rules/r.go":  "",
				"lint/testdata/src/a/a.go": "",
				"lint/base.yaml":           "ignores: [\"**/*.go\", \"testdata/**\", \"**/.golyze/**\"]\n",
			},
			want: []string{`lint/base.yaml:1 **/*.go ../**/*.go`},
		},
		"a file above or beside the configuration": {
			files: map[string]string{".golyze.yaml": "extends: [./shared.yaml]\n", "shared.yaml": every, "svc/a/.golyze.yaml": "extends: [../../shared.yaml]\n"},
		},
		"one file of several configurations": {
			files: map[string]string{
				".golyze.yaml":       "extends: [./lint/base.yaml]\n",
				"svc/a/.golyze.yaml": "extends: [../../lint/base.yaml]\n",
				"svc/b/.golyze.yaml": "extends: [../../.golyze.yaml]\n",
				"lint/base.yaml":     "extends: [./more.yaml]\noverrides: [{files: [\"api/**\"], rules: {a/b: off}}]\n",
				"lint/more.yaml":     "overrides: [{files: [\"api/**\"], rules: {a/b: off}}]\n",
			},
			want: []string{`lint/base.yaml:2 api/** ../api/**`, `lint/more.yaml:1 api/** ../api/**`},
		},
		"ignores that another file replaces": {
			files: map[string]string{".golyze.yaml": "extends: [./lint/base.yaml]\nignores: [\"none/**\"]\n", "lint/base.yaml": every},
		},
		"--config in a subdirectory": {
			files:  map[string]string{"ci/strict.yaml": "extends: [./base.yaml]\nignores: [\"api/**\"]\n", "ci/base.yaml": "overrides: [{files: [\"**\"], rules: {a/b: off}}]\n"},
			config: "ci/strict.yaml",
			want:   []string{`ci/base.yaml:1 ** ../**`, `ci/strict.yaml:2 api/** ../api/**`},
		},
		"--config above the linted files": {
			files:  map[string]string{"shared.yaml": "ignores: [\"none/**\"]\n"},
			config: "shared.yaml",
		},
		"a link to the directory": {
			files: map[string]string{".golyze.yaml": "extends: [./lint/base.yaml]\n", "tools/lint/base.yaml": "ignores: [\"api/**\", \"gen/**\"]\n", "tools/lint/gen/g.go": ""},
			links: map[string]string{"lint": "tools/lint"},
			want:  []string{`lint/base.yaml:1 api/** ../../api/**`},
		},
		"a link in the directory": {
			files: map[string]string{".golyze.yaml": "extends: [./lint/base.yaml]\n", "lint/base.yaml": "ignores: [\"**/*.go\", \"api/**\"]\n"},
			links: map[string]string{"lint/api": "../api"},
			want:  []string{`lint/base.yaml:1 **/*.go ../**/*.go`},
		},
	} {
		t.Run(name, func(t *testing.T) {
			top := filepath.Join(RealDir(t.TempDir()), "repo")
			write(t, top, ".git/HEAD", "")
			write(t, top, "api/a.go", "")
			for name, text := range tc.files {
				write(t, top, name, text)
			}
			for link, to := range tc.links {
				if err := os.Symlink(to, filepath.Join(top, link)); err != nil {
					t.Skip(err)
				}
			}
			var paths []string
			lookup := Nearest(presets)
			if tc.config != "" {
				c, err := Load(filepath.Join(top, tc.config), presets)
				if err != nil {
					t.Fatal(err)
				}
				lookup, paths = Every(c), []string{c.Path}
			} else {
				for name := range tc.files {
					if filepath.Base(name) == FileName {
						paths = append(paths, filepath.Join(top, name))
					}
				}
				slices.Sort(paths)
			}
			for _, p := range paths {
				if _, err := lookup.File(p); err != nil {
					t.Fatal(err)
				}
			}
			var got []string
			for _, g := range lookup.Unmatched(paths, []string{filepath.Join(top, "api")}) {
				at, err := filepath.Rel(top, g.Source)
				if err != nil {
					t.Fatal(err)
				}
				got = append(got, strings.Join([]string{filepath.ToSlash(at) + ":" + string(rune('0'+g.Line)), g.Pattern, g.Write}, " "))
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("got:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(tc.want, "\n"))
			}
		})
	}
}
