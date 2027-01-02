package suppress

import (
	"go/ast"
	"go/token"
	"strings"
)

// CommentEnd returns where a comment of a parsed file ends. Its own End counts the text,
// out of which the scanner took each \r, so for a comment over several lines in a file
// with \r\n it is too early.
func CommentEnd(file *token.File, c *ast.Comment) token.Pos {
	i := strings.LastIndexByte(c.Text, '\n')
	if i < 0 {
		return c.End() //golyze:ignore local/commentend the comment is on one line
	}
	last := file.PositionFor(c.Pos(), false).Line + strings.Count(c.Text, "\n")
	return file.LineStart(last) + token.Pos(len(c.Text)-i-1)
}

// GroupEnd is CommentEnd for the last comment of a group.
func GroupEnd(file *token.File, g *ast.CommentGroup) token.Pos {
	return CommentEnd(file, g.List[len(g.List)-1])
}
