package upstream

import (
	"fmt"
	"go/ast"
	"go/build"
	"go/constant"
	"go/parser"
	"go/token"
	"go/types"
	"io/fs"
	"maps"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/tools/go/packages"
)

// Item is something that a user of an upstream linter can set or choose, such
// as "flag check-escaping-errors", as Extractor.Items names it:
//
//	flag <name>            a flag of an analyzer or a command, with the analyzer
//	                       before a dot when several in the module have flags
//	flag (<import path>)   flags that are not read: a command defines them with
//	                       another package than flag
//	option <Type>.<Field>  a field of a struct with settings
//	option <Func>          a function that returns an option
//	key <rule>.<name>      an entry of a map with settings, without the rule
//	                       when the code does not tell it
//	rule <name>            a rule or analyzer
type Item string

func (i Item) kind() string { kind, _, _ := strings.Cut(string(i), " "); return kind }
func (i Item) name() string { _, name, _ := strings.Cut(string(i), " "); return name }

// Scope is the part of a module that Extractor.Items reads.
type Scope struct {
	// Within are the directories to read; none means the whole module.
	Within []string
	// LeaveOut are directories and files to skip.
	LeaveOut []string
}

// Has reports whether the scope has the file or directory, by its path from the
// root of the module.
func (s Scope) Has(name string) bool {
	in := func(dirs []string) bool {
		return slices.ContainsFunc(dirs, func(d string) bool { return name == d || strings.HasPrefix(name, d+"/") })
	}
	return (len(s.Within) == 0 || in(s.Within)) && !in(s.LeaveOut)
}

// Extractor finds the options, flags and rules of upstream modules.
type Extractor struct {
	fset *token.FileSet
	// known are the packages whose types tell what the code of a linter
	// defines. Every other import from outside the module is an empty package:
	// the version of a module that is not golyze's may need dependencies that
	// nobody has downloaded.
	known map[string]*types.Package
}

// NewExtractor returns an Extractor. root is golyze's, whose go.mod says which
// golang.org/x/tools to read.
func NewExtractor(root string) (*Extractor, error) {
	x := &Extractor{fset: token.NewFileSet(), known: map[string]*types.Package{"unsafe": types.Unsafe}}
	pkgs, err := packages.Load(&packages.Config{
		Dir: root, Fset: x.fset,
		Mode: packages.NeedName | packages.NeedTypes | packages.NeedImports | packages.NeedDeps | packages.NeedExportFile,
	}, "flag", "golang.org/x/tools/go/analysis")
	if err != nil {
		return nil, err
	}
	for _, p := range pkgs {
		if len(p.Errors) > 0 {
			return nil, fmt.Errorf("loading %s: %w", p.PkgPath, p.Errors[0])
		}
		x.known[p.PkgPath] = p.Types
	}
	return x, nil
}

// Items returns what the module at src offers, each with the first file, from
// the module's root, that defines it. It reads the code and runs none of it, so
// it takes any version of a module that Fetch returns.
func (x *Extractor) Items(src Source, scope Scope) (map[Item]string, error) {
	m := &moduleReader{
		Extractor: x, src: src, dirs: map[string][]*ast.File{}, pkgs: map[string]*types.Package{},
		info: &types.Info{
			Types: map[ast.Expr]types.TypeAndValue{}, Uses: map[*ast.Ident]types.Object{},
			Defs: map[*ast.Ident]types.Object{}, Selections: map[*ast.SelectorExpr]*types.Selection{},
		},
		items: map[Item]string{}, bound: map[*types.Var]bool{}, ruleOf: map[types.Object]string{}, settings: map[*types.TypeName]bool{},
	}
	if err := m.parse(); err != nil {
		return nil, err
	}
	dirs := slices.Sorted(maps.Keys(m.dirs))
	for _, dir := range dirs {
		if p := path.Join(src.Path, dir); m.pkgs[p] == nil {
			m.check(p, m.dirs[dir])
		}
	}
	var files []*ast.File
	for _, dir := range dirs {
		for _, f := range m.dirs[dir] {
			if scope.Has(m.file(f.Pos())) {
				files = append(files, f)
			}
		}
	}
	if len(files) == 0 {
		return nil, fmt.Errorf("%s %s has no Go file in %v", src.Path, src.Version, scope.Within)
	}
	for _, f := range files {
		m.rules(f)
	}
	for _, f := range files {
		m.flags(f)
	}
	analyzers := map[string]bool{}
	for _, f := range m.found {
		if f.analyzer != "" {
			analyzers[f.analyzer] = true
		}
	}
	for _, f := range m.found {
		if f.analyzer != "" && len(analyzers) > 1 {
			f.name = f.analyzer + "." + f.name
		}
		m.add("flag", f.name, f.at)
	}
	for _, f := range files {
		m.options(f)
		m.keys(f)
	}
	return m.items, nil
}

type moduleReader struct {
	*Extractor
	src   Source
	dirs  map[string][]*ast.File // by directory, from the module's root
	pkgs  map[string]*types.Package
	info  *types.Info
	items map[Item]string
	// bound are the fields that a flag sets, which the flag stands for.
	bound map[*types.Var]bool
	found []flagCall
	// ruleOf is the rule that a type, a function or a variable is about.
	ruleOf map[types.Object]string
	// settings are the types that fields has seen.
	settings map[*types.TypeName]bool
}

// flagCall is a call that defines a flag.
type flagCall struct {
	name, analyzer string
	at             ast.Node
}

func (m *moduleReader) parse() error {
	ctx := build.Default
	// One platform for everybody, so that the items do not depend on where the
	// check runs.
	ctx.GOOS, ctx.GOARCH, ctx.CgoEnabled = "linux", "amd64", true
	return filepath.WalkDir(m.src.Dir, func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(m.src.Dir, name)
		if err != nil {
			return err
		}
		base := d.Name()
		if d.IsDir() {
			if rel != "." && (base == "testdata" || base == "vendor" || strings.HasPrefix(base, "_") || strings.HasPrefix(base, ".")) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(base, ".go") || strings.HasSuffix(base, "_test.go") {
			return nil
		}
		if ok, err := ctx.MatchFile(filepath.Dir(name), base); err != nil || !ok {
			return err
		}
		f, err := parser.ParseFile(m.fset, name, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		dir := path.Dir(filepath.ToSlash(rel))
		m.dirs[dir] = append(m.dirs[dir], f)
		return nil
	})
}

func (m *moduleReader) check(p string, files []*ast.File) *types.Package {
	conf := types.Config{Importer: m, Error: func(error) {}, FakeImportC: true}
	// The error is about the empty packages.
	m.pkgs[p], _ = conf.Check(p, m.fset, files, m.info)
	return m.pkgs[p]
}

// Import implements types.Importer.
func (m *moduleReader) Import(p string) (*types.Package, error) {
	if pkg := m.pkgs[p]; pkg != nil {
		return pkg, nil
	}
	if rel, ok := strings.CutPrefix(p+"/", m.src.Path+"/"); ok {
		if files := m.dirs[path.Clean(rel)]; len(files) > 0 {
			return m.check(p, files), nil
		}
	}
	if pkg := m.known[p]; pkg != nil {
		return pkg, nil
	}
	pkg := types.NewPackage(p, path.Base(p))
	pkg.MarkComplete()
	m.pkgs[p] = pkg
	return pkg, nil
}

func (m *moduleReader) file(pos token.Pos) string {
	rel, err := filepath.Rel(m.src.Dir, m.fset.File(pos).Name())
	if err != nil {
		return ""
	}
	return filepath.ToSlash(rel)
}

func (m *moduleReader) add(kind, name string, at ast.Node) {
	if item := Item(kind + " " + name); m.items[item] == "" {
		m.items[item] = m.file(at.Pos())
	}
}

// text returns the constant string that e is. Any other name is reported as the
// expression, in parentheses, so that it is not missed in silence.
func (m *moduleReader) text(e ast.Expr) string {
	if s, ok := m.constant(e); ok {
		return s
	}
	return "(" + types.ExprString(e) + ")"
}

func (m *moduleReader) constant(e ast.Expr) (string, bool) {
	if v := m.info.Types[e].Value; v != nil && v.Kind() == constant.String {
		return constant.StringVal(v), true
	}
	return "", false
}

var (
	// ruleTypes are the names of the types that describe a rule, such as
	// analysis.Analyzer, gosec's RuleDefinition and go-critic's CheckerInfo.
	ruleTypes = regexp.MustCompile(`(Rule|Check|Checker|Analyzer)(Type|Info|Definition|Group)?$`)
	// ruleConstants are the names of the constants that are a rule's name, such
	// as go-mnd's ArgumentCheck, and ruleNames their values, unlike a message.
	ruleConstants = regexp.MustCompile(`^(check|rule)[A-Z]|(Check|Checker|Rule)$`)
	ruleNames     = regexp.MustCompile(`^[A-Za-z][\w.-]*$`)
	// ruleMakers are the names of the functions that take a rule's name, such
	// as loggercheck's mustNewStaticRuleSet.
	ruleMakers = regexp.MustCompile(`^(must)?[Nn]ew.*(Rule|Checker|Analyzer)(Set)?$`)
)

// typeName returns the last part of a type's name, or "" if it has none.
func typeName(e ast.Expr) string {
	switch e := e.(type) {
	case *ast.StarExpr:
		return typeName(e.X)
	case *ast.SelectorExpr:
		return e.Sel.Name
	case *ast.Ident:
		return e.Name
	}
	return ""
}

// rules finds the Name or ID of the values that describe a rule, and the
// methods Name that return a constant.
func (m *moduleReader) rules(f *ast.File) {
	elided := map[ast.Expr]ast.Expr{}
	for _, decl := range f.Decls {
		var found []string
		add := func(e ast.Expr) {
			name := m.text(e)
			m.add("rule", name, e)
			found = append(found, name)
		}
		ast.Inspect(decl, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.ValueSpec:
				for i, id := range n.Names {
					if i < len(n.Values) {
						m.describe(id, n.Values[i])
					}
					c, ok := m.info.Defs[id].(*types.Const)
					if !ok || c.Parent() != c.Pkg().Scope() {
						continue
					}
					named := namedType(c.Type())
					isRule := named != nil && ruleTypes.MatchString(named.Obj().Name())
					switch isText := c.Val().Kind() == constant.String; {
					case isText && (isRule || ruleConstants.MatchString(id.Name)) && ruleNames.MatchString(constant.StringVal(c.Val())):
						m.add("rule", constant.StringVal(c.Val()), id)
					case !isText && isRule:
						m.add("rule", id.Name, id)
					}
				}
			case *ast.CallExpr:
				if len(n.Args) > 0 && ruleMakers.MatchString(typeName(n.Fun)) {
					if _, ok := m.constant(n.Args[0]); ok {
						add(n.Args[0])
					}
				}
			case *ast.CompositeLit:
				typ := n.Type
				if typ == nil {
					typ = elided[n]
				}
				var elem ast.Expr
				switch t := typ.(type) {
				case *ast.ArrayType:
					elem = t.Elt
				case *ast.MapType:
					elem = t.Value
				}
				if elem != nil {
					for _, e := range n.Elts {
						if kv, ok := e.(*ast.KeyValueExpr); ok {
							e = kv.Value
						}
						elided[e] = elem
					}
				}
				if !ruleTypes.MatchString(typeName(typ)) {
					return true
				}
				if name := m.nameField(n); name != nil {
					add(name)
				}
			case *ast.AssignStmt:
				for i, l := range n.Lhs {
					if id, ok := l.(*ast.Ident); ok && len(n.Lhs) == len(n.Rhs) {
						m.describe(id, n.Rhs[i])
					}
					sel, ok := l.(*ast.SelectorExpr)
					if !ok || len(n.Lhs) != len(n.Rhs) || sel.Sel.Name != "Name" && sel.Sel.Name != "ID" {
						continue
					}
					if named := namedType(m.info.TypeOf(sel.X)); named != nil && ruleTypes.MatchString(named.Obj().Name()) {
						add(n.Rhs[i])
					}
				}
			}
			return true
		})
		fn, ok := decl.(*ast.FuncDecl)
		if !ok {
			continue
		}
		if fn.Recv != nil && fn.Name.Name == "Name" && fn.Body != nil && len(fn.Body.List) == 1 {
			if ret, ok := fn.Body.List[0].(*ast.ReturnStmt); ok && len(ret.Results) == 1 {
				if name, ok := m.constant(ret.Results[0]); ok {
					add(ret.Results[0])
					if t := namedType(m.info.TypeOf(fn.Recv.List[0].Type)); t != nil {
						m.ruleOf[t.Obj()] = name
					}
				}
			}
		} else if len(found) == 1 {
			m.ruleOf[m.info.Defs[fn.Name]] = found[0]
		}
	}
}

// describe notes the rule that a variable holds when value is its literal.
func (m *moduleReader) describe(id *ast.Ident, value ast.Expr) {
	if u, ok := value.(*ast.UnaryExpr); ok {
		value = u.X
	}
	lit, ok := value.(*ast.CompositeLit)
	if !ok || !ruleTypes.MatchString(typeName(lit.Type)) || m.info.Defs[id] == nil {
		return
	}
	if e := m.nameField(lit); e != nil {
		if name, ok := m.constant(e); ok {
			m.ruleOf[m.info.Defs[id]] = name
		}
	}
}

// nameField returns the value of the field Name or ID in a literal.
func (m *moduleReader) nameField(lit *ast.CompositeLit) ast.Expr {
	isName := func(s string) bool { return s == "Name" || s == "ID" }
	var st *types.Struct
	if named := namedType(m.info.TypeOf(lit)); named != nil {
		st, _ = named.Underlying().(*types.Struct)
	}
	for i, e := range lit.Elts {
		if kv, ok := e.(*ast.KeyValueExpr); ok {
			if key, ok := kv.Key.(*ast.Ident); ok && isName(key.Name) {
				return kv.Value
			}
		} else if st != nil && i < st.NumFields() && isName(st.Field(i).Name()) {
			return e
		}
	}
	return nil
}

// otherFlags are the import paths of packages that define flags in the place of
// flag. Their flags are not read, so the import is an item: a flag that such a
// command has must not count as one that it does not have.
var otherFlags = regexp.MustCompile(`(^|/)(p?flags?|go-flags|cobra|cli|kingpin|kong|go-arg|ff)([./]v\d+)?$`)

// flags finds the calls that define a flag with the package flag, and the
// imports of other such packages.
func (m *moduleReader) flags(f *ast.File) {
	for _, spec := range f.Imports {
		p, err := strconv.Unquote(spec.Path.Value)
		host, _, _ := strings.Cut(p, "/")
		if err == nil && strings.Contains(host, ".") && !m.inModule(p) && otherFlags.MatchString(p) {
			m.add("flag", "("+p+")", spec)
		}
	}
	ast.Inspect(f, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		fn, ok := m.info.Uses[sel.Sel].(*types.Func)
		if !ok || fn.Pkg() == nil || fn.Pkg().Path() != "flag" {
			return true
		}
		// The functions that define a flag, and no others, take a usage.
		name, usage := -1, false
		params := fn.Signature().Params()
		for i := range params.Len() {
			switch params.At(i).Name() {
			case "name":
				name = i
			case "usage":
				usage = true
			}
		}
		if name < 0 || !usage || len(call.Args) != params.Len() {
			return true
		}
		m.found = append(m.found, flagCall{name: m.text(call.Args[name]), analyzer: m.ruleOf[m.flagSetOwner(sel.X)], at: call})
		if name > 0 {
			ast.Inspect(call.Args[0], func(n ast.Node) bool {
				if s, ok := n.(*ast.SelectorExpr); ok {
					if field, ok := m.info.Uses[s.Sel].(*types.Var); ok && field.IsField() {
						m.bound[field] = true
					}
				}
				return true
			})
		}
		return true
	})
}

// flagSetOwner returns the variable a of a.Flags, or nil.
func (m *moduleReader) flagSetOwner(e ast.Expr) types.Object {
	flags, ok := e.(*ast.SelectorExpr)
	if !ok {
		return nil
	}
	switch owner := flags.X.(type) {
	case *ast.Ident:
		return m.info.Uses[owner]
	case *ast.SelectorExpr:
		return m.info.Uses[owner.Sel]
	}
	return nil
}

// settingTypes are the names of the types that hold a linter's settings, and
// optionTypes those of the functional options.
var (
	settingTypes = regexp.MustCompile(`(Config|Configuration|Options?|Settings?)$`)
	optionTypes  = regexp.MustCompile(`Option$`)
)

// options finds the fields of the structs with settings and the functions that
// return an option, in the packages that golyze can import.
func (m *moduleReader) options(f *ast.File) {
	if f.Name.Name == "main" || slices.Contains(strings.Split(m.file(f.Pos()), "/"), "internal") {
		return
	}
	for _, decl := range f.Decls {
		switch decl := decl.(type) {
		case *ast.GenDecl:
			for _, spec := range decl.Specs {
				if spec, ok := spec.(*ast.TypeSpec); ok && spec.Name.IsExported() && settingTypes.MatchString(spec.Name.Name) {
					m.fields(m.info.TypeOf(spec.Name), spec)
				}
			}
		case *ast.FuncDecl:
			fn, ok := m.info.Defs[decl.Name].(*types.Func)
			if !ok || !fn.Exported() || decl.Recv != nil || fn.Signature().Results().Len() != 1 {
				continue
			}
			if t := namedType(fn.Signature().Results().At(0).Type()); t != nil && optionTypes.MatchString(t.Obj().Name()) {
				if _, isStruct := t.Underlying().(*types.Struct); !isStruct {
					m.add("option", decl.Name.Name, decl)
				}
			}
		}
	}
}

// fields adds the fields of t and of the module's structs in it. A field that
// holds such a struct is an item too: with the struct's fields alone, a second
// setting of the same type would not show.
func (m *moduleReader) fields(t types.Type, at ast.Node) {
	switch u := types.Unalias(t).(type) {
	case *types.Pointer:
		m.fields(u.Elem(), at)
	case *types.Slice:
		m.fields(u.Elem(), at)
	case *types.Map:
		m.fields(u.Elem(), at)
	case *types.Named:
		obj := u.Obj()
		if obj.Pkg() == nil || !m.inModule(obj.Pkg().Path()) || m.settings[obj] {
			return
		}
		m.settings[obj] = true
		st, ok := u.Underlying().(*types.Struct)
		if !ok {
			m.fields(u.Underlying(), at)
			return
		}
		for field := range st.Fields() {
			if field.Exported() && !m.bound[field] {
				m.add("option", obj.Name()+"."+field.Name(), at)
				m.fields(field.Type(), at)
			}
		}
	}
}

func (m *moduleReader) inModule(p string) bool {
	return p == m.src.Path || strings.HasPrefix(p, m.src.Path+"/")
}

// paramTypes are the names of the types that describe a setting of a rule.
var paramTypes = regexp.MustCompile(`(Param|Option)$`)

// keys finds the settings that a rule reads from a map by a constant name, and
// the constants of a type for such names, like gosec's GlobalOption.
func (m *moduleReader) keys(f *ast.File) {
	for _, decl := range f.Decls {
		prefix := ""
		if fn, ok := decl.(*ast.FuncDecl); ok {
			rule, ok := m.ruleOf[m.info.Defs[fn.Name]]
			if !ok && fn.Recv != nil {
				if t := namedType(m.info.TypeOf(fn.Recv.List[0].Type)); t != nil {
					rule = m.ruleOf[t.Obj()]
				}
			}
			if rule != "" {
				prefix = rule + "."
			}
		}
		add := func(e ast.Expr) {
			if name, ok := m.constant(e); ok {
				m.add("key", prefix+name, e)
			}
		}
		ast.Inspect(decl, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.ValueSpec:
				for _, id := range n.Names {
					c, ok := m.info.Defs[id].(*types.Const)
					if !ok || c.Val().Kind() != constant.String {
						continue
					}
					if named := namedType(c.Type()); named != nil && optionTypes.MatchString(named.Obj().Name()) {
						m.add("key", constant.StringVal(c.Val()), id)
					}
				}
			case *ast.IndexExpr:
				if t, ok := underlying(m.info.TypeOf(n.X)).(*types.Map); ok && types.Identical(t.Elem().Underlying(), types.NewInterfaceType(nil, nil)) {
					add(n.Index)
				}
			case *ast.CompositeLit:
				t, ok := underlying(m.info.TypeOf(n)).(*types.Map)
				if !ok {
					return true
				}
				if named := namedType(t.Elem()); named == nil || !paramTypes.MatchString(named.Obj().Name()) {
					return true
				}
				for _, e := range n.Elts {
					if kv, ok := e.(*ast.KeyValueExpr); ok {
						add(kv.Key)
					}
				}
			case *ast.CallExpr:
				// revive asks isRuleOption(key, "allowRegex").
				if id, ok := n.Fun.(*ast.Ident); ok && strings.HasPrefix(id.Name, "is") && optionTypes.MatchString(id.Name) {
					for _, arg := range n.Args {
						add(arg)
					}
				}
			}
			return true
		})
	}
}

// namedType returns the named type that t is or points to, or nil.
func namedType(t types.Type) *types.Named {
	if t == nil {
		return nil
	}
	if p, ok := types.Unalias(t).(*types.Pointer); ok {
		t = p.Elem()
	}
	named, _ := types.Unalias(t).(*types.Named)
	return named
}

func underlying(t types.Type) types.Type {
	if t == nil {
		return nil
	}
	return t.Underlying()
}
