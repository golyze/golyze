package engine

import (
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync"

	"github.com/golyze/golyze/internal/baseline"
	"github.com/golyze/golyze/internal/cache"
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
	if o.Baseline {
		for dir := range mainModuleDirs(g) {
			b[dir] = nil
		}
	}
	packages := modulePackages(g)
	read := sync.OnceValues(func() (baselines, error) {
		for dir := range b {
			r, err := baseline.Load(dir)
			if err == nil {
				err = r.LookAround(packages[dir])
			}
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
// within their allowance, and returns how many they are, and what the entries
// that it leaves may have been before, and those of unapproved, the
// suppressions beyond the records. counted has all the findings of the
// packages, also when only a file of one is reported.
func (b baselines) hide(reported, counted []report.Issue, unapproved map[string]map[baseline.Entry]int) ([]report.Issue, int, []baseline.Move) {
	above := map[string]map[baseline.Entry]int{}
	modules, empty := map[string]bool{}, true
	for module, r := range b {
		modules[module], empty = true, empty && r.Empty()
	}
	if empty {
		return reported, 0, nil
	}
	for module, entries := range countEntries(counted, modules) {
		above[module] = b[module].Above(baseline.Counts{Violations: entries}).Violations
	}
	var left, hidden []report.Issue
	shown := map[string]map[baseline.Entry]int{}
	for _, is := range reported {
		module, e, ok := entryOf(is, modules)
		if ok && above[module][e] == 0 {
			hidden = append(hidden, is)
		} else {
			left = append(left, is)
			if ok {
				if shown[module] == nil {
					shown[module] = map[baseline.Entry]int{}
				}
				shown[module][e] = above[module][e]
			}
		}
	}
	var moves []baseline.Move
	for _, module := range slices.Sorted(maps.Keys(b)) {
		moves = append(moves, b[module].Moves(baseline.Counts{Violations: shown[module], Suppressions: unapproved[module]})...)
	}
	return left, len(report.Distinct(hidden)), moves
}

// stamp notes in the manifest what the records were read from.
func (b baselines) stamp(m *manifest) {
	var records []*baseline.Record
	for module, r := range b {
		records = append(append(records, r), r.Around...)
		// One that is gone is reported, also when no file of the run has it.
		var recorded []string
		for _, name := range r.Summarized() {
			recorded = append(recorded, filepath.Join(module, filepath.FromSlash(name)))
		}
		for _, a := range r.Around {
			for _, name := range a.Summarized() {
				recorded = append(recorded, filepath.Join(a.Root(), filepath.FromSlash(name)))
			}
		}
		for _, path := range recorded {
			if slices.Contains(m.Configs, path) {
				continue
			}
			if data, err := os.ReadFile(path); err != nil {
				m.RecordFiles = append(m.RecordFiles, fileStamp{Path: path, Size: -1})
			} else if fi, err := os.Stat(path); err == nil {
				m.RecordFiles = append(m.RecordFiles, fileStamp{Path: path, Size: fi.Size(), MTime: fi.ModTime().UnixNano(), Hash: contentHash(data)})
			}
		}
	}
	for _, r := range records {
		for _, d := range r.Dirs {
			m.RecordDirs = append(m.RecordDirs, dirStamp{d.Path, d.Info.ModTime().UnixNano()})
		}
		for _, f := range r.Files {
			m.RecordFiles = append(m.RecordFiles, fileStamp{Path: f.Path, Size: f.Info.Size(), MTime: f.Info.ModTime().UnixNano(), Hash: cache.NewHasher("file").Bytes(f.Data).Sum()})
		}
		for _, path := range r.Absent {
			m.RecordFiles = append(m.RecordFiles, fileStamp{Path: path, Size: -1})
		}
	}
}

// entryOf returns the entry that the baseline counts a finding in, and the
// directory of its module, one of modules. It is false for a finding of
// another module, and for one that no baseline holds: code that does not
// compile, and `shadow`, which is not shown and fails nothing.
func entryOf(is report.Issue, modules map[string]bool) (string, baseline.Entry, bool) {
	if is.Linter == "typecheck" || is.Level != "error" && is.Level != "warn" {
		return "", baseline.Entry{}, false
	}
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

// countEntries counts the findings of each entry, by module. The variants of a
// package repeat those of the files they share.
func countEntries(issues []report.Issue, modules map[string]bool) map[string]map[baseline.Entry]int {
	out := map[string]map[baseline.Entry]int{}
	for _, is := range report.Distinct(issues) {
		if module, e, ok := entryOf(is, modules); ok {
			if out[module] == nil {
				out[module] = map[baseline.Entry]int{}
			}
			out[module][e]++
		}
	}
	return out
}

// Entries counts the findings of a run with Compare by the entries of the
// baseline, for the directory of each main module.
func (r *Result) Entries() map[string]map[baseline.Entry]int {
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
		return report.Place{Dir: dir, Decl: baseline.FileMark + filepath.Base(pos.Filename)} // go.mod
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
