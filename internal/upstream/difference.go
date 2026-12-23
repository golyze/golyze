package upstream

import (
	"cmp"
	"maps"
	"slices"
	"strings"
)

// ItemChange is an item that only one of two versions of a module has.
type ItemChange struct {
	Item Item   `json:"item"`
	File string `json:"file"` // from the module's root
	// Golyze is what golyze does about the item.
	Golyze string `json:"golyze"`
}

// ItemDifference is what an update of a module changes for its options, flags
// and rules.
type ItemDifference struct {
	Module  string       `json:"module"`
	Base    string       `json:"base"`
	Head    string       `json:"head"`
	Added   []ItemChange `json:"added,omitempty"`
	Removed []ItemChange `json:"removed,omitempty"`
	// Problems are those of the records with the new version.
	Problems []string `json:"problems,omitempty"`
	// Unverified say what can change without a difference of the items.
	Unverified []string `json:"unverified,omitempty"`
}

// CompareItems compares the items of two versions of a module. The records and
// the code are those of the commit with the new version.
func (r *Records) CompareItems(code Code, m string, base, head map[Item]string) ItemDifference {
	var p problems
	r.checkModule(&p, code, m, head)
	d := ItemDifference{Module: m}
	rec, golyze := r.Options[m], r.offers(code, m)

	removed, added := without(base, head), without(head, base)
	dropRenamed(removed, added)
	for _, item := range slices.Sorted(maps.Keys(added)) {
		d.Added = append(d.Added, ItemChange{Item: item, File: added[item], Golyze: rec.decision(golyze, item)})
		// CheckOptions lets items wait under unreviewed, which is for those from
		// before the records.
		if slices.ContainsFunc(rec.Unreviewed, func(pattern Item) bool { return pattern.matches(item) }) {
			p.add("%s has the new %s, and %s has it under unreviewed: offer it, or say why not", m, item, OptionsFile)
		}
	}
	for _, item := range slices.Sorted(maps.Keys(removed)) {
		c := ItemChange{Item: item, File: removed[item], Golyze: "does not have it"}
		if name := golyze.has(item); name != "" {
			c.Golyze = "still has " + name
		}
		d.Removed = append(d.Removed, c)
	}

	for _, name := range slices.Sorted(maps.Keys(rec.NotFound)) {
		d.Unverified = append(d.Unverified, "golyze's "+name+" has no counterpart that can be read: "+rec.NotFound[name])
	}
	for _, item := range slices.Sorted(maps.Keys(head)) {
		if name := item.name(); strings.HasPrefix(name, "(") {
			d.Unverified = append(d.Unverified, string(item)+" ("+head[item]+") stands for names that cannot be read")
		}
	}
	d.Problems = p
	return d
}

// decision says what golyze does about an item of the module.
func (o Options) decision(golyze offers, item Item) string {
	matches := func(pattern Item) bool { return pattern.matches(item) }
	for _, pattern := range slices.Sorted(maps.Keys(o.OfferedAs)) {
		if matches(pattern) {
			return "offers it as " + o.OfferedAs[pattern]
		}
	}
	for _, d := range o.NotOffered {
		if slices.ContainsFunc(d.Items, matches) {
			return "does not offer it: " + d.Reason
		}
	}
	if golyze.has(item) != "" {
		return "offers it"
	}
	return "not decided"
}

func without(items, others map[Item]string) map[Item]string {
	out := maps.Clone(items)
	maps.DeleteFunc(out, func(item Item, _ string) bool { _, ok := others[item]; return ok })
	return out
}

// dropRenamed drops the flags that only got or lost the name of their analyzer:
// Extractor.Items gives it when several analyzers of the module have flags, so
// a flag of a new analyzer renames the others.
func dropRenamed(removed, added map[Item]string) {
	for _, item := range slices.Sorted(maps.Keys(removed)) {
		if item.kind() != "flag" {
			continue
		}
		var same []Item
		for other := range added {
			if other.kind() == "flag" && other != item && cmp.Or(
				strings.HasSuffix(other.name(), "."+item.name()),
				strings.HasSuffix(item.name(), "."+other.name()),
			) {
				same = append(same, other)
			}
		}
		if len(same) == 1 {
			delete(removed, item)
			delete(added, same[0])
		}
	}
}
