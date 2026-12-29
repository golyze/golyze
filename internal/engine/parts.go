package engine

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/load"
	"github.com/golyze/golyze/internal/memory"
	"github.com/golyze/golyze/internal/report"
)

// Golyzes finds and runs golyzes with the Go rules of other rule modules.
//
// A golyze has the Go rules of one combination of modules. A run whose
// configurations need several lints the files of its own, and those without Go
// rules, and leaves the rest to others (Options.Part). One golyze with all the
// modules of a run would not do: two can have the same path, or an analyzer in
// common, and what they find would depend on what else is linted.
type Golyzes interface {
	// Find returns the golyze with the Go rules in dirs, and builds it when
	// there is none.
	Find(dirs []string) (string, error)
	// Run runs bin with o, no longer than ctx.
	Run(ctx context.Context, bin string, o Options) (*Part, error)
}

// Part is what a run with Options.Part found, before anything that depends on
// the targets or on the findings of the whole run.
type Part struct {
	Packages        []partPackage
	Errors, Untyped []string
	Failed          []string // the rules that could not run on some package
	Rules           []string // the names of its Go rules
	Counts          []int    // how many of them each module has
	Seen            *seen    // with Options.Fresh
	CgoFailed       bool     // see manifest.CgoFailed
	// Times is what Result.Times says of it, which its golyze sets.
	Times *TimeTable
	// Listed and TypeErrors are those of a Result.
	Listed     []Package
	TypeErrors []TypeError
}

// partPackage is what a run found in a package, before the same.
type partPackage struct {
	ID      string
	Issues  []report.Issue
	Fixes   []byte // see encodeFixes; only in a Part
	Uses    []ruleUse
	Foreign []foreignComment
	Unshown []Unshown
}

// foundIn returns what a run found in a package. A comment that suppressed
// nothing can still be needed when findings of the package can be missing.
func foundIn(p *load.Package, state map[*load.Package]*pkgState, lacks func(*load.Package) bool) partPackage {
	st := state[p]
	uses := st.uses
	if slices.ContainsFunc(uses, func(u ruleUse) bool { return u.Unused }) && lacks(p) {
		uses = slices.Clone(uses) // the cache entry says what is so without the errors
		for i := range uses {
			uses[i].Unused = false
		}
	}
	return partPackage{ID: p.ID, Issues: st.issues, Uses: uses, Foreign: st.foreign, Unshown: st.atShadow}
}

func partOf(ed *edited, configs *scope, linted []*load.Package, state map[*load.Package]*pkgState, lacks func(*load.Package) bool, untyped []string, res *Result) *Part {
	part := &Part{Untyped: untyped, Rules: GoRuleNames(), Counts: GoRuleCounts, Listed: res.Listed, TypeErrors: res.TypeErrors}
	for _, p := range linted {
		found := ed.report(foundIn(p, state, lacks))
		found.Fixes = encodeFixes(found.Issues)
		part.Packages = append(part.Packages, found)
	}
	for _, err := range res.Errors {
		part.Errors = append(part.Errors, err.Error())
	}
	part.Failed = res.Failed
	return part
}

// golyzeWith is a golyze, the directories of its Go rules and their names, of
// which each directory has its number in Counts.
type golyzeWith struct {
	Dirs   []string
	Bin    string
	Rules  []string
	Counts []int
}

// parts are the runs of other golyzes that belong to a run.
type parts struct {
	o      Options
	ctx    context.Context
	cancel func()
	// slots bounds how many run at once, each with the memory of a run.
	slots   chan struct{}
	started map[string]*part
	// mu keeps a golyze from starting once ctx is done.
	mu      sync.Mutex
	running sync.WaitGroup
}

type part struct {
	golyzeWith
	wanted []*load.Package // what it should lint
	done   chan struct{}
	found  *Part
	err    error
}

func newParts(o Options) *parts {
	ctx, cancel := context.WithCancel(context.Background())
	return &parts{o: o, ctx: ctx, cancel: cancel, slots: make(chan struct{}, max(1, procs(o.Procs)/4)), started: map[string]*part{}}
}

// start has the golyze with the Go rules in dirs lint its files, once.
func (ps *parts) start(dirs []string) *part {
	key := strings.Join(dirs, "\x00")
	if p := ps.started[key]; p != nil {
		return p
	}
	p := &part{golyzeWith: golyzeWith{Dirs: dirs}, done: make(chan struct{})}
	ps.started[key] = p
	go func() {
		defer close(p.done)
		select {
		case ps.slots <- struct{}{}:
			defer func() { <-ps.slots }()
		case <-ps.ctx.Done():
			p.err = ps.ctx.Err()
			return
		}
		if p.Bin, p.err = ps.o.Golyzes.Find(dirs); p.err != nil {
			p.err = &ConfigError{p.err}
			return
		}
		if p.err = ps.enter(); p.err != nil {
			return
		}
		defer ps.running.Done()
		o := ps.o
		o.Part = true
		p.found, p.err = ps.o.Golyzes.Run(ps.ctx, p.Bin, o)
	}()
	return p
}

// enter counts a golyze that is about to run, unless the run is over.
func (ps *parts) enter() error {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	if err := ps.ctx.Err(); err != nil {
		return err
	}
	ps.running.Add(1)
	return nil
}

// stop ends the golyzes that still run and waits for them, since the caller
// may change the files that they read. It waits for no build of one.
func (ps *parts) stop() {
	ps.mu.Lock()
	ps.cancel()
	ps.mu.Unlock()
	ps.running.Wait()
}

// same reports whether the golyzes that an earlier run started are those that
// a run would start now: an edit of a Go rule makes another.
func (ps *parts) same(others []golyzeWith) bool {
	if len(others) > 0 && ps.o.Golyzes == nil {
		return false
	}
	same := make([]bool, len(others))
	var wg sync.WaitGroup
	for i, g := range others {
		wg.Go(func() {
			bin, err := ps.o.Golyzes.Find(g.Dirs)
			same[i] = err == nil && bin == g.Bin
		})
	}
	wg.Wait()
	return !slices.Contains(same, false)
}

// linterOf returns the directories of the Go rules to lint the files of c
// with, if it turns any on, and whether this run lints them.
func (o Options) linterOf(c *config.Config) (dirs []string, here bool) {
	switch dirs = goRuleDirs(c); {
	case o.lookup().Every() != nil, o.Golyzes == nil && !o.Part:
		return dirs, true
	case len(dirs) == 0:
		return nil, !o.Part
	}
	return dirs, IsWorker && slices.Equal(dirs, GoRuleModules)
}

// share is what this golyze lints of the roots of a run, and the golyzes that
// lint the others.
type share struct {
	scope  *scope
	roots  []*load.Package
	others []*part
}

// divide has other golyzes lint the roots that need their Go rules.
func (ps *parts) divide(whole *scope, roots []*load.Package) (*share, error) {
	if len(whole.elsewhere) == 0 {
		return &share{scope: whole, roots: roots}, nil
	}
	if !ps.o.Part {
		ps.shareMemory(whole, roots)
	}
	var here []*load.Package
	var others []*part
	for _, p := range roots {
		dirs, elsewhere := whole.elsewhere[whole.files[p]]
		if !elsewhere {
			here = append(here, p)
		} else if !ps.o.Part {
			other := ps.start(dirs)
			if !slices.Contains(others, other) {
				others = append(others, other)
			}
			other.wanted = append(other.wanted, p)
		}
	}
	own, err := newScope(ps.o, whole.lookup, here)
	return &share{own, here, others}, err
}

// shareMemory divides the memory among the golyzes that will lint at once.
func (ps *parts) shareMemory(whole *scope, roots []*load.Package) {
	here, others := 0, map[string]bool{}
	for _, p := range roots {
		if dirs, elsewhere := whole.elsewhere[whole.files[p]]; elsewhere {
			others[strings.Join(dirs, "\x00")] = true
		} else {
			here = 1 // else it only waits
		}
	}
	memory.Divide(here + min(len(others), cap(ps.slots)))
}

// collected is what the runs of other golyzes found, besides their findings.
type collected struct {
	packages int
	errors   []error
	untyped  []string
	failed   []string
	seen     []*seen // with Options.Fresh
	// cgoFailed: for one of them, see manifest.CgoFailed.
	cgoFailed bool
	times     []*TimeTable

	listed     []Package
	typeErrors []TypeError
}

// collect waits for the parts and gives add what they found in each package.
func collect(others []*part, add func(*load.Package, partPackage)) (*collected, error) {
	all := &collected{}
	var errs []error
	mistakes := true
	for _, p := range others {
		<-p.done
		if p.err != nil {
			var ce *ConfigError
			mistakes = mistakes && errors.As(p.err, &ce)
			errs = append(errs, p.err)
			continue
		}
		p.Rules, p.Counts = p.found.Rules, p.found.Counts
		linted := map[string]*partPackage{}
		for i := range p.found.Packages {
			linted[p.found.Packages[i].ID] = &p.found.Packages[i]
		}
		for _, want := range p.wanted {
			l := linted[want.ID]
			if l == nil {
				// It must not look clean.
				return nil, fmt.Errorf("the golyze with the Go rules of %s did not lint %s: if files changed during the run, run golyze again", strings.Join(p.Dirs, ", "), want.ID)
			}
			if !attachFixes(l.Issues, l.Fixes) {
				return nil, fmt.Errorf("cannot read the fixes that %s found", p.Bin)
			}
			add(want, *l)
		}
		all.packages += len(p.wanted)
		for _, e := range p.found.Errors {
			all.errors = append(all.errors, errors.New(e))
		}
		all.cgoFailed = all.cgoFailed || p.found.CgoFailed
		all.untyped = append(all.untyped, p.found.Untyped...)
		all.failed = append(all.failed, p.found.Failed...)
		if p.found.Seen != nil {
			all.seen = append(all.seen, p.found.Seen)
		}
		if p.found.Times != nil {
			all.times = append(all.times, p.found.Times)
		}
		all.listed = append(all.listed, p.found.Listed...)
		all.typeErrors = append(all.typeErrors, p.found.TypeErrors...)
	}
	if err := errors.Join(errs...); err != nil {
		if mistakes {
			err = &ConfigError{err}
		}
		return nil, err
	}
	return all, nil
}

// addPackages adds what other golyzes found of the packages, of which each
// golyze lints some.
func (r *Result) addPackages(listed []Package, errs []TypeError) {
	at := map[string]int{}
	for i, p := range r.Listed {
		at[p.ID] = i
	}
	for _, p := range listed {
		i, ok := at[p.ID]
		if !ok {
			at[p.ID] = len(r.Listed)
			r.Listed = append(r.Listed, p)
			continue
		}
		// The golyze that only reads a package for others may not type-check it.
		if known := &r.Listed[i]; p.Root && !known.Root {
			known.Root, known.Untyped = true, p.Untyped
		}
	}
	r.TypeErrors = append(r.TypeErrors, errs...)
}

// distinctErrors keeps the first of the errors with the same text: every
// golyze reports a dependency that fails.
func distinctErrors(errs []error) []error {
	seen := map[string]bool{}
	return slices.DeleteFunc(errs, func(err error) bool {
		again := seen[err.Error()]
		seen[err.Error()] = true
		return again
	})
}

// sortErrors puts errs in the order of their package and then their rule, the
// first two fields of the text: packages are done in another order on each run.
// The whole text as one string would put p10 before p1.
func sortErrors(errs []error) {
	slices.SortStableFunc(errs, func(a, b error) int {
		return slices.Compare(strings.SplitN(a.Error(), ": ", 3), strings.SplitN(b.Error(), ": ", 3))
	})
}

// golyzesOf lists the golyzes of parts for the manifest.
func golyzesOf(others []*part) []golyzeWith {
	var out []golyzeWith
	for _, p := range others {
		out = append(out, p.golyzeWith)
	}
	return out
}

// GoRuleNames returns the names of the Go rules that this golyze has.
func GoRuleNames() []string {
	var names []string
	for _, a := range GoRules {
		names = append(names, a.Name)
	}
	return names
}

// HasGoRule reports whether id is a Go rule of a golyze of the run.
func (r *Result) HasGoRule(id string) bool {
	name, local := strings.CutPrefix(id, "local/")
	return local && (slices.Contains(GoRuleNames(), name) || slices.ContainsFunc(r.Golyzes, func(g golyzeWith) bool { return slices.Contains(g.Rules, name) }))
}

// OtherGoRuleDirs returns the directories of the Go rules that c sees, if no
// golyze of the run has all of them.
func (r *Result) OtherGoRuleDirs(c *config.Config) []string {
	built := slices.Clone(GoRuleModules)
	for _, g := range r.Golyzes {
		built = append(built, g.Dirs...)
	}
	mods := GoModules(c.RuleDirs)
	if slices.ContainsFunc(mods, func(m string) bool { return !slices.Contains(built, m) }) {
		return mods
	}
	return nil
}
