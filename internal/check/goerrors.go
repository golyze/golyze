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

	"github.com/golyze/golyze/internal/load"
)

// omitForUnlistedImports leaves only go's error in u when go listed no imports
// because of it. Every use of an import has an error then. It reports whether that
// is so.
func (u *Unit) omitForUnlistedImports(fset *token.FileSet) bool {
	if len(u.ParseErrors) > 0 || len(u.Files) == 0 || !u.Pkg.Unlisted() {
		return false
	}
	r := load.Refusal{Text: u.Pkg.Errors[0]}
	if len(u.Pkg.Refusals) > 0 {
		r = u.Pkg.Refusals[0]
	}
	u.Omitted = append(u.Omitted, u.TypeErrors...)
	u.TypeErrors = []types.Error{{Fset: fset, Pos: u.refusedAt(fset, r.At), Msg: r.Text}}
	return true
}

// addGoReasons reports what the go command refuses in u, in its words. An
// import that go cannot build has no files here, so go/types only says that
// its package name is empty. go/types accepts all that is in Refusals, such as
// the import of a program or a go:embed pattern that matches no file.
func (u *Unit) addGoReasons(fset *token.FileSet) {
	type line struct {
		file string
		n    int
	}
	named := map[line]bool{} // of the imports with an error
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
			at := fset.PositionFor(spec.Pos(), false)
			named[line{at.Filename, at.Line}] = true
		}
	}
	// A syntax error is reported without go's help, and the error of an unlisted
	// package is there already.
	if len(u.ParseErrors) > 0 || len(u.Files) == 0 || len(u.Pkg.Refusals) == 0 || u.Pkg.Unlisted() {
		return
	}
	for _, e := range u.TypeErrors {
		if strings.HasPrefix(e.Msg, "invalid import path (") {
			at := fset.PositionFor(e.Pos, false)
			named[line{at.Filename, at.Line}] = true
		}
	}
	for _, r := range u.Pkg.Refusals {
		// For a relative import, go has a second error on the importer.
		if !named[line{r.At.Filename, r.At.Line}] {
			u.GoErrors = append(u.GoErrors, types.Error{Fset: fset, Pos: u.refusedAt(fset, r.At), Msg: r.Text})
		}
	}
}

// refusedAt returns the place of an error of go. One about a file is at its
// import "C", as go names none for what is above that, and one about the
// package at a package clause.
func (u *Unit) refusedAt(fset *token.FileSet, at token.Position) token.Pos {
	if at.Line > 0 {
		if pos := adjustedPos(fset, u.Files, at); pos.IsValid() {
			return pos
		}
	}
	for _, f := range u.Files {
		// cgo's output names the file that it is from.
		name := fset.PositionFor(f.Package, true).Filename
		if !slices.Contains(u.Pkg.Sources, name) || at.Filename != "" && at.Filename != name {
			continue
		}
		for _, spec := range f.Imports {
			// cgo writes an import of unsafe in the place of that of "C".
			if at.Filename != "" && at.Line == 0 && (spec.Path.Value == `"C"` || u.Pkg.Built().Compiled && spec.Path.Value == `"unsafe"` && spec.Name != nil && spec.Name.Name == "_") {
				return spec.Pos()
			}
		}
		return f.Package
	}
	return u.Files[0].Package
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
