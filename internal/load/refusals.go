package load

import (
	"fmt"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/golyze/golyze/internal/lazyregexp"
)

// Refusal is an error that go list has for a package with Go files.
type Refusal struct {
	// At is where go puts it, in Package.Sources. Without a Line it is about the
	// file, and without a Filename about the whole package.
	At   token.Position
	Text string
}

const importCycle = "import cycle not allowed"

// reportedApart reports whether golyze finds an error of p without go's help, and
// reports it at a better place. All others are kept, since go build stops at every
// error of go list.
func reportedApart(p *Package, text string) bool {
	return strings.HasPrefix(text, importCycle) || // see refuseCycles
		strings.HasPrefix(text, "found packages ") || // an error of go/types, or StrayTest
		strings.HasPrefix(text, "use of cgo in test ") && !p.Untested // an error at the import
}

// placeInText is what follows the name of the file in an error of go/build.
var placeInText = lazyregexp.New(`(?s)^(?::(\d+):(\d+))?: (.*)$`)

// placeErrors sets Package.Refusals. env is go env of the listing.
func (g *Graph) placeErrors(o Options, env map[string]string) {
	cwd, err := goCwd(o)
	if err != nil {
		return
	}
	modules := sync.OnceValue(func() ModuleInputs { return ReadModuleInputs(o, env) })
	for _, l := range g.listed {
		p := g.ByID[l.ImportPath]
		if l.Error == nil {
			continue
		}
		if len(p.Sources) == 0 { // reported at its imports (see Stated)
			p.errorAt, _ = positionOf(l.Error.Pos, cwd)
			if p.notFound() {
				p.undownloaded = p.undownloadedFrom(modules(), ModCacheOf(env))
			}
			continue
		}
		if reportedApart(p, l.Error.Err) {
			continue
		}
		for q, r := range g.place(p, l.Error.Pos, l.Error.Err, cwd) {
			// Copies of a package can have the same error.
			if !slices.Contains(q.Refusals, r) {
				q.Refusals = append(q.Refusals, r)
			}
		}
	}
	g.passOn()
}

// place returns the packages that an error of p is to be reported in: p, or those
// that import p when go puts it in a file of theirs, as it does for an error about
// how p is imported. at is relative to cwd.
func (g *Graph) place(p *Package, at, text, cwd string) map[*Package]Refusal {
	// go/build has the place of an error, or only the file, in the text. Then at is
	// that of an import of p, or empty.
	text = strings.TrimPrefix(text, p.Dir+string(filepath.Separator))
	for _, f := range p.Sources {
		rest, ok := strings.CutPrefix(text, filepath.Base(f))
		if m := placeInText.Get().FindStringSubmatch(rest); ok && m != nil {
			r := Refusal{token.Position{Filename: f}, m[3]}
			r.At.Line, _ = strconv.Atoi(m[1])
			r.At.Column, _ = strconv.Atoi(m[2])
			return map[*Package]Refusal{p: r}
		}
	}
	pos, ok := positionOf(at, cwd)
	if !ok {
		return map[*Package]Refusal{p: {Text: text}}
	}
	name := pos.Filename
	if pos.Filename = p.source(name); pos.Filename != "" {
		return map[*Package]Refusal{p: {pos, text}}
	}
	in := map[*Package]Refusal{}
	for _, q := range g.Packages {
		if !slices.Contains(q.Imports, p) {
			continue
		}
		if pos.Filename = q.source(name); pos.Filename != "" {
			in[q] = Refusal{pos, text}
		}
	}
	if len(in) == 0 {
		pos.Filename = name
		in[p] = Refusal{Text: shortPosition(pos) + text}
	}
	return in
}

// shortPosition is what stands in front of an error in a message about another
// file. It has no directory: the text is in the cache, which checkouts share.
func shortPosition(pos token.Position) string {
	if pos.Line == 0 {
		return ""
	}
	return fmt.Sprintf("%s:%d:%d: ", filepath.Base(pos.Filename), pos.Line, pos.Column)
}

// passed is what a package that go cannot build passes to those that import it, as
// a package with a syntax error does in the type check (see Stated).
type passed struct{ why, in, undownloaded string }

// passOn sets Package.passes. go build stops at an error of any package that a
// target needs, and only the targets report one of their own.
func (g *Graph) passOn() {
	for _, p := range g.Packages { // in dependency order
		p.passes = p.brokenBy()
		if p.passes.why == "" {
			for _, d := range p.Imports {
				// One that nothing reports must not stand behind one that is.
				if d.passes.why != "" && (p.passes.why == "" || p.passes.in != "" && d.passes.in == "") {
					p.passes = d.passes
				}
			}
		}
		if p.passes.why != "" && p.Reported {
			p.passes.in += p.Dir + "\x00"
		}
	}
}

// ImportsBroken reports whether an import of p has Stated.Broken.
func (p *Package) ImportsBroken() bool {
	return slices.ContainsFunc(p.Imports, func(d *Package) bool { return d.passes.why != "" })
}

// brokenBy says why go cannot build p, for a reason in p itself, if there is one.
func (p *Package) brokenBy() passed {
	why, undownloaded := "", ""
	switch {
	case len(p.Sources) == 0:
		return passed{} // see Stated.Unbuilt
	case len(p.Refusals) > 0:
		why = shortPosition(p.Refusals[0].At) + p.Refusals[0].Text
	case len(p.Errors) > 0 && reportedApart(p, p.Errors[0]) && !strings.HasPrefix(p.Errors[0], importCycle):
		why = p.Errors[0]
	default:
		i := slices.IndexFunc(p.Imports, func(d *Package) bool { return len(d.Sources) == 0 })
		if i < 0 {
			return passed{}
		}
		d := p.Imports[i]
		undownloaded = d.undownloaded
		if at := d.errorAt; at.Line > 0 && p.source(at.Filename) != "" {
			why = shortPosition(at)
		}
		why += d.unbuilt()
	}
	return passed{why: p.PkgPath + " does not build: " + why, undownloaded: undownloaded}
}

// Unlisted reports whether go gave up on p before it looked at its imports, as it
// does for the name of a file. Refusals[0] then says why.
func (p *Package) Unlisted() bool {
	if len(p.Refusals) == 0 {
		return false
	}
	for path := range p.ImportMap {
		if path != "C" && path != "unsafe" && p.Import(path) == nil && p.refused[path] == "" {
			return true
		}
	}
	return false
}

// source returns the one of p.Sources that is the file name, or "".
func (p *Package) source(name string) string {
	if slices.Contains(p.Sources, name) {
		return name
	}
	fi, err := os.Stat(name)
	if err != nil {
		return ""
	}
	i := slices.IndexFunc(p.Sources, func(f string) bool {
		other, err := os.Stat(f)
		return err == nil && os.SameFile(fi, other)
	})
	if i < 0 {
		return ""
	}
	return p.Sources[i]
}

// positionOf reads a position of go list, which is relative to cwd.
func positionOf(at, cwd string) (token.Position, bool) {
	rest, column, ok := cutNumber(at)
	name, line, ok2 := cutNumber(rest)
	if !ok || !ok2 {
		return token.Position{}, false
	}
	if !filepath.IsAbs(name) {
		name = filepath.Join(cwd, name)
	}
	return token.Position{Filename: name, Line: line, Column: column}, true
}

// cutNumber cuts the number after the last colon off s.
func cutNumber(s string) (rest string, n int, ok bool) {
	rest, number, ok := strings.CutLast(s, ":")
	n, err := strconv.Atoi(number)
	return rest, n, ok && err == nil
}
