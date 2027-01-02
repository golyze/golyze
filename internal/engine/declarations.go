package engine

import (
	"bytes"
	"crypto/sha256"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/golyze/golyze/internal/lazyregexp"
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
	grouped  sync.Map // file name → func() map[int]int, its groups
	placed   sync.Map // *token.File → *declaringFile
}

// declaringFile is what at needs of a file, so that it does no more than look
// the line up for each of the thousands of names in an API.
type declaringFile struct {
	base string
	// directives: a //line directive can give a declaration a second position.
	directives bool
	// groups: by the line of a name in a const, var or type group, the line
	// that opens the group, whose doc comment documents the name too.
	groups map[int]int
	marks  []atomic.Pointer[string] // by line, what commentsAt returns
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
		df.groups = d.groups(f.Name())
	}
	got, _ := d.placed.LoadOrStore(f, df)
	return got.(*declaringFile)
}

// directive reports whether a line has a //line directive.
func directive(line []byte) bool {
	return bytes.HasPrefix(line, []byte("//line ")) || bytes.Contains(line, []byte("/*line "))
}

// groups returns what declaringFile.groups holds. A file can have a token.File
// for each package that reads it, so it is read once.
func (d *declarations) groups(file string) map[int]int {
	groups, _ := d.grouped.LoadOrStore(file, sync.OnceValue(func() map[int]int {
		// Parsing every referenced file made cached runs measurably slower, and
		// few have a mark above a group.
		if !d.markedGroup(file) {
			return nil
		}
		return groupLines(file, d.lines(file))
	}))
	return groups.(func() map[int]int)()
}

// markedGroup reports whether a line that opens a group can have marks.
func (d *declarations) markedGroup(file string) bool {
	for i, l := range d.lines(file) {
		if opensGroup(l) && d.commentsAt(token.Position{Filename: file, Line: i + 1}) != "" {
			return true
		}
	}
	return false
}

// opensGroup reports whether a line can open a const, var or type group.
func opensGroup(line []byte) bool {
	line = bytes.TrimLeft(line, " \t")
	for _, keyword := range []string{"const", "var", "type"} {
		if rest, ok := bytes.CutPrefix(line, []byte(keyword)); ok {
			rest = bytes.TrimLeft(rest, " \t")
			return len(rest) > 0 && (rest[0] == '(' || rest[0] == '/')
		}
	}
	return false
}

// groupLines reads the groups at the top of a file: no other package refers to
// what a function declares.
func groupLines(name string, lines [][]byte) map[int]int {
	fset := token.NewFileSet()
	// A file with an error still gives the declarations that could be read.
	f, _ := parser.ParseFile(fset, name, bytes.Join(lines, []byte("\n")), parser.SkipObjectResolution)
	if f == nil {
		return nil
	}
	out := map[int]int{}
	line := func(pos token.Pos) int { return fset.PositionFor(pos, false).Line }
	for _, decl := range f.Decls {
		g, ok := decl.(*ast.GenDecl)
		if !ok || !g.Lparen.IsValid() {
			continue
		}
		add := func(name *ast.Ident) {
			if at := line(name.Pos()); at != line(g.Pos()) {
				out[at] = line(g.Pos())
			}
		}
		for _, spec := range g.Specs {
			switch spec := spec.(type) {
			case *ast.ValueSpec:
				for _, n := range spec.Names {
					add(n)
				}
			case *ast.TypeSpec:
				add(spec.Name)
			}
		}
	}
	return out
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
			if line, ok := df.groups[at.Line]; ok {
				opens := at
				opens.Line = line
				// Kept apart: a mark that moves from the group to one of its
				// names says something else.
				if group := d.commentsAt(opens); group != "" {
					s = group + "\x01" + s
				}
			}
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
var mark = lazyregexp.New(`^(?:/[/*]\w|(?:/[/*]|\*)?\s*(?:[@+#]\S|nolint\b|[^\s:]+:|[^\s.]+(?:\s*\*/)?$))`)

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
		marked = len(bytes.Trim(l, "/* \t")) > 0 && (marked || mark.Get().Match(l))
		if marked {
			out.Write(l)
			out.WriteByte('\n')
		}
	}
	line := all[at.Line-1]
	for _, start := range []string{"//", "/*"} {
		if i := bytes.Index(line, []byte(start)); i >= 0 && mark.Get().Match(line[i:]) {
			out.Write(line[i:])
		}
	}
	return out.String()
}

// shownDeclaration is a line of a package of the graph that declares something.
type shownDeclaration struct {
	Pkg, File string
	Line      int
	// Source is a hash of the file up to the line and with it. The text of the
	// line alone does not tell: an identical one can take its place.
	Source string
}

// shown returns the line that declares obj, without the package, when it has
// one of the numbers in lines.
func (d *declarations) shown(obj types.Object, lines map[int]bool) (shownDeclaration, bool) {
	at, written := d.fset.PositionFor(obj.Pos(), false), d.fset.PositionFor(obj.Pos(), true)
	if !lines[at.Line] && !lines[written.Line] {
		return shownDeclaration{}, false
	}
	return shownDeclaration{File: filepath.Base(at.Filename), Line: at.Line, Source: d.upTo(at.Filename, at.Line)}, true
}

// still reports whether s is where it was. The source says so without a check of
// its package, which can have been checked before s was recorded or after.
func (d *declarations) still(dir string, s shownDeclaration) bool {
	source := d.upTo(filepath.Join(dir, s.File), s.Line)
	return source != "" && source == s.Source
}

// upTo returns a hash of the first n lines of a file, or "" when it has fewer
// or cannot be read.
func (d *declarations) upTo(file string, n int) string {
	all := d.lines(file)
	if n < 1 || n > len(all) {
		return ""
	}
	sum := sha256.Sum256(bytes.Join(all[:n], []byte("\n")))
	return string(sum[:])
}

// lineNumber matches a number that can be a line: one that is not a part of a
// name, or that follows "L" or "line".
var lineNumber = lazyregexp.New(`(?i)(?:^|[^\pL\pN_]|\bL|\bline)([0-9]+)\b`)

// linesShown returns the numbers in findings of Go rules that can be lines.
func linesShown(issues []report.Issue, unshown []Unshown) map[int]bool {
	lines := map[int]bool{}
	add := func(text string) {
		for _, m := range lineNumber.Get().FindAllStringSubmatch(text, -1) {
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
