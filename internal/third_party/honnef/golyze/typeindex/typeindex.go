// Package typeindex exposes the type index analyzer staticcheck's checks
// share, which this module keeps internal, so that golyze can name it.
package typeindex

import (
	typeindexanalyzer "honnef.co/go/tools/internal/xtools-internal/analysis/typeindex"
	"honnef.co/go/tools/internal/xtools-internal/typesinternal/typeindex"
)

type Index = typeindex.Index

var Analyzer = typeindexanalyzer.Analyzer
