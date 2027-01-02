package engine

import (
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"path/filepath"
	"slices"
	"sync"

	"github.com/golyze/golyze/internal/baseline"
	"github.com/golyze/golyze/internal/check"
	"github.com/golyze/golyze/internal/load"
	"github.com/golyze/golyze/internal/report"
)

// baselines are the committed records of the main modules of a run, by the
// directory of the module.
type baselines map[string]*baseline.Record

// startBaselines reads the records while the run goes on, and returns the
// function that waits for them. One that cannot be read is a ConfigError.
func startBaselines(o Options, g *load.Graph) func() (baselines, error) {
	b := baselines{}
	if o.Baseline || o.Fewer {
		for dir := range mainModuleDirs(g) {
			b[dir] = nil
		}
	}
	read := sync.OnceValues(func() (baselines, error) {
		for dir := range b {
			r, err := baseline.Load(dir)
			if err != nil {
				return nil, &ConfigError{err}
			}
			b[dir] = r
		}
		return b, nil
	})
	go func() { _, _ = read() }()
	return read
}

// absent is Absent, also when it is nil.
func (o Options) absent(module string, e baseline.Entry) bool {
	return o.Absent != nil && o.Absent.Absent(module, e)
}

// modulePackages lists the directories of the targets, by that of their module.
func modulePackages(g *load.Graph) map[string][]string {
	out := map[string][]string{}
	for _, p := range g.Packages {
		if p.Target && p.Dir != "" && p.Module != nil && p.Module.Main {
			out[p.Module.Dir] = append(out[p.Module.Dir], p.Dir)
		}
	}
	return out
}

// hide leaves out, of the findings to report, those of the entries that are
// within their allowance, and returns those too, and what the entries
// that it leaves may have been before. counted has all the findings of the
// packages, also when only a file of one is reported. absent is Options.absent.
func (b baselines) hide(reported, counted []report.Issue, absent func(module string, e baseline.Entry) bool) (left, hidden []report.Issue, renamed []baseline.Renamed) {
	above := map[string]baseline.Counts{}
	modules, empty := map[string]bool{}, true
	for module, r := range b {
		modules[module], empty = true, empty && r.Empty()
	}
	if empty {
		return reported, nil, nil
	}
	found := countEntries(counted, modules)
	for module, entries := range found {
		above[module] = b[module].Above(entries)
	}
	shown := map[string]baseline.Counts{}
	for _, is := range reported {
		module, e, ok := entryOf(is, modules)
		if ok && above[module][e] == 0 {
			hidden = append(hidden, is)
		} else {
			left = append(left, is)
			if ok {
				if shown[module] == nil {
					shown[module] = baseline.Counts{}
				}
				shown[module][e] = above[module][e]
			}
		}
	}
	for _, module := range slices.Sorted(maps.Keys(b)) {
		renamed = append(renamed, b[module].Renamed(shown[module], found[module], func(e baseline.Entry) bool { return absent(module, e) })...)
	}
	return left, hidden, renamed
}

// at finds the first of the sorted findings of each entry.
func (b baselines) at(renamed []baseline.Renamed, issues []report.Issue) []Renamed {
	modules := map[string]bool{}
	for module := range b {
		modules[module] = true
	}
	var out []Renamed
	for _, g := range renamed {
		if i := slices.IndexFunc(issues, func(is report.Issue) bool {
			module, e, ok := entryOf(is, modules)
			return ok && module == g.Module && e == g.New
		}); i >= 0 {
			out = append(out, Renamed{g, i})
		}
	}
	return out
}

// fewer returns, by module, how many recorded violations the code no longer has.
// see tells what the run could have missed, and is not asked when it has all. absent is
// Options.absent.
func (b baselines) fewer(counted []report.Issue, see func() *sight, absent func(module string, e baseline.Entry) bool) map[string]baseline.Fewer {
	modules := map[string]bool{}
	for module := range b {
		modules[module] = true
	}
	found := countEntries(stillThere(counted), modules)
	var out map[string]baseline.Fewer
	var s *sight
	for module, r := range b {
		misses := (func(baseline.Entry) bool)(nil)
		for e, n := range r.Violations {
			if found[module][e] >= n {
				continue
			}
			if misses == nil {
				if s == nil {
					s = see()
				}
				misses = s.missing(module)
			}
			if !misses(e) && !absent(module, e) {
				if out == nil {
					out = map[string]baseline.Fewer{}
				}
				if out[module] == nil {
					out[module] = baseline.Fewer{}
				}
				out[module][e.String()] = n - found[module][e]
			}
		}
	}
	return out
}

// stamp notes in the manifest what the records were read from.
func (b baselines) stamp(m *manifest) {
	stamped := map[string]bool{}
	for _, d := range m.Dirs {
		stamped[d.Path] = true
	}
	for _, r := range b {
		m.stampRecord(r, func(dir string) bool { return stamped[dir] })
	}
}

// entryOf returns the entry that the baseline counts a finding in, and the
// directory of its module, one of modules. It is false for a finding of
// another module, and for one that no baseline holds: code that does not
// compile, and `shadow`, which is not shown and fails nothing.
func entryOf(is report.Issue, modules map[string]bool) (string, baseline.Entry, bool) {
	if is.Linter == "typecheck" || is.Level != "error" && is.Level != "warning" {
		return "", baseline.Entry{}, false
	}
	module, e, ok := entryIn(is, modules)
	return module, e.In(is.Written().Filename), ok
}

// entryIn is entryOf for a finding at any level, and without the file.
func entryIn(is report.Issue, modules map[string]bool) (string, baseline.Entry, bool) {
	dir := is.Place.Dir
	module := dir
	for !modules[module] {
		if module == filepath.Dir(module) {
			return "", baseline.Entry{}, false
		}
		module = filepath.Dir(module)
	}
	rel, err := filepath.Rel(module, dir)
	if err != nil {
		return "", baseline.Entry{}, false
	}
	return module, baseline.Entry{Dir: filepath.ToSlash(rel), Test: is.Place.ExternalTest, Decl: is.Place.Decl, Rule: is.Rule}, true
}

// countEntries counts the findings of each entry, by module, without the suppressed ones.
// The variants of a package repeat those of the files they share.
func countEntries(issues []report.Issue, modules map[string]bool) map[string]baseline.Counts {
	out := map[string]baseline.Counts{}
	for _, is := range report.Distinct(issues) {
		if module, e, ok := entryOf(is, modules); ok && !is.Suppressed {
			if out[module] == nil {
				out[module] = baseline.Counts{}
			}
			out[module][e]++
		}
	}
	return out
}

// Entries counts the findings of a run with Compare by the entries of the
// baseline, for the directory of each main module.
func (r *Result) Entries() map[string]baseline.Counts {
	return countEntries(r.Issues, r.modules())
}

// EntryOf returns the module directory and the entry that the baseline of a run
// with Compare counts a finding in, if it does.
func (r *Result) EntryOf(is report.Issue) (string, baseline.Entry, bool) {
	return entryOf(is, r.modules())
}

func (r *Result) modules() map[string]bool {
	modules := map[string]bool{}
	for _, dir := range r.ModuleDirs {
		modules[dir] = true
	}
	return modules
}

// declFinder names the declarations that the findings of one package are in.
type declFinder struct {
	unit  *check.Unit
	fset  *token.FileSet
	files map[string]*baseline.Decls
}

func newDeclFinder(u *check.Unit, fset *token.FileSet) *declFinder {
	return &declFinder{unit: u, fset: fset, files: map[string]*baseline.Decls{}}
}

// at returns the place of a position in a file as written.
func (d *declFinder) at(pos token.Position) report.Place {
	dir := filepath.Dir(pos.Filename)
	if filepath.Ext(pos.Filename) != ".go" {
		return report.Place{Dir: dir, Decl: baseline.OfFile(pos.Filename)} // go.mod
	}
	decls, ok := d.files[pos.Filename]
	if !ok {
		decls = d.read(pos.Filename)
		d.files[pos.Filename] = decls
	}
	return report.Place{Dir: dir, Decl: decls.At(pos.Line, pos.Column), ExternalTest: decls.Test}
}

func (d *declFinder) read(name string) *baseline.Decls {
	for _, f := range d.unit.Files {
		if d.fset.PositionFor(f.Package, false).Filename == name {
			return baseline.DeclsOf(d.fset, f, name)
		}
	}
	// A file that cgo rewrote, or one of another package.
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, name, nil, parser.ParseComments|parser.SkipObjectResolution)
	if err != nil {
		f = &ast.File{Name: ast.NewIdent("_")}
	}
	return baseline.DeclsOf(fset, f, name)
}
