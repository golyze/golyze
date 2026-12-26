package driver

import (
	"slices"

	"golang.org/x/tools/go/analysis"
)

// exactSuffix ends the name that the facts of a copy are stored under. No
// analyzer's name has it: a valid one is an identifier.
const exactSuffix = " (exact)"

// readsEarly has the fact types of analyzers that read no fact after they
// returned. The results of staticcheck's collect their facts on first use.
var readsEarly = map[string]bool{
	"golang.org/x/tools/go/analysis/passes/ctrlflow.noReturn": true,
}

// exactCopies keeps two views of the dependencies apart. An analyzer whose
// facts need every body (depBodies) can require one that does not run on
// dependencies for its own sake (depSkip), as buildssa requires ctrlflow.
// Such an analyzer, and all that require it, take copies of these
// requirements, which run on every package that the analyzer runs on. The
// originals do not run on dependencies, so whoever takes them reads the same
// facts whether or not another analyzer needs the copies.
type exactCopies struct {
	// takes are the analyzers that take copies, among them the copies.
	takes map[*analysis.Analyzer]bool
	// copyOf has the copy of an original, and origOf the reverse.
	copyOf, origOf map[*analysis.Analyzer]*analysis.Analyzer
	// shares are the copies without facts that can take the original's result
	// on a package where all they read was the same (node.differs).
	shares map[*analysis.Analyzer]bool
}

func newExactCopies(analyzers []*analysis.Analyzer) *exactCopies {
	x := &exactCopies{
		takes:  map[*analysis.Analyzer]bool{},
		copyOf: map[*analysis.Analyzer]*analysis.Analyzer{},
		origOf: map[*analysis.Analyzer]*analysis.Analyzer{},
		shares: map[*analysis.Analyzer]bool{},
	}
	all := Closure(analyzers)
	skipped, late := map[*analysis.Analyzer]bool{}, map[*analysis.Analyzer]bool{}
	for _, a := range all {
		if len(a.FactTypes) > 0 {
			t := factType(a)
			x.takes[a], skipped[a], late[a] = depTiers[t] == depBodies, depTiers[t] == depSkip, !readsEarly[t]
		}
		for _, r := range a.Requires {
			x.takes[a] = x.takes[a] || x.takes[r]
			skipped[a] = skipped[a] || skipped[r]
			late[a] = late[a] || late[r]
		}
	}
	var add func(a *analysis.Analyzer)
	add = func(a *analysis.Analyzer) {
		for _, r := range a.Requires {
			if !skipped[r] || x.takes[r] || x.copyOf[r] != nil {
				continue
			}
			c := *r
			c.Name += exactSuffix
			x.copyOf[r], x.origOf[&c] = &c, r
			x.shares[&c] = len(r.FactTypes) == 0 && !late[r]
			add(r)
		}
	}
	for _, a := range all {
		if x.takes[a] {
			add(a)
		}
	}
	for c := range x.origOf {
		x.takes[c] = true
	}
	return x
}

// requirement is the analyzer whose result a takes for r.
func (x *exactCopies) requirement(a, r *analysis.Analyzer) *analysis.Analyzer {
	if x != nil && x.takes[a] {
		if c := x.copyOf[r]; c != nil {
			return c
		}
	}
	return r
}

// original is the analyzer that a is a copy of, or else a.
func (x *exactCopies) original(a *analysis.Analyzer) *analysis.Analyzer {
	if x != nil {
		if orig := x.origOf[a]; orig != nil {
			return orig
		}
	}
	return a
}

// closure lists analyzers with everything they take, requirements first, and
// every original before its copy: only analyzers that take no copies lead to
// an original, and they lead to no copy.
func (x *exactCopies) closure(analyzers []*analysis.Analyzer) []*analysis.Analyzer {
	taking := func(a *analysis.Analyzer) bool { return x.takes[a] }
	others := slices.DeleteFunc(slices.Clone(analyzers), taking)
	return closureOf(append(others, slices.DeleteFunc(slices.Clone(analyzers), func(a *analysis.Analyzer) bool { return !taking(a) })...), x.requirement)
}

// tier says how a, which has facts, runs on dependencies.
func (x *exactCopies) tier(a *analysis.Analyzer) depTier {
	if x.origOf[a] != nil {
		return depBodies
	}
	return depTiers[factType(a)]
}

// unknown lists the analyzers of all whose facts golyze does not ship, with
// everything they take.
func (x *exactCopies) unknown(all []*analysis.Analyzer, shipped func(*analysis.Analyzer) bool) []*analysis.Analyzer {
	if shipped == nil {
		shipped = KnownFacts
	}
	return x.closure(slices.DeleteFunc(slices.Clone(all), shipped))
}

// like is the analyzer that has to run on n before a, because a may take its
// result as its own: the original of a view, or of a copy of exactCopies that
// runs on n too.
func (n *node) like(a *analysis.Analyzer) *analysis.Analyzer {
	if orig := n.copyOf[a]; orig != nil {
		return orig
	}
	return n.twins[a]
}

func (n *node) setDiffers(a *analysis.Analyzer) {
	if n.twins[a] == nil {
		return
	}
	n.mu.Lock()
	n.differs[a] = true
	n.mu.Unlock()
}

// twinsAmong finds, for each copy in run, the original if it is there too.
func (x *exactCopies) twinsAmong(run []*analysis.Analyzer) map[*analysis.Analyzer]*analysis.Analyzer {
	if len(x.origOf) == 0 {
		return nil
	}
	twins := map[*analysis.Analyzer]*analysis.Analyzer{}
	for _, a := range run {
		if orig := x.origOf[a]; orig != nil && slices.Contains(run, orig) {
			twins[a] = orig
		}
	}
	return twins
}
