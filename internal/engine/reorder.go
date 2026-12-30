package engine

import (
	"cmp"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"honnef.co/go/tools/go/types/typeutil"

	"github.com/golyze/golyze/internal/check"
	"github.com/golyze/golyze/internal/load"
	"github.com/golyze/golyze/internal/report"
)

// fieldAlignment is the rule whose fix reorders the fields of a struct. A
// literal without field names then gives its values to other fields, and the
// code still compiles when their types allow it.
const fieldAlignment = "govet/fieldalignment"

const (
	swapsValues   = "%s:%d has a literal of the struct without field names, whose values would go to other fields"
	couldSwap     = "%s:%d has a literal without field names that can be one of the struct, whose values would then go to other fields"
	swapsForOther = "all fields of the struct are exported, so another package can have a literal of it without field names, whose values would go to other fields"
)

// literals finds the literals without field names that a package has of its
// structs. A struct is known by the place of its first field, which an
// instance of a generic type shares with its declaration.
type literals struct {
	u    *check.Unit
	fset *token.FileSet
	// own has the place of the first such literal of each struct.
	own func() map[token.Pos]token.Pos
	// named are the structs that a literal in another package can be of, as far
	// as names go: an unexported field still forbids it.
	named func() map[token.Pos]bool
}

func newLiterals(u *check.Unit, fset *token.FileSet) *literals {
	l := &literals{u: u, fset: fset}
	l.own = sync.OnceValue(l.findOwn)
	l.named = sync.OnceValue(l.findNamed)
	return l
}

// swapped says why the fix of the struct type at pos can change the values of
// a literal, as far as the package tells, or returns "".
func (l *literals) swapped(pos token.Pos) string {
	s := l.structAt(pos)
	if s == nil || s.NumFields() == 0 {
		return ""
	}
	first := s.Field(0).Pos()
	if at, ok := l.own()[first]; ok {
		p := l.fset.PositionFor(at, true)
		return fmt.Sprintf(swapsValues, filepath.Base(p.Filename), p.Line)
	}
	// Only the tests beside a program import it, and keepLiterals looks at those.
	if l.u.Types.Name() == "main" || !l.named()[first] {
		return ""
	}
	for f := range s.Fields() {
		if !f.Exported() {
			return ""
		}
	}
	return swapsForOther
}

func (l *literals) structAt(pos token.Pos) *types.Struct {
	var found *types.Struct
	for _, f := range l.u.Files {
		if pos < f.FileStart || f.FileEnd <= pos {
			continue
		}
		ast.Inspect(f, func(n ast.Node) bool {
			if s, ok := n.(*ast.StructType); ok && s.Pos() == pos {
				found, _ = l.u.Info.TypeOf(s).(*types.Struct)
			}
			return found == nil
		})
	}
	return found
}

func (l *literals) findOwn() map[token.Pos]token.Pos {
	out := map[token.Pos]token.Pos{}
	for _, f := range l.u.Files {
		ast.Inspect(f, func(n ast.Node) bool {
			lit, ok := n.(*ast.CompositeLit)
			if !ok || !unkeyed(lit) {
				return true
			}
			typ := l.u.Info.TypeOf(lit)
			if typ == nil {
				return true
			}
			// An element of a []*T can leave out the & with the type.
			if p, ok := typ.Underlying().(*types.Pointer); ok {
				typ = p.Elem()
			}
			for _, term := range typeutil.NewTypeSet(typ).Terms {
				if s, ok := term.Type().Underlying().(*types.Struct); ok && s.NumFields() > 0 {
					first := s.Field(0).Pos()
					out[first] = cmp.Or(out[first], lit.Pos())
				}
			}
			return true
		})
	}
	return out
}

// findNamed follows the exported types to the elements whose literals can
// leave their type out, and to those that a constraint lists.
func (l *literals) findNamed() map[token.Pos]bool {
	out := map[token.Pos]bool{}
	seen := map[types.Type]bool{}
	var walk func(types.Type)
	walk = func(typ types.Type) {
		if seen[typ] {
			return
		}
		seen[typ] = true
		switch t := typ.Underlying().(type) {
		case *types.Struct:
			if t.NumFields() > 0 {
				out[t.Field(0).Pos()] = true
			}
		case *types.Pointer:
			walk(t.Elem())
		case *types.Slice:
			walk(t.Elem())
		case *types.Array:
			walk(t.Elem())
		case *types.Map:
			walk(t.Key())
			walk(t.Elem())
		case *types.Interface:
			for e := range t.EmbeddedTypes() {
				walk(e)
			}
		case *types.Union:
			for term := range t.Terms() {
				walk(term.Type())
			}
		}
	}
	scope := l.u.Types.Scope()
	for _, name := range scope.Names() {
		if t, ok := scope.Lookup(name).(*types.TypeName); ok && t.Exported() {
			walk(t.Type())
		}
	}
	return out
}

func unkeyed(lit *ast.CompositeLit) bool {
	if len(lit.Elts) == 0 {
		return false
	}
	_, keyed := lit.Elts[0].(*ast.KeyValueExpr)
	return !keyed
}

// keepLiterals drops the fixes that reorder the fields of a struct when a file
// beside it that its package was linted without can have a literal of it
// without field names. No types tell what the literals there are of, but one of the
// struct has a value for each field.
func keepLiterals(g *load.Graph, read func(string) ([]byte, error), issues []report.Issue) {
	var beside map[string][]string // by directory
	found := map[string][]unseenLiteral{}
	for i := range issues {
		f := issues[i].Fix()
		if issues[i].Rule != fieldAlignment || f == nil {
			continue
		}
		if beside == nil {
			beside = unseenFiles(g)
		}
		names := beside[filepath.Dir(f.Edits[0].File)]
		if len(names) == 0 {
			continue
		}
		fields := 0
		if e, err := parser.ParseExpr(f.Edits[0].Text); err == nil {
			if s, ok := e.(*ast.StructType); ok {
				fields = s.Fields.NumFields()
			}
		}
		for _, name := range names {
			if _, ok := found[name]; !ok {
				found[name] = unseenLiterals(name, read)
			}
			if at := slices.IndexFunc(found[name], func(l unseenLiteral) bool { return l.values == fields }); at >= 0 {
				issues[i].LeaveOutFix(fmt.Sprintf(couldSwap, filepath.Base(name), found[name][at].line))
				break
			}
		}
	}
}

// unseenFiles returns, by directory, the Go files whose literals the types of
// the package beside them do not show: those that the build or the run leaves
// out, and the external tests of a program, which no other package can import.
func unseenFiles(g *load.Graph) map[string][]string {
	out := map[string][]string{}
	for _, p := range g.Packages {
		if p.Module == nil || !p.Module.Main {
			continue
		}
		names := slices.Concat(p.Ignored, p.UnreadTests())
		if p.IsExternalTest() && p.Name == "main_test" {
			names = append(names, p.Sources...)
		}
		for _, name := range names {
			if strings.HasSuffix(name, ".go") && !slices.Contains(out[p.Dir], name) {
				out[p.Dir] = append(out[p.Dir], name)
			}
		}
	}
	return out
}

// unseenLiteral is a literal without keys that can be one of a struct.
type unseenLiteral struct{ line, values int }

func unseenLiterals(name string, read func(string) ([]byte, error)) []unseenLiteral {
	src, err := read(name)
	if err != nil {
		return nil
	}
	fset := token.NewFileSet()
	f, _ := parser.ParseFile(fset, name, src, parser.SkipObjectResolution)
	if f == nil {
		return nil
	}
	var out []unseenLiteral
	ast.Inspect(f, func(n ast.Node) bool {
		if lit, ok := n.(*ast.CompositeLit); ok && unkeyed(lit) {
			switch lit.Type.(type) {
			case *ast.ArrayType, *ast.MapType, *ast.StructType:
			default:
				out = append(out, unseenLiteral{fset.PositionFor(lit.Pos(), false).Line, len(lit.Elts)})
			}
		}
		return true
	})
	return out
}
