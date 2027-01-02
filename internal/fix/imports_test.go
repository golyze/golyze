package fix

import (
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"slices"
	"testing"
)

// std checks each package of the standard library once for all tests, which takes most
// of their time.
var std = importer.ForCompiler(token.NewFileSet(), "source", nil)

// typeErrors returns what go/types says about a file.
func typeErrors(t *testing.T, src string) []TypeError {
	t.Helper()
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "a.go", src, parser.ParseComments)
	if err != nil {
		t.Fatal(err)
	}
	var out []TypeError
	conf := types.Config{Importer: std, Error: func(err error) {
		e := err.(types.Error)
		out = append(out, TypeError{fset.Position(e.Pos).Offset, e.Msg})
	}}
	_, _ = conf.Check("a", fset, []*ast.File{f}, nil)
	return out
}

func TestImportsLosesComments(t *testing.T) {
	const src = "package a\n\nimport (\n\t// Prints.\n\t\"fmt\" // why\n\t/* text */ \"strings\"\n\t// Stays.\n\t\"os\"\n)\n\nvar _ = os.Args\n"
	_, lost := Imports([]byte(src), typeErrors(t, src))
	if want := []string{"// Prints.", "// why", "/* text */"}; !slices.Equal(lost, want) {
		t.Errorf("got %q, want %q", lost, want)
	}
}

func TestImports(t *testing.T) {
	for name, tc := range map[string]struct{ src, want string }{
		"nothing to do": {
			"package a\n\nimport \"os\"\n\nvar _ = os.Args\n",
			"package a\n\nimport \"os\"\n\nvar _ = os.Args\n",
		},
		"the only import": {
			"package a\n\nimport \"os\"\n\nvar a int\n",
			"package a\n\nvar a int\n",
		},
		"a named import": {
			"package a\n\nimport (\n\tx \"fmt\"\n\t\"os\" // for a\n\t\"strings\"\n)\n\nvar _ = strings.ToUpper\n",
			"package a\n\nimport (\n\t\"strings\"\n)\n\nvar _ = strings.ToUpper\n",
		},
		"imports with their comments": {
			"package a\n\n// For the tests.\nimport \"os\"\n\nimport (\n\t// It prints.\n\t\"fmt\"\n\n\t// It changes text.\n\t\"strings\"\n)\n\nvar _ = strings.ToUpper\n",
			"package a\n\nimport (\n\t// It changes text.\n\t\"strings\"\n)\n\nvar _ = strings.ToUpper\n",
		},
		"an import below a directive": {
			"package a\n\n//go:generate stringer\nimport \"os\"\n\nvar a int\n",
			"package a\n\n//go:generate stringer\n\nvar a int\n",
		},
		"imports with a comment in front": {
			"package a\n\n/* why */\nimport \"os\"\n\nimport (\n\t// It prints,\n\t/* in\n\tsteps */ /* or not */ \"fmt\"\n\t\"io\" // for a\n\t/* text */ \"strings\"\n)\n\nvar _ = io.EOF\n",
			"package a\n\nimport (\n\t\"io\" // for a\n)\n\nvar _ = io.EOF\n",
		},
		"an import behind a comment over lines": {
			"package a\n\n/*\nIt\nprints\ntext.\n*/ import \"fmt\" /*\nOr\nnot.\n*/\n\nvar a int\n",
			"package a\n\n\nvar a int\n",
		},
		"one for another with a comment in front": {
			"package a\n\n/* It formats. */\nimport \"fmt\"\n\nvar _ = errors.New\n",
			"package a\n\nimport \"errors\"\n\nvar _ = errors.New\n",
		},
		"one for another with a comment": {
			"package a\n\n// It formats.\nimport \"fmt\"\n\nvar _ = errors.New\n",
			"package a\n\nimport \"errors\"\n\nvar _ = errors.New\n",
		},
		"every import of a group": {
			"package a\n\nimport (\n\t\"fmt\" // for a\n\t\"os\"\n)\n\nvar a int\n",
			"package a\n\nvar a int\n",
		},
		"a missing one without imports": {
			"// Package a.\npackage a // here\n\nvar _ = errors.New\n",
			"// Package a.\npackage a // here\n\nimport \"errors\"\n\nvar _ = errors.New\n",
		},
		"a missing one beside a single import": {
			"package a\n\n// Doc.\nimport \"os\"\n\nvar _, _ = errors.New, os.Args\n",
			"package a\n\n// Doc.\nimport (\n\t\"errors\"\n\t\"os\"\n)\n\nvar _, _ = errors.New, os.Args\n",
		},
		"a missing one beside a suppressed import": {
			"package a\n\n//golyze:ignore r ok\nimport \"os\"\n\nvar _, _ = errors.New, os.Args\n",
			"package a\n\nimport \"errors\"\n\n//golyze:ignore r ok\nimport \"os\"\n\nvar _, _ = errors.New, os.Args\n",
		},
		"a missing one beside a suppressed group": {
			"package a\n\n// Doc.\n//golyze:ignore r ok\nimport (\n\t\"fmt\"\n\t\"os\"\n)\n\nvar _, _ = errors.New, os.Args\n",
			"package a\n\nimport \"errors\"\n\n// Doc.\n//golyze:ignore r ok\nimport (\n\t\"os\"\n)\n\nvar _, _ = errors.New, os.Args\n",
		},
		"a suppressed import below a directive": {
			"package a\n\n//go:generate true\n//golyze:ignore r ok\nimport \"fmt\"\nimport \"os\"\n\nvar _ = os.Args\n",
			"package a\n\n//go:generate true\nimport \"os\"\n\nvar _ = os.Args\n",
		},
		"one for another below a directive": {
			"package a\n\n//go:generate true\n//golyze:ignore r ok\nimport \"fmt\"\n\nvar _ = errors.New\n",
			"package a\n\n//go:generate true\nimport \"errors\"\n\nvar _ = errors.New\n",
		},
		"a missing one below a comment": {
			"package a\n\nimport ( //golyze:ignore r ok\n\t\"os\"\n)\n\nvar _, _ = errors.New, os.Args\n",
			"package a\n\nimport ( //golyze:ignore r ok\n\t\"errors\"\n\t\"os\"\n)\n\nvar _, _ = errors.New, os.Args\n",
		},
		"a package that is a later major version": {
			"package a\n\nvar _, _ = rand.IntN, rand.N[int]\n",
			"package a\n\nimport \"math/rand/v2\"\n\nvar _, _ = rand.IntN, rand.N[int]\n",
		},
		"a later major version only for what no other package has": {
			"package a\n\nvar _ = json.Marshal\n",
			"package a\n\nimport \"encoding/json\"\n\nvar _ = json.Marshal\n",
		},
		"two packages that fit beside a later major version": {
			"package a\n\nvar _ = rand.Int\n",
			"package a\n\nvar _ = rand.Int\n",
		},
		"one for another": {
			"package a\n\nimport \"fmt\"\n\nvar _ = errors.New\n",
			"package a\n\nimport \"errors\"\n\nvar _ = errors.New\n",
		},
		"one for another in a group": {
			"package a\n\nimport (\n\t\"fmt\"\n\t\"os\"\n)\n\nvar _, _ = errors.New, os.Args\n",
			"package a\n\nimport (\n\t\"errors\"\n\t\"os\"\n)\n\nvar _, _ = errors.New, os.Args\n",
		},
		"a group of its own": {
			"package a\n\nimport (\n\t\"example.com/x\"\n)\n\nvar _, _ = errors.New, x.X\n",
			"package a\n\nimport (\n\t\"errors\"\n\n\t\"example.com/x\"\n)\n\nvar _, _ = errors.New, x.X\n",
		},
		"by what is taken from it": {
			"package a\n\nvar _, _ = rand.Text, rand.Int\n",
			"package a\n\nimport \"crypto/rand\"\n\nvar _, _ = rand.Text, rand.Int\n",
		},
		"two, beside one of another module": {
			"package a\n\nimport \"example.com/x\" // x\n\nvar _, _, _ = errors.New, os.Args, x.X\n",
			"package a\n\nimport (\n\t\"errors\"\n\t\"os\"\n\n\t\"example.com/x\" // x\n)\n\nvar _, _, _ = errors.New, os.Args, x.X\n",
		},
		"two for one": {
			"package a\n\nimport \"fmt\"\n\nvar _, _ = errors.New, os.Args\n",
			"package a\n\nimport (\n\t\"errors\"\n\t\"os\"\n)\n\nvar _, _ = errors.New, os.Args\n",
		},
		"with a comment on its line": {
			"package a\n\nimport \"fmt\" // for F\n\nvar _ = 1\n",
			"package a\n\nvar _ = 1\n",
		},
		"a group on one line": {
			"package a\n\nimport (\"fmt\"; \"os\")\n\nvar _, _, _ = errors.New, fmt.Sprint, os.Args\n",
			"package a\n\nimport (\n\t\"errors\"\n\t\"fmt\"; \"os\")\n\nvar _, _, _ = errors.New, fmt.Sprint, os.Args\n",
		},
		"an unused one on the line of another": {
			"package a\n\nimport \"fmt\"; import \"os\"\n\nvar _ = os.Args\n",
			"package a\n\nimport \"fmt\"; import \"os\"\n\nvar _ = os.Args\n",
		},
		"the last one above a blank line": {
			"package a\n\nimport (\n\t\"os\"\n\t\"strings\"\n\n\t\"io\"\n)\n\nvar _, _ = os.Args, io.EOF\n",
			"package a\n\nimport (\n\t\"os\"\n\n\t\"io\"\n)\n\nvar _, _ = os.Args, io.EOF\n",
		},
		"one that is imported under another name": {
			"package a\n\nimport x \"errors\"\n\nvar _, _ = x.New, errors.New\n",
			"package a\n\nimport x \"errors\"\n\nvar _, _ = x.New, errors.New\n",
		},
		"one whose other name goes": {
			"package a\n\nimport x \"errors\"\n\nvar _ = errors.New\n",
			"package a\n\nimport \"errors\"\n\nvar _ = errors.New\n",
		},
		"one that is imported for its effects": {
			"package a\n\nimport _ \"errors\"\n\nvar _ = errors.New\n",
			"package a\n\nimport (\n\t\"errors\"\n\t_ \"errors\"\n)\n\nvar _ = errors.New\n",
		},
		"more than one package": {
			"package a\n\nvar _ = rand.Int\n",
			"package a\n\nvar _ = rand.Int\n",
		},
		"no package": {
			"package a\n\nvar _ = errors.Nope\n\nvar _ = nope\n",
			"package a\n\nvar _ = errors.Nope\n\nvar _ = nope\n",
		},
		"a file that gofmt would change": {
			"package a\n\nimport (\n  \"os\"\n  \"fmt\"\n)\n\nvar  _  = fmt.Sprint\n",
			"package a\n\nimport (\n  \"fmt\"\n)\n\nvar  _  = fmt.Sprint\n",
		},
	} {
		t.Run(name, func(t *testing.T) {
			if text, _ := Imports([]byte(tc.src), typeErrors(t, tc.src)); string(text) != tc.want {
				t.Errorf("got\n%s\nwant\n%s", text, tc.want)
			}
			src, want := crlf(tc.src), crlf(tc.want)
			if text, _ := Imports([]byte(src), typeErrors(t, src)); string(text) != want {
				t.Errorf("with CRLF: got %q, want %q", text, want)
			}
		})
	}
}
