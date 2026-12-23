package engine

import (
	"bytes"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"slices"
	"strings"

	"github.com/golyze/golyze/internal/baseline"
	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/linters"
	"github.com/golyze/golyze/internal/load"
	"github.com/golyze/golyze/internal/report"
	"github.com/golyze/golyze/internal/suppress"
)

// leftOutSuppressions lists the suppressions in the files that the build leaves
// out, of the packages that have one of found. Files of several builds can
// declare the same name, as open_linux.go and open_windows.go do with Open, and
// share its entry: a run that counts only its own build finds no more there than
// was approved for the other. A comparison needs those of all main modules, since
// a change can make two declarations share an entry.
func leftOutSuppressions(o Options, s *scope, l *config.Lookup, g *load.Graph, found []Suppression) []Suppression {
	dirs := map[string]bool{}
	for _, f := range found {
		if f.On() {
			dirs[f.Place.Dir] = true
		}
	}
	if len(dirs) == 0 && !o.Compare {
		return nil
	}
	var out []Suppression
	read, seen := readOverlaid(o.Overlay), map[string]bool{}
	for _, p := range g.Packages {
		wanted := dirs[p.Dir] || o.Compare && p.Module != nil && p.Module.Main
		if !wanted || len(p.Ignored) == 0 {
			continue
		}
		c, err := l.In(p.Dir)
		if err != nil {
			continue
		}
		for _, name := range p.Ignored {
			base := filepath.Base(name)
			if seen[name] || filepath.Ext(name) != ".go" || strings.HasPrefix(base, "_") || strings.HasPrefix(base, ".") || c.Ignored(name) {
				continue
			}
			seen[name] = true
			src, err := read(name)
			if err != nil || !bytes.Contains(src, []byte("golyze:ignore")) {
				continue
			}
			fset := token.NewFileSet()
			f, err := parser.ParseFile(fset, name, src, parser.ParseComments|parser.SkipObjectResolution)
			if err != nil || ast.IsGenerated(f) {
				continue
			}
			decls, level := baseline.DeclsOf(fset, f, name), c.LevelFor(linters.NewSuppression, name).String()
			for _, comment := range (&suppressions{scope: s, config: c}).check(suppress.Parse(fset, f)) {
				if len(comment.Problems) > 0 {
					continue
				}
				for _, r := range comment.Rules {
					place := report.Place{Dir: p.Dir, Decl: decls.At(r.Pos.Line, r.Pos.Column), ExternalTest: decls.Test}
					if comment.WholeFile {
						place.Decl = baseline.WholeFile(name)
					}
					out = append(out, Suppression{Pos: r.Pos, Rule: r.ID, Reason: comment.Reason, Level: level, Place: place, LeftOut: true})
				}
			}
		}
	}
	return out
}

// OfTheBuild leaves out the suppressions in files that the build leaves out,
// except those that share an entry with one in a file of the build.
func OfTheBuild(found []Suppression) []Suppression {
	type entry struct {
		place report.Place
		rule  string
	}
	entries := map[entry]bool{}
	for _, s := range found {
		if !s.LeftOut {
			entries[entry{s.Place, s.Rule}] = true
		}
	}
	return slices.DeleteFunc(slices.Clone(found), func(s Suppression) bool { return !entries[entry{s.Place, s.Rule}] })
}

func onlyOn(found []Suppression) []Suppression {
	return slices.DeleteFunc(slices.Clone(found), func(s Suppression) bool { return !s.On() })
}
