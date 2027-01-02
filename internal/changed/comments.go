package changed

import (
	"bytes"
	"cmp"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/golyze/golyze/internal/baseline"
	"github.com/golyze/golyze/internal/suppress"
)

// Changed returns the names, relative to the working tree's top, of the files
// that the change added, edited or renamed.
func (d *Diff) Changed() []string { return slices.Sorted(maps.Keys(d.files)) }

// Removed returns the names at the reference of the files that the change
// edited, renamed or removed.
func (d *Diff) Removed() []string {
	names := maps.Clone(d.gone)
	for _, f := range d.files {
		if f.old != "" {
			names[f.old] = true
		}
	}
	return slices.Sorted(maps.Keys(names))
}

// Moved is a file of the tree as the working tree has it, relative to its
// top, with the directory to name its package by.
type Moved struct{ File, Dir string }

// Now returns where the working tree has files of the tree, without those
// that the change removed.
func (t *Tree) Now(diff *Diff, files []string) []Moved {
	renamed := map[string]string{}
	for now, f := range diff.files {
		if f.old != "" && f.old != now {
			renamed[f.old] = now
		}
	}
	var out []Moved
	for _, file := range files {
		name, ok := t.name(file)
		if !ok {
			continue
		}
		now := name
		// git tells nothing of the move of a file that it ignores.
		if extra, ok := t.state.Extra[name]; ok {
			now = extra.From
		} else if to, ok := renamed[name]; ok {
			now = to
		}
		if diff.gone[now] || diff.hidden(t.repo, now) {
			continue
		}
		m := Moved{File: now, Dir: path.Dir(name)}
		// A package that moved is named where it is; one that a file left
		// for another package, where it was.
		in := func(name string) string { return filepath.Join(t.repo.Root, filepath.FromSlash(path.Dir(name))) }
		if now != name && !hasGoFile(in(name)) && !hasGoFile(t.Path(in(now))) {
			m.Dir = path.Dir(now)
		}
		out = append(out, m)
	}
	return out
}

// Suppression is a comment that hides findings, or can.
type Suppression struct {
	File         string // absolute
	Line, Column int
	Text         string
	// Of are the analyzers that read the comment by themselves. golyze does not know
	// whether one runs and goes by it. Without any, it is a comment of golyze.
	Of []string
	in string // see finding
}

// NewSuppressions returns the suppression comments that the change added to
// files, which are absolute names among changed, the files that the change added
// or edited. A comment that moved or was renamed with its code is not added, as
// with findings. Those of golangci-lint and staticcheck hide nothing: they are findings of
// golyze/foreign-suppression. rules are the names of the rules that the repository adds.
//
// All of changed is matched before files narrows the result: a comment that
// stayed in another file would otherwise stand for an added one.
//
// renamed returns the text of a file, named as it was at ref, with the IDs that rules
// have now: a comment with another name for the same rule is not added either.
func (r *Repo) NewSuppressions(ref Reference, diff *Diff, changed, files, rules []string, renamed func(name string, data []byte) []byte) ([]Suppression, error) {
	texts := lineTexts{}
	var news, olds []*finding
	var found []Suppression
	wanted := false
	for _, file := range changed {
		name, ok := r.Rel(file)
		if !ok {
			continue
		}
		data, err := os.ReadFile(file)
		if err != nil {
			return nil, err
		}
		texts[file] = bytes.Split(data, []byte("\n"))
		for _, s := range suppressionsIn(file, data, rules) {
			found = append(found, s)
			wanted = wanted || slices.Contains(files, file)
			news = append(news, commentAt(s, texts[file], finding{file: diff.Old(name), line: diff.OldLine(name, s.Line), path: file}))
		}
	}
	if !wanted {
		return nil, nil
	}
	names := slices.DeleteFunc(diff.Removed(), func(n string) bool { return !strings.HasSuffix(n, ".go") })
	contents, err := r.contents(ref, names)
	if err != nil {
		return nil, err
	}
	for i, name := range names {
		data := renamed(name, contents[i])
		key := ref.Commit + ":" + name
		texts[key] = bytes.Split(data, []byte("\n"))
		for _, s := range suppressionsIn(name, data, rules) {
			olds = append(olds, commentAt(s, texts[key], finding{file: name, line: s.Line, path: key}))
		}
	}
	pair(news, olds, texts, diff.apart)
	if err := diff.apart.failed(); err != nil {
		return nil, err
	}
	var added []Suppression
	for i, f := range news {
		if !f.matched && slices.Contains(files, found[i].File) {
			added = append(added, found[i])
		}
	}
	slices.SortFunc(added, func(a, b Suppression) int {
		return cmp.Or(strings.Compare(a.File, b.File), a.Line-b.Line, a.Column-b.Column)
	})
	return added, nil
}

// contents returns what files were at ref, as a checkout has them. One git
// reads them all: a process for each file took 20 seconds on 1500 files. It
// gives them as stored, so one that is no Go then, such as one that git-crypt
// encrypts, is read again through the filters.
func (r *Repo) contents(ref Reference, names []string) ([][]byte, error) {
	var ask strings.Builder
	for _, name := range names {
		if !strings.Contains(name, "\n") {
			ask.WriteString(ref.Commit + ":" + name + "\n")
		}
	}
	out, err := r.git(call{stdin: strings.NewReader(ask.String())}, "cat-file", "--batch")
	if err != nil {
		return nil, err
	}
	contents := make([][]byte, len(names))
	for i, name := range names {
		var data []byte
		if !strings.Contains(name, "\n") {
			// "<hash> blob <size>\n<content>\n"
			header, rest, _ := bytes.Cut(out, []byte("\n"))
			fields := bytes.Fields(header)
			size := -1
			if len(fields) == 3 {
				size, err = strconv.Atoi(string(fields[2]))
			}
			if err != nil || size < 0 || size >= len(rest) {
				return nil, fmt.Errorf("git cat-file: unexpected output %q for %s", header, name)
			}
			data, out = rest[:size], rest[size+1:]
		}
		if _, err := parser.ParseFile(token.NewFileSet(), name, data, parser.PackageClauseOnly); err != nil {
			data, err = r.git(call{env: []string{"GIT_LFS_SKIP_SMUDGE=1"}}, "cat-file", "--filters", ref.Commit+":"+name)
			if err != nil {
				return nil, err
			}
		}
		contents[i] = data
	}
	return contents, nil
}

// commentAt completes the finding that stands for a comment. A comment on a
// line of its own is known by the line it stands above too, and a moved copy
// of it is not the same for being in the same file: it covers other code.
func commentAt(s Suppression, lines [][]byte, f finding) *finding {
	f.message, f.pathLine, f.in = withoutNumbers(s.Text), s.Line, s.in
	if s.Line <= len(lines) {
		first, _, _ := strings.Cut(s.Text, "\n")
		f.alone = bytes.HasPrefix(bytes.TrimSpace(lines[s.Line-1]), []byte(strings.TrimSpace(first)))
	}
	f.wholeFile = strings.HasPrefix(s.Text, "//golyze:ignore-file")
	return &f
}

// suppressionsIn returns the comments of a file that hide findings, or can.
func suppressionsIn(name string, data []byte, rules []string) []Suppression {
	fset := token.NewFileSet()
	// What parses of a broken file still has its comments.
	f, _ := parser.ParseFile(fset, name, data, parser.ParseComments|parser.SkipObjectResolution)
	if f == nil {
		return nil
	}
	valid := map[int]bool{} // the offsets of the comments that suppress
	for _, c := range suppress.Parse(fset, f) {
		if len(c.Problems) == 0 {
			valid[c.Pos.Offset] = true
		}
	}
	of := map[*ast.Comment][]string{}
	for _, c := range suppress.ForeignComments(f) {
		_, of[c.Comment], _ = c.Split(rules)
	}
	decls := baseline.DeclsOf(fset, f, name)
	var out []Suppression
	for _, g := range f.Comments {
		for _, c := range g.List {
			if p := fset.PositionFor(c.Pos(), false); valid[p.Offset] || len(of[c]) > 0 {
				out = append(out, Suppression{File: name, Line: p.Line, Column: p.Column, Text: c.Text, Of: of[c], in: decls.At(p.Line, p.Column)})
			}
		}
	}
	return out
}
