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
	// Reader is Nolint, or the name of the linter that reads the comment by
	// itself.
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
	// Ends: the comment hides nothing, and ends what an earlier one hides.
	Ends bool

	// form is how the comment starts, if not as foreignForm.form.
	form string
}

type foreignForm struct {
	reader string
	// word is in the text of every comment that read finds. The search for it
	// is what most comments cost.
	word string
	// form is how the comments start, but for those with a Foreign.form.
	form string
	read func(g *ast.CommentGroup) []Foreign
}

func (form foreignForm) find(g *ast.CommentGroup) []Foreign {
	if !slices.ContainsFunc(g.List, func(c *ast.Comment) bool { return strings.Contains(c.Text, form.word) }) {
		return nil
	}
	return form.read(g)
}

// foreignForms are the suppression comments of golangci-lint and of its
// linters, by reader. Left out are the comments that tell a linter
// what the code does or what to check, such as //bodyclose:handled,
// //exhaustruct:optional and //exhaustive:enforce: they correct what the linter
// knows, and keep their effect on one that a repository adds.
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

// gosecTag is the tag gosec looks for by default.
const gosecTag = "#nosec"

// ParseForeign returns the suppression comments of other tools in a file
// parsed with its comments, by position and then by reader. It goes by their
// text: one that stands where its reader does not look, such as a
// //gocyclo:ignore inside a function, is among them.
func ParseForeign(f *ast.File) []Foreign {
	var out []Foreign
	for _, g := range f.Comments {
		start := len(out)
		for _, form := range foreignForms {
			for _, c := range form.find(g) {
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
func ForeignComments(f *ast.File) []ForeignComment {
	readings := map[*ast.Comment][]Foreign{}
	for _, r := range ParseForeign(f) {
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

// NolintLines returns the lines of code that golangci-lint takes a //nolint on a line of
// its own to be for: what starts on the next line in the same column, bodies included.
func NolintLines(fset *token.FileSet, f *ast.File, c *ast.Comment) (Lines, bool) {
	tf := fset.File(c.Pos())
	at := func(p token.Pos) token.Position { return tf.PositionFor(p, false) }
	next := at(c.End()).Line + 1
	if next >= tf.LineCount() {
		return Lines{}, false // code on the last line has no body below it
	}
	for _, n := range startingIn(f, tf.LineStart(next), tf.LineStart(next+1)) {
		if at(n.Pos()).Column == at(c.Pos()).Column {
			return Lines{next, at(n.End()).Line}, true
		}
	}
	return Lines{}, false
}

func toolOf(form string) string {
	if strings.HasPrefix(form, "#") {
		return "nosec"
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

// Within reports whether the comment starts as another one does and is for no more
// linters and checks than that.
func (c ForeignComment) Within(other ForeignComment) bool {
	return c.Form == other.Form && subset(c.Checks, other.Checks) && !slices.ContainsFunc(c.Readings, func(r Foreign) bool {
		return !slices.ContainsFunc(other.Readings, r.within)
	})
}

func (f Foreign) within(other Foreign) bool {
	switch {
	case len(other.Names) == 0 && (f.Reader == other.Reader || other.Reader == Nolint):
		return true
	case f.Reader == other.Reader:
		return len(f.Names) > 0 && subset(f.Names, other.Names)
	}
	// contextcheck reads a //nolint by itself.
	return other.Reader == Nolint && subset([]string{f.Reader}, other.Names)
}

func subset(names, of []string) bool {
	return !slices.ContainsFunc(names, func(name string) bool {
		return !slices.ContainsFunc(of, func(n string) bool { return strings.EqualFold(n, name) })
	})
}

// each reads the comments of a group one by one.
func each(read func(text string) (Foreign, bool)) func(*ast.CommentGroup) []Foreign {
	return func(g *ast.CommentGroup) []Foreign {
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

func exactly(text string) func(string) (Foreign, bool) {
	return func(s string) (Foreign, bool) { return Foreign{}, s == text }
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

var nolintRe = regexp.MustCompile(`^nolint( |:|$)`)

// readNolint takes what stands before a second // as the list of linters, as
// golangci-lint does. No linters means all of them.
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

var contextcheckRe = regexp.MustCompile(`^//\s?nolint:`)

func readContextcheck(text string) (Foreign, bool) {
	if !contextcheckRe.MatchString(text) || !strings.Contains(text, "contextcheck") {
		return Foreign{}, false
	}
	_, reason, _ := strings.Cut(text[2:], "//")
	return Foreign{Reason: strings.TrimSpace(reason)}, true
}

func readExhaustive(text string) (Foreign, bool) {
	d, ok := ast.ParseDirective(token.NoPos, text)
	if !ok || d.Tool != "exhaustive" || d.Args != "" {
		return Foreign{}, false
	}
	hides := []string{"ignore", "ignore-default-case-required", "defrequire=0"}
	return Foreign{form: "//exhaustive:" + d.Name}, slices.Contains(hides, d.Name)
}

func readExhaustruct(text string) (Foreign, bool) {
	rest, ok := strings.CutPrefix(text, "//exhaustruct:ignore")
	_, reason := cutSpace(rest)
	return Foreign{Reason: strings.TrimSpace(reason)}, ok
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
	return Foreign{Reason: reason}, ok && slices.Contains(strings.Split(list, ","), "ignore")
}

var ginkgolinterKinds = []string{
	"ignore-len-assert-warning", "ignore-nil-assert-warning", "ignore-err-assert-warning",
	"ignore-compare-assert-warning", "ignore-async-assert-warning",
	"ignore-focus-container-warning", "ignore-type-compare-warning",
}

func readGinkgolinter(text string) (Foreign, bool) {
	const prefix = "ginkgo-linter:"
	for line := range strings.SplitSeq(text, "\n") {
		s := strings.TrimPrefix(strings.TrimPrefix(line, "//"), "/*")
		s = strings.TrimSpace(strings.TrimSuffix(s, "*/"))
		if kind, ok := strings.CutPrefix(s, prefix); ok && slices.Contains(ginkgolinterKinds, kind) {
			return Foreign{form: "//" + prefix + kind}, true
		}
	}
	return Foreign{}, false
}

func readGocyclo(text string) (Foreign, bool) {
	name, ok := strings.CutPrefix(text, "//gocyclo:")
	return Foreign{}, ok && strings.TrimSpace(name) == "ignore"
}

var godoclintRe = regexp.MustCompile(`(?m)//godoclint:disable(?: *([^\r\n]+))?\r?$`)

func readGodoclint(text string) (Foreign, bool) {
	var f Foreign
	all := godoclintRe.FindAllStringSubmatch(text, -1)
	for _, m := range all {
		if m[1] == "" {
			return Foreign{}, true
		}
		f.Names = append(f.Names, listOf(m[1], " ")...)
	}
	return f, len(all) > 0
}

var gosecRuleRe = regexp.MustCompile(`G\d{3}`)

// readGosec follows gosec's findNoSecDirective, which reads a group as one
// text. gosec stops at the first comment it finds; those after it in the group
// are listed too, because they would count if it were gone.
func readGosec(g *ast.CommentGroup) []Foreign {
	var out []Foreign
	for i, c := range g.List {
		if !strings.Contains(c.Text, "gosec:disable") && !strings.Contains(c.Text, gosecTag) {
			continue
		}
		text := strings.TrimSpace((&ast.CommentGroup{List: g.List[i:]}).Text())
		own := strings.TrimSpace((&ast.CommentGroup{List: g.List[i : i+1]}).Text())
		args, ownArgs, form, ok := "", "", "//gosec:disable", false
		if at := tagAt(own, gosecTag); at >= 0 {
			// The rule IDs may follow in the next comments of the group.
			args, ownArgs, form, ok = text[strings.Index(text, gosecTag)+len(gosecTag):], own[at+len(gosecTag):], gosecTag, true
		}
		if after, found := strings.CutPrefix(c.Text, "//gosec:disable"); found && !ok && (after == "" || after[0] == ' ') {
			args, ownArgs, ok = after, after, true
		}
		if !ok {
			continue
		}
		rules, _, _ := strings.Cut(args, "--")
		out = append(out, Foreign{Comment: c, form: form, Names: gosecRuleRe.FindAllString(rules, -1), Reason: gosecReason(ownArgs)})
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
	return Foreign{Names: listOf(names, ",")}, ok && (limited || rest == "")
}

var nozeroRe = regexp.MustCompile(`^\s*nozero\b`)

// readMakezero looks at the start of a group only, as makezero does.
func readMakezero(g *ast.CommentGroup) []Foreign {
	if !nozeroRe.MatchString(g.Text()) {
		return nil
	}
	for _, c := range g.List {
		text := (&ast.CommentGroup{List: []*ast.Comment{c}}).Text()
		if !nozeroRe.MatchString(text) {
			continue // a directive, which is no part of the group's text
		}
		_, reason, _ := strings.Cut(text, "nozero")
		return []Foreign{{Comment: c, Reason: strings.TrimSpace(strings.TrimLeft(reason, " :/-"))}}
	}
	return nil
}

func readNilerr(text string) (Foreign, bool) {
	body, ok := strings.CutPrefix(text, "//")
	fields := strings.Split(strings.TrimSpace(body), " ")
	if !ok || len(fields) < 3 || fields[0] != "lint:ignore" || !slices.Contains(strings.Split(fields[1], ","), "nilerr") {
		return Foreign{}, false
	}
	return Foreign{Reason: strings.TrimSpace(strings.Join(fields[2:], " "))}, true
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
	return Foreign{form: "//lint:" + fields[0], Reason: strings.TrimSpace(strings.Join(fields[2:], " "))}, true
}
