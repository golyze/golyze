package linters

import (
	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/passes/buildssa"
	"golang.org/x/tools/go/analysis/passes/ctrlflow"

	"github.com/golyze/golyze/internal/importuse"
	"github.com/golyze/golyze/internal/partssa"
)

// partialSSA is buildssa's result with only what the package refers to of its imports, as
// the IR of staticcheck in buildir.
func partialSSA(pass *analysis.Pass) *buildssa.SSA {
	return partssa.Build(partssa.Source{
		Fset: pass.Fset, Pkg: pass.Pkg, Files: pass.Files, Info: pass.TypesInfo,
		NoReturn: pass.ResultOf[ctrlflow.Analyzer].(*ctrlflow.CFGs).NoReturn,
		Imports:  pass.Pkg.Imports(), Used: importuse.Referenced(pass),
	})
}
