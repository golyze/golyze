package engine

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/golyze/golyze/internal/config"
)

// go lists none of the imports of a file with an error in one of them. Only
// that error is reported, also when the package of another import was checked
// for something else that imports it.
func TestBrokenImport(t *testing.T) {
	const (
		module = "module example.com/m\n\ngo 1.27\n"
		use    = "\nfunc F() { fmt.Println(os.Args) }\n"
		lib    = "package lib\n\nvar X = 1\n"
		cgo    = "package lib\n\n// #include <golyze_no_such_header.h>\nimport \"C\"\n\ntype T struct{ X C.int }\n"
		useCgo = "package a\n\nimport \"example.com/m/lib\"\n\nvar V lib.T\n\nvar W = V.X + 1\n"
	)
	t.Setenv("CGO_ENABLED", "1")
	for name, tc := range map[string]struct {
		files    map[string]string
		patterns []string // ./... without any
		want     []string
	}{
		"no quotes": {
			files: map[string]string{"a.go": "package a\n\nimport (\n\t\"fmt\"\n\tmat\n\t\"os\"\n)\n" + use},
			want:  []string{"a.go:5:5 golyze/syntax missing import path"},
		},
		"no closing quote": {
			files: map[string]string{"a.go": "package a\n\nimport (\n\t\"fmt\"\n\t\"os\n)\n" + use},
			want:  []string{"a.go:5:2 golyze/syntax string literal not terminated"},
		},
		"no path": {
			files: map[string]string{"a.go": "package a\n\nimport \"fmt\"\nimport \"os\"\nimport\n" + use},
			want:  []string{"a.go:7:1 golyze/syntax missing import path"},
		},
		"half of the word import above the imports": {
			files: map[string]string{"a.go": "package a\n\nimpo\n\nimport (\n\t\"fmt\"\n\t\"os\"\n)\n" + use},
			want:  []string{"a.go:3:1 golyze/syntax expected declaration, found impo (and 1 more errors)"},
		},
		"half of the word import below the imports": {
			files: map[string]string{"a.go": "package a\n\nimport \"fmt\"\nimpor \"os\"\n" + use},
			want:  []string{"a.go:4:1 golyze/syntax expected declaration, found impor"},
		},
		"imports below a declaration": {
			files: map[string]string{
				"v2/lib.go": lib,
				"b/b.go":    "package b\n\nimport \"example.com/m/v2\"\n\nvar Y = lib.X\n",
				"a.go":      "package a\n\nimport \"example.com/m/b\"\n\nvar Z = b.Y + lib.X\n\nimport (\n\t\"example.com/m/v2\"\n)\n",
			},
			want: []string{"a.go:7:1 golyze/syntax imports must appear before other declarations"},
		},
		"another misspelled word below the imports": {
			files: map[string]string{
				"a.go": "package a\n\nimport _ \"fmt\"\n\nfnc F() {}\n",
				"b.go": "package a\n\nvar V int = \"\"\n",
			},
			want: []string{
				"a.go:5:1 golyze/syntax expected declaration, found fnc",
				"b.go:3:13 golyze/typecheck cannot use \"\" (untyped string constant) as int value in variable declaration",
			},
		},
		"empty path": {
			files: map[string]string{"a.go": "package a\n\nimport (\n\t\"fmt\"\n\t\"\"\n\t\"os\"\n)\n" + use},
			want:  []string{"a.go:5:2 golyze/typecheck invalid import path (empty string)"},
		},
		"a package that another one imports": {
			files: map[string]string{
				"bad/a.go":  "package bad\n\nimport (\n\t\"math\"\n\t\"\"\n)\n\nvar V = math.Pi\n",
				"good/a.go": "package good\n\nimport \"math\"\n\nvar V = math.Pi\n",
			},
			want: []string{"bad/a.go:5:2 golyze/typecheck invalid import path (empty string)"},
		},
		"names that only the listing tells": {
			files: map[string]string{
				"v2/lib.go":  lib,
				"dot/dot.go": "package dot\n\nvar Y = 1\n",
				"a.go":       "package a\n\nimport (\n\t\"example.com/m/v2\"\n\t. \"example.com/m/dot\"\n\tmat\n)\n\nvar Z = lib.X + Y\n",
			},
			want: []string{"a.go:6:5 golyze/syntax missing import path"},
		},
		"a method that an embedded type has": {
			files: map[string]string{
				"a.go": "package a\n\nimport (\n\t\"sync\"\n\tmat\n)\n\n// T is.\ntype T struct{ sync.Mutex }\n",
				"b.go": "package a\n\nfunc f(t *T) { t.Lock() }\n",
			},
			want: []string{"a.go:5:5 golyze/syntax missing import path"},
		},
		"an import of another file that go cannot resolve": {
			files: map[string]string{
				"a.go": "package a\n\nimport (\n\t\"fmt\"\n\tmat\n\t\"os\"\n)\n" + use,
				"b.go": "package a\n\nimport _ \"example.com/none/\"\n",
			},
			want: []string{
				"a.go:5:5 golyze/syntax missing import path",
				"b.go:3:8 golyze/typecheck malformed import path \"example.com/none/\": trailing slash",
			},
		},
		"in a test": {
			files: map[string]string{
				"a.go":      "package a\n\nvar x = 1\n",
				"a_test.go": "package a\n\nimport (\n\t\"testing\"\n\tmat\n)\n\nfunc TestX(t *testing.T) { t.Log(x) }\n",
			},
			want: []string{"a_test.go:5:5 golyze/syntax missing import path"},
		},
		"import C": {
			files: map[string]string{"a.go": "package a\n\nimport \"C\"\n\nimport mat\n"},
			want:  []string{"a.go:5:11 golyze/syntax missing import path"},
		},
		"no quotes, beside a use of a type that cgo failed on": {
			files: map[string]string{
				"lib/lib.go": cgo,
				"a.go":       useCgo,
				"b.go":       "package a\n\nimport (\n\t\"fmt\"\n\tmat\n)\n\nfunc F() { fmt.Println(V) }\n",
			},
			patterns: []string{"."},
			want:     []string{"b.go:5:5 golyze/syntax missing import path"},
		},
		"empty path, beside a use of a type that cgo failed on": {
			files: map[string]string{
				"lib/lib.go": cgo,
				"a.go":       useCgo,
				"b.go":       "package a\n\nimport (\n\t\"fmt\"\n\t\"\"\n)\n\nfunc F() { fmt.Println(V) }\n",
			},
			patterns: []string{"."},
			want:     []string{"b.go:5:2 golyze/typecheck invalid import path (empty string)"},
		},
		"a syntax error after the imports": {
			files: map[string]string{
				"a.go": "package a\n\nimport \"fmt\"\n\nfunc F() { fmt.Println(1 2) }\n",
				"b.go": "package a\n\nvar V int = \"\"\n",
			},
			want: []string{
				"a.go:5:26 golyze/syntax missing ',' in argument list",
				"b.go:3:13 golyze/typecheck cannot use \"\" (untyped string constant) as int value in variable declaration",
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			writeTree(t, dir, tc.files)
			writeTree(t, dir, map[string]string{"go.mod": module, "golyze.yaml": "rules:\n  errcheck/unchecked-error: error\n"})
			cfg, err := config.Load(filepath.Join(dir, "golyze.yaml"), Presets)
			if err != nil {
				t.Fatal(err)
			}
			patterns := tc.patterns
			if patterns == nil {
				patterns = []string{"./..."}
			}
			for range 5 {
				res, err := Run(Options{Dir: dir, Patterns: patterns, Config: cfg})
				if err != nil {
					t.Fatal(err)
				}
				var got []string
				for _, is := range res.Issues {
					rel, _ := filepath.Rel(dir, is.Pos.Filename)
					got = append(got, filepath.ToSlash(rel)+strings.TrimPrefix(is.Pos.String(), is.Pos.Filename)+" "+is.Rule+" "+is.Text)
				}
				slices.Sort(got)
				if !slices.Equal(got, tc.want) || len(res.Errors) > 0 {
					t.Fatalf("got\n%s\nwant\n%s\nerrors %v", strings.Join(got, "\n"), strings.Join(tc.want, "\n"), res.Errors)
				}
			}
		})
	}
}
