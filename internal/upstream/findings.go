package upstream

import (
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/mod/semver"
)

// FindingsFile records why findings changed with an update.
const FindingsFile = "internal/upstream/findings.yaml"

// FindingRecord explains what an update of a module changed in the findings of
// a rule.
type FindingRecord struct {
	Module
	Rule, Reason string
}

// LoadFindings reads FindingsFile of the repository at root.
func LoadFindings(root string) ([]FindingRecord, error) {
	var file struct {
		Modules map[string]map[string]map[string]string `yaml:"modules"`
	}
	if err := read(filepath.Join(root, FindingsFile), &file); err != nil {
		return nil, err
	}
	var out []FindingRecord
	for _, m := range slices.Sorted(maps.Keys(file.Modules)) {
		for _, version := range slices.Sorted(maps.Keys(file.Modules[m])) {
			rules := file.Modules[m][version]
			for _, rule := range slices.Sorted(maps.Keys(rules)) {
				out = append(out, FindingRecord{Module{m, version}, rule, rules[rule]})
			}
		}
	}
	return out, nil
}

// CheckFindings compares the records of findings with the code and with the
// versions of the modules, in go.mod and of the copies.
func (r *Records) CheckFindings(records []FindingRecord, code Code, required map[string]string) []string {
	latest := maps.Clone(required)
	for _, c := range r.Copies {
		if now := latest[c.Module.Module]; now == "" || semver.Compare(c.Version, now) > 0 {
			latest[c.Module.Module] = c.Version
		}
	}
	rules := map[string]bool{}
	for name, l := range code.Linters {
		for _, rule := range l.Rules {
			rules[name+"/"+rule.Name] = true
		}
	}
	var p problems
	for _, rec := range records {
		at := fmt.Sprintf("%s: modules.%s.%s", FindingsFile, rec.Module.Module, rec.Version)
		switch now := latest[rec.Module.Module]; {
		case now == "":
			p.add("%s: golyze does not use the module: remove it", at)
		case !semver.IsValid(rec.Version):
			p.add("%s: %s is not a version", at, rec.Version)
		case semver.Compare(rec.Version, now) > 0:
			p.add("%s: golyze uses %s: remove the records of the later version", at, now)
		}
		if !rules[rec.Rule] {
			p.add("%s: golyze has no rule %s: remove it", at, rec.Rule)
		}
		if strings.TrimSpace(rec.Reason) == "" {
			p.add("%s: %s does not say what changed and why that is right", at, rec.Rule)
		}
	}
	return p
}

// Explained returns the records that the head commit adds or rewrites, by
// rule: an old one explains an earlier change, and one without a reason
// nothing. It reports those whose module the changes do not bring to that
// version.
func Explained(base, head []FindingRecord, changes []Change) (map[string][]FindingRecord, []string) {
	var p problems
	out := map[string][]FindingRecord{}
	for _, r := range head {
		switch {
		case slices.Contains(base, r), strings.TrimSpace(r.Reason) == "":
		case !slices.ContainsFunc(changes, func(c Change) bool { return c.Module == r.Module.Module && c.reaches(r.Version) }):
			p.add("%s: modules.%s.%s: %s: this change does not update the module to that version", FindingsFile, r.Module.Module, r.Version, r.Rule)
		default:
			out[r.Rule] = append(out[r.Rule], r)
		}
	}
	return out, p
}

// reaches reports whether the change leads to version, or past it.
func (c Change) reaches(version string) bool {
	return version == c.Head || semver.Compare(c.Base, version) < 0 && semver.Compare(version, c.Head) < 0
}
