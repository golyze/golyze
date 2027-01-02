package changed

import (
	"bytes"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/golyze/golyze/internal/baseline"
	"github.com/golyze/golyze/internal/report"
)

// divergence tells the code that only the revision has from code that the change renamed,
// moved or edited, when the change lacks commits of the revision. What those commits added
// looks like the old form of any similar code that the change added. Its methods take a nil
// one for a change that has all commits, and ask git nothing before there is a doubt.
type divergence struct {
	repo *Repo
	ref  Reference

	known bool
	fork  *Fork // nil when the change has all commits, or golyze cannot tell where it started
	// own is what differs from the fork in the working tree, and theirs at the revision.
	own, theirs *Diff
	// had has the code that the change has or had at some time, by directory.
	had map[string]map[code]bool
	// files are those at the revision, as far as they were asked for.
	files map[string]*theirFile
	// err is the first failure of a method that cannot return it.
	err error
}

// code is a line of a declaration, or without the line the declaration. Without a
// declaration, it is a file or a line anywhere in it.
type code struct {
	in   place
	line string
}

// theirFile is a file at the revision, with the declarations of each line.
type theirFile struct {
	lines []string
	decls map[int][]place
}

// sides finds out where the two parted. It reports whether they did.
func (d *divergence) sides() bool {
	if d == nil || d.err != nil {
		return false
	}
	if !d.known {
		d.known = true
		if d.fork, d.err = d.repo.Fork(d.ref); d.fork != nil && d.err == nil {
			if d.own, d.err = d.repo.diffTree(d.fork.Reference); d.err == nil {
				d.theirs, d.err = d.repo.diff(call{}, d.fork.Commit, d.ref.Commit)
			}
		}
	}
	return d.fork != nil && d.err == nil
}

// failed returns the error that kept an answer from being right.
func (d *divergence) failed() error {
	if d == nil {
		return nil
	}
	return d.err
}

// standsFor reports whether an old finding or comment can be what a new one was.
func (d *divergence) standsFor(was, now *finding) bool {
	// git also takes a line for the same when both sides added a function with it to the end
	// of a file.
	if now.line != 0 && now.line == was.line && now.file == was.file && now.in == was.in || !d.sides() {
		return true
	}
	name, ok := d.repo.Rel(now.path)
	if !ok || d.sameLine(was.file, was.line, name, now.pathLine) {
		return true
	}
	f := d.file(was.file)
	if was.line < 1 || was.line > len(f.lines) {
		return true
	}
	line := strings.TrimSpace(f.lines[was.line-1])
	for _, in := range f.decls[was.line] {
		if d.changeHad(code{in, line}) {
			return true
		}
	}
	return len(f.decls[was.line]) == 0 && d.changeHad(code{wholeFile(was.file), line})
}

// became reports whether the change can have made one declaration of another.
func (d *divergence) became(was, now *unit) bool {
	return !d.sides() || d.sameLine(was.file, was.first(), now.file, now.first()) || d.changeHad(code{in: was.at})
}

// forget takes from diff the renames of files that the change never had.
func (d *divergence) forget(diff *Diff) error {
	for name, f := range diff.files {
		if f.old == "" || f.old == name || !d.sides() {
			continue
		}
		from := d.own.Old(name)
		if (from == "" || !d.theirs.gone[from]) && !d.changeHad(code{in: wholeFile(f.old)}) {
			diff.files[name] = &fileDiff{}
		}
	}
	return d.err
}

// sameLine reports whether a line of the revision and one of the working tree can come from
// one line of the fork: the revision left its line alone, the change did and the revision
// edited or moved that line, or both edited the same.
func (d *divergence) sameLine(theirs string, theirLine int, own string, ownLine int) bool {
	if d.theirs.OldLine(theirs, theirLine) != 0 {
		return true
	}
	if line := d.own.OldLine(own, ownLine); line != 0 {
		// A line that the revision still has is the old form of this one itself.
		return !d.theirs.keeps(d.own.Old(own), line)
	}
	a, aFrom, aTo := d.theirs.replaced(theirs, theirLine)
	b, bFrom, bTo := d.own.replaced(own, ownLine)
	return a == b && max(aFrom, bFrom) < min(aTo, bTo)
}

// first returns the line on which a declaration starts after its comment.
func (u *unit) first() int {
	for i, line := range u.lines {
		if !strings.HasPrefix(line, "//") {
			return u.numbers[i]
		}
	}
	return u.span.From.Line
}

// wholeFile stands for a file and what is outside all declarations in it.
func wholeFile(name string) place { return place{dir: path.Dir(name), decl: baseline.OfFile(name)} }

func (d *divergence) file(name string) *theirFile {
	if f := d.files[name]; f != nil {
		return f
	}
	f := &theirFile{decls: map[int][]place{}}
	if d.files == nil {
		d.files = map[string]*theirFile{}
	}
	d.files[name] = f
	contents, err := d.repo.contents(d.ref, []string{name})
	if err != nil {
		d.err = err
		return f
	}
	f.lines = strings.Split(string(contents[0]), "\n")
	for _, u := range declarationsOf(name, contents[0]) {
		for _, n := range u.numbers {
			f.decls[n] = append(f.decls[n], u.at)
		}
	}
	return f
}

// declarationsOf returns the units of a file that are no imports.
func declarationsOf(name string, data []byte) []*unit {
	if path.Ext(name) != ".go" {
		return nil
	}
	var out []*unit
	for _, u := range unitsOf(name, name, data) {
		if !u.imported {
			out = append(out, u)
		}
	}
	return out
}

// changeHad reports whether the fork, a commit of the change or the working tree has the
// code. The commits count because the revision can have the first of them as one commit of
// its own, as after a squash merge, and the later ones rename what is in it.
func (d *divergence) changeHad(c code) bool {
	all, ok := d.had[c.in.dir]
	if !ok {
		if all, d.err = d.everIn(c.in.dir); d.err != nil {
			return false
		}
		if d.had == nil {
			d.had = map[string]map[code]bool{}
		}
		d.had[c.in.dir] = all
	}
	return all[c]
}

// everIn reads the code that the change has or had in a directory.
func (d *divergence) everIn(dir string) (map[code]bool, error) {
	all := map[code]bool{}
	reads := func(name string) bool {
		return path.Ext(name) == ".go" || report.IsAssembly(name) || path.Base(name) == "go.mod"
	}
	add := func(name string, data []byte) {
		all[code{in: wholeFile(name)}] = true
		for line := range strings.Lines(string(data)) {
			all[code{wholeFile(name), strings.TrimSpace(line)}] = true
		}
		for _, u := range declarationsOf(name, data) {
			all[code{in: u.at}] = true
			for _, line := range u.lines {
				all[code{u.at, line}] = true
			}
		}
	}

	in := d.repo.path(dir)
	entries, _ := os.ReadDir(in) // the change can have removed it
	for _, e := range entries {
		file := filepath.Join(in, e.Name())
		// A read of a named pipe waits for someone who writes.
		if fi, err := os.Stat(file); !reads(e.Name()) || err != nil || !fi.Mode().IsRegular() {
			continue
		}
		if data, err := os.ReadFile(file); err == nil {
			add(path.Join(dir, e.Name()), data)
		}
	}

	versions, err := d.repo.versions(d.fork, d.ref, dir)
	if err != nil {
		return nil, err
	}
	blobs, err := d.repo.blobs()
	if err != nil {
		return nil, err
	}
	defer blobs.close()
	for _, v := range versions {
		if reads(v.name) {
			add(v.name, blobs.text(v.blob))
		}
	}
	if blobs.missing {
		return nil, fmt.Errorf("git cat-file: cannot read what the change had in %s since %s", in, d.fork.Commit)
	}
	return all, nil
}

// version is a text that a file had.
type version struct{ name, blob string }

// versions returns what the files of a directory were at the fork and in the commits of
// the change, each text once.
func (r *Repo) versions(fork *Fork, ref Reference, dir string) ([]version, error) {
	var out []version
	seen := map[version]bool{}
	add := func(v version) {
		if !seen[v] && path.Dir(v.name) == dir {
			seen[v] = true
			out = append(out, v)
		}
	}
	tree := dir
	if dir == "." {
		tree = ""
	}
	// Also the last commits, since git log below shows no files of a merge.
	for _, commit := range append([]string{fork.Commit}, fork.change...) {
		listed, err := r.git(call{}, "ls-tree", "-z", commit+":"+tree)
		if err != nil {
			continue // the commit does not have the directory
		}
		for entry := range bytes.SplitSeq(listed, []byte{0}) {
			// "<mode> blob <hash>\t<name>"
			about, name, _ := strings.Cut(string(entry), "\t")
			if fields := strings.Fields(about); len(fields) == 3 && fields[1] == "blob" {
				add(version{path.Join(dir, name), fields[2]})
			}
		}
	}
	args := append([]string{"log", "-z", "--raw", "--no-abbrev", "--no-renames", "--format="}, fork.change...)
	args = append(args, "^"+ref.Commit, "--")
	if dir != "." {
		args = append(args, ":(top,literal)"+dir)
	}
	logged, err := r.git(call{config: []string{"-c", "log.follow=false", "-c", "log.showSignature=false"}}, args...)
	if err != nil {
		return nil, err
	}
	// ":<mode> <mode> <blob> <blob> <status>\0<file>\0..."
	tokens := strings.Split(string(logged), "\x00")
	for i := 0; i+1 < len(tokens); i++ {
		fields := strings.Fields(tokens[i])
		if len(fields) != 5 || fields[0][0] != ':' {
			continue
		}
		i++
		add(version{tokens[i], fields[2]})
		add(version{tokens[i], fields[3]})
	}
	return out, nil
}
