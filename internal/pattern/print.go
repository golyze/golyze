package pattern

import (
	"errors"
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"io"
	"reflect"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Print writes the syntax tree with types: of the whole file, or with a line
// of the innermost statements and declarations that contain it.
func (s *Source) Print(w io.Writer, line int) error {
	var roots []ast.Node
	for _, d := range s.file.Decls[s.added:] {
		roots = append(roots, d)
	}
	if line > 0 {
		if roots = s.innermost(roots, line); len(roots) == 0 {
			return errors.New("no statement or declaration contains the line")
		}
	}
	for _, root := range roots {
		depth := 0
		ast.Inspect(root, func(n ast.Node) bool {
			switch n.(type) {
			case nil:
				depth--
				return false
			case *ast.CommentGroup:
				return false
			}
			s.printNode(w, n, depth)
			depth++
			return true
		})
	}
	return nil
}

func (s *Source) printNode(w io.Writer, n ast.Node, depth int) {
	pos := s.position(n.Pos())
	var typ, object string
	if e, ok := n.(ast.Expr); ok {
		typ = typeText(s.code.info.TypeOf(e))
	}
	switch n.(type) {
	case *ast.Ident, *ast.SelectorExpr:
		switch obj := objectOf(s.code.info, n).(type) {
		// Not what a condition on an object is written for.
		case nil, *types.PkgName, *types.Nil, *types.Label:
		default:
			if name := qualified(obj); name != "" {
				object = "object: " + name
			}
		}
	}
	out := fmt.Sprintf("%-5s %-22s", fmt.Sprintf("%d:%d", pos.Line, pos.Column), strings.Repeat("  ", depth)+label(n))
	if typ != "" || object != "" {
		out = fmt.Sprintf("%s  %-23s", out, typ)
	}
	if object != "" {
		out += "   " + object
	}
	fmt.Fprintln(w, strings.TrimRight(out, " "))
}

// label names a node, with the token that tells apart what one node type
// stands for.
func label(n ast.Node) string {
	name := reflect.TypeOf(n).Elem().Name()
	var tok token.Token
	switch n := n.(type) {
	case *ast.Ident:
		return name + " " + n.Name
	case *ast.BasicLit:
		// A raw string can hold line breaks and terminal escapes.
		if !utf8.ValidString(n.Value) || strings.ContainsFunc(n.Value, func(r rune) bool { return !unicode.IsPrint(r) }) {
			return name + " " + strconv.Quote(n.Value)
		}
		return name + " " + n.Value
	case *ast.BinaryExpr:
		tok = n.Op
	case *ast.UnaryExpr:
		tok = n.Op
	case *ast.AssignStmt:
		tok = n.Tok
	case *ast.IncDecStmt:
		tok = n.Tok
	case *ast.BranchStmt:
		tok = n.Tok
	case *ast.RangeStmt:
		tok = n.Tok
	case *ast.GenDecl:
		tok = n.Tok
	}
	if tok != token.ILLEGAL {
		return name + " " + tok.String()
	}
	return name
}

// typeText writes a type as the condition "type:" accepts it, with package
// paths.
func typeText(t types.Type) string {
	if t == nil || t == types.Typ[types.Invalid] {
		return ""
	}
	if tuple, ok := t.(*types.Tuple); ok && tuple.Len() == 0 {
		return ""
	}
	return types.TypeString(t, (*types.Package).Path)
}

// innermost returns the statements and declarations below roots that contain
// line and hold no other one that does. A block, and a statement in the
// header of another such as the x := f() of an if, are part of their parent.
func (s *Source) innermost(roots []ast.Node, line int) []ast.Node {
	contains := func(n ast.Node) bool {
		return s.position(n.Pos()).Line <= line && line <= s.position(n.End()-1).Line
	}
	// listed are the statements and specs that stand on their own.
	listed := map[ast.Node]bool{}
	list := func(stmts []ast.Stmt) {
		for _, st := range stmts {
			if _, block := st.(*ast.BlockStmt); !block {
				listed[st] = true
			}
		}
	}
	var out []ast.Node
	var visit func(root ast.Node)
	visit = func(root ast.Node) {
		found := false
		ast.Inspect(root, func(n ast.Node) bool {
			if n == nil || !contains(n) {
				return false
			}
			if n != root && listed[n] {
				found = true
				visit(n)
				return false
			}
			switch n := n.(type) {
			case *ast.BlockStmt:
				list(n.List)
			case *ast.CaseClause:
				list(n.Body)
			case *ast.CommClause:
				list(n.Body)
			case *ast.LabeledStmt:
				list([]ast.Stmt{n.Stmt})
			case *ast.IfStmt:
				if n.Else != nil {
					list([]ast.Stmt{n.Else})
				}
			// The lines of a variable block are those of its specs; a
			// spec alone is its declaration.
			case *ast.GenDecl:
				if n.Lparen.IsValid() {
					for _, sp := range n.Specs {
						listed[sp] = true
					}
				}
			}
			return true
		})
		if !found {
			out = append(out, root)
		}
	}
	for _, r := range roots {
		if contains(r) {
			visit(r)
		}
	}
	return out
}
