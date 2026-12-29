package rulescan

import (
	"fmt"
	"go/ast"
	"go/types"
	"strings"

	"github.com/golyze/golyze/internal/check"
)

// locating are what tells a program where the source of its functions was when it was
// compiled. Fields are given as ".Name".
var locating = map[string]map[string]bool{
	"log":           set("Llongfile", "Lshortfile"),
	"log/slog":      set(".AddSource", "Record.Source"),
	"runtime":       set("Caller", "Callers", "CallersFrames", "FuncForPC", "Stack"),
	"runtime/debug": set("PrintStack", "ReadBuildInfo", "Stack"),
	"runtime/pprof": set("Lookup", "NewProfile", "Profiles", "StartCPUProfile", "WriteHeapProfile"),
}

// located notes what of u can tell the rules where their source is, or could hide
// that they ask.
func (s *scan) located(u *check.Unit) {
	// Most published analyzers import this one through go/packages, and it only says
	// where it was called from when export data is broken.
	if u.Pkg.PkgPath == "golang.org/x/tools/internal/pkgbits" && s.unchanged(u.Pkg) {
		return
	}
	if u.Pkg.Cgo || len(u.Pkg.OtherFiles) > 0 {
		s.places = append(s.places, fmt.Sprintf("%s: has files that are not Go", u.Pkg.PkgPath))
	}
	for id, obj := range u.Info.Uses {
		if obj.Pkg() == nil || locating[obj.Pkg().Path()] == nil {
			continue
		}
		name := obj.Name()
		switch obj := obj.(type) {
		case *types.Var:
			if obj.IsField() {
				name = "." + name
			}
		case *types.Func:
			if recv := obj.Signature().Recv(); recv != nil {
				name = typeName(recv.Type()) + "." + name
			}
		}
		if locating[obj.Pkg().Path()][name] {
			at := s.fset.PositionFor(id.Pos(), false)
			s.places = append(s.places, fmt.Sprintf("%s:%d: uses %s.%s", at.Filename, at.Line, obj.Pkg().Path(), strings.TrimPrefix(name, ".")))
		}
	}
	for e, tv := range u.Info.Types {
		lit, ok := e.(*ast.CompositeLit)
		if !ok || len(lit.Elts) == 0 {
			continue
		}
		// Without names, no field is among the uses.
		_, named := lit.Elts[0].(*ast.KeyValueExpr)
		if !named && strings.TrimPrefix(types.TypeString(types.Unalias(tv.Type), nil), "*") == "log/slog.HandlerOptions" {
			at := s.fset.PositionFor(lit.Pos(), false)
			s.places = append(s.places, fmt.Sprintf("%s:%d: uses log/slog.HandlerOptions without field names", at.Filename, at.Line))
		}
	}
	for _, f := range u.Files {
		for _, group := range f.Comments {
			for _, c := range group.List {
				if strings.HasPrefix(c.Text, "//go:linkname ") {
					at := s.fset.PositionFor(c.Pos(), false)
					s.places = append(s.places, fmt.Sprintf("%s:%d: uses go:linkname", at.Filename, at.Line))
				}
			}
		}
	}
}
