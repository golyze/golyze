// Package fix applies the fixes of findings to the text of files, and prints
// what they change.
package fix

import (
	"bytes"
	"fmt"
	"go/format"
	"io"
	"maps"
	"os"
	"slices"
	"sort"
	"strings"
	"unicode"

	"github.com/rogpeppe/go-internal/diff"

	"github.com/golyze/golyze/internal/report"
)

// File is a file that fixes change.
type File struct {
	Name          string
	Before, After []byte
}

// Apply reads the files that the fixes change and applies the fixes to their
// text, each fix wholly or not at all. It returns the files by name and the
// number of fixes left out because they meet the edits of an earlier one, to
// be found again in the changed code.
//
// Edits that two fixes share, such as an added import, are made once.
func Apply(fixes []*report.Fix) (files []File, left int, err error) {
	taken := map[string]edits{}
	for _, f := range fixes {
		if !take(taken, f.Edits) {
			left++
		}
	}
	for _, name := range slices.Sorted(maps.Keys(taken)) {
		before, err := os.ReadFile(name)
		if err != nil {
			return nil, 0, err
		}
		after, err := taken[name].apply(before)
		if err != nil {
			return nil, 0, fmt.Errorf("%s: %w", name, err)
		}
		// Only code that gofmt accepts is kept so.
		if formatted, err := format.Source(before); err == nil && bytes.Equal(formatted, before) {
			if formatted, err = format.Source(after); err == nil {
				after = formatted
			}
		}
		if !bytes.Equal(before, after) {
			files = append(files, File{Name: name, Before: before, After: after})
		}
	}
	return files, left, nil
}

// edits are edits of one file, by place. Those of different fixes neither
// overlap nor touch.
type edits []report.Edit

// take adds the edits of a fix to those of the fixes before it, unless one of
// them meets an edit of another fix. Two that only touch meet too: whether
// text belongs before or after another insertion at the same place, or inside
// or outside a replacement next to it, is not known.
func take(taken map[string]edits, fix []report.Edit) bool {
	var add []report.Edit
	for _, e := range fix {
		same, meets := taken[e.File].find(e)
		if meets && !same {
			return false
		}
		if !same {
			add = append(add, e)
		}
	}
	for _, e := range add {
		at := taken[e.File]
		// After the edits of this fix at the same place.
		i := sort.Search(len(at), func(i int) bool { return at[i].Start > e.Start })
		taken[e.File] = slices.Insert(at, i, e)
	}
	return true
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

func (s edits) apply(before []byte) ([]byte, error) {
	var out bytes.Buffer
	at := 0
	for _, e := range s {
		if e.End > len(before) {
			return nil, fmt.Errorf("the file changed while golyze ran")
		}
		out.Write(before[at:e.Start])
		out.WriteString(e.Text)
		at = e.End
	}
	out.Write(before[at:])
	return out.Bytes(), nil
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
