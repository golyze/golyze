package migrate

import (
	_ "embed"
	"fmt"
	"maps"
	"path"
	"regexp"
	"regexp/syntax"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/golyze/golyze/internal/linters"
	"github.com/golyze/golyze/internal/report"
)

// An ignoreOption is an option of a rule that can leave out what a text names.
// Without a name, the rule has no such option, and a text can only match all
// of its messages.
type ignoreOption struct {
	id, name string
	// marks are the texts by which an alternative is known to be about the
	// rule, when the exclusion names other rules as well.
	marks []string
	// selects finds the option's values, given the rule's options.
	selects func(alternative, map[string]any) selection
	// add puts values into the rule's options, and reports false when nothing
	// is left to report. By default the option is a list that takes them.
	add func(opts map[string]any, values []string) bool
	// parts names what a value leaves out, where a text may match only some of
	// it. The value is set only when texts match all the parts that count.
	parts func(value string) (count, rest []string)
	// covers reports whether a value leaves out a finding, for the options where
	// the finding tells. It names the value that hid one too many.
	covers func(value string, x report.Issue) bool
}

var ignoreOptions = []ignoreOption{
	{id: "dupword/duplicate-word", name: "ignore", marks: []string{"Duplicate words"}, selects: selectDuplicates},
	{id: "errcheck/unchecked-error", name: "exclude-functions", marks: []string{"Error return value"}, selects: selectUnchecked, covers: func(v string, x report.Issue) bool { return v == x.About }},
	{id: "forbidigo/forbidden-identifier", name: "forbid", marks: []string{"forbidden", "use of `"}, selects: selectForbidden, add: allowForbidden},
	{id: "goconst/repeated-string", name: "ignore-string-values", marks: []string{"occurrences"}, selects: selectStrings},
	{id: "gosec/G115", name: "ignore-conversions", marks: []string{"G115", "integer overflow"}, selects: withoutOptions(selectConversions), covers: coversConversion},
	{id: "govet/shadow", name: "ignore-names", marks: []string{"declaration of", "shadows declaration"}, selects: withoutOptions(selectNames), covers: coversName},
	{id: "misspell/misspelling", name: "ignore-rules", marks: []string{"is a misspelling"}, selects: selectMisspellings},
	{id: "noctx/missing-context", name: "ignore-functions", marks: []string{"must not be called"}, selects: withoutOptions(selectFunctions), covers: coversFunction},
	{id: "revive/exported", name: "arguments", marks: []string{"exported", "stutter", "will be used as", "should have comment"}, selects: selectExported, parts: exportedParts, covers: coversExported},
	{id: "revive/unused-parameter", name: "arguments", marks: []string{"unused-parameter", "seems to be unused"}, selects: selectParameters, add: allowParameters},
	{id: "staticcheck/ST1020", marks: []string{"comment on exported"}, selects: selectCommentForm("ST1020", "function", "method")},
	{id: "staticcheck/ST1021", marks: []string{"comment on exported"}, selects: selectCommentForm("ST1021", "type")},
	{id: "staticcheck/ST1022", marks: []string{"comment on exported"}, selects: selectCommentForm("ST1022", "const", "var")},
	{id: "staticcheck/SA1019", name: "ignore-symbols", marks: []string{"SA1019", "deprecated"}, selects: withoutOptions(selectSymbols), covers: coversSymbol},
}

func withoutOptions(f func(alternative) selection) func(alternative, map[string]any) selection {
	return func(a alternative, _ map[string]any) selection { return f(a) }
}

var conversionMessages = sync.OnceValue(linters.ConversionMessages)

func coversConversion(value string, x report.Issue) bool {
	return slices.Contains(conversionMessages()[value], x.Text)
}

func coversName(value string, x report.Issue) bool {
	return strings.Contains(x.Text, "declaration of "+strconv.Quote(value)+" shadows")
}

func coversFunction(value string, x report.Issue) bool { return strings.HasPrefix(x.Text, value+" ") }

func coversSymbol(value string, x report.Issue) bool {
	return linters.NamesSymbol(value, deprecatedSymbol(x))
}

func coversExported(value string, x report.Issue) bool {
	for kind, arg := range map[string]string{
		"const ": "disableChecksOnConstants", "function ": "disableChecksOnFunctions", "method ": "disableChecksOnMethods",
		"type ": "disableChecksOnTypes", "var ": "disableChecksOnVariables",
	} {
		if value == arg {
			return strings.Contains(x.Text, "exported "+kind)
		}
	}
	return strings.Contains(x.Text, "will be used as")
}

// deprecatedSymbol is the full name in a message of SA1019.
func deprecatedSymbol(x report.Issue) string {
	name, _, _ := strings.Cut(strings.TrimPrefix(x.Text, "SA1019: "), " is deprecated: ")
	name, _, _ = strings.Cut(name, " has been deprecated since ")
	return name
}

func ignoreOptionOf(id string) ignoreOption {
	return ignoreOptions[slices.IndexFunc(ignoreOptions, func(o ignoreOption) bool { return o.id == id })]
}

// between is what an alternative writes between two texts that messages have
// around a name, without quotes and what has no single text.
func (a alternative) between(before, after string) (string, bool) {
	_, name, ok := strings.Cut(a.text, before)
	if !ok {
		return "", false
	}
	name, _, _ = strings.Cut(name, after)
	name = strings.Trim(name, "`"+gap)
	return name, name != "" && !strings.Contains(name, gap)
}

//go:embed stderrors.txt
var stdErrorsText string

// stdErrors are the functions and methods of the standard library that return
// an error. (io.Closer).Close stands for every interface that embeds it.
var stdErrors = sync.OnceValue(func() []string { return strings.Fields(stdErrorsText) })

// majorVersion is the end of an import path that a package's name leaves out.
var majorVersion = lazyRegexp("/v[0-9]+$")

// stdErrorHandling are those that the preset std-error-handling names.
func stdErrorHandling() []string {
	preset := regexp.MustCompile(`^os\.(Remove|RemoveAll|Setenv|Unsetenv)$|(Close|Flush|[Pp]rint(f|ln)?)$`)
	return slices.DeleteFunc(slices.Clone(stdErrors()), func(name string) bool { return !preset.MatchString(name) })
}

// handledByName are the functions that the preset names, among those that
// findings here are about.
func handledByName(seen []string) []string {
	preset := regexp.MustCompile(`(?i)(Close|Flush|print(f|ln)?)$`)
	return slices.DeleteFunc(slices.Clone(seen), func(name string) bool { return !preset.MatchString(name) })
}

// selectUnchecked finds the functions in errcheck's messages, which give a
// call as the source writes it, such as resp.Body.Close.
func selectUnchecked(a alternative, opts map[string]any) selection {
	re := a.regexp()
	says := func(name string) bool {
		return re.MatchString("Error return value of `" + name + "` is not checked")
	}
	var s selection
	if says("q.Zq") && says("zq.zqZq_9.Zqzqzq") {
		// The first message is about calls without a selector.
		s.all = re.MatchString("Error return value is not checked") && every(probeNames(), func(name string) bool {
			return says(name+".Zq") && says("q."+name) && says("(*q.Zq)."+name)
		})
		s.tried = !says("(*q."+oddName+")."+oddName) || !says("."+oddName)
		return s
	}
	methods := map[string]bool{} // whether it matches them after every receiver
	onAny := func(method string) bool {
		matches, ok := methods[method]
		if !ok {
			matches = says("zq.Zq"+method) && every(probeNames(), func(name string) bool {
				return says(name+method) && says("q."+name+method)
			})
			methods[method] = matches
		}
		return matches
	}
	functions := false
	open := false     // whether it does not spell out what it matches
	onResults := true // whether it matches calls such as open().Close(), which have the full name
	for _, name := range appendNew(slices.Clone(stdErrors()), a.seen) {
		i := strings.LastIndex(name, ".")
		matches := false
		switch {
		case opts["verbose"] == true:
			matches = says(name)
		case name[0] == '(':
			matches = onAny(name[i:])
			s.tried = s.tried || matches && !says(oddName+name[i:])
		default:
			matches = says(path.Base(majorVersion().ReplaceAllString(name[:i], "")) + name[i:])
		}
		if !matches {
			continue
		}
		s.values = append(s.values, name)
		open = open || !strings.Contains(a.text, name)
		functions = functions || name[0] != '('
		// The message has .Close for a field of a result, as in open().Body.Close().
		onResults = onResults && (name[0] != '(' || opts["verbose"] == true || says(name) && says(name[i:]))
	}
	if open && len(a.seen) > 0 {
		s.note("it lists the functions of the standard library and of this code; others that the text matches are still reported")
	} else if open {
		s.note("it lists the functions of the standard library; those of other packages that the text matches are still reported")
	}
	if functions && opts["verbose"] != true {
		s.note("it leaves out a function also in files that import its package by another name")
	}
	if !onResults {
		s.note("it also leaves out calls on the result of another call, such as open().Close() or open().Body.Close(), which the text does not match")
	}
	if opts["verbose"] == true {
		for _, word := range strings.FieldsFunc(a.text, func(r rune) bool { return strings.ContainsRune(gap+" `", r) }) {
			if fullSymbol().MatchString(word) && says(word) {
				s.values = append(s.values, word)
			}
		}
	}
	return s
}

// forbidPatterns are forbidigo's patterns by a text that identifies them.
func forbidPatterns(opts map[string]any) (list []any, key func(any) string) {
	list, _ = opts["forbid"].([]any)
	if len(list) == 0 {
		list = []any{`^(fmt\.Print(|f|ln)|print|println)$`}
	}
	return list, func(p any) string { return fmt.Sprint(p) }
}

// selectForbidden finds the patterns of which the text matches every message:
// by the pattern or its explanation, or by all the names a pattern spells out,
// which can take several alternatives of the text.
func selectForbidden(a alternative, opts map[string]any) selection {
	re, whole := a.regexp(), regexp.MustCompile(a.whole)
	list, key := forbidPatterns(opts)
	var s selection
	for _, entry := range list {
		pattern, msg := "", ""
		switch e := entry.(type) {
		case string:
			pattern = e
		case map[string]any:
			pattern, _ = e["pattern"].(string)
			msg, _ = e["msg"].(string)
		}
		forbidden, err := syntax.Parse(pattern, syntax.Perl)
		if err != nil {
			continue
		}
		if comment := patternComment(forbidden); comment != "" {
			msg = comment
		}
		why := " by pattern `" + pattern + "`"
		if msg != "" {
			why = " because " + strconv.Quote(msg)
		}
		message := func(name string) string { return "use of `" + name + "` forbidden" + why }
		says := func(name string) bool { return whole.MatchString(message(name)) }
		names, ok := alternatives(forbidden.Simplify())
		names = slices.DeleteFunc(names, func(n alternative) bool { return strings.Contains(n.text, "#") })
		if every(probeNames(), func(name string) bool {
			return re.MatchString(message(name)) && re.MatchString(message("q."+name))
		}) && !slices.ContainsFunc(names, func(n alternative) bool {
			return !strings.Contains(n.text, gap) && !re.MatchString(message(n.text))
		}) {
			s.values = append(s.values, key(entry))
			s.tried = s.tried || !re.MatchString(message(oddExpression))
			continue
		}
		if !slices.ContainsFunc(names, func(n alternative) bool { return re.MatchString(message(n.text)) }) {
			continue
		}
		if !ok || slices.ContainsFunc(names, func(n alternative) bool {
			return strings.Contains(n.text, gap) || !n.regexp().MatchString(n.text) || !says(n.text)
		}) {
			s.note("the pattern %s stays, since the text matches only some of what it forbids", pattern)
			continue
		}
		s.values = append(s.values, key(entry))
		if opts["analyze-types"] == true {
			s.note("without the pattern %s, what it forbids by type is allowed too, by whatever name the source has for it", pattern)
		}
		for _, n := range names {
			forbids := n.regexp()
			if !every(probeNames(), func(more string) bool {
				return !slices.ContainsFunc([]string{more + n.text, n.text + more}, func(longer string) bool {
					return forbids.MatchString(longer) && !says(longer)
				})
			}) {
				s.note("without the pattern %s, longer names than the text matches are allowed too", pattern)
			}
		}
	}
	s.notes = appendNew(nil, s.notes)
	return s
}

// patternComment is the explanation inside a pattern, as in
// ^fmt\.Println(# use the logger)?$, which forbidigo prefers to msg.
func patternComment(re *syntax.Regexp) string {
	for _, sub := range re.Sub {
		if comment, ok := strings.CutPrefix(sub.String(), "#"); ok {
			return strings.TrimSpace(comment)
		}
		if comment := patternComment(sub); comment != "" {
			return comment
		}
	}
	return ""
}

func allowForbidden(opts map[string]any, values []string) bool {
	list, key := forbidPatterns(opts)
	left := slices.DeleteFunc(slices.Clone(list), func(p any) bool { return slices.Contains(values, key(p)) })
	opts["forbid"] = left
	return len(left) > 0
}

// exportedChecks are the arguments that turn off a part of revive's exported
// rule, with messages of each part.
func exportedChecks(opts map[string]any, names []string) map[string]map[string][]string {
	configured := func(name string) bool {
		list, _ := opts["arguments"].([]any)
		return slices.ContainsFunc(list, func(v any) bool { return sameArgument(v, name) })
	}
	private := configured("checkPrivateReceivers")
	kind := func(kind string, more map[string]string) map[string][]string {
		parts := map[string]string{"a missing comment": "exported %s %s should have comment or be unexported"}
		maps.Copy(parts, more)
		out := map[string][]string{}
		add := func(full, name string) {
			for part, format := range parts {
				out[part] = append(out[part], "exported: "+fmt.Sprintf(format, kind, full))
			}
			const part = "a comment of another form"
			for _, hint := range []string{"", ` by using its correct casing, not "zq ..."`, ` to match its exported status, not "zq ..."`} {
				out[part] = append(out[part], "exported: "+commentForm(kind, full, name)+hint)
			}
		}
		for _, name := range names {
			if kind != "method" {
				add(name, name)
				continue
			}
			add(name+"."+name, name)
			if private {
				add(strings.ToLower(name)+"."+name, name)
			}
		}
		return out
	}
	several := map[string]string{severalNames: "exported %s %s should have its own declaration"}
	constants := maps.Clone(several)
	constants["a missing comment in a block"] = "exported %s %s should have comment (or a comment on this block) or be unexported"
	verb := "stutters"
	if configured("sayRepetitiveInsteadOfStutters") {
		verb = "is repetitive"
	}
	stutter := map[string][]string{}
	for _, thing := range []string{"type", "func"} {
		for _, name := range names {
			part := "a " + thing + " named after its package"
			stutter[part] = append(stutter[part], fmt.Sprintf("exported: %s name will be used as zq9.%s by other packages, and that %s; consider calling this %s", thing, name, verb, name))
		}
	}
	return map[string]map[string][]string{
		"disableChecksOnConstants": kind("const", constants),
		"disableChecksOnFunctions": kind("function", nil),
		"disableChecksOnMethods":   kind("method", nil),
		"disableChecksOnTypes":     kind("type", nil),
		"disableChecksOnVariables": kind("var", several),
		"disableStutteringCheck":   stutter,
	}
}

// commentForm is the message of revive and staticcheck about a comment that
// does not start with the name.
func commentForm(kind, full, name string) string {
	msg := fmt.Sprintf(`comment on exported %s %s should be of the form "%s ..."`, kind, full, name)
	if kind == "type" {
		msg += " (with optional leading article)"
	}
	return msg
}

// sameArgument compares an argument as revive does, without case and hyphens.
func sameArgument(v any, name string) bool {
	s, _ := v.(string)
	return strings.EqualFold(strings.ReplaceAll(s, "-", ""), name)
}

func exportedParts(value string) (count, rest []string) {
	for _, part := range slices.Sorted(maps.Keys(exportedChecks(nil, probeExported()[:1])[value])) {
		if part == severalNames {
			rest = append(rest, part)
		} else {
			count = append(count, part)
		}
	}
	return count, rest
}

const severalNames = "several exported names in one declaration"

func selectExported(a alternative, opts map[string]any) selection {
	re := a.regexp()
	var s selection
	checks, odd := exportedChecks(opts, probeExported()), exportedChecks(opts, []string{oddExported})
	for _, arg := range slices.Sorted(maps.Keys(checks)) {
		found := false
		for _, part := range slices.Sorted(maps.Keys(checks[arg])) {
			if every(checks[arg][part], re.MatchString) {
				s.parts = append(s.parts, partOf(arg, part))
				s.tried = s.tried || !every(odd[arg][part], re.MatchString)
				found = true
			} else if slices.ContainsFunc(checks[arg][part], re.MatchString) {
				s.partly = true
			}
		}
		if found {
			s.values = append(s.values, arg)
		}
	}
	return s
}

// selectCommentForm is about the rules of staticcheck that have the messages
// of revive's exported about the form of a comment, so that a text for both
// linters is converted for both.
func selectCommentForm(check string, kinds ...string) func(alternative, map[string]any) selection {
	return func(a alternative, _ map[string]any) selection {
		re, whole := a.regexp(), regexp.MustCompile(a.whole)
		all, some, tried := true, false, false
		for _, kind := range kinds {
			tried = tried || !whole.MatchString(check+": "+commentForm(kind, oddExported, oddExported))
			for _, name := range probeExported() {
				msg := check + ": " + commentForm(kind, name, name)
				all, some = all && whole.MatchString(msg), some || re.MatchString(msg)
			}
		}
		return selection{all: all && some, partly: some && !all, tried: tried}
	}
}

func partOf(value, part string) string { return value + ": " + part }

// nameIn finds the name that messages have between two texts, if the text
// matches them. A text that matches the messages about every name has none.
func (a alternative) nameIn(before, after string, says func(name string) bool) (name string, all bool) {
	if every(probeNames(), says) {
		return "", true
	}
	name, ok := a.between(before, after)
	if !ok || !says(name) {
		return "", false
	}
	return name, false
}

// selectParameters finds the names of parameters, also in a text such as
// unused-parameter.*ctx.
func selectParameters(a alternative, opts map[string]any) selection {
	re := a.regexp()
	as := "as _"
	allow, ok := allowRegex(opts)
	if !ok {
		return selection{}
	}
	if allow != "" {
		as = "to match " + allow
	}
	says := func(name string) bool {
		return re.MatchString("unused-parameter: parameter '" + name + "' seems to be unused, consider removing or renaming it " + as)
	}
	var s selection
	if every(probeNames(), says) {
		s.all, s.tried = true, !says(oddName)
		return s
	}
	message := []string{"parameter", "seems", "to", "be", "unused", "consider", "removing", "or", "renaming", "it", "as", "match"}
	for _, word := range strings.FieldsFunc(a.text, func(r rune) bool { return strings.ContainsRune(gap+" .:-,'", r) }) {
		if !identifier().MatchString(word) || slices.Contains(message, word) || !says(word) {
			continue
		}
		s.values = append(s.values, word)
		if a.extends(word) || slices.ContainsFunc(longerNames(word), says) {
			s.note("a longer name that contains %s is still reported", word)
		}
	}
	return s
}

// allowRegex is the expression unused-parameter is configured with; not ok
// means that its arguments are none revive documents.
func allowRegex(opts map[string]any) (expr string, ok bool) {
	args, _ := opts["arguments"].([]any)
	if len(args) == 0 {
		return "", true
	}
	m, _ := args[0].(map[string]any)
	for k, v := range m {
		if s, isText := v.(string); isText && sameArgument(k, "allowRegex") && len(m) == 1 {
			return s, true
		}
	}
	return "", false
}

func allowParameters(opts map[string]any, values []string) bool {
	expr, _ := allowRegex(opts)
	names := "^(" + strings.Join(appendNew(nil, values), "|") + ")$"
	if expr != "" {
		names = "(?:" + expr + ")|" + names
	}
	opts["arguments"] = []any{map[string]any{"allowRegex": names}}
	return true
}

func selectMisspellings(a alternative, _ map[string]any) selection {
	re := a.regexp()
	corrected, ok := a.between("misspelling of ", "`$")
	if !ok {
		corrected = "q"
	}
	pair := func(name, corrected string) bool {
		return re.MatchString("`" + name + "` is a misspelling of `" + corrected + "`")
	}
	says := func(name string) bool { return pair(name, corrected) }
	var s selection
	name, all := a.nameIn("`", "`", says)
	if all && !ok {
		// Some words of the list have other characters than letters.
		s.all = every([]string{"co-incided", "coca cola"}, says) &&
			every([]string{"all-time", "1990s", "gardaí"}, func(corrected string) bool { return pair("q", corrected) })
		s.tried = !pair(oddWord, oddWord)
	} else if name == "" && identifier().MatchString(a.text) && says(a.text) {
		name = a.text
	}
	if s.all || !identifier().MatchString(name) {
		return s
	}
	word := strings.ToLower(name)
	s.values = []string{word}
	if !says(word) || !says(strings.ToUpper(word)) || !says(strings.ToUpper(word[:1])+word[1:]) {
		s.note("%s is ignored in upper and lower case", word)
	}
	if a.extends(name) || slices.ContainsFunc([]string{name + "s", name + "d", "q" + name}, says) {
		s.note("a longer word that contains %s is still reported", word)
	}
	return s
}

func selectStrings(a alternative, _ map[string]any) selection {
	re := a.regexp()
	counts := []int{2, 3, 4, 5, 6, 7, 8, 9, 10, 25, 1289}
	ends := []string{"make it a constant", "but such constant `Zq` already exists"}
	matched := func(name, end string) (n int) {
		for _, count := range counts {
			if re.MatchString(fmt.Sprintf("string `%s` has %d occurrences, %s", name, count, end)) {
				n++
			}
		}
		return n
	}
	either := func(name string) bool {
		return slices.ContainsFunc(ends, func(end string) bool { return matched(name, end) > 0 })
	}
	var s selection
	name, all := a.nameIn("string `", "` has", either)
	if all || name == "" {
		return s
	}
	s.values = []string{"^" + regexp.QuoteMeta(name) + "$"}
	if slices.ContainsFunc(ends, func(end string) bool { return matched(name, end) < len(counts) }) {
		s.note("%q is ignored however often it occurs, and whether or not a constant has the value", name)
	}
	if a.extends(name) || slices.ContainsFunc(longerNames(name), either) {
		s.note("a longer string that contains %q is still reported", name)
	}
	return s
}

// selectDuplicates finds a word in dupword's messages. The option takes words
// without commas and covers each with a comma after it, too.
func selectDuplicates(a alternative, _ map[string]any) selection {
	re := a.regexp()
	says := func(name string) bool { return re.MatchString("Duplicate words (" + name + ") found") }
	name, all := a.nameIn("Duplicate words (", ") found", says)
	word := strings.TrimSuffix(name, ",")
	if all || word == "" || strings.Contains(word, ",") {
		// A message can have several words, with their punctuation.
		return selection{all: all && every([]string{"the,", "and,the", "don't"}, says), tried: !says(oddWord)}
	}
	s := selection{values: []string{word}}
	if !says(word) || !says(word+",") {
		s.note("%s is ignored with and without a comma after it", word)
	}
	if a.extends(name) || slices.ContainsFunc(longerNames(name), says) {
		s.note("a longer word that contains %s is still reported", word)
	}
	return s
}
