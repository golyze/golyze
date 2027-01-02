package rulescan

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/types"

	"github.com/golyze/golyze/internal/check"
)

// exit notes a use of os.Exit or syscall.Exit in a module of the rules that can end
// the process with the code of a run that passed. What a rule can run is not known
// exactly, and only there can the author change what is wrongly held against it.
func (s *scan) exit(u *check.Unit, id *ast.Ident, obj types.Object, stack []ast.Node) {
	fn, ok := obj.(*types.Func)
	if !ok || fn.Name() != "Exit" || fn.Pkg() == nil || fn.Pkg().Path() != "os" && fn.Pkg().Path() != "syscall" || u.Pkg.Module == nil || !s.own[u.Pkg.Module.Path] {
		return
	}
	var fun ast.Expr = id
	if sel, ok := parent(stack).(*ast.SelectorExpr); ok {
		fun, stack = sel, stack[:len(stack)-1]
	}
	if call := called(fun, stack); call != nil && fails(u.Info, call.Args[0]) {
		return
	}
	at := s.fset.PositionFor(id.Pos(), false)
	s.exits = append(s.exits, fmt.Sprintf("%s:%d:%d: uses %s.Exit", at.Filename, at.Line, at.Column, fn.Pkg().Path()))
}

// fails reports whether the exit code is a constant other than 0. Unix keeps only
// its low byte, so 256 passes too.
func fails(info *types.Info, code ast.Expr) bool {
	v := info.Types[code].Value
	if v == nil {
		return false
	}
	n, exact := constant.Int64Val(v)
	return exact && n&0xff != 0
}
