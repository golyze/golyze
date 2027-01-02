package changed

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Diff maps the lines of the working tree to those of the reference. Names
// are slash-separated and relative to the working tree's top.
type Diff struct {
	files map[string]*fileDiff // by the name in the working tree
	gone  map[string]bool      // names at the reference that the change removed
	moves *moves               // see Repo.movesTo
	// apart is nil when the change is known to have all commits of the reference.
	apart *divergence
}

type fileDiff struct {
	old   string // the name at the reference; empty for a new file
	hunks []hunk
}

// hunk replaces oldN lines with newN lines, from line newStart on.
type hunk struct{ oldN, newStart, newN int }

// Empty reports whether no Go or assembly file was added, edited, renamed or removed.
func (d *Diff) Empty() bool { return len(d.files) == 0 && len(d.gone) == 0 }

// Old returns the name that a file of the working tree had at the reference,
// or "" when it was not there.
func (d *Diff) Old(file string) string {
	if f := d.files[file]; f != nil {
		return f.old
	}
	return file
}

// same reports whether a file at the reference is in the working tree as it was, by the
// same name.
func (d *Diff) same(old string) bool { return !d.gone[old] && d.files[old] == nil }

// hidden reports whether a file at the reference is still there, but not in
// the working tree, as in a sparse checkout. Findings in it say nothing about
// the change, and would stand for new ones elsewhere.
func (d *Diff) hidden(r *Repo, name string) bool {
	if d.gone[name] {
		return false
	}
	_, err := os.Lstat(filepath.Join(r.Root, name))
	return errors.Is(err, fs.ErrNotExist)
}

// OldLine returns the line at the reference that a line of the working tree
// was, or 0 when the change added or edited it.
func (d *Diff) OldLine(file string, line int) int {
	f := d.files[file]
	if f == nil {
		return line
	}
	if f.old == "" {
		return 0
	}
	shift := 0
	for _, h := range f.hunks {
		if line < h.newStart {
			break
		}
		if line < h.newStart+h.newN {
			return 0
		}
		shift += h.oldN - h.newN
	}
	return line + shift
}

// replaced returns the lines of the reference that the change replaced with others, of
// which line is one: their file, the first, and the one after the last.
func (d *Diff) replaced(file string, line int) (old string, from, to int) {
	f := d.files[file]
	if f == nil {
		return file, line, line + 1
	}
	shift := 0
	for _, h := range f.hunks {
		if line < h.newStart {
			break
		}
		if line < h.newStart+h.newN {
			from := h.newStart + shift
			return f.old, from, from + h.oldN
		}
		shift += h.oldN - h.newN
	}
	return f.old, line + shift, line + shift + 1
}

// keeps reports whether a line of the reference is still in the working tree, where it was.
func (d *Diff) keeps(old string, line int) bool {
	f := d.files[old]
	if f == nil || f.old != old {
		f = nil
		for _, other := range d.files {
			if other.old == old {
				f = other
				break
			}
		}
	}
	if f == nil {
		return d.same(old)
	}
	shift := 0
	for _, h := range f.hunks {
		from := h.newStart + shift
		if line < from {
			break
		}
		if line < from+h.oldN {
			return false
		}
		shift += h.oldN - h.newN
	}
	return true
}

// Fork returns where the change started and what it did from there on, when it lacks
// commits of the reference. Otherwise it returns nil, and also when golyze cannot tell where
// that was.
func (d *Diff) Fork() (*Fork, *Diff, error) {
	if !d.apart.sides() {
		return nil, nil, d.apart.failed()
	}
	return d.apart.fork, d.apart.own, nil
}

// parseDiff reads what git diff --raw --patch -z prints: the changed files,
// with NUL after each field, an empty field, and the patches.
func parseDiff(out []byte) (*Diff, error) {
	d := &Diff{files: map[string]*fileDiff{}, gone: map[string]bool{}}
	next := func() string {
		field, rest, _ := bytes.Cut(out, []byte{0})
		out = rest
		return string(field)
	}
	for field := next(); field != ""; field = next() {
		// ":<mode> <mode> <hash> <hash> <status>"
		parts := strings.Fields(field)
		if len(parts) != 5 || field[0] != ':' {
			return nil, fmt.Errorf("git diff: unexpected line %q", field)
		}
		name := next()
		switch parts[4][0] {
		case 'A', 'T': // T: such as a symbolic link that became a file
			d.files[name] = &fileDiff{}
		case 'D':
			d.gone[name] = true
		case 'R':
			d.gone[name] = true
			d.files[next()] = &fileDiff{old: name}
		case 'M':
			d.files[name] = &fileDiff{old: name}
		}
	}
	var f *fileDiff
	header := false
	for line := range bytes.Lines(out) {
		switch {
		case bytes.HasPrefix(line, []byte("diff --git ")):
			f, header = nil, true
		case header && bytes.HasPrefix(line, []byte("+++ ")):
			name, err := patchName(strings.TrimSuffix(string(line[len("+++ "):]), "\n"))
			if err != nil {
				return nil, err
			}
			f = d.files[name]
		case bytes.HasPrefix(line, []byte("@@ ")):
			header = false
			h, err := parseHunk(string(line))
			if err != nil {
				return nil, err
			}
			if f != nil {
				f.hunks = append(f.hunks, h)
			}
		}
	}
	return d, nil
}

// patchName reads the file name of a "+++" line, which git quotes as C does
// when it has special characters, and ends with a tab when it has a space.
func patchName(s string) (string, error) {
	s = strings.TrimSuffix(s, "\t")
	if strings.HasPrefix(s, `"`) {
		q, err := strconv.Unquote(s)
		if err != nil {
			return "", fmt.Errorf("git diff: unexpected file name %s", s)
		}
		s = q
	}
	return strings.TrimPrefix(s, "b/"), nil
}

// parseHunk reads "@@ -<start>[,<lines>] +<start>[,<lines>] @@".
func parseHunk(line string) (hunk, error) {
	parts := strings.Fields(line)
	if len(parts) < 4 || parts[3] != "@@" {
		return hunk{}, fmt.Errorf("git diff: unexpected line %q", line)
	}
	_, oldN, err := parseRange(parts[1], "-")
	if err != nil {
		return hunk{}, err
	}
	start, newN, err := parseRange(parts[2], "+")
	if err != nil {
		return hunk{}, err
	}
	if newN == 0 {
		start++ // git names the line before a deletion
	}
	return hunk{oldN: oldN, newStart: start, newN: newN}, nil
}

func parseRange(s, sign string) (start, n int, err error) {
	a, b, counted := strings.Cut(strings.TrimPrefix(s, sign), ",")
	n = 1
	if start, err = strconv.Atoi(a); err == nil && counted {
		n, err = strconv.Atoi(b)
	}
	if err != nil {
		return 0, 0, fmt.Errorf("git diff: unexpected range %q", s)
	}
	return start, n, nil
}
