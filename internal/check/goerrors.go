package check

import (
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"os"
	"slices"
	"strconv"
	"strings"
)

// addGoReasons reports what the go command refuses in u, in its words. An
// import that go cannot build has no files here, so go/types only says that
// its package name is empty. The import of a program or of an internal package
// and a go:embed pattern that matches no file get no error from go/types.
func (u *Unit) addGoReasons(fset *token.FileSet) {
	named := map[int]bool{} // the lines of the imports of u.ErrorAt's file
	for _, f := range u.Files {
		for _, spec := range f.Imports {
			path, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				continue
			}
			why := u.Pkg.Stated(path).Unbuilt
			if why == "" {
				continue
			}
			u.TypeErrors = slices.DeleteFunc(u.TypeErrors, func(e types.Error) bool {
				return strings.HasPrefix(e.Msg, "could not import "+path+" (")
			})
			u.TypeErrors = append(u.TypeErrors, types.Error{Fset: fset, Pos: spec.Pos(), Msg: why})
			if at := fset.PositionFor(spec.Pos(), false); at.Filename == u.Pkg.ErrorAt.Filename {
				named[at.Line] = true
			}
		}
	}
	at := u.Pkg.ErrorAt
	// A syntax error and an import cycle are reported without go's help. For a
	// relative import, go has a second error on the importer.
	if at.Filename == "" || len(u.ParseErrors) > 0 || named[at.Line] || strings.HasPrefix(u.Pkg.Errors[0], "import cycle not allowed") {
		return
	}
	if pos := adjustedPos(fset, u.Files, at); pos.IsValid() {
		u.GoErrors = append(u.GoErrors, types.Error{Fset: fset, Pos: pos, Msg: u.Pkg.Errors[0]})
	}
}

// addStrayTest reports a test file that go refuses the package for, though the run
// does not read the tests.
func (u *Unit) addStrayTest(o Options) {
	stray := u.Pkg.StrayTest
	if stray == nil || !u.Pkg.Reported {
		return
	}
	src, err := o.ReadFile(stray.File)
	if err != nil {
		return
	}
	if f, _ := parser.ParseFile(o.Fset, stray.File, src, parser.PackageClauseOnly); f != nil && f.Package.IsValid() {
		u.GoErrors = append(u.GoErrors, types.Error{Fset: o.Fset, Pos: f.Package, Msg: "package " + stray.Name + "; expected package " + stray.Want})
	}
}

// adjustedPos returns where at is in files, honoring //line directives: the
// files cgo writes for a package name the originals in them, with symbolic
// links resolved.
func adjustedPos(fset *token.FileSet, files []*ast.File, at token.Position) token.Pos {
	want, wantErr := os.Stat(at.Filename)
	same := map[string]bool{at.Filename: true}
	for _, f := range files {
		tf := fset.File(f.FileStart)
		for line := 1; line <= tf.LineCount(); line++ {
			start := tf.LineStart(line)
			p := tf.PositionFor(start, true)
			if p.Line != at.Line {
				continue
			}
			is, seen := same[p.Filename]
			if !seen {
				got, err := os.Stat(p.Filename)
				is = err == nil && wantErr == nil && os.SameFile(want, got)
				same[p.Filename] = is
			}
			if is {
				return min(start+token.Pos(max(at.Column-1, 0)), token.Pos(tf.Base()+tf.Size()))
			}
		}
	}
	return token.NoPos
}
