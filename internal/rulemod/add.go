package rulemod

import (
	"errors"
	"fmt"
	"go/ast"
	"go/format"
	"go/token"
	"go/types"
	"os"
	"path"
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

// Added is a published analyzer that a change adds.
type Added struct {
	Query string
	// File has the list of analyzers, and Expr is the new element.
	File, Expr string
	Version    string
	// module is the path of the module that has the package.
	module string
	// Name of the analyzer, or empty when its source does not show it.
	Name string
}

// ByHandError says that an analyzer cannot be added without a decision, and
// what to write.
type ByHandError struct {
	Reason string
	Steps  string

	pkg    *packages.Package
	offers []offer
}

func (e *ByHandError) Error() string { return e.Reason }

// Refused says why a package of an Add was left out.
type Refused struct {
	Query string
	Err   error
}

// Add adds the analyzers of published packages, each written as in go get, with
// a version or without. It downloads the packages and does not run them. It adds
// all that it can, and the change is nil when it can add none. taken returns an
// error for a name that a rule elsewhere has.
func Add(m Module, queries []string, taken func(name string) error) (change *Change, added []Added, refused []Refused, err error) {
	defer func() {
		if err == nil && change != nil {
			change.Moved, err = settle(change, added)
		}
	}()
	src, err := readSource(m.Dir)
	var list *listError
	if err != nil && !errors.As(err, &list) {
		return nil, nil, nil, err
	}
	d, err := open(m.Dir, m.Path, m.Tools)
	if err != nil {
		return nil, nil, nil, err
	}
	defer d.close()
	start, err := d.save()
	if err != nil {
		return nil, nil, nil, err
	}
	a := &adder{m: m, d: d, src: src, list: list, taken: taken}
	if src.exists {
		a.shared = d.sharedRules()
	}
	defer func() {
		if err == nil {
			err = stepsByHand(refused, a.src, stepsIn{module: m, hasMod: d.exists, added: len(added) > 0})
		}
	}()
	for _, q := range queries {
		if err := a.add(q, nil); err != nil {
			return nil, nil, nil, err
		}
	}
	if len(a.added) == 0 {
		return nil, nil, a.refused, nil
	}
	change, err = d.finish(src)
	if err == nil {
		return change, a.added, a.refused, nil
	}
	// Something does not build. One at a time, golyze can tell what.
	refused = a.refused
	if err := d.restore(start); err != nil {
		return nil, nil, nil, err
	}
	again := a.added
	a.src, a.added, a.refused = src, nil, nil
	for _, one := range again {
		if err := a.add(one.Query, func() error {
			c, err := d.finish(src)
			if err == nil {
				change = c
			}
			return err
		}); err != nil {
			return nil, nil, nil, err
		}
	}
	if len(a.added) == 0 {
		change = nil
	}
	return change, a.added, append(refused, a.refused...), nil
}

// adder adds one package after another to a draft.
type adder struct {
	m     Module
	d     *draft
	src   *source // with what was added so far
	list  *listError
	taken func(string) error
	// shared are the rules that Analyzers has from other lists.
	shared []sharedRule

	added   []Added
	refused []Refused
}

// add adds a package, or takes back what it did and says why. check has the last
// word. The error is one of the draft itself.
func (a *adder) add(query string, check func() error) error {
	before, err := a.d.save()
	if err != nil {
		return err
	}
	one, src, err := a.try(query)
	if err == nil && check != nil {
		err = check()
	}
	if err != nil {
		a.refused = append(a.refused, Refused{query, err})
		return a.d.restore(before)
	}
	a.src, a.added = src, append(a.added, one)
	return nil
}

// incomplete says why golyze adds no rule from a package whose analyzer passes without a
// word about what it does not check.
var incomplete = map[string]string{
	"github.com/go-critic/go-critic/checkers/analyzer": "this analyzer lacks about 40 checks of gocritic, such as assignOp, and says nothing when an option turns one on; " +
		"https://golyze.dev/golangci-lint#gocritic-as-a-rule has a rule that runs them all",
}

func (a *adder) try(query string) (Added, *source, error) {
	none := func(err error) (Added, *source, error) { return Added{}, nil, err }
	pkgPath, version, _ := strings.Cut(query, "@")
	host, _, _ := strings.Cut(pkgPath, "/")
	if err := module.CheckImportPath(pkgPath); err != nil || !strings.Contains(host, ".") {
		return none(fmt.Errorf("%q is not the import path of a published package, such as github.com/kisielk/errcheck/errcheck", pkgPath))
	}
	if version == "none" {
		return none(fmt.Errorf("%q removes a module: run `go get %s` in %s", query, query, a.m.Shown))
	}
	if why := incomplete[pkgPath]; why != "" {
		return none(errors.New(why))
	}
	if err := a.d.get(query); err != nil {
		return none(err)
	}
	pkgs, err := a.d.load("mod", pkgPath)
	if err != nil {
		return none(err)
	}
	p := pkgs[pkgPath]
	if p == nil {
		return none(fmt.Errorf("the go command lists no package %s", pkgPath))
	}
	// The go command names no module for a path without Go files.
	if p.Module == nil {
		p.Module = a.d.module(pkgPath)
	}
	// A package without an analyzer gets the list of those that have one.
	if p.Types != nil && len(offers(p.Types)) > 0 {
		if err := a.d.inCopy(pkgPath); err != nil {
			return none(err)
		}
	}
	chosen, err := choose(p)
	if err != nil {
		return none(err)
	}
	if a.list != nil {
		return none(&ByHandError{Reason: a.list.Error(), pkg: p, offers: []offer{chosen}})
	}
	one := Added{Query: query, File: a.src.file}
	name := a.src.nameOf(pkgPath, p.Name, moduleOf(p))
	one.Expr = chosen.expr(p.Types, func(*types.Package) string { return name })
	if a.src.imported(pkgPath, p.Name) != "" {
		if a.src.lists(one.Expr) {
			return none(fmt.Errorf("%s already has %s; run `go get %s` in %s to change its version", a.src.file, one.Expr, query, a.m.Shown))
		}
		pkgPath = ""
	}
	if found := analyzerNames(pkgs, p, chosen, a.d.loadSome); len(found) == 1 {
		one.Name = found[0]
	}
	object := objectID(p.PkgPath, chosen.name)
	for _, r := range a.shared {
		switch {
		case one.Name != "" && r.name == one.Name:
			return none(fmt.Errorf("local/%s is already a rule: %s has it", one.Name, r.list))
		case r.object == object:
			return none(fmt.Errorf("%s already has %s", r.list, one.Expr))
		}
	}
	if one.Name != "" {
		if slices.ContainsFunc(a.added, func(other Added) bool { return other.Name == one.Name }) {
			return none(fmt.Errorf("local/%s is already a rule: another of these packages has it", one.Name))
		}
		if a.taken != nil {
			if err := a.taken(one.Name); err != nil {
				return none(err)
			}
		}
	}
	if p.Module != nil {
		one.Version, one.module = p.Module.Version, p.Module.Path
	}
	content, err := a.src.add(one.Expr, pkgPath, name)
	if err != nil {
		return none(err)
	}
	src, err := a.src.with(content)
	if err != nil {
		return none(err)
	}
	return one, src, a.d.put(src.file, content)
}

// sharedRules lists the rules that the module has from other lists. It has none
// for a module that does not build, which finish reports.
func (d *draft) sharedRules() []sharedRule {
	pkgs := d.loadSome([]string{"."})
	for _, p := range pkgs {
		if brokenError(p) == nil {
			return sharedRules(p, pkgs, d.loadSome)
		}
	}
	return nil
}

// loadSome loads packages to look for names in, which can do without them.
func (d *draft) loadSome(paths []string) loaded {
	pkgs, err := d.load("readonly", paths...)
	if err != nil {
		return nil
	}
	return pkgs
}

func moduleOf(p *packages.Package) string {
	if p.Module == nil {
		return ""
	}
	return p.Module.Path
}

// nameOf is the name for a package of a module in the file with Analyzers. Many
// linters have their analyzer in a package named analyzer, which tells no one
// which linter it is: such a package, and one whose name is taken, is named after
// its module.
func (s *source) nameOf(pkgPath, pkgName, mod string) string {
	if s.syntax != nil {
		if name := s.imported(pkgPath, pkgName); name != "" {
			return name
		}
	}
	saysNothing := slices.Contains([]string{"analyzer", "analyzers", "analysis", "checker", "checkers", "lint", "linter", "linters", "passes", "pkg", "rules"}, pkgName)
	if name := moduleName(mod); name != "" && (saysNothing || s.declared[pkgName]) {
		return s.freeName(name)
	}
	return s.freeName(pkgName)
}

// moduleName makes a name for an import of the last part of a module's path, or
// returns "" when that gives none.
func moduleName(mod string) string {
	prefix, _, ok := module.SplitPathVersion(mod)
	if !ok {
		return ""
	}
	name := strings.Map(func(r rune) rune {
		if r = unicode.ToLower(r); r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, path.Base(prefix))
	if !token.IsIdentifier(name) || types.Universe.Lookup(name) != nil {
		return ""
	}
	return name
}

// finish completes the module, and checks that its package builds with the
// change.
func (d *draft) finish(src *source) (*Change, error) {
	change, err := d.tidy()
	if err != nil {
		return nil, err
	}
	if src.exists {
		change.before[src.file] = src.before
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
func choose(p *packages.Package) (offer, error) {
	if p.Name == "main" || len(p.GoFiles) == 0 {
		return offer{}, noAnalyzer(p)
	}
	if err := brokenError(p); err != nil {
		return offer{}, fmt.Errorf("%s does not build:\n%w", p.PkgPath, err)
	}
	if p.Types == nil {
		return offer{}, noAnalyzer(p)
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
	return offer{}, &ByHandError{Reason: reason, pkg: p, offers: usable}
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
	others := slices.DeleteFunc(packagesWithAnalyzers(p.Module.Path, p.Module.Dir), copyLacks)
	// The list is cut short, and those below the path are the likely ones.
	apart := func(path string) int {
		if strings.HasPrefix(path, p.PkgPath+"/") {
			return 0
		}
		return 1
	}
	slices.SortStableFunc(others, func(a, b string) int { return apart(a) - apart(b) })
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

// stepsIn is where the steps by hand are followed.
type stepsIn struct {
	module Module
	hasMod bool // the module has a go.mod
	added  bool // the change adds other analyzers, so it writes the module
}

// stepsByHand fills in the steps of what was refused. It waits for every package,
// since one refused before another was added goes into the file that the other
// one makes. In a module that nothing makes, the first steps make the file, and
// the later ones add to it.
func stepsByHand(refused []Refused, src *source, in stepsIn) error {
	if in.added {
		src.exists, in.hasMod = true, true
	}
	for _, r := range refused {
		e, ok := errors.AsType[*ByHandError](r.Err)
		if !ok {
			continue
		}
		var file []byte
		e.Steps, file = byHand(e.pkg, e.offers, src, in)
		if file == nil {
			continue
		}
		next, err := src.with(file)
		if err != nil {
			return err
		}
		next.exists, in.hasMod, src = true, true, next
	}
	return nil
}

// byHand says how to add one of the analyzers to the package src, and returns
// the file when the steps write one.
func byHand(p *packages.Package, all []offer, src *source, in stepsIn) (steps string, written []byte) {
	m := in.module
	var b, elements strings.Builder
	names := map[string]string{} // of the packages, by their paths
	var specs []string
	qualify := func(pkg *types.Package) string {
		if name := names[pkg.Path()]; name != "" {
			return name
		}
		mod := ""
		if pkg.Path() == p.PkgPath {
			mod = moduleOf(p)
		}
		name := src.nameOf(pkg.Path(), pkg.Name(), mod)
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
		add := "add to Analyzers what you want of"
		if src.form != "" {
			add = "write Analyzers as " + src.form + " with what you want of these in the braces:"
			if src.formImport != "" {
				specs = append(specs, src.formImport)
			}
		}
		fmt.Fprintf(&b, "in the package in %s, ", m.Shown)
		if len(specs) > 0 {
			fmt.Fprintf(&b, "import %s, and ", strings.Join(specs, " and "))
		}
		fmt.Fprintf(&b, "%s\n%s", add, elements.String())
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
		written = []byte(text)
		fmt.Fprintf(&b, "write %s, with what you want of these in Analyzers:\n\n%s\n", filepath.Join(m.Shown, RulesFile), text)
		if !in.hasMod {
			init = "`go mod init " + m.Path + "`, "
		}
	}
	fmt.Fprintf(&b, "Then run %s`go get %s` and `go mod tidy` in %s.", init, query, m.Shown)
	return b.String(), written
}

func analyzerNames(pkgs loaded, p *packages.Package, o offer, load func(paths []string) loaded) []string {
	return (&names{pkgs: pkgs, seen: seenObjects{}, load: load}).object(p.Types.Scope().Lookup(o.name))
}

// Names returns the names of the rules that the modules in dirs have, as far
// as their source shows them.
func Names(dirs []string) ([]string, error) {
	_, remove, err := ownTemp()
	if err != nil {
		return nil, err
	}
	defer remove()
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
			var failed error
			load := func(paths []string) loaded {
				more, err := loadPackages(dir, []string{"-mod=readonly"}, nil, paths)
				failed = errors.Join(failed, err)
				return more
			}
			out = append(out, (&names{pkgs: pkgs, seen: seenObjects{}, load: load}).of(p, list)...)
			shared := sharedRules(p, pkgs, load)
			if failed != nil {
				return nil, failed
			}
			for _, r := range shared {
				if r.name != "" {
					out = append(out, r.name)
				}
			}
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
	// The file name leaves out _, so another rule can have it. Building over
	// that file would only say that the other rule is undefined.
	for _, file := range []string{t.File + ".go", t.File + "_test.go", t.data()} {
		if _, err := os.Lstat(filepath.Join(m.Dir, filepath.FromSlash(file))); err == nil {
			return nil, fmt.Errorf("%w; choose another name", &ErrTaken{filepath.Join(m.Shown, filepath.FromSlash(file))})
		}
	}
	if src.declared[t.Var] {
		return nil, &ErrTaken{t.Var + " in the package " + src.pkg}
	}
	d, err := open(m.Dir, m.Path, m.Tools)
	if err != nil {
		return nil, err
	}
	defer d.close()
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
