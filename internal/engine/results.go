package engine

import (
	"maps"
	"slices"

	"github.com/golyze/golyze/internal/baseline"
	"github.com/golyze/golyze/internal/load"
	"github.com/golyze/golyze/internal/report"
)

// results turns what is decided of the packages into the Result of a run.
type results struct {
	*listing
	g *load.Graph // of the listing

	full    *scope // the rules of all packages of the run
	configs *scope // those of this golyze
	linted  []*load.Package
	others  []*part // the other golyzes
	c       *computation
	d       *decided
	inputs  func() *listingInputs
	records baselines

	// all is what the run reports. whole has what the packages report, also when only
	// files are reported.
	all, whole foundIn
	renamed    []baseline.Renamed
	saw        []*seen // of the other golyzes
	untyped    []string
	cgoFailed  bool

	res *Result
}

// foundIn is what a run found in several packages.
type foundIn struct {
	issues, suppressed []report.Issue
	uses               []ruleUse
	foreign            []foreignComment
}

func (f *foundIn) add(o outcome) {
	f.issues, f.suppressed = append(f.issues, o.Issues...), append(f.suppressed, o.Suppressed...)
	f.uses, f.foreign = append(f.uses, o.Uses...), append(f.foreign, o.Foreign...)
}

func (r *results) add(p *load.Package, found outcome) {
	r.all.add(r.targets.report(p, found))
	r.whole.add(found)
	if r.o.Compare {
		r.res.Unshown = append(r.res.Unshown, found.Unshown...)
	}
}

// gather collects what this golyze and the others found.
func (r *results) gather() error {
	if r.o.Listed {
		r.res.Listed, r.res.TypeErrors = packagesOf(r.g, r.c.roots, r.d)
	}
	r.addLacking()
	r.res.Errors = foldFailures(r.res.Errors, r.configs.checks, r.c.lacking)
	r.untyped = r.ed.originals(untypedFiles(r.linted, r.d))
	r.cgoFailed = r.g.CgoFailed()
	if r.o.Part {
		r.res.Part = partOf(r.ed, r.linted, r.d, r.untyped, r.res)
		r.res.Part.CgoFailed = r.cgoFailed
		if r.o.Fresh || r.o.Fewer {
			r.res.Part.Seen = newSeen(r.configs, r.linted, r.g.ModCache(), r.d)
		}
	} else {
		for _, p := range r.c.order {
			if r.c.roots[p] {
				r.add(p, r.ed.report(r.d.outcomes[p]))
			}
		}
	}
	r.c.far.set(len(r.c.order), len(r.c.order))
	if len(r.others) > 0 {
		found, err := collect(r.others, r.add)
		if err != nil {
			return err
		}
		r.logf("the other golyzes linted %d packages", found.packages)
		if r.o.Timing {
			r.res.Times.others = found.times
		}
		r.res.addPackages(found.listed, found.typeErrors)
		r.cgoFailed = r.cgoFailed || found.cgoFailed
		r.untyped = append(r.untyped, found.untyped...)
		slices.Sort(r.untyped)
		r.res.Errors = distinctErrors(append(r.res.Errors, found.errors...))
		r.res.Failed = append(r.res.Failed, found.failed...)
		r.res.Golyzes, r.saw = golyzesOf(r.others), found.seen
	}
	sortErrors(r.res.Errors)
	slices.Sort(r.res.Failed)
	r.res.Failed = slices.Compact(r.res.Failed)
	return nil
}

// addComments adds the findings about golyze's own comments, which take those of all
// packages.
func (r *results) addComments() {
	r.all.issues = append(r.all.issues, foreignSuppressions(r.lookup, r.all.foreign, r.all.issues, r.res.Failed)...)
	r.whole.issues = append(r.whole.issues, foreignSuppressions(r.lookup, r.whole.foreign, r.whole.issues, r.res.Failed)...)
	if !r.o.Part {
		wholly := slices.DeleteFunc(slices.Clone(r.g.Roots), func(p *load.Package) bool { return r.targets.partial[p] })
		r.all.issues = append(r.all.issues, goModComments(r.full, wholly, r.o.read)...)
		r.whole.issues = append(r.whole.issues, goModComments(r.full, r.g.Roots, r.o.read)...)
	}
	// After an error some analyzers may not have run.
	if len(r.res.Errors) == 0 && !r.o.Part {
		r.all.issues = append(r.all.issues, unusedSuppressions(r.lookup, r.all.uses, r.o.read)...)
		r.whole.issues = append(r.whole.issues, unusedSuppressions(r.lookup, r.whole.uses, nil)...)
	}
}

// keepFixes leaves out the fixes that cannot be applied.
func (r *results) keepFixes(files func() *writable) {
	keepWritable(files, r.all.issues)
	keepCovering(r.o.read, commentedFiles(r.whole.uses, r.whole.issues), r.all.issues)
	keepImportedOnce(r.o.read, r.all.issues)
	keepLiterals(r.g, r.o.read, r.all.issues)
}

// hide leaves out what the options and the baseline do.
func (r *results) hide() {
	// Only a comparison reports less than it lints.
	if r.o.Within == nil && !r.o.KeepAtImports {
		atImports := func(is report.Issue) bool { return is.ReportedIn != "" }
		r.all.issues, r.whole.issues = slices.DeleteFunc(r.all.issues, atImports), slices.DeleteFunc(r.whole.issues, atImports)
	}
	// A comparison matches all findings, and narrows them itself.
	var only []string
	if !r.o.Compare || r.o.Sole {
		only = r.o.Rules
	}
	var hidden []report.Issue
	if r.o.Baseline {
		r.all.issues, hidden, r.renamed = r.records.hide(report.OnlyRules(r.all.issues, only), r.whole.issues, r.o.absent)
	} else {
		r.all.issues = report.OnlyRules(r.all.issues, only)
	}
	r.res.InBaseline = len(report.Distinct(hidden))
	if r.o.Listed {
		r.res.Hidden = hidden
	}
	if r.o.Fresh && !r.o.Part {
		r.res.sight = r.see()
	}
	if r.o.Fewer && !r.o.Part && len(r.res.Errors) == 0 {
		r.res.OfBaseline.Fewer = r.records.fewer(r.whole.issues, r.see, r.o.absent)
	}
}

// see returns what the run looked at.
func (r *results) see() *sight {
	all := newSeen(r.configs, r.linted, r.g.ModCache(), r.d)
	for _, s := range r.saw {
		all.add(s)
	}
	all.spread(r.g.Roots)
	return newSight(r.lookup, all, r.whole.uses)
}

// describe says what the run was of.
func (r *results) describe() (err error) {
	r.res.Tags, r.res.GoBuild, r.res.Toolchain = r.opts.Tags, goBuild(r.g, r.opts.Tags), r.g.Toolchain
	r.res.ModuleDirs = slices.Sorted(maps.Keys(mainModuleDirs(r.g)))
	r.res.Checked, r.res.Unanalyzed = checked(r.g.Roots), r.targets.unanalyzed(r.lookup, r.untyped)
	r.res.Untyped, r.res.Configs = r.untyped, r.full.paths()
	if r.o.KeepAtImports && !r.o.Part {
		r.res.ImportsUntyped = r.ed.originals(importsUntyped(r.g.Roots, r.untyped))
	}
	if r.o.Rules != nil && !r.o.Part {
		if r.res.RuleLevels, err = ruleLevels(r.o, r.targets, r.full, r.g.Roots, r.opts.Tags); err != nil {
			return err
		}
	}
	if r.res.Checked == 0 {
		r.res.Unlinted = r.targets.nothing()
	}
	r.res.Packages = modulePackages(r.g)
	if r.o.Compare || len(r.res.OfBaseline.Fewer) > 0 {
		for _, p := range r.g.Packages {
			if p.Target {
				r.res.Excluded = append(r.res.Excluded, p.Ignored...)
			}
		}
		// The variants of a package for its tests have the files too.
		slices.Sort(r.res.Excluded)
		r.res.Excluded = slices.Compact(r.res.Excluded)
	}
	if r.res.OfBaseline.Beside, err = r.res.buildsBeside(r.o); err != nil {
		return err
	}
	return nil
}

// compared sets what only a comparison takes.
func (r *results) compared() error {
	sources, others := dependedOn(r.inputs(), r.full)
	r.res.Issues, r.res.Files = report.Distinct(r.all.issues), append(sources, others...)
	r.res.Suppressed, r.res.Suppressions = report.Distinct(r.all.suppressed), suppressionsOf(r.all.uses)
	r.res.Unshown = distinctUnshown(r.res.Unshown)
	if r.o.Sole { // whether the others ran is up to the cache
		r.res.Suppressed = report.OnlyRules(r.res.Suppressed, r.o.Rules)
		r.res.Suppressions = slices.DeleteFunc(r.res.Suppressions, func(s Suppression) bool { return !slices.Contains(r.o.Rules, s.Rule) })
		r.res.Unshown = slices.DeleteFunc(r.res.Unshown, func(u Unshown) bool { return !slices.Contains(r.o.Rules, u.Rule) })
	}
	for _, p := range r.g.Packages {
		if p.Target && p.Dir != "" {
			r.res.Linted = append(r.res.Linted, p.Dir)
		}
	}
	if r.o.Held {
		without, err := excludedAlone(r.o.Dir, r.g.GoEnv["GOMODCACHE"], r.opts, r.res.Packages)
		if err != nil {
			return err
		}
		r.res.Excluded = append(r.res.Excluded, without...)
		slices.Sort(r.res.Excluded)
		r.res.Excluded = slices.Compact(r.res.Excluded)
	}
	r.res.Files = r.ed.originals(r.res.Files)
	headers, _ := cHeaders(r.g)
	r.res.Headers = userHeaders(headers)
	return nil
}

// finish sets the issues that a run shows.
func (r *results) finish() {
	if len(r.res.Errors) == 0 {
		r.all.issues = append(r.all.issues, unexplained(r.all.issues, r.res.Unanalyzed)...)
	}
	r.res.Issues = report.Finish(r.all.issues)
	r.res.OfBaseline.Renamed = r.records.at(r.renamed, r.res.Issues)
	for i := range r.res.Issues {
		// A run with no change need not decode it.
		r.res.Issues[i].Place = report.Place{}
	}
}
