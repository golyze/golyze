// Package suppress reads //golyze:ignore comments: the rules each one names,
// the lines of its file it covers, and what is wrong with it.
package suppress

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/token"
	"slices"
	"strings"

	"github.com/golyze/golyze/internal/lazyregexp"
)

// Prefix starts every suppression comment.
const Prefix = "//" + lineForm

const (
	lineForm = "golyze:ignore"
	fileForm = "golyze:ignore-file"
)

// Comment is one //golyze:ignore or //golyze:ignore-file comment. Its
// positions and lines are those of the file as written, whatever //line
// directives say.
type Comment struct {
	Pos    token.Position
	Rules  []Rule
	Reason string
	// Problems says what is wrong with the comment. One with a problem
	// suppresses nothing.
	Problems []string

	Scope
}

// Scope is the lines of its file that a comment covers.
type Scope struct {
	WholeFile bool
	Covered   []Lines
	Holes     []Lines // the blocks inside Covered
}

// ScopeAt returns what a //golyze:ignore in the place of another comment would
// cover.
func ScopeAt(fset *token.FileSet, f *ast.File, g *ast.CommentGroup, at *ast.Comment) Scope {
	var c Comment
	c.place(fset, f, g, at)
	return c.Scope
}

// FollowsCode reports whether code stands before a comment on its line.
func FollowsCode(fset *token.FileSet, f *ast.File, at *ast.Comment) bool {
	tf := fset.File(at.Pos())
	return codeIn(f, tf.LineStart(tf.PositionFor(at.Pos(), false).Line), at.Pos())
}

// Rule is a rule ID in a comment.
type Rule struct {
	ID  string
	Pos token.Position
}

// Lines are those from one to another, both included.
type Lines struct{ From, To int }

// Covers reports whether the scope holds a line of its file.
func (s Scope) Covers(line int) bool {
	has := func(l Lines) bool { return l.From <= line && line <= l.To }
	return s.WholeFile || slices.ContainsFunc(s.Covered, has) && !slices.ContainsFunc(s.Holes, has)
}

// Parse returns the comments of a file parsed with its comments.
func Parse(fset *token.FileSet, f *ast.File) []*Comment {
	var out []*Comment
	for _, g := range f.Comments {
		for _, c := range g.List {
			if r := Read(fset.PositionFor(c.Pos(), false), c.Text); r != nil {
				if len(r.Problems) == 0 {
					r.place(fset, f, g, c)
				}
				out = append(out, r)
			} else if r := behind(fset, f, c); r != nil {
				out = append(out, r)
			}
		}
	}
	return out
}

// written is a //golyze:ignore with rule IDs, behind the text of another comment.
var written = lazyregexp.New(`[^/]//golyze:ignore(?:-file)?[ \t]+[\w.-]+/[\w.-]+(?:[\s,]|$)`)

// behind returns the //golyze:ignore that stands behind other text in a comment at
// the end of a line of code, where it is only more text, with that as its problem.
// Elsewhere such a text is taken for prose about golyze.
func behind(fset *token.FileSet, f *ast.File, c *ast.Comment) *Comment {
	at := written.Get().FindStringIndex(c.Text)
	if at == nil || !strings.HasPrefix(c.Text, "//") || !FollowsCode(fset, f, c) {
		return nil
	}
	r := &Comment{Pos: fset.PositionFor(c.Pos()+token.Pos(at[0]+1), false)}
	r.problem("this is part of the comment before it (put it on a line of its own above the code, or first in the comment)")
	return r
}

// InGoMod returns the comments in a go.mod, where none suppresses, with that as
// their only problem.
func InGoMod(name string, src []byte) []*Comment {
	var out []*Comment
	n := 0
	for line := range strings.Lines(string(src)) {
		n++
		at := strings.Index(line, "//")
		if at < 0 {
			continue
		}
		pos := token.Position{Filename: name, Line: n}
		if Read(pos, strings.TrimRight(line[at:], "\r\n")) == nil {
			behind := written.Get().FindStringIndex(line[at:])
			if behind == nil {
				continue
			}
			at += behind[0] + 1
		}
		pos.Column = at + 1
		c := &Comment{Pos: pos}
		c.problem("no comment suppresses a finding in go.mod")
		out = append(out, c)
	}
	return out
}

// Keep returns the edit of the comment's file, a part of src and what comes there,
// that leaves only these rules in it. Without any, the whole comment goes, with the
// space before it, or with its line when nothing else is on it.
func (c *Comment) Keep(src []byte, ids []string) (start, end int, text string) {
	if len(ids) > 0 {
		last := c.Rules[len(c.Rules)-1]
		return c.Rules[0].Pos.Offset, last.Pos.Offset + len(last.ID), strings.Join(ids, ",")
	}
	at := c.Pos.Offset
	line := bytes.LastIndexByte(src[:at], '\n') + 1
	end = len(src)
	if i := bytes.IndexByte(src[at:], '\n'); i >= 0 {
		end = at + i
	}
	start = line + len(bytes.TrimRight(src[line:at], " \t"))
	if start == line && end < len(src) {
		return start, end + 1, ""
	}
	if end > at && src[end-1] == '\r' {
		end--
	}
	return start, end, ""
}

// Read reads the text of a comment at a position, without what it covers, and
// returns nil for one that is not golyze's.
func Read(pos token.Position, comment string) *Comment {
	body, ok := strings.CutPrefix(comment, "//")
	if !ok {
		return nil
	}
	text := strings.TrimLeft(body, " \t")
	if !strings.HasPrefix(text, lineForm) {
		return nil
	}
	form, rest := cutSpace(text)
	known := form == lineForm || form == fileForm
	r := &Comment{Pos: pos, Scope: Scope{WholeFile: form == fileForm}}
	switch {
	case len(text) < len(body) && !known:
		return nil // prose
	case len(text) < len(body):
		r.problem("a space after // makes it an ordinary comment (write //%s)", form)
		return r
	case !known:
		r.problem("unknown form //%s (write //%s or //%s)", form, lineForm, fileForm)
		return r
	}
	list := strings.TrimLeft(rest, " \t")
	at := r.Pos
	at.Column += len(comment) - len(list)
	at.Offset += len(comment) - len(list)
	list, reason := cutSpace(list)
	r.Reason = strings.TrimSpace(reason)
	if strings.Trim(list, ",") == "" {
		r.problem("no rule ID (write //%s <linter>/<check>)", form)
		return r
	}
	if ids := strings.TrimSuffix(list, ","); ids != list && r.Reason != "" {
		next := "<linter>/<check>"
		if word, _ := cutSpace(r.Reason); strings.Contains(word, "/") {
			next = strings.TrimSuffix(word, ",")
		}
		r.problem("a space ends the list of rule IDs, and this one ends with a comma (write %s,%s without a space, or remove the comma)", ids, next)
		list = ids // which a rename still finds
	}
	for id := range strings.SplitSeq(list, ",") {
		if id == "" {
			r.problem("empty rule ID in %q", list)
			return r
		}
		r.Rules = append(r.Rules, Rule{ID: id, Pos: at})
		at.Column += len(id) + 1
		at.Offset += len(id) + 1
	}
	return r
}

func (c *Comment) problem(format string, args ...any) {
	c.Problems = append(c.Problems, fmt.Sprintf(format, args...))
}

func cutSpace(s string) (before, after string) {
	if i := strings.IndexAny(s, " \t"); i >= 0 {
		return s[:i], s[i:]
	}
	return s, ""
}

// place finds the lines the comment covers.
func (c *Comment) place(fset *token.FileSet, f *ast.File, g *ast.CommentGroup, at *ast.Comment) {
	switch {
	case c.WholeFile && at.Pos() > f.Package:
		c.problem("//%s must come before the package clause", fileForm)
		return
	case c.WholeFile:
		return
	case at.Pos() < f.Package:
		c.problem("//%s above the package clause covers no code (did you mean //%s?)", lineForm, fileForm)
		return
	}
	tf := fset.File(at.Pos())
	line := func(p token.Pos) int { return fset.PositionFor(p, false).Line }
	// Past the last line, lineStart is the end of the file.
	lineStart := func(n int) token.Pos {
		if n > tf.LineCount() {
			return token.Pos(tf.Base() + tf.Size())
		}
		return tf.LineStart(n)
	}
	own := line(at.Pos())
	if codeIn(f, lineStart(own), at.Pos()) {
		c.Covered = []Lines{{own, own}}
		return
	}
	// The End of a /* */ comment counts no \r, and can be on an earlier line.
	end := g.List[len(g.List)-1]
	last := line(end.Pos()) + strings.Count(end.Text, "\n")
	nodes := startingIn(f, g.End(), lineStart(last+1)) // after a /* */ comment
	if len(nodes) == 0 {
		nodes = startingIn(f, lineStart(last+1), lineStart(last+2))
	}
	if len(nodes) == 0 {
		more := ""
		if at != g.List[len(g.List)-1] {
			more = "; only //" + fileForm + " can suppress a finding on a comment that has no code below it"
		}
		c.problem("no code starts on the next line (put the comment directly above the code, or at the end of its line)%s", more)
		return
	}
	first := own
	if docOf(nodes[0]) == g {
		first = line(g.Pos())
	}
	c.Covered = []Lines{{first, last}}
	c.addNodes(fset, nodes)
}

// addNodes adds the lines of code that a comment on a line of its own is above.
func (s *Scope) addNodes(fset *token.FileSet, nodes []ast.Node) {
	line := func(p token.Pos) int { return fset.PositionFor(p, false).Line }
	for _, n := range nodes {
		s.Covered = append(s.Covered, Lines{line(n.Pos()), line(n.End())})
		ast.Inspect(n, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.BlockStmt:
				s.Holes = append(s.Holes, Lines{line(n.Lbrace) + 1, line(n.Rbrace) - 1})
				return false
			case *ast.CaseClause:
				s.Holes = append(s.Holes, Lines{line(n.Colon) + 1, line(n.End())})
			case *ast.CommClause:
				s.Holes = append(s.Holes, Lines{line(n.Colon) + 1, line(n.End())})
			}
			return true
		})
	}
}

// codeIn reports whether code stands in [from, to), a part of a line. Every
// token that can be the only one there starts or ends a node.
func codeIn(f *ast.File, from, to token.Pos) bool {
	found := false
	inspectIn(f, from, to, func(n ast.Node) bool {
		found = found || from <= n.Pos() && n.Pos() < to || from < n.End() && n.End() <= to
		return !found
	})
	return found
}

// startingIn returns the outermost nodes that start in [from, to).
func startingIn(f *ast.File, from, to token.Pos) []ast.Node {
	var out []ast.Node
	inspectIn(f, from, to, func(n ast.Node) bool {
		if from <= n.Pos() && n.Pos() < to {
			out = append(out, n)
			return false
		}
		return true
	})
	return out
}

// inspectIn walks the nodes of a file that overlap [from, to), comments left
// out.
func inspectIn(f *ast.File, from, to token.Pos, visit func(ast.Node) bool) {
	ast.Inspect(f, func(n ast.Node) bool {
		switch n.(type) {
		case nil, *ast.CommentGroup:
			return false
		case *ast.File:
			return true
		}
		return n.Pos() < to && n.End() > from && visit(n)
	})
}

func docOf(n ast.Node) *ast.CommentGroup {
	switch n := n.(type) {
	case *ast.FuncDecl:
		return n.Doc
	case *ast.GenDecl:
		return n.Doc
	case *ast.ImportSpec:
		return n.Doc
	case *ast.ValueSpec:
		return n.Doc
	case *ast.TypeSpec:
		return n.Doc
	case *ast.Field:
		return n.Doc
	}
	return nil
}
