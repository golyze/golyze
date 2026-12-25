package engine

import (
	"bytes"
	"go/ast"
	"go/scanner"
	"go/token"
	"path/filepath"
	"slices"
	"strings"

	"github.com/golyze/golyze/internal/check"
)

// placer says where the code of a package is: in its files as their authors
// wrote them, and where golyze reports it, which follows //line directives.
//
// For a file that imports "C", the package holds what cgo made of it. cgo adds
// a header, which names the file, and writes other code for a use of C, with
// directives that lead back to the lines and columns of the file. It takes those
// from the directives of the author, where there are any.
type placer struct {
	unit *check.Unit
	fset *token.FileSet
	read func(string) ([]byte, error)
	cgo  map[*token.File]*cgoFile
	// moved are the files whose package clause a //line directive moves to
	// another file name, by that name.
	moved map[string]*token.File
}

// cgoFile is a file of the output of cgo.
type cgoFile struct {
	output *token.File
	source string // the name of the file that it was made from
	start  token.Pos
	// tree is that of the output, until anchors is set.
	tree    *ast.File
	anchors []anchor
	// text and made are the lines of the source and of the output, which only
	// columns that no directive tells need.
	text, made [][]byte
}

// anchor is a place in the output of cgo whose place in the source is known: the
// start, and where the code after each directive of the author starts.
type anchor struct {
	pos               token.Pos
	written, assigned token.Position
}

func newPlacer(u *check.Unit, fset *token.FileSet, read func(string) ([]byte, error)) *placer {
	pl := &placer{unit: u, fset: fset, read: read, cgo: map[*token.File]*cgoFile{}, moved: map[string]*token.File{}}
	for _, f := range u.Files {
		tf := fset.File(f.FileStart)
		name := tf.Name()
		if !slices.Contains(u.Pkg.Sources, name) {
			c := pl.cgoFile(f, tf)
			if c == nil {
				continue
			}
			pl.cgo[tf] = c
			name = fset.PositionFor(c.start, true).Filename
		}
		if at := fset.PositionFor(f.Pos(), true).Filename; at != "" && at != name && strings.HasSuffix(name, ".go") {
			pl.moved[at] = tf
		}
	}
	return pl
}

// cgoFile returns what is known of f when cgo made it from a file of the
// package, and nil otherwise.
func (pl *placer) cgoFile(f *ast.File, output *token.File) *cgoFile {
	if !pl.unit.Pkg.Compiled || len(f.Comments) < 2 {
		return nil
	}
	header := f.Comments[1].List[0]
	line := output.PositionFor(header.Pos(), false).Line
	if !strings.HasPrefix(header.Text, "//line ") || header.Pos() > f.Package || line >= output.LineCount() {
		return nil
	}
	start := output.LineStart(line + 1)
	source := pl.sourceNamed(output.PositionFor(start, true).Filename)
	if source == "" {
		return nil
	}
	return &cgoFile{output: output, source: source, start: start, tree: f}
}

// sourceNamed returns the name that the package has for a file that cgo read,
// or "". cgo can name it by its path without symbolic links, and an edited file
// has another path in the package. cgo reads only files in its directory.
func (pl *placer) sourceNamed(name string) string {
	base := filepath.Base(name)
	i := slices.IndexFunc(pl.unit.Pkg.Sources, func(src string) bool { return filepath.Base(src) == base })
	if i < 0 {
		return ""
	}
	return pl.unit.Pkg.Sources[i]
}

// written is where p is in the file as its author wrote it. In code that cgo
// wrote for a use of C, it is where that use is. The column is 0 when only the
// line is known.
func (pl *placer) written(p token.Pos) token.Position {
	pos := pl.fset.PositionFor(p, false)
	c := pl.cgo[pl.fset.File(p)]
	if c == nil || p < c.start {
		// A linter can have read a file that imports "C" itself.
		if pl.unit.Pkg.Compiled && !slices.Contains(pl.unit.Pkg.Sources, pos.Filename) {
			if name := pl.sourceNamed(pos.Filename); name != "" {
				pos.Filename = name
			}
		}
		return pos
	}
	if c.anchors == nil {
		c.anchors, c.tree = pl.anchors(c), nil
	}
	i, _ := slices.BinarySearchFunc(c.anchors, p+1, func(a anchor, p token.Pos) int { return int(a.pos - p) })
	from, at := c.anchors[i-1], pl.fset.PositionFor(p, true)
	w := token.Position{Filename: c.source, Line: from.written.Line + at.Line - from.assigned.Line, Column: at.Column}
	switch {
	case at.Column == 0:
		w.Column = pl.column(c, pos, w.Line)
	case at.Line == from.assigned.Line:
		w.Column += from.written.Column - from.assigned.Column
	}
	return w
}

// anchors finds the directives of the author in the output of cgo, which has
// its own between them.
func (pl *placer) anchors(c *cgoFile) []anchor {
	out := []anchor{{c.start, token.Position{Line: 1, Column: 1}, pl.fset.PositionFor(c.start, true)}}
	var made []*ast.Comment
	own := false
	for _, g := range c.tree.Comments {
		for _, d := range g.List {
			if d.Pos() >= c.start && isLineDirective(d.Text) {
				made = append(made, d)
				own = own || !strings.HasPrefix(d.Text, "/*line :")
			}
		}
	}
	if !own {
		return out
	}
	src, err := pl.read(c.source)
	if err != nil {
		return out
	}
	var s scanner.Scanner
	f := token.NewFileSet().AddFile(c.source, -1, len(src))
	s.Init(f, src, nil, scanner.ScanComments)
	for {
		pos, tok, text := s.Scan()
		if tok == token.EOF {
			return out
		}
		if tok != token.COMMENT || !isLineDirective(text) {
			continue
		}
		i := slices.IndexFunc(made, func(d *ast.Comment) bool { return d.Text == text })
		if i < 0 {
			continue
		}
		a := anchor{pos: made[i].End(), written: f.PositionFor(pos+token.Pos(len(text)), false)}
		if text[1] == '/' {
			line := c.output.PositionFor(made[i].Pos(), false).Line
			if line >= c.output.LineCount() {
				return out
			}
			a.pos, a.written = c.output.LineStart(line+1), token.Position{Line: a.written.Line + 1, Column: 1}
		}
		a.assigned = pl.fset.PositionFor(a.pos, true)
		out, made = append(out, a), made[i+1:]
	}
}

func isLineDirective(comment string) bool {
	return strings.HasPrefix(comment, "//line ") || strings.HasPrefix(comment, "/*line ")
}

// column is the column in the source of pos, a place in the output of cgo that
// is on that line of the source. A directive without a column leaves it unknown,
// and cgo then does not say either where the code after its own is. What is
// before or after the place on the line tells when cgo rewrote only the other
// part.
func (pl *placer) column(c *cgoFile, pos token.Position, line int) int {
	if c.text == nil {
		src, _ := pl.read(c.source)
		out, _ := pl.read(c.output.Name())
		c.text, c.made = bytes.Split(src, []byte("\n")), bytes.Split(out, []byte("\n"))
	}
	if line < 1 || line > len(c.text) || pos.Line > len(c.made) || pos.Column > len(c.made[pos.Line-1])+1 {
		return 0
	}
	src, out := c.text[line-1], c.made[pos.Line-1]
	before, after := out[:pos.Column-1], out[pos.Column-1:]
	switch {
	case bytes.HasPrefix(src, before):
		return pos.Column
	case bytes.HasSuffix(src, after):
		return len(src) - len(after) + 1
	}
	return 0
}

// reported is where a diagnostic at p is reported, which is where golangci-lint
// does: at the position a //line directive assigns, unless that names a file
// other than a .go file.
func (pl *placer) reported(p token.Pos) token.Position {
	if filepath.Ext(pl.fset.PositionFor(p, true).Filename) != ".go" {
		return pl.written(p)
	}
	return pl.assigned(p)
}

// assigned is the position that a //line directive assigns to p. In a file
// whose package clause is moved to another file name, positions under that name
// are where they are in the file, as in golangci-lint's filename_unadjuster: it
// places an issue there by its offset.
func (pl *placer) assigned(p token.Pos) token.Position {
	pos := pl.fset.PositionFor(p, true)
	tf := pl.moved[pos.Filename]
	if tf == nil {
		return pos
	}
	if c := pl.cgo[tf]; c != nil {
		// golangci-lint skips the output of cgo, so no rule of its own applies.
		if w := pl.written(p); w.Filename == c.source {
			return w
		}
		return pos
	}
	if pos.Offset <= tf.Size() {
		return pl.fset.PositionFor(tf.Pos(pos.Offset), false)
	}
	return pos
}
