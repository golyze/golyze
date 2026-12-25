// Package gone has the rules, options and presets that golyze had once, under names
// that it does not know any more, and what became of them. `golyze run` says it in
// its errors, and `golyze migrate` rewrites the files that have such a name.
package gone

import (
	"regexp"
	"slices"
	"strings"
)

// Fate is what became of a name.
type Fate struct {
	// Now is the new name, or "" when golyze has nothing in its place.
	Now string
	// Instead tells whoever used something that was removed what to do.
	Instead string
}

// Names has what is gone by its old name. The new name is one that golyze has: when
// it is renamed again, every entry that leads to it changes.
type Names struct {
	// Linters stands for every rule of a linter, which keeps its name after the
	// slash, and for the presets golyze:<linter> and golyze:<linter>/all. Of a
	// linter that was removed, Rules has the rules.
	Linters map[string]Fate
	// Rules has rules by their ID.
	Rules map[string]Fate
	// Options has the options of a rule, which goes by the ID that it has now.
	Options map[string]map[string]Fate
}

// All is what golyze goes by. TestEverythingThatWas fails when a name disappears
// without an entry here.
var All = Names{
	Linters: map[string]Fate{
		"gosimple":   {Now: "staticcheck"},
		"nolintlint": {Instead: noNolint},
		"stylecheck": {Now: "staticcheck"},
		"vet":        {Now: "govet"},
		"vetshadow":  {Now: "govet"},
	},
	Rules: map[string]Fate{
		"nolintlint/directive": {Instead: noNolint},
	},
	Options: map[string]map[string]Fate{
		"unqueryvet/select-star": {
			"custom-rules": {Instead: "unqueryvet's analyzer never applied it, so write a pattern rule instead"},
		},
	},
}

const noNolint = "use golyze/unused-suppression and golyze/suppression-reason for the comments of golyze"

// Rule tells what became of a rule. The new name of a renamed linter can be that of a
// rule that never was.
func Rule(id string) (Fate, bool) {
	if f, ok := All.Rules[id]; ok {
		return f, true
	}
	linter, check, _ := strings.Cut(id, "/")
	if f := All.Linters[linter]; f.Now != "" && check != "" {
		id = f.Now + "/" + check
		if f, ok := All.Rules[id]; ok {
			return f, true // the rule changed after its linter
		}
		return Fate{Now: id}, true
	}
	return Fate{}, false
}

// Option tells what became of an option of a rule that golyze has.
func Option(rule, name string) (Fate, bool) {
	f, ok := All.Options[rule][name]
	return f, ok
}

const presetPrefix = "golyze:"

// Preset tells what became of a preset.
func Preset(name string) (Fate, bool) {
	rest, ok := strings.CutPrefix(name, presetPrefix)
	linter, all := strings.CutSuffix(rest, "/all")
	f, known := All.Linters[linter]
	if !ok || !known {
		return Fate{}, false
	}
	if f.Now != "" {
		f.Now = presetPrefix + f.Now
		if all {
			f.Now += "/all"
		}
	}
	return f, true
}

// Became reports whether a rule that golyze had as id got the ID to, also when it has
// another one since or is removed.
func Became(id, to string) bool {
	was, ok := Rule(id)
	if f, again := Rule(to); again {
		to = f.Now
	}
	return ok && was.Now == to
}

// Pattern matches in every text that names something of the table, and in few others.
func Pattern() *regexp.Regexp {
	var names []string
	for linter := range All.Linters {
		names = append(names, regexp.QuoteMeta(linter)+"/", presetPrefix+regexp.QuoteMeta(linter))
	}
	for id := range All.Rules {
		names = append(names, regexp.QuoteMeta(id))
	}
	for _, options := range All.Options {
		for name := range options {
			names = append(names, regexp.QuoteMeta(name))
		}
	}
	slices.Sort(names)
	return regexp.MustCompile(`(?:^|[^\w-])(?:` + strings.Join(names, "|") + `)`)
}

// Error says what became of something that golyze.yaml or a comment names.
func (f Fate) Error() string {
	what := "it is " + f.Now + " now"
	if f.Now == "" {
		what = "it was removed; " + f.Instead
	}
	return what + "; run golyze migrate, which updates golyze.yaml and the comments"
}
