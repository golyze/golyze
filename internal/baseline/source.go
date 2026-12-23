package baseline

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strings"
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
// builds. A directory that is not there has none.
func ReadSource(dir string) *Source {
	s := &Source{Dir: dir}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || filepath.Ext(name) != ".go" || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") {
			continue
		}
		fset := token.NewFileSet()
		path := filepath.Join(dir, name)
		f, err := parser.ParseFile(fset, path, nil, parser.ParseComments|parser.SkipObjectResolution)
		if f == nil {
			f = &ast.File{Name: ast.NewIdent("_")}
		}
		s.Files = append(s.Files, SourceFile{Path: path, Decls: DeclsOf(fset, f, path), Generated: ast.IsGenerated(f), Broken: err != nil})
	}
	return s
}

// Has reports whether the code has the declaration of an entry, or can have it
// in a file that does not parse.
func (s *Source) Has(e Entry) bool {
	if name, ok := otherFile(e); ok {
		_, err := os.Stat(filepath.Join(s.Dir, name))
		return err == nil
	}
	return slices.ContainsFunc(s.Files, func(f SourceFile) bool { return f.Broken || f.Has(e) })
}

// Has reports whether the file has the declaration of an entry.
func (f SourceFile) Has(e Entry) bool {
	d := f.Decls
	return d.Test == e.Test && (e.Decl == FileMark+d.file || e.Decl == clause+d.file || slices.ContainsFunc(d.spans, func(s span) bool { return s.name == e.Decl }))
}

// otherFile returns the name of the file of an entry about none in Go: go.mod.
func otherFile(e Entry) (string, bool) {
	name, ok := strings.CutPrefix(e.Decl, FileMark)
	return name, ok && filepath.Ext(name) != ".go"
}
