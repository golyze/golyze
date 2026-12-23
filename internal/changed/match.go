package changed

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"

	"github.com/golyze/golyze/internal/report"
)

// Match divides the findings on the working tree into those the change since
// the reference added and those that were there before. Every finding at the
// reference stands for one on the working tree, tried in this order:
//
//  1. the same rule on the line that the diff maps it to, the same message
//     first;
//  2. the same rule and message in the same file, renames followed, a line
//     with the same text first;
//  3. the same rule, message and text of the line anywhere, for code that
//     moved.
//
// So a finding whose numbers got worse is not an added one, and neither is
// one that the change moved.
func Match(diff *Diff, tree *Tree, now, before []report.Issue) (added, existing []report.Issue) {
	texts := lineTexts{}
	olds := make([]*finding, 0, len(before))
	for _, is := range before {
		file := is.Pos.Filename
		name, ok := relTo(tree.Path(tree.repo.Root), file)
		if !ok {
			name = filepath.ToSlash(tree.Original(file))
		}
		if extra, copied := tree.state.Extra[name]; ok && copied {
			name = extra.From // git tells nothing of its move
		}
		if ok && diff.hidden(tree.repo, name) {
			continue
		}
		olds = append(olds, &finding{rule: is.Rule, message: withoutNumbers(is.Text), file: name, line: is.Pos.Line, path: file, pathLine: is.Pos.Line})
	}
	news, resolved := make([]*finding, 0, len(now)), tree.resolver()
	for _, is := range now {
		f := &finding{rule: is.Rule, message: withoutNumbers(resolved(is.Text)), path: is.Pos.Filename, pathLine: is.Pos.Line}
		if name, ok := tree.repo.Rel(is.Pos.Filename); ok {
			f.file, f.line = diff.Old(name), diff.OldLine(name, is.Pos.Line)
		} else {
			f.file, f.line = filepath.ToSlash(is.Pos.Filename), is.Pos.Line
		}
		news = append(news, f)
	}
	type place struct {
		rule, message, file, text string
		line                      int
	}
	for _, key := range []func(f *finding) (place, bool){
		func(f *finding) (place, bool) {
			return place{rule: f.rule, message: f.message, file: f.file, line: f.line}, f.line > 0
		},
		func(f *finding) (place, bool) {
			return place{rule: f.rule, file: f.file, line: f.line}, f.line > 0
		},
		func(f *finding) (place, bool) {
			return place{rule: f.rule, message: f.message, file: f.file, text: texts.of(f)}, f.file != ""
		},
		func(f *finding) (place, bool) {
			return place{rule: f.rule, message: f.message, file: f.file}, f.file != ""
		},
		func(f *finding) (place, bool) {
			text := texts.of(f)
			return place{rule: f.rule, message: f.message, text: text}, text != ""
		},
	} {
		left := map[place][]*finding{}
		for _, f := range olds {
			if k, ok := key(f); ok && !f.matched {
				left[k] = append(left[k], f)
			}
		}
		for _, f := range news {
			if f.matched {
				continue
			}
			if k, ok := key(f); ok && len(left[k]) > 0 {
				f.matched, left[k][0].matched = true, true
				left[k] = left[k][1:]
			}
		}
	}
	for i, f := range news {
		if f.matched {
			existing = append(existing, now[i])
		} else {
			added = append(added, now[i])
		}
	}
	return added, existing
}

// finding is an issue placed where it is, or would be, at the reference.
type finding struct {
	rule, message string
	file          string // "" when the file was not there
	line          int    // 0 when the line was not there
	path          string // the file on disk that has the line
	pathLine      int
	matched       bool
}

// number matches a number that is not part of a name such as sha256.
var number = regexp.MustCompile(`\b[0-9]+\b`)

// withoutNumbers removes the numbers from a message: the complexity of a
// function that the change made worse is one, and its limit another.
func withoutNumbers(message string) string { return number.ReplaceAllString(message, "0") }

// lineTexts holds the lines of the files read, by path.
type lineTexts map[string][][]byte

// of returns the text of a finding's line without the space around it.
func (t lineTexts) of(f *finding) string {
	lines, ok := t[f.path]
	if !ok {
		if data, err := os.ReadFile(f.path); err == nil {
			lines = bytes.Split(data, []byte("\n"))
		}
		t[f.path] = lines
	}
	if f.pathLine < 1 || f.pathLine > len(lines) {
		return ""
	}
	return string(bytes.TrimSpace(lines[f.pathLine-1]))
}
