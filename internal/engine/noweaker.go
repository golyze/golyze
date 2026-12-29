package engine

import (
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/linters"
)

// Applied is a configuration that applies to files, with the reader of the rules that
// the repository had then.
type Applied struct {
	Config *config.Config
	Rules  *RuleReader
}

// MovedFile is a file with the name that it had before.
type MovedFile struct{ Name, Was string }

// NoWeaker reports whether every file in the directory of a configuration and below it
// is sure to be checked at least as another configuration, of a directory above, would
// check it. It is false for a difference that golyze cannot judge, such as another value
// of an option.
func (a Applied) NoWeaker(above Applied) bool {
	now, was := a.Config, above.Config
	// A link can lead out of the directory that the globs above are about.
	rel, err := filepath.Rel(config.RealDir(was.Dir), config.RealDir(now.Dir))
	if err != nil || !filepath.IsLocal(rel) || !sameTags(now.BuildTags(), was.BuildTags()) {
		return false
	}
	from := was.SummaryFrom(now.Dir)
	if len(now.Weaker(from, func(string) bool { return true })) > 0 {
		return false
	}
	ids, here := was.Enabled(), now.Summary()
	all := slices.Concat(ids, now.Enabled())
	return a.detectsAs(above, ids) && !slices.ContainsFunc(sharing(ids, all), func(id string) bool {
		return !sameEntries(optionEntries(now, here, id), optionEntries(was, from, id))
	})
}

// NoWeakerFor is NoWeaker for files that another configuration applied to where they
// were.
func (a Applied) NoWeakerFor(files []MovedFile, before Applied) bool {
	now, was := a.Config, before.Config
	if !sameTags(now.BuildTags(), was.BuildTags()) {
		return false
	}
	all := slices.Concat(was.Enabled(), now.Enabled())
	on := map[string]bool{}
	for _, f := range files {
		if was.Ignored(f.Was) {
			continue
		}
		if now.Ignored(f.Name) {
			return false
		}
		here, there := now.Matching(f.Name), was.Matching(f.Was)
		var ids []string
		for _, id := range was.Enabled() {
			level := was.LevelIn(id, there)
			if now.LevelIn(id, here) < level {
				return false
			}
			if level != config.Off {
				ids, on[id] = append(ids, id), true
			}
		}
		for _, id := range sharing(ids, all) {
			a, _, _ := now.OptionsIn(id, here)
			b, _, _ := was.OptionsIn(id, there)
			if !reflect.DeepEqual(optionsHere(a), optionsHere(b)) {
				return false
			}
		}
	}
	return a.detectsAs(before, slices.DeleteFunc(was.Enabled(), func(id string) bool { return !on[id] }))
}

// detectsAs reports whether those of the rules that are the repository's own are the same
// code with the same premises. One that neither configuration has at warning or error does
// not count.
func (a Applied) detectsAs(b Applied, ids []string) bool {
	own := slices.Concat(requiredRules(a.Config), requiredRules(b.Config))
	slices.Sort(own)
	own = slices.Compact(own)
	own = slices.DeleteFunc(own, func(id string) bool { return !slices.Contains(ids, id) })
	hashes := func(a Applied) map[string][]string {
		out := map[string][]string{}
		for _, part := range a.Rules.partsOf(a.Config.Dir, a.Config, own) {
			out[part.Rule] = append(out[part.Rule], part.Hash)
		}
		return out
	}
	now, was := hashes(a), hashes(b)
	return !slices.ContainsFunc(own, func(id string) bool { return !slices.Equal(now[id], was[id]) })
}

// sharing returns the rules and, of all, those whose options can change what one of
// them reports.
func sharing(ids, all []string) []string {
	out := slices.Clone(ids)
	for _, id := range ids {
		chk, err := linters.Lookup(id)
		if strings.HasPrefix(id, "local/") || err == nil && chk.Linter.Independent {
			continue
		}
		linter, _, _ := strings.Cut(id, "/")
		for _, other := range all {
			if strings.HasPrefix(other, linter+"/") {
				out = append(out, other)
			}
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// optionEntry is an entry of a rule with the files that it is for.
type optionEntry struct {
	in      string
	files   []string
	on      bool
	options map[string]any
}

// optionEntries lists the entries of a rule in a configuration that s is a summary of.
func optionEntries(c *config.Config, s config.Summary, id string) []optionEntry {
	var out []optionEntry
	add := func(rules map[string]config.Rule, in string, files []string) {
		if r, ok := rules[id]; ok {
			out = append(out, optionEntry{in, files, r.Level != config.Off, optionsHere(r)})
		}
	}
	add(c.Rules, "", nil)
	for i, o := range c.Overrides {
		add(o.Rules, s.Overrides[i].In, s.Overrides[i].Files)
	}
	return out
}

// sameEntries reports whether a rule has the same options in every file. Which files a
// glob matches is not looked at, as for config.Weakening.
func sameEntries(a, b []optionEntry) bool {
	sets := func(e optionEntry) bool { return e.on && e.options != nil }
	return !slices.ContainsFunc(a, sets) && !slices.ContainsFunc(b, sets) || reflect.DeepEqual(a, b)
}

// optionsHere returns the options of an entry with configDir resolved, nil without any.
func optionsHere(r config.Rule) map[string]any {
	if len(r.Options) == 0 {
		return nil
	}
	return withConfigDir(r)
}
