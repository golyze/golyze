package rulemod

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"go/types"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

const emptyRules = `// Package rules has the golyze rules of this repository that are written in Go.
package rules

import (
	"golang.org/x/tools/go/analysis"
)

// Analyzers are the rules. The ID of each is local/ and the analyzer's Name.
var Analyzers = []*analysis.Analyzer{}
`

// source is the package of a rule module, as text to edit.
type source struct {
	pkg string // its name
	// declared are the names that the package declares or a file imports.
	declared map[string]bool
	must     bool // it declares mustFunc

	file    string // the file with Analyzers
	exists  bool
	content []byte
	fset    *token.FileSet
	syntax  *ast.File
	list    *ast.CompositeLit
}

// listError says that Analyzers is not a list that can be added to.
type listError struct{ reason string }

func (e *listError) Error() string { return e.reason }

// readSource reads the package in dir. One without Go files starts as
// emptyRules. With a listError, the source still has the names of the package.
func readSource(dir string) (*source, error) {
	s := &source{declared: map[string]bool{}, fset: token.NewFileSet()}
	entries, err := os.ReadDir(dir)
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	where := ""
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			return nil, err
		}
		if err := s.read(e.Name(), b, strings.HasSuffix(e.Name(), "_test.go"), &where); err != nil {
			return nil, err
		}
	}
	switch {
	case s.pkg == "":
		if err := s.read(RulesFile, []byte(emptyRules), false, &where); err != nil {
			return nil, err
		}
		return s, nil
	case where == "":
		return s, &listError{"no file of the package declares Analyzers"}
	case s.list == nil:
		return s, &listError{where + ": Analyzers is not written as a list, []*analysis.Analyzer{...}"}
	}
	s.exists = true
	return s, nil
}

// with returns the source with another content of the file with Analyzers.
func (s *source) with(content []byte) (*source, error) {
	out := &source{declared: maps.Clone(s.declared), must: s.must, exists: s.exists, fset: token.NewFileSet()}
	return out, out.read(s.file, content, false, new(string))
}

func (s *source) read(name string, content []byte, test bool, where *string) error {
	f, err := parser.ParseFile(s.fset, name, content, parser.ParseComments|parser.SkipObjectResolution)
	if err != nil {
		return err
	}
	// Another file can have another package, for go generate: that of the file
	// with the list counts.
	if !test && s.list == nil {
		s.pkg = f.Name.Name
	}
	for _, imp := range f.Imports {
		s.declared[importName(imp)] = true
	}
	for _, decl := range f.Decls {
		switch decl := decl.(type) {
		case *ast.FuncDecl:
			if decl.Recv == nil {
				s.declared[decl.Name.Name] = true
				s.must = s.must || decl.Name.Name == "must" && !test && decl.Type.TypeParams == nil && types.ExprString(decl.Type) == mustType
			}
		case *ast.GenDecl:
			for _, spec := range decl.Specs {
				switch spec := spec.(type) {
				case *ast.TypeSpec:
					s.declared[spec.Name.Name] = true
				case *ast.ValueSpec:
					for i, id := range spec.Names {
						s.declared[id.Name] = true
						if id.Name != "Analyzers" || test {
							continue
						}
						*where = fmt.Sprintf("%s:%d", name, s.fset.PositionFor(id.Pos(), false).Line)
						if len(spec.Values) != len(spec.Names) {
							continue
						}
						lit, ok := spec.Values[i].(*ast.CompositeLit)
						if ok && !slices.ContainsFunc(lit.Elts, func(e ast.Expr) bool { _, keyed := e.(*ast.KeyValueExpr); return keyed }) {
							s.file, s.content, s.syntax, s.list = name, content, f, lit
						}
					}
				}
			}
		}
	}
	return nil
}

// importName is the name that a file most likely has for an import.
func importName(imp *ast.ImportSpec) string {
	if imp.Name != nil {
		return imp.Name.Name
	}
	return path.Base(importPath(imp))
}

func importPath(imp *ast.ImportSpec) string {
	p, _ := strconv.Unquote(imp.Path.Value)
	return p
}

// imported returns the name that the file with Analyzers has for a package
// named name, or "".
func (s *source) imported(pkgPath, name string) string {
	for _, imp := range s.syntax.Imports {
		if importPath(imp) == pkgPath {
			switch {
			case imp.Name == nil:
				return name
			case imp.Name.Name != "_" && imp.Name.Name != ".":
				return imp.Name.Name
			}
		}
	}
	return ""
}

// lists reports whether an element of Analyzers is the expression, such as
// errcheck.Analyzer, whatever a call in it has as arguments.
func (s *source) lists(expr string) bool {
	want, _, _ := strings.Cut(expr, "(")
	return slices.ContainsFunc(s.list.Elts, func(e ast.Expr) bool {
		if call, ok := e.(*ast.CallExpr); ok {
			e = call.Fun
		}
		return s.text(e) == want
	})
}

func (s *source) text(n ast.Node) string {
	return string(s.content[s.offset(n.Pos()):s.offset(n.End())])
}

func (s *source) offset(p token.Pos) int { return s.fset.PositionFor(p, false).Offset }

// freeName returns a name for an import that nothing in the package has.
func (s *source) freeName(name string) string {
	free := name
	for i := 2; s.declared[free]; i++ {
		free = name + strconv.Itoa(i)
	}
	return free
}

// add returns the file with one more element in Analyzers, and with an import
// of pkgPath as name unless that is empty. It changes the text and does not
// print the syntax again, which would move comments.
func (s *source) add(element, pkgPath, name string) ([]byte, error) {
	type insertion struct {
		at   int
		text string
	}
	var changes []insertion
	end := s.offset(s.list.Rbrace)
	line := func(p token.Pos) int { return s.fset.PositionFor(p, false).Line }
	switch n := len(s.list.Elts); {
	case line(s.list.Lbrace) == line(s.list.Rbrace) && n > 0:
		sep := ", "
		if strings.HasSuffix(strings.TrimSpace(string(s.content[:end])), ",") {
			sep = " "
		}
		changes = append(changes, insertion{end, sep + element})
	case n > 0 && line(s.list.Elts[n-1].End()) == line(s.list.Rbrace):
		changes = append(changes, insertion{end, ", " + element})
	default:
		start := end
		if n := bytes.LastIndexByte(s.content[:end], '\n'); line(s.list.Lbrace) != line(s.list.Rbrace) {
			start = n + 1
		} else {
			element = "\n" + element
		}
		changes = append(changes, insertion{start, element + ",\n"})
	}
	if pkgPath != "" {
		spec := strconv.Quote(pkgPath)
		if name != path.Base(pkgPath) {
			spec = name + " " + spec
		}
		at, text := s.importPlace(spec)
		changes = append(changes, insertion{at, text})
	}
	slices.SortFunc(changes, func(a, b insertion) int { return b.at - a.at })
	out := slices.Clone(s.content)
	for _, c := range changes {
		out = slices.Insert(out, c.at, []byte(c.text)...)
	}
	return format.Source(out)
}

// importPlace returns where an import goes: before the last one in
// parentheses, among which gofmt sorts it, or next to one that has none.
func (s *source) importPlace(spec string) (int, string) {
	var single *ast.GenDecl
	for _, decl := range s.syntax.Decls {
		d, ok := decl.(*ast.GenDecl)
		if !ok || d.Tok != token.IMPORT {
			break
		}
		if d.Lparen.IsValid() && len(d.Specs) > 0 {
			last := d.Specs[len(d.Specs)-1].(*ast.ImportSpec)
			pos := last.Pos()
			if last.Doc != nil {
				pos = last.Doc.Pos()
			}
			return s.offset(pos), spec + "\n"
		}
		if !d.Lparen.IsValid() {
			single = d
		}
	}
	if single != nil {
		return s.offset(single.Pos()), "import " + spec + "\n"
	}
	return s.offset(s.syntax.Name.End()), "\n\nimport " + spec + "\n"
}
