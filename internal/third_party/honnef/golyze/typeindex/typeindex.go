// Package typeindex exposes the type index analyzer staticcheck's checks
// share, which this module keeps internal, so that golyze can name it.
package typeindex

import (
	"fmt"

	"golang.org/x/tools/go/analysis"
	typeindexanalyzer "honnef.co/go/tools/internal/xtools-internal/analysis/typeindex"
	"honnef.co/go/tools/internal/xtools-internal/typesinternal/typeindex"
)

type Index = typeindex.Index

var Analyzer = typeindexanalyzer.Analyzer

// Share makes Analyzer take the index x, golang.org/x/tools' typeindex
// analyzer, builds, instead of building its own: staticcheck's checks and
// govet's would otherwise index each package twice.
func Share(x *analysis.Analyzer) {
	Analyzer.Requires = []*analysis.Analyzer{x}
	Analyzer.Run = func(pass *analysis.Pass) (any, error) {
		ix := typeindex.Shared(pass.ResultOf[x])
		if ix == nil {
			return nil, fmt.Errorf("typeindex: %s's result is a %T, not an index", x.Name, pass.ResultOf[x])
		}
		return ix, nil
	}
}
