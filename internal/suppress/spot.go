package suppress

import (
	"bytes"
	"go/ast"
	"go/parser"
	"go/token"
	"slices"
	"strings"
)

// Spots finds where new //golyze:ignore comments can go in a file.
type Spots struct {
	fset     *token.FileSet
	file     *ast.File
	pos      *token.File
	comments []*Comment
	// split are the comments and strings over several lines.
	split []span
	// foreign are the lines with a comment of another tool alone.
	foreign map[int]bool
}

type span struct{ from, to token.Pos }

// Spot is a place for a comment: at the end of a line or, with Above, on a line
// of its own above it.
type Spot struct {
	Line  int
	Above bool
}

// ReadSpots returns nil for a file with a syntax error, and for one with a //line
// directive, which can show a finding on another line than the one it is on.
func ReadSpots(src []byte) *Spots {
	// The ends in go/ast count no \r in a comment or string, and are too early.
	src = bytes.ReplaceAll(src, []byte("\r\n"), []byte("\n"))
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "", src, parser.ParseComments|parser.SkipObjectResolution)
	if err != nil {
		return nil
	}
	s := &Spots{fset: fset, file: f, pos: fset.File(f.Package), foreign: map[int]bool{}}
	for _, g := range f.Comments {
		for _, c := range g.List {
			if strings.HasPrefix(c.Text, "//line ") || strings.HasPrefix(c.Text, "/*line ") {
				return nil
			}
			s.addSplit(c)
		}
	}
	ast.Inspect(f, func(n ast.Node) bool {
		if n, ok := n.(*ast.BasicLit); ok {
			s.addSplit(n)
		}
		return true
	})
	for _, c := range ForeignComments(f) {
		if !FollowsCode(fset, f, c.Comment) {
			s.foreign[s.line(c.Comment.Pos())] = true
		}
	}
	s.comments = Parse(fset, f)
	return s
}

func (s *Spots) addSplit(n ast.Node) {
	if s.line(n.Pos()) < s.line(n.End()) {
		s.split = append(s.split, span{n.Pos(), n.End()})
	}
}

func (s *Spots) line(p token.Pos) int { return s.pos.PositionFor(p, false).Line }

// start returns where a line starts, which past the last one is the end of the file.
func (s *Spots) start(line int) token.Pos {
	if line > s.pos.LineCount() {
		return token.Pos(s.pos.Base() + s.pos.Size())
	}
	return s.pos.LineStart(line)
}

// For returns where a comment for a rule can go so that it covers a line: at its
// end or, if none can stand there, as close above it as possible. There is none
// when a comment covers the line for the rule already.
func (s *Spots) For(rule string, line int) (Spot, bool) {
	if s == nil || line < s.line(s.file.Package) || line > s.pos.LineCount() {
		return Spot{}, false
	}
	for _, c := range s.comments {
		if len(c.Problems) == 0 && c.Covers(line) && slices.ContainsFunc(c.Rules, func(r Rule) bool { return r.ID == rule }) {
			return Spot{}, false
		}
	}
	if s.endIsFree(line) {
		return Spot{Line: line}, true
	}
	at := s.above(line)
	if at == 0 {
		return Spot{}, false
	}
	// golangci-lint looks for its comment directly above the code.
	for s.foreign[at-1] {
		at--
	}
	return Spot{Line: at, Above: true}, true
}

// endIsFree reports whether a line has code and ends with it.
func (s *Spots) endIsFree(line int) bool {
	start, next := s.start(line), s.start(line+1)
	if !codeIn(s.file, start, next) || s.inside(next) {
		return false
	}
	for _, g := range s.file.Comments {
		for _, c := range g.List {
			if start < c.End() && c.Pos() < next && !codeIn(s.file, c.End(), next) {
				return false
			}
		}
	}
	return true
}

// inside reports whether a line starts inside a comment or a string.
func (s *Spots) inside(start token.Pos) bool {
	return slices.ContainsFunc(s.split, func(in span) bool { return in.from < start && start < in.to })
}

// above returns the closest line that a comment above it covers this one from, or 0.
func (s *Spots) above(line int) int {
	if at, ok := s.aboveComment(line); ok {
		return at
	}
	for at := line; at > s.line(s.file.Package); at-- {
		start := s.start(at)
		if s.inside(start) {
			continue
		}
		nodes := startingIn(s.file, start, s.start(at+1))
		var covered Scope
		covered.addNodes(s.fset, nodes)
		if covered.Covers(line) {
			if preamble(nodes) {
				return 0
			}
			return at
		}
	}
	return 0
}

// aboveComment is above for a line of a comment that has code directly below it.
func (s *Spots) aboveComment(line int) (at int, ok bool) {
	for _, g := range s.file.Comments {
		last := s.line(g.End())
		if line < s.line(g.Pos()) || line > last || g.Pos() < s.file.Package || codeIn(s.file, s.start(s.line(g.Pos())), g.Pos()) {
			continue
		}
		below := last
		nodes := startingIn(s.file, g.End(), s.start(last+1)) // after a /* */ comment
		if len(nodes) == 0 {
			below++
			nodes = startingIn(s.file, s.start(below), s.start(below+1))
		}
		switch {
		case len(nodes) == 0:
			return 0, false
		case preamble(nodes):
			return 0, true
		case docOf(nodes[0]) == g && below > last:
			return below, true // where gofmt puts it in a doc comment
		}
		for _, c := range g.List {
			if line <= s.line(c.End()) {
				return s.line(c.Pos()), true
			}
		}
	}
	return 0, false
}

// preamble reports whether cgo would take a comment above the nodes for C code.
func preamble(nodes []ast.Node) bool {
	isC := func(spec ast.Spec) bool {
		i, ok := spec.(*ast.ImportSpec)
		return ok && i.Path.Value == `"C"`
	}
	return slices.ContainsFunc(nodes, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.GenDecl:
			return slices.ContainsFunc(n.Specs, isC)
		case *ast.ImportSpec:
			return isC(n)
		}
		return false
	})
}

// Insert returns the text of the file with a comment there.
func (at Spot) Insert(src []byte, comment string) []byte {
	start := 0
	for range at.Line - 1 {
		start += bytes.IndexByte(src[start:], '\n') + 1
	}
	line, _, _ := bytes.Cut(src[start:], []byte("\n"))
	if !at.Above {
		end := start + len(bytes.TrimRight(line, " \t\r"))
		rest := src[start+len(bytes.TrimSuffix(line, []byte("\r"))):]
		return slices.Concat(src[:end], []byte(" "+comment), rest)
	}
	indent := line[:len(line)-len(bytes.TrimLeft(line, " \t"))]
	newline := "\n"
	if bytes.HasSuffix(src[:start], []byte("\r\n")) {
		newline = "\r\n"
	}
	return slices.Concat(src[:start], indent, []byte(comment+newline), src[start:])
}
