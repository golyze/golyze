package pattern

import (
	"cmp"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"unicode"

	"gopkg.in/yaml.v3"

	"github.com/golyze/golyze/internal/third_party/xtools/stdsymbols"
)

// A rule with a wrong name in object matches nothing, which looks like a clean
// result. Mistyped is what stops golyze run on one, and Objects what golyze
// rule test says, which can ask the installed Go and the directory: a run
// must not depend on those, or a rule that is right for one user stops
// another's.

// Mistyped returns why a name of object is a mistyping of one in the standard
// library, or "". Only the name and golyze's table of the library's API decide.
func Mistyped(name string) string {
	if strings.HasPrefix(name, "(") {
		return ""
	}
	importPath, member, ok := strings.CutLast(name, ".")
	if !ok {
		return ""
	}
	names := stdsymbols.Exports(importPath)
	// Each platform has names of its own in syscall, and the table only those
	// of some.
	if _, has := names[member]; has || names == nil || importPath == "syscall" || !ast.IsExported(member) {
		return ""
	}
	var like []string
	for _, n := range slices.Sorted(maps.Keys(names)) {
		if names[n] && mistyping(member, n) {
			like = append(like, importPath+"."+n)
		}
	}
	if len(like) == 0 {
		return ""
	}
	return fmt.Sprintf("package %s has no %s%s", importPath, member, didYouMean(like))
}

// mistyping reports whether written is name with a slip of the hand: the case
// of letters, two letters swapped, or a small letter left out or doubled. Not
// any edit: a release adds names one letter from older ones, such as Uint
// beside Int and AndInt32 beside AddInt32.
func mistyping(written, name string) bool {
	switch len(name) - len(written) {
	case 0:
		if strings.EqualFold(written, name) {
			return written != name
		}
		i := 0
		for written[i] == name[i] {
			i++
		}
		return i+1 < len(name) && written[i] == name[i+1] && written[i+1] == name[i] && written[i+2:] == name[i+2:]
	case 1:
		for i := 1; i < len(name); i++ {
			if unicode.IsLower(rune(name[i])) && name[:i]+name[i+1:] == written {
				return true
			}
		}
	case -1:
		for i := 1; i < len(written); i++ {
			if unicode.IsLower(rune(written[i])) && written[i] == written[i-1] && written[:i]+written[i+1:] == name {
				return true
			}
		}
	}
	return false
}

// Objects tells golyze rule test which names in object can refer to nothing.
type Objects struct {
	// goroot returns the directory of the installed Go.
	goroot func() string
	// build returns the paths of the packages of the build outside the
	// standard library.
	build func() map[string]bool
	// module reports whether the repository has a module whose path starts
	// with the element.
	module func(element string) bool
}

// NewObjects returns Objects that asks the go command where the installed Go
// is.
func NewObjects(build func() map[string]bool, module func(string) bool) *Objects {
	goroot := sync.OnceValue(func() string { return cmp.Or(goEnv("GOROOT"), GOROOT()) })
	return &Objects{goroot, build, module}
}

// Verdict is what is wrong with a name. The zero Verdict is that nothing is.
type Verdict struct {
	// Wrong fails golyze rule test.
	Wrong string
	// Doubt is only mentioned.
	Doubt string
}

func doubtf(format string, args ...any) Verdict {
	return Verdict{Doubt: fmt.Sprintf(format, args...)}
}

func didYouMean(names []string) string {
	if len(names) == 0 {
		return ""
	}
	return "; did you mean " + strings.Join(names[:min(len(names), 3)], " or ") + "?"
}

// Check judges a name of object.in, written as qualified writes objects.
func (o *Objects) Check(name string) Verdict {
	if recv, ok := strings.CutPrefix(name, "("); ok {
		return o.method(recv)
	}
	importPath, member, ok := strings.CutLast(name, ".")
	switch {
	case !ok:
		if types.Universe.Lookup(name) != nil || name == "Error" {
			return Verdict{}
		}
		return doubtf("it has no import path, and no predeclared name is %s", name)
	case importPath == "builtin":
		return doubtf("a predeclared name has no package")
	case stdsymbols.Exports(importPath) != nil:
		return o.standard(importPath, member)
	case o.build()[importPath]:
		return Verdict{}
	}
	// net/http.Client.Do, or http.Client.Do: a method without parentheses.
	if recv, typ, ok := strings.CutLast(importPath, "."); ok && !strings.Contains(typ, "/") {
		for _, pkg := range append([]string{recv}, PackagesCalled(recv)...) {
			if _, has := stdsymbols.Exports(pkg)["("+typ+")."+member]; has {
				return doubtf("a method is written with parentheses%s", didYouMean([]string{"(" + pkg + "." + typ + ")." + member}))
			}
		}
	}
	var like []string
	for _, pkg := range PackagesCalled(importPath) {
		if stdsymbols.Exports(pkg)[member] {
			like = append(like, pkg+"."+member)
		}
	}
	if len(like) == 0 {
		return o.absent(importPath)
	}
	v := fmt.Sprintf("there is no package %s%s", importPath, didYouMean(like))
	if first, _, _ := strings.Cut(importPath, "/"); o.module(first) {
		return Verdict{Doubt: v}
	}
	return Verdict{Wrong: v}
}

// standard judges a name of a package of the standard library.
func (o *Objects) standard(importPath, member string) Verdict {
	// golyze run stops on it too.
	if wrong := Mistyped(importPath + "." + member); wrong != "" {
		if has, _ := o.installed(importPath, member); has {
			return Verdict{}
		}
		return Verdict{Wrong: wrong}
	}
	names := stdsymbols.Exports(importPath)
	if _, has := names[member]; has || !ast.IsExported(member) {
		return Verdict{}
	}
	var methods []string
	for _, n := range slices.Sorted(maps.Keys(names)) {
		if typ, ok := strings.CutSuffix(n, ")."+member); ok {
			methods = append(methods, "("+importPath+"."+typ[1:]+")."+member)
		}
	}
	has, read := o.installed(importPath, member)
	if has && len(methods) == 0 {
		return Verdict{}
	}
	v := fmt.Sprintf("package %s has no %s%s", importPath, member, didYouMean(methods))
	// A method's name can also be that of a field that the table lacks.
	if len(methods) > 0 || !read || importPath == "syscall" {
		return Verdict{Doubt: v}
	}
	return Verdict{Wrong: v}
}

// installed reports whether the source of the installed Go declares member,
// at package level or as a field or method, and false as read when a file of
// the package cannot be read, as one of a later release than golyze's can.
// Syntax only, without build constraints: a type check would leave out the
// files of other platforms and of releases later than golyze's.
func (o *Objects) installed(importPath, member string) (has, read bool) {
	dir := filepath.Join(o.goroot(), "src", filepath.FromSlash(importPath))
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false, false
	}
	read = true
	found := func(names ...*ast.Ident) {
		has = has || slices.ContainsFunc(names, func(n *ast.Ident) bool { return n.Name == member })
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		f, err := parser.ParseFile(token.NewFileSet(), filepath.Join(dir, e.Name()), nil, parser.SkipObjectResolution)
		if err != nil {
			read = false
			continue
		}
		ast.Inspect(f, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.FuncDecl:
				found(n.Name)
			case *ast.ValueSpec:
				found(n.Names...)
			case *ast.TypeSpec:
				found(n.Name)
			case *ast.Field:
				found(n.Names...)
			}
			return !has
		})
	}
	return has, read
}

// method mentions a method that golyze knows to be written otherwise, or
// whose package is not in the build. What a type has depends on what it
// embeds and on the release, so none is an error.
func (o *Objects) method(written string) Verdict {
	recv, method, ok := strings.CutLast(written, ").")
	if !ok {
		return doubtf("a method is written (path.Type).Method")
	}
	if ptr, ok := strings.CutPrefix(recv, "*"); ok {
		return doubtf("a receiver is written without *%s", didYouMean([]string{"(" + ptr + ")." + method}))
	}
	importPath, typ, ok := strings.CutLast(recv, ".")
	if !ok {
		return doubtf("the receiver %s has no import path", recv)
	}
	if names := stdsymbols.Exports(importPath); names != nil {
		if _, has := names["("+typ+")."+method]; !has && names[typ] && ast.IsExported(method) {
			return doubtf("golyze knows no method %s of %s", method, recv)
		}
		return Verdict{}
	}
	if o.build()[importPath] {
		return Verdict{}
	}
	var like []string
	for _, pkg := range PackagesCalled(importPath) {
		if _, has := stdsymbols.Exports(pkg)["("+typ+")."+method]; has {
			like = append(like, "("+pkg+"."+typ+")."+method)
		}
	}
	if len(like) > 0 {
		return doubtf("there is no package %s%s", importPath, didYouMean(like))
	}
	return o.absent(importPath)
}

func (o *Objects) absent(importPath string) Verdict {
	return doubtf("no package %s is in the build%s", importPath, didYouMean(PackagesCalled(importPath)))
}

// PackagesCalled lists the standard library packages that someone can mean by
// writing short for an import path: those whose path ends with it, and those
// that have it as their name.
func PackagesCalled(short string) []string {
	// A module path starts with a domain.
	if strings.Contains(short, ".") {
		return nil
	}
	var out []string
	for _, pkg := range stdsymbols.All() {
		name := path.Base(pkg)
		if isMajorVersion(name) {
			name = path.Base(path.Dir(pkg))
		}
		if strings.HasSuffix(pkg, "/"+short) || pkg != short && name == short {
			out = append(out, pkg)
		}
	}
	return out
}

// Named is a name in object, and where the rule file has it.
type Named struct {
	Line int
	Name string
}

// Names lists the names of object in the rule file, the defaults of the
// options that it refers to among them.
func (r *Rule) Names() []Named {
	var doc yaml.Node
	if err := yaml.Unmarshal(r.Content, &doc); err != nil || len(doc.Content) == 0 {
		return nil
	}
	var f struct {
		Where   map[string]yaml.Node `yaml:"where"`
		Options map[string]struct {
			Default yaml.Node `yaml:"default"`
		} `yaml:"options"`
	}
	if err := doc.Decode(&f); err != nil {
		return nil
	}
	var out []Named
	list := func(n *yaml.Node) {
		for n.Kind == yaml.AliasNode {
			n = n.Alias
		}
		for _, e := range n.Content {
			var name string
			if e.Decode(&name) == nil {
				out = append(out, Named{e.Line, name})
			}
		}
	}
	var walk func(cond *yaml.Node)
	walk = func(cond *yaml.Node) {
		var c struct {
			Object struct {
				In yaml.Node `yaml:"in"`
			} `yaml:"object"`
			Not yaml.Node `yaml:"not"`
		}
		if cond.Decode(&c) != nil {
			return
		}
		list(&c.Object.In)
		if !c.Not.IsZero() {
			walk(&c.Not)
		}
	}
	for _, mv := range slices.Sorted(maps.Keys(f.Where)) {
		node := f.Where[mv]
		walk(&node)
	}
	for _, name := range r.ObjectOptions() {
		node := f.Options[name].Default
		list(&node)
	}
	slices.SortStableFunc(out, func(a, b Named) int { return a.Line - b.Line })
	return out
}

// ObjectOptions lists the options whose values are names of object.
func (r *Rule) ObjectOptions() []string {
	var out []string
	var walk func(c Cond)
	walk = func(c Cond) {
		if c.Object != nil {
			if in, ok := c.Object.In.(string); ok {
				out = append(out, strings.TrimPrefix(in, optionPrefix))
			}
		}
		if c.Not != nil {
			walk(*c.Not)
		}
	}
	for _, c := range r.Where {
		walk(c)
	}
	slices.Sort(out)
	return slices.Compact(out)
}
