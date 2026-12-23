package upstream

import (
	"cmp"
	"fmt"
	"maps"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"golang.org/x/mod/modfile"
	"golang.org/x/mod/semver"
)

// OptionModules lists the modules that the linters' records name, at the
// versions in go.mod. A module that golyze only copies from is not there, and
// goes by its latest copy.
func (r *Records) OptionModules(root string) ([]Module, error) {
	required, err := Required(root)
	if err != nil {
		return nil, err
	}
	copied := r.copied()
	var out []Module
	var missing []string
	for _, m := range slices.Sorted(maps.Keys(r.modules())) {
		version := cmp.Or(required[m], copied[m])
		if version == "" {
			missing = append(missing, m)
			continue
		}
		out = append(out, Module{Module: m, Version: version})
	}
	if len(missing) > 0 {
		return nil, fmt.Errorf("%s names modules that go.mod does not require and %s has no copy of: %s", LintersFile, CopiesFile, strings.Join(missing, ", "))
	}
	return out, nil
}

// copied returns the latest version that a copy was taken from, by module.
func (r *Records) copied() map[string]string {
	out := map[string]string{}
	for _, c := range r.Copies {
		if now := out[c.Module.Module]; now == "" || semver.Compare(c.Version, now) > 0 {
			out[c.Module.Module] = c.Version
		}
	}
	return out
}

// Names reports whether the record of a linter names the module.
func (r *Records) Names(m string) bool { return r.modules()[m] }

// Required returns the versions in go.mod of the repository at root, by module.
func Required(root string) (map[string]string, error) {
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
	return out, nil
}

// CheckOptions compares the options, flags and rules of the modules, by module
// path, with golyze's and with the records.
func (r *Records) CheckOptions(code Code, modules map[string]map[Item]string) []string {
	var p problems
	for _, m := range slices.Sorted(maps.Keys(r.Options)) {
		if modules[m] == nil {
			p.add("%s: no linter in %s names the module %s: remove it", OptionsFile, LintersFile, m)
		}
	}
	for _, m := range slices.Sorted(maps.Keys(modules)) {
		r.checkModule(&p, code, m, modules[m])
	}
	return p
}

// CheckUnreviewed fails when the number of unreviewed items is not
// MaxUnreviewed, so that it only goes down.
func (r *Records) CheckUnreviewed() []string {
	limit, n := r.MaxUnreviewed, 0
	for _, o := range r.Options {
		n += len(o.Unreviewed)
	}
	var p problems
	switch {
	case n > limit:
		p.add("%s has %d items under unreviewed, and %d are allowed: that list is for what was there when the records began. Offer the new ones, or move them to not-offered with the reason", OptionsFile, n, limit)
	case n < limit:
		p.add("%s has %d items under unreviewed: lower max-unreviewed there from %d to %d, so that the number cannot grow again", OptionsFile, n, limit, n)
	}
	return p
}

// offers is what golyze has of a module.
type offers struct {
	// rules and settings are the names, simplified, under which a rule and any
	// other item count as offered. An option that not every rule of a linter has
	// is there with its rule only: go-critic's flag enable is not the option
	// enable of its rule ruleguard. A setting that golangci-lint fixes is there
	// too, because linters.yaml explains it.
	rules, settings map[string]bool
	// own are golyze's names of its options and rules.
	own map[string]bool
	// wanted are the options and rules that need an item upstream.
	wanted map[string][]wanted
}

// wanted is an option or rule of golyze that needs an item upstream.
type wanted struct {
	rule  bool     // whether the item can be a rule
	names []string // the names, simplified, that it can have
}

func (r *Records) offers(code Code, m string) offers {
	o := offers{rules: map[string]bool{}, settings: map[string]bool{}, own: map[string]bool{}, wanted: map[string][]wanted{}}
	for name, l := range r.Linters {
		c, ok := code.Linters[name]
		if !ok || !slices.Contains(l.Modules, m) {
			continue
		}
		o.rules[simplify(name)] = true
		for _, a := range c.Analyzers {
			o.rules[simplify(a)] = true
		}
		// wide are the names of a setting of the whole linter, whose flag goes with
		// the analyzer when the module has several.
		wide := func(setting string) []string {
			names := []string{simplify(setting)}
			for _, a := range c.Analyzers {
				names = append(names, simplify(a+setting))
			}
			return names
		}
		for setting := range l.GolangciLint.Fixed {
			for _, n := range wide(setting) {
				o.settings[n] = true
			}
		}
		for _, rule := range c.Rules {
			// A setting with the name of a rule turns the rule on.
			n := simplify(rule.Name)
			o.rules[n], o.settings[n], o.own[rule.Name] = true, true, true
			if len(c.Rules) > 1 { // golyze made up the name of an only rule
				o.wanted[rule.Name] = append(o.wanted[rule.Name], wanted{rule: true, names: []string{n}})
			}
			for _, option := range rule.Options {
				names := []string{simplify(rule.Name + option)}
				if !slices.ContainsFunc(c.Rules, func(other RuleCode) bool { return !slices.Contains(other.Options, option) }) {
					names = append(names, wide(option)...)
				}
				for _, n := range names {
					o.settings[n] = true
				}
				o.own[option] = true
				o.wanted[option] = append(o.wanted[option], wanted{names: names})
			}
		}
	}
	return o
}

func (r *Records) checkModule(p *problems, code Code, m string, items map[Item]string) {
	rec := r.Options[m]
	golyze := r.offers(code, m)
	at := fmt.Sprintf("%s: modules.%s", OptionsFile, m)
	sorted := slices.Sorted(maps.Keys(items))

	// recorded is the field that holds each item.
	recorded := map[Item]string{}
	record := func(field string, pattern Item) {
		matched := false
		for _, item := range sorted {
			if !pattern.matches(item) {
				continue
			}
			matched = true
			switch other := recorded[item]; {
			case other != "":
				p.add("%s: %s is in %s and in %s: remove one", at, item, other, field)
			case golyze.has(item) != "" && pattern == item:
				p.add("%s: golyze has %s, as %s: remove it from %s", at, item, golyze.has(item), field)
			}
			recorded[item] = field
		}
		if !matched {
			p.add("%s: the module has no %s: remove it from %s", at, pattern, field)
		}
	}
	found := map[string]bool{}
	for _, item := range slices.Sorted(maps.Keys(rec.OfferedAs)) {
		record("offered-as", item)
		as := rec.OfferedAs[item]
		if !golyze.own[as] {
			p.add("%s: offered-as.%s: golyze has no option or rule %q for the module: correct it, or move the item to not-offered with the reason", at, item, as)
		}
		found[as] = true
	}
	for i, d := range rec.NotOffered {
		if d.Reason == "" || len(d.Items) == 0 {
			p.add("%s: not-offered[%d] has no reason or no items: add them", at, i)
		}
		for _, item := range d.Items {
			record("not-offered", item)
		}
	}
	for _, item := range rec.Unreviewed {
		record("unreviewed", item)
	}

	rules, settings := map[string]bool{}, map[string]bool{}
	for _, item := range sorted {
		if item.kind() == "rule" {
			rules[item.simple()] = true
		} else {
			settings[item.simple()] = true
		}
		if recorded[item] == "" && golyze.has(item) == "" {
			p.add("%s has %s (%s), and golyze has no option or rule of that name for the whole linter: offer it, or add it to modules.%s in %s: to offered-as with golyze's name for it, or to not-offered with the reason",
				m, item, items[item], m, OptionsFile)
		}
	}

	for _, name := range slices.Sorted(maps.Keys(golyze.wanted)) {
		missing := !found[name] && slices.ContainsFunc(golyze.wanted[name], func(w wanted) bool {
			return !slices.ContainsFunc(w.names, func(n string) bool { return settings[n] || w.rule && rules[n] })
		})
		switch where, ok := rec.NotFound[name]; {
		case missing && !ok:
			p.add("golyze's %s stands for nothing that was found in %s: add it to modules.%s in %s: to offered-as, by the name it has there, or to not-found, with where the module has it", name, m, m, OptionsFile)
		case ok && where == "":
			p.add("%s: not-found.%s does not say where the module has it", at, name)
		case ok && !missing:
			p.add("%s: not-found.%s has a counterpart in the module: remove it", at, name)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(rec.NotFound)) {
		if golyze.wanted[name] == nil {
			p.add("%s: golyze has no option or rule %s for the module: remove it from not-found", at, name)
		}
	}
	for _, dir := range slices.Sorted(maps.Keys(rec.LeaveOut)) {
		if rec.LeaveOut[dir] == "" {
			p.add("%s: leave-out.%s does not say why", at, dir)
		}
	}
}

// has returns the name that golyze offers the item under, or "".
func (o offers) has(item Item) string {
	names, name := o.settings, item.simple()
	if item.kind() == "rule" {
		names = o.rules
	}
	if names[name] {
		return name
	}
	return ""
}

// simple is the name, simplified, that golyze would give the item. A field goes
// without its struct: MaxLenLength of a struct with the options of several
// rules is the option length of the rule max-len.
func (i Item) simple() string {
	name := i.name()
	if i.kind() == "option" {
		if _, field, ok := strings.Cut(name, "."); ok {
			name = field
		} else {
			name = strings.TrimPrefix(strings.TrimPrefix(name, "With"), "Option")
		}
	}
	return simplify(name)
}

// matches reports whether i, which can end in *, stands for item.
func (i Item) matches(item Item) bool {
	if prefix, ok := strings.CutSuffix(string(i), "*"); ok {
		return strings.HasPrefix(string(item), prefix)
	}
	return i == item
}

var notAlphanumeric = regexp.MustCompile(`[^a-z0-9]+`)

// simplify makes max-len, maxLen and MaxLen the same.
func simplify(name string) string {
	return notAlphanumeric.ReplaceAllString(strings.ToLower(name), "")
}

// CheckScopes reports the directories and files in within and leave-out that a
// module does not have.
func (r *Records) CheckScopes(sources map[string]Source) []string {
	var p problems
	for _, m := range slices.Sorted(maps.Keys(r.Options)) {
		src, ok := sources[m]
		if !ok {
			continue // CheckOptions says so
		}
		scope := r.Options[m].Scope()
		for _, name := range slices.Concat(scope.Within, scope.LeaveOut) {
			if _, err := os.Stat(filepath.Join(src.Dir, filepath.FromSlash(name))); err != nil || path.Clean(name) != name {
				p.add("%s: modules.%s: the module has no %s: correct within or leave-out", OptionsFile, m, name)
			}
		}
	}
	return p
}
