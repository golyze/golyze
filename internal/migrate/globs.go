package migrate

import (
	"io/fs"
	"path"
	"path/filepath"
	"regexp"
	"regexp/syntax"
	"slices"
	"strings"

	"github.com/golyze/golyze/internal/config"
)

// maxGlobs bounds the globs one regular expression becomes; past it, the
// result would be harder to read than the report line.
const maxGlobs = 64

// A goFile is a file golyze can report on: a Go file or a go.mod.
type goFile struct {
	path string
	base string // relative to the directory golangci-lint matches paths from
	out  string // relative to golyze.yaml
}

// goFiles lists the files under golyze.yaml's directory or, when that is not
// a parent of the golangci-lint configuration's, under the latter. The
// directories and files go list skips are left out.
func goFiles(o Options, base string) ([]goFile, error) {
	if o.ConfigDir == "" {
		return nil, nil
	}
	root := o.ConfigDir
	if rel, err := filepath.Rel(o.OutDir, o.ConfigDir); err == nil && filepath.IsLocal(rel) {
		root = o.OutDir
	}
	var out []goFile
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if p == root {
				return err
			}
			return nil // a directory without read permission holds no package either
		}
		name := d.Name()
		hidden := strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_")
		if d.IsDir() {
			if p != root && (name == "vendor" || name == "testdata" || hidden) {
				return filepath.SkipDir
			}
			return nil
		}
		if hidden || !strings.HasSuffix(p, ".go") && name != "go.mod" || !d.Type().IsRegular() {
			return nil
		}
		f := goFile{path: p}
		for _, r := range []struct {
			dir string
			to  *string
		}{{base, &f.base}, {o.OutDir, &f.out}} {
			rel, err := filepath.Rel(r.dir, p)
			if err != nil {
				return err
			}
			*r.to = filepath.ToSlash(rel)
		}
		out = append(out, f)
		return nil
	})
	return out, err
}

// pathSet is what a regular expression over paths selects.
type pathSet struct {
	globs []string // relative to golyze.yaml
	// everyGo: it matches every Go file. everyFile: go.mod as well.
	everyGo, everyFile bool
	// never: no Go file or go.mod can match, wherever it is.
	never bool
	// unseen: no file here matches, so nothing confirms the globs.
	unseen bool
}

// pathGlobs translates the regular expressions golangci-lint matches paths
// with into globs.
type pathGlobs struct {
	files []goFile
	// below is golyze.yaml's directory as seen from the directory
	// golangci-lint matches paths from, and above the reverse. Both are "."
	// when they are the same.
	below, above string
}

func newPathGlobs(o Options, base string) (*pathGlobs, error) {
	t := &pathGlobs{below: ".", above: "."}
	if o.ConfigDir == "" {
		return t, nil
	}
	var err error
	if t.files, err = goFiles(o, base); err != nil {
		return nil, err
	}
	if t.below, err = filepath.Rel(base, o.OutDir); err != nil {
		return nil, err
	}
	if t.above, err = filepath.Rel(o.OutDir, base); err != nil {
		return nil, err
	}
	t.below, t.above = filepath.ToSlash(t.below), filepath.ToSlash(t.above)
	return t, nil
}

// translate returns the globs that select what the expression selects, and
// false when globs cannot. It compares the two on the files here.
//
// The globs take a ".go" the expression has at its end for the end of the
// path. Unless exact is set, they can also be narrower than the expression in
// paths no file here has, which reads better: pkg/x.go becomes
// **/pkg/x.go although it also matches mypkg/x-go/y.go.
func (t *pathGlobs) translate(expr string, exact bool) (pathSet, bool, error) {
	re, err := regexp.Compile(expr)
	if err != nil {
		return pathSet{}, false, err
	}
	parsed, err := syntax.Parse(expr, syntax.Perl)
	if err != nil {
		return pathSet{}, false, err
	}
	alts, ok := expand(parsed.Simplify())
	if !ok {
		return pathSet{}, false, nil
	}
	match := func(f goFile) bool { return re.MatchString(f.base) }
	unseen := !slices.ContainsFunc(t.files, match)
	for _, goEnds := range []bool{true, false} {
		if s, ok := t.convert(alts, goEnds, exact || unseen); ok && t.same(s.globs, match) {
			s.unseen = unseen
			return s, true, nil
		}
	}
	return pathSet{}, false, nil
}

func (t *pathGlobs) convert(alts []pieces, goEnds, exact bool) (pathSet, bool) {
	s := pathSet{never: true}
	add := func(g string) {
		if !slices.Contains(s.globs, g) {
			s.globs = append(s.globs, g)
		}
	}
	for _, alt := range alts {
		p, possible, ok := wholePath(alt, goEnds)
		if !ok {
			return pathSet{}, false
		}
		if !possible {
			continue
		}
		s.never = false
		s.everyFile = s.everyFile || p.anything()
		s.everyGo = s.everyGo || s.everyFile || p[len(p)-1] == piece{lit, ".go"} && p[:len(p)-1].anything()
		if !exact {
			if g, ok := t.readable(p, goEnds); ok {
				add(g)
				continue
			}
		}
		for _, q := range p.strict() {
			q, possible, ok := t.rebase(q)
			if !ok {
				return pathSet{}, false
			}
			if !possible {
				continue
			}
			g, ok := q.glob()
			if !ok {
				return pathSet{}, false
			}
			add(g)
		}
		if len(s.globs) > maxGlobs {
			return pathSet{}, false
		}
	}
	s.globs = simplify(s.globs)
	return s, true
}

// readable returns a glob that is no wider than p and selects the same files
// here.
func (t *pathGlobs) readable(p pieces, goEnds bool) (string, bool) {
	re := p.regexp()
	match := func(f goFile) bool { return re.MatchString(f.base) }
	forms := []pieces{p.narrow(goEnds)}
	// Without a file, nothing says whether the text is whole segments.
	if slices.ContainsFunc(t.files, match) {
		forms = append([]pieces{forms[0].segments()}, forms...)
	}
	for _, q := range forms {
		q, possible, ok := t.rebase(q)
		if !ok || !possible {
			continue
		}
		if g, ok := q.glob(); ok && t.same([]string{g}, match) {
			return g, true
		}
	}
	return "", false
}

func (t *pathGlobs) same(globs []string, match func(goFile) bool) bool {
	compiled, err := config.CompileGlobs(globs)
	return err == nil && !slices.ContainsFunc(t.files, func(f goFile) bool {
		return config.MatchAny(compiled, f.out) != match(f)
	})
}

// overlap reports whether a file here matches both lists of globs.
func (t *pathGlobs) overlap(a, b []string) bool {
	x, errA := config.CompileGlobs(a)
	y, errB := config.CompileGlobs(b)
	return errA == nil && errB == nil && slices.ContainsFunc(t.files, func(f goFile) bool {
		return config.MatchAny(x, f.out) && config.MatchAny(y, f.out)
	})
}

// within reports whether every path that the globs a match is one that b
// match, whatever files there are. It finds this out for a directory and for
// the end of a name, and says false otherwise.
func within(a, b []string) bool {
	if slices.Equal(a, b) {
		return true
	}
	if slices.ContainsFunc(slices.Concat(a, b), func(g string) bool { return g[0] == '!' }) {
		return false
	}
	literal := func(s string) bool { return !strings.ContainsAny(s, "*?") }
	return !slices.ContainsFunc(a, func(g string) bool {
		return !slices.ContainsFunc(b, func(wide string) bool {
			if g == wide || wide == "**" {
				return true
			}
			if dir, ok := strings.CutSuffix(wide, "**"); ok && literal(dir) && strings.HasSuffix(dir, "/") {
				return strings.HasPrefix(g, dir)
			}
			name, ok := strings.CutPrefix(wide, "**/")
			if !ok {
				return false
			}
			if end, ok := strings.CutPrefix(name, "*"); ok {
				return literal(end) && strings.HasSuffix(g, end)
			}
			return literal(name) && (g == name || strings.HasSuffix(g, "/"+name))
		})
	})
}

// rebase turns a path relative to golangci-lint's directory into one relative
// to golyze.yaml; not possible means that no file below golyze.yaml has it.
// A path that can start anywhere stays as it is: the comparison with the
// files here settles whether that is right.
func (t *pathGlobs) rebase(p pieces) (q pieces, possible, ok bool) {
	if t.above == "." || p[0].kind == anyStar || p[0].kind == anyDirs {
		return p, true, true
	}
	if p[0].kind != lit {
		return nil, false, false
	}
	first := p[0].text
	if filepath.IsLocal(t.below) { // golyze.yaml is further down
		dir := t.below + "/"
		if rest, ok := strings.CutPrefix(first, dir); ok {
			return append(pieces{{lit, rest}}, p[1:]...).merge(), true, true
		}
		if strings.HasPrefix(dir, first) && len(p) > 1 {
			if p[1].kind == anyStar && len(p) == 2 {
				return p[1:], true, true
			}
			return nil, false, false
		}
		return nil, false, true
	}
	dir := t.above
	for {
		rest, up := strings.CutPrefix(first, "../")
		if !up {
			break
		}
		first, dir = rest, path.Join(dir, "..")
	}
	if dir != "." {
		first = dir + "/" + first
	}
	return append(pieces{{lit, first}}, p[1:]...).merge(), true, true
}

// simplify joins the globs for a name at the top and further down, and drops
// those that others cover.
func simplify(globs []string) []string {
	var joined []string
	for _, g := range globs {
		if rest, ok := strings.CutPrefix(g, "*/**/"); ok && slices.Contains(globs, rest) {
			joined = append(joined, "**/"+rest)
		} else if !slices.Contains(globs, "*/**/"+g) {
			joined = append(joined, g)
		}
	}
	return slices.DeleteFunc(slices.Clone(joined), func(g string) bool {
		return slices.ContainsFunc(joined, func(o string) bool {
			prefix, open := strings.CutSuffix(o, "**")
			return open && o != g && !strings.HasSuffix(prefix, "*") && strings.HasPrefix(g, prefix)
		})
	})
}

type pieceKind int

const (
	lit     pieceKind = iota // text
	anyChar                  // .
	segChar                  // [^/]
	segStar                  // [^/]*
	anyStar                  // .*
	anyPlus                  // .+
	anyDirs                  // (.*/)?
	begin                    // ^
	end                      // $
)

type piece struct {
	kind pieceKind
	text string
}

// pieces is one alternative of a regular expression, or, once begin and end
// are gone, the whole of the paths it matches.
type pieces []piece

// anything reports whether p matches every text of a character or more.
func (p pieces) anything() bool {
	open, needed := false, 0
	for _, t := range p {
		switch t.kind {
		case anyStar:
			open = true
		case anyPlus:
			open = true
			needed++
		case anyChar:
			needed++
		default:
			return false
		}
	}
	return open && needed <= 1
}

// expand lists the alternatives of a regular expression, and reports false
// when it holds something no glob has.
func expand(re *syntax.Regexp) ([]pieces, bool) {
	one := func(k pieceKind) ([]pieces, bool) { return []pieces{{{kind: k}}}, true }
	switch re.Op {
	case syntax.OpEmptyMatch:
		return []pieces{nil}, true
	case syntax.OpNoMatch:
		return nil, true
	case syntax.OpLiteral:
		s := string(re.Rune)
		if re.Flags&syntax.FoldCase != 0 && strings.ToLower(s) != strings.ToUpper(s) {
			return nil, false
		}
		return []pieces{{{lit, s}}}, true
	case syntax.OpBeginText:
		return one(begin)
	case syntax.OpEndText:
		return one(end)
	case syntax.OpAnyChar, syntax.OpAnyCharNotNL:
		return one(anyChar)
	case syntax.OpCharClass:
		if notSlash(re) {
			return one(segChar)
		}
		var out []pieces
		for i := 0; i < len(re.Rune); i += 2 {
			for r := re.Rune[i]; r <= re.Rune[i+1]; r++ {
				if len(out) == 8 {
					return nil, false
				}
				// Windows' separator, written for golangci-lint runs there.
				if r != '\\' {
					out = append(out, pieces{{lit, string(r)}})
				}
			}
		}
		return out, true
	case syntax.OpCapture:
		return expand(re.Sub[0])
	case syntax.OpQuest:
		out, ok := expand(re.Sub[0])
		return append([]pieces{nil}, out...), ok
	case syntax.OpStar, syntax.OpPlus:
		plus := re.Op == syntax.OpPlus
		sub, ok := expand(re.Sub[0])
		if !ok || len(sub) != 1 || len(sub[0]) != 1 {
			return nil, false
		}
		switch t := sub[0][0]; {
		case t.kind == anyChar && plus:
			return one(anyPlus)
		case t.kind == anyChar:
			return one(anyStar)
		case t.kind == segChar && plus:
			return []pieces{{t, {kind: segStar}}}, true
		case t.kind == segChar:
			return one(segStar)
		case t.kind == lit && t.text == "/": // never twice in a row
			if plus {
				return sub, true
			}
			return []pieces{nil, sub[0]}, true
		}
		return nil, false
	case syntax.OpAlternate:
		var out []pieces
		for _, sub := range re.Sub {
			alts, ok := expand(sub)
			if !ok {
				return nil, false
			}
			out = append(out, alts...)
		}
		return out, len(out) <= maxGlobs
	case syntax.OpConcat:
		out := []pieces{nil}
		for _, sub := range re.Sub {
			alts, ok := expand(sub)
			if !ok || len(out)*len(alts) > maxGlobs {
				return nil, false
			}
			var next []pieces
			for _, head := range out {
				for _, tail := range alts {
					next = append(next, slices.Concat(head, tail))
				}
			}
			out = next
		}
		return out, true
	}
	return nil, false
}

// notSlash reports whether the class is [^/].
func notSlash(re *syntax.Regexp) bool {
	return slices.Equal(re.Rune, []rune{0, '/' - 1, '/' + 1, '\U0010FFFF'})
}

// wholePath turns an alternative, which matches anywhere in a path, into the
// paths it matches. A path has no empty segment and ends in ".go" or
// "go.mod". With goEnds, nothing follows a ".go", so directories named like
// Go files are left out.
func wholePath(alt pieces, goEnds bool) (p pieces, possible, ok bool) {
	for len(alt) > 0 && alt[0].kind == begin {
		alt, p = alt[1:], pieces{{lit, ""}}
	}
	if p == nil {
		p = pieces{{kind: anyStar}}
	}
	closed := false
	for len(alt) > 0 && alt[len(alt)-1].kind == end {
		alt, closed = alt[:len(alt)-1], true
	}
	for _, t := range alt {
		if t.kind == begin || t.kind == end {
			return nil, false, false
		}
	}
	p = append(p, alt...)
	if !closed {
		p = append(p, piece{kind: anyStar})
	}
	p = p.merge()
	if goEnds {
		p = p.closeGo()
	}
	return p, p.possible(), true
}

// closeGo drops what may follow a ".go".
func (p pieces) closeGo() pieces {
	if n := len(p); n > 1 && p[n-1].kind == anyStar && p[n-2].kind == lit && strings.HasSuffix(p[n-2].text, ".go") {
		return p[:n-1]
	}
	return p
}

// merge joins neighbors and drops empty literals.
func (p pieces) merge() pieces {
	var out pieces
	for _, t := range p {
		if t.kind == lit && t.text == "" {
			continue
		}
		if len(out) > 0 {
			last := &out[len(out)-1]
			open := func(k pieceKind) bool { return k == segStar || k == anyStar || k == anyPlus }
			switch {
			case last.kind == lit && t.kind == lit:
				last.text += t.text
				continue
			case last.kind == segStar && open(t.kind), last.kind == anyStar && t.kind == anyPlus:
				last.kind = t.kind
				continue
			case last.kind == anyStar && open(t.kind), last.kind == anyPlus && (t.kind == segStar || t.kind == anyStar):
				continue
			}
		}
		out = append(out, t)
	}
	if out == nil {
		return pieces{{lit, ""}}
	}
	return slices.Clone(out)
}

func (p pieces) possible() bool {
	for _, t := range p {
		if t.kind == lit && strings.Contains(t.text, "//") {
			return false
		}
	}
	if p[0].kind == lit && (p[0].text == "" || p[0].text[0] == '/') {
		return false
	}
	last := p[len(p)-1]
	if last.kind != lit {
		return true
	}
	return slices.ContainsFunc([]string{".go", "go.mod"}, func(s string) bool {
		return strings.HasSuffix(last.text, s) || len(p) > 1 && strings.HasSuffix(s, last.text)
	})
}

// segmentStart reports whether the piece at i starts a path segment.
func (p pieces) segmentStart(i int) bool {
	return i == 0 || p[i-1].kind == anyDirs || p[i-1].kind == lit && strings.HasSuffix(p[i-1].text, "/")
}

// beforeSlash reports whether a slash follows the piece at i.
func (p pieces) beforeSlash(i int) bool {
	return i+1 < len(p) && p[i+1].kind == lit && p[i+1].text[0] == '/'
}

// strict replaces . and .+, which can match a slash, with what globs have:
// one path for the slash and one for everything else. A slash that would
// leave an empty segment is left out. So is the case of .+ matching at least
// one character where the path or segment would otherwise be empty or start
// with "." or "_", which go list skips.
func (p pieces) strict() []pieces {
	i := slices.IndexFunc(p, func(t piece) bool { return t.kind == anyChar || t.kind == anyPlus })
	if i < 0 {
		return []pieces{p}
	}
	last := i == len(p)-1
	with := func(ts ...piece) []pieces {
		q := slices.Concat(p[:i], ts, p[i+1:]).merge()
		if !q.possible() {
			return nil
		}
		return q.strict()
	}
	if p[i].kind == anyPlus {
		if p.segmentStart(i) && (last || p[i+1].kind == lit && strings.ContainsRune("/._", rune(p[i+1].text[0]))) {
			return with(piece{kind: anyStar})
		}
		out := with(piece{kind: segChar}, piece{kind: anyStar})
		if !p.segmentStart(i) {
			out = append(out, with(piece{lit, "/"}, piece{kind: anyStar})...)
		}
		return out
	}
	out := with(piece{kind: segChar})
	if !last && !p.segmentStart(i) && !p.beforeSlash(i) {
		out = append(out, with(piece{lit, "/"})...)
	}
	return out
}

// narrow reads p the way it was most likely meant: a . next to text as that
// character, and wildcards inside a segment as staying in it.
func (p pieces) narrow(goEnds bool) pieces {
	var out pieces
	for i, t := range p {
		inside := !p.segmentStart(i) && i+1 < len(p) && !p.beforeSlash(i)
		switch {
		case t.kind == anyChar && (i > 0 && p[i-1].kind == lit || i+1 < len(p) && p[i+1].kind == lit):
			out = append(out, piece{lit, "."})
		case t.kind == anyChar:
			out = append(out, piece{kind: segChar})
		case t.kind == anyStar && inside:
			out = append(out, piece{kind: segStar})
		case t.kind == anyPlus && inside:
			out = append(out, piece{kind: segChar}, piece{kind: segStar})
		default:
			out = append(out, t)
		}
	}
	out = out.merge()
	if goEnds {
		out = out.closeGo()
	}
	if qs := out.strict(); len(qs) == 1 {
		return qs[0]
	}
	return p
}

// segments reads text at an open end of p as whole path segments.
func (p pieces) segments() pieces {
	p = slices.Clone(p)
	if len(p) > 1 && p[0].kind == anyStar && p[1].kind == lit && p[1].text[0] != '/' {
		p[0].kind = anyDirs
	}
	if n := len(p); n > 1 && p[n-1].kind == anyStar && p[n-2].kind == lit && !strings.HasSuffix(p[n-2].text, "/") {
		p[n-2].text += "/"
	}
	return p
}

// regexp matches the whole of the paths p is.
func (p pieces) regexp() *regexp.Regexp {
	return regexp.MustCompile("(?s)^" + p.source() + "$")
}

// source writes p as a regular expression again.
func (p pieces) source() string {
	var b strings.Builder
	for _, t := range p {
		switch t.kind {
		case begin:
			b.WriteString("^")
		case end:
			b.WriteString("$")
		case lit:
			b.WriteString(regexp.QuoteMeta(t.text))
		case anyChar:
			b.WriteString(".")
		case segChar:
			b.WriteString("[^/]")
		case segStar:
			b.WriteString("[^/]*")
		case anyStar:
			b.WriteString(".*")
		case anyPlus:
			b.WriteString(".+")
		case anyDirs:
			b.WriteString("(?:.*/)?")
		}
	}
	return b.String()
}

// glob writes p, which holds no . or .+, as a glob of golyze.yaml.
func (p pieces) glob() (string, bool) {
	var b strings.Builder
	for i, t := range p {
		switch t.kind {
		case lit:
			if strings.ContainsAny(t.text, "*?") {
				return "", false
			}
			b.WriteString(t.text)
		case segChar:
			b.WriteString("?")
		case segStar:
			b.WriteString("*")
		case anyDirs:
			b.WriteString("**/")
		case anyStar:
			// "**/" also matches nothing, so .* before a slash is a first
			// segment and any number of others.
			switch {
			case p.beforeSlash(i):
				b.WriteString("*/**")
			case p.segmentStart(i) && i+1 < len(p):
				b.WriteString("**/*")
			default:
				b.WriteString("**")
			}
		default:
			return "", false
		}
	}
	g := b.String()
	return g, g != "" && g[0] != '!'
}
