package engine

import (
	"encoding/binary"
	"go/token"

	"github.com/golyze/golyze/internal/cache"
	"github.com/golyze/golyze/internal/driver"
	"github.com/golyze/golyze/internal/report"
)

// outcome is what golyze says of one package. The run that computes the package,
// the cache, a golyze that lints it for another and the end of the run have it
// in this form, so that none of them copies its fields.
//
// The lists are shared with the cache entry: what changes one clones it first.
type outcome struct {
	Standing standing
	Issues   []report.Issue // after the filters for the package
	// Suppressed are those that a //golyze:ignore comment covers.
	Suppressed []report.Issue
	// Uses are what the suppressions were found to cover, and Foreign the
	// comments of other tools to report.
	Uses    []ruleUse
	Foreign []foreignComment
	// Unshown are the findings at shadow that golyze cannot show.
	Unshown []Unshown
	// TestMain is where the package declares the function, reported as findings are.
	TestMain token.Position
}

// standing says how far golyze got with a package. An outcome without findings
// is that of a clean package only when it is analyzed.
type standing uint8

const (
	// undecided is the zero value, so that an outcome that nobody made, or that
	// got lost on its way, is not taken for that of a clean package.
	undecided standing = iota
	// unreferenced: no package of the run refers to it in the source it checks,
	// so it was neither taken from the cache nor computed. A root never is.
	unreferenced
	// presumed: the facts that golyze has of the standard library stand for it, and
	// nobody looked at it. A root never is.
	presumed
	// incomplete: it did not parse or type-check, uses types that do not exist,
	// or imports a package whose failure skips analyzers, so findings can be
	// missing.
	incomplete
	analyzed
)

// checked reports whether golyze looked for what is wrong with the package.
func (o outcome) checked() bool { return o.Standing == incomplete || o.Standing == analyzed }

// storedOutcome is an outcome outside of the process that made it. Issues leave
// their fixes out when they are encoded, so only restore gives the outcome.
type storedOutcome struct {
	Outcome outcome
	Fixes   []byte // see encodeFixes
}

func (o outcome) stored() storedOutcome { return storedOutcome{o, encodeFixes(o.Issues)} }

// restore returns false when it cannot read the fixes.
func (s storedOutcome) restore() (outcome, bool) {
	return s.Outcome, attachFixes(s.Outcome.Issues, s.Fixes)
}

// surface is what the importers of a package compare it by. It is final once the
// packages that it imports are decided; the zero value is that of no package
// that type-checks.
type surface struct {
	API cache.Key
	// Beyond stands for what a Go rule can find in the package and in all it
	// imports without a reference to it (see refCutoff.look). Nil when none does.
	Beyond []byte
	// FactsBeyond is the digest of the facts together with Beyond.
	FactsBeyond cache.Key
}

// factSet is the facts of a package, encoded. It is final once the package is
// analyzed, before its surface is.
type factSet struct {
	Encoded []byte
	Digest  cache.Key
	// ByObject is an encoded list of driver.ObjectFacts, which Digest does not cover.
	// Each is in the hash of its object, and all are in the API. Beyond needs none of
	// them, as an analyzer can list only its own facts, and those that have some here
	// do not (see entryPerFunction in internal/driver).
	ByObject []byte
}

func newFactSet(f driver.Finished) factSet {
	s := factSet{Encoded: f.Facts, Digest: f.FactsDigest}
	for _, o := range f.ObjectFacts {
		s.ByObject = append(binary.AppendUvarint(s.ByObject, uint64(len(o.Name))), o.Name...)
		s.ByObject = append(s.ByObject, o.Digest[:]...)
	}
	return s
}

// byObject reads ByObject.
func (s factSet) byObject() map[string]cache.Key {
	m := map[string]cache.Key{}
	for b := s.ByObject; len(b) > 0; {
		n, k := binary.Uvarint(b)
		name, rest := b[k:k+int(n)], b[k+int(n):]
		m[string(name)] = cache.Key(rest[:32])
		b = rest[32:]
	}
	return m
}
