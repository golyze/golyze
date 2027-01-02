package commentend

import (
	"go/ast"
	"go/token"
)

func one(c *ast.Comment) token.Pos { return c.End() } // want "End does not count the"

func group(d *ast.GenDecl) token.Pos { return d.Doc.End() } // want "End does not count the"

func start(g *ast.CommentGroup) token.Pos { return g.Pos() }

func code(d *ast.GenDecl) token.Pos { return d.End() }
