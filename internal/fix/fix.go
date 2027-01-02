// Package fix applies the fixes of findings to the text of files, and prints
// what they change.
package fix

import (
	"bytes"
	"fmt"
	"go/format"
	"io"
	"maps"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"
	"unicode"

	"github.com/rogpeppe/go-internal/diff"

	"github.com/golyze/golyze/internal/report"
)

// File is a file to change. Without Before it is a new one.
type File struct {
	Name          string
	Before, After []byte
	// Remove takes the file away. No After does not: a fix can leave a file
	// without text, which is then empty.
	Remove bool
	// ReadOnly has it changed also when nobody can write it.
	ReadOnly bool
}

// Pass is fixes that were applied together.
type Pass struct {
	// Files are those that change, by name.
	Files []File
	// Made are the edits made for each fix, or nil for one that was not applied.
	Made [][]report.Edit
	// Lost are the comments that each fix deletes along with what it changes.
	Lost [][]string

	taken map[string]edits // all of them, by file
}

// Make applies fixes to the text of files, which read returns, each fix
// wholly or not at all. A fix without edits in Made was not applied: it meets the
// edits of an earlier one, to be found again in the changed code, or changes
// nothing.
//
// Edits that two fixes share, such as an added import, are made once. A fix
// after which a //golyze:ignore would cover other code is not applied, nor one
// that with the fixes before it imports a package twice.
func Make(read func(name string) ([]byte, error), fixes []*report.Fix) (*Pass, error) {
	var err error
	texts, comments, taken := map[string][]byte{}, map[string]*Text{}, map[string]edits{}
	ends, sources := map[string]*lines{}, map[string]*source{}
	imported := map[string]*Imported{}
	ids := map[string]report.TextID{}
	made, lost := make([][]report.Edit, len(fixes)), make([][]string, len(fixes))
	for i, f := range fixes {
		for _, e := range f.Edits {
			if _, ok := texts[e.File]; !ok {
				if texts[e.File], err = read(e.File); err != nil {
					return nil, err
				}
				comments[e.File], ends[e.File] = ParseText(texts[e.File]), newLines(texts[e.File])
				sources[e.File] = &source{src: texts[e.File]}
				imported[e.File] = ParseImported(texts[e.File])
				ids[e.File] = report.IDOf(texts[e.File])
			}
			if e.Of != ids[e.File] {
				return nil, fmt.Errorf("%s: a finding is about another text of the file; run golyze again, with --no-cache if that does not help", e.File)
			}
			if e.End > len(texts[e.File]) {
				return nil, fmt.Errorf("%s: a fix ends outside the file", e.File)
			}
		}
		var es []report.Edit
		covers := true
		for name, in := range f.ByFile() {
			kept, ok := comments[name].Keep(in)
			kept = ends[name].fit(kept)
			es, covers = append(es, kept...), covers && ok && comments[name].coversSame(kept)
		}
		changes := slices.ContainsFunc(es, func(e report.Edit) bool { return string(texts[e.File][e.Start:e.End]) != e.Text })
		if covers && changes && !twice(imported, taken, es) && take(taken, es) {
			made[i] = es
			for name, in := range f.ByFile() {
				lost[i] = append(lost[i], sources[name].lost(in)...)
			}
		}
	}
	files := make([]File, len(taken))
	var wg sync.WaitGroup
	sem := make(chan struct{}, runtime.GOMAXPROCS(0))
	for i, name := range slices.Sorted(maps.Keys(taken)) {
		wg.Go(func() {
			sem <- struct{}{}
			defer func() { <-sem }()
			before := texts[name]
			files[i] = File{Name: name, Before: before, After: Formatted(before, taken[name].apply(before))}
		})
	}
	wg.Wait()
	files = slices.DeleteFunc(files, func(f File) bool { return bytes.Equal(f.Before, f.After) })
	changed := map[string]bool{}
	for _, f := range files {
		changed[f.Name] = true
	}
	for i, f := range fixes {
		if !slices.ContainsFunc(f.Edits, func(e report.Edit) bool { return changed[e.File] }) {
			made[i] = nil
		}
	}
	return &Pass{Files: files, Made: made, Lost: lost, taken: taken}, nil
}

// Formatted returns after, formatted when gofmt accepts before: only code
// that it accepts is kept so. Not when it would sort another import under a
// //golyze:ignore. A file is accepted in spite of \r\n line ends, which it
// keeps: a checkout on Windows can have them in every file.
func Formatted(before, after []byte) []byte {
	lf, crlf := []byte("\n"), []byte("\r\n")
	if n := bytes.Count(before, crlf); n > 0 && n == bytes.Count(before, lf) {
		text := bytes.ReplaceAll(after, crlf, lf)
		if f := Formatted(bytes.ReplaceAll(before, crlf, lf), text); !bytes.Equal(f, text) {
			return bytes.ReplaceAll(f, lf, crlf)
		}
		return after
	}
	if f, err := format.Source(before); err != nil || !bytes.Equal(f, before) {
		return after
	}
	if f, err := format.Source(after); err == nil && sameBelow(after, f) {
		return f
	}
	return after
}

// edits are edits of one file, by place. Those of different fixes neither
// overlap nor touch.
type edits []report.Edit

// take adds the edits of a fix to those of the fixes before it, unless one of
// them meets an edit of another fix. Two that only touch meet too: whether
// text belongs before or after another insertion at the same place, or inside
// or outside a replacement next to it, is not known.
//
// A bracket that two fixes add at one place is no shared edit: each has its
// other half elsewhere, as in F(F(x, 1), 2) for x.F(1).F(2).
func take(taken map[string]edits, fix []report.Edit) bool {
	var add []report.Edit
	half := false
	for _, e := range fix {
		same, meets := taken[e.File].find(e)
		if meets && !same {
			return false
		}
		if !same {
			add = append(add, e)
		} else if e.Start == e.End && !balanced(e.Text) {
			half = true
		}
	}
	// The variants of a package report one fix twice, which has both halves.
	if half && len(add) > 0 {
		return false
	}
	for _, e := range add {
		at := taken[e.File]
		// After the edits of this fix at the same place.
		i := sort.Search(len(at), func(i int) bool { return at[i].Start > e.Start })
		taken[e.File] = slices.Insert(at, i, e)
	}
	return true
}

// balanced reports whether text has as many closing brackets as opening ones. One
// in a string counts too, which only leaves a fix to the next pass.
func balanced(text string) bool {
	return strings.Count(text, "(") == strings.Count(text, ")") &&
		strings.Count(text, "[") == strings.Count(text, "]") &&
		strings.Count(text, "{") == strings.Count(text, "}")
}

// find reports whether e is one of the edits, and whether it touches one.
func (s edits) find(e report.Edit) (same, meets bool) {
	i := sort.Search(len(s), func(i int) bool { return s[i].End >= e.Start })
	for ; i < len(s) && s[i].Start <= e.End; i++ {
		if s[i] == e {
			return true, true
		}
		meets = true
	}
	return false, meets
}

func (s edits) apply(before []byte) []byte {
	var out bytes.Buffer
	at := 0
	for _, e := range s {
		out.Write(before[at:e.Start])
		out.WriteString(e.Text)
		at = e.End
	}
	out.Write(before[at:])
	return out.Bytes()
}

// WriteDiff writes the changes as a unified diff that `git apply -p1` and
// `patch -p1` read. Without -p1, git guesses it from the paths, and guesses
// wrong for a directory named like the one it runs in. name gives the
// slash-separated path to print for a file.
func WriteDiff(w io.Writer, files []File, name func(string) string) error {
	for _, f := range files {
		n := name(f.Name)
		d := diff.Diff(quote("a/"+n), f.Before, quote("b/"+n), f.After)
		// Its first line repeats the names as a command.
		_, d, _ = bytes.Cut(d, []byte("\n"))
		if _, err := w.Write(d); err != nil {
			return err
		}
	}
	return nil
}

// quote writes a path as git does in the header of a diff: in quotes when it
// has characters that could end the line or that a terminal acts on, and with
// a tab after a space, which could be the start of a time stamp.
func quote(path string) string {
	if !strings.ContainsFunc(path, func(r rune) bool { return !unicode.IsPrint(r) || r == '"' || r == '\\' || r == unicode.ReplacementChar }) {
		if strings.Contains(path, " ") {
			path += "\t"
		}
		return path
	}
	var b strings.Builder
	b.WriteByte('"')
	for _, c := range []byte(path) {
		switch {
		case c == '"' || c == '\\':
			b.WriteByte('\\')
			b.WriteByte(c)
		case c < ' ' || c > '~':
			fmt.Fprintf(&b, `\%03o`, c)
		default:
			b.WriteByte(c)
		}
	}
	b.WriteByte('"')
	return b.String()
}
