package worker

// adapterSource turns analyzers of the rules' golang.org/x/tools/go/analysis into
// those of golyze's. Fact is an interface of one method in both, so facts need
// nothing.
const adapterSource = `package main

import (
	"go/types"

	theirs "golyze.rules/golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis"
)

var adapted = map[*theirs.Analyzer]*analysis.Analyzer{}

func adapt(lists ...[]*theirs.Analyzer) []*analysis.Analyzer {
	var out []*analysis.Analyzer
	for _, l := range lists {
		for _, a := range l {
			out = append(out, analyzer(a))
		}
	}
	return out
}

func edits(in []theirs.TextEdit) (out []analysis.TextEdit) {
	for _, e := range in {
		out = append(out, analysis.TextEdit(e))
	}
	return out
}

func related(in []theirs.RelatedInformation) (out []analysis.RelatedInformation) {
	for _, r := range in {
		out = append(out, analysis.RelatedInformation(r))
	}
	return out
}

func diagnostic(d theirs.Diagnostic) analysis.Diagnostic {
	o := analysis.Diagnostic{Pos: d.Pos, End: d.End, Category: d.Category, Message: d.Message, URL: d.URL, Related: related(d.Related)}
	for _, f := range d.SuggestedFixes {
		o.SuggestedFixes = append(o.SuggestedFixes, analysis.SuggestedFix{Message: f.Message, TextEdits: edits(f.TextEdits)})
	}
	return o
}

func analyzer(a *theirs.Analyzer) *analysis.Analyzer {
	if a == nil {
		return nil
	}
	if o := adapted[a]; o != nil {
		return o
	}
	o := &analysis.Analyzer{Name: a.Name, Doc: a.Doc, URL: a.URL, Flags: a.Flags, RunDespiteErrors: a.RunDespiteErrors, ResultType: a.ResultType}
	adapted[a] = o
	for _, r := range a.Requires {
		o.Requires = append(o.Requires, analyzer(r))
	}
	for _, f := range a.FactTypes {
		o.FactTypes = append(o.FactTypes, f)
	}
	if a.Run == nil {
		return o
	}
	o.Run = func(p *analysis.Pass) (any, error) {
		q := &theirs.Pass{
			Analyzer: a, Fset: p.Fset, Files: p.Files, OtherFiles: p.OtherFiles, IgnoredFiles: p.IgnoredFiles,
			Pkg: p.Pkg, TypesInfo: p.TypesInfo, TypesSizes: p.TypesSizes, TypeErrors: p.TypeErrors,
			ReadFile: p.ReadFile, ResultOf: map[*theirs.Analyzer]any{},
			Report:            func(d theirs.Diagnostic) { p.Report(diagnostic(d)) },
			ImportObjectFact:  func(obj types.Object, f theirs.Fact) bool { return p.ImportObjectFact(obj, f) },
			ImportPackageFact: func(pkg *types.Package, f theirs.Fact) bool { return p.ImportPackageFact(pkg, f) },
			ExportObjectFact:  func(obj types.Object, f theirs.Fact) { p.ExportObjectFact(obj, f) },
			ExportPackageFact: func(f theirs.Fact) { p.ExportPackageFact(f) },
			AllObjectFacts: func() (out []theirs.ObjectFact) {
				for _, f := range p.AllObjectFacts() {
					out = append(out, theirs.ObjectFact{Object: f.Object, Fact: f.Fact})
				}
				return out
			},
			AllPackageFacts: func() (out []theirs.PackageFact) {
				for _, f := range p.AllPackageFacts() {
					out = append(out, theirs.PackageFact{Package: f.Package, Fact: f.Fact})
				}
				return out
			},
		}
		if p.Module != nil {
			q.Module = &theirs.Module{Path: p.Module.Path, Version: p.Module.Version, GoVersion: p.Module.GoVersion}
		}
		for _, r := range a.Requires {
			q.ResultOf[r] = p.ResultOf[adapted[r]]
		}
		return a.Run(q)
	}
	return o
}
`
