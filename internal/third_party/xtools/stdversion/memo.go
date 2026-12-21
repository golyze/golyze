package stdversion

import (
	"go/types"
	"sync"

	"github.com/wadackel/golyze/internal/third_party/xtools/internal/stdlib"
)

type memoKey struct {
	pkg     *types.Package
	version string
}

// tooNew holds computeTooNewStdSymbols's answers for standard library
// packages, which golyze type-checks once for the whole run. Upstream
// computes them again in every package's pass, which was 5.6% of the CPU
// time on golang.org/x/tools (golyze).
var tooNew sync.Map // memoKey -> map[types.Object]stdlib.Symbol

// tooNewStdSymbols is computeTooNewStdSymbols, kept for the run for
// standard library packages. Other packages have no symbols in the
// manifest, and keeping them would keep their type information alive.
func tooNewStdSymbols(pkg *types.Package, version string) map[types.Object]stdlib.Symbol {
	if _, ok := stdlib.PackageSymbols()[pkg.Path()]; !ok {
		return computeTooNewStdSymbols(pkg, version)
	}
	k := memoKey{pkg, version}
	if m, ok := tooNew.Load(k); ok {
		return m.(map[types.Object]stdlib.Symbol)
	}
	m, _ := tooNew.LoadOrStore(k, computeTooNewStdSymbols(pkg, version))
	return m.(map[types.Object]stdlib.Symbol)
}
