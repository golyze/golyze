package load

import (
	"fmt"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Refusal is an error that go list has for a package with Go files.
type Refusal struct {
	// At is where go puts it, in Package.Sources. Without a Line it is about the
	// file, and without a Filename about the whole package.
	At   token.Position
	Text string
}

// reportedApart reports whether golyze finds an error of p without go's help, and
// reports it at a better place. All others are kept, since go build stops at every
// error of go list.
func reportedApart(p *Package, text string) bool {
	return strings.HasPrefix(text, "import cycle not allowed") || // see refuseCycles
		strings.HasPrefix(text, "found packages ") || // an error of go/types, or StrayTest
		strings.HasPrefix(text, "use of cgo in test ") && !p.Untested // an error at the import
}

// placeInText is what follows the name of the file in an error of go/build.
var placeInText = regexp.MustCompile(`(?s)^(?::(\d+):(\d+))?: (.*)$`)

// placeErrors sets Package.Refusals.
func (g *Graph) placeErrors(o Options) {
	cwd, err := goCwd(o)
	if err != nil {
		return
	}
	for _, l := range g.listed {
		p := g.ByID[l.ImportPath]
		// What is wrong with a package without files is said at its imports (see
		// Stated).
		if l.Error == nil || len(p.Sources) == 0 || reportedApart(p, l.Error.Err) {
			continue
		}
		for q, r := range g.place(p, l.Error.Pos, l.Error.Err, cwd) {
			// Copies of a package can have the same error.
			if !slices.Contains(q.Refusals, r) {
				q.Refusals = append(q.Refusals, r)
			}
		}
	}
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
		if m := placeInText.FindStringSubmatch(rest); ok && m != nil {
			r := Refusal{token.Position{Filename: f}, m[3]}
			r.At.Line, _ = strconv.Atoi(m[1])
			r.At.Column, _ = strconv.Atoi(m[2])
			return map[*Package]Refusal{p: r}
		}
	}
	rest, column, ok := cutNumber(at)
	name, line, ok2 := cutNumber(rest)
	if !ok || !ok2 {
		return map[*Package]Refusal{p: {Text: text}}
	}
	if !filepath.IsAbs(name) {
		name = filepath.Join(cwd, name)
	}
	if f := p.source(name); f != "" {
		return map[*Package]Refusal{p: {token.Position{Filename: f, Line: line, Column: column}, text}}
	}
	in := map[*Package]Refusal{}
	for _, q := range g.Packages {
		if !slices.Contains(q.Imports, p) {
			continue
		}
		if f := q.source(name); f != "" {
			in[q] = Refusal{token.Position{Filename: f, Line: line, Column: column}, text}
		}
	}
	if len(in) == 0 {
		in[p] = Refusal{Text: fmt.Sprintf("%s:%d:%d: %s", filepath.Base(name), line, column, text)}
	}
	return in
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

// cutNumber cuts the number after the last colon off s.
func cutNumber(s string) (rest string, n int, ok bool) {
	rest, number, ok := strings.CutLast(s, ":")
	n, err := strconv.Atoi(number)
	return rest, n, ok && err == nil
}
