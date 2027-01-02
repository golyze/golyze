package fix

import (
	"bytes"
	"go/parser"
	"go/token"
	"slices"
	"strings"

	"github.com/golyze/golyze/internal/report"
	"github.com/golyze/golyze/internal/suppress"
)

// source is the text of a file and the places of its comments.
type source struct {
	src      []byte
	comments [][2]int // where each starts and ends, or nil before they are needed
}

// lost returns the comments that the edits of a fix delete. One whose text an
// edit has again moved, and an edit of nothing but comments that writes one
// changes its words.
func (s *source) lost(edits []report.Edit) []string {
	written := func(text string) bool {
		return slices.ContainsFunc(edits, func(e report.Edit) bool { return strings.Contains(e.Text, text) })
	}
	var out []string
	for _, e := range edits {
		if !hasComment(string(s.src[e.Start:e.End])) {
			continue
		}
		var in []string
		at, only := e.Start, true
		for _, c := range s.find() {
			if c[0] >= e.Start && c[1] <= e.End {
				in, only = append(in, string(s.src[c[0]:c[1]])), only && blank(s.src[at:c[0]])
				at = c[1]
			}
		}
		if only && blank(s.src[at:e.End]) && hasComment(e.Text) {
			continue
		}
		out = append(out, slices.DeleteFunc(in, written)...)
	}
	return out
}

func (s *source) find() [][2]int {
	if s.comments == nil {
		s.comments = [][2]int{}
		fset := token.NewFileSet()
		f, _ := parser.ParseFile(fset, "", s.src, parser.ParseComments|parser.SkipObjectResolution)
		file := fset.File(f.FileStart)
		for _, g := range f.Comments {
			for _, c := range g.List {
				s.comments = append(s.comments, [2]int{file.Offset(c.Pos()), file.Offset(suppress.CommentEnd(file, c))})
			}
		}
	}
	return s.comments
}

func hasComment(text string) bool {
	return strings.Contains(text, "//") || strings.Contains(text, "/*")
}

func blank(text []byte) bool { return len(bytes.TrimSpace(text)) == 0 }

// CommentLines returns the lines on which comments with this text start.
func CommentLines(src []byte, text string) []int {
	var lines []int
	for _, c := range (&source{src: src}).find() {
		if string(src[c[0]:c[1]]) == text {
			lines = append(lines, 1+bytes.Count(src[:c[0]], []byte("\n")))
		}
	}
	return lines
}
