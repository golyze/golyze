package suppress

import (
	"cmp"
	"go/ast"
	"go/token"
	"regexp"
	"slices"
	"strings"
)

// Nolint is the reader of golangci-lint's //nolint comments, which are about
// the findings of every linter.
const Nolint = "nolint"

// Foreign is a suppression comment of another tool, as one of its readers
// takes it: a //nolint:contextcheck is one for Nolint and one for
// contextcheck, which looks for it by itself.
type Foreign struct {
	// Reader is Nolint, or the name of the bundled linter that reads the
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

	// form is how the comment starts, if not as foreignForm.form.
	form string
	// marks are the parts of the comment's text that make the reader honor it.
	marks []span
}

// span is a part of a comment to overwrite, with x unless with says otherwise.
type span struct {
	from, to int
	with     byte
}

type foreignForm struct {
	reader string
	// word is in the text of every comment that read finds. The search for it
	// is what most comments cost.
	word string
	// form is how the comments start, but for those with a Foreign.form.
	form string
	read func(g *ast.CommentGroup, gosecTags []string) []Foreign
}

func (form foreignForm) find(g *ast.CommentGroup, gosecTags []string) []Foreign {
	if !slices.ContainsFunc(g.List, func(c *ast.Comment) bool { return strings.Contains(c.Text, form.word) }) {
		return nil
	}
	return form.read(g, gosecTags)
}

// foreignForms are the suppression comments of golangci-lint and of the linters
// bundled with golyze, by reader. Left out are the comments that tell a linter
// what the code does or what to check, such as //bodyclose:handled,
// //exhaustruct:optional and //exhaustive:enforce: they correct what the linter
// knows, and golyze leaves them their effect.
var foreignForms = []foreignForm{
	{Nolint, "nolint", "//nolint", each(readNolint)},
	{"contextcheck", "contextcheck", "//nolint", each(readContextcheck)},
	{"exhaustive", "exhaustive:", "", each(readExhaustive)},
	{"exhaustruct", "exhaustruct:", "//exhaustruct:ignore", each(readExhaustruct)},
	{"exhaustruct_v5", "exhaustruct:", "//exhaustruct:ignore", each(readExhaustructV5)},
	{"ginkgolinter", "ginkgo-linter:", "", each(readGinkgolinter)},
	{"gocognit", "gocognit:", "//gocognit:ignore", each(exactly("//gocognit:ignore"))},
	{"gocyclo", "gocyclo:", "//gocyclo:ignore", each(readGocyclo)},
	{"godoclint", "godoclint:", "//godoclint:disable", each(readGodoclint)},
	{"gosec", "", "", readGosec},
	{"iface", "iface:", "//iface:ignore", each(readIface)},
	{"makezero", "nozero", "//nozero", readMakezero},
	{"nilerr", "lint:ignore", "//lint:ignore", each(readNilerr)},
	{"revive", "revive:", "", each(readRevive)},
	{"unused", "lint:", "", each(readUnused)},
}

// ForeignTools are the words that tell the comments of ForeignComments apart.
var ForeignTools = []string{"exhaustive", "exhaustruct", "ginkgo-linter", "gocognit", "gocyclo", "godoclint", "gosec", "iface", "lint", "nolint", "nosec", "nozero", "revive"}

// Readers lists Nolint and the linters that read comments of their own.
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
			for _, c := range form.find(g, gosecTags) {
				c.Reader, c.form = form.reader, cmp.Or(c.form, form.form)
				out = append(out, c)
			}
		}
		slices.SortStableFunc(out[start:], func(a, b Foreign) int { return int(a.Comment.Pos() - b.Comment.Pos()) })
	}
	return out
}

// ForeignComment is a suppression comment of another tool with all of its
// readers.
type ForeignComment struct {
	Comment *ast.Comment
	Group   *ast.CommentGroup
	// Form is how it starts, such as //nolint or #nosec, and Tool the one of
	// ForeignTools in it.
	Form, Tool string
	Readings   []Foreign
	// Checks are what a //lint:ignore or //lint:file-ignore names, also when it
	// has no reader here.
	Checks []string
	// AboutFile: it says so itself, wherever it stands.
	AboutFile bool
}

var lintRe = regexp.MustCompile(`^//lint:(file-)?ignore(?:\s+(\S+)|$)`)

// ForeignComments returns the comments of ParseForeign that hide something, and
// every other //lint:ignore and //lint:file-ignore, by position.
func ForeignComments(f *ast.File, gosecTags ...string) []ForeignComment {
	readings := map[*ast.Comment][]Foreign{}
	for _, r := range ParseForeign(f, gosecTags...) {
		if !r.Ends {
			readings[r.Comment] = append(readings[r.Comment], r)
		}
	}
	var out []ForeignComment
	for _, g := range f.Comments {
		for _, c := range g.List {
			fc := ForeignComment{Comment: c, Group: g, Readings: readings[c]}
			m := lintRe.FindStringSubmatch(c.Text)
			switch {
			case m != nil:
				fc.Form = "//lint:" + m[1] + "ignore"
			case len(fc.Readings) > 0:
				fc.Form = fc.Readings[0].form
			default:
				continue
			}
			if m != nil {
				fc.Checks, fc.AboutFile = listOf(m[2], ","), m[1] != ""
			}
			fc.Tool = toolOf(fc.Form)
			out = append(out, fc)
		}
	}
	return out
}

func toolOf(form string) string {
	if strings.HasPrefix(form, "#") {
		return "nosec" // gosec can be set to another tag
	}
	tool, _, _ := strings.Cut(strings.TrimPrefix(form, "//"), ":")
	return tool
}

// Except returns the comment as it is without what the tools read in it, and
// whether anything is left: one comment can hold those of several.
func (c ForeignComment) Except(tools []string) (ForeignComment, bool) {
	c.Readings = slices.DeleteFunc(slices.Clone(c.Readings), func(r Foreign) bool { return slices.Contains(tools, toolOf(r.form)) })
	if !slices.Contains(tools, c.Tool) {
		return c, true
	}
	if len(c.Readings) == 0 {
		return c, false
	}
	c.Form = c.Readings[0].form
	c.Tool, c.Checks = toolOf(c.Form), nil
	return c, true
}

// Without returns the comment groups of a file whose text makes the reader
// honor a comment, each with a copy that does not. A copy keeps every position
// and the shape of the comments: only letters are replaced.
func Without(f *ast.File, reader string) map[*ast.CommentGroup]*ast.CommentGroup {
	i := slices.IndexFunc(foreignForms, func(form foreignForm) bool { return form.reader == reader })
	form := foreignForms[i]
	var out map[*ast.CommentGroup]*ast.CommentGroup
	for _, g := range f.Comments {
		found := form.find(g, nil)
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
			b[i] = cmp.Or(m.with, 'x')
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
func tool(name string) []span { return []span{{from: 2, to: 2 + len(name)}} }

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
	return Foreign{Reason: strings.TrimSpace(reason), marks: []span{{from: at[2], to: at[3]}}}, true
}

func readExhaustive(text string) (Foreign, bool) {
	d, ok := ast.ParseDirective(token.NoPos, text)
	if !ok || d.Tool != "exhaustive" || d.Args != "" {
		return Foreign{}, false
	}
	hides := []string{"ignore", "ignore-default-case-required", "defrequire=0"}
	return Foreign{form: "//exhaustive:" + d.Name, marks: tool("exhaustive")}, slices.Contains(hides, d.Name)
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
	f := Foreign{Reason: reason, Others: except(names, "ignore"), marks: tool("exhaustruct")}
	if len(f.Others) > 0 {
		// The others keep their effect. Only commas can take the place of the
		// name: exhaustruct reports a name it does not know.
		f.marks = nil
		at := len("//exhaustruct:")
		for _, name := range names {
			if name == "ignore" {
				f.marks = append(f.marks, span{from: at, to: at + len(name), with: ','})
			}
			at += len(name) + 1
		}
	}
	return f, ok && slices.Contains(names, "ignore")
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
			f.marks = append(f.marks, span{from: i, to: i + len(prefix) - 1})
			f.form = cmp.Or(f.form, "//"+prefix+kind)
		}
		at += len(line) + 1
	}
	return f, len(f.marks) > 0
}

func readGocyclo(text string) (Foreign, bool) {
	name, ok := strings.CutPrefix(text, "//gocyclo:")
	return Foreign{marks: tool("gocyclo")}, ok && strings.TrimSpace(name) == "ignore"
}

var godoclintRe = regexp.MustCompile(`(?m)//godoclint:disable(?: *([^\r\n]+))?\r?$`)

func readGodoclint(text string) (Foreign, bool) {
	var f Foreign
	all := false
	for _, m := range godoclintRe.FindAllStringSubmatchIndex(text, -1) {
		// Without the first, a second one on the line would count.
		for at := m[0]; at < m[1]; {
			i := strings.Index(text[at:m[1]], "//godoclint:disable")
			if i < 0 {
				break
			}
			at += i + len("//")
			f.marks = append(f.marks, span{from: at, to: at + len("godoclint")})
		}
		if m[2] < 0 {
			all = true
			continue
		}
		f.Names = append(f.Names, listOf(text[m[2]:m[3]], " ")...)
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
		if !strings.Contains(c.Text, "gosec:disable") && !slices.ContainsFunc(tags, func(tag string) bool { return strings.Contains(c.Text, tag) }) {
			continue
		}
		text := strings.TrimSpace((&ast.CommentGroup{List: g.List[i:]}).Text())
		own := strings.TrimSpace((&ast.CommentGroup{List: g.List[i : i+1]}).Text())
		args, ownArgs, form, ok := "", "", "//gosec:disable", false
		for _, tag := range tags {
			if at := tagAt(own, tag); at >= 0 && !ok {
				// The rule IDs may follow in the next comments of the group.
				args, ownArgs, form, ok = text[strings.Index(text, tag)+len(tag):], own[at+len(tag):], tag, true
			}
		}
		if after, found := strings.CutPrefix(c.Text, "//gosec:disable"); found && !ok && (after == "" || after[0] == ' ') {
			args, ownArgs, ok = after, after, true
		}
		if !ok {
			continue
		}
		rules, why, _ := strings.Cut(args, "--")
		out = append(out, Foreign{Comment: c, form: form, Names: gosecRuleRe.FindAllString(rules, -1), Reason: gosecReason(ownArgs), Justified: strings.Trim(why, "- \t\n") != ""})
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
		return []Foreign{{Comment: c, Reason: strings.TrimSpace(strings.TrimLeft(reason, " :/-")), marks: []span{{from: at, to: at + len("nozero")}}}}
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
	return Foreign{Reason: strings.TrimSpace(strings.Join(fields[2:], " ")), Others: except(strings.Split(fields[1], ","), "nilerr"), marks: []span{{from: at, to: at + len("lint")}}}, true
}

var reviveRe = regexp.MustCompile(`^//[\s]*(revive:(enable|disable)(?:-(?:line|next-line))?)(?::([^\s]+))?[\s]*(?: (.+))?$`)

func readRevive(text string) (Foreign, bool) {
	m := reviveRe.FindStringSubmatch(text)
	if m == nil {
		return Foreign{}, false
	}
	return Foreign{form: "//" + m[1], Names: listOf(m[3], ","), Reason: strings.TrimSpace(m[4]), Ends: m[2] == "enable"}, true
}

func readUnused(text string) (Foreign, bool) {
	fields := strings.Split(strings.TrimPrefix(text, "//lint:"), " ")
	ok := strings.HasPrefix(text, "//lint:") && len(fields) > 1 &&
		(fields[0] == "ignore" || fields[0] == "file-ignore") && slices.Contains(strings.Split(fields[1], ","), "U1000")
	if !ok {
		return Foreign{}, false
	}
	return Foreign{form: "//lint:" + fields[0], Reason: strings.TrimSpace(strings.Join(fields[2:], " ")), Others: except(strings.Split(fields[1], ","), "U1000")}, true
}
