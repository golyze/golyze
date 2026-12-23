package migrate

import (
	"fmt"
	"maps"
	"regexp"
	"regexp/syntax"
	"slices"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/golyze/golyze/internal/linters"
	"github.com/golyze/golyze/internal/report"
)

// off is the level off, written without the quotes the encoder gives the
// string for YAML 1.1's sake.
type off struct{}

func (off) MarshalYAML() (any, error) {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "off"}, nil
}

// override is an entry of `overrides` that turns rules off.
type override struct {
	files []string
	ids   []string
}

func (o override) MarshalYAML() (any, error) {
	rules := map[string]any{}
	for _, id := range o.ids {
		rules[id] = off{}
	}
	return overrideEntry{o.files, rules}, nil
}

type overrideEntry struct {
	Files []string       `yaml:"files"`
	Rules map[string]any `yaml:"rules"`
}

// exclusions converts `linters.exclusions`.
type exclusions struct {
	// rules are the converted rules by ID; an exclusion for every file
	// changes them.
	rules map[string]any
	// configured are the rules before that, whose options decide the messages
	// that golangci-lint matches the texts with.
	configured map[string]any
	paths      *pathGlobs
	adjustment

	notes  []Note
	claims []claimIn
	// entry is the exclusion being converted, by index in entries, or -1.
	entry int

	ignores   []string
	overrides []override
	// ignored is what the options leave out in some files, and everywhere
	// what they leave out in all.
	ignored, everywhere []ignoredIn
}

// A claim is what an exclusion hides under golyze.yaml: with a rule and no
// value, all of the rule; with a value, what that value of the rule's option
// leaves out; without a rule, everything in its files.
type claim struct {
	entry       int // by index in entries
	rule, value string
}

// claimIn is a claim about the files the globs match, or without any about
// every file.
type claimIn struct {
	claim
	files []string
}

// claim records what the entry being converted hides, or reports false, with
// a note, when linting has shown that it hides too much.
func (e *exclusions) claim(name, rule, value string, files []string) bool {
	c := claim{e.entry, rule, value}
	more, undone := e.undo[c]
	switch {
	case !undone:
		e.claims = append(e.claims, claimIn{c, files})
	case rule == "":
		e.dropped("%s: its files are linted, because the globs for it also match %s", name, more)
	case value == "":
		e.dropped("%s: %s stays on, because turning it off would also hide %s", name, rule, more)
	default:
		e.dropped("%s: %s is not in %s of %s, because it would also hide %s", name, value, ignoreOptionOf(rule).name, rule, more)
	}
	return !undone
}

// claimed are the values that the entry being converted may hide.
func (e *exclusions) claimed(name, rule string, values, files []string) []string {
	return slices.DeleteFunc(slices.Clone(values), func(v string) bool { return !e.claim(name, rule, v, files) })
}

// dropped notes what was not converted.
func (e *exclusions) dropped(format string, args ...any) {
	e.notes = append(e.notes, Note{Text: fmt.Sprintf(format, args...), entry: e.entry})
}

// check notes what was converted, but is not the same or not confirmed.
func (e *exclusions) check(format string, args ...any) {
	e.notes = append(e.notes, Note{Text: fmt.Sprintf(format, args...), Converted: true, entry: e.entry})
}

// outside is why a path that has no globs hides nothing.
const outside = "is not below the directory of golyze.yaml, so golyze reports nothing there"

func (e *exclusions) convert(ex Exclusions) error {
	e.configured = maps.Clone(e.rules)
	if err := e.addPaths(ex); err != nil {
		return err
	}
	first := len(ex.Paths) + 1
	for i, r := range ex.Rules {
		e.entry = first + i
		if err := e.addRule(r); err != nil {
			return fmt.Errorf("%s: %w", r.name(), err)
		}
	}
	for i, p := range ex.Presets {
		e.entry = first + len(ex.Rules) + i
		if err := e.addPreset(p); err != nil {
			return err
		}
	}
	e.entry = -1
	return nil
}

func (e *exclusions) enabled(id string) bool {
	v, ok := e.rules[id]
	return ok && v != any(off{})
}

func (e *exclusions) addPaths(ex Exclusions) error {
	const paths, except = "linters.exclusions.paths", "linters.exclusions.paths-except"
	// Everything outside the paths-except is excluded, so without one of
	// them more would be.
	keep, all := []string{"**"}, true
	e.entry = len(ex.Paths)
	for _, p := range ex.PathsExcept {
		s, ok, err := e.paths.translate(p, true)
		if err != nil {
			return fmt.Errorf("%s: %w", except, err)
		}
		if !ok {
			e.dropped("%s: no glob is the same as %q, so none of the list was converted and every path is linted", except, p)
			all = false
			break
		}
		if s.unseen && len(s.globs) > 0 {
			e.check("%s: %q matches no Go file here, so nothing confirms its globs", except, p)
		}
		for _, g := range s.globs {
			keep = append(keep, "!"+g)
		}
	}
	if len(ex.PathsExcept) > 0 && all && e.claim(except, "", "", keep) {
		e.ignores = append(e.ignores, keep...)
	}
	// These follow the globs with "!", so the same glob again is no repetition.
	first := len(e.ignores)
	var never []string
	for i, p := range ex.Paths {
		e.entry = i
		s, ok, err := e.paths.translate(p, false)
		switch {
		case err != nil:
			return fmt.Errorf("%s: %w", paths, err)
		case !ok:
			e.dropped("%s: no glob is the same as %q; its files are linted", paths, p)
		case s.never:
			never = append(never, fmt.Sprintf("%q", p))
		case len(s.globs) == 0:
			e.dropped("%s: %q "+outside, paths, p)
		default:
			if s.unseen {
				e.check("%s: %q matches no Go file here, so nothing confirms its globs", paths, p)
			}
			if !e.claim(fmt.Sprintf("%s: %q", paths, p), "", "", s.globs) {
				continue
			}
			for _, g := range s.globs {
				if !slices.Contains(e.ignores[first:], g) {
					e.ignores = append(e.ignores, g)
				}
			}
		}
	}
	e.entry = -1
	if len(never) > 0 {
		e.dropped("%s: %s can match no Go file, because a path ends with the file's name; golangci-lint excludes nothing for them either", paths, strings.Join(never, ", "))
	}
	return nil
}

func (e *exclusions) addRule(r ExclusionRule) error {
	dropped := func(format string, args ...any) {
		e.dropped("%s: "+format, append([]any{r.name()}, args...)...)
	}
	if len(r.Linters) == 0 && r.Text == "" && r.Source == "" {
		dropped("golangci-lint takes no rule with only a path")
		return nil
	}
	var names []string
	for _, n := range r.Linters {
		switch c := linters.Canonical(n); {
		case c != n:
			dropped("golangci-lint reports the issues of %s as %s, so the rule hides none of them", n, c)
		case n == "typecheck":
			dropped("golyze always reports code that does not compile")
		default:
			names = append(names, n)
		}
	}
	if len(r.Linters) > 0 && len(names) == 0 {
		return nil
	}
	of := func(c *linters.Check) bool {
		// Its settings became golyze's rules about comments.
		nolintlint := c.Linter.Name == report.OwnLinter && slices.Contains(names, report.NolintLinter)
		return len(names) == 0 || slices.Contains(names, c.Linter.Name) || nolintlint
	}
	named, values, rest, partly := of, map[string]selection{}, false, map[string]bool{}
	tried := func(*linters.Check) bool { return false }
	if r.Text != "" {
		m, err := matchText(r.Text, of, func(id string) map[string]any { return optionsOf(e.configured[id]) }, e.names)
		if err != nil {
			return err
		}
		named, values, rest = func(c *linters.Check) bool { return of(c) && m.covers(c) }, m.values, m.rest
		partly = m.partly
		tried = func(c *linters.Check) bool { return m.tried[c.ID()] && !m.names(c) }
	}
	var ids, unsure []string
	runs, covered, left, some := false, false, false, false
	for _, l := range linters.All() {
		for _, c := range l.Checks {
			on := e.enabled(c.ID())
			_, option := values[c.ID()]
			switch {
			case !of(c):
			case named(c):
				covered = true
				if on {
					ids = append(ids, c.ID())
					if tried(c) {
						unsure = append(unsure, c.ID())
					}
				}
			case option:
				covered = true
				some = some || on
				left = left || on
				rest = rest || on && partly[c.ID()]
			default:
				left = left || on
				rest = rest || on && partly[c.ID()]
			}
			runs = runs || of(c) && on
		}
	}
	rest = rest && left
	switch {
	case !runs || covered && len(ids) == 0 && !some && !rest:
		dropped("no rule it names is still on, so it hides nothing more")
		return nil
	case r.Source != "":
		dropped("golyze cannot exclude by source text; the rules stay on")
		return nil
	case !covered:
		how := ""
		if strings.Contains(r.Text, "deprecated") || strings.Contains(r.Text, "SA1019") {
			how = "; ignore-symbols of staticcheck/SA1019 takes full names, such as google.golang.org/grpc.Dial"
		}
		dropped("the text neither matches every message of a rule nor names what an option can ignore; the rules stay on" + how)
		return nil
	case rest && some:
		dropped("only the part that names what an option can ignore, or matches every message of a rule, was converted; other messages it matches are still reported")
	case rest:
		dropped("golyze turns off only the rules whose every message the text matches; other messages it matches are still reported")
	}
	files, everywhere, ok, err := e.files(r, dropped)
	if err != nil || !ok {
		return err
	}
	in := files
	if everywhere {
		in = nil
	}
	ids = slices.DeleteFunc(ids, func(id string) bool { return !e.claim(r.name(), id, "", in) })
	for _, id := range unsure {
		if slices.Contains(ids, id) {
			e.check("%s: %s is off; %s", r.name(), id, onlyTried)
		}
	}
	for _, o := range ignoreOptions {
		s, ok := values[o.id]
		if !ok || !e.enabled(o.id) {
			continue
		}
		if s.values = e.claimed(r.name(), o.id, s.values, in); len(s.values) == 0 {
			continue
		}
		for _, n := range s.notes {
			e.check("%s: became %s of %s; %s", r.name(), o.name, o.id, n)
		}
		if everywhere {
			e.everywhere = append(e.everywhere, ignoredIn{e.entry, nil, o, s})
			if o.parts == nil {
				e.addTo(o.id, s.values)
			}
		} else {
			e.ignored = append(e.ignored, ignoredIn{e.entry, files, o, s})
		}
	}
	if !everywhere {
		if len(ids) > 0 {
			e.overrides = append(e.overrides, override{files, ids})
		}
		return nil
	}
	for _, id := range ids {
		// These report in go.mod, which a path for every Go file leaves out.
		if strings.HasPrefix(id, "gomoddirectives/") && !slices.Contains(files, "**") {
			continue
		}
		e.rules[id] = off{}
	}
	return nil
}

// files are the globs of the files a rule is about; everywhere means every
// file. Not ok means that the rule cannot be converted or hides nothing,
// which it has reported.
func (e *exclusions) files(r ExclusionRule, dropped func(string, ...any)) (files []string, everywhere, ok bool, err error) {
	const unconfirmed = "%s: no Go file here matches %q, so nothing confirms its globs"
	files, everywhere = []string{"**"}, true
	if r.Path != "" {
		s, ok, err := e.paths.translate(r.Path, false)
		if err != nil || !ok {
			if err == nil {
				dropped("no glob is the same as the path; the rules stay on")
			}
			return nil, false, false, err
		}
		if s.never {
			dropped("the path can match no Go file, because a path ends with the file's name; golangci-lint excludes nothing for it either")
			return nil, false, false, nil
		}
		if len(s.globs) == 0 {
			dropped("the path " + outside)
			return nil, false, false, nil
		}
		if s.unseen {
			e.check(unconfirmed, r.name(), r.Path)
		}
		files, everywhere = s.globs, s.everyGo
	}
	if r.PathExcept != "" {
		s, ok, err := e.paths.translate(r.PathExcept, true)
		if err != nil || !ok {
			if err == nil {
				dropped("no glob is the same as the path; the rules stay on")
			}
			return nil, false, false, err
		}
		if s.everyGo {
			dropped("path-except matches every Go file, so the rule hides nothing")
			return nil, false, false, nil
		}
		if len(s.globs) == 0 {
			return files, everywhere, true, nil
		}
		if s.unseen {
			e.check(unconfirmed, r.name(), r.PathExcept)
		}
		files, everywhere = slices.Clone(files), false
		for _, g := range s.globs {
			files = append(files, "!"+g)
		}
	}
	return files, everywhere, true, nil
}

// textMatch is what the text of an exclusion matches.
type textMatch struct {
	// whole match the start of the messages they match, whatever follows.
	whole []*regexp.Regexp
	all   map[string]bool // more rules it matches every message of
	tried map[string]bool // those of them for which only examples say so
	// values are what it matches of other rules, by rule ID.
	values map[string]selection
	// rest: it can match messages of the other checks given as well.
	rest bool
	// partly are rules of which it matches some messages that nothing can
	// leave out, by ID.
	partly map[string]bool
}

// covers says whether the text matches every message of a check, which takes
// one that names the check, matches anything, or matches all that the check
// can say.
func (m *textMatch) covers(c *linters.Check) bool {
	return m.all[c.ID()] || m.names(c)
}

func (m *textMatch) names(c *linters.Check) bool {
	return slices.ContainsFunc(m.whole, func(re *regexp.Regexp) bool { return re.MatchString(c.TextPrefix()) })
}

const onlyTried = "the text matches every example message golyze tried it on; a finding with an unusual name or word that it does not match is hidden too"

// matchText finds what an expression matches among the messages of the checks
// that of accepts, given the options of a rule and, by rule ID, the names that
// findings here are about.
func matchText(expr string, of func(*linters.Check) bool, options func(id string) map[string]any, names map[string][]string) (*textMatch, error) {
	parsed, err := syntax.Parse(expr, syntax.Perl)
	if err != nil {
		return nil, err
	}
	var checks []*linters.Check
	for _, l := range linters.All() {
		for _, c := range l.Checks {
			if of(c) {
				checks = append(checks, c)
			}
		}
	}
	m := &textMatch{all: map[string]bool{}, values: map[string]selection{}, partly: map[string]bool{}, tried: map[string]bool{}}
	list, ok := alternatives(parsed.Simplify())
	if !ok {
		m.rest = true
		list = []alternative{{src: expr}}
	}
	for _, alt := range list {
		alt.whole = expr
		re, err := syntax.Parse(alt.src, syntax.Perl)
		if err != nil {
			return nil, err
		}
		named := false
		if whole := everyContinuation(re); whole != nil {
			m.whole = append(m.whole, whole)
			for _, c := range checks {
				if whole.MatchString(c.TextPrefix()) {
					named = true
					// A word, such as exported, is in other messages too.
					m.rest = m.rest || commonWord().MatchString(whole.FindString(c.TextPrefix()))
				}
			}
		}
		if !named && ok {
			named = m.addOptions(alt, checks, options, names)
		}
		m.rest = m.rest || !named
	}
	maps.DeleteFunc(m.values, func(id string, _ selection) bool {
		return slices.ContainsFunc(checks, func(c *linters.Check) bool { return c.ID() == id && m.covers(c) })
	})
	return m, nil
}

// appendNew appends the elements that list does not hold yet.
func appendNew(list, more []string) []string {
	for _, s := range more {
		if !slices.Contains(list, s) {
			list = append(list, s)
		}
	}
	return list
}

// addOptions adds what an alternative matches that options can ignore, and
// reports false when it finds nothing.
func (m *textMatch) addOptions(alt alternative, checks []*linters.Check, options func(id string) map[string]any, names map[string][]string) bool {
	found := false
	for _, o := range ignoreOptions {
		if !slices.ContainsFunc(checks, func(c *linters.Check) bool { return c.ID() == o.id }) {
			continue
		}
		about := func(mark string) bool { return strings.Contains(alt.text, mark) }
		if len(checks) > 1 && !slices.ContainsFunc(o.marks, about) {
			continue
		}
		alt.seen = names[o.id]
		s := o.selects(alt, options(o.id))
		m.partly[o.id] = m.partly[o.id] || s.partly
		switch {
		case s.all:
			m.tried[o.id] = s.tried && (m.tried[o.id] || !m.all[o.id])
			m.all[o.id] = true
		case len(s.values) > 0:
			if s.tried {
				s.note(onlyTried)
			}
			v := m.values[o.id]
			v.values, v.notes, v.parts = appendNew(v.values, s.values), appendNew(v.notes, s.notes), appendNew(v.parts, s.parts)
			m.values[o.id] = v
		default:
			continue
		}
		found = true
	}
	return found
}

var commonWord = lazyRegexp(`^[a-z]+$`)

// everyContinuation returns an expression that, if it matches the start of a
// text, means that re matches the text whatever follows, or nil when re looks
// at how the text ends.
func everyContinuation(re *syntax.Regexp) *regexp.Regexp {
	if hasOp(re, syntax.OpEndText, syntax.OpEndLine, syntax.OpNoWordBoundary) {
		return nil
	}
	// Something always follows, so a last . or .+ needs nothing.
	last := re
	for last.Op == syntax.OpConcat || last.Op == syntax.OpCapture {
		last = last.Sub[len(last.Sub)-1]
	}
	any := func(re *syntax.Regexp) bool { return re.Op == syntax.OpAnyChar || re.Op == syntax.OpAnyCharNotNL }
	if any(last) || last.Op == syntax.OpPlus && any(last.Sub[0]) {
		*last = syntax.Regexp{Op: syntax.OpEmptyMatch}
	}
	return regexp.MustCompile(re.String())
}

func hasOp(re *syntax.Regexp, ops ...syntax.Op) bool {
	return slices.Contains(ops, re.Op) || slices.ContainsFunc(re.Sub, func(sub *syntax.Regexp) bool { return hasOp(sub, ops...) })
}

// presetChange is a rule that a golangci-lint exclusion preset hides.
type presetChange struct {
	id string
	// more is what turning the rule off hides and the preset does not.
	more string
}

// presetChanges are golangci-lint's exclusion presets, without the options
// addPreset sets.
var presetChanges = map[string][]presetChange{
	"comments": {
		{id: "staticcheck/ST1000"}, {id: "staticcheck/ST1020"}, {id: "staticcheck/ST1021"}, {id: "staticcheck/ST1022"},
		{id: "revive/package-comments", more: "a package comment detached from its package clause"},
	},
	"std-error-handling": nil,
	"common-false-positives": {
		{id: "gosec/G103"},
		{id: "gosec/G204", more: "a subprocess launched with tainted input or arguments"},
		{id: "gosec/G304"},
	},
	"legacy": {
		{id: "govet/stdmethods"},
		{id: "govet/unsafeptr", more: "a misuse of reflect.SliceHeader or reflect.StringHeader"},
		{id: "staticcheck/SA4011"}, {id: "gosec/G104"}, {id: "gosec/G301"}, {id: "gosec/G302"}, {id: "gosec/G307"},
	},
}

func (e *exclusions) addPreset(name string) error {
	changes, ok := presetChanges[name]
	if !ok {
		return fmt.Errorf("linters.exclusions.presets: unknown preset %q", name)
	}
	const presets = "linters.exclusions.presets: "
	for _, c := range changes {
		if !e.enabled(c.id) || otherMode(c.id, e.options(c.id)) || !e.claim(presets+name, c.id, "", nil) {
			continue
		}
		e.rules[c.id] = off{}
		if c.more != "" {
			e.check(presets+"%s: %s is off, which also hides %s", name, c.id, c.more)
		}
	}
	switch name {
	case "comments":
		const id = "revive/exported"
		if !e.enabled(id) {
			break
		}
		if values := e.claimed(presets+name, id, reviveNoComments, nil); len(values) > 0 {
			e.addTo(id, values)
			e.check(presets+"%s: %s no longer checks comments, which also hides several exported names in one declaration", name, id)
		}
	case "std-error-handling":
		e.addErrorHandling(presets + name)
	}
	return nil
}

// addErrorHandling converts the preset std-error-handling.
func (e *exclusions) addErrorHandling(name string) {
	const id = "errcheck/unchecked-error"
	if !e.enabled(id) {
		return
	}
	values, listed := stdErrorHandling(), "functions of the standard library"
	if len(e.names[id]) > 0 {
		values, listed = appendNew(values, handledByName(e.names[id])), listed+" and of this code"
	}
	named := len(values)
	values = appendNew(values, e.handled)
	// The others are methods on os.Stdout and os.Stderr, which the option
	// cannot tell from the same method on another file.
	others := slices.Clone(values[named:])
	e.addTo(id, e.claimed(name, id, values, nil))
	e.check("%s: errcheck's exclude-functions lists the %s; Close, Flush and the like of other packages, and other methods called on os.Stdout and os.Stderr, are still reported", name, listed)
	for _, f := range others {
		if _, undone := e.undo[claim{e.entry, id, f}]; !undone {
			e.check("%s: errcheck's exclude-functions has %s, because every finding about it here is hidden; it leaves out calls on other values too", name, f)
		}
	}
}

// otherMode reports whether the rule is one of gosec's about file modes and
// expects another mode than the one in the messages the legacy preset
// excludes. gosec reads a configured mode only from a string.
func otherMode(id string, opts map[string]any) bool {
	modes, ok := map[string]struct{ def, excluded int64 }{
		"gosec/G301": {0o750, 0o750},
		"gosec/G302": {0o600, 0o600},
		"gosec/G307": {0o666, 0o600},
	}[id]
	if !ok {
		return false
	}
	mode := modes.def
	config, _ := opts["config"].(map[string]any)
	for k, v := range config {
		if s, ok := v.(string); ok && strings.EqualFold("gosec/"+k, id) {
			if m, err := strconv.ParseInt(s, 0, 64); err == nil {
				mode = m
			}
		}
	}
	return mode != modes.excluded
}

func (e *exclusions) options(id string) map[string]any { return optionsOf(e.rules[id]) }

func optionsOf(rule any) map[string]any {
	v, _ := rule.(map[string]any)
	opts, _ := v["options"].(map[string]any)
	return opts
}

// addTo adds values to the option of a rule that is on.
func (e *exclusions) addTo(id string, values []string) bool {
	if !e.enabled(id) {
		return false
	}
	e.rules[id] = e.withValues(ignoreOptionOf(id), values)
	return true
}

// withValues is the entry of a rule with values added to its option.
func (e *exclusions) withValues(o ignoreOption, values []string) any {
	// The checks of a linter can share one map of options.
	opts := maps.Clone(e.options(o.id))
	if opts == nil {
		opts = map[string]any{}
	}
	if o.add != nil {
		if !o.add(opts, values) {
			return off{}
		}
	} else {
		opts[o.name] = withoutRepeats(opts[o.name], values)
	}
	return map[string]any{"level": "error", "options": opts}
}

func withoutRepeats(list any, values []string) []any {
	var out []any
	switch v := list.(type) {
	case []any:
		out = slices.Clone(v)
	case string:
		out = []any{v}
	}
	for _, v := range values {
		if !slices.Contains(out, any(v)) {
			out = append(out, v)
		}
	}
	return out
}

// ignoredIn is what an exclusion makes an option ignore, in the files or, if
// there are none, everywhere.
type ignoredIn struct {
	entry  int // by index in entries
	files  []string
	option ignoreOption
	selection
}

// matchedParts drops the values that also leave out findings no text around the
// files matches, and reports them.
func (e *exclusions) matchedParts(files []string, o ignoreOption, values []string, around []ignoredIn) []string {
	if o.parts == nil {
		return values
	}
	var matched []string
	for _, x := range around {
		matched = append(matched, x.parts...)
	}
	in := ""
	if len(files) > 0 {
		in = fmt.Sprintf(" for %q", files)
	}
	return slices.DeleteFunc(slices.Clone(values), func(v string) bool {
		found := func(part string) bool { return slices.Contains(matched, partOf(v, part)) }
		count, rest := o.parts(v)
		more, rest := slices.DeleteFunc(count, found), slices.DeleteFunc(rest, found)
		// The note belongs to every exclusion that gave the value here.
		defer func(entry int) { e.entry = entry }(e.entry)
		for _, x := range around {
			if !slices.Equal(x.files, files) || !slices.Contains(x.values, v) {
				continue
			}
			e.entry = x.entry
			if len(more) > 0 {
				e.claims = slices.DeleteFunc(e.claims, func(c claimIn) bool { return c.claim == claim{x.entry, o.id, v} })
				e.dropped("linters.exclusions.rules: the texts for %s%s: %s in its %s would also leave out what no text matches: %s; it is not set, so what they match is still reported", o.id, in, v, o.name, strings.Join(more, ", "))
			} else if len(rest) > 0 {
				e.check("linters.exclusions.rules: the texts for %s%s became %s in its %s, which also leaves out %s", o.id, in, v, o.name, strings.Join(rest, ", "))
			}
		}
		return len(more) > 0
	})
}

// ignoredByFiles returns the overrides that set options. Of the overrides
// that match a file, only the last one decides, so files that are part of
// others come later and repeat what those ignore.
func (e *exclusions) ignoredByFiles() []overrideEntry {
	var in []ignoredIn
	for _, x := range e.ignored {
		off := func(o override) bool { return slices.Contains(o.ids, x.option.id) && within(x.files, o.files) }
		if e.enabled(x.option.id) && !slices.ContainsFunc(e.overrides, off) {
			in = append(in, x)
		}
	}
	var blocks [][]string
	for _, x := range in {
		if !slices.ContainsFunc(blocks, func(files []string) bool { return slices.Equal(files, x.files) }) {
			blocks = append(blocks, x.files)
		}
	}
	around := func(files []string) (n int) {
		for _, b := range blocks {
			if within(files, b) {
				n++
			}
		}
		return n
	}
	slices.SortStableFunc(blocks, func(a, b []string) int { return around(a) - around(b) })
	everywhere := func(o ignoreOption) (of []ignoredIn, values []string) {
		for _, x := range e.everywhere {
			if x.option.id == o.id {
				of, values = append(of, x), appendNew(values, x.values)
			}
		}
		return of, values
	}
	for _, o := range ignoreOptions {
		if o.parts != nil {
			of, values := everywhere(o)
			if values = e.matchedParts(nil, o, values, of); len(values) > 0 {
				e.addTo(o.id, values)
			}
		}
	}
	var out []overrideEntry
	for i, files := range blocks {
		rules := map[string]any{}
		for _, o := range ignoreOptions {
			var values []string
			here := false
			around, _ := everywhere(o)
			for _, x := range in {
				if x.option.id == o.id && within(files, x.files) {
					values = appendNew(values, x.values)
					around = append(around, x)
					here = here || slices.Equal(files, x.files)
				}
			}
			if !here {
				continue
			}
			if values = e.matchedParts(files, o, values, around); len(values) == 0 {
				continue
			}
			rules[o.id] = e.withValues(o, values)
			for _, other := range blocks[:i] {
				set := func(x ignoredIn) bool { return x.option.id == o.id && slices.Equal(x.files, other) }
				if slices.ContainsFunc(in, set) && !within(files, other) && e.paths.overlap(files, other) {
					e.check("linters.exclusions.rules: files that both %q and %q match follow the latter, so %s of %s lacks there what the former ignores", other, files, o.name, o.id)
				}
			}
		}
		if len(rules) > 0 {
			out = append(out, overrideEntry{files, rules})
		}
	}
	return out
}

// merged returns the overrides with one entry for the same files and one for
// the same rules, without rules that are off everywhere.
func (e *exclusions) merged() []override {
	var byFiles, out []override
	for _, o := range e.overrides {
		o.ids = slices.DeleteFunc(slices.Clone(o.ids), func(id string) bool { return !e.enabled(id) })
		if len(o.ids) == 0 {
			continue
		}
		i := slices.IndexFunc(byFiles, func(b override) bool { return slices.Equal(b.files, o.files) })
		if i < 0 {
			byFiles = append(byFiles, o)
			continue
		}
		byFiles[i].ids = append(byFiles[i].ids, o.ids...)
	}
	negated := func(o override) bool {
		return slices.ContainsFunc(o.files, func(g string) bool { return g[0] == '!' })
	}
	for _, o := range byFiles {
		slices.Sort(o.ids)
		o.ids = slices.Compact(o.ids)
		// A glob with "!" would take files out of the other entry as well.
		i := slices.IndexFunc(out, func(b override) bool {
			return slices.Equal(b.ids, o.ids) && !negated(b) && !negated(o)
		})
		if i < 0 {
			out = append(out, o)
			continue
		}
		for _, g := range o.files {
			if !slices.Contains(out[i].files, g) {
				out[i].files = append(slices.Clip(out[i].files), g)
			}
		}
	}
	return out
}

// reviveNoComments are the arguments of revive's exported rule that leave its
// other check, of names that repeat the package's.
var reviveNoComments = []string{
	"disableChecksOnConstants", "disableChecksOnFunctions", "disableChecksOnMethods", "disableChecksOnTypes", "disableChecksOnVariables",
}
