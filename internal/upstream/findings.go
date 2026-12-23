package upstream

import (
	"cmp"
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
	var p problems
	for _, rec := range records {
		at := fmt.Sprintf("%s: modules.%s.%s: %s", FindingsFile, rec.Module.Module, rec.Version, rec.Rule)
		// The records are a history, so golyze need not have the module or the
		// rule any more.
		switch now := latest[rec.Module.Module]; {
		case !semver.IsValid(rec.Version):
			p.add("%s: %s is not a version", at, rec.Version)
		case now != "" && semver.Compare(rec.Version, now) > 0:
			p.add("%s: golyze uses %s: remove the records of the later version", at, now)
		}
		if _, ok := code.Linters[rec.linter()]; !ok {
			p.add("%s: golyze has no linter %s: remove it", at, rec.linter())
		}
		if strings.TrimSpace(rec.Reason) == "" {
			p.add("%s: say what changed and why that is right", at)
		}
	}
	return p
}

func (rec FindingRecord) linter() string {
	name, _, _ := strings.Cut(rec.Rule, "/")
	return name
}

// Explained returns the records that the head commit adds or rewrites, by
// rule: an old one explains an earlier change, and one without a reason
// nothing. It reports those that belong to none of the changes.
func Explained(base, head []FindingRecord, changes []Change) (map[string][]FindingRecord, []string) {
	var p problems
	out := map[string][]FindingRecord{}
	for _, rec := range head {
		switch {
		case slices.Contains(base, rec), strings.TrimSpace(rec.Reason) == "":
		case !slices.ContainsFunc(changes, rec.explains):
			p.add("%s: modules.%s.%s: %s: this change does not update the module to that version for the linter", FindingsFile, rec.Module.Module, rec.Version, rec.Rule)
		default:
			out[rec.Rule] = append(out[rec.Rule], rec)
		}
	}
	return out, p
}

// explains reports whether the change concerns the linter of the record, and
// leads to its version or past it.
func (rec FindingRecord) explains(c Change) bool {
	return c.Module == rec.Module.Module && slices.Contains(c.Linters, rec.linter()) &&
		(rec.Version == c.To() || semver.Compare(c.Base, rec.Version) < 0 && semver.Compare(rec.Version, c.Head) < 0)
}

// To is the version that a record of the change names: the new one, or the
// last one when golyze stopped using the module.
func (c Change) To() string { return cmp.Or(c.Head, c.Base) }
