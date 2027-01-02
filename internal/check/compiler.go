package check

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"go/version"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// addCompilerReasons reports what only the compiler and go test refuse in u, in
// their words: neither go/types nor go list looks for it. It covers what a
// change of ordinary code runs into, not every directive of the compiler.
func (u *Unit) addCompilerReasons(o Options) {
	fset := o.Fset
	if u.Mode != ModeFull || u.Trimmed || !u.Pkg.Reported || u.Pkg.Standard || len(u.ParseErrors) > 0 {
		return
	}
	add := func(pos token.Pos, format string, args ...any) {
		u.GoErrors = append(u.GoErrors, types.Error{Fset: fset, Pos: pos, Msg: fmt.Sprintf(format, args...)})
	}
	u.checkGoDebug(o, add)
	u.checkCgoAssembly(o, add)
	if u.Pkg.ForTest != "" {
		for _, f := range u.Files {
			if strings.HasSuffix(fset.PositionFor(f.Package, false).Filename, "_test.go") {
				u.checkTests(f, add)
			}
		}
	}
	// The compiler too stops at these.
	if len(u.TypeErrors)+len(u.MissingTypes)+len(u.Omitted) > 0 || u.Types == nil || u.Info == nil {
		return
	}
	linked := map[types.Object]bool{}
	for _, f := range u.Files {
		u.checkEmbeds(fset, f, add)
		u.checkLinknames(f, linked, add)
	}
	if u.hasForeignCode() {
		return
	}
	for _, f := range u.Files {
		for _, d := range f.Decls {
			// go/types reports an init and a generic function without a body.
			if fn, ok := d.(*ast.FuncDecl); ok && fn.Body == nil && fn.Name.Name != "_" && fn.Name.Name != "init" && !linked[u.Info.Defs[fn.Name]] && fn.Type.TypeParams == nil && !wasmImported(fn) {
				add(fn.Name.Pos(), "missing function body")
			}
		}
	}
}

// hasForeignCode reports whether a function without a body can have one in a
// file of another language, for which the go command does not tell the compiler
// that the package is complete.
func (u *Unit) hasForeignCode() bool {
	return u.Pkg.Cgo || slices.ContainsFunc(u.Pkg.OtherFiles, func(name string) bool {
		return !slices.Contains([]string{".h", ".hh", ".hpp", ".hxx"}, filepath.Ext(name))
	})
}

func wasmImported(fn *ast.FuncDecl) bool {
	return fn.Doc != nil && slices.ContainsFunc(fn.Doc.List, func(c *ast.Comment) bool { return strings.HasPrefix(c.Text, "//go:wasmimport ") })
}

// checkTests looks for test functions that go test refuses, and notes the
// TestMain of u. go test refuses two, which can only be in the package and its
// external test package, so no unit has both.
func (u *Unit) checkTests(f *ast.File, add func(token.Pos, string, ...any)) {
	for _, d := range f.Decls {
		fn, ok := d.(*ast.FuncDecl)
		if !ok || fn.Recv != nil {
			continue
		}
		name, param := fn.Name.Name, ""
		switch {
		case name == "TestMain" && takes(fn, "T"): // a test
		case name == "TestMain":
			param = "M"
			u.TestMain = fn.Name.Pos()
		case isTest(name, "Test"):
			param = "T"
		case isTest(name, "Benchmark"):
			param = "B"
		case isTest(name, "Fuzz"):
			param = "F"
		}
		switch {
		case param == "":
		case fn.Type.TypeParams.NumFields() > 0:
			add(fn.Name.Pos(), "wrong signature for %s, test functions cannot have type parameters", name)
		case !takes(fn, param):
			add(fn.Name.Pos(), "wrong signature for %s, must be: func %s(%s *testing.%s)", name, name, strings.ToLower(param), param)
		}
	}
}

// isTest reports whether the go command takes a name for that of a test.
func isTest(name, prefix string) bool {
	rest, ok := strings.CutPrefix(name, prefix)
	first, _ := utf8.DecodeRuneInString(rest)
	return ok && (rest == "" || !unicode.IsLower(first))
}

// takes reports whether a function has the signature of a test with a parameter
// of type *testing.T, or another name for T, as far as the go command looks.
func takes(fn *ast.FuncDecl, name string) bool {
	params := fn.Type.Params.List
	if fn.Type.Results.NumFields() > 0 || len(params) != 1 || len(params[0].Names) > 1 {
		return false
	}
	ptr, ok := params[0].Type.(*ast.StarExpr)
	if !ok {
		return false
	}
	switch x := ptr.X.(type) {
	case *ast.Ident:
		return x.Name == name
	case *ast.SelectorExpr:
		return x.Sel.Name == name
	}
	return false
}

// checkLinknames looks for wrong //go:linkname directives, and adds what the
// right ones name to linked: such a function can have its body elsewhere.
func (u *Unit) checkLinknames(f *ast.File, linked map[types.Object]bool, add func(token.Pos, string, ...any)) {
	for _, g := range f.Comments {
		for _, c := range g.List {
			if !strings.HasPrefix(c.Text, "//go:linkname ") {
				continue
			}
			at, fields := c.Pos()+2, strings.Fields(c.Text)
			if len(fields) < 2 || len(fields) > 3 {
				add(at, "usage: //go:linkname localname [linkname]")
				continue
			}
			if !importsPath(f, "unsafe") {
				add(at, `//go:linkname only allowed in Go files that import "unsafe"`)
				continue
			}
			obj := u.Types.Scope().Lookup(fields[1])
			switch obj.(type) {
			case *types.Func, *types.Var:
				if linked[obj] {
					add(at, "duplicate //go:linkname for %s", fields[1])
				}
				linked[obj] = true
			default:
				if version.Compare(u.Pkg.GoVersion(), "go1.18") >= 0 {
					add(at, "//go:linkname must refer to declared function or variable")
				}
			}
		}
	}
}

func importsPath(f *ast.File, path string) bool {
	return slices.ContainsFunc(f.Imports, func(i *ast.ImportSpec) bool { return strings.Trim(i.Path.Value, "`\"") == path })
}

// checkEmbeds looks for wrong //go:embed directives. The go command reports a
// pattern without a file, and reads none in a file that does not import embed.
func (u *Unit) checkEmbeds(fset *token.FileSet, f *ast.File, add func(token.Pos, string, ...any)) {
	// The files of a variable that holds one, which can have several directives.
	files := map[*ast.ValueSpec]map[string]bool{}
	for _, g := range f.Comments {
		for _, c := range g.List {
			if c.Text != "//go:embed" && !strings.HasPrefix(c.Text, "//go:embed ") {
				continue
			}
			spec, local, behind := embedVars(fset, f, c)
			at := c.Pos() + 2
			patterns, err := embedPatterns(strings.TrimPrefix(c.Text, "//go:embed"))
			switch {
			case behind:
				add(at, "misplaced compiler directive")
			case err != nil:
				add(at, "%v", err)
			case strings.TrimSpace(c.Text) == "//go:embed":
				add(at, "usage: //go:embed pattern...")
			case spec == nil:
				add(at, "misplaced go:embed directive")
			case !importsPath(f, "embed"):
				add(at, `go:embed requires import "embed" (or import _ "embed", if package is not used)`)
			case len(spec.Names) > 1:
				add(at, "go:embed cannot apply to multiple vars")
			case len(spec.Values) > 0:
				add(at, "go:embed cannot apply to var with initializer")
			case local:
				add(at, "go:embed cannot apply to var inside func")
			default:
				t := u.Info.TypeOf(spec.Type)
				if t == nil || isEmbedFS(t) {
					continue
				}
				name := types.TypeString(t, types.RelativeTo(u.Types))
				if !embedsFile(t) {
					add(spec.Names[0].Pos(), "go:embed cannot apply to var of type %s", name)
					continue
				}
				if files[spec] == nil {
					files[spec] = map[string]bool{}
				}
				had := len(files[spec])
				for _, p := range patterns {
					u.addEmbedded(p, files[spec])
				}
				if had < 2 && len(files[spec]) > 1 {
					add(spec.Names[0].Pos(), "invalid go:embed: multiple files for type %s", name)
				}
			}
		}
	}
}

// addEmbedded adds the files of the package that a pattern of //go:embed names to
// files. It takes them from the listing, which is in the cache key of the package.
func (u *Unit) addEmbedded(pattern string, files map[string]bool) {
	glob, all := strings.CutPrefix(pattern, "all:")
	depth := strings.Count(glob, "/") + 1
	hidden := func(elem string) bool { return elem[0] == '.' || elem[0] == '_' }
	for _, file := range u.Pkg.Embed {
		rel, err := filepath.Rel(u.Pkg.Dir, file)
		if err != nil {
			continue
		}
		elems := strings.Split(filepath.ToSlash(rel), "/")
		if len(elems) < depth || !all && slices.ContainsFunc(elems[depth:], hidden) {
			continue
		}
		// The pattern can name a directory that the file is in.
		if ok, _ := path.Match(glob, strings.Join(elems[:depth], "/")); ok {
			files[file] = true
		}
	}
}

// embedPatterns reads the arguments of //go:embed as the compiler does.
func embedPatterns(args string) ([]string, error) {
	var patterns []string
	for args = strings.TrimSpace(args); args != ""; args = strings.TrimSpace(args) {
		end := strings.IndexFunc(args, unicode.IsSpace)
		if end < 0 {
			end = len(args)
		}
		pattern := args[:end]
		if args[0] == '"' || args[0] == '`' {
			quoted, err := strconv.QuotedPrefix(args)
			if err != nil {
				return nil, fmt.Errorf("invalid quoted string in //go:embed: %s", args)
			}
			end = len(quoted)
			pattern, _ = strconv.Unquote(quoted)
			if next, _ := utf8.DecodeRuneInString(args[end:]); end < len(args) && !unicode.IsSpace(next) {
				return nil, fmt.Errorf("invalid quoted string in //go:embed: %s", args[end:])
			}
		}
		patterns = append(patterns, pattern)
		args = args[end:]
	}
	return patterns, nil
}

// embedVars returns the variables that a directive is about, which the compiler
// takes to be those of the next declaration, or nil when that has none. local
// says that they are in a function, and behind that the directive has code in
// front of it on its line, where the compiler allows none.
func embedVars(fset *token.FileSet, f *ast.File, c *ast.Comment) (spec *ast.ValueSpec, local, behind bool) {
	if c.Pos() < f.Package {
		return nil, false, false
	}
	end := f.FileEnd // of the declaration that has the directive, if one does
	for _, d := range f.Decls {
		if d.Pos() < c.Pos() && c.Pos() < d.End() {
			end = d.End()
		}
	}
	line := func(p token.Pos) int { return fset.PositionFor(p, false).Line }
	// next is what starts first below the directive, of what one can be above.
	var next ast.Node
	var inside *ast.GenDecl // the declaration in parentheses that has the directive
	ast.Inspect(f, func(n ast.Node) bool {
		if n == nil || n == f {
			return n != nil
		}
		if n.End() <= c.Pos() && line(n.End()) == line(c.Pos()) {
			if _, comment := n.(*ast.CommentGroup); !comment {
				behind = true
			}
		}
		switch n := n.(type) {
		case *ast.GenDecl:
			if n.Lparen.IsValid() && n.Lparen < c.Pos() && c.Pos() < n.Rparen {
				inside = n
			}
			if n.Pos() > c.Pos() && n.Pos() < end && (next == nil || n.Pos() < next.Pos()) {
				next = n
			}
		case ast.Decl, ast.Stmt:
			if n.Pos() > c.Pos() && n.Pos() < end && (next == nil || n.Pos() < next.Pos()) {
				next = n
			}
		case *ast.FuncType, *ast.CommentGroup:
			return false
		}
		return n.End() > c.Pos() || line(n.End()) == line(c.Pos())
	})
	if behind {
		return nil, false, true
	}
	d, _ := next.(*ast.GenDecl)
	if s, ok := next.(*ast.DeclStmt); ok {
		d, _ = s.Decl.(*ast.GenDecl)
	}
	var specs []ast.Spec
	switch {
	case inside != nil && inside.Tok == token.VAR:
		d, specs = inside, inside.Specs
	case inside == nil && d != nil && d.Tok == token.VAR && !d.Lparen.IsValid():
		specs = d.Specs
	}
	i := slices.IndexFunc(specs, func(s ast.Spec) bool { return s.Pos() > c.Pos() })
	if i < 0 {
		return nil, false, false
	}
	return specs[i].(*ast.ValueSpec), !slices.Contains(f.Decls, ast.Decl(d)), false
}

// isEmbedFS reports whether t is the type that //go:embed fills with any number of
// files.
func isEmbedFS(t types.Type) bool {
	named, ok := types.Unalias(t).(*types.Named)
	return ok && named.Obj().Name() == "FS" && named.Obj().Pkg() != nil && named.Obj().Pkg().Path() == "embed"
}

// embedsFile reports whether //go:embed can fill a variable of type t with a file.
func embedsFile(t types.Type) bool {
	basic := func(t types.Type, kind types.BasicKind) bool {
		b, ok := t.Underlying().(*types.Basic)
		return ok && (b.Kind() == kind || b.Kind() == types.Invalid)
	}
	if s, ok := t.Underlying().(*types.Slice); ok {
		return basic(s.Elem(), types.Uint8)
	}
	return basic(t, types.String)
}
