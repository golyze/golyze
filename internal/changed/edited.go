package changed

import (
	"bytes"
	"path/filepath"

	"github.com/rogpeppe/go-internal/diff"

	"github.com/golyze/golyze/internal/report"
)

// Edit is the text of a file on disk, and the one that findings are about.
type Edit struct{ Before, After []byte }

// Unknown returns the findings that are none of the known ones, which are
// about the files on disk, while edits by file name were made since. It
// matches them as Match does.
func Unknown(edits map[string]Edit, now, known []report.Issue) []report.Issue {
	texts, was := lineTexts{}, map[string][]int{}
	after := func(file string) string { return "after:" + file }
	for file, e := range edits {
		was[file] = oldLines(e.Before, e.After)
		texts[file], texts[after(file)] = bytes.Split(e.Before, []byte("\n")), bytes.Split(e.After, []byte("\n"))
	}
	olds, news := make([]*finding, 0, len(known)), make([]*finding, 0, len(now))
	for _, is := range known {
		olds = append(olds, &finding{rule: is.Rule, message: withoutNumbers(is.Text), decl: declIn(filepath.ToSlash(is.Pos.Filename), is.Place), file: is.Pos.Filename, line: is.Pos.Line, path: is.Pos.Filename, pathLine: is.Pos.Line})
	}
	for _, is := range now {
		f := &finding{rule: is.Rule, message: withoutNumbers(is.Text), decl: declIn(filepath.ToSlash(is.Pos.Filename), is.Place), file: is.Pos.Filename, line: is.Pos.Line, path: is.Pos.Filename, pathLine: is.Pos.Line}
		if lines, ok := was[f.file]; ok {
			f.path = after(f.file)
			f.line = 0
			if is.Pos.Line > 0 && is.Pos.Line <= len(lines) {
				f.line = lines[is.Pos.Line-1]
			}
		}
		news = append(news, f)
	}
	pair(news, olds, texts, nil)
	var out []report.Issue
	for i, f := range news {
		if !f.matched {
			out = append(out, now[i])
		}
	}
	return out
}

// oldLines returns, for each line of after, the one it was in before, or 0.
// Lines edited in place keep their numbers when no line was added or removed
// next to them.
func oldLines(before, after []byte) []int {
	n := bytes.Count(after, []byte("\n")) + 1
	out := make([]int, 0, n)
	old := 1
	var removed, added int
	inHunk := false
	replaced := func() {
		for i := range added {
			if added == removed {
				out = append(out, old-removed+i)
			} else {
				out = append(out, 0)
			}
		}
		removed, added = 0, 0
	}
	for line := range bytes.Lines(diff.Diff("before", before, "after", after)) {
		switch {
		case bytes.HasPrefix(line, []byte("@@ ")):
			replaced()
			inHunk = true
			h, err := parseHunk(string(bytes.TrimRight(line, "\n")))
			if err != nil {
				continue
			}
			for len(out) < h.newStart-1 {
				out = append(out, old)
				old++
			}
		case !inHunk: // the names of the files
		case line[0] == '-':
			old++
			removed++
		case line[0] == '+':
			added++
		case line[0] == ' ':
			replaced()
			out = append(out, old)
			old++
		}
	}
	replaced()
	for len(out) < n {
		out = append(out, old)
		old++
	}
	return out
}
