package migrate

import (
	"fmt"
	"maps"
	"regexp"
	"regexp/syntax"
	"slices"
	"strings"

	"github.com/golyze/golyze/internal/linters"
)

// An alternative is one of the ways a regular expression over messages can
// match.
type alternative struct {
	src string // as a regular expression
	// text is what the expression spells out: a . as itself, since most mean
	// the character, and gap for whatever has no single text.
	text string
}

const gap = "\x00"

func (a alternative) regexp() *regexp.Regexp { return regexp.MustCompile(a.src) }

// alternatives lists the alternatives of an expression, and reports false
// when there are more than maxGlobs.
func alternatives(re *syntax.Regexp) ([]alternative, bool) {
	opaque := func(text string) ([]alternative, bool) { return []alternative{{re.String(), text}}, true }
	switch re.Op {
	case syntax.OpNoMatch:
		return nil, true
	case syntax.OpLiteral:
		s := string(re.Rune)
		if re.Flags&syntax.FoldCase != 0 && strings.ToLower(s) != strings.ToUpper(s) {
			return opaque(gap)
		}
		return []alternative{{regexp.QuoteMeta(s), s}}, true
	case syntax.OpEmptyMatch, syntax.OpBeginText, syntax.OpBeginLine, syntax.OpEndText, syntax.OpEndLine, syntax.OpWordBoundary:
		return opaque("")
	case syntax.OpAnyChar, syntax.OpAnyCharNotNL:
		return opaque(".")
	case syntax.OpCharClass:
		var out []alternative
		for i := 0; i < len(re.Rune); i += 2 {
			for r := re.Rune[i]; r <= re.Rune[i+1]; r++ {
				if len(out) == 8 {
					return opaque(gap)
				}
				out = append(out, alternative{regexp.QuoteMeta(string(r)), string(r)})
			}
		}
		return out, true
	case syntax.OpCapture:
		return alternatives(re.Sub[0])
	case syntax.OpQuest:
		out, ok := alternatives(re.Sub[0])
		return append([]alternative{{}}, out...), ok
	case syntax.OpAlternate:
		var out []alternative
		for _, sub := range re.Sub {
			alts, ok := alternatives(sub)
			if !ok {
				return nil, false
			}
			out = append(out, alts...)
		}
		return out, len(out) <= maxGlobs
	case syntax.OpConcat:
		out := []alternative{{}}
		for _, sub := range re.Sub {
			alts, ok := alternatives(sub)
			if !ok || len(out)*len(alts) > maxGlobs {
				return nil, false
			}
			var next []alternative
			for _, head := range out {
				for _, tail := range alts {
					next = append(next, alternative{head.src + tail.src, head.text + tail.text})
				}
			}
			out = next
		}
		return out, true
	}
	return opaque(gap)
}

// A selection is what an alternative matches among the messages of a rule.
type selection struct {
	all    bool     // every message
	values []string // or those about these, as entries of the rule's option
	// notes say how the entries differ from the text.
	notes []string
}

func (s *selection) note(format string, args ...any) {
	s.notes = append(s.notes, fmt.Sprintf(format, args...))
}

// An ignoreOption is an option of a rule that lists what not to report.
type ignoreOption struct {
	id, name string
	// marks are the texts by which an alternative is known to be about the
	// rule, when the exclusion names other rules as well.
	marks   []string
	selects func(alternative) selection
}

var ignoreOptions = []ignoreOption{
	{"gosec/G115", "ignore-conversions", []string{"G115", "integer overflow"}, selectConversions},
	{"govet/shadow", "ignore-names", []string{"declaration of", "shadows declaration"}, selectNames},
	{"noctx/missing-context", "ignore-functions", []string{"must not be called"}, selectFunctions},
	{"staticcheck/SA1019", "ignore-symbols", []string{"SA1019", "deprecated"}, selectSymbols},
}

// selectAmong selects among all the messages a rule has, by entry.
func selectAmong(re *regexp.Regexp, messages map[string][]string) selection {
	var s selection
	s.all = true
	for _, entry := range slices.Sorted(maps.Keys(messages)) {
		var other []string // messages of the entry that the text does not match
		for _, msg := range messages[entry] {
			if !re.MatchString(msg) {
				other = append(other, msg)
			}
		}
		s.all = s.all && len(other) == 0
		if len(other) == len(messages[entry]) {
			continue
		}
		s.values = append(s.values, entry)
		if len(other) > 0 {
			s.note("%s also covers what the text does not match: %s", entry, strings.Join(other, ", "))
		}
	}
	return s
}

func selectConversions(a alternative) selection {
	return selectAmong(a.regexp(), linters.ConversionMessages())
}

// calledFunction finds the function in a message of noctx.
var calledFunction = regexp.MustCompile(`(\w[\w./]*\.\w+|\(\*?\w[\w./]*\.\w+\)\.\w+) must not be called`)

func selectFunctions(a alternative) selection {
	messages := map[string][]string{}
	for name, msg := range linters.NoctxMessages() {
		messages[name] = []string{msg}
	}
	s := selectAmong(a.regexp(), messages)
	if m := calledFunction.FindStringSubmatch(a.text); len(s.values) == 0 && m != nil && a.regexp().MatchString(m[0]+". use") {
		s.values = []string{m[1]}
		s.note("the rule reports no call of %s, so nothing confirms it", m[1])
	}
	return s
}

// probeNames are names that a text about every shadowed variable matches: those
// of one and two letters, since [^e] leaves out only names with an e, and the
// ones that a text is likely to leave out.
var probeNames = func() []string {
	const letters = "_abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ"
	names := []string{"err", "ctx", "cfg", "req", "res", "log", "buf", "a1", "zqZq_9" + strings.Repeat("zq", 20)}
	for _, a := range letters {
		names = append(names, string(a))
		for _, b := range letters {
			names = append(names, string(a)+string(b))
		}
	}
	return names
}()

var identifier = regexp.MustCompile(`^[\pL_][\pL_\pN]*$`)

func selectNames(a alternative) selection {
	re := a.regexp()
	says := func(name string, line int) bool {
		return re.MatchString(fmt.Sprintf("shadow: declaration of %q shadows declaration at line %d", name, line))
	}
	always := func(name string) bool { return says(name, 7) && says(name, 1289) }
	var s selection
	if !slices.ContainsFunc(probeNames, func(name string) bool { return !always(name) }) {
		s.all = true
		return s
	}
	// What stands where the message has the name; the quotes can be dots.
	name := a.text
	if _, after, ok := strings.Cut(name, "declaration of "); ok {
		name = after
	}
	name, _, _ = strings.Cut(name, " shadows")
	name = strings.Trim(name, `".`+gap)
	if !identifier.MatchString(name) || !always(name) {
		return s
	}
	s.values = []string{name}
	longer := []string{name + "q", name + "Q", name + "1", name + "_", "q" + name, "Q" + name, "_" + name}
	if strings.Contains(a.text, name+gap) || strings.Contains(a.text, gap+name) || slices.ContainsFunc(longer, always) {
		s.note("other names that contain %s are still reported", name)
	}
	return s
}

const (
	// An import path outside the standard library. SA1019 reports nothing of
	// a path without a dot that it does not know.
	importPath = `[\w-]+(?:\.[\w-]+)+(?:/[\w.~+-]+)*/[\w.~+-]*[\w-]`
	upperName  = `\.\p{Lu}\w*`
)

var (
	fullSymbol  = regexp.MustCompile(`^(?:` + importPath + `|\(\*?` + importPath + upperName + `\))` + upperName + `$`)
	fullPackage = regexp.MustCompile(`^` + importPath + `$`)
)

// selectSymbols finds the names in SA1019's messages, which are `name is
// deprecated: doc` or, about the standard library, `name has been deprecated
// since ...: doc`.
func selectSymbols(a alternative) selection {
	re := a.regexp()
	head, tail, _ := strings.Cut(a.text, "deprecated")
	// What the text says of the doc comment holds for the symbol it names,
	// so the messages tried here have it.
	doc, reason := "q", false
	if _, rest, ok := strings.Cut(tail, ": "); ok {
		doc = strings.ReplaceAll(rest, gap, "q")
		reason = strings.Trim(rest, gap+". ") != ""
	}
	says := func(name string) bool { return re.MatchString("SA1019: " + name + " is deprecated: " + doc) }

	var s selection
	if slices.ContainsFunc([]string{"zq.zq/zq.Zq", "(zq.zq/zq.Zq).Zq", "zq.zq/zq"}, says) {
		return s // it is not about names
	}
	words := strings.FieldsFunc(head, func(r rune) bool { return strings.ContainsRune(gap+" \"`,;", r) })
	bare := func(name string) string { return strings.TrimLeft(name, "(*") }
	std := linters.StdDeprecations()
	// The messages with these words are only about the standard library, so
	// what the text matches there is all it matches.
	onlyStd := strings.Contains(a.text, "has been deprecated")
	var skipped []string
	for _, name := range slices.Sorted(maps.Keys(std)) {
		if !re.MatchString("SA1019: "+std[name]+doc) || re.MatchString("SA1019: "+strings.Replace(std[name], name, "zq/zq.Zq", 1)+doc) {
			continue
		}
		// Any other text has to give the name at least from the package on:
		// NewClient is not about httputil.NewClientConn.
		if !onlyStd && !slices.ContainsFunc(words, func(w string) bool { return strings.HasSuffix("/"+bare(name), "/"+bare(w)) }) {
			skipped = append(skipped, name)
			continue
		}
		s.values = append(s.values, name)
		// The same name in a package outside the standard library.
		short := bare(name[strings.LastIndex(name, "/")+1:])
		if says("zq.zq/"+short) || says("(zq.zq/"+short) || says("(*zq.zq/"+short) {
			s.note("other names that contain %s are still reported", short)
		}
	}
	for _, word := range words {
		s.addWord(word, says)
	}
	if len(s.values) == 0 {
		return s
	}
	if len(skipped) > 0 {
		s.note("%s, which the text matches too, is still reported", strings.Join(skipped, ", "))
	}
	if reason {
		s.note("%s is ignored whatever the reason in the message, which the text gives as well", strings.Join(s.values, ", "))
	}
	return s
}

// addWord adds the symbol or package that a word of the text is, if the
// messages about it match.
func (s *selection) addWord(word string, says func(name string) bool) {
	symbol := false
	for _, name := range []string{word, "(" + word, "(*" + word} {
		if !fullSymbol.MatchString(name) || !says(name) {
			continue
		}
		symbol = true
		s.values = append(s.values, name)
		if says(name+"q") || says("("+name+").Zq") || says("(*"+name+").Zq") {
			s.note("other names that contain %s are still reported", name)
		}
	}
	if symbol {
		return
	}
	pkg := strings.TrimRight(strings.TrimLeft(word, "(*"), ".")
	if !fullPackage.MatchString(pkg) || fullSymbol.MatchString(pkg) {
		return
	}
	names := []string{pkg, pkg + ".Zq", "(" + pkg + ".Zq).Zq", "(*" + pkg + ".Zq).Zq"}
	matched := 0
	for _, name := range names {
		if says(name) {
			matched++
		}
	}
	if matched == 0 {
		return
	}
	s.values = append(s.values, pkg)
	if matched < len(names) {
		s.note("%s covers every deprecated symbol of the package too, more than the text matches", pkg)
	}
	if says(pkg + "/zq") {
		s.note("other packages whose path contains %s are still reported", pkg)
	}
}
