package linters

import (
	"cmp"
	"go/ast"
	"go/token"
	"strings"

	"github.com/tetafro/godot"
	"golang.org/x/tools/go/analysis"
)

func init() { register(godotLinter()) }

var godotSettings = godot.Settings{Scope: godot.DeclScope, Period: true}

var godotAnalyzer = &analysis.Analyzer{
	Name: "godot",
	Doc:  "Check if comments end in a period",
	Run: func(pass *analysis.Pass) (any, error) {
		pass = onDisk(pass)
		s := godotSettings
		s.Scope = cmp.Or(s.Scope, godot.DeclScope)
		for _, file := range pass.Files {
			issues, err := godot.Run(withCommentLines(pass.Fset, file), pass.Fset, s)
			if err != nil {
				return nil, err
			}
			f := pass.Fset.File(file.Pos())
			for _, i := range issues {
				pass.Report(analysis.Diagnostic{
					Pos:     f.Pos(i.Pos.Offset),
					End:     endOfLine(f, i.Pos.Line),
					Message: i.Message,
				})
			}
		}
		return nil, nil
	},
}

// withCommentLines returns the file with comment groups that have as many lines
// of text as they take up in it, copied if one had not. godot finds the source
// line of a line of text by its number, and panics when there are more of them.
//
// Of the comments that share a line, the last one stands for it.
func withCommentLines(fset *token.FileSet, f *ast.File) *ast.File {
	tf := fset.File(f.FileStart)
	lastLine := func(c *ast.Comment) int {
		return tf.PositionFor(c.Slash, false).Line + strings.Count(c.Text, "\n")
	}
	groups := map[*ast.CommentGroup]*ast.CommentGroup{}
	for _, g := range f.Comments {
		changed := false
		var list []*ast.Comment
		for _, c := range g.List {
			if n := len(list) - 1; n >= 0 && lastLine(list[n]) == tf.PositionFor(c.Slash, false).Line {
				changed = true
				before := list[n]
				if i := strings.LastIndexByte(before.Text, '\n'); i >= 0 {
					list[n] = &ast.Comment{Slash: before.Slash, Text: before.Text[:i]}
				} else {
					// godot looks at the column where a group starts.
					list = list[:n]
					c = &ast.Comment{Slash: before.Slash, Text: c.Text}
				}
			}
			list = append(list, c)
		}
		// The text has no carriage returns, so the end computed from its length
		// can be on an earlier line. Spaces in their place would make godot take
		// the line for indented code.
		n := len(list) - 1
		if missing := int(tf.LineStart(lastLine(list[n])) - list[n].End()); missing > 0 {
			changed = true
			text := strings.TrimSuffix(list[n].Text, "*/") + strings.Repeat("\r", missing) + "*/"
			list[n] = &ast.Comment{Slash: list[n].Slash, Text: text}
		}
		if changed {
			groups[g] = &ast.CommentGroup{List: list}
		}
	}
	if len(groups) == 0 {
		return f
	}
	return copyWith(f, groups, map[ast.Node]ast.Node{})
}

func godotLinter() *Linter {
	l := &Linter{Name: "godot"}
	l.Checks = []*Check{{Name: "comment-period", Analyzer: godotAnalyzer, Default: true, Doc: "Check if comments end in a period."}}
	l.Declare = sameOptions(l, func() []Option {
		s := &godotSettings
		return []Option{
			option("scope", (*string)(&s.Scope)), option("exclude", &s.Exclude),
			option("capital", &s.Capital), option("period", &s.Period),
		}
	})
	return l
}
