package rulemod

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/parser"
	"go/scanner"
	"go/token"
	"go/types"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/golyze/golyze/internal/fix"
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
	scope    map[string]bool // those that it declares itself
	must     bool            // it declares mustFunc

	file    string // the file with Analyzers
	exists  bool
	before  []byte // the file as it is on disk
	content []byte
	fset    *token.FileSet
	syntax  *ast.File
	list    *ast.CompositeLit
	// shared is the list of another package, when Analyzers is nothing else.
	// content then has a list beside it, written as form, that the file on disk
	// does not have yet, and formImport is the import that it needs.
	shared           *ast.SelectorExpr
	form, formImport string
}

// listError says that Analyzers is not a list that can be added to.
type listError struct{ reason string }

func (e *listError) Error() string { return e.reason }

// readSource reads the package in dir. One without Go files starts as
// emptyRules. With a listError, the source still has the names of the package.
func readSource(dir string) (*source, error) {
	s := &source{declared: map[string]bool{}, scope: map[string]bool{}, fset: token.NewFileSet()}
	entries, err := os.ReadDir(dir)
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	why := "" // golyze cannot add to Analyzers
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			return nil, err
		}
		if err := s.read(e.Name(), b, strings.HasSuffix(e.Name(), "_test.go"), &why); err != nil {
			return nil, err
		}
	}
	switch {
	case s.pkg == "":
		if err := s.read(RulesFile, []byte(emptyRules), false, &why); err != nil {
			return nil, err
		}
		return s, nil
	case why == "":
		return s, &listError{"no file of the package declares Analyzers: add var Analyzers = []*analysis.Analyzer{} to one"}
	case s.list == nil && s.shared == nil:
		return s, &listError{why}
	}
	s.exists, s.before = true, s.content
	if s.list == nil {
		return s.besideShared()
	}
	return s, nil
}

// besideShared returns the source with an empty list before the one that
// Analyzers takes from another package.
func (s *source) besideShared() (*source, error) {
	name := s.imported(analysisPath, "analysis")
	if name == "" {
		name = s.imported(stdAnalysisPath, "analysis")
	}
	from, to := s.offset(s.shared.Pos()), s.offset(s.shared.End())
	var changes []insertion
	formImport := ""
	if name == "" {
		// An import of another file does not take the name in this one.
		taken := maps.Clone(s.scope)
		for _, imp := range s.syntax.Imports {
			taken[importName(imp)] = true
		}
		// The file can have another name for the package than its path ends in.
		taken[s.text(s.shared.X)] = true
		name = freeName("analysis", taken)
		formImport = importSpec(analysisPath, name)
		changes = append(changes, s.importOf(formImport))
	}
	list, rest := "append([]*"+name+".Analyzer{", "}, "+s.text(s.shared)+"...)"
	changes = append(changes, insertion{from, list + "}, "}, insertion{to, "...)"})
	content, err := s.insert(changes)
	if err != nil {
		return nil, err
	}
	out, err := s.with(content)
	if err != nil {
		return nil, err
	}
	out.form, out.formImport = list+"..."+rest, formImport
	return out, nil
}

// with returns the source with another content of the file with Analyzers.
func (s *source) with(content []byte) (*source, error) {
	out := &source{declared: maps.Clone(s.declared), scope: maps.Clone(s.scope), must: s.must, exists: s.exists, before: s.before, fset: token.NewFileSet()}
	return out, out.read(s.file, content, false, new(string))
}

func (s *source) read(name string, content []byte, test bool, why *string) error {
	f, err := parser.ParseFile(s.fset, name, content, parser.ParseComments|parser.SkipObjectResolution)
	if err != nil {
		return err
	}
	// Another file can have another package, for go generate: that of the file
	// with the list counts.
	if !test && s.list == nil && s.shared == nil {
		s.pkg = f.Name.Name
	}
	for _, imp := range f.Imports {
		s.declared[importName(imp)] = true
	}
	for _, decl := range f.Decls {
		switch decl := decl.(type) {
		case *ast.FuncDecl:
			if decl.Recv == nil {
				s.declared[decl.Name.Name], s.scope[decl.Name.Name] = true, true
				s.must = s.must || decl.Name.Name == "must" && !test && decl.Type.TypeParams == nil && types.ExprString(decl.Type) == mustType
			}
		case *ast.GenDecl:
			for _, spec := range decl.Specs {
				switch spec := spec.(type) {
				case *ast.TypeSpec:
					s.declared[spec.Name.Name], s.scope[spec.Name.Name] = true, true
				case *ast.ValueSpec:
					for i, id := range spec.Names {
						s.declared[id.Name], s.scope[id.Name] = true, true
						if id.Name != "Analyzers" || test {
							continue
						}
						var value ast.Expr
						if len(spec.Values) == len(spec.Names) {
							value = spec.Values[i]
						}
						*why = fmt.Sprintf("%s:%d: Analyzers is not written as a list that golyze can add to: write it as %s",
							name, s.fset.PositionFor(id.Pos(), false).Line, asList(value))
						list := listIn(value)
						shared, _ := value.(*ast.SelectorExpr)
						if list != nil || shared != nil {
							s.file, s.content, s.syntax, s.list, s.shared = name, content, f, list, shared
						}
					}
				}
			}
		}
	}
	return nil
}

// listIn returns the list that an element can be added to: the expression
// itself, or what it appends other analyzers to.
func listIn(e ast.Expr) *ast.CompositeLit {
	switch e := e.(type) {
	case *ast.CompositeLit:
		if !slices.ContainsFunc(e.Elts, func(e ast.Expr) bool { _, keyed := e.(*ast.KeyValueExpr); return keyed }) {
			return e
		}
	case *ast.CallExpr:
		if isIdent(e.Fun, "append") && len(e.Args) > 0 {
			return listIn(e.Args[0])
		}
	}
	return nil
}

// asList says how to write a value of Analyzers, or none, so that listIn finds a
// list in it.
func asList(value ast.Expr) string {
	switch value.(type) {
	case nil, *ast.CompositeLit:
		return "[]*analysis.Analyzer{...}"
	}
	if now := types.ExprString(value); len(now) < 80 {
		return "append([]*analysis.Analyzer{}, " + now + "...)"
	}
	return "append([]*analysis.Analyzer{}, others...), where others is what it is now"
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
func (s *source) freeName(name string) string { return freeName(name, s.declared) }

func freeName(name string, taken map[string]bool) string {
	free := name
	for i := 2; taken[free]; i++ {
		free = name + strconv.Itoa(i)
	}
	return free
}

// insertion is a text to put into a file.
type insertion struct {
	at   int
	text string
}

// insert returns the file with the changes. It changes the text and does not
// print the syntax again, which would move comments, and keeps the line ends and
// what gofmt would change besides.
func (s *source) insert(changes []insertion) ([]byte, error) {
	slices.SortFunc(changes, func(a, b insertion) int { return b.at - a.at })
	eol := "\n"
	if bytes.Contains(s.content, []byte("\r\n")) {
		eol = "\r\n"
	}
	out := slices.Clone(s.content)
	for _, c := range changes {
		out = slices.Insert(out, c.at, []byte(strings.ReplaceAll(c.text, "\n", eol))...)
	}
	if _, err := parser.ParseFile(token.NewFileSet(), s.file, out, parser.SkipObjectResolution); err != nil {
		return nil, err
	}
	return fix.Formatted(s.content, out), nil
}

func importSpec(pkgPath, name string) string {
	spec := strconv.Quote(pkgPath)
	if name != path.Base(pkgPath) {
		spec = name + " " + spec
	}
	return spec
}

func (s *source) importOf(spec string) insertion {
	at, text := s.importPlace(spec)
	return insertion{at, text}
}

// add returns the file with one more element in Analyzers, and with an import
// of pkgPath as name unless that is empty.
func (s *source) add(element, pkgPath, name string) ([]byte, error) {
	changes := s.inList(element)
	if pkgPath != "" {
		changes = append(changes, s.importOf(importSpec(pkgPath, name)))
	}
	return s.insert(changes)
}

// inList returns what puts one more element at the end of Analyzers.
func (s *source) inList(element string) []insertion {
	first, end := s.offset(s.list.Lbrace)+1, s.offset(s.list.Rbrace)
	n := len(s.list.Elts)
	if n > 0 {
		first = s.offset(s.list.Elts[n-1].End())
	}
	// Between the last element and the brace are only a comma and comments, which can
	// have commas and line ends of their own.
	comma, commented := n == 0, first
	var sc scanner.Scanner
	rest := token.NewFileSet().AddFile("", 1, end-first)
	sc.Init(rest, s.content[first:end], nil, scanner.ScanComments)
	for {
		pos, tok, lit := sc.Scan()
		if tok == token.EOF {
			break
		}
		comma = comma || tok == token.COMMA
		if tok == token.COMMENT {
			commented = first + rest.Offset(pos) + len(lit)
			if strings.HasPrefix(lit, "/*") {
				// lit lacks each \r of the source.
				start := first + rest.Offset(pos) + len("/*")
				commented = start + bytes.Index(s.content[start:], []byte("*/")) + len("*/")
			}
		}
	}
	line := bytes.LastIndexByte(s.content[:end], '\n') + 1
	switch {
	case comma && line > commented:
		return []insertion{{line, "\t" + element + ",\n"}}
	case n == 0:
		return []insertion{{end, "\n\t" + element + ",\n"}}
	case comma:
		return []insertion{{end, " " + element}}
	case commented == first:
		return []insertion{{first, ", " + element}}
	}
	return []insertion{{first, ","}, {end, " " + element}}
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
			return s.offset(pos), spec + "\n\t"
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
