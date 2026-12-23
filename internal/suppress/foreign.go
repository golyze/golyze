package suppress

import (
	"go/ast"
	"go/token"
	"regexp"
	"slices"
	"strings"
)

// Nolint is the reader of golangci-lint's //nolint comments, which golyze
// applies to the findings of every linter.
const Nolint = "nolint"

// Foreign is a suppression comment of another tool, as one of its readers
// takes it: a //nolint:contextcheck is one for Nolint and one for
// contextcheck, which looks for it by itself.
type Foreign struct {
	// Reader is Nolint, or the name of the bundled linter that honors the
	// comment by itself.
	Reader  string
	Comment *ast.Comment
	// Names are the linters (for Nolint) or the checks of the reader that the
	// comment names, as written. Without any it is for all of them, though the
	// reader can still take it for only some findings of a check, as
	// ginkgolinter does with ignore-len-assert-warning.
	Names []string
	// Reason is what the comment itself says besides; the comments below it in
	// the group are not part of it.
	Reason string
	// Others are the names in the comment that this reader takes for something
	// else, or not at all: the checks beside U1000 in a //lint:ignore, and the
	// optional of an //exhaustruct:ignore,optional.
	Others []string
	// Justified: gosec finds a reason after a "--".
	Justified bool
	// Ends: the comment hides nothing, and ends what an earlier one hides.
	Ends bool

	// marks are the parts of the comment's text that make the reader honor it.
	marks []span
}

type span struct{ from, to int }

type foreignForm struct {
	reader string
	read   func(g *ast.CommentGroup, gosecTags []string) []Foreign
}

// foreignForms are the suppression comments that golyze or a linter bundled
// with it honors, by reader. Left out are the comments that tell a linter what
// the code does or what to check, such as //bodyclose:handled,
// //exhaustruct:optional and //exhaustive:enforce: they correct what the linter
// knows, and keep working when the others no longer do.
var foreignForms = []foreignForm{
	{Nolint, each(readNolint)},
	{"contextcheck", each(readContextcheck)},
	{"exhaustive", each(readExhaustive)},
	{"exhaustruct", each(readExhaustruct)},
	{"exhaustruct_v5", each(readExhaustructV5)},
	{"ginkgolinter", each(readGinkgolinter)},
	{"gocognit", each(exactly("//gocognit:ignore"))},
	{"gocyclo", each(readGocyclo)},
	{"godoclint", each(readGodoclint)},
	{"gosec", readGosec},
	{"iface", each(readIface)},
	{"makezero", readMakezero},
	{"nilerr", each(readNilerr)},
	{"revive", each(readRevive)},
	{"unused", each(readUnused)},
}

// Readers lists Nolint and the linters that honor comments of their own.
func Readers() []string {
	out := make([]string, len(foreignForms))
	for i, f := range foreignForms {
		out[i] = f.reader
	}
	return out
}

// GosecTag is the tag gosec looks for unless it is set to another.
const GosecTag = "#nosec"

var foreignWords = regexp.MustCompile(`nolint|#nosec|gosec:disable|lint:(file-)?ignore|nozero|ginkgo-linter:|(exhaustive|exhaustruct|gocognit|gocyclo|godoclint|iface|revive):`)

// MayHoldForeign reports whether a file can hold a comment that ParseForeign
// finds without tags for gosec.
func MayHoldForeign(src []byte) bool { return foreignWords.Match(src) }

// ParseForeign returns the suppression comments of other tools in a file
// parsed with its comments, by position and then by reader. It goes by their
// text: one that stands where its reader does not look, such as a
// //gocyclo:ignore inside a function, is among them.
//
// gosecTags are the tags gosec is set to look for, #nosec without any.
func ParseForeign(f *ast.File, gosecTags ...string) []Foreign {
	var out []Foreign
	for _, g := range f.Comments {
		start := len(out)
		for _, form := range foreignForms {
			for _, c := range form.read(g, gosecTags) {
				c.Reader = form.reader
				out = append(out, c)
			}
		}
		slices.SortStableFunc(out[start:], func(a, b Foreign) int { return int(a.Comment.Pos() - b.Comment.Pos()) })
	}
	return out
}

// Without returns the comment groups of a file whose text makes the reader
// honor a comment, each with a copy that does not. A copy keeps every position
// and the shape of the comments: only letters are replaced.
func Without(f *ast.File, reader string) map[*ast.CommentGroup]*ast.CommentGroup {
	i := slices.IndexFunc(foreignForms, func(form foreignForm) bool { return form.reader == reader })
	read := foreignForms[i].read
	var out map[*ast.CommentGroup]*ast.CommentGroup
	for _, g := range f.Comments {
		found := read(g, nil)
		if len(found) == 0 {
			continue
		}
		hidden := map[*ast.Comment]*ast.Comment{}
		for _, c := range found {
			hidden[c.Comment] = &ast.Comment{Slash: c.Comment.Slash, Text: blank(c.Comment.Text, c.marks)}
		}
		list := slices.Clone(g.List)
		for i, c := range list {
			if h := hidden[c]; h != nil {
				list[i] = h
			}
		}
		if out == nil {
			out = map[*ast.CommentGroup]*ast.CommentGroup{}
		}
		out[g] = &ast.CommentGroup{List: list}
	}
	return out
}

// WithoutGodoclint is Without for the bytes of a file, which godoclint
// searches for the comments that stand on their own.
func WithoutGodoclint(src []byte) []byte {
	c, ok := readGodoclint(string(src))
	if !ok {
		return src
	}
	return []byte(blank(string(src), c.marks))
}

func blank(text string, marks []span) string {
	b := []byte(text)
	for _, m := range marks {
		for i := m.from; i < m.to; i++ {
			b[i] = 'x'
		}
	}
	return string(b)
}

// each reads the comments of a group one by one.
func each(read func(text string) (Foreign, bool)) func(*ast.CommentGroup, []string) []Foreign {
	return func(g *ast.CommentGroup, _ []string) []Foreign {
		var out []Foreign
		for _, c := range g.List {
			if f, ok := read(c.Text); ok {
				f.Comment = c
				out = append(out, f)
			}
		}
		return out
	}
}

// tool marks the name of the tool after the first two bytes of a comment.
func tool(name string) []span { return []span{{2, 2 + len(name)}} }

func exactly(text string) func(string) (Foreign, bool) {
	name, _, _ := strings.Cut(text[2:], ":")
	return func(s string) (Foreign, bool) { return Foreign{marks: tool(name)}, s == text }
}

func listOf(s, sep string) []string {
	var out []string
	for name := range strings.SplitSeq(s, sep) {
		if name = strings.TrimSpace(name); name != "" {
			out = append(out, name)
		}
	}
	return out
}

func except(names []string, name string) []string {
	return slices.DeleteFunc(slices.Clone(names), func(n string) bool { return n == name || n == "" })
}

var nolintRe = regexp.MustCompile(`^nolint( |:|$)`)

// ParseNolint reads the text of a //nolint comment as golangci-lint does, which
// takes what stands before a second // as the list of linters. No linters means
// all of them.
func ParseNolint(text string) (linters []string, ok bool) {
	f, ok := readNolint(text)
	return f.Names, ok
}

func readNolint(text string) (Foreign, bool) {
	text = strings.TrimLeft(text, "/ ")
	if !nolintRe.MatchString(text) {
		return Foreign{}, false
	}
	list, reason, _ := strings.Cut(text, "//")
	f := Foreign{Reason: strings.TrimSpace(reason)}
	names, limited := strings.CutPrefix(list, "nolint:")
	switch {
	case !limited:
		if f.Reason == "" {
			f.Reason = strings.TrimSpace(strings.TrimPrefix(list, "nolint"))
		}
		return f, true
	case strings.HasPrefix(names, "all"):
		_, text, _ := strings.Cut(names, " ")
		f.Reason = strings.TrimSpace(strings.TrimSpace(text) + " " + f.Reason)
		return f, true
	}
	for name := range strings.SplitSeq(names, ",") {
		name = strings.TrimSpace(name)
		if strings.EqualFold(name, "all") {
			f.Names = nil
			return f, true
		}
		f.Names = append(f.Names, name)
	}
	return f, true
}

var contextcheckRe = regexp.MustCompile(`^//\s?(nolint):`)

func readContextcheck(text string) (Foreign, bool) {
	at := contextcheckRe.FindStringSubmatchIndex(text)
	if at == nil || !strings.Contains(text, "contextcheck") {
		return Foreign{}, false
	}
	_, reason, _ := strings.Cut(text[2:], "//")
	return Foreign{Reason: strings.TrimSpace(reason), marks: []span{{at[2], at[3]}}}, true
}

func readExhaustive(text string) (Foreign, bool) {
	d, ok := ast.ParseDirective(token.NoPos, text)
	if !ok || d.Tool != "exhaustive" || d.Args != "" {
		return Foreign{}, false
	}
	hides := []string{"ignore", "ignore-default-case-required", "defrequire=0"}
	return Foreign{marks: tool("exhaustive")}, slices.Contains(hides, d.Name)
}

func readExhaustruct(text string) (Foreign, bool) {
	rest, ok := strings.CutPrefix(text, "//exhaustruct:ignore")
	list, reason := cutSpace(rest)
	return Foreign{Reason: strings.TrimSpace(reason), Others: listOf(list, ","), marks: tool("exhaustruct")}, ok
}

func readExhaustructV5(text string) (Foreign, bool) {
	body, ok := strings.CutPrefix(text, "//")
	if !ok {
		body = strings.TrimSuffix(strings.TrimPrefix(text, "/*"), "*/")
	}
	list, ok := strings.CutPrefix(body, "exhaustruct:")
	reason := ""
	if i := strings.IndexAny(list, " \t\n"); i >= 0 {
		list, reason = list[:i], strings.TrimSpace(list[i:])
	}
	names := strings.Split(list, ",")
	return Foreign{Reason: reason, Others: except(names, "ignore")}, ok && slices.Contains(names, "ignore")
}

var ginkgolinterKinds = []string{
	"ignore-len-assert-warning", "ignore-nil-assert-warning", "ignore-err-assert-warning",
	"ignore-compare-assert-warning", "ignore-async-assert-warning",
	"ignore-focus-container-warning", "ignore-type-compare-warning",
}

func readGinkgolinter(text string) (Foreign, bool) {
	const prefix = "ginkgo-linter:"
	var f Foreign
	at := 0
	for line := range strings.SplitSeq(text, "\n") {
		s := strings.TrimPrefix(strings.TrimPrefix(line, "//"), "/*")
		s = strings.TrimSpace(strings.TrimSuffix(s, "*/"))
		if kind, ok := strings.CutPrefix(s, prefix); ok && slices.Contains(ginkgolinterKinds, kind) {
			i := at + strings.Index(line, prefix)
			f.marks = append(f.marks, span{i, i + len(prefix) - 1})
		}
		at += len(line) + 1
	}
	return f, len(f.marks) > 0
}

func readGocyclo(text string) (Foreign, bool) {
	name, ok := strings.CutPrefix(text, "//gocyclo:")
	return Foreign{marks: tool("gocyclo")}, ok && strings.TrimSpace(name) == "ignore"
}

var godoclintRe = regexp.MustCompile(`(?m)//(godoclint):disable(?: *([^\r\n]+))?\r?$`)

func readGodoclint(text string) (Foreign, bool) {
	var f Foreign
	all := false
	for _, m := range godoclintRe.FindAllStringSubmatchIndex(text, -1) {
		f.marks = append(f.marks, span{m[2], m[3]})
		if m[4] < 0 {
			all = true
			continue
		}
		f.Names = append(f.Names, listOf(text[m[4]:m[5]], " ")...)
	}
	if all {
		f.Names = nil
	}
	return f, len(f.marks) > 0
}

var gosecRuleRe = regexp.MustCompile(`G\d{3}`)

// readGosec follows gosec's findNoSecDirective, which reads a group as one
// text. gosec stops at the first comment it finds; those after it in the group
// are listed too, because they would count if it were gone.
func readGosec(g *ast.CommentGroup, tags []string) []Foreign {
	if len(tags) == 0 {
		tags = []string{GosecTag}
	}
	var out []Foreign
	for i, c := range g.List {
		text := strings.TrimSpace((&ast.CommentGroup{List: g.List[i:]}).Text())
		own := strings.TrimSpace((&ast.CommentGroup{List: g.List[i : i+1]}).Text())
		args, ownArgs, ok := "", "", false
		for _, tag := range tags {
			if at := tagAt(own, tag); at >= 0 && !ok {
				// The rule IDs may follow in the next comments of the group.
				args, ownArgs, ok = text[strings.Index(text, tag)+len(tag):], own[at+len(tag):], true
			}
		}
		if after, found := strings.CutPrefix(c.Text, "//gosec:disable"); found && !ok && (after == "" || after[0] == ' ') {
			args, ownArgs, ok = after, after, true
		}
		if !ok {
			continue
		}
		rules, why, _ := strings.Cut(args, "--")
		out = append(out, Foreign{Comment: c, Names: gosecRuleRe.FindAllString(rules, -1), Reason: gosecReason(ownArgs), Justified: strings.Trim(why, "- \t\n") != ""})
	}
	return out
}

// gosecReason is what follows the rule IDs, which gosec itself reads only after
// a "--".
func gosecReason(args string) string {
	const after = " \t\n,:;)-"
	for {
		rest := strings.TrimLeft(args, after+"(")
		at := gosecRuleRe.FindStringIndex(rest)
		if at == nil || at[0] > 0 {
			return strings.TrimSpace(strings.TrimLeft(args, after))
		}
		args = rest[at[1]:]
	}
}

// tagAt finds a gosec tag that is the first thing on its line.
func tagAt(text, tag string) int {
	at := strings.Index(text, tag)
	if at > 0 && strings.TrimRight(text[strings.LastIndexByte(text[:at], '\n')+1:at], " \t") != "" {
		return -1
	}
	return at
}

func readIface(text string) (Foreign, bool) {
	rest, ok := strings.CutPrefix(strings.TrimSpace(text), "//iface:ignore")
	names, limited := strings.CutPrefix(rest, "=")
	return Foreign{Names: listOf(names, ","), marks: tool("iface")}, ok && (limited || rest == "")
}

var nozeroRe = regexp.MustCompile(`^\s*nozero\b`)

// readMakezero looks at the start of a group only, as makezero does.
func readMakezero(g *ast.CommentGroup, _ []string) []Foreign {
	if !nozeroRe.MatchString(g.Text()) {
		return nil
	}
	for _, c := range g.List {
		text := (&ast.CommentGroup{List: []*ast.Comment{c}}).Text()
		if !nozeroRe.MatchString(text) {
			continue // a directive, which is no part of the group's text
		}
		_, reason, _ := strings.Cut(text, "nozero")
		at := strings.Index(c.Text, "nozero")
		return []Foreign{{Comment: c, Reason: strings.TrimSpace(strings.TrimLeft(reason, " :/-")), marks: []span{{at, at + len("nozero")}}}}
	}
	return nil
}

func readNilerr(text string) (Foreign, bool) {
	body, ok := strings.CutPrefix(text, "//")
	fields := strings.Split(strings.TrimSpace(body), " ")
	if !ok || len(fields) < 3 || fields[0] != "lint:ignore" || !slices.Contains(strings.Split(fields[1], ","), "nilerr") {
		return Foreign{}, false
	}
	at := strings.Index(text, "lint")
	return Foreign{Reason: strings.TrimSpace(strings.Join(fields[2:], " ")), Others: except(strings.Split(fields[1], ","), "nilerr"), marks: []span{{at, at + len("lint")}}}, true
}

var reviveRe = regexp.MustCompile(`^//[\s]*revive:(enable|disable)(?:-(?:line|next-line))?(?::([^\s]+))?[\s]*(?: (.+))?$`)

func readRevive(text string) (Foreign, bool) {
	m := reviveRe.FindStringSubmatch(text)
	if m == nil {
		return Foreign{}, false
	}
	return Foreign{Names: listOf(m[2], ","), Reason: strings.TrimSpace(m[3]), Ends: m[1] == "enable"}, true
}

func readUnused(text string) (Foreign, bool) {
	fields := strings.Split(strings.TrimPrefix(text, "//lint:"), " ")
	ok := strings.HasPrefix(text, "//lint:") && len(fields) > 1 &&
		(fields[0] == "ignore" || fields[0] == "file-ignore") && slices.Contains(strings.Split(fields[1], ","), "U1000")
	if !ok {
		return Foreign{}, false
	}
	return Foreign{Reason: strings.TrimSpace(strings.Join(fields[2:], " ")), Others: except(strings.Split(fields[1], ","), "U1000")}, true
}
