package migrate

import (
	"bytes"
	"cmp"
	"errors"
	"go/ast"
	"go/format"
	"go/parser"
	"go/scanner"
	"go/token"
	"slices"
	"strings"

	"github.com/golyze/golyze/internal/suppress"
)

// goSource is a Go file whose comments migrate rewrites. Its lines are those
// of the file as written, whatever //line directives say.
type goSource struct {
	path  string
	src   []byte
	fset  *token.FileSet
	file  *ast.File
	lines []sourceLine // by line number; the first is unused
	// nodes are what the comment groups belong to.
	nodes map[*ast.CommentGroup][]ast.Node
	// comments are the suppression comments of other tools, by position.
	comments []*foreignComment

	edits []edit
}

type sourceLine struct {
	from, to int  // the offsets of its text
	code     bool // it holds code, not just comments
	// open: the line ends inside a string or a comment.
	open bool
	// comment is the // comment at its end.
	comment *ast.Comment
}

// edit replaces the bytes in [from, to).
type edit struct {
	from, to int
	text     string
}

func parseSource(path string, src []byte) (*goSource, error) {
	s := &goSource{path: path, src: src, fset: token.NewFileSet(), nodes: map[*ast.CommentGroup][]ast.Node{}}
	var err error
	if s.file, err = parser.ParseFile(s.fset, path, src, parser.ParseComments|parser.SkipObjectResolution); err != nil {
		return nil, err
	}
	tf := s.fset.File(s.file.FileStart)
	s.lines = make([]sourceLine, tf.LineCount()+1)
	for n := 1; n < len(s.lines); n++ {
		to := len(src)
		if n < tf.LineCount() {
			to = tf.Offset(tf.LineStart(n+1)) - 1
		}
		l := &s.lines[n]
		l.from, l.to = tf.Offset(tf.LineStart(n)), to
		if l.to > l.from && src[l.to-1] == '\n' { // the last line
			l.to--
		}
		if l.to > l.from && src[l.to-1] == '\r' {
			l.to--
		}
	}
	for t := range tokens(src) {
		last := t.line + strings.Count(t.text, "\n")
		for n := t.line; n <= last; n++ {
			s.lines[n].code = s.lines[n].code || !t.comment
			s.lines[n].open = s.lines[n].open || n < last
		}
	}
	for node, groups := range ast.NewCommentMap(s.fset, s.file, s.file.Comments) {
		for _, g := range groups {
			s.nodes[g] = append(s.nodes[g], node)
		}
	}
	for _, g := range s.file.Comments {
		for _, c := range g.List {
			if strings.HasPrefix(c.Text, "//") {
				s.lines[s.line(c.Pos())].comment = c
			}
		}
	}
	return s, nil
}

func (s *goSource) line(p token.Pos) int   { return s.fset.PositionFor(p, false).Line }
func (s *goSource) offset(p token.Pos) int { return s.fset.File(p).Offset(p) }

func (s *goSource) end() int { return len(s.lines) - 1 }

type sourceToken struct {
	offset  int
	line    int
	text    string
	comment bool
}

// tokens yields the tokens of a file but for the semicolons that ends of lines
// stand for.
func tokens(src []byte) func(yield func(sourceToken) bool) {
	return func(yield func(sourceToken) bool) {
		fset := token.NewFileSet()
		f := fset.AddFile("", -1, len(src))
		var sc scanner.Scanner
		sc.Init(f, src, nil, scanner.ScanComments)
		for {
			pos, tok, lit := sc.Scan()
			switch {
			case tok == token.EOF:
				return
			case tok == token.SEMICOLON && lit != ";":
				continue
			case lit == "":
				lit = tok.String()
			}
			if !yield(sourceToken{f.Offset(pos), fset.PositionFor(pos, false).Line, lit, tok == token.COMMENT}) {
				return
			}
		}
	}
}

// probe is a rule ID that stands for any.
const probe = "golyze/probe"

// scopeAbove returns what a //golyze:ignore comment would cover on a line of its
// own above line n, as lines of the file as it is.
func (s *goSource) scopeAbove(n int) func(line int) bool {
	at := s.lines[n].from
	comments := parseOwn(slices.Concat(s.src[:at], []byte("//golyze:ignore "+probe+"\n"), s.src[at:]))
	return func(line int) bool {
		if line >= n {
			line++ // below the new line
		}
		return comments[n] != nil && comments[n].Covers(line)
	}
}

// parseOwn returns golyze's comments without a mistake by line.
func parseOwn(src []byte) map[int]*suppress.Comment {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "", src, parser.ParseComments|parser.SkipObjectResolution)
	if err != nil {
		return nil
	}
	out := map[int]*suppress.Comment{}
	for _, c := range suppress.Parse(fset, f) {
		if len(c.Problems) == 0 {
			out[c.Pos.Line] = c
		}
	}
	return out
}

// newline is how the lines of the file end.
func (s *goSource) newline() string {
	if bytes.Contains(s.src, []byte("\r\n")) {
		return "\r\n"
	}
	return "\n"
}

func (s *goSource) edit(from, to int, text string) { s.edits = append(s.edits, edit{from, to, text}) }

// insertAbove adds a line above line n, indented as that is.
func (s *goSource) insertAbove(n int, text string) {
	l := s.lines[n]
	code := bytes.TrimLeft(s.src[l.from:l.to], " \t")
	indent := string(s.src[l.from : l.to-len(code)])
	s.edit(l.from, l.from, indent+text+s.newline())
}

// removeLine drops a line that holds only the last comment of a group, or one
// among others, with the empty comment line that sets a directive apart from
// the text above it.
func (s *goSource) removeLine(n int, g *ast.CommentGroup) {
	from, to := n, n
	if n == s.line(g.End()) && n > s.line(g.Pos()) && strings.TrimSpace(string(s.src[s.lines[n-1].from:s.lines[n-1].to])) == "//" {
		from--
	}
	s.edit(s.lines[from].from, s.start(to+1), "")
}

// start is where line n starts, which can be the one past the last.
func (s *goSource) start(n int) int {
	if n >= len(s.lines) {
		return len(s.src)
	}
	return s.lines[n].from
}

// result applies the edits. A file that gofmt accepted is formatted again.
func (s *goSource) result() ([]byte, error) {
	formatted, err := format.Source(s.src)
	clean := err == nil && bytes.Equal(formatted, s.src)
	edits := slices.Clone(s.edits)
	// An insertion comes before what replaces the text at its place.
	slices.SortStableFunc(edits, func(a, b edit) int { return cmp.Or(a.from-b.from, a.to-b.to) })
	var out []byte
	at := 0
	for _, e := range edits {
		if e.from > at {
			out = append(out, s.src[at:e.from]...)
		}
		out = append(out, e.text...)
		at = max(at, e.to)
	}
	out = append(out, s.src[at:]...)
	if clean {
		if out, err = format.Source(out); err != nil {
			return nil, err
		}
	} else if _, err = parser.ParseFile(token.NewFileSet(), s.path, out, parser.ParseComments|parser.SkipObjectResolution); err != nil {
		return nil, err
	}
	if !slices.Equal(code(s.src), code(out)) {
		return nil, errors.New("its code would change")
	}
	return out, nil
}

// code lists the tokens of a file that are no comments.
func code(src []byte) []string {
	var out []string
	for t := range tokens(src) {
		if !t.comment {
			out = append(out, t.text)
		}
	}
	return out
}

// edited says whether an edit touches the comment that starts at an offset.
func (s *goSource) edited(offset, length int) bool {
	return slices.ContainsFunc(s.edits, func(e edit) bool { return e.from < offset+length && offset < e.to })
}

// lineMap relates the lines of two versions of a file that differ in their
// comments only.
type lineMap struct{ toOld, toNew []int }

// mapLines relates the lines of the file to those of result.
func (s *goSource) mapLines(after []byte) lineMap {
	before := s.src
	// A comment that stays has the same text behind the same code.
	type place struct {
		code int
		text string
	}
	var oldCode []int
	oldComments := map[place][]int{}
	for t := range tokens(before) {
		if t.comment {
			if at := (place{len(oldCode), t.text}); !s.edited(t.offset, len(t.text)) {
				oldComments[at] = append(oldComments[at], t.line)
			}
		} else {
			oldCode = append(oldCode, t.line)
		}
	}
	m := lineMap{make([]int, bytes.Count(after, []byte("\n"))+2), make([]int, bytes.Count(before, []byte("\n"))+2)}
	code := 0
	set := func(t sourceToken, line int) {
		for i := range strings.Count(t.text, "\n") + 1 {
			if m.toOld[t.line+i] == 0 {
				m.toOld[t.line+i] = line + i
			}
		}
	}
	type comment struct {
		sourceToken
		at place
	}
	var comments []comment
	for t := range tokens(after) {
		if t.comment {
			comments = append(comments, comment{t, place{code, t.text}})
		} else if code < len(oldCode) {
			set(t, oldCode[code])
			code++
		}
	}
	for _, t := range comments {
		if lines := oldComments[t.at]; len(lines) > 0 {
			oldComments[t.at] = lines[1:]
			set(t.sourceToken, lines[0])
		}
	}
	// Blank lines and changed comments stand as far above the next line as
	// before.
	next := len(m.toNew) - 1
	for n := len(m.toOld) - 1; n > 0; n-- {
		if m.toOld[n] == 0 {
			m.toOld[n] = max(1, next-1)
		}
		next = m.toOld[n]
	}
	for n := len(m.toOld) - 1; n > 0; n-- {
		if o := m.toOld[n]; o < len(m.toNew) {
			m.toNew[o] = n
		}
	}
	for o := 1; o < len(m.toNew); o++ {
		if m.toNew[o] == 0 {
			m.toNew[o] = max(1, m.toNew[o-1])
		}
	}
	return m
}

func lineIn(lines []int, n int) int {
	if n <= 0 || n >= len(lines) {
		return n
	}
	return lines[n]
}
