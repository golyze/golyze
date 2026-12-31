package baseline

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/golyze/golyze/internal/lettercase"
	"github.com/golyze/golyze/internal/load"
)

// Source is the Go files of a package's directory, whatever build they are in.
type Source struct {
	Dir   string
	Files []SourceFile
}

// SourceFile is a Go file with its declarations.
type SourceFile struct {
	Path      string
	Decls     *Decls
	Generated bool
	// Broken: it cannot be parsed, so it can have more declarations.
	Broken bool
}

// ReadSource parses the Go files of a directory, but for those that go never
// builds. The directory is a slash-separated name below that of a module. One that
// is not there has none, also where the file system finds it by another spelling, and
// so has one in a nested module.
func ReadSource(module, name string) *Source {
	dir := filepath.Join(module, filepath.FromSlash(name))
	s := &Source{Dir: dir}
	if !lettercase.Exact(module, name) || !InModule(module, name) {
		return s
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || filepath.Ext(name) != ".go" || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") {
			continue
		}
		s.Files = append(s.Files, ParseSource(filepath.Join(dir, name), nil))
	}
	return s
}

// InModule reports whether a directory, a slash-separated name below that of a module,
// is part of it: one in a nested module has its entries there.
func InModule(module, name string) bool {
	for ; name != "." && name != "/"; name = path.Dir(name) {
		if load.IsModuleRoot(filepath.Join(module, filepath.FromSlash(name))) {
			return false
		}
	}
	return true
}

// ParseSource parses a Go file, with text as its content unless that is nil.
func ParseSource(path string, text []byte) SourceFile {
	fset := token.NewFileSet()
	var src any
	if text != nil {
		src = text
	}
	f, err := parser.ParseFile(fset, path, src, parser.ParseComments|parser.SkipObjectResolution)
	if f == nil {
		f = &ast.File{Name: ast.NewIdent("_")}
	}
	return SourceFile{Path: path, Decls: DeclsOf(fset, f, path), Generated: ast.IsGenerated(f), Broken: err != nil}
}

// Path returns the path of a file in the directory by its FileName.
func (s *Source) Path(name string) string { return onDisk(s.Dir, name) }

// Has reports whether the code has the declaration of an entry, or can have it
// in a file that does not parse.
func (s *Source) Has(e Entry) bool {
	if name, ok := otherFile(e); ok {
		_, err := os.Stat(s.Path(name))
		return err == nil
	}
	return slices.ContainsFunc(s.Files, func(f SourceFile) bool { return f.CanHave(e) })
}

// Declares is Has for the entry of a declaration in any file.
func (s *Source) Declares(e Entry) bool {
	if _, ok := otherFile(e); ok {
		return s.Has(e)
	}
	return slices.ContainsFunc(s.Files, func(f SourceFile) bool { return f.Broken || f.declares(e) })
}

// Has reports whether the file is the one of an entry and has its declaration.
func (f SourceFile) Has(e Entry) bool { return e.FileName() == f.Decls.file && f.declares(e) }

// CanHave is Has, or whether the declaration can be in what of the file does not parse.
func (f SourceFile) CanHave(e Entry) bool {
	return f.Has(e) || f.Broken && e.FileName() == f.Decls.file
}

func (f SourceFile) declares(e Entry) bool {
	d := f.Decls
	return d.Test == e.Test && (e.Decl == FileMark+d.file || slices.ContainsFunc(d.spans, func(s Span) bool { return s.Name == e.Decl }))
}

// otherFile returns the name of the file of an entry about none in Go: go.mod.
func otherFile(e Entry) (string, bool) {
	name, ok := strings.CutPrefix(e.Decl, FileMark)
	return name, ok && filepath.Ext(name) != ".go"
}
