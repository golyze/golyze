// Package rules has the published analyzers that the benchmark adds to golyze.
package rules

import (
	"github.com/charithe/durationcheck"
	"github.com/gordonklaus/ineffassign/pkg/ineffassign"
	"github.com/gostaticanalysis/nilerr"
	"github.com/jingyugao/rowserrcheck/passes/rowserr"
	"github.com/kisielk/errcheck/errcheck"
	"github.com/kkHAIKE/contextcheck"
	"github.com/kunwardeep/paralleltest/pkg/paralleltest"
	"github.com/nishanths/exhaustive"
	sqlclosecheck "github.com/ryanrolds/sqlclosecheck/pkg/analyzer"
	"github.com/sonatard/noctx"
	"github.com/timakin/bodyclose/passes/bodyclose"
	"golang.org/x/tools/go/analysis"
)

var Analyzers = []*analysis.Analyzer{
	bodyclose.Analyzer,
	contextcheck.NewAnalyzer(contextcheck.Configuration{}),
	durationcheck.Analyzer,
	errcheck.Analyzer,
	exhaustive.Analyzer,
	ineffassign.Analyzer,
	nilerr.Analyzer,
	noctx.Analyzer,
	paralleltest.NewAnalyzer(),
	rowserr.NewAnalyzer(),
	sqlclosecheck.NewAnalyzer(),
}
