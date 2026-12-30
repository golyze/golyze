package engine

import (
	"os"
	"slices"

	"golang.org/x/tools/go/analysis"

	"github.com/golyze/golyze/internal/driver"
	"github.com/golyze/golyze/internal/linters"
	"github.com/golyze/golyze/internal/load"
	"github.com/golyze/golyze/internal/stdfacts"
)

// standardLibrary is what golyze ships of the standard library, which a run then need not
// analyze.
type standardLibrary struct {
	types *stdfacts.Types
	// bundle has the facts, or is nil. It has none of a repository's Go rule, whose name
	// can be that of an analyzer it has. They are computed next to those it has.
	bundle *stdfacts.Bundle
	// unknown: an analyzer of the run is none of golyze's.
	unknown bool
	// unshipped: an analyzer that golyze knows has no facts in the bundle, so
	// the standard library is computed for it as for an unknown one.
	unshipped bool
}

func readStandardLibrary(g *load.Graph, tags []string, analyzers []*analysis.Analyzer, logf func(string, ...any)) (*standardLibrary, error) {
	types, err := stdTypesOf(g, tags)
	if err != nil {
		return nil, err
	}
	logf("standard library types: %v", types != nil)
	s := &standardLibrary{types: types}
	var known []*analysis.Analyzer
	for _, a := range driver.FactAnalyzers(analyzers) {
		if !driver.KnownFacts(a) {
			s.unknown = true
		} else if len(a.FactTypes) > 0 {
			known = append(known, a)
		}
	}
	if len(known) > 0 && os.Getenv("GOLYZE_STDFACTS") != "off" {
		// The bundle holds the facts of every analyzer golyze has, so gob
		// must know all their types, not only those of this run.
		var every []*analysis.Analyzer
		for _, l := range linters.All() {
			for _, c := range l.Checks {
				every = append(every, c.Analyzer)
			}
		}
		driver.RegisterFacts(every)
		key := stdfacts.Key(g.Toolchain, g.GoEnv, tags)
		if s.bundle, err = stdfacts.Load(key, driver.FactAnalyzers(known)); err != nil {
			return nil, err
		}
		if s.bundle != nil && !slices.ContainsFunc(known, s.has) {
			s.bundle = nil
		} else if s.bundle != nil && slices.ContainsFunc(known, func(a *analysis.Analyzer) bool { return !s.has(a) }) {
			s.unshipped = true
		}
		logf("standard library facts %q: %v", key, s.bundle != nil)
	}
	return s, nil
}

// has reports whether the bundle has the facts of a. A published
// analyzer that golyze knows by its fact type is not in it, and dropping the
// bundle for one would run every built-in facts analyzer on the standard
// library too.
func (s *standardLibrary) has(a *analysis.Analyzer) bool {
	if len(a.FactTypes) == 0 {
		return true
	}
	if s.bundle == nil || !driver.KnownFacts(a) {
		return false
	}
	_, ok := s.bundle.Flags[a.Name]
	return ok
}

// complete reports whether the facts of a package are all that the run needs of it.
func (s *standardLibrary) complete() bool { return !s.unknown && !s.unshipped }

// factsOf returns the facts of p. With them a package is done without being looked at, so
// one that the run lints does not have them.
func (s *standardLibrary) factsOf(p *load.Package, linted bool) ([]byte, bool) {
	if s.bundle == nil || !p.Standard || linted || p.ForTest != "" || p.RunsCgo {
		return nil, false
	}
	facts, ok := s.bundle.Packages[p.PkgPath]
	return facts, ok
}

// typesOf returns what reads the export data of p, or nil. far: a rule looks past what the source
// refers to.
func (s *standardLibrary) typesOf(p *load.Package, far bool) func() ([]byte, error) {
	if s.types == nil || p.ForTest != "" || p.RunsCgo || s.unknown && far {
		return nil
	}
	return s.types.Package(p.PkgPath)
}

func stdTypesOf(g *load.Graph, tags []string) (*stdfacts.Types, error) {
	if os.Getenv("GOLYZE_STDFACTS") == "off" {
		return nil, nil
	}
	return stdfacts.LoadTypes(stdfacts.Key(g.Toolchain, g.GoEnv, tags))
}
