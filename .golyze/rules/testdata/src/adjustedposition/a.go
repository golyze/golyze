package adjustedposition

import "go/token"

func line(fset *token.FileSet, p token.Pos) int {
	return fset.Position(p).Line // want "Position follows //line directives"
}

func unadjusted(fset *token.FileSet, p token.Pos) int { return fset.PositionFor(p, false).Line }

func offset(fset *token.FileSet, p token.Pos) int { return fset.Position(p).Offset }

func file(f *token.File, p token.Pos) int { return f.Position(p).Line }
