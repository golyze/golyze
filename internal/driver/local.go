package driver

import (
	"go/ast"
	"strings"

	"golang.org/x/tools/go/analysis"
)

// views gives each analyzer of Options.Views that a local analyzer of all
// requires, directly or through other views, a copy run on a root's kept
// files only. The copy keeps the original's Requires; runAction resolves
// them to views.
func views(all []*analysis.Analyzer, o Options) map[*analysis.Analyzer]*analysis.Analyzer {
	if o.Skip == nil {
		return nil
	}
	out := map[*analysis.Analyzer]*analysis.Analyzer{}
	var add func(a *analysis.Analyzer)
	add = func(a *analysis.Analyzer) {
		for _, r := range a.Requires {
			if !o.Views[r] || out[r] != nil {
				continue
			}
			c := *r
			out[r] = &c
			add(r)
		}
	}
	for _, a := range all {
		if isLocal(o, a) {
			add(a)
		}
	}
	return out
}

// requirement is the analyzer whose result a, run on a root, takes for r:
// the view of r for a local analyzer or a view, the copy of r in the same
// rerun when it has one, and on any package the copy that exactCopies gives a.
func (n *node) requirement(a, r *analysis.Analyzer) *analysis.Analyzer {
	if rc := n.reruns[a]; rc != nil {
		if c := rc.required[r]; c != nil {
			return c
		}
		a = rc.orig
	}
	if n.local[a] {
		if v := n.views[r]; v != nil {
			return v
		}
	}
	return n.exact.requirement(a, r)
}

// keptFiles lists the files whose diagnostics can be reported: those Skip
// does not match, and every file with a line directive, whose diagnostics
// may land in another file.
func keptFiles(files []*ast.File, skip func(*ast.File) bool) []*ast.File {
	var kept []*ast.File
	for _, f := range files {
		if !skip(f) || hasLineDirective(f) {
			kept = append(kept, f)
		}
	}
	return kept
}

func hasLineDirective(f *ast.File) bool {
	for _, g := range f.Comments {
		for _, c := range g.List {
			if strings.HasPrefix(c.Text, "//line ") || strings.HasPrefix(c.Text, "/*line ") {
				return true
			}
		}
	}
	return false
}

func isLocal(o Options, a *analysis.Analyzer) bool {
	return o.Local[a] && len(a.FactTypes) == 0 && a.ResultType == nil
}
