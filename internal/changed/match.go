package changed

import (
	"bytes"
	"fmt"
	"go/parser"
	"go/token"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/golyze/golyze/internal/baseline"
	"github.com/golyze/golyze/internal/lazyregexp"
	"github.com/golyze/golyze/internal/linters"
	"github.com/golyze/golyze/internal/report"
	"github.com/golyze/golyze/internal/suppress"
)

// Match divides the findings on the working tree into those the change since
// the reference added and those that were there before. Every finding at the
// reference stands for one on the working tree, tried in this order:
//
//  1. the same rule and message in the same declaration of the package, on the
//     line that the diff maps it to first, then on one with the same text;
//  2. the same rule on the line that the diff maps it to, the same message
//     first;
//  3. the same rule, message and text of the line in the same file, renames
//     followed;
//  4. the same rule and message in the same declaration;
//  5. the same rule, message and text of the line anywhere, for code that
//     moved;
//  6. for init, _ and what is outside all declarations, the same rule, message
//     and text of the line in the same package;
//  7. the same rule and text of the line in the same declaration, when the change renamed
//     or moved the declaration or renamed something on the line: a message can also have
//     what the rule makes of a name, such as the one that it suggests.
//
// So a finding whose numbers got worse is not an added one, and neither is
// one that the change moved. unchecked reports whether now has nothing of a file
// because the run does not check it: a finding whose code such a file still
// has did not move, so step 5 does not try it. In another declaration, the text of the line has to be
// the same: otherwise one violation that was fixed would make up for another one that
// was added. That also holds for a declaration or package that was renamed or moved,
// whose old name is taken for the new one in messages and lines. The declaration comes first
// because the baseline counts by it: of two lines with the same text, the one that a
// change records has to be the added one. A golyze/foreign-suppression is known by its
// comment, as in NewSuppressions: its message follows the findings under it. One that
// is left after these steps goes through pairEdited.
//
// Suppressed findings, which now and before have too, take part and are in neither result.
// An old finding that got a //golyze:ignore comment is still there, so it stands for no
// other one. In each step, one that a comment covers on both sides, or on neither, comes
// first. When the change took out the comment of a finding, that one is added unless an
// old finding is left that golyze reported: in a second round, such findings go through
// the steps again, with only those.
//
// When the change lacks commits of the reference, none of these steps takes a finding in
// code that only they wrote for one in code that the change wrote; see
// divergence.standsFor.
//
// text returns a file of the reference as its lines are to be compared: with the new
// IDs of the rules that a comment on the line of a finding names.
func Match(diff *Diff, edits *Edits, tree *Tree, now, before []report.Issue, unchecked func(name string) bool, text func(name string, data []byte) []byte) (added, existing []report.Issue, err error) {
	texts, kept := lineTexts{}, edits.kept(unchecked)
	message := func(text string) string { return withoutNumbers(string(edits.text([]byte(text)))) }
	olds := make([]*finding, 0, len(before))
	for _, is := range before {
		file := is.Pos.Filename
		name, ok := tree.name(file)
		if extra, copied := tree.state.Extra[name]; ok && copied {
			name = extra.From // git tells nothing of its move
		}
		if ok && diff.hidden(tree.repo, name) {
			continue
		}
		olds = append(olds, &finding{rule: is.Rule, message: message(edits.paths.message(is.Text)), decl: declIn(name, is.Place), in: is.Place.Decl, file: name, line: is.Pos.Line, path: file, pathLine: is.Pos.Line, suppressed: is.Suppressed, code: !report.AboutGolyze(is.Linter, is.Rule)})
		if ok {
			olds[len(olds)-1].edited = func(data []byte) []byte { return edits.oldText(text(name, data)) }
		}
		if f := olds[len(olds)-1]; ok && is.Place.Decl != "" {
			was := place{path.Dir(name), is.Place.ExternalTest, is.Place.Decl}
			f.unfiled, f.kept = was.unfiled(), kept(name, was, texts.line(f))
		}
		texts.foreign(olds[len(olds)-1], is)
	}
	news, resolved := make([]*finding, 0, len(now)), tree.resolver()
	for _, is := range now {
		f := &finding{rule: is.Rule, message: message(resolved(is.Text)), in: is.Place.Decl, path: is.Pos.Filename, pathLine: is.Pos.Line, edited: edits.text, suppressed: is.Suppressed, code: !report.AboutGolyze(is.Linter, is.Rule)}
		if name, ok := tree.repo.Rel(is.Pos.Filename); ok {
			f.file, f.line = diff.Old(name), diff.OldLine(name, is.Pos.Line)
			if is.Place.Decl != "" {
				was, moved := edits.before(name, is.Place)
				f.decl, f.unfiled, f.moved = was.String(), was.unfiled(), moved
			}
		} else {
			f.file, f.line = filepath.ToSlash(is.Pos.Filename), is.Pos.Line
		}
		texts.foreign(f, is)
		news = append(news, f)
	}
	match := func(news, olds []*finding) {
		pair(news, olds, texts, diff.apart)
		texts.pairEdited(news, olds, diff.apart)
		texts.pairRenamed(news, olds, edits.names, diff.apart)
	}
	match(news, olds)
	var uncovered []*finding
	for _, f := range news {
		if f.was != nil && f.was.suppressed && !f.suppressed {
			f.matched, f.was = false, nil
			uncovered = append(uncovered, f)
		}
	}
	if len(uncovered) > 0 {
		match(uncovered, slices.DeleteFunc(slices.Clone(olds), func(f *finding) bool { return f.suppressed }))
	}
	if err := diff.apart.failed(); err != nil {
		return nil, nil, err
	}
	for i, f := range news {
		switch {
		case f.suppressed:
		case f.matched:
			existing = append(existing, now[i])
		default:
			added = append(added, now[i])
		}
	}
	return added, existing, nil
}

// declIn names the declaration of a finding in a file, or is empty.
func declIn(file string, p report.Place) string {
	if p.Decl == "" {
		return ""
	}
	return place{path.Dir(file), p.ExternalTest, p.Decl}.String()
}

func (p place) String() string { return fmt.Sprintf("%s %t %s", p.dir, p.test, p.decl) }

// unfiled names a declaration without the file, when its name has one, and is
// empty for the others.
func (p place) unfiled() string {
	name, _, found := strings.Cut(p.decl, baseline.FileMark)
	if !found {
		return ""
	}
	p.decl = name
	return p.String()
}

// name returns what the working tree calls a file or directory of the tree,
// relative to its top. It reports false for one outside the repository, with
// its absolute name.
func (t *Tree) name(file string) (string, bool) {
	if name, ok := relTo(t.Path(t.repo.Root), file); ok {
		if t.links != nil {
			name = t.links().forGit(name)
		}
		return name, true
	}
	return filepath.ToSlash(t.Original(file)), false
}

// pair marks what each old finding or comment stands for among the new ones.
func pair(news, olds []*finding, texts lineTexts, apart *divergence) {
	type key struct {
		rule, message, decl, file, text string
		line                            int
	}
	for _, of := range []func(f *finding) (key, bool){
		func(f *finding) (key, bool) {
			return key{rule: f.rule, message: f.message, decl: f.decl, file: f.file, line: f.line}, f.decl != "" && f.line > 0
		},
		func(f *finding) (key, bool) {
			return key{rule: f.rule, message: f.message, decl: f.decl, text: texts.of(f)}, f.decl != ""
		},
		func(f *finding) (key, bool) {
			return key{rule: f.rule, message: f.message, file: f.file, line: f.line}, f.line > 0
		},
		func(f *finding) (key, bool) {
			return key{rule: f.rule, file: f.file, line: f.line}, f.line > 0
		},
		func(f *finding) (key, bool) {
			return key{rule: f.rule, message: f.message, file: f.file, text: texts.of(f)}, f.file != ""
		},
		func(f *finding) (key, bool) {
			if f.decl != "" {
				return key{rule: f.rule, message: f.message, decl: f.decl}, !f.alone && !f.moved
			}
			return key{rule: f.rule, message: f.message, file: f.file}, f.file != "" && !f.alone // a comment
		},
		func(f *finding) (key, bool) {
			text := texts.of(f)
			return key{rule: f.rule, message: f.message, text: text}, text != "" && texts.portable(f) && !f.kept
		},
		// The name of init, of _ and of what is outside all declarations has
		// the file, which is another one after a split by platform.
		func(f *finding) (key, bool) {
			text := texts.of(f)
			return key{rule: f.rule, message: f.message, decl: f.unfiled, text: text}, f.unfiled != "" && text != "" && texts.portable(f)
		},
	} {
		left := map[key][]*finding{}
		for _, f := range olds {
			if k, ok := of(f); ok && !f.matched {
				left[k] = append(left[k], f)
			}
		}
		for _, f := range news {
			if f.matched {
				continue
			}
			if k, ok := of(f); ok {
				left[k] = f.takeOne(left[k], apart)
			}
		}
	}
}

// takeOne marks f and the first of the old ones that can stand for it, and returns the
// rest. One that is suppressed as f is comes first.
func (f *finding) takeOne(olds []*finding, apart *divergence) []*finding {
	for _, suppressed := range []bool{f.suppressed, !f.suppressed} {
		for i, old := range olds {
			if old.suppressed == suppressed && apart.standsFor(old, f) {
				f.take(old)
				copy(olds[1:], olds[:i])
				return olds[1:]
			}
		}
	}
	return olds
}

func (f *finding) take(old *finding) {
	f.matched, old.matched = true, true
	f.was = old
}

// finding is an issue placed where it is, or would be, at the reference.
type finding struct {
	rule, message string
	decl          string // see declIn
	in            string // the name that its declaration has where the finding is
	unfiled       string // see place.unfiled
	file          string // "" when the file was not there
	line          int    // 0 when the line was not there
	path          string // the file on disk that has the line
	pathLine      int
	edited        func(data []byte) []byte // what path is read as, if not nil
	matched       bool
	was           *finding // what stands for it, of one in the working tree
	moved         bool     // decl was renamed or moved
	kept          bool     // of the reference: a file that was not checked has its code
	suppressed    bool     // a //golyze:ignore comment covers it
	code          bool     // it is about code, and not about a comment
	// Of a suppression comment: see commentAt.
	alone, wholeFile bool
}

// foreign completes a finding about a comment of another tool as commentAt does
// those of golyze's comments.
func (t lineTexts) foreign(f *finding, is report.Issue) {
	if is.Rule != linters.ForeignSuppression {
		return
	}
	line := t.line(f)
	at := min(max(is.Pos.Column-1, 0), len(line))
	f.message = withoutNumbers(string(bytes.TrimSpace(line[at:])))
	f.alone = len(bytes.TrimSpace(line[:at])) == 0
	f.wholeFile = is.WholeFile
}

// pairEdited marks the comments of other tools that pair left and that name no more
// than one did in the same declaration. The code at the comment has to be the same:
// otherwise one that was removed would stand for one added elsewhere in the
// declaration.
func (t lineTexts) pairEdited(news, olds []*finding, apart *divergence) {
	type key struct{ decl, code string }
	files := map[string]map[int][]foreignComment{}
	find := func(f *finding) (k key, c foreignComment, ok bool) {
		if f.matched || f.rule != linters.ForeignSuppression || f.decl == "" {
			return key{}, foreignComment{}, false
		}
		if files[f.path] == nil {
			files[f.path] = foreignByLine(bytes.Join(t[f.path], []byte("\n")))
		}
		// New names in an old line move its columns, so they do not tell which
		// of several comments it is.
		at := files[f.path][f.pathLine]
		if len(at) != 1 {
			return key{}, foreignComment{}, false
		}
		k = key{f.decl, at[0].code}
		if f.alone {
			k.code += "\n" + string(t.below(f))
		}
		return k, at[0], true
	}
	type candidate struct {
		*finding
		comment foreignComment
	}
	var added []*finding
	for _, f := range news {
		if _, _, ok := find(f); ok {
			added = append(added, f)
		}
	}
	if len(added) == 0 {
		return
	}
	left := map[key][]candidate{}
	for _, f := range olds {
		if k, c, ok := find(f); ok {
			left[k] = append(left[k], candidate{f, c})
		}
	}
	for _, f := range added {
		k, c, _ := find(f)
		for _, old := range left[k] {
			if !old.matched && c.Within(old.comment.ForeignComment) && apart.standsFor(old.finding, f) {
				f.take(old.finding)
				break
			}
		}
	}
}

// pairRenamed marks the findings that pair left, by their line, in a declaration that the
// change renamed or moved, and on a line on which it renamed something.
func (t lineTexts) pairRenamed(news, olds []*finding, names names, apart *divergence) {
	type key struct{ rule, decl, text string }
	keyOf := func(f *finding) key { return key{f.rule, f.decl, t.of(f)} }
	standing := names.standing()
	var added []*finding
	for _, f := range news {
		if !f.matched && f.decl != "" && (f.moved || len(names) > 0 && standing(t.of(f))) {
			added = append(added, f)
		}
	}
	if len(added) == 0 {
		return
	}
	left := map[key][]*finding{}
	for _, f := range olds {
		if !f.matched && f.decl != "" {
			left[keyOf(f)] = append(left[keyOf(f)], f)
		}
	}
	for _, f := range added {
		k := keyOf(f)
		left[k] = f.takeOne(left[k], apart)
	}
}

// foreignComment is a comment of another tool with the code on its lines.
type foreignComment struct {
	suppress.ForeignComment
	code string
}

// foreignByLine returns the comments of other tools in a file by the line on which
// they start.
func foreignByLine(data []byte) map[int][]foreignComment {
	out := map[int][]foreignComment{}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "", data, parser.ParseComments|parser.SkipObjectResolution)
	if err != nil {
		return out
	}
	for _, c := range suppress.ForeignComments(f) {
		start, end := fset.PositionFor(c.Comment.Pos(), false), fset.PositionFor(suppress.CommentEnd(fset.File(c.Comment.Pos()), c.Comment), false)
		before := data[start.Offset-start.Column+1 : start.Offset]
		after, _, _ := bytes.Cut(data[end.Offset:], []byte("\n"))
		code := string(bytes.TrimSpace(before)) + "\n" + string(bytes.TrimSpace(after))
		out[start.Line] = append(out[start.Line], foreignComment{c, code})
	}
	return out
}

// closing matches a line that only closes what stands above it.
var closing = lazyregexp.New(`^[})\]][})\]();,]*\s*(//.*)?$`)

// number matches a number that is not part of a name such as sha256.
var number = lazyregexp.New(`\b[0-9]+\b`)

// withoutNumbers removes the numbers from a message: the complexity of a
// function that the change made worse is one, and its limit another.
func withoutNumbers(message string) string { return number.Get().ReplaceAllString(message, "0") }

// lineTexts holds the lines of the files read, by path.
type lineTexts map[string][][]byte

// of returns the text of a finding's line without the space around it, and of
// the line below a comment that stands alone. Of a finding about code, it leaves out a
// //golyze:ignore comment behind the code, which can have come or gone with the change.
func (t lineTexts) of(f *finding) string {
	text := string(bytes.TrimSpace(t.line(f)))
	if at := strings.Index(text, suppress.Prefix); f.code && at > 0 {
		text = strings.TrimSpace(text[:at])
	}
	if f.alone {
		text += "\n" + string(t.below(f))
	}
	return text
}

// below returns the line under a comment without the space around it. A comment
// that does not cover its file is about the code after any empty lines.
func (t lineTexts) below(f *finding) []byte {
	lines := t[f.path]
	for i := f.pathLine; i > 0 && i < len(lines); i++ {
		if line := bytes.TrimSpace(lines[i]); len(line) > 0 || f.wholeFile {
			return line
		}
	}
	return nil
}

// portable reports, after of has read the file of a finding, whether it can be
// the one of another file. A comment
// that covers its file covers other code there, and one with nothing but the
// end of a block or of the file under it has no code to be known by.
// Code can start after a closing bracket, as in `} else {`.
func (t lineTexts) portable(f *finding) bool {
	switch {
	case f.wholeFile:
		return false
	case !f.alone:
		return true
	}
	below := t.below(f)
	return len(below) > 0 && !closing.Get().Match(below)
}

// line returns a finding's line, or nothing when the file does not have it.
func (t lineTexts) line(f *finding) []byte {
	lines, ok := t[f.path]
	if !ok {
		if data, err := os.ReadFile(f.path); err == nil {
			if f.edited != nil {
				data = f.edited(data)
			}
			lines = bytes.Split(data, []byte("\n"))
		}
		t[f.path] = lines
	}
	if f.pathLine < 1 || f.pathLine > len(lines) {
		return nil
	}
	return lines[f.pathLine-1]
}
