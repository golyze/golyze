package rulescan

import (
	"fmt"
	"go/ast"
	"go/types"
	"maps"
	"slices"
)

// Opening is a rule whose source can open a file, or ask for something else of the
// computer, other than through its pass. go test refuses an analyzer of a go.vet file
// that does.
type Opening struct {
	// Module and Rule are those of Stateful.
	Module string
	Rule   int
	// Uses says where, one line for each place.
	Uses []string
}

// opening are the functions that go test sees an analyzer call, or a function of the
// same package that calls one. These are the calls that package internal/testlog of
// the standard library records: a file opened or looked at, an environment variable
// read, and a change of the directory.
var opening = map[string]map[string]bool{
	"go/build":    set("Import", "ImportDir", "Context.Import", "Context.ImportDir", "Context.MatchFile"),
	"go/importer": set("Default", "For", "ForCompiler"),
	"go/parser":   set("ParseDir", "ParseFile"),
	"io/ioutil":   set("ReadDir", "ReadFile", "WriteFile"),
	"os": set("Chdir", "CopyFS", "Create", "Environ", "ExpandEnv", "Getenv", "LookupEnv", "Lstat", "Open", "OpenFile", "OpenInRoot", "OpenRoot",
		"ReadDir", "ReadFile", "Stat", "UserCacheDir", "UserConfigDir", "UserHomeDir", "WriteFile"),
	"os/exec":       set("Command", "CommandContext", "LookPath"),
	"path/filepath": set("EvalSymlinks", "Glob", "Walk", "WalkDir"),
}

// opens notes what of p, all that the rule can run, opens files.
func (s *scan) opens(p *program, module string, rule int) {
	uses := map[string]bool{}
	for _, r := range p.regions {
		ast.PreorderStack(r.node, nil, func(n ast.Node, stack []ast.Node) bool {
			id, ok := n.(*ast.Ident)
			if !ok {
				return true
			}
			fn, ok := r.unit.Info.Uses[id].(*types.Func)
			if !ok || fn.Pkg() == nil || p.packages[fn.Pkg()] {
				return true
			}
			name := fn.Name()
			if recv := fn.Signature().Recv(); recv != nil {
				name = typeName(recv.Type()) + "." + name
			}
			if !opening[fn.Pkg().Path()][name] {
				return true
			}
			if name == "ParseFile" && givenSource(r.unit.Info, stack) {
				return true
			}
			at := s.fset.PositionFor(id.Pos(), false)
			uses[fmt.Sprintf("%s:%d: uses %s.%s", at.Filename, at.Line, fn.Pkg().Path(), name)] = true
			return true
		})
	}
	if len(uses) > 0 {
		s.opened = append(s.opened, Opening{module, rule, slices.Sorted(maps.Keys(uses))})
	}
}

// givenSource reports whether the innermost call in stack, one of parser.ParseFile,
// has the source as an argument, so that it opens nothing.
func givenSource(info *types.Info, stack []ast.Node) bool {
	for _, n := range slices.Backward(stack) {
		if call, ok := n.(*ast.CallExpr); ok {
			return len(call.Args) == 4 && !info.Types[call.Args[2]].IsNil()
		}
	}
	return false
}
