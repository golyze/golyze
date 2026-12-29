package engine

import (
	"fmt"
	"slices"

	"github.com/golyze/golyze/internal/load"
	"github.com/golyze/golyze/internal/report"
)

// decided has the outcome of every package that a run touches, final.
type decided struct {
	outcomes map[*load.Package]outcome
	// against has the imports that a package was checked against, if not all.
	against map[*load.Package][]*load.Package
	// typeErrors are those of the packages with an edited file, and of the
	// roots when there is such a file.
	typeErrors map[*load.Package][]TypeError
}

// decideAll makes the outcomes final: what depends on several packages is in no
// cache entry of one.
func (s *scope) decideAll(order, roots []*load.Package, state map[*load.Package]*pkgState) (*decided, error) {
	d := &decided{outcomes: make(map[*load.Package]outcome, len(order)), against: map[*load.Package][]*load.Package{}, typeErrors: map[*load.Package][]TypeError{}}
	for _, p := range order {
		st := state[p]
		if st.outcome.Standing == undecided {
			return nil, fmt.Errorf("%s was not analyzed, which is a bug in golyze", p.ID)
		}
		d.outcomes[p] = st.outcome
		if st.pruned {
			d.against[p] = st.deps
		}
		if len(st.errors) > 0 {
			d.typeErrors[p] = st.errors
		}
	}
	for _, p := range roots {
		if !d.outcomes[p].checked() {
			return nil, fmt.Errorf("%s was not analyzed, which is a bug in golyze", p.ID)
		}
	}
	d.addSecondTestMains(s, roots)
	d.keepNeeded(roots)
	return d, nil
}

// imports returns the packages that p was checked against.
func (d *decided) imports(p *load.Package) []*load.Package {
	if ds, ok := d.against[p]; ok {
		return ds
	}
	return deps(p)
}

// addSecondTestMains reports a TestMain of an external test package whose package
// has one too. It is added after the packages, since no cache entry of one of
// the two knows of the other.
func (d *decided) addSecondTestMains(s *scope, roots []*load.Package) {
	first := map[string]*load.Package{}
	for _, p := range roots {
		if o := d.outcomes[p]; o.TestMain.IsValid() && !p.IsExternalTest() {
			first[p.ForTest] = p
		}
	}
	for _, p := range roots {
		o := d.outcomes[p]
		if !o.TestMain.IsValid() || !p.IsExternalTest() || first[p.ForTest] == nil {
			continue
		}
		if s.files[p].Ignored(o.TestMain.Filename) {
			p = first[p.ForTest]
			if o = d.outcomes[p]; s.files[p].Ignored(o.TestMain.Filename) {
				continue
			}
		}
		o.Issues = append(slices.Clip(o.Issues), report.Issue{Rule: typecheckRule, Linter: "typecheck", Level: "error", Text: "multiple definitions of TestMain", Pos: o.TestMain})
		d.outcomes[p] = o
	}
}

// keepNeeded takes the comments that suppressed nothing for needed in the roots
// that findings can be missing in. The cache entry of one says what is so
// without the errors.
func (d *decided) keepNeeded(roots []*load.Package) {
	lacks := lacking(d, "")
	for _, p := range roots {
		o := d.outcomes[p]
		if !slices.ContainsFunc(o.Uses, func(u ruleUse) bool { return u.Unused }) || !lacks(p) {
			continue
		}
		o.Uses = slices.Clone(o.Uses)
		for i := range o.Uses {
			o.Uses[i].Unused = false
		}
		d.outcomes[p] = o
	}
}
