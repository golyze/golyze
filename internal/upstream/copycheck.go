package upstream

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"golang.org/x/mod/modfile"
	"golang.org/x/mod/module"
	"golang.org/x/mod/semver"
	"golang.org/x/tools/go/packages"

	"github.com/golyze/golyze/internal/scheduled"
)

// CopyCheck compares the copies with the latest version of their upstreams.
type CopyCheck struct {
	Root    string
	Records *Records
	OSV     OSV
	// Untagged says whether to look at upstreams without a release, whose
	// default branch changes too often to look at it on every run.
	Untagged bool
}

// Comparison asks what linters find with a module at From and at To. It runs the
// code of To, which nobody has read, so it belongs in a job of its own.
type Comparison struct {
	ID       string // names the result, see scheduled.Issue.Findings
	Module   string
	From, To string
	Linters  []string
}

// Run looks at every upstream that golyze copies from. It returns an error only
// when it cannot look at any; what it cannot look at is in Report.Failed.
func (k CopyCheck) Run() (*scheduled.Report, []Comparison, error) {
	extractor, err := NewExtractor(k.Root)
	if err != nil {
		return nil, nil, err
	}
	imported, err := importedVersions(k.Root)
	if err != nil {
		return nil, nil, err
	}
	code, err := ReadCode(k.Root, k.Records.Copies)
	if err != nil {
		return nil, nil, err
	}
	importers, err := moduleImporters(k.Root)
	if err != nil {
		return nil, nil, err
	}
	report, comparisons := k.report(extractor, codeFacts{imported, code, importers})
	return report, comparisons, nil
}

// codeFacts is what the check reads from golyze apart from the records.
type codeFacts struct {
	imported  map[string]string // versions, see importedVersions
	code      Code
	importers map[string][]string // see moduleImporters
}

// timeLimit is for the network, and every upstream gets an equal part of it: a
// server that never answers must not take the time of the others. The job has to
// allow more.
var timeLimit = 15 * time.Minute

func (k CopyCheck) report(extractor *Extractor, facts codeFacts) (*scheduled.Report, []Comparison) {
	byModule := map[string][]string{}
	for _, name := range slices.Sorted(maps.Keys(k.Records.Copies)) {
		m := k.Records.Copies[name].Module.Module
		byModule[m] = append(byModule[m], name)
	}
	report := &scheduled.Report{Check: "copies", Subject: "copies of upstream code"}
	var comparisons []Comparison
	for _, m := range slices.Sorted(maps.Keys(byModule)) {
		u := &upstreamState{Module: m, Imported: facts.imported[m], Copies: byModule[m], records: k.Records, Linters: k.Records.lintersOf(facts, m)}
		ctx, cancel := context.WithTimeout(context.Background(), timeLimit/time.Duration(len(byModule)))
		skipped, err := k.look(ctx, u, extractor)
		cancel()
		if err != nil {
			report.Failed = append(report.Failed, scheduled.Failure{Key: m, Error: err.Error()})
			u.Incomplete = true
		}
		switch {
		case u.changed() || u.vulnerable():
			issue := u.issue()
			if u.changed() && u.incomparable() == "" {
				issue.Findings = strings.ReplaceAll(m, "/", "-")
				comparisons = append(comparisons, Comparison{ID: issue.Findings, Module: m, From: u.oldest(), To: u.Latest.Version, Linters: u.Linters})
			}
			report.Issues = append(report.Issues, issue)
		case skipped && err == nil:
			report.Keep = append(report.Keep, m)
		}
	}
	return report, comparisons
}

// lintersOf returns the linters whose rules or options come from the module, or
// for a library, those that use it. A library that only other modules import has
// the linters of the nearest of these.
func (r *Records) lintersOf(facts codeFacts, m string) []string {
	from := func(modules []string) (named, using []string) {
		in := func(m string) bool { return slices.Contains(modules, m) }
		for _, name := range slices.Sorted(maps.Keys(r.Linters)) {
			if slices.ContainsFunc(r.Linters[name].Modules, in) {
				named = append(named, name)
			}
			if slices.ContainsFunc(facts.code.Linters[name].Modules, in) {
				using = append(using, name)
			}
		}
		return named, using
	}
	seen := map[string]bool{m: true}
	for modules := []string{m}; len(modules) > 0; {
		named, using := from(modules)
		if len(named) > 0 {
			return named
		}
		if len(using) > 0 {
			return using
		}
		var next []string
		for _, m := range modules {
			for _, i := range facts.importers[m] {
				if !seen[i] {
					seen[i] = true
					next = append(next, i)
				}
			}
		}
		modules = next
	}
	return nil
}

// moduleImporters returns which modules import each one, among the packages
// that the linters are built from. golyze's own packages are left out.
func moduleImporters(root string) (map[string][]string, error) {
	graph, err := load(root, lintersPath, packages.NeedName|packages.NeedImports|packages.NeedDeps|packages.NeedModule)
	if err != nil {
		return nil, err
	}
	out := map[string][]string{}
	packages.Visit([]*packages.Package{graph}, nil, func(p *packages.Package) {
		if p.Module == nil || p.Module.Main {
			return
		}
		for _, i := range p.Imports {
			if i.Module != nil && i.Module.Path != p.Module.Path && !slices.Contains(out[i.Module.Path], p.Module.Path) {
				out[i.Module.Path] = append(out[i.Module.Path], p.Module.Path)
			}
		}
	})
	return out, nil
}

// importedVersions returns the modules that go.mod requires and does not
// replace, with their versions.
func importedVersions(root string) (map[string]string, error) {
	name := filepath.Join(root, "go.mod")
	data, err := os.ReadFile(name)
	if err != nil {
		return nil, err
	}
	mod, err := modfile.Parse(name, data, nil)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, req := range mod.Require {
		out[req.Mod.Path] = req.Mod.Version
	}
	for _, rep := range mod.Replace {
		delete(out, rep.Old.Path)
	}
	return out, nil
}

// upstreamState is what is known about one upstream.
type upstreamState struct {
	Module string
	// Imported is the version that golyze imports next to its copies, or "".
	Imported string
	Copies   []string // by the directory's name
	Linters  []string
	records  *Records

	Latest Release
	// Files are the changed files by copy, and Added new ones next to copied ones.
	Files map[string][]FileChange
	Added []string
	// Items is whether the module's rules and options were compared, from the
	// version ItemsFrom.
	ItemsFrom          string
	NewItems, OldItems []Item
	ItemsAt            map[Item]string // where NewItems are defined
	URL                string          // shows the difference, or ""
	Vulnerabilities    map[string][]Vulnerability
	// Incomplete says that something about the upstream could not be checked.
	Incomplete bool
}

func (u *upstreamState) changed() bool    { return len(u.Files) > 0 || len(u.NewItems) > 0 }
func (u *upstreamState) vulnerable() bool { return len(u.Vulnerabilities) > 0 }

// incomparable returns why no job can compare the findings of the two versions,
// or "".
func (u *upstreamState) incomparable() string {
	switch {
	case u.Latest.Module.Module != u.Module:
		return "the new major version is another module"
	case len(u.Linters) == 0:
		return "no linter of golyze is built from the module"
	}
	return ""
}

// oldest returns the oldest version that a copy was made from.
func (u *upstreamState) oldest() string {
	return slices.MinFunc(u.versions(func(c Copy) Module { return c.Module }), compareVersions).Version
}

func compareVersions(a, b Module) int { return semver.Compare(a.Version, b.Version) }

func (u *upstreamState) versions(of func(Copy) Module) []Module {
	var out []Module
	for _, name := range u.Copies {
		out = append(out, of(u.records.Copies[name]))
	}
	return out
}

// look fills in u. It goes on after an error, so that one part that cannot be
// checked does not hide what another one finds. skipped says that it left out
// the comparison with the latest version.
func (k CopyCheck) look(ctx context.Context, u *upstreamState, extractor *Extractor) (skipped bool, err error) {
	var errs []error
	u.Vulnerabilities = map[string][]Vulnerability{}
	for _, name := range u.Copies {
		c := u.records.Copies[name]
		found, err := k.OSV.Vulnerabilities(ctx, c.Module)
		if err != nil {
			errs = append(errs, fmt.Errorf("known vulnerabilities: %w", err))
			break // the others ask the same server about the same module
		}
		found = slices.DeleteFunc(found, func(v Vulnerability) bool {
			return slices.ContainsFunc(slices.Collect(maps.Keys(c.Vulnerabilities)), v.names)
		})
		if len(found) > 0 {
			u.Vulnerabilities[name] = found
		}
	}

	if u.Latest, err = Latest(ctx, u.Module); err != nil {
		return false, errors.Join(append(errs, fmt.Errorf("latest version: %w", err))...)
	}
	if u.Latest.Untagged() && !k.Untagged && !u.vulnerable() {
		return true, errors.Join(errs...)
	}
	if err := u.compare(ctx, k.Root, extractor); err != nil {
		errs = append(errs, err)
	}
	return false, errors.Join(errs...)
}

// compare compares the copies with u.Latest.
func (u *upstreamState) compare(ctx context.Context, root string, extractor *Extractor) error {
	newer := func(than Module) bool { return semver.Compare(u.Latest.Version, than.Version) > 0 }
	since := u.versions(Copy.Since)
	// The rules and options of a module that golyze imports are compared when
	// go.mod changes, so those of the version there are settled.
	itemsFrom := slices.MinFunc(since, compareVersions)
	if u.Imported != "" && semver.Compare(u.Imported, itemsFrom.Version) > 0 {
		itemsFrom = Module{u.Module, u.Imported}
	}
	compareItems := u.records.modules()[u.Module] && newer(itemsFrom)
	need := map[Module]bool{}
	for _, m := range append(since, itemsFrom) {
		if newer(m) {
			need[m] = true
		}
	}
	if len(need) == 0 {
		return nil
	}
	need[u.Latest.Module] = true
	var sources map[Module]Source
	if err := retry(ctx, func() (err error) {
		sources, err = fetch(ctx, slices.Collect(maps.Keys(need))...)
		return err
	}); err != nil {
		return err
	}
	latest := sources[u.Latest.Module]

	var errs []error
	files := map[string][]FileChange{}
	for _, name := range u.Copies {
		copied := u.records.Copies[name].Since()
		if !newer(copied) {
			continue
		}
		from := sources[copied]
		changed, added, err := u.records.changedFiles(root, name, from, latest)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if len(changed) > 0 {
			files[name] = changed
			u.URL = cmp.Or(u.URL, compareURL(from, latest))
		}
		for _, f := range added {
			if !slices.Contains(u.Added, f) {
				u.Added = append(u.Added, f)
			}
		}
	}
	u.Files = files

	if compareItems {
		scope := u.records.Options[u.Module].Scope()
		from := sources[itemsFrom]
		before, err := extractor.Items(from, scope)
		after, err2 := extractor.Items(latest, scope)
		if err := errors.Join(err, err2); err != nil {
			errs = append(errs, fmt.Errorf("rules and options: %w", err))
		} else {
			u.ItemsFrom = itemsFrom.Version
			u.NewItems, u.OldItems = diffItems(before, after)
			u.ItemsAt = after
			u.URL = cmp.Or(u.URL, compareURL(from, latest))
		}
	}
	return errors.Join(errs...)
}

// revision names a version for people: 1.2.0, or the commit of one without a
// release.
func revision(version string) string {
	if rev, err := module.PseudoVersionRev(version); err == nil {
		return "commit " + rev
	}
	return strings.TrimPrefix(version, "v")
}
