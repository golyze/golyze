package check

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/version"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
)

// checkGoDebug looks for //go:debug lines that the go command refuses, in any
// package and before it compiles it.
func (u *Unit) checkGoDebug(o Options, add func(token.Pos, string, ...any)) {
	seen := map[string]bool{}
	for _, f := range u.Files {
		for _, g := range f.Comments {
			// go vet reports one below the package clause, which does nothing.
			if g.Pos() >= f.Package {
				break
			}
			for _, c := range g.List {
				rest, ok := strings.CutPrefix(c.Text, "//go:debug")
				if !ok || rest != "" && rest[0] != ' ' && rest[0] != '\t' {
					continue
				}
				key, value, ok := strings.Cut(strings.TrimSpace(rest), "=")
				why := "missing key=value"
				if ok {
					why = wrongGoDebug(o, key, value)
				}
				switch {
				case why != "":
					add(c.Pos(), "invalid //go:debug: %s", why)
				case seen[key]:
					add(c.Pos(), "repeated //go:debug for %s", key)
				default:
					seen[key] = true
				}
			}
		}
	}
}

// wrongGoDebug says what the go command has against a setting, or returns "".
func wrongGoDebug(o Options, key, value string) string {
	for _, c := range []struct{ name, chars string }{{"space", " \t"}, {"comma", ","}} {
		if strings.ContainsAny(key, c.chars) {
			return "key contains " + c.name
		}
		if strings.ContainsAny(value, c.chars) {
			return "value contains " + c.name
		}
	}
	if key == "default" {
		switch {
		case !strings.HasPrefix(value, "go") || !version.IsValid(value):
			return "value for default= must be goVERSION"
		case o.Toolchain != "" && version.Compare(value, o.Toolchain) > 0:
			return fmt.Sprintf("default=%s too new (toolchain is %s)", value, o.Toolchain)
		}
		return ""
	}
	settings := goDebugsOf(o.GoRoot)
	if settings == nil || settings.known[key] {
		return ""
	}
	r, ok := settings.removed[key]
	switch {
	case !ok:
		return fmt.Sprintf("unknown //go:debug setting %q", key)
	case !r.judgesValue:
		return fmt.Sprintf("use of removed //go:debug setting %q, see https://go.dev/doc/godebug#go-1%s", key, r.in)
	case slices.Contains(r.old, value):
		return fmt.Sprintf("removed GODEBUG %q set to old value %q (https://go.dev/doc/godebug#go-1%s)", key, value, r.in)
	}
	return ""
}

// goDebugs are the GODEBUG settings of a Go release.
type goDebugs struct {
	known   map[string]bool
	removed map[string]removedGoDebug
}

type removedGoDebug struct {
	in string // the minor version of Go
	// old are the values that the go command refuses. Before Go 1.27 it refused
	// all, and judgesValue is false.
	old         []string
	judgesValue bool
}

var goDebugTables sync.Map // from GOROOT to func() *goDebugs

// goDebugsOf returns the settings of the Go in goroot, or nil when its table is not
// there or does not read as expected. Each release adds and removes settings, so
// those of the Go that golyze was built with can be wrong.
func goDebugsOf(goroot string) *goDebugs {
	if goroot == "" {
		return nil
	}
	read, _ := goDebugTables.LoadOrStore(goroot, sync.OnceValue(func() *goDebugs {
		f, err := parser.ParseFile(token.NewFileSet(), filepath.Join(goroot, "src", "internal", "godebugs", "table.go"), nil, parser.SkipObjectResolution)
		if err != nil {
			return nil
		}
		return readGoDebugs(f)
	}))
	return read.(func() *goDebugs)()
}

// readGoDebugs reads the variables All and Removed of internal/godebugs, which are
// literals of slices of structs.
func readGoDebugs(f *ast.File) *goDebugs {
	functions := map[string]ast.Node{}
	tables := map[string][]ast.Expr{}
	for _, d := range f.Decls {
		switch d := d.(type) {
		case *ast.FuncDecl:
			functions[d.Name.Name] = d
		case *ast.GenDecl:
			for _, s := range d.Specs {
				if v, ok := s.(*ast.ValueSpec); ok && len(v.Names) == 1 && len(v.Values) == 1 {
					if table, ok := v.Values[0].(*ast.CompositeLit); ok {
						tables[v.Names[0].Name] = table.Elts
					}
				}
			}
		}
	}
	out := &goDebugs{map[string]bool{}, map[string]removedGoDebug{}}
	for table, entries := range tables {
		for _, e := range entries {
			name, r := "", removedGoDebug{}
			lit, _ := e.(*ast.CompositeLit)
			if lit == nil {
				return nil
			}
			for _, e := range lit.Elts {
				kv, _ := e.(*ast.KeyValueExpr)
				if kv == nil {
					return nil
				}
				field, _ := kv.Key.(*ast.Ident)
				value, _ := kv.Value.(*ast.BasicLit)
				switch {
				case field == nil:
				case field.Name == "Name" && value != nil:
					name, _ = strconv.Unquote(value.Value)
				case field.Name == "Removed" && value != nil:
					r.in = value.Value
				case field.Name == "Old" && table == "Removed":
					// A function that compares the value with each old one.
					r.judgesValue = true
					var compares ast.Node = kv.Value
					if id, ok := kv.Value.(*ast.Ident); ok {
						compares = functions[id.Name]
					}
					r.old = stringsIn(compares)
				}
			}
			if name == "" {
				return nil
			}
			switch table {
			case "All":
				out.known[name] = true
			case "Removed":
				out.removed[name] = r
			}
		}
	}
	if len(out.known) == 0 {
		return nil
	}
	return out
}

func stringsIn(n ast.Node) []string {
	var out []string
	if n == nil {
		return nil
	}
	ast.Inspect(n, func(n ast.Node) bool {
		if lit, ok := n.(*ast.BasicLit); ok && lit.Kind == token.STRING {
			if s, err := strconv.Unquote(lit.Value); err == nil {
				out = append(out, s)
			}
		}
		return true
	})
	return out
}
