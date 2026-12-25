package engine

import (
	"bytes"
	"cmp"
	"crypto/rand"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/golyze/golyze/internal/cache"
	"github.com/golyze/golyze/internal/check"
	"github.com/golyze/golyze/internal/driver"
	"github.com/golyze/golyze/internal/escape"
	"github.com/golyze/golyze/internal/load"
	"github.com/golyze/golyze/internal/pattern"
	"github.com/golyze/golyze/internal/stdfacts"
	"github.com/golyze/golyze/internal/third_party/xtools/stdsymbols"
)

// ruleTypes finds the types that the conditions of pattern rules name, also
// for a root that does not import their package. Such a type is checked apart
// from the packages of the run: its package can import the root.
type ruleTypes struct {
	ruleTypesFrom
	o Options
	// roots has the names that the rules on a root need, and at the package of
	// each for that root, or nil for one that does not exist.
	roots map[*load.Package][]string
	at    map[string]map[string]*load.Package // by import path of the root
	own   map[string]*load.Package            // the root itself, by the same
	// problems say which names mean no type, complete once every root is checked.
	problems []string

	mu      sync.Mutex
	keys    map[*load.Package]cache.Key
	sources map[string][]byte              // what the keys were made of
	checked map[string]func() checkedTypes // by the packages
	stubs   map[string]*load.Package       // standard library packages that g lacks
	// broken are the roots that needed a type which does not compile.
	broken map[string]bool
}

type checkedTypes struct {
	pkgs map[*load.Package]*types.Package
	why  string // the first error, when there is one
}

// ruleTypesFrom is what of a run ruleTypes reads.
type ruleTypesFrom struct {
	g     *load.Graph
	files *files
	std   *stdfacts.Types
	sizes types.Sizes
}

// typeNamesOf returns the names that the rules on each root need.
func typeNamesOf(s *scope, roots []*load.Package) map[*load.Package][]string {
	out := map[*load.Package][]string{}
	for chk, r := range s.local.patterns {
		names := r.TypeNames()
		if len(names) == 0 {
			continue
		}
		for _, p := range roots {
			if s.runsOn(chk, p) {
				out[p] = append(out[p], names...)
			}
		}
	}
	for p, names := range out {
		slices.Sort(names)
		out[p] = slices.Compact(names)
	}
	return out
}

func stdTypesOf(g *load.Graph, tags []string) (*stdfacts.Types, error) {
	if os.Getenv("GOLYZE_STDFACTS") == "off" {
		return nil, nil
	}
	return stdfacts.LoadTypes(stdfacts.Key(g.Toolchain, g.GoEnv, tags))
}

// stdCalled lists the packages of the standard library that name can mean when
// it has the name of a package in place of its import path.
func stdCalled(name string) []string {
	pkg, typ, _ := strings.CutLast(name, ".")
	return slices.DeleteFunc(pattern.PackagesCalled(pkg), func(p string) bool { return !stdsymbols.Exports(p)[typ] })
}

// listRuleTypes adds the packages that rules name types of to the graph.
func listRuleTypes(s *scope, g *load.Graph, o load.Options) error {
	var std *stdfacts.Types
	var missing []string
	for _, name := range distinctNames(typeNamesOf(s, g.Roots)) {
		pkg, _, qualified := strings.CutLast(name, ".")
		if !qualified || g.ByID[pkg] != nil {
			continue
		}
		paths := []string{pkg}
		if slices.Contains(packageSets, pkg) {
			continue // go would list all of the set
		}
		if !strings.ContainsAny(pkg, "./") && stdsymbols.Exports(pkg) == nil {
			if slices.ContainsFunc(g.Packages, func(p *load.Package) bool { return p.Name == pkg }) {
				paths = nil
			}
			paths = append(stdCalled(name), paths...)
		}
		for _, path := range paths {
			if stdsymbols.Exports(path) != nil {
				if std == nil {
					var err error
					if std, err = stdTypesOf(g, o.Tags); err != nil {
						return err
					}
				}
				if std != nil && std.Has(path) {
					continue
				}
			}
			if g.ByID[path] == nil && !slices.Contains(missing, path) {
				missing = append(missing, path)
			}
		}
	}
	if len(missing) == 0 {
		return nil
	}
	return g.Extend(o, missing)
}

func distinctNames(roots map[*load.Package][]string) []string {
	all := map[string]bool{}
	for _, names := range roots {
		for _, name := range names {
			all[name] = true
		}
	}
	return slices.Sorted(maps.Keys(all))
}

// newRuleTypes finds the package of each name that a pattern rule of s on one
// of the roots needs. listRuleTypes has been called for them.
func newRuleTypes(o Options, s *scope, roots []*load.Package, from ruleTypesFrom) *ruleTypes {
	t := &ruleTypes{
		ruleTypesFrom: from, o: o, roots: typeNamesOf(s, roots), at: map[string]map[string]*load.Package{}, own: map[string]*load.Package{},
		keys: map[*load.Package]cache.Key{}, sources: map[string][]byte{}, checked: map[string]func() checkedTypes{}, stubs: map[string]*load.Package{}, broken: map[string]bool{},
	}
	found, wrong := map[string][]*load.Package{}, map[string]string{}
	for _, name := range distinctNames(t.roots) {
		if found[name] = t.packagesWith(name); len(found[name]) == 0 && strings.Contains(name, ".") {
			wrong[name] = t.absent(name)
		}
	}
	for _, p := range roots {
		if t.own[p.PkgPath] == nil || p.ForTest != "" { // which has those of test files
			t.own[p.PkgPath] = p
		}
		for _, name := range t.roots[p] {
			if !strings.Contains(name, ".") {
				continue
			}
			if t.at[p.PkgPath] == nil {
				t.at[p.PkgPath] = map[string]*load.Package{}
			}
			at := nearestTo(p, found[name])
			if at == nil && len(found[name]) > 0 {
				var can []string
				for _, p := range found[name] {
					can = append(can, p.PkgPath+name[strings.LastIndex(name, "."):])
				}
				wrong[name] = cmp.Or(wrong[name], fmt.Sprintf("in package %s it can be %s; write the import path", p.PkgPath, strings.Join(can, " or ")))
			}
			t.at[p.PkgPath][name] = at
		}
	}
	for _, chk := range s.checks {
		r := s.local.patterns[chk]
		if r == nil || o.Rules != nil && !slices.Contains(o.Rules, chk.ID()) {
			continue
		}
		for _, name := range r.TypeNames() {
			why := wrong[name]
			if !strings.Contains(name, ".") && !slices.ContainsFunc(roots, func(p *load.Package) bool { return s.runsOn(chk, p) && t.declares(p, name) }) {
				why = "no package of this run that the rule is on for declares it"
			}
			if why != "" {
				t.problems = append(t.problems, typeProblem(chk.ID(), name, "which golyze cannot find", why))
			}
		}
	}
	if o.Part {
		t.problems = nil // the run that this one is a part of says them
	}
	return t
}

func typeProblem(rule, name, wrong, why string) string {
	return fmt.Sprintf("%s reports nothing that depends on the type %s, %s: %s", rule, name, wrong, why)
}

// serve gives the pattern rules of s the types.
func (t *ruleTypes) serve(s *scope) {
	for chk, r := range s.local.patterns {
		r.Outside = outsideOf{t, chk.ID()}
	}
}

// warnTypes writes the problems of a run.
func warnTypes(w io.Writer, problems []string) {
	if w == nil {
		return
	}
	for _, p := range problems {
		fmt.Fprintf(w, "golyze: %s\n", escape.Line(p))
	}
}

// packagesWith returns the packages that name can mean, one for each path.
func (t *ruleTypes) packagesWith(name string) []*load.Package {
	pkg, typ, qualified := strings.CutLast(name, ".")
	if !qualified {
		return nil
	}
	// A type of a test file is in no package but the variant for the test.
	first := func(all []*load.Package) *load.Package {
		slices.SortStableFunc(all, func(a, b *load.Package) int { return cmp.Compare(a.ForTest, b.ForTest) })
		i := slices.IndexFunc(all, func(p *load.Package) bool { return t.declares(p, typ) })
		if i < 0 {
			return nil
		}
		return all[i]
	}
	byPath := map[string][]*load.Package{}
	for _, p := range t.g.Packages {
		if (p.PkgPath == pkg || p.Name == pkg) && !p.IsTestMain() {
			byPath[p.PkgPath] = append(byPath[p.PkgPath], p)
		}
	}
	for _, path := range append(stdCalled(name), pkg) {
		if p := t.stub(path); p != nil && byPath[path] == nil {
			byPath[path] = []*load.Package{p}
		}
	}
	if p := first(byPath[pkg]); p != nil {
		return []*load.Package{p}
	}
	var out []*load.Package
	for _, path := range slices.Sorted(maps.Keys(byPath)) {
		if p := first(byPath[path]); p != nil {
			out = append(out, p)
		}
	}
	return out
}

// stub is a package of the standard library whose types golyze carries.
func (t *ruleTypes) stub(path string) *load.Package {
	if t.g.ByID[path] != nil || t.std == nil || !t.std.Has(path) {
		return nil
	}
	if t.stubs[path] == nil {
		p := &load.Package{ID: path, PkgPath: path, Standard: true}
		dir := filepath.Join(t.g.GoEnv["GOROOT"], "src", filepath.FromSlash(path))
		entries, _ := os.ReadDir(dir)
		for _, e := range entries {
			if n := e.Name(); strings.HasSuffix(n, ".go") && !strings.HasSuffix(n, "_test.go") {
				p.Sources = append(p.Sources, filepath.Join(dir, n))
			}
		}
		t.stubs[path] = p
	}
	return t.stubs[path]
}

func (t *ruleTypes) absent(name string) string {
	pkg, typ, _ := strings.CutLast(name, ".")
	p := t.g.ByID[pkg]
	if p == nil {
		p = t.stub(pkg)
	}
	switch {
	case p != nil && len(p.Sources) > 0:
		return fmt.Sprintf("package %s has no type %s", pkg, typ)
	case !strings.ContainsAny(pkg, "./"):
		return fmt.Sprintf("no package %s that the run reads declares it; write the import path", pkg)
	case p != nil && len(p.Errors) > 0:
		why, _, _ := strings.Cut(p.Errors[0], "\n")
		return strings.TrimSuffix(why, "; to add it:")
	}
	return "there is no package " + pkg
}

// declares reports whether the package has a type of that name.
func (t *ruleTypes) declares(p *load.Package, typ string) bool {
	return slices.ContainsFunc(p.Sources, func(file string) bool {
		src, err := t.read(p, file)
		if err != nil || !mayDeclare(src, typ) {
			return false
		}
		f, _ := parser.ParseFile(token.NewFileSet(), file, src, parser.SkipObjectResolution)
		return f != nil && slices.ContainsFunc(f.Decls, func(d ast.Decl) bool {
			gd, ok := d.(*ast.GenDecl)
			return ok && slices.ContainsFunc(gd.Specs, func(s ast.Spec) bool {
				ts, ok := s.(*ast.TypeSpec)
				return ok && ts.Name.Name == typ
			})
		})
	})
}

// mayDeclare reports whether src has the name where a type declaration has it,
// so that few files are parsed.
func mayDeclare(src []byte, typ string) bool {
	for rest := src; ; {
		before, after, ok := bytes.Cut(rest, []byte(typ))
		if !ok {
			return false
		}
		before = bytes.TrimRight(src[:len(src)-len(rest)+len(before)], " \t")
		for _, end := range []string{"type", "\n", "(", ";", "*/"} {
			if bytes.HasSuffix(before, []byte(end)) {
				return true
			}
		}
		rest = after
	}
}

// read reads a source of p. A file that can change is stamped before, so that
// an edit during the run shows in the next one, and kept for the type check,
// which must see what the key of a result was made of.
func (t *ruleTypes) read(p *load.Package, file string) ([]byte, error) {
	if immutable(p, t.g.GoEnv["GOMODCACHE"]) {
		return os.ReadFile(file)
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if src, ok := t.sources[file]; ok {
		return src, nil
	}
	t.files.hash(file)
	src, err := t.o.read(file)
	if err == nil {
		t.sources[file] = src
	}
	return src, err
}

// nearestTo returns the package among candidates that p reaches with the fewest
// imports, or the only one.
func nearestTo(p *load.Package, candidates []*load.Package) *load.Package {
	if len(candidates) == 1 {
		return candidates[0]
	}
	if len(candidates) == 0 {
		return nil
	}
	seen := map[*load.Package]bool{p: true}
	for level := []*load.Package{p}; len(level) > 0; {
		var next []*load.Package
		for _, q := range level {
			for _, c := range candidates {
				if c.PkgPath == q.PkgPath {
					return c
				}
			}
			for _, d := range q.Imports {
				if !seen[d] {
					seen[d] = true
					next = append(next, d)
				}
			}
		}
		level = next
	}
	return nil
}

// key adds to the key of a root the types that its rules look up in packages
// that it does not import. Its entry holds the API of the others.
func (t *ruleTypes) key(p *load.Package, root cache.Key) cache.Key {
	h, any := cache.NewHasher("types").Key(root), false
	for _, name := range t.roots[p] {
		if !strings.Contains(name, ".") {
			continue
		}
		at := t.at[p.PkgPath][name]
		// A type of a test file is not in p, although the paths are the same.
		own := at == p || at != nil && at.PkgPath == p.PkgPath && at.ForTest == ""
		if own || at != nil && slices.Contains(p.Imports, at) {
			continue
		}
		any = true
		h.String(name)
		if at != nil {
			h.String(at.ID).Key(t.source(at))
		}
	}
	if !any {
		return root
	}
	return h.Sum()
}

// source identifies what the types of p are checked from: its files, without
// the function bodies, with cgo also its C files, and those of all that it
// imports.
func (t *ruleTypes) source(p *load.Package) cache.Key {
	t.mu.Lock()
	k, ok := t.keys[p]
	t.mu.Unlock()
	if ok {
		return k
	}
	h := cache.NewHasher("type source")
	seen := map[*load.Package]bool{}
	var visit func(p *load.Package)
	visit = func(p *load.Package) {
		if seen[p] || p.Standard { // fixed by the toolchain, which each key has
			return
		}
		seen[p] = true
		for _, d := range p.Imports {
			visit(d)
		}
		if c, err := t.g.PkgConfig(p); err != nil {
			h.String(rand.Text()) // so that no run finds what is kept under the key
		} else if c != nil {
			h.String(c.Answer)
		}
		if immutable(p, t.g.GoEnv["GOMODCACHE"]) {
			k, _ := sourceHash(p, t.g, t.files, false)
			h.Key(k)
			return
		}
		h.String(p.ID).String(p.GoVersion()).Int(int64(len(p.Sources)))
		for _, file := range p.Sources {
			src, err := t.read(p, file)
			h.String(file).Int(boolInt(err == nil)).Bytes(check.BlankBodies(src))
		}
		if p.Cgo {
			for _, file := range p.OtherFiles {
				k, ok := t.files.hash(file)
				h.String(file).Int(boolInt(ok)).Key(k)
			}
		}
	}
	visit(p)
	k = h.Sum()
	t.mu.Lock()
	t.keys[p] = k
	t.mu.Unlock()
	return k
}

// outsideOf is the pattern.Outside of a rule.
type outsideOf struct {
	*ruleTypes
	rule string
}

func (t outsideOf) Find(pkg *types.Package, names []string) map[string]types.Type {
	out, at := map[string]types.Type{}, map[string]*load.Package{}
	var from []*load.Package
	for _, name := range names {
		if name == "unsafe.Pointer" { // which the source of unsafe declares otherwise
			out[name] = types.Typ[types.UnsafePointer]
			continue
		}
		p := t.at[pkg.Path()][name]
		if !strings.Contains(name, ".") {
			p = t.own[pkg.Path()]
			// The packages of other names import the one without tests.
			if plain := t.g.ByID[pkg.Path()]; plain != nil && plain != p && t.declares(plain, name) {
				p = plain
			}
		}
		if p == nil {
			continue
		}
		at[name] = p
		if !slices.Contains(from, p) {
			from = append(from, p)
		}
	}
	if len(from) == 0 {
		return nil
	}
	slices.SortFunc(from, func(a, b *load.Package) int { return cmp.Compare(a.ID, b.ID) })
	key := ""
	for _, p := range from {
		key += p.ID + "\n"
	}
	t.mu.Lock()
	checked := t.checked[key]
	if checked == nil {
		checked = sync.OnceValue(func() checkedTypes { return t.check(from) })
		t.checked[key] = checked
	}
	t.mu.Unlock()
	in := checked()
	for name, p := range at {
		var obj types.Object
		if pkg := in.pkgs[p]; pkg != nil {
			obj = pkg.Scope().Lookup(name[strings.LastIndex(name, ".")+1:])
		}
		switch typ, ok := obj.(*types.TypeName); {
		case ok && pattern.Whole(typ.Type()):
			out[name] = typ.Type()
		case strings.Contains(name, "."): // the linted package need not have the others
			t.report(pkg, name, "which does not compile", in.why)
		}
	}
	return out
}

func (t outsideOf) Invalid(pkg *types.Package, typ, why string) {
	t.report(pkg, typ, "which is no valid type", why)
}

func (t outsideOf) report(pkg *types.Package, typ, wrong, why string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.broken[pkg.Path()] = true
	if t.o.Rules == nil || slices.Contains(t.o.Rules, t.rule) {
		t.problems = append(t.problems, typeProblem(t.rule, typ, wrong, why))
	}
}

// brokenFor reports whether p needed a type that does not compile or is not
// valid. Its result is not kept, since a run that takes it from the cache would not say so.
func (t *ruleTypes) brokenFor(p *load.Package) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.broken[p.PkgPath]
}

// check checks the declarations of the packages together.
func (t *ruleTypes) check(from []*load.Package) checkedTypes {
	if err := t.g.WaitCgo(); err != nil {
		return checkedTypes{why: err.Error()} // it fails the run, too
	}
	t.mu.Lock()
	sources := maps.Clone(t.sources)
	t.mu.Unlock()
	apart := &load.Graph{ByID: t.g.ByID, Sources: (*load.Sources)(nil).Overlaid(sources)}
	res := driver.Run(apart, driver.Options{
		Fset: token.NewFileSet(), Sizes: t.sizes, Procs: t.o.Procs, Compute: from, Prune: true,
		Refers: func(*load.Package) bool { return false },
		StdTypes: func(p *load.Package) []byte {
			if t.std == nil || p.ForTest != "" {
				return nil
			}
			return t.std.Package(p.PkgPath)
		},
	})
	out := checkedTypes{pkgs: map[*load.Package]*types.Package{}, why: "its package has errors"}
	for _, p := range from {
		if u := res.Units[p]; u != nil {
			out.pkgs[p] = u.Types
		}
	}
	first := ""
	for _, u := range res.Units {
		if (first != "" && u.Pkg.ID > first) || len(u.ParseErrors)+len(u.TypeErrors) == 0 {
			continue
		}
		if first = u.Pkg.ID; len(u.ParseErrors) > 0 {
			out.why = u.ParseErrors[0].Error()
		} else {
			out.why = u.TypeErrors[0].Error()
		}
		// --new compares with a copy in another directory, and leaves out
		// what a run there says too.
		for _, file := range u.Pkg.Sources {
			out.why = strings.ReplaceAll(out.why, filepath.Dir(file)+string(filepath.Separator), "")
		}
	}
	return out
}
