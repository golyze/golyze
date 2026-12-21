// Copyright 2024 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

// Package astutil holds the functions of x/tools' internal/astutil that
// the copies use.
package astutil

import (
	"go/ast"
	"go/printer"
	"go/token"
	"strings"

	"golang.org/x/tools/go/ast/inspector"
)

// EnclosingFile returns the syntax tree for the file enclosing c.
func EnclosingFile(c inspector.Cursor) *ast.File {
	for cur := range c.Enclosing((*ast.File)(nil)) {
		return cur.Node().(*ast.File)
	}
	panic("unreachable")
}

// Format returns a string representation of the node n.
func Format(fset *token.FileSet, n ast.Node) string {
	var buf strings.Builder
	printer.Fprint(&buf, fset, n) // ignore errors
	return buf.String()
}

// Range is a [start, end) interval of positions.
type Range struct{ Start, EndPos token.Pos }

func (r Range) Pos() token.Pos { return r.Start }
func (r Range) End() token.Pos { return r.EndPos }
