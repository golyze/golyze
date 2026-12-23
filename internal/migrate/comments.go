package migrate

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"go/ast"
	"go/token"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/golyze/golyze/internal/linters"
	"github.com/golyze/golyze/internal/report"
	"github.com/golyze/golyze/internal/suppress"
)

// Comments is what becomes of the suppression comments of other tools.
type Comments struct {
	// Files are the new contents of the files that change, by path.
	Files map[string][]byte
	// Rewritten counts the comments that became //golyze:ignore comments, and
	// Total all there are.
	Rewritten, Total int
	// Left are the comments that stay, Dropped the names left out of rewritten
	// ones, and Removed the comments that are gone without another in their
	// place.
	Left, Dropped, Removed []CommentNote
	// Back are the findings that a comment hid and nothing does now, Hidden
	// those that are no longer reported, and New the others that are.
	Back, Hidden, New []report.Issue
	// Assumed are the findings that got a comment though the place of no other
	// one says that it hid them, as with what an unused function calls.
	Assumed []report.Issue

	// active: a comment that stays can hide findings, those of before or, in a
	// file that changes, others.
	active bool
	// keep are comments that the plan replaces though they have to stay, with
	// the reasons. That was known only after the lines were given out: a finding
	// has no other place, or a //revive:enable ends a comment that stays.
	keep   map[commentAt]string
	before map[string][]byte  // the old contents of Files
	lines  map[string]lineMap // of Files
}

// CommentNote is a comment of another tool and what there is to say about it.
type CommentNote struct {
	Pos       token.Position
	Text, Why string
}

// foreignComment is a suppression comment of another tool, which can have
// several readers.
type foreignComment struct {
	source   *goSource
	group    *ast.CommentGroup
	comment  *ast.Comment
	line     int
	readings []suppress.Foreign
	scopes   []report.NolintScope
	reason   string
	// ignored are the names in it that no reader takes.
	ignored []name
	// behind are the readers of the comments behind this one in it.
	behind []string
	// keep is why it cannot be replaced, whatever it hides.
	keep string

	hits []*hiddenFinding
	// rules are those of the comment that takes its place.
	rules []string
	// file: that comment is a //golyze:ignore-file.
	file    bool
	dropped []string // why, for each name that no rule stands for
	fate    fate
	why     string // it stays or is removed
}

type fate int

const (
	stays fate = iota
	rewritten
	// moved: only comments at the lines of the findings take its place.
	moved
	removed
)

// hiddenFinding is a finding that only comments of other tools hide.
type hiddenFinding struct {
	report.Issue
	by []*foreignComment
	// known: there is a comment that can hide it, if not surely one of them.
	known   bool
	assumed bool // known, but by no more than that
	placed  bool
	held    bool // placed, as the comment that hides it stays for held
	reason  string
}

// commentAt is a comment by its file and offset.
type commentAt struct {
	path   string
	offset int
}

func (c *foreignComment) at() commentAt {
	return commentAt{c.source.path, c.source.offset(c.comment.Pos())}
}

const heldWhy = "without it, a comment close to it that has no effect now would hide other findings"

// hold adds to held what must stay, given the findings that a comment without
// an effect came to hide with the plan: gosec reads one comment for a node, and
// of stacked //nolint only the first counts. Without a comment left that can
// be the cause, the file goes to fixed. It reports whether there is anything
// to add.
func hold(sources map[string]*goSource, fixed map[string]string, held map[commentAt]string, woken []report.Issue) bool {
	var add []*foreignComment
	files := map[string]bool{}
	for _, is := range woken {
		at := is.Written()
		s := sources[at.Filename]
		if s == nil || fixed[s.path] != "" {
			continue
		}
		from, to := s.around(at.Line)
		var stacked, near []*foreignComment
		for _, c := range s.comments {
			if c.fate == stays || held[c.at()] != "" || c.line < from || to < c.line {
				continue
			}
			near = append(near, c)
			if slices.ContainsFunc(s.comments, func(o *foreignComment) bool { return o.group == c.group && o.fate == stays }) {
				stacked = append(stacked, c)
			}
		}
		switch {
		case len(stacked) > 0:
			add = append(add, stacked...)
		case len(near) > 0:
			add = append(add, near...)
		default:
			files[s.path] = true
		}
	}
	for _, c := range add {
		held[c.at()] = heldWhy
	}
	for path := range files {
		fixed[path] = heldWhy
	}
	return len(add)+len(files) > 0
}

// around returns the lines of the declaration around a line, with those after
// the one before it.
func (s *goSource) around(line int) (from, to int) {
	from = 1
	for _, d := range s.file.Decls {
		if to = s.line(d.End()); line <= to {
			return from, to
		}
		from = to + 1
	}
	return from, s.end()
}

func (h *hiddenFinding) at() (string, int) { return h.Written().Filename, h.Written().Line }

// rewriter plans the //golyze:ignore comments that take the place of the
// comments of other tools.
type rewriter struct {
	sources map[string]*goSource
	fixed   map[string]string    // as for rewrite
	held    map[commentAt]string // with the reasons
	// visible are the lines with a finding that no comment hides, by file and
	// rule.
	visible map[string]map[string][]int
	// enabled are the rules that are on in some file.
	enabled map[string]bool
	// atEnd and above are the comments to add at the end of a line and on a
	// line of their own above one.
	atEnd, above map[lineOf]*addition
	// whole are those for files.
	whole map[*goSource]*addition
}

type lineOf struct {
	source *goSource
	line   int
}

type addition struct {
	rules   []string
	reasons []string
}

func (a *addition) add(rule, reason string) {
	a.rules = appendNew(a.rules, []string{rule})
	if reason != "" {
		a.reasons = appendNew(a.reasons, []string{reason})
	}
}

func (a *addition) text() string {
	return ownComment("golyze:ignore", a.rules, joinReasons("", a.reasons...))
}

// joinReasons adds the reasons that are not in the first yet.
func joinReasons(reason string, more ...string) string {
	var parts []string
	for _, r := range append([]string{reason}, more...) {
		if r != "" {
			parts = appendNew(parts, strings.Split(r, "; "))
		}
	}
	return strings.Join(parts, "; ")
}

func ownComment(form string, rules []string, reason string) string {
	return strings.TrimSpace("//" + form + " " + strings.Join(slices.Sorted(slices.Values(rules)), ",") + " " + reason)
}

// readComments adds the comments of other tools in a file.
func (s *goSource) readComments() {
	scopes := map[*ast.Comment][]report.NolintScope{}
	for _, scope := range report.NolintScopes(s.file, s.fset, linters.Aliases()) {
		scopes[scope.Comment] = append(scopes[scope.Comment], scope)
	}
	groups := map[*ast.Comment]*ast.CommentGroup{}
	for _, g := range s.file.Comments {
		for _, c := range g.List {
			groups[c] = g
		}
	}
	for _, f := range suppress.ParseForeign(s.file, linters.GosecTags()...) {
		n := len(s.comments)
		if n == 0 || s.comments[n-1].comment != f.Comment {
			s.comments = append(s.comments, &foreignComment{source: s, group: groups[f.Comment], comment: f.Comment, line: s.line(f.Comment.Pos()), scopes: scopes[f.Comment]})
			n++
		}
		c := s.comments[n-1]
		reason, nested := nestedComments(f.Reason)
		c.reason = cmp.Or(c.reason, reason)
		c.readings = append(c.readings, f)
		switch f.Reader {
		case "exhaustruct", "exhaustruct_v5":
			if len(f.Others) > 0 {
				c.keep = fmt.Sprintf("it also says %q, which golyze's comments cannot", strings.Join(f.Others, ","))
			}
		default:
			for _, n := range f.Others {
				c.ignore(n, n+" has no effect in this comment")
			}
		}
		// A #nosec behind a //nolint has no effect of its own, but says which
		// of gosec's rules the //nolint is for.
		for _, inner := range nested {
			c.behind = append(c.behind, inner.Reader)
			if f.Reader == suppress.Nolint && inner.Reader == "gosec" && len(inner.Names) > 0 && hidesByName(f, report.Issue{Linter: "gosec"}) {
				c.readings = append(c.readings, inner)
				continue
			}
			for _, n := range inner.Names {
				c.ignore(n, n+" has no effect behind another comment")
			}
			if len(inner.Names) == 0 {
				c.ignore(inner.Reader, "the comment for "+inner.Reader+" has no effect behind another one")
			}
		}
	}
	directives := map[*ast.CommentGroup]int{}
	for _, c := range s.comments {
		if c.reads("gosec") {
			directives[c.group]++
		}
	}
	preambles := s.preambles()
	for _, c := range s.comments {
		switch lost := c.unread(); {
		case slices.Contains(preambles, c.group):
			c.keep = "it is in the C code of cgo"
		case lost != "" && c.keep == "":
			c.keep = fmt.Sprintf("it also says %q", lost)
		case c.long():
			c.keep = "it goes over several lines"
		case c.reads("gosec") && directives[c.group] > 1:
			// Without the first, gosec would take the next.
			c.keep = "gosec reads only the first of the comments for it that stand together"
		}
		c.ignored = slices.DeleteFunc(c.ignored, func(n name) bool {
			return slices.ContainsFunc(c.readings, func(f suppress.Foreign) bool {
				return f.Reader == n.text || f.Reader == "unused" && n.text == "U1000" || slices.Contains(f.Names, n.text)
			})
		})
	}
}

// readerWords are the words by which the readers know their comments.
var readerWords = map[string]string{
	suppress.Nolint: "nolint all", "contextcheck": "nolint contextcheck", "exhaustive": "exhaustive ignore default case required defrequire 0",
	"exhaustruct": "exhaustruct ignore", "exhaustruct_v5": "exhaustruct ignore",
	"ginkgolinter": "ginkgo linter ignore len nil err compare async focus container type assert warning",
	"gocognit":     "gocognit ignore", "gocyclo": "gocyclo ignore", "godoclint": "godoclint disable", "gosec": "gosec disable nosec",
	"iface": "iface ignore", "makezero": "nozero", "nilerr": "lint ignore nilerr", "revive": "revive enable disable line next",
	"unused": "lint file ignore U1000",
}

func wordsOf(text string) []string {
	return strings.FieldsFunc(text, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
}

// unread returns the words of the comment that no reader took for a name or
// for the reason, which replacing the comment would lose without a word.
func (c *foreignComment) unread() string {
	// godoclint alone also finds its comment behind other text, which can
	// repeat a name. Text that is a comment for another linter is compared below.
	if !slices.ContainsFunc(c.readings, func(f suppress.Foreign) bool { return f.Reader != "godoclint" }) {
		text, _, _ := strings.Cut(c.comment.Text, "//godoclint:")
		if text = strings.Trim(text, "/ \t"); text != "" {
			return text
		}
	}
	known := wordsOf(c.reason)
	for _, f := range c.readings {
		known = append(known, wordsOf(readerWords[f.Reader]+" "+strings.Join(f.Names, " ")+" "+strings.Join(f.Others, " "))...)
		switch {
		case f.Reader == "gosec":
			known = append(known, wordsOf(strings.Join(linters.GosecTags(), " "))...)
		case f.Reader == suppress.Nolint && len(f.Names) == 0:
			// "all" stands for the linters beside it.
			for _, n := range strings.FieldsFunc(c.comment.Text, func(r rune) bool { return strings.ContainsRune(",:/ \t", r) }) {
				if linters.Get(linters.Canonical(strings.ToLower(n))) != nil {
					known = append(known, wordsOf(n)...)
				}
			}
		}
	}
	for _, n := range c.ignored {
		known = append(known, wordsOf(n.text)...)
	}
	for _, reader := range c.behind {
		known = append(known, wordsOf(readerWords[reader])...)
	}
	return strings.Join(slices.DeleteFunc(wordsOf(c.comment.Text), func(w string) bool {
		return slices.ContainsFunc(known, func(k string) bool { return strings.EqualFold(k, w) })
	}), " ")
}

// preambles are the comments that cgo takes for C code.
func (s *goSource) preambles() []*ast.CommentGroup {
	var out []*ast.CommentGroup
	for _, d := range s.file.Decls {
		g, ok := d.(*ast.GenDecl)
		if !ok || g.Tok != token.IMPORT {
			continue
		}
		for _, spec := range g.Specs {
			if i := spec.(*ast.ImportSpec); isC(i) {
				out = append(out, i.Doc)
				if len(g.Specs) == 1 {
					out = append(out, g.Doc)
				}
			}
		}
	}
	return out
}

func isC(i *ast.ImportSpec) bool { return i.Path.Value == `"C"` }

// reads says whether a linter reads the comment, and not only what is behind
// another one in it.
func (c *foreignComment) reads(reader string) bool {
	return slices.ContainsFunc(c.readings, func(f suppress.Foreign) bool { return f.Reader == reader && f.Comment == c.comment })
}

func (c *foreignComment) ignore(text, why string) {
	n := name{text: text, why: why}
	if !slices.Contains(c.ignored, n) {
		c.ignored = append(c.ignored, n)
	}
}

// nestedRe tells a comment from a reason that starts with a word like nolint.
var nestedRe = regexp.MustCompile(`^(?://[/ \t]*)?(?:nolint(?::|\s*$|\s*//)|(?:gosec|lint|ginkgo-linter|exhaustive|exhaustruct|gocognit|gocyclo|godoclint|iface|revive):)|^//\s*nozero\b`)

var slashesRe = regexp.MustCompile(`^(?://[ \t]*)+`)

// nestedComments splits a reason that starts with more suppression comments.
func nestedComments(reason string) (string, []suppress.Foreign) {
	var nested []suppress.Foreign
	isTag := func(tag string) bool { return strings.HasPrefix(strings.TrimLeft(reason, "/ \t"), tag) }
	for range 5 {
		if !nestedRe.MatchString(reason) && !slices.ContainsFunc(linters.GosecTags(), isTag) {
			break
		}
		// Some readers want no space after the slashes, and gosec does not see a
		// tag like "x:y" without one, which go/ast takes for a directive.
		var found []suppress.Foreign
		for _, start := range []string{"//", "// "} {
			c := &ast.Comment{Slash: 1, Text: start + strings.TrimLeft(reason, "/ \t")}
			if found = suppress.ParseForeign(&ast.File{Comments: []*ast.CommentGroup{{List: []*ast.Comment{c}}}}, linters.GosecTags()...); len(found) > 0 {
				break
			}
		}
		if len(found) == 0 {
			break
		}
		nested = append(nested, found...)
		reason = found[0].Reason
	}
	return strings.Join(strings.Fields(slashesRe.ReplaceAllString(reason, "")), " "), nested
}

// hidesByName says whether a reading is for a finding of its linter.
func hidesByName(f suppress.Foreign, is report.Issue) bool {
	if f.Reader == suppress.Nolint {
		return len(f.Names) == 0 || slices.ContainsFunc(f.Names, func(n string) bool { return linters.Canonical(strings.ToLower(n)) == is.Linter })
	}
	_, check, _ := strings.Cut(is.Rule, "/")
	return f.Reader == is.Linter && !f.Ends && (len(f.Names) == 0 || slices.Contains(f.Names, check))
}

// hides says whether the comment is one of those that hide a finding, by what
// its readers take as its place.
func (c *foreignComment) hides(is report.Issue) bool {
	if slices.ContainsFunc(c.scopes, func(s report.NolintScope) bool { return is.Pos.Filename == c.source.path && s.Covers(is) }) {
		return true
	}
	file, line := is.Written().Filename, is.Written().Line
	return slices.ContainsFunc(c.readings, func(f suppress.Foreign) bool {
		if f.Reader == suppress.Nolint || !hidesByName(f, is) {
			return false
		}
		if f.Reader == "contextcheck" {
			return c.namedIn(is.Text)
		}
		if f.Reader == "exhaustruct_v5" && c.onType(is.Text) {
			return true
		}
		// gosec has G116 for a whole file.
		if f.Reader == "gosec" && file == c.source.path && (is.Rule == "gosec/G116" || c.within(line)) {
			return true
		}
		// makezero reads the line of the make, and reports the assignment.
		if f.Reader == "makezero" && file == c.source.path && c.within(line) {
			return true
		}
		return file == c.source.path && (c.wholeFile(f) || c.near(f, is.Rule, line))
	})
}

// namedIn says whether contextcheck's message about a call gives the function
// that the comment documents.
func (c *foreignComment) namedIn(text string) bool {
	fn, ok := c.documents().(*ast.FuncDecl)
	if !ok {
		return false
	}
	_, chain, _ := strings.Cut(text, "Function `")
	chain, _, _ = strings.Cut(chain, "`")
	return slices.ContainsFunc(strings.Split(chain, "->"), func(name string) bool {
		return name[strings.LastIndexByte(name, '.')+1:] == fn.Name.Name
	})
}

// within says whether the comment is inside an expression or a simple statement
// that starts on a line, where golyze has the findings about all of it.
func (c *foreignComment) within(line int) bool {
	s, found := c.source, false
	ast.Inspect(s.file, func(n ast.Node) bool {
		if n == nil || found || c.line < s.line(n.Pos()) || s.line(n.End()) < c.line {
			return false
		}
		switch n.(type) {
		case *ast.FuncLit:
		case ast.Expr, *ast.AssignStmt, *ast.ExprStmt, *ast.ReturnStmt, *ast.ValueSpec:
			found = s.line(n.Pos()) == line
		}
		return !found
	})
	return found
}

// onType says whether exhaustruct's message about a literal is about a type that
// the comment belongs to, which can be declared in another package.
func (c *foreignComment) onType(text string) bool {
	typ, _, ok := strings.Cut(text, " is missing field")
	pkg, name, _ := strings.Cut(typ[strings.LastIndexByte(typ, '/')+1:], ".")
	return ok && pkg == c.source.file.Name.Name && slices.ContainsFunc(c.source.nodes[c.group], func(n ast.Node) bool {
		is := func(s ast.Spec) bool { t, ok := s.(*ast.TypeSpec); return ok && t.Name.Name == name }
		switch n := n.(type) {
		case *ast.GenDecl:
			return slices.ContainsFunc(n.Specs, is)
		case *ast.TypeSpec:
			return is(n)
		}
		return false
	})
}

// anywhere: the comments of the reader can hide findings in other packages.
func anywhere(reader string) bool { return reader == "contextcheck" || reader == "exhaustruct_v5" }

// dependsOnMore: what a comment of the reader hides depends on more than its
// place: unused follows calls, iface compares interfaces, godoclint counts the
// files that document a package, and revive goes by the end of code that a
// finding does not name.
func dependsOnMore(is report.Issue) bool {
	switch is.Rule {
	case "godoclint/single-pkg-doc", "godoclint/require-pkg-doc":
		return true
	}
	return is.Linter == "unused" || is.Linter == "iface" || is.Linter == "revive" || anywhere(is.Linter)
}

// documents is the declaration whose doc comment holds the comment.
func (c *foreignComment) documents() ast.Node {
	for _, d := range c.source.file.Decls {
		switch d := d.(type) {
		case *ast.FuncDecl:
			if d.Doc == c.group {
				return d
			}
		case *ast.GenDecl:
			if d.Doc == c.group {
				return d
			}
		}
	}
	return nil
}

var reviveFormRe = regexp.MustCompile(`^//\s*revive:(?:enable|disable)(?:-(line|next-line))?`)

func (c *foreignComment) reviveForm() string {
	m := reviveFormRe.FindStringSubmatch(c.comment.Text)
	if m == nil {
		return ""
	}
	return m[1]
}

// wholeFile says whether the reader takes the comment for one about the file.
func (c *foreignComment) wholeFile(f suppress.Foreign) bool {
	s := c.source
	attached := func(is func(ast.Node) bool) bool { return slices.ContainsFunc(s.nodes[c.group], is) }
	isFile := func(n ast.Node) bool { _, ok := n.(*ast.File); return ok }
	switch f.Reader {
	case suppress.Nolint:
		return slices.ContainsFunc(c.scopes, func(scope report.NolintScope) bool {
			return scope.From <= s.line(s.file.Package) && s.line(s.file.Package) <= scope.To && c.comment.Pos() < s.file.Package
		})
	case "unused":
		return strings.HasPrefix(c.comment.Text, "//lint:file-ignore")
	case "revive":
		first := s.end()
		if len(s.file.Decls) > 0 {
			first = s.line(s.file.Decls[0].Pos())
		}
		return c.reviveForm() == "" && c.line < first && !slices.ContainsFunc(s.comments, func(other *foreignComment) bool {
			return slices.ContainsFunc(other.readings, func(r suppress.Foreign) bool { return r.Reader == "revive" && r.Ends })
		})
	case "ginkgolinter":
		return attached(func(n ast.Node) bool { _, ok := n.(*ast.GenDecl); return ok })
	case "godoclint":
		return !slices.ContainsFunc(s.nodes[c.group], func(n ast.Node) bool { return n != nil && !isFile(n) && docHas(n, c.group) })
	case "gosec":
		return attached(isFile)
	}
	return false
}

func docHas(n ast.Node, g *ast.CommentGroup) bool {
	found := false
	ast.Inspect(n, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.BlockStmt:
			return false
		case *ast.CommentGroup:
			found = found || n == g
		}
		return !found
	})
	return found
}

// near says whether the comment is about the line: the line it is on, or a
// node it belongs to. revive knows only lines.
func (c *foreignComment) near(f suppress.Foreign, rule string, line int) bool {
	s := c.source
	if f.Reader == "revive" {
		// revive goes by the last line of the comments that stand together.
		at := s.line(c.group.End())
		switch c.reviveForm() {
		case "line":
			return line == at
		case "next-line":
			return line == at+1
		}
		// The line of a //revive:enable is still in the region, which one
		// for a single line does not end.
		return at <= line && !slices.ContainsFunc(s.comments, func(end *foreignComment) bool {
			return at < s.line(end.group.End()) && s.line(end.group.End()) < line && slices.ContainsFunc(end.readings, func(r suppress.Foreign) bool {
				_, name, _ := strings.Cut(rule, "/")
				return r.Reader == "revive" && r.Ends && end.reviveForm() == "" && (len(r.Names) == 0 || slices.Contains(r.Names, name))
			})
		})
	}
	below := 1
	if s.lines[c.line].code {
		below = 0
	}
	if s.line(c.group.Pos()) <= line && line <= s.line(c.group.End())+below {
		return true
	}
	return slices.ContainsFunc(s.nodes[c.group], func(n ast.Node) bool { return s.line(n.Pos()) <= line && line <= s.line(n.End()) })
}

// attribute finds the comments that hide each finding.
func (r *rewriter) attribute(hidden []*hiddenFinding) {
	var all []*foreignComment
	for _, path := range slices.Sorted(maps.Keys(r.sources)) {
		all = append(all, r.sources[path].comments...)
	}
	for _, h := range hidden {
		file, line := h.at()
		outside := func(c *foreignComment) bool { return filepath.Dir(c.source.path) != filepath.Dir(file) }
		for _, c := range all {
			if (c.source.path == file || c.source.path == h.Pos.Filename || anywhere(h.Linter)) && c.hides(h.Issue) {
				h.by = append(h.by, c)
			}
		}
		if s := r.sources[file]; h.Linter == "revive" && len(h.by) == 0 && s != nil {
			for _, c := range s.comments {
				if c.hidesEnd(h.Issue, s.endsFrom(line)) {
					h.by = append(h.by, c)
				}
			}
		}
		// The message names a type by its package's name, which several can have.
		if h.Linter == "exhaustruct_v5" && len(h.by) > 1 && !slices.ContainsFunc(h.by, func(c *foreignComment) bool { return !outside(c) }) {
			h.by = nil
		}
		if h.known = len(h.by) > 0; h.known {
			// The closest one says why.
			slices.SortStableFunc(h.by, func(a, b *foreignComment) int { return a.distance(file, line) - b.distance(file, line) })
			h.reason = h.by[0].reason
			for _, c := range h.by {
				c.hits = append(c.hits, h)
			}
			continue
		}
		if !dependsOnMore(h.Issue) {
			continue
		}
		reasons, near := map[string]bool{}, []*foreignComment{}
		for _, c := range all {
			if (!outside(c) || anywhere(h.Linter)) && (h.Linter != "revive" || c.source.path == file) && slices.ContainsFunc(c.readings, func(f suppress.Foreign) bool {
				return f.Reader != suppress.Nolint && hidesByName(f, h.Issue)
			}) {
				h.known, h.assumed = true, true
				reasons[c.reason], near = true, append(near, c)
			}
		}
		if len(reasons) == 1 {
			h.reason = near[0].reason
		}
		if len(near) == 1 && !outside(near[0]) {
			h.by, near[0].hits = near, append(near[0].hits, h)
		}
	}
}

// hidesEnd says whether the comment is one that revive reads at one of the
// lines. revive also hides a finding whose code ends at the comment, and the
// finding does not say where that is.
func (c *foreignComment) hidesEnd(is report.Issue, ends []int) bool {
	return slices.ContainsFunc(c.readings, func(f suppress.Foreign) bool {
		return f.Reader == "revive" && hidesByName(f, is) && slices.ContainsFunc(ends, func(line int) bool { return c.near(f, is.Rule, line) })
	})
}

// endsFrom lists the lines where the code or the comments that start on a line
// end.
func (s *goSource) endsFrom(line int) []int {
	var ends []int
	for _, g := range s.file.Comments {
		if s.line(g.Pos()) == line {
			ends = append(ends, s.line(g.End()))
		}
	}
	ast.Inspect(s.file, func(n ast.Node) bool {
		if n == nil || s.line(n.Pos()) > line || s.line(n.End()) < line {
			return false
		}
		if s.line(n.Pos()) == line {
			ends = append(ends, s.line(n.End()))
		}
		return true
	})
	return ends
}

func (c *foreignComment) distance(file string, line int) int {
	switch {
	case c.source.path != file:
		return 1 << 30
	case c.line > line:
		return 1<<29 + c.line - line
	}
	return line - c.line
}

// ownScopes returns what a //golyze:ignore comment in the place of each comment
// covers. One in front of code moves to the end of the line, if that is free.
func (s *goSource) ownScopes() map[*foreignComment]func(line int) bool {
	out := map[*foreignComment]func(int) bool{}
	src := slices.Clone(s.src)
	var changed []byte
	at := 0
	for _, c := range s.comments {
		from, to := s.offset(c.comment.Pos()), s.offset(c.comment.End())
		if !c.replaceable() {
			continue
		}
		changed = append(append(changed, src[at:from]...), "//golyze:ignore "+probe...)
		at = to
	}
	own := parseOwn(append(changed, src[at:]...))
	for _, c := range s.comments {
		covers := func(int) bool { return false }
		if comment := own[c.line]; c.replaceable() && comment != nil {
			covers = comment.Covers
		} else if l := s.lines[c.line]; !c.replaceable() && l.code && !l.open && l.comment == nil {
			covers = func(line int) bool { return line == c.line }
		}
		out[c] = covers
	}
	return out
}

// long comments go over several lines.
func (c *foreignComment) long() bool { return strings.Contains(c.comment.Text, "\n") }

// replaceable: nothing follows the comment on its line.
func (c *foreignComment) replaceable() bool {
	s := c.source
	return !c.long() && strings.TrimSpace(string(s.src[s.offset(c.comment.End()):s.lines[c.line].to])) == ""
}

// name is what a comment names, and the rule that stands for it when it
// suppresses nothing.
type name struct {
	text, linter string
	rule         string // or "", for why
	why          string
}

// isOn says whether a rule of the linter is among those enabled.
func isOn(linter string, enabled map[string]bool) bool {
	return slices.ContainsFunc(linters.Get(linter).Checks, func(c *linters.Check) bool { return enabled[c.ID()] })
}

// names lists what a comment names, but for nolintlint.
func (r *rewriter) names(c *foreignComment) []name {
	single := func(text, linter string) name {
		l := linters.Get(linter)
		switch {
		case l == nil:
			return name{text: text, linter: linter, why: "golyze has no linter " + text}
		case len(l.Checks) != 1:
			return name{text: text, linter: linter, why: fmt.Sprintf("it hides nothing of %s here, which has several rules in golyze", text)}
		}
		return name{text: text, linter: linter, rule: l.Checks[0].ID()}
	}
	own := func(f suppress.Foreign) bool { return f.Reader != suppress.Nolint }
	var out []name
	exact := map[string]bool{}
	for _, f := range c.readings {
		if own(f) && len(f.Names) > 0 {
			exact[f.Reader] = true
			for _, n := range f.Names {
				id := f.Reader + "/" + n
				if _, err := linters.Lookup(id); err != nil {
					out = append(out, name{text: n, linter: f.Reader, why: "golyze has no rule " + id})
				} else {
					out = append(out, name{text: n, linter: f.Reader, rule: id})
				}
			}
		}
	}
	// Two linters read //exhaustruct:ignore.
	on := func(f suppress.Foreign) bool { return own(f) && isOn(f.Reader, r.enabled) }
	some := slices.ContainsFunc(c.readings, on)
	out = append(out, c.ignored...)
	seen := map[string]bool{}
	for _, f := range c.readings {
		switch {
		case f.Ends:
		case !own(f):
			for _, n := range f.Names {
				linter := linters.Canonical(strings.ToLower(n))
				if linter != report.NolintLinter && !exact[linter] && !seen[linter] {
					seen[linter] = true
					out = append(out, single(n, linter))
				}
			}
		case len(f.Names) == 0 && !seen[f.Reader] && (on(f) || !some):
			seen[f.Reader], some = true, true
			out = append(out, single(f.Reader, f.Reader))
		}
	}
	return out
}

// inEffect says whether the comment stands where one of its readers looks, so
// that it could suppress something.
func (c *foreignComment) inEffect() bool {
	return slices.ContainsFunc(c.readings, func(f suppress.Foreign) bool {
		switch f.Reader {
		case suppress.Nolint:
			return c.source.lines[c.line].code || slices.ContainsFunc(c.scopes, func(s report.NolintScope) bool {
				return s.To > c.source.fset.Position(c.group.End()).Line
			})
		case "contextcheck", "gocognit":
			_, ok := c.documents().(*ast.FuncDecl)
			return ok
		case "gocyclo":
			return c.documents() != nil
		case "gosec":
			return f.Comment == c.comment /* not one behind //nolint */ && linters.GosecHonors(f)
		case "makezero":
			return c.source.lines[c.line].code
		}
		return true
	})
}

// decide says what becomes of the comments of a file, apart from what they
// suppress outside the scope of a //golyze:ignore comment in their place.
func (r *rewriter) decide(s *goSource) {
	scopes := s.ownScopes()
	visible := func(rule string, covers func(int) bool) bool {
		return slices.ContainsFunc(r.visible[s.path][rule], covers)
	}
	everywhere := func(int) bool { return true }
	for _, c := range s.comments {
		if c.why = r.held[c.at()]; c.why != "" {
			for _, h := range c.hits {
				h.placed, h.held = true, true
			}
			continue
		}
		c.file = slices.ContainsFunc(c.readings, func(f suppress.Foreign) bool { return !f.Ends && c.wholeFile(f) })
		covers := scopes[c]
		if c.file {
			covers = everywhere
		}
		covered := false
		for n := 1; n < len(s.lines) && !covered; n++ {
			covered = covers(n)
		}
		take := func(rule string) bool {
			if visible(rule, covers) {
				return false
			}
			c.rules = appendNew(c.rules, []string{rule})
			return true
		}
		linterHit, ruleHit := map[string]bool{}, map[string]bool{}
		for _, h := range c.hits {
			linterHit[h.Linter], ruleHit[h.Rule] = true, true
			file, line := h.at()
			if file == s.path && covers(line) && suppressible(h.Issue) && take(h.Rule) {
				h.placed = true
			}
		}
		names := r.names(c)
		for _, n := range names {
			switch {
			case n.rule != "" && ruleHit[n.rule] || n.rule == "" && linterHit[n.linter]:
			case n.rule == "":
				c.dropped = append(c.dropped, n.why)
			case !covered || !c.inEffect():
				c.dropped = append(c.dropped, fmt.Sprintf("%s has no effect here", n.text))
			case !take(n.rule):
				c.dropped = append(c.dropped, fmt.Sprintf("%s does not hide the finding of %s here", n.text, n.rule))
			}
		}
		if len(names) == 0 && len(c.hits) == 0 && !c.onlyNolintlint() {
			c.dropped = append(c.dropped, "it hides nothing here, and names no rule or linter")
		}
		switch {
		case len(c.rules) > 0:
			c.fate = rewritten
		case len(c.hits) > 0:
			c.fate = moved
		case c.onlyNolintlint():
			c.fate, c.why = removed, "golyze needs no comment for nolintlint"
		default:
			c.why, c.dropped = strings.Join(c.dropped, "; "), nil
		}
		if c.fate != stays && c.keep != "" {
			c.fate, c.rules, c.dropped, c.why = stays, nil, nil, c.keep
			for _, h := range c.hits {
				h.placed = false
			}
		}
	}
	// An end is of no use without what it ends.
	begins, open := slices.ContainsFunc(s.comments, (*foreignComment).begins), s.beginsStay()
	for _, c := range s.comments {
		switch {
		case !c.ends():
		case r.held[c.at()] != "" || open:
			c.why = "it ends a comment that stays"
		case begins:
			c.fate, c.why = removed, "nothing it ends is left"
		default:
			c.why = "it ends no comment that was rewritten"
		}
	}
}

// begins and ends tell the //revive:disable comments for all that follows and
// the //revive:enable comments.
func (c *foreignComment) begins() bool {
	return c.reviveForm() == "" && slices.ContainsFunc(c.readings, func(f suppress.Foreign) bool { return f.Reader == "revive" && !f.Ends })
}

func (c *foreignComment) ends() bool {
	return slices.ContainsFunc(c.readings, func(f suppress.Foreign) bool { return f.Ends })
}

func (s *goSource) beginsStay() bool {
	return slices.ContainsFunc(s.comments, func(c *foreignComment) bool { return c.begins() && c.fate == stays })
}

func (c *foreignComment) onlyNolintlint() bool {
	return len(c.readings) == 1 && c.readings[0].Reader == suppress.Nolint && len(c.readings[0].Names) > 0 &&
		!slices.ContainsFunc(c.readings[0].Names, func(n string) bool { return strings.ToLower(n) != report.NolintLinter })
}

// suppressible: code that does not compile has no rule that a comment can name.
func suppressible(is report.Issue) bool {
	return is.Linter != "typecheck" && is.Linter != report.OwnLinter
}

// place puts a comment for a finding at its line: at the end, or where that is
// taken above the code around it.
func (r *rewriter) place(h *hiddenFinding) bool {
	file, line := h.at()
	s := r.sources[file]
	if s == nil || r.fixed[file] != "" || line < 1 || line >= len(s.lines) || !suppressible(h.Issue) {
		return false
	}
	visible := r.visible[file][h.Rule]
	l := s.lines[line]
	if l.code && !l.open && !slices.Contains(visible, line) {
		// The one that golyze's comment replaces can also be a /* */ comment.
		if i := slices.IndexFunc(s.comments, func(c *foreignComment) bool {
			return c.line == line && c.replaceable() && c.fate == rewritten && !c.file
		}); i >= 0 {
			c := s.comments[i]
			c.rules, c.reason = appendNew(c.rules, []string{h.Rule}), joinReasons(c.reason, h.reason)
			return true
		}
		i := slices.IndexFunc(s.comments, func(c *foreignComment) bool { return c.comment == l.comment })
		switch {
		case l.comment == nil || i >= 0 && s.comments[i].fate != stays || ownListRe.MatchString(l.comment.Text):
			r.addTo(r.atEnd, s, line, h)
			return true
		}
	}
	for _, n := range s.startsAround(line) {
		covers := s.scopeAbove(n)
		// godot, for one, does not check a doc comment that ends in a directive.
		if covers(line) && !slices.ContainsFunc(visible, covers) && r.visibleAbove(s, n) == 0 {
			r.addTo(r.above, s, n, h)
			return true
		}
	}
	// Only a comment for the file covers what documents the package.
	if line <= s.line(s.file.Package) && len(visible) == 0 {
		if r.whole[s] == nil {
			r.whole[s] = &addition{}
		}
		r.whole[s].add(h.Rule, h.reason)
		return true
	}
	return false
}

// visibleAbove returns the line where the comments directly above a line start
// if they have a visible finding of any rule, and 0 otherwise.
func (r *rewriter) visibleAbove(s *goSource, n int) int {
	i := slices.IndexFunc(s.file.Comments, func(g *ast.CommentGroup) bool { return s.line(g.End()) == n-1 && !s.lines[n-1].code })
	if i < 0 {
		return 0
	}
	first := s.line(s.file.Comments[i].Pos())
	for _, lines := range r.visible[s.path] {
		if slices.ContainsFunc(lines, func(line int) bool { return first <= line && line < n }) {
			return first
		}
	}
	return 0
}

// insertForFile adds a comment for the file above the package clause, or apart
// from the package's doc comment where that has a visible finding.
func (r *rewriter) insertForFile(s *goSource, rules []string, reason string) {
	at, text := s.line(s.file.Package), ownComment("golyze:ignore-file", rules, reason)
	if doc := r.visibleAbove(s, at); doc > 0 {
		at, text = doc, text+s.newline()
	}
	s.insertAbove(at, text)
}

func (r *rewriter) addTo(to map[lineOf]*addition, s *goSource, line int, h *hiddenFinding) {
	at := lineOf{s, line}
	if to[at] == nil {
		to[at] = &addition{}
	}
	to[at].add(h.Rule, h.reason)
}

var ownListRe = regexp.MustCompile(`^//golyze:ignore[ \t]+[^\s,]+(,[^\s,]+)*`)

// startsAround lists the lines, the closest first, where the code that spans a
// line, or whose doc comment does, starts.
func (s *goSource) startsAround(line int) []int {
	starts := map[int]bool{}
	ast.Inspect(s.file, func(n ast.Node) bool {
		switch n := n.(type) {
		case nil, *ast.CommentGroup:
			return false
		case *ast.File:
			return true
		case *ast.GenDecl:
			if n.Tok == token.IMPORT && len(n.Specs) == 1 && isC(n.Specs[0].(*ast.ImportSpec)) {
				return false // the comment above it is C code
			}
		case *ast.ImportSpec:
			if isC(n) {
				return false
			}
		}
		from, to := s.line(n.Pos()), s.line(n.End())
		first := from
		if doc := docOf(n); doc != nil {
			first = s.line(doc.Pos())
		}
		if first > line || line > to {
			return false
		}
		before := s.src[s.lines[from].from:s.offset(n.Pos())]
		if strings.TrimSpace(string(before)) == "" {
			starts[from] = true
		}
		return true
	})
	out := slices.Sorted(maps.Keys(starts))
	slices.Reverse(out)
	return out
}

func docOf(n ast.Node) *ast.CommentGroup {
	switch n := n.(type) {
	case *ast.FuncDecl:
		return n.Doc
	case *ast.GenDecl:
		return n.Doc
	case *ast.ImportSpec:
		return n.Doc
	case *ast.TypeSpec:
		return n.Doc
	case *ast.ValueSpec:
		return n.Doc
	case *ast.Field:
		return n.Doc
	}
	return nil
}

func isWord(b byte) bool {
	return b == '_' || b >= 0x80 || unicode.IsLetter(rune(b)) || unicode.IsDigit(rune(b))
}

// apply turns the plan for a file into edits.
func (r *rewriter) apply(s *goSource) {
	for _, c := range s.comments {
		from, to := s.offset(c.comment.Pos()), s.offset(c.comment.End())
		l := s.lines[c.line]
		alone := !l.code && c.replaceable() && strings.TrimSpace(string(s.src[l.from:from])) == ""
		before := c.comment.Pos() < s.file.Package
		text := ownComment("golyze:ignore", c.rules, c.reason)
		if c.file {
			text = ownComment("golyze:ignore-file", c.rules, c.reason)
		}
		inPlace := c.fate == rewritten && c.replaceable() && (before || !c.file)
		switch {
		case c.fate == stays:
			continue
		case inPlace:
			s.edit(from, to, text)
			continue
		case alone:
			s.removeLine(c.line, c.group)
		default:
			for from > l.from && (s.src[from-1] == ' ' || s.src[from-1] == '\t') && c.replaceable() {
				from--
			}
			for !c.replaceable() && to < l.to && s.src[to] == ' ' {
				to++
			}
			space := ""
			if from > 0 && to < len(s.src) && isWord(s.src[from-1]) && isWord(s.src[to]) {
				space = " "
			}
			s.edit(from, to, space)
		}
		switch {
		case c.fate != rewritten:
		case c.file:
			r.insertForFile(s, c.rules, c.reason)
		default:
			a := r.atEnd[lineOf{s, c.line}]
			if a == nil {
				a = &addition{}
				r.atEnd[lineOf{s, c.line}] = a
			}
			for _, rule := range c.rules {
				a.add(rule, c.reason)
			}
		}
	}
	if a := r.whole[s]; a != nil {
		r.insertForFile(s, a.rules, joinReasons("", a.reasons...))
	}
	for n := 1; n < len(s.lines); n++ {
		if a := r.above[lineOf{s, n}]; a != nil {
			s.insertAbove(n, a.text())
		}
		a := r.atEnd[lineOf{s, n}]
		if a == nil {
			continue
		}
		l := s.lines[n]
		if l.comment != nil {
			if list := ownListRe.FindString(l.comment.Text); list != "" {
				from := s.offset(l.comment.Pos())
				reason := strings.TrimSpace(l.comment.Text[len(list):])
				text := list + "," + strings.Join(a.rules, ",") + " " + joinReasons(reason, a.reasons...)
				s.edit(from, from+len(l.comment.Text), strings.TrimSpace(text))
				continue
			}
		}
		s.edit(l.to, l.to, " "+a.text())
	}
}

// rewrite plans the comments for the findings that those of other tools hide.
// Files with a reason in fixed stay as they are, and so do the comments held.
func rewrite(sources map[string]*goSource, fixed map[string]string, held map[commentAt]string, enabled map[string]bool, visible, hidden []found) *Comments {
	r := &rewriter{sources: sources, fixed: fixed, held: held, enabled: enabled, visible: map[string]map[string][]int{}, atEnd: map[lineOf]*addition{}, above: map[lineOf]*addition{}, whole: map[*goSource]*addition{}}
	for _, f := range visible {
		at := f.Written()
		if r.visible[at.Filename] == nil {
			r.visible[at.Filename] = map[string][]int{}
		}
		r.visible[at.Filename][f.Rule] = append(r.visible[at.Filename][f.Rule], at.Line)
	}
	var findings []*hiddenFinding
	for _, f := range hidden {
		findings = append(findings, &hiddenFinding{Issue: f.Issue})
	}
	r.attribute(findings)
	paths := slices.Sorted(maps.Keys(sources))
	for _, path := range paths {
		s := sources[path]
		if why := fixed[path]; why != "" {
			for _, c := range s.comments {
				c.why = why
			}
			continue
		}
		r.decide(s)
	}
	for _, path := range paths {
		for _, c := range sources[path].comments {
			if c.fate == moved && !slices.ContainsFunc(c.hits, func(h *hiddenFinding) bool { return !h.placed }) {
				c.fate, c.why = removed, "other comments hide its findings"
			}
			// Where closer comments hide all of its findings too, they gave theirs.
			if c.fate == moved && !slices.ContainsFunc(c.hits, func(h *hiddenFinding) bool { return h.by[0] == c }) {
				for _, h := range c.hits {
					if !h.placed {
						h.reason = joinReasons(h.reason, c.reason)
					}
				}
			}
		}
	}
	out := &Comments{keep: map[commentAt]string{}, Files: map[string][]byte{}, before: map[string][]byte{}, lines: map[string]lineMap{}}
	for _, h := range findings {
		// Without a comment that can hide it, the finding is not one to suppress:
		// the result of the first run was a stale one.
		if h.placed || h.known && r.place(h) {
			if h.assumed && !h.held {
				out.Assumed = append(out.Assumed, h.Issue)
			}
			continue
		}
		why := fmt.Sprintf("no //golyze:ignore comment can hide only its finding of %s at line %d", h.Rule, h.Written().Line)
		for _, c := range h.by {
			// The line can hold a comment for another finding already.
			if c.fate == moved && r.atEnd[lineOf{c.source, c.line}] == nil {
				c.fate, c.why = stays, why
			}
		}
		if len(h.by) > 0 && !slices.ContainsFunc(h.by, func(c *foreignComment) bool { return c.fate == stays }) {
			out.keep[h.by[0].at()] = why
		}
	}
	for _, path := range paths {
		s := sources[path]
		if s.beginsStay() {
			for _, c := range s.comments {
				if c.ends() && c.fate == removed {
					out.keep[c.at()] = "it ends a comment that stays"
				}
			}
		}
		r.apply(s)
		if len(s.edits) > 0 {
			b, err := s.result()
			if err == nil {
				out.Files[path], out.before[path], out.lines[path] = b, s.src, s.mapLines(b)
			}
			for _, c := range s.comments {
				if err != nil {
					c.fate, c.why = stays, fmt.Sprintf("rewriting this file would break it: %v", err)
				}
			}
		}
		for _, c := range s.comments {
			note := func(why string) CommentNote {
				return CommentNote{s.fset.PositionFor(c.comment.Pos(), false), c.comment.Text, why}
			}
			out.Total++
			switch c.fate {
			case stays:
				out.Left = append(out.Left, note(c.why))
				out.active = out.active || len(c.hits)+len(out.Assumed) > 0 || out.Files[path] != nil
			case removed:
				out.Removed = append(out.Removed, note(c.why))
			default:
				out.Rewritten++
				if len(c.dropped) > 0 {
					out.Dropped = append(out.Dropped, note(strings.Join(c.dropped, "; ")))
				}
			}
		}
	}
	return out
}

// onDisk moves issues in rewritten files to the lines that the files on disk
// have them on.
func (c *Comments) onDisk(issues []report.Issue) []report.Issue {
	out := slices.Clone(issues)
	for i := range out {
		for _, p := range []*token.Position{&out[i].Pos, &out[i].Source} {
			if m, ok := c.lines[p.Filename]; ok {
				p.Line = lineIn(m.toOld, p.Line)
			}
		}
	}
	return out
}

// Staged are the new contents of files, written next to them.
type Staged struct{ files []stagedFile }

type stagedFile struct {
	temp, path    string
	before, after []byte
}

// asBefore says whether the file is still the one that Stage saw.
func (f stagedFile) asBefore() (fs.FileInfo, error) { return unchanged(f.path, f.before) }

func unchanged(path string, src []byte) (fs.FileInfo, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	b, err := os.ReadFile(path)
	if err == nil && (!info.Mode().IsRegular() || !bytes.Equal(b, src)) {
		err = changedError{path}
	}
	return info, err
}

// Stage writes the new contents next to the files, so that an error leaves
// every file as it is. A file that is not as it was when its comments were read
// is an error.
func (c *Comments) Stage() (*Staged, error) {
	s := &Staged{}
	for _, path := range slices.Sorted(maps.Keys(c.Files)) {
		if err := s.add(path, c.before[path], c.Files[path]); err != nil {
			s.Discard()
			return nil, err
		}
	}
	return s, nil
}

func (s *Staged) add(path string, before, after []byte) error {
	info, err := unchanged(path, before)
	if err != nil {
		return err
	}
	// A rename can replace a file that must not be written.
	w, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	temp, err := writeBeside(path, after, info.Mode().Perm())
	if temp != "" {
		s.files = append(s.files, stagedFile{temp, path, before, after})
	}
	return err
}

// writeBeside writes a file next to path, with a name that go ignores.
func writeBeside(path string, src []byte, perm fs.FileMode) (string, error) {
	f, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".golyze-*")
	if err != nil {
		return "", err
	}
	_, err = f.Write(src)
	return f.Name(), errors.Join(err, f.Chmod(perm), f.Close())
}

// Commit replaces the files and returns their paths. After an error it puts
// back those it replaced, and returns the paths of those it could not.
func (s *Staged) Commit() ([]string, error) {
	var written []string
	for i, f := range s.files {
		// The user can save an edit while the other files are written.
		_, err := f.asBefore()
		if err == nil {
			err = os.Rename(f.temp, f.path)
		}
		if err != nil {
			kept := slices.DeleteFunc(slices.Clone(s.files[:i]), func(done stagedFile) bool { return done.restore() == nil })
			s.files = s.files[i:]
			s.Discard()
			written = nil
			for _, k := range kept {
				written = append(written, k.path)
			}
			return written, err
		}
		written = append(written, f.path)
	}
	return written, nil
}

func (f stagedFile) restore() error {
	info, err := unchanged(f.path, f.after)
	if err != nil {
		return err
	}
	temp, err := writeBeside(f.path, f.before, info.Mode().Perm())
	if err == nil {
		err = os.Rename(temp, f.path)
	}
	if err != nil && temp != "" {
		_ = os.Remove(temp)
	}
	return err
}

// Discard removes what Stage wrote.
func (s *Staged) Discard() {
	for _, f := range s.files {
		_ = os.Remove(f.temp)
	}
}

// InFiles moves a position to the line that the rewritten files have it on.
func (c *Comments) InFiles(p token.Position) token.Position {
	if m, ok := c.lines[p.Filename]; ok {
		p.Line = lineIn(m.toNew, p.Line)
	}
	return p
}

// compare finds how the findings after the rewrite differ from the visible ones
// before it. A message can hold a line number or a count, so findings of a
// rule on the same line are the same.
func (c *Comments) compare(visible, hidden, after []found) {
	type place struct {
		rule, file string
		line       int
	}
	at := func(f found) place { return place{f.Rule, f.Pos.Filename, f.Pos.Line} }
	left := func(list []found, minus map[place]int) []found {
		var out []found
		for _, f := range list {
			if minus[at(f)] > 0 {
				minus[at(f)]--
				continue
			}
			out = append(out, f)
		}
		return out
	}
	count := func(list []found) map[place]int {
		n := map[place]int{}
		for _, f := range list {
			n[at(f)]++
		}
		return n
	}
	exact := without(after, visible)
	gone := without(visible, after)
	more, gone := left(exact, count(gone)), left(gone, count(exact))
	was := count(hidden)
	c.Back, c.Hidden, c.New = nil, nil, nil
	for _, f := range more {
		if was[at(f)] > 0 {
			was[at(f)]--
			c.Back = append(c.Back, f.Issue)
		} else {
			c.New = append(c.New, f.Issue)
		}
	}
	for _, f := range gone {
		c.Hidden = append(c.Hidden, f.Issue)
	}
}
