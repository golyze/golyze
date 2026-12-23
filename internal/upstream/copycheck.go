package upstream

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/mod/modfile"
	"golang.org/x/mod/module"
	"golang.org/x/mod/semver"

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
	report, comparisons := k.report(extractor, imported, code)
	return report, comparisons, nil
}

func (k CopyCheck) report(extractor *Extractor, imported map[string]string, code Code) (*scheduled.Report, []Comparison) {
	byModule := map[string][]string{}
	for _, name := range slices.Sorted(maps.Keys(k.Records.Copies)) {
		m := k.Records.Copies[name].Module.Module
		byModule[m] = append(byModule[m], name)
	}
	report := &scheduled.Report{Check: "copies", Subject: "copies of upstream code"}
	var comparisons []Comparison
	for _, m := range slices.Sorted(maps.Keys(byModule)) {
		u := &upstreamState{Module: m, Copies: byModule[m], records: k.Records, Linters: k.Records.lintersOf(code, m)}
		skipped, err := k.look(u, extractor, imported[m])
		if err != nil {
			report.Failed = append(report.Failed, scheduled.Failure{Key: m, Error: err.Error()})
			u.Incomplete = true
		}
		switch {
		case u.changed() || u.vulnerable():
			issue := u.issue()
			if u.changed() && u.Latest.Module.Module == m {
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
// for a library, those that use it.
func (r *Records) lintersOf(code Code, m string) []string {
	var named, using []string
	for _, name := range slices.Sorted(maps.Keys(r.Linters)) {
		if slices.Contains(r.Linters[name].Modules, m) {
			named = append(named, name)
		}
		if slices.Contains(code.Linters[name].Modules, m) {
			using = append(using, name)
		}
	}
	if len(named) > 0 {
		return named
	}
	return using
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
	Module  string
	Copies  []string // by the directory's name
	Linters []string
	records *Records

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

// oldest returns the oldest version that a copy was made from.
func (u *upstreamState) oldest() string {
	return slices.MinFunc(u.versions(func(c Copy) string { return c.Version }), semver.Compare)
}

func (u *upstreamState) versions(of func(Copy) string) []string {
	var out []string
	for _, name := range u.Copies {
		out = append(out, of(u.records.Copies[name]))
	}
	return out
}

// look fills in u. It goes on after an error, so that one part that cannot be
// checked does not hide what another one finds. skipped says that it left out
// the comparison with the latest version.
func (k CopyCheck) look(u *upstreamState, extractor *Extractor, imported string) (skipped bool, err error) {
	var errs []error
	u.Vulnerabilities = map[string][]Vulnerability{}
	for _, name := range u.Copies {
		c := u.records.Copies[name]
		found, err := k.OSV.Vulnerabilities(c.Module)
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

	if u.Latest, err = Latest(u.Module); err != nil {
		return false, errors.Join(append(errs, fmt.Errorf("latest version: %w", err))...)
	}
	if u.Latest.Untagged() && !k.Untagged && !u.vulnerable() {
		return true, errors.Join(errs...)
	}
	if err := u.compare(k.Root, extractor, imported); err != nil {
		errs = append(errs, err)
	}
	return false, errors.Join(errs...)
}

// compare compares the copies with u.Latest.
func (u *upstreamState) compare(root string, extractor *Extractor, imported string) error {
	newer := func(than string) bool { return semver.Compare(u.Latest.Version, than) > 0 }
	since := u.versions(Copy.Since)
	// The rules and options of a module that golyze imports are compared when
	// go.mod changes, so those of the version there are settled.
	itemsFrom := slices.MinFunc(since, semver.Compare)
	if imported != "" && semver.Compare(imported, itemsFrom) > 0 {
		itemsFrom = imported
	}
	compareItems := u.records.modules()[u.Module] && newer(itemsFrom)
	need := map[Module]bool{}
	for _, v := range append(slices.DeleteFunc(slices.Clone(since), func(v string) bool { return !newer(v) }), itemsFrom) {
		if newer(v) {
			need[Module{u.Module, v}] = true
		}
	}
	if len(need) == 0 {
		return nil
	}
	need[u.Latest.Module] = true
	var sources map[Module]Source
	if err := retry(func() (err error) {
		sources, err = Fetch(slices.Collect(maps.Keys(need))...)
		return err
	}); err != nil {
		return err
	}
	latest := sources[u.Latest.Module]

	var errs []error
	files := map[string][]FileChange{}
	for _, name := range u.Copies {
		v := u.records.Copies[name].Since()
		if !newer(v) {
			continue
		}
		from := sources[Module{u.Module, v}]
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
		from := sources[Module{u.Module, itemsFrom}]
		before, err := extractor.Items(from, scope)
		after, err2 := extractor.Items(latest, scope)
		if err := errors.Join(err, err2); err != nil {
			errs = append(errs, fmt.Errorf("rules and options: %w", err))
		} else {
			u.ItemsFrom = itemsFrom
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
