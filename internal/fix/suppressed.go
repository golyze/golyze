package fix

import (
	"bytes"
	"cmp"
	"go/ast"
	"go/parser"
	"go/scanner"
	"go/token"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/golyze/golyze/internal/report"
	"github.com/golyze/golyze/internal/suppress"
)

// ParseText returns nil for a file without //golyze:ignore or with a syntax
// error, about which the methods have nothing to say.
func ParseText(src []byte) *Text {
	if !bytes.Contains(src, []byte("//golyze:ignore")) {
		return nil
	}
	return parseText(src)
}

// Keep returns the edits of a fix to the file, in order, so that afterwards
// each //golyze:ignore covers the code that it did. The lines that they add
// below one go above it. It reports false when a comment would cover other code
// all the same: it would hide findings that nobody saw, and the number of
// comments, which golyze/new-suppression goes by, would not change.
func (c *Text) Keep(fix []report.Edit) ([]report.Edit, bool) {
	if c == nil {
		return fix, true
	}
	if slices.ContainsFunc(fix, func(e report.Edit) bool { return e.End > len(c.src) }) {
		return fix, false // the file changed since the fix was made
	}
	out := slices.Clone(fix)
	for i, e := range fix {
		if e.Start != e.End {
			continue
		}
		to, text := c.place(e)
		if !slices.ContainsFunc(fix, func(o report.Edit) bool { return o.Start < o.End && o.Start < e.Start && o.End > to }) {
			out[i] = report.Edit{File: e.File, Start: to, End: to, Text: text}
		}
	}
	slices.SortStableFunc(out, func(a, b report.Edit) int { return cmp.Or(a.Start-b.Start, a.End-b.End) })
	return out, c.coversSame(out)
}

// Text is the text of a file with its suppression comments.
type Text struct {
	src      []byte
	file     *ast.File
	pos      *token.File
	comments []*suppress.Comment
	tokens   []codeToken

	above func() map[int]int
	cuts  func() []int
	parts map[string]*Text // by the declarations in them
}

// codeToken is a token that is no comment, on the line that it starts on.
type codeToken struct {
	at, line int
	text     string
}

// parseText returns nil for a file with a syntax error.
func parseText(src []byte) *Text {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "", src, parser.ParseComments|parser.SkipObjectResolution)
	if err != nil {
		return nil
	}
	c := &Text{src: src, file: f, pos: fset.File(f.FileStart), parts: map[string]*Text{}}
	c.above, c.cuts = sync.OnceValue(c.findAbove), sync.OnceValue(c.findCuts)
	for _, s := range suppress.Parse(fset, f) {
		if !s.WholeFile {
			c.comments = append(c.comments, s)
		}
	}
	var s scanner.Scanner
	s.Init(token.NewFileSet().AddFile("", -1, len(src)), src, nil, 0)
	for {
		pos, tok, lit := s.Scan()
		if tok == token.EOF {
			return c
		}
		if tok == token.SEMICOLON && lit != ";" {
			continue // not in the text
		}
		at := int(pos) - 1
		c.tokens = append(c.tokens, codeToken{at, c.line(at), cmp.Or(lit, tok.String())})
	}
}

func (c *Text) offset(p token.Pos) int { return c.pos.Offset(p) }

func (c *Text) line(at int) int { return c.pos.PositionFor(c.pos.Pos(at), false).Line }

// next returns the index of the first token at an offset or after it.
func (c *Text) next(at int) int {
	i, _ := slices.BinarySearchFunc(c.tokens, at, func(t codeToken, at int) int { return t.at - at })
	return i
}

// findAbove returns the comment groups with a //golyze:ignore on lines of their
// own, by the offset of the code that they are directly above.
func (c *Text) findAbove() map[int]int {
	out := map[int]int{}
	for _, s := range c.comments {
		i, found := slices.BinarySearchFunc(c.file.Comments, s.Pos.Offset, func(g *ast.CommentGroup, at int) int { return c.offset(g.Pos()) - at })
		if !found {
			i-- // the comment is in the group before
		}
		start, end := c.offset(c.file.Comments[i].Pos()), c.offset(c.file.Comments[i].End())
		line, _ := lineOf(c.src, start, start)
		next := c.next(end)
		if len(bytes.TrimSpace(c.src[line:start])) == 0 && next < len(c.tokens) && c.tokens[next].line <= c.line(end)+1 {
			out[c.tokens[next].at] = start
		}
	}
	return out
}

// findCuts returns the starts of the lines after declarations, where the file
// can be cut into parts that parse on their own.
func (c *Text) findCuts() []int {
	var out []int
	for i, d := range c.file.Decls {
		end := c.offset(d.End())
		_, cut := lineOf(c.src, end, end)
		if last := i == len(c.file.Decls)-1; !last && c.offset(c.file.Decls[i+1].Pos()) >= cut && !bytes.Contains(c.src[end:cut], []byte("/*")) {
			out = append(out, cut)
		}
	}
	return out
}

// part returns the declarations that edits touch, each with the next one, which
// a comment can come to stand above, as a text of its own with the edits in it.
// Parsing the whole file for each fix takes seconds in one with many fixes and
// comments.
func (c *Text) part(in edits) (*Text, edits) {
	starts := append([]int{0}, c.cuts()...)
	end := func(i int) int {
		if i+1 < len(starts) {
			return starts[i+1]
		}
		return len(c.src)
	}
	src, moved := []byte("package p\n"), slices.Clone(in)
	key, next := "", 0 // the declarations before next are in src or left out
	for i, e := range in {
		first := sort.Search(len(starts)-1, func(i int) bool { return end(i) >= e.Start })
		last := first
		for last+1 < len(starts) && starts[last+1] <= e.End {
			last++
		}
		last = min(last+1, len(starts)-1)
		for d := max(first, next); d <= last; d++ {
			if d == 0 {
				src = nil // it has the package clause
			}
			src = append(src, c.src[starts[d]:end(d)]...)
			key += strconv.Itoa(d) + " "
		}
		next = max(next, last+1)
		// src ends with the declarations up to the one before next.
		by := len(src) - end(next-1)
		moved[i].Start += by
		moved[i].End += by
	}
	if !bytes.Contains(src, []byte("//golyze:ignore")) {
		return &Text{}, nil
	}
	p, ok := c.parts[key]
	if !ok {
		p = parseText(src)
		c.parts[key] = p
	}
	if p == nil {
		return c, in
	}
	return p, moved
}

// aside returns where a declaration of its own goes for an import added at an
// offset in a declaration with a //golyze:ignore above it or above one of its
// imports. gofmt can sort one in the group under the comment.
func (c *Text) aside(at int) (int, bool) {
	if c == nil {
		return 0, false
	}
	for _, d := range c.file.Decls {
		if d, ok := d.(*ast.GenDecl); ok && d.Tok == token.IMPORT && at < c.offset(d.End()) {
			start, found := c.offset(d.Pos()), false
			if d.Doc != nil {
				start = c.offset(d.Doc.Pos())
			}
			for next, comment := range c.above() {
				if next == c.offset(d.Pos()) { // also when it is no Doc, before a /* */ comment
					start, found = comment, true
				}
				found = found || start <= comment && comment < c.offset(d.End())
			}
			return start, found && start <= at
		}
	}
	return 0, false
}

// place returns where to insert the text of an edit, and how.
func (c *Text) place(e report.Edit) (int, string) {
	if specs := strings.TrimSpace(e.Text); areImports(specs) {
		if at, ok := c.aside(e.Start); ok {
			if strings.Contains(specs, "\n") {
				specs = "(\n\t" + specs + "\n)"
			}
			return at, "import " + specs + "\n\n"
		}
	}
	if !strings.HasSuffix(strings.TrimRight(e.Text, " \t"), "\n") || areComments(e.Text) {
		return e.Start, e.Text
	}
	i := c.next(e.Start)
	if i == len(c.tokens) {
		return e.Start, e.Text
	}
	next := c.tokens[i].at
	comment, ok := c.above()[next]
	if !ok {
		return e.Start, e.Text
	}
	line, _ := lineOf(c.src, next, next)
	switch e.Start {
	case next:
		return comment, e.Text
	case line:
		at, _ := lineOf(c.src, comment, comment)
		return at, e.Text
	}
	return e.Start, e.Text
}

func areImports(text string) bool {
	if !strings.ContainsAny(text, "\"`") {
		return false
	}
	f, err := parser.ParseFile(token.NewFileSet(), "", "package p\nimport (\n"+text+"\n)\n", parser.ImportsOnly)
	return err == nil && len(f.Imports) > 0
}

// areComments reports whether text is lines of // comments, which cover
// nothing and leave a comment above them one of their group.
func areComments(text string) bool {
	lines := strings.TrimSpace(text)
	for line := range strings.Lines(lines) {
		if !strings.HasPrefix(strings.TrimLeft(line, " \t"), "//") {
			return false
		}
	}
	return lines != "" && strings.Count(text, "\n") == strings.Count(lines, "\n")+1
}

// coversSame reports whether each comment that is left after the edits covers
// the code that it did, or what an edit made of that.
func (c *Text) coversSame(edits edits) bool {
	if c == nil || len(edits) == 0 {
		return true
	}
	p, in := c.part(edits)
	if !slices.ContainsFunc(p.comments, func(s *suppress.Comment) bool { return p.near(s, in) }) {
		return true
	}
	after := parseText(in.apply(p.src))
	if after == nil {
		// Text that an edit opens can end in a later part.
		p, in, after = c, edits, parseText(edits.apply(c.src))
	}
	if after == nil {
		return true // the fix is dropped for the syntax error
	}
	for was, is := range p.pairs(after, in) {
		if p.near(was, in) && !p.sameCode(after, in, was, is) {
			return false
		}
	}
	return true
}

// near reports whether an edit touches a comment, what it covers or, when that
// is nothing, the lines up to the next code.
func (c *Text) near(s *suppress.Comment, edits edits) bool {
	start, _ := lineOf(c.src, s.Pos.Offset, s.Pos.Offset)
	end := len(c.src)
	last := 0
	for _, l := range s.Covered {
		last = max(last, l.To)
		if at := c.pos.Offset(c.pos.LineStart(l.From)); at < start {
			start = at
		}
	}
	if last == 0 {
		if i := c.next(s.Pos.Offset); i < len(c.tokens) {
			last = c.tokens[i].line
		}
	}
	if last > 0 && last < c.pos.LineCount() {
		end = c.pos.Offset(c.pos.LineStart(last + 1))
	}
	return slices.ContainsFunc(edits, func(e report.Edit) bool { return e.Start <= end && e.End >= start })
}

// pairs returns the comments before the edits with those after them. A comment
// that an edit wrote again is the next one with the same text.
func (c *Text) pairs(after *Text, edits edits) map[*suppress.Comment]*suppress.Comment {
	out, taken := map[*suppress.Comment]*suppress.Comment{}, map[*suppress.Comment]bool{}
	var rest []*suppress.Comment
	for _, s := range c.comments {
		at, kept := edits.moved(s.Pos.Offset)
		i, found := slices.BinarySearchFunc(after.comments, at, func(o *suppress.Comment, at int) int { return o.Pos.Offset - at })
		if !kept || !found {
			rest = append(rest, s)
			continue
		}
		out[s], taken[after.comments[i]] = after.comments[i], true
	}
	for _, s := range rest {
		for _, o := range after.comments {
			if !taken[o] && after.comment(o) == c.comment(s) {
				out[s], taken[o] = o, true
				break
			}
		}
	}
	return out
}

func (c *Text) comment(s *suppress.Comment) string {
	text, _, _ := bytes.Cut(c.src[s.Pos.Offset:], []byte("\n"))
	return string(bytes.TrimSpace(text))
}

// covered returns the tokens that a comment covers.
func (c *Text) covered(s *suppress.Comment) []codeToken {
	if len(s.Covered) == 0 {
		return nil
	}
	first, last := s.Covered[0].From, 0
	for _, l := range s.Covered {
		first, last = min(first, l.From), max(last, l.To)
	}
	i, _ := slices.BinarySearchFunc(c.tokens, first, func(t codeToken, line int) int { return t.line - line })
	var out []codeToken
	for _, t := range c.tokens[i:] {
		if t.line > last {
			break
		}
		if s.Covers(t.line) {
			out = append(out, t)
		}
	}
	return out
}

func (c *Text) sameCode(after *Text, edits edits, was, is *suppress.Comment) bool {
	covered, still := c.covered(was), after.covered(is)
	for _, t := range covered {
		if at, kept := edits.moved(t.at); kept && !is.Covers(after.line(at)) {
			return false
		}
	}
	for _, t := range still {
		at, by := edits.origin(t.at)
		if by == nil {
			if i := c.next(at); i < len(c.tokens) && c.tokens[i].at == at && !was.Covers(c.tokens[i].line) {
				return false
			}
			continue
		}
		if c.next(by.Start) == c.next(by.End) && (len(covered) == 0 || strings.Contains(by.Text, "\n")) {
			return false
		}
		// One edit can write under the comment what another one removes.
		for _, e := range edits {
			if slices.ContainsFunc(c.tokens[c.next(e.Start):c.next(e.End)], func(t codeToken) bool { return !was.Covers(t.line) }) {
				return false
			}
		}
	}
	return (len(covered) == 0) == (len(still) == 0)
}

// moved returns where the text at an offset is after the edits, and false when
// one replaced it.
func (s edits) moved(at int) (int, bool) {
	to := at
	for _, e := range s {
		if e.End > at {
			return to, e.Start > at || e.Start == e.End
		}
		to += len(e.Text) - (e.End - e.Start)
	}
	return to, true
}

// origin is the opposite: it returns where text was before the edits, or the
// edit that it is from.
func (s edits) origin(at int) (int, *report.Edit) {
	for i, e := range s {
		if at < e.Start {
			break
		}
		if at < e.Start+len(e.Text) {
			return 0, &s[i]
		}
		at += (e.End - e.Start) - len(e.Text)
	}
	return at, nil
}

// sameBelow reports whether the comments of two texts cover the same code.
func sameBelow(a, b []byte) bool {
	if !bytes.Contains(a, []byte("//golyze:ignore")) {
		return true
	}
	x, y := parseText(a), parseText(b)
	if x == nil || y == nil {
		return true
	}
	return slices.Equal(x.below(), y.below())
}

// below returns, sorted, each comment with the names and values that it covers.
func (c *Text) below() []string {
	var out []string
	for _, s := range c.comments {
		var covered []string
		for _, t := range c.covered(s) {
			if token.IsIdentifier(t.text) || t.text[0] >= '0' && t.text[0] <= '9' || strings.ContainsRune("\"`'", rune(t.text[0])) {
				covered = append(covered, t.text)
			}
		}
		slices.Sort(covered)
		out = append(out, c.comment(s)+"\n"+strings.Join(covered, "\n"))
	}
	slices.Sort(out)
	return out
}
