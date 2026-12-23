package upstream

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/printer"
	"go/token"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Where golangci-lint has what Golangci reads, from its root.
const (
	golangciConfig     = "pkg/config"
	golangciBuilder    = "pkg/lint/lintersdb/builder_linter.go"
	golangciRegistry   = "pkg/lint/lintersdb"
	golangciPlugins    = "pkg/lint/lintersdb/builder_plugin_"
	golangciWrappers   = "pkg/golinters"
	golangciHelpers    = "pkg/golinters/internal"
	golangciFormatters = "pkg/goformatters"
	// golangciSchema lists the values of settings that the code leaves to the
	// linters. It can lack a linter or a setting, so only values come from it.
	golangciSchema = "jsonschema/golangci.next.jsonschema.json"
)

// Golangci is what a version of golangci-lint offers, without its formatters and
// without the settings of its plugins. ReadGolangci reads it from the code and
// runs none of it.
type Golangci struct {
	Linters map[string]GolangciLinter
	// Settings are those of the linters, by the linter and the keys in its
	// settings: revive.rules[].name is in the entries of a list, and
	// depguard.rules.*.files in those of a map.
	Settings map[string]GolangciSetting

	src  Source
	fset *token.FileSet
	// types are those in pkg/config that Settings has the content of.
	types map[string]bool
}

// GolangciLinter is a linter as golangci-lint declares it.
type GolangciLinter struct {
	// Package is the directory with the code that calls the linter.
	Package string
	// Traits are what the declaration says that a user notices, such as the
	// groups it belongs to and its deprecation, as Go code.
	Traits []string
}

// GolangciSetting is a setting of a linter.
type GolangciSetting struct {
	Type string
	// Default is Go code, or "" for the zero value.
	Default string
	// Values are the only ones it accepts, if golangci-lint lists them.
	Values []string
}

// silentTraits are the methods of a linter's declaration that change neither
// which linters run nor what they find.
var silentTraits = []string{"WithSince", "WithURL", "WithAutoFix", "WithChangeTypes", "WithLoadFiles", "WithLoadForGoAnalysis", "ConsiderSlow"}

// ReadGolangci reads golangci-lint's code at src. It fails when the code no
// longer has the form that it knows, rather than leave something out.
func ReadGolangci(src Source) (*Golangci, error) {
	g := &Golangci{Linters: map[string]GolangciLinter{}, Settings: map[string]GolangciSetting{}, src: src, fset: token.NewFileSet(), types: map[string]bool{}}
	c, err := g.readConfig()
	if err != nil {
		return nil, err
	}
	schema, err := readSchema(filepath.Join(src.Dir, filepath.FromSlash(golangciSchema)))
	if err != nil {
		return nil, err
	}
	tags, err := c.settings(g.Settings, schema)
	if err != nil {
		return nil, fmt.Errorf("the settings of golangci-lint %s: %w", src.Version, err)
	}
	if err := g.readLinters(tags); err != nil {
		return nil, fmt.Errorf("%s of golangci-lint %s: %w", golangciBuilder, src.Version, err)
	}
	return g, nil
}

func (g *Golangci) parse(name string) (*ast.File, error) {
	return parser.ParseFile(g.fset, filepath.Join(g.src.Dir, filepath.FromSlash(name)), nil, parser.SkipObjectResolution)
}

// text prints code without its comments, whatever its layout was.
func (g *Golangci) text(n any) string {
	var b bytes.Buffer
	if err := (&printer.Config{Mode: printer.UseSpaces | printer.TabIndent, Tabwidth: 8}).Fprint(&b, g.fset, n); err != nil {
		return fmt.Sprintf("%T", n)
	}
	return b.String()
}

// line prints code on one line, the same for a list on one line and on several.
func (g *Golangci) line(n any) string {
	var b []byte
	for l := range strings.SplitSeq(g.text(n), "\n") {
		l = strings.Join(strings.Fields(l), " ")
		if l == "" {
			continue
		}
		if len(b) > 0 {
			switch {
			case strings.ContainsAny(l[:1], ")]}"):
				b = bytes.TrimSuffix(b, []byte(","))
			case !strings.ContainsAny(string(b[len(b)-1:]), "([{"):
				b = append(b, ' ')
			}
		}
		b = append(b, l...)
	}
	return string(b)
}

// goFiles lists the Go files of a directory apart from the tests.
func (g *Golangci) goFiles(dir string, deep bool) ([]string, error) {
	var out []string
	root := filepath.Join(g.src.Dir, filepath.FromSlash(dir))
	err := filepath.WalkDir(root, func(name string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if e.IsDir() {
			if name != root && (!deep || e.Name() == "testdata") {
				return fs.SkipDir
			}
			return nil
		}
		if path.Ext(name) == ".go" && !strings.HasSuffix(name, "_test.go") {
			out = append(out, path.Join(dir, filepath.ToSlash(strings.TrimPrefix(name, root))))
		}
		return nil
	})
	return out, err
}

// configCode is the package that golangci-lint reads its configuration into.
type configCode struct {
	g     *Golangci
	types map[string]ast.Expr
	// values are those of the variables and constants, or nil for one without.
	values map[string]ast.Expr
	steps  int // of settingsWalk
}

func (g *Golangci) readConfig() (*configCode, error) {
	files, err := g.goFiles(golangciConfig, false)
	if err != nil {
		return nil, err
	}
	c := &configCode{g: g, types: map[string]ast.Expr{}, values: map[string]ast.Expr{}}
	for _, name := range files {
		f, err := g.parse(name)
		if err != nil {
			return nil, err
		}
		for _, d := range f.Decls {
			d, ok := d.(*ast.GenDecl)
			if !ok {
				continue
			}
			for _, s := range d.Specs {
				switch s := s.(type) {
				case *ast.TypeSpec:
					c.types[s.Name.Name] = s.Type
				case *ast.ValueSpec:
					for i, n := range s.Names {
						var v ast.Expr
						if i < len(s.Values) {
							v = s.Values[i]
						}
						c.values[n.Name] = v
					}
				}
			}
		}
	}
	return c, nil
}

const (
	settingsType = "LintersSettings"
	defaultsVar  = "defaultLintersSettings"
	pluginsTag   = "custom"
	pluginsType  = "CustomLinterSettings"
)

// settings adds the settings of every linter to out, and returns the name of
// the linter that each field of LintersSettings is for.
func (c *configCode) settings(out map[string]GolangciSetting, schema *schemaNode) (map[string]string, error) {
	all, ok := c.types[settingsType].(*ast.StructType)
	defaults, okDefaults := c.values[defaultsVar].(*ast.CompositeLit)
	if !ok || !okDefaults {
		return nil, fmt.Errorf("%s has no struct %s with the defaults %s", golangciConfig, settingsType, defaultsVar)
	}
	values, err := c.fieldsOf(defaults)
	if err != nil {
		return nil, err
	}
	c.g.types[settingsType], c.g.types[pluginsType] = true, true
	linters := schema.step("linters").step("settings")
	tags := map[string]string{}
	for _, f := range all.Fields.List {
		tag, _, err := fieldTag(f)
		if err != nil {
			return nil, err
		}
		if tag == "-" || tag == pluginsTag {
			continue
		}
		if len(f.Names) != 1 || tag == "" {
			return nil, fmt.Errorf("%s has the field %s without the name of a linter", settingsType, c.g.line(f.Type))
		}
		tags[f.Names[0].Name] = tag
		w := settingsWalk{configCode: c, out: out}
		if err := w.walk(tag, f.Type, values[f.Names[0].Name], linters.step(tag)); err != nil {
			return nil, err
		}
	}
	if len(tags) == 0 || len(out) == 0 {
		return nil, fmt.Errorf("%s has no settings", settingsType)
	}
	return tags, nil
}

// maxSteps ends a walk through types that refer to each other in too many ways.
// golangci-lint takes a few hundred steps.
const maxSteps = 20000

type settingsWalk struct {
	*configCode
	out  map[string]GolangciSetting
	open []string // the named types around the current one
}

// walk adds the setting name of type t, or those in it. value is its default,
// or nil.
func (w settingsWalk) walk(name string, t, value ast.Expr, schema *schemaNode) error {
	if w.steps++; w.steps > maxSteps {
		return fmt.Errorf("%s has more settings than can be read", settingsType)
	}
	if p, ok := t.(*ast.StarExpr); ok {
		t = p.X
	}
	if u, ok := value.(*ast.UnaryExpr); ok && u.Op == token.AND {
		value = u.X
	}
	for {
		id, ok := t.(*ast.Ident)
		if !ok || w.types[id.Name] == nil {
			break
		}
		if slices.Contains(w.open, id.Name) {
			w.out[name] = GolangciSetting{Type: id.Name} // its settings are there already
			return nil
		}
		w.open, t = append(slices.Clone(w.open), id.Name), w.types[id.Name]
		w.g.types[id.Name] = true
	}

	leaf := func(kind string) {
		s := GolangciSetting{Type: kind}
		if value != nil && !w.zero(value) {
			s.Default = w.g.line(value) + w.named(value, map[string]bool{})
		}
		w.out[name] = s
	}
	switch t := t.(type) {
	case *ast.StructType:
		return w.fields(name, t, value, schema)
	case *ast.ArrayType:
		if w.structured(t.Elt) {
			leaf("list")
			return w.walk(name+"[]", t.Elt, nil, schema.step("[]"))
		}
	case *ast.MapType:
		if w.structured(t.Value) {
			leaf("map")
			return w.walk(name+".*", t.Value, nil, schema.step("*"))
		}
	}
	leaf(w.g.line(t))
	s := w.out[name]
	s.Values = schema.values()
	w.out[name] = s
	return nil
}

// named says what the names of the package in a default stand for, which
// can change without the default.
func (c *configCode) named(value ast.Expr, seen map[string]bool) string {
	var out strings.Builder
	ast.Inspect(value, func(n ast.Node) bool {
		id, ok := n.(*ast.Ident)
		if !ok {
			return true
		}
		if is, ok := c.values[id.Name]; ok && !seen[id.Name] {
			seen[id.Name] = true
			if is == nil {
				fmt.Fprintf(&out, " (%s, without a value of its own)", id.Name)
			} else {
				fmt.Fprintf(&out, " (%s = %s)", id.Name, c.g.line(is))
				out.WriteString(c.named(is, seen))
			}
		}
		return true
	})
	return out.String()
}

// structured reports whether a type has settings of its own in it.
func (w settingsWalk) structured(t ast.Expr) bool {
	open := slices.Clone(w.open)
	for {
		switch x := t.(type) {
		case *ast.StarExpr:
			t = x.X
		case *ast.ArrayType:
			t = x.Elt
		case *ast.MapType:
			t = x.Value
		case *ast.StructType:
			return true
		case *ast.Ident:
			if w.types[x.Name] == nil || slices.Contains(open, x.Name) {
				return false
			}
			open, t = append(open, x.Name), w.types[x.Name]
		default:
			return false
		}
	}
}

func (w settingsWalk) fields(name string, t *ast.StructType, value ast.Expr, schema *schemaNode) error {
	values, err := w.fieldsOf(value)
	if err != nil {
		return fmt.Errorf("the defaults of %s: %w", name, err)
	}
	for _, f := range t.Fields.List {
		tag, squash, err := fieldTag(f)
		if err != nil {
			return err
		}
		names := []string{embedded(f.Type)}
		if len(f.Names) > 0 {
			names = nil
			for _, n := range f.Names {
				names = append(names, n.Name)
			}
		}
		for _, field := range names {
			// mapstructure takes the name of a field without a tag, in any case.
			key := cmp.Or(tag, strings.ToLower(field))
			switch {
			case squash: // also of a type that is not exported
				err = w.walk(name, f.Type, values[field], schema)
			case key == "-", !ast.IsExported(field):
			default:
				err = w.walk(name+"."+key, f.Type, values[field], schema.step(key))
			}
			if err != nil {
				return err
			}
		}
	}
	return nil
}

func embedded(t ast.Expr) string {
	switch t := t.(type) {
	case *ast.StarExpr:
		return embedded(t.X)
	case *ast.SelectorExpr:
		return t.Sel.Name
	case *ast.Ident:
		return t.Name
	}
	return ""
}

// settingKey is the form of a key in the configuration. Keys go into the names
// of the exceptions, which an issue shows as YAML to copy.
var settingKey = regexp.MustCompile(`^[A-Za-z0-9_-]{1,100}$`)

func fieldTag(f *ast.Field) (name string, squash bool, err error) {
	if f.Tag == nil {
		return "", false, nil
	}
	tag, err := strconv.Unquote(f.Tag.Value)
	if err != nil {
		return "", false, fmt.Errorf("the tag %s: %w", f.Tag.Value, err)
	}
	name, options, _ := strings.Cut(reflect.StructTag(tag).Get("mapstructure"), ",")
	if name != "" && !settingKey.MatchString(name) {
		return "", false, fmt.Errorf("the tag %q has no name of a setting", tag)
	}
	return name, slices.Contains(strings.Split(options, ","), "squash"), nil
}

// fieldsOf returns the values in the literal of a struct, by field.
func (c *configCode) fieldsOf(value ast.Expr) (map[string]ast.Expr, error) {
	if value == nil {
		return nil, nil
	}
	lit, ok := value.(*ast.CompositeLit)
	if !ok {
		return nil, fmt.Errorf("%s is not a literal", c.g.line(value))
	}
	out := map[string]ast.Expr{}
	for _, e := range lit.Elts {
		kv, ok := e.(*ast.KeyValueExpr)
		if !ok {
			return nil, fmt.Errorf("%s has a value without its field", c.g.line(lit.Type))
		}
		out[c.g.line(kv.Key)] = kv.Value
	}
	return out, nil
}

// zero reports whether a default is the same as none.
func (c *configCode) zero(value ast.Expr) bool {
	switch v := value.(type) {
	case *ast.CompositeLit:
		return len(v.Elts) == 0
	case *ast.Ident, *ast.BasicLit:
		return slices.Contains([]string{"false", "nil", "0", `""`, "``"}, c.g.line(v))
	}
	return false
}

// readLinters reads the list of linters. tags are the linters' names by the
// fields with their settings, see configCode.settings.
func (g *Golangci) readLinters(tags map[string]string) error {
	f, err := g.parse(golangciBuilder)
	if err != nil {
		return err
	}
	formatters := map[string]bool{}
	entries, err := os.ReadDir(filepath.Join(g.src.Dir, filepath.FromSlash(golangciFormatters)))
	if err != nil {
		return err
	}
	for _, e := range entries {
		formatters[e.Name()] = e.IsDir()
	}

	var errs []error
	for _, list := range g.linterLists(f) {
		for _, e := range list.Elts {
			name, l, internal, err := g.linter(e, tags)
			switch {
			case err != nil:
				errs = append(errs, err)
			case internal || formatters[name]:
			case g.Linters[name].Package != "":
				errs = append(errs, fmt.Errorf("two linters seem to be named %s", name))
			default:
				g.Linters[name] = l
			}
		}
	}
	if len(g.Linters) == 0 {
		errs = append(errs, errors.New("it lists no linters"))
	}
	return errors.Join(errs...)
}

// linterLists returns the lists of linters in LinterBuilder.Build.
func (g *Golangci) linterLists(f *ast.File) []*ast.CompositeLit {
	var out []*ast.CompositeLit
	for _, d := range f.Decls {
		d, ok := d.(*ast.FuncDecl)
		if !ok || d.Name.Name != "Build" || d.Body == nil {
			continue
		}
		ast.Inspect(d.Body, func(n ast.Node) bool {
			list, ok := n.(*ast.CompositeLit)
			if ok && list.Type != nil && g.line(list.Type) == "[]*linter.Config" {
				out = append(out, list)
				return false
			}
			return true
		})
	}
	return out
}

// linter reads linter.NewConfig(<package>.New(...)).With...(...).
func (g *Golangci) linter(e ast.Expr, tags map[string]string) (name string, l GolangciLinter, internal bool, err error) {
	unknown := fmt.Errorf("cannot tell which linter %s is", g.line(e))
	base, ok := e.(*ast.CallExpr)
	if !ok {
		return "", l, false, unknown
	}
	for {
		sel, ok := base.Fun.(*ast.SelectorExpr)
		if !ok {
			return "", l, false, unknown
		}
		inner, ok := sel.X.(*ast.CallExpr)
		if !ok {
			if g.line(sel) != "linter.NewConfig" {
				return "", l, false, unknown
			}
			break
		}
		internal = internal || sel.Sel.Name == "WithInternal"
		if !slices.Contains(silentTraits, sel.Sel.Name) {
			var args []string
			for _, a := range base.Args {
				args = append(args, g.line(a))
			}
			l.Traits = append(l.Traits, fmt.Sprintf("%s(%s)", sel.Sel.Name, strings.Join(args, ", ")))
		}
		base = inner
	}
	if len(base.Args) != 1 {
		return "", l, false, unknown
	}
	create, ok := base.Args[0].(*ast.CallExpr)
	if !ok {
		return "", l, false, unknown
	}
	sel, ok := create.Fun.(*ast.SelectorExpr)
	if !ok {
		return "", l, false, unknown
	}
	// Two linters can be in one package, and then their settings tell them apart.
	pkg, ok := sel.X.(*ast.Ident)
	if !ok {
		return "", l, false, unknown
	}
	name = pkg.Name
	l.Package = path.Join(golangciWrappers, name)
	const settings = "&cfg.Linters.Settings."
	for _, a := range create.Args {
		if field, ok := strings.CutPrefix(g.line(a), settings); ok && tags[field] != "" {
			name = tags[field]
		}
	}
	slices.Sort(l.Traits)
	return name, l, internal, nil
}

// held reports whether Golangci has the content of a declaration in pkg/config, or
// leaves it out as a part of the plugins.
func (g *Golangci) held(name, decl string) bool {
	if path.Dir(name) != golangciConfig {
		return false
	}
	t, isType := strings.CutPrefix(decl, "type ")
	return decl == "var "+defaultsVar || isType && g.types[t] || strings.HasPrefix(decl, "func (*"+pluginsType+") ")
}

// decls returns the code of a file by declaration, without the comments, the
// imports and what Golangci holds. It returns nil when there is no such file.
func (g *Golangci) decls(name string) (map[string]string, error) {
	f, err := g.parse(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	if name == golangciBuilder { // Golangci.Linters has them
		for _, list := range g.linterLists(f) {
			list.Elts = nil
		}
	}
	out := map[string]string{}
	add := func(key string, n ast.Node) {
		if g.held(name, key) {
			return
		}
		unique := key
		for i := 2; out[unique] != ""; i++ { // func init, var _
			unique = fmt.Sprintf("%s (%d)", key, i)
		}
		out[unique] = g.text(n)
	}
	for _, d := range f.Decls {
		switch d := d.(type) {
		case *ast.FuncDecl:
			key := "func " + d.Name.Name
			if d.Recv != nil && len(d.Recv.List) == 1 {
				key = fmt.Sprintf("func (%s) %s", g.line(d.Recv.List[0].Type), d.Name.Name)
			}
			add(key, d)
		case *ast.GenDecl:
			if d.Tok == token.IMPORT {
				continue
			}
			// The value of a constant can depend on those before it.
			if d.Tok == token.CONST {
				add("const "+d.Specs[0].(*ast.ValueSpec).Names[0].Name, d)
				continue
			}
			for _, s := range d.Specs {
				one := *d
				one.Specs, one.Lparen = []ast.Spec{s}, token.NoPos
				switch s := s.(type) {
				case *ast.TypeSpec:
					add("type "+s.Name.Name, &one)
				case *ast.ValueSpec:
					add("var "+s.Names[0].Name, &one)
				}
			}
		}
	}
	return out, nil
}

// linterNames is where the schema lists the linters. A setting that takes one
// changes with every new linter, which Golangci.Linters has.
const linterNames = "#/definitions/linter-names"

// schemaNode is a part of the JSON schema. nil has nothing in it.
type schemaNode struct {
	root map[string]any
	node map[string]any
}

func readSchema(name string) (*schemaNode, error) {
	data, err := os.ReadFile(name)
	if err != nil {
		return nil, err
	}
	var root map[string]any
	if err := json.Unmarshal(data, &root); err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	return &schemaNode{root, root}, nil
}

// all are the node, what it refers to, and its alternatives.
func (s *schemaNode) all() []map[string]any {
	if s == nil {
		return nil
	}
	var out []map[string]any
	seen := map[string]bool{}
	var add func(n map[string]any)
	add = func(n map[string]any) {
		out = append(out, n)
		if ref, ok := n["$ref"].(string); ok && !seen[ref] && ref != linterNames {
			seen[ref] = true
			var to any = s.root
			for part := range strings.SplitSeq(strings.TrimPrefix(ref, "#/"), "/") {
				m, _ := to.(map[string]any)
				to = m[part]
			}
			if m, ok := to.(map[string]any); ok {
				add(m)
			}
		}
		for _, key := range []string{"anyOf", "oneOf", "allOf"} {
			list, _ := n[key].([]any)
			for _, x := range list {
				if m, ok := x.(map[string]any); ok {
					add(m)
				}
			}
		}
	}
	add(s.node)
	return out
}

// step goes to the setting key, to the entries of a list with [], or to those
// of a map with *.
func (s *schemaNode) step(key string) *schemaNode {
	for _, n := range s.all() {
		var next any
		switch key {
		case "[]":
			next = n["items"]
		case "*":
			next = n["additionalProperties"]
			patterns, _ := n["patternProperties"].(map[string]any)
			for _, p := range slices.Sorted(maps.Keys(patterns)) {
				next = patterns[p]
			}
		default:
			properties, _ := n["properties"].(map[string]any)
			next = properties[key]
		}
		if m, ok := next.(map[string]any); ok {
			return &schemaNode{s.root, m}
		}
	}
	return nil
}

// values are what a setting, or an entry of its lists and maps, can be.
func (s *schemaNode) values() []string {
	set := map[string]bool{}
	var add func(s *schemaNode, depth int)
	add = func(s *schemaNode, depth int) {
		for _, n := range s.all() {
			list, _ := n["enum"].([]any)
			if v, ok := n["const"]; ok {
				list = append(slices.Clone(list), v)
			}
			for _, v := range list {
				set[fmt.Sprint(v)] = true
			}
		}
		if depth > 0 && s != nil {
			add(s.step("[]"), depth-1)
			add(s.step("*"), depth-1)
		}
	}
	add(s, 3)
	return slices.Sorted(maps.Keys(set))
}
