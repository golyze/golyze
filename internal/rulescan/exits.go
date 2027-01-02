package rulescan

import (
	"fmt"
	"go/ast"
	"go/types"

	"github.com/golyze/golyze/internal/check"
)

// exits are the functions that end the process.
var exits = map[string]map[string]bool{
	"log":     set("Fatal", "Fatalf", "Fatalln", "Logger.Fatal", "Logger.Fatalf", "Logger.Fatalln"),
	"os":      set("Exit"),
	"syscall": set("Exit"),
}

// exit notes a use of one of them in a module of the rules. What a rule can run is not
// known exactly, and only there can the author change what is wrongly held against it.
func (s *scan) exit(u *check.Unit, id *ast.Ident, obj types.Object) {
	fn, ok := obj.(*types.Func)
	if !ok || fn.Pkg() == nil || exits[fn.Pkg().Path()] == nil || u.Pkg.Module == nil || !s.own[u.Pkg.Module.Path] {
		return
	}
	name := fn.Name()
	if recv := fn.Signature().Recv(); recv != nil {
		name = typeName(recv.Type()) + "." + name
	}
	if exits[fn.Pkg().Path()][name] {
		at := s.fset.PositionFor(id.Pos(), false)
		s.exits = append(s.exits, fmt.Sprintf("%s:%d:%d: uses %s.%s", at.Filename, at.Line, at.Column, fn.Pkg().Path(), name))
	}
}
