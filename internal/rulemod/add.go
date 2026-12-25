package rulemod

import (
	"errors"
	"fmt"
	"go/ast"
	"go/format"
	"go/token"
	"go/types"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"golang.org/x/mod/module"
	"golang.org/x/tools/go/packages"
)

// Module is a rule module to change, which need not exist.
type Module struct {
	Dir string
	// Path is what a new module is named.
	Path string
	// Tools is the version of golang.org/x/tools that a new module requires at
	// least; empty for the newest.
	Tools string
	// Shown is how messages name Dir.
	Shown string
}

// Added is a change that adds a published analyzer.
type Added struct {
	Change *Change
	// File has the list of analyzers, and Expr is the new element.
	File, Expr string
	Version    string
	// Name of the analyzer, or empty when its source does not show it.
	Name string
}

// ByHandError says that an analyzer cannot be added without a decision, and
// what to write.
type ByHandError struct {
	Reason string
	Steps  string
}

func (e *ByHandError) Error() string { return e.Reason }

// Add adds the analyzer of a published package, written as in go get, with
// a version or without. It downloads the package and does not run it.
func Add(m Module, query string) (added *Added, err error) {
	pkgPath, version, _ := strings.Cut(query, "@")
	host, _, _ := strings.Cut(pkgPath, "/")
	if err := module.CheckImportPath(pkgPath); err != nil || !strings.Contains(host, ".") {
		return nil, fmt.Errorf("%q is not the import path of a published package, such as github.com/kisielk/errcheck/errcheck", pkgPath)
	}
	if version == "none" {
		return nil, fmt.Errorf("%q removes a module: run `go get %s` in %s", query, query, m.Shown)
	}
	src, err := readSource(m.Dir)
	var list *listError
	if err != nil && !errors.As(err, &list) {
		return nil, err
	}
	d, err := open(m.Dir, m.Path, m.Tools)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, d.close()) }()
	if err := d.get(query); err != nil {
		return nil, err
	}
	pkgs, err := d.load("mod", pkgPath)
	if err != nil {
		return nil, err
	}
	p := pkgs[pkgPath]
	if p == nil {
		return nil, fmt.Errorf("the go command lists no package %s", pkgPath)
	}
	chosen, err := choose(p, src, m)
	if err != nil {
		return nil, err
	}
	if list != nil {
		return nil, &ByHandError{Reason: list.Error(), Steps: byHand(p, []offer{chosen}, src, m)}
	}
	name := src.nameOf(pkgPath, p.Name)
	expr := chosen.expr(p.Types, func(*types.Package) string { return name })
	if src.imported(pkgPath, p.Name) != "" {
		if src.lists(expr) {
			return nil, fmt.Errorf("%s already has %s; run `go get %s` in %s to change its version", src.file, expr, query, m.Shown)
		}
		pkgPath = ""
	}
	content, err := src.add(expr, pkgPath, name)
	if err != nil {
		return nil, err
	}
	if err := d.put(src.file, content); err != nil {
		return nil, err
	}
	change, err := d.finish(src)
	if err != nil {
		return nil, err
	}
	added = &Added{Change: change, File: src.file, Expr: expr}
	if p.Module != nil {
		added.Version = p.Module.Version
	}
	if found := analyzerNames(pkgs, p, chosen); len(found) == 1 {
		added.Name = found[0]
	}
	return added, nil
}

// nameOf is the name for a package in the file with Analyzers.
func (s *source) nameOf(pkgPath, pkgName string) string {
	if s.syntax != nil {
		if name := s.imported(pkgPath, pkgName); name != "" {
			return name
		}
	}
	return s.freeName(pkgName)
}

// finish completes the module, and checks that its package builds with the
// change.
func (d *draft) finish(src *source) (*Change, error) {
	change, err := d.tidy()
	if err != nil {
		return nil, err
	}
	if src.exists {
		change.before[src.file] = src.content
	}
	pkgs, err := d.load("readonly", ".")
	if err != nil {
		return nil, err
	}
	for _, p := range pkgs {
		if err := brokenError(p); err != nil {
			return nil, fmt.Errorf("the rule module does not build with it:\n%w", err)
		}
	}
	return change, nil
}

// choose returns the analyzer that a package has for Analyzers, or an error
// with what the package has instead.
func choose(p *packages.Package, src *source, m Module) (offer, error) {
	if p.Name == "main" || p.Types == nil || len(p.GoFiles) == 0 {
		return offer{}, noAnalyzer(p)
	}
	if err := brokenError(p); err != nil {
		return offer{}, fmt.Errorf("%s does not build:\n%w", p.PkgPath, err)
	}
	all := offers(p.Types)
	if len(all) == 0 {
		return offer{}, noAnalyzer(p)
	}
	if one, ok := theOne(all); ok {
		return one, nil
	}
	ready := 0
	var decls strings.Builder
	var usable []offer
	for _, o := range all {
		if o.usable && o.expr(p.Types, (*types.Package).Name) != "" {
			usable = append(usable, o)
		}
		fmt.Fprintf(&decls, "\n  %s", o.decl)
		if o.ready {
			ready++
		}
	}
	reason := fmt.Sprintf("%s has no analyzer that works without arguments. It has:%s", p.PkgPath, decls.String())
	if ready > 1 {
		reason = fmt.Sprintf("%s has more than one analyzer:%s", p.PkgPath, decls.String())
	}
	if len(usable) == 0 {
		return offer{}, errors.New(reason)
	}
	return offer{}, &ByHandError{Reason: reason, Steps: byHand(p, usable, src, m)}
}

// noAnalyzer names the packages of the same module that have one: the path
// people know is often that of a program next to the analyzer.
func noAnalyzer(p *packages.Package) error {
	reason := p.PkgPath + " has no exported go/analysis analyzer"
	if p.Name == "main" {
		reason = p.PkgPath + " is a program, not a package with an analyzer"
	}
	if p.Module == nil || p.Module.Dir == "" {
		return errors.New(reason)
	}
	others := packagesWithAnalyzers(p.Module.Path, p.Module.Dir)
	if len(others) == 0 {
		return fmt.Errorf("%s, and neither has another package of %s", reason, p.Module.Path)
	}
	const limit = 10
	more := ""
	if n := len(others) - limit; n > 0 {
		others, more = others[:limit], fmt.Sprintf("\n  and %d more", n)
	}
	return fmt.Errorf("%s. These of the module %s have:\n  %s%s", reason, p.Module.Path, strings.Join(others, "\n  "), more)
}

// mustFunc is what the steps by hand add for an analyzer that comes with an
// error, and mustType its type.
const (
	mustType = "func(a *analysis.Analyzer, err error) *analysis.Analyzer"
	mustFunc = "(a *analysis.Analyzer, err error) *analysis.Analyzer {\n\tif err != nil {\n\t\tpanic(err)\n\t}\n\treturn a\n}\n"
)

// byHand says how to add one of the analyzers to the package src.
func byHand(p *packages.Package, all []offer, src *source, m Module) string {
	var b, elements strings.Builder
	names := map[string]string{} // of the packages, by their paths
	var specs []string
	qualify := func(pkg *types.Package) string {
		if name := names[pkg.Path()]; name != "" {
			return name
		}
		name := src.nameOf(pkg.Path(), pkg.Name())
		names[pkg.Path()] = name
		if src.syntax == nil || src.imported(pkg.Path(), pkg.Name()) == "" {
			src.declared[name] = true
			spec := strconv.Quote(pkg.Path())
			if name != pkg.Name() {
				spec = name + " " + spec
			}
			specs = append(specs, spec)
		}
		return name
	}
	must, mustName := "", "must"
	if !src.must {
		mustName = src.freeName("must")
	}
	for _, o := range all {
		element := o.expr(p.Types, qualify)
		if o.fails {
			element = mustName + "(" + element + ")"
			if !src.must {
				must = "\nfunc " + mustName + mustFunc
			}
		}
		fmt.Fprintf(&elements, "\t%s,\n", element)
	}
	query := p.PkgPath
	if p.Module != nil && p.Module.Version != "" {
		query += "@" + p.Module.Version
	}
	init := ""
	slices.Sort(specs)
	if src.exists || src.syntax == nil {
		fmt.Fprintf(&b, "in the package in %s, ", m.Shown)
		if len(specs) > 0 {
			fmt.Fprintf(&b, "import %s, and ", strings.Join(specs, " and "))
		}
		fmt.Fprintf(&b, "add to Analyzers what you want of\n%s", elements.String())
		if must != "" {
			fmt.Fprintf(&b, "with this function for an error:\n%s\n", must)
		}
	} else {
		var file strings.Builder
		file.WriteString("package rules\n\nimport (\n")
		for _, spec := range append(specs, strconv.Quote(analysisPath)) {
			fmt.Fprintf(&file, "%s\n", spec)
		}
		fmt.Fprintf(&file, ")\n\nvar Analyzers = []*analysis.Analyzer{\n%s}\n%s", elements.String(), must)
		text := file.String()
		if formatted, err := format.Source([]byte(text)); err == nil {
			text = string(formatted)
		}
		fmt.Fprintf(&b, "write %s, with what you want of these in Analyzers:\n\n%s\n", filepath.Join(m.Shown, RulesFile), text)
		init = "`go mod init " + m.Path + "`, "
	}
	fmt.Fprintf(&b, "Then run %s`go get %s` and `go mod tidy` in %s.", init, query, m.Shown)
	return b.String()
}

func analyzerNames(pkgs loaded, p *packages.Package, o offer) []string {
	return (&names{pkgs: pkgs, seen: seenObjects{}}).object(p.Types.Scope().Lookup(o.name))
}

// Names returns the names of the rules that the modules in dirs have, as far
// as their source shows them.
func Names(dirs []string) ([]string, error) {
	var out []string
	for _, dir := range dirs {
		pkgs, err := loadPackages(dir, []string{"-mod=readonly"}, nil, []string{"."})
		if err != nil {
			return nil, err
		}
		for _, p := range pkgs {
			if err := brokenError(p); err != nil {
				return nil, fmt.Errorf("the Go rules in %s do not build:\n%w", dir, err)
			}
			list := listOf(p)
			if list == nil {
				continue
			}
			// The packages of the elements have the names.
			var imports []string
			ast.Inspect(list, func(n ast.Node) bool {
				if id, ok := n.(*ast.Ident); ok {
					if obj := p.TypesInfo.Uses[id]; obj != nil && obj.Pkg() != nil && obj.Pkg() != p.Types {
						imports = append(imports, obj.Pkg().Path())
					}
				}
				return true
			})
			if len(imports) > 0 {
				more, err := loadPackages(dir, []string{"-mod=readonly"}, nil, imports)
				if err != nil {
					return nil, err
				}
				for path, q := range more {
					if pkgs[path] == nil {
						pkgs[path] = q
					}
				}
			}
			out = append(out, (&names{pkgs: pkgs, seen: seenObjects{}}).of(p, list)...)
			break
		}
	}
	return out, nil
}

// listOf returns the initial value of Analyzers.
func listOf(p *packages.Package) ast.Expr {
	for _, f := range p.Syntax {
		for _, decl := range f.Decls {
			d, ok := decl.(*ast.GenDecl)
			if !ok || d.Tok != token.VAR {
				continue
			}
			for _, spec := range d.Specs {
				v := spec.(*ast.ValueSpec)
				for i, id := range v.Names {
					if id.Name == "Analyzers" && len(v.Values) == len(v.Names) {
						return v.Values[i]
					}
				}
			}
		}
	}
	return nil
}

// Created is a change that adds a rule to write.
type Created struct {
	Change *Change
	// Rule and Test are the files to edit, and Data has the test's examples.
	Rule, Test, Data string
}

// ErrTaken says that something of the module has the name of a new rule.
type ErrTaken struct{ What string }

func (e *ErrTaken) Error() string { return e.What + " already exists" }

// New adds a rule of the repository's own. It works as it is, and has a test.
func New(m Module, name string) (created *Created, err error) {
	src, err := readSource(m.Dir)
	if _, ok := errors.AsType[*listError](err); ok {
		return nil, fmt.Errorf("cannot add a rule: %w", err)
	}
	if err != nil {
		return nil, err
	}
	t := newTemplate(src.pkg, name)
	if src.file == t.File+".go" {
		return nil, fmt.Errorf("%q cannot name a rule: %s is the file with the list of rules", name, src.file)
	}
	if src.declared[t.Var] {
		return nil, &ErrTaken{t.Var + " in the package " + src.pkg}
	}
	d, err := open(m.Dir, m.Path, m.Tools)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, d.close()) }()
	withRule, err := src.add(t.Var, "", "")
	if err != nil {
		return nil, err
	}
	files, err := t.files()
	if err != nil {
		return nil, err
	}
	files[src.file] = withRule
	for name, content := range files {
		if err := d.put(name, content); err != nil {
			return nil, err
		}
	}
	change, err := d.finish(src)
	if err != nil {
		return nil, err
	}
	return &Created{Change: change, Rule: t.File + ".go", Test: t.File + "_test.go", Data: t.data()}, nil
}

// camel is the name of a variable for a rule: no_time_now is NoTimeNow.
func camel(name string) string {
	var b strings.Builder
	for part := range strings.SplitSeq(name, "_") {
		for i, r := range part {
			if i == 0 {
				r = unicode.ToUpper(r)
			}
			b.WriteRune(r)
		}
	}
	return b.String()
}
