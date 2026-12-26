package engine

import (
	"bytes"
	"crypto/sha256"
	"go/token"
	"go/types"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/golyze/golyze/internal/report"
)

// declarations describes where objects are declared, for the hash of what a
// package refers to when a Go rule asks for positions in its dependencies.
//
// The line is left out. Most edits move the declarations below them, and with
// the line in it, every importer of the file would be checked again. Rules use
// the line to show it (see linesShown), or to find what is written there.
type declarations struct {
	fset *token.FileSet
	read func(string) ([]byte, error)
	// comments: a rule reads files, so the marks in the comments of a
	// declaration count.
	comments bool
	files    sync.Map // file name → func() [][]byte, its lines
	placed   sync.Map // *token.File → *declaringFile
}

// declaringFile is what at needs of a file, so that it does no more than look
// the line up for each of the thousands of names in an API.
type declaringFile struct {
	base string
	// directives: a //line directive can give a declaration a second position.
	directives bool
	marks      []atomic.Pointer[string] // by line, what commentsAt returns
}

// fileOf reads no file of the standard library: the types that golyze ships
// name files of the machine that built them, so only a run that checks the
// source would find the comments. They change only with the toolchain, which is
// in the key of every entry (buildKey).
func (d *declarations) fileOf(f *token.File, std bool) *declaringFile {
	if df, ok := d.placed.Load(f); ok {
		return df.(*declaringFile)
	}
	df := &declaringFile{base: filepath.Base(f.Name()), directives: !std}
	if d.comments && !std {
		df.marks = make([]atomic.Pointer[string], f.LineCount()+1)
		df.directives = slices.ContainsFunc(d.lines(f.Name()), directive)
	}
	got, _ := d.placed.LoadOrStore(f, df)
	return got.(*declaringFile)
}

// directive reports whether a line has a //line directive.
func directive(line []byte) bool {
	return bytes.HasPrefix(line, []byte("//line ")) || bytes.Contains(line, []byte("/*line "))
}

// at appends to b what describes the declaration at pos, which std says is in
// the standard library.
func (d *declarations) at(b []byte, pos token.Pos, std bool) []byte {
	f := d.fset.File(pos)
	if f == nil {
		return append(b, '-')
	}
	df, at := d.fileOf(f, std), f.PositionFor(pos, false)
	b = append(b, df.base...)
	b = strconv.AppendInt(append(b, ':'), int64(at.Column), 10)
	if df.directives {
		if written := f.PositionFor(pos, true); written.Filename != at.Filename || written.Column != at.Column {
			b = append(append(b, ' '), filepath.Base(written.Filename)...)
			b = strconv.AppendInt(append(b, ':'), int64(written.Column), 10)
		}
	}
	b = append(b, ' ')
	if at.Line < len(df.marks) {
		marks := df.marks[at.Line].Load()
		if marks == nil {
			s := d.commentsAt(at)
			marks = &s
			df.marks[at.Line].Store(marks)
		}
		b = append(b, *marks...)
	}
	return append(b, 0)
}

// lines returns the lines of a file, or none when it cannot be read.
func (d *declarations) lines(file string) [][]byte {
	lines, _ := d.files.LoadOrStore(file, sync.OnceValue(func() [][]byte {
		src, err := d.read(file)
		if err != nil {
			return nil
		}
		return bytes.Split(src, []byte("\n"))
	}))
	return lines.(func() [][]byte)()
}

// mark matches a comment line that says something to a tool, such as
// a directive, @contextcheck(...), Deprecated: ... or a word alone. Prose is
// left out: with it, each edit of the text above a function checked all that
// use the function again.
var mark = regexp.MustCompile(`^(?:/[/*]\w|(?:/[/*]|\*)?\s*(?:[@+#]\S|nolint\b|[^\s:]+:|[^\s.]+(?:\s*\*/)?$))`)

// commentsAt returns the marks in the comment lines directly above a
// declaration and in the comment at the end of its line. A line of code that
// looks like one costs a check too many when it changes.
func (d *declarations) commentsAt(at token.Position) string {
	all := d.lines(at.Filename)
	if at.Line > len(all) {
		return ""
	}
	var above [][]byte
	block := false
	for i := at.Line - 2; i >= 0; i-- {
		l := bytes.TrimSpace(all[i])
		block = block || bytes.HasSuffix(l, []byte("*/"))
		if !block && !bytes.HasPrefix(l, []byte("//")) {
			break
		}
		block = block && !bytes.Contains(l, []byte("/*"))
		above = append(above, l)
	}
	var out strings.Builder
	marked := false
	for _, l := range slices.Backward(above) {
		// The text of a mark goes on up to an empty line.
		marked = len(bytes.Trim(l, "/* \t")) > 0 && (marked || mark.Match(l))
		if marked {
			out.Write(l)
			out.WriteByte('\n')
		}
	}
	line := all[at.Line-1]
	for _, start := range []string{"//", "/*"} {
		if i := bytes.Index(line, []byte(start)); i >= 0 && mark.Match(line[i:]) {
			out.Write(line[i:])
		}
	}
	return out.String()
}

// shownDeclaration is a line of a package of the graph that declares something.
type shownDeclaration struct {
	Pkg, File string
	Line      int
	Text      string
	// Above is a hash of what is above the line, when a //line directive there
	// can give it another number.
	Above string
}

// shown returns the line that declares obj, without the package, when it has
// one of the numbers in lines.
func (d *declarations) shown(obj types.Object, lines map[int]bool) (shownDeclaration, bool) {
	at, written := d.fset.PositionFor(obj.Pos(), false), d.fset.PositionFor(obj.Pos(), true)
	if !lines[at.Line] && !lines[written.Line] {
		return shownDeclaration{}, false
	}
	s := shownDeclaration{File: filepath.Base(at.Filename), Line: at.Line}
	above := slices.ContainsFunc(d.lines(at.Filename), directive)
	s.Text, s.Above = d.line(at.Filename, at.Line, above || written.Line != at.Line)
	return s, true
}

// still reports whether s is where it was. Its text says so without a check of
// its package, which can have been checked before s was recorded or after.
func (d *declarations) still(dir string, s shownDeclaration) bool {
	text, above := d.line(filepath.Join(dir, s.File), s.Line, s.Above != "")
	return text != "" && text == s.Text && above == s.Above
}

// line returns the text of a line, and with above a hash of the lines above.
func (d *declarations) line(file string, n int, above bool) (text, hash string) {
	all := d.lines(file)
	if n < 1 || n > len(all) {
		return "", ""
	}
	if above {
		sum := sha256.Sum256(bytes.Join(all[:n-1], []byte("\n")))
		hash = string(sum[:])
	}
	return string(all[n-1]), hash
}

// lineNumber matches a number that can be a line: one that is not a part of a
// name, or that follows "L" or "line".
var lineNumber = regexp.MustCompile(`(?i)(?:^|[^\pL\pN_]|\bL|\bline)([0-9]+)\b`)

// linesShown returns the numbers in findings of Go rules that can be lines.
func linesShown(issues []report.Issue, unshown []Unshown) map[int]bool {
	lines := map[int]bool{}
	add := func(text string) {
		for _, m := range lineNumber.FindAllStringSubmatch(text, -1) {
			if n, err := strconv.Atoi(m[1]); err == nil {
				lines[n] = true
			}
		}
	}
	for _, is := range issues {
		if is.Linter == "local" {
			add(is.Text)
		}
	}
	for _, u := range unshown {
		if strings.HasPrefix(u.Rule, "local/") {
			add(u.Text)
		}
	}
	return lines
}
