package cli

import (
	"cmp"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/engine"
	"github.com/golyze/golyze/internal/load"
	"github.com/golyze/golyze/internal/report"
)

// movedPackage is a package that the change moved, by the names of its directories in
// the repository. files has the names that its Go files had, by those that they have.
type movedPackage struct {
	from, to string
	files    map[string]string
}

// movedCode lists the packages that rules at warning or error are lower for only
// because of where the change moved them.
func (w *weakerChange) movedCode() error {
	packages, err := w.movedPackages()
	if err != nil {
		return err
	}
	var order []report.Weaker // without the packages
	moves := map[report.Weaker][][2]string{}
	for _, p := range packages {
		from, to := w.dirNow(p.from), w.dirNow(p.to)
		module := w.b.lintedAbove(to)
		if module == "" || nestedIn(module, to) || !checks(module, to) || !w.checkedBefore(p.from) {
			continue
		}
		old, err := w.levelsAt(from, p.from)
		if err != nil {
			return err
		}
		now, err := w.levelsAt(to, p.to)
		if err != nil {
			return err
		}
		c, err := w.o.Configs.In(from)
		if err != nil {
			return err
		}
		ids, lower := c.Enabled(), engine.LowerLevels{}
		for name, was := range p.files {
			levels := lowerLevels(ids, old, path.Base(was), now, path.Base(name))
			// Generated Go files are checked in neither place.
			if len(levels) > 0 && !engine.GeneratedFile(filepath.Join(to, path.Base(name))) {
				lower.Add(levels)
			}
		}
		if len(lower) == 0 {
			continue
		}
		file := cmp.Or(w.o.Configs.Path(from), w.o.Configs.Path(to))
		if !filepath.IsAbs(file) {
			file = filepath.Join(w.o.Dir, file)
		}
		line := report.Weaker{Pos: report.Position{Filename: file, Line: 1, Column: 1}}
		line.Rule, line.Text = lower.Text()
		if moves[line] == nil {
			order = append(order, line)
		}
		if move := w.wholeMove(p); !slices.Contains(moves[line], move) {
			moves[line] = append(moves[line], move)
		}
	}
	for _, line := range order {
		text := moves[line][0][0] + " moved to " + moves[line][0][1]
		if n := len(moves[line]) - 1; n > 0 {
			text += " and " + count(n, "other package") + " moved too"
		}
		line.Text = text + ": " + line.Text
		w.out = append(w.out, line)
	}
	return nil
}

// configured is a directory with the configuration that applies in it.
type configured struct {
	config *config.Config
	dir    string
}

// levelsAt returns the configurations of a directory of the repository, dir as the run
// spells it: the one now and, when the change touched any, the one at the reference. A
// directory that is not there has the one of those above it.
func (w *weakerChange) levelsAt(dir, name string) ([]configured, error) {
	c, err := w.o.Configs.In(dir)
	if err != nil || w.then == nil {
		return []configured{{c, dir}}, err
	}
	out := []configured{{c, dir}}
	then := w.then.Path(filepath.Join(w.repo.Root, filepath.FromSlash(name)))
	if w.o.Config == nil {
		c, err = w.was.In(then)
		return append(out, configured{c, then}), err
	}
	at := w.o.Config.Path
	if !filepath.IsAbs(at) {
		at = filepath.Join(w.o.Dir, at)
	}
	if at = w.then.Path(at); !config.Exists(at) {
		return out, nil
	}
	c, err = w.was.File(at)
	return append(out, configured{c, then}), err
}

// lowerLevels returns which of the rules are at warning or error for the file was in
// each of old and lower for the file name in each of now. With both the configurations
// as they were and as they are, that leaves out what the change did to one, which has a
// line of its own.
func lowerLevels(ids []string, old []configured, was string, now []configured, name string) engine.LowerLevels {
	in := func(places []configured, name string) (levels []func(id string) config.Level) {
		for _, p := range places {
			file := filepath.Join(p.dir, name)
			ignored, overrides := p.config.Ignored(file), p.config.Matching(file)
			levels = append(levels, func(id string) config.Level {
				if ignored {
					return config.Off
				}
				return p.config.LevelIn(id, overrides)
			})
		}
		return levels
	}
	from, to := in(old, was), in(now, name)
	out := engine.LowerLevels{}
	for _, id := range ids {
		before, after := config.Error, config.Off
		for _, level := range from {
			before = min(before, level(id))
		}
		for _, level := range to {
			after = max(after, level(id))
		}
		if before >= config.Warning && after < before {
			out[id] = engine.LowerLevel{From: before, To: after}
		}
	}
	return out
}

// dirNow returns a directory of the repository as the run spells it, also when it is gone.
func (w *weakerChange) dirNow(name string) string {
	return w.b.spelled(w.repo, filepath.Join(w.repo.Root, filepath.FromSlash(name)))
}

// checkedBefore reports whether a run looked into a directory at the reference.
func (w *weakerChange) checkedBefore(name string) bool {
	dir := w.dirNow(name)
	if w.then != nil {
		dir = w.then.Path(filepath.Join(w.repo.Root, filepath.FromSlash(name)))
	}
	module := load.ModuleRoot(dir)
	return module != "" && checks(module, dir)
}

// wholeMove returns the directories of a package, or those of the same name above them
// when no Go files are left below the old one, as for the packages of a module that moved.
func (w *weakerChange) wholeMove(p movedPackage) [2]string {
	from, to := p.from, p.to
	for path.Base(from) == path.Base(to) {
		above, now := path.Dir(from), path.Dir(to)
		if above == "." || path.Base(above) != path.Base(now) {
			break
		}
		if hasGoFilesBelow(w.repo.Root, filepath.Join(w.repo.Root, filepath.FromSlash(above))) {
			break
		}
		from, to = above, now
	}
	return [2]string{from, to}
}

// movedPackages returns the packages that git takes for moved, and those that the
// change also rewrote so far that it does not.
func (w *weakerChange) movedPackages() ([]movedPackage, error) {
	added, came := map[string][]string{}, map[string][]string{} // by directory
	for _, name := range w.diff.Changed() {
		if path.Ext(name) != ".go" {
			continue
		}
		if old := w.diff.Old(name); old == "" {
			added[path.Dir(name)] = append(added[path.Dir(name)], name)
		} else if old != name {
			came[path.Dir(name)] = append(came[path.Dir(name)], name)
		}
	}
	gone := map[string]bool{}
	for _, name := range w.diff.Removed() {
		if path.Ext(name) == ".go" {
			gone[path.Dir(name)] = true
		}
	}
	if len(gone) == 0 || len(added)+len(came) == 0 {
		return nil, nil
	}
	places, err := w.repo.PlacesNow(w.ref, w.diff)
	if err != nil {
		return nil, err
	}
	var out []movedPackage
	var left []string // packages that are gone
	for from := range gone {
		at, ok := places.Packages[filepath.Join(w.repo.Root, filepath.FromSlash(from))]
		if !ok {
			if len(goFiles(filepath.Join(w.repo.Root, filepath.FromSlash(from)))) == 0 {
				left = append(left, from)
			}
			continue
		}
		rel, err := filepath.Rel(w.repo.Root, at)
		if err != nil {
			return nil, err
		}
		p := movedPackage{from, filepath.ToSlash(rel), map[string]string{}}
		for _, name := range came[p.to] {
			if old := w.diff.Old(name); path.Dir(old) == from {
				p.files[name] = old
			}
		}
		if len(p.files) == 0 {
			p.files = sameNames(added[p.to], from)
		}
		out = append(out, p)
	}
	rewritten, err := w.rewritten(left, added, gone)
	if err != nil {
		return nil, err
	}
	out = append(out, rewritten...)
	slices.SortFunc(out, func(a, b movedPackage) int { return cmp.Or(cmp.Compare(a.from, b.from), cmp.Compare(a.to, b.to)) })
	return out, nil
}

// sameNames has the files of a package under the names that they would have in from.
func sameNames(names []string, from string) map[string]string {
	out := map[string]string{}
	for _, name := range names {
		out[name] = path.Join(from, path.Base(name))
	}
	return out
}

// rewritten pairs the packages that are gone with new ones in a directory of the same
// name that have at least half of their declarations. One that fits several is left
// out, as nothing tells which of them it became.
func (w *weakerChange) rewritten(left []string, added map[string][]string, gone map[string]bool) ([]movedPackage, error) {
	fits := map[string][]string{} // new directory → those that are gone
	fit := map[string]int{}       // the reverse, as a number
	for _, from := range left {
		var had map[string]bool
		for to := range added {
			if path.Base(to) != path.Base(from) || from == "." || gone[to] {
				continue
			}
			now := goFiles(filepath.Join(w.repo.Root, filepath.FromSlash(to)))
			if len(now) != len(added[to]) {
				continue // there was a package before
			}
			if had == nil {
				files, err := w.repo.FilesAt(w.ref, filepath.Join(w.repo.Root, filepath.FromSlash(from)))
				if err != nil {
					return nil, err
				}
				had = map[string]bool{}
				for name, data := range files {
					if path.Ext(name) == ".go" && !strings.Contains(name, "/") {
						declared(had, data)
					}
				}
			}
			has := map[string]bool{}
			for _, file := range now {
				if data, err := os.ReadFile(file); err == nil {
					declared(has, data)
				}
			}
			kept := 0
			for name := range had {
				if has[name] {
					kept++
				}
			}
			if kept > 0 && kept*2 >= len(had) {
				fits[to] = append(fits[to], from)
				fit[from]++
			}
		}
	}
	var out []movedPackage
	for to, from := range fits {
		if len(from) == 1 && fit[from[0]] == 1 {
			out = append(out, movedPackage{from[0], to, sameNames(added[to], from[0])})
		}
	}
	return out, nil
}

func goFiles(dir string) []string {
	var out []string
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if filepath.Ext(e.Name()) == ".go" {
			out = append(out, filepath.Join(dir, e.Name()))
		}
	}
	return out
}

// declared adds the names that a Go file declares at its top level, methods with their
// type. An error in the file ends it early.
func declared(names map[string]bool, src []byte) {
	f, _ := parser.ParseFile(token.NewFileSet(), "", src, parser.SkipObjectResolution)
	if f == nil {
		return
	}
	add := func(name string) {
		if name != "_" && name != "init" {
			names[name] = true
		}
	}
	for _, d := range f.Decls {
		switch d := d.(type) {
		case *ast.FuncDecl:
			name := d.Name.Name
			if d.Recv != nil && len(d.Recv.List) > 0 {
				of := d.Recv.List[0].Type
				if p, ok := of.(*ast.StarExpr); ok {
					of = p.X
				}
				switch t := of.(type) {
				case *ast.IndexExpr:
					of = t.X
				case *ast.IndexListExpr:
					of = t.X
				}
				if t, ok := of.(*ast.Ident); ok {
					name = t.Name + "." + name
				}
			}
			add(name)
		case *ast.GenDecl:
			for _, spec := range d.Specs {
				switch s := spec.(type) {
				case *ast.TypeSpec:
					add(s.Name.Name)
				case *ast.ValueSpec:
					for _, name := range s.Names {
						add(name.Name)
					}
				}
			}
		}
	}
}
