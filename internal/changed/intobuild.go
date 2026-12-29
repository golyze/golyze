package changed

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"go/build/constraint"
	"go/parser"
	"go/token"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/golyze/golyze/internal/baseline"
	"github.com/golyze/golyze/internal/cache"
	"github.com/golyze/golyze/internal/report"
)

// IntoBuild are the files of a tree that the build left out at the reference and has
// since the change, which edited their constraints or their names.
type IntoBuild struct {
	Files []BroughtIn
	// LeftOut are the files, by absolute name in the tree, that the build had in place
	// of some of them, such as a stub for the other builds: they declare the same.
	LeftOut []string
}

// Key tells the tree during With from the one with other files in the build.
func (b *IntoBuild) Key() string {
	h := cache.NewHasher("into the build").Int(int64(len(b.Files)))
	for _, f := range b.Files {
		h = h.String(f.Was).String(f.As).String(string(f.text))
	}
	for _, name := range b.LeftOut {
		h = h.String(name)
	}
	return h.Sum().String()
}

// timeOf makes a time in the past of what a file or directory has. Whoever takes one for
// unchanged by its time, as go and golyze do, then does so for the same content only.
func timeOf(name, content string) time.Time {
	sum := sha256.Sum256([]byte(name + "\x00" + content))
	const years = 10 * 365 * 24 * time.Hour
	return time.Unix(1e9, 0).Add(time.Duration(binary.BigEndian.Uint64(sum[:8]) % uint64(years)))
}

// BroughtIn is one of the files.
type BroughtIn struct {
	// Now is its name in the repository, and Was the absolute one in the tree. As is the
	// absolute one that it has during Tree.With.
	Now, Was, As string
	text         []byte
}

func (b *IntoBuild) was() []string {
	var out []string
	for _, f := range b.Files {
		out = append(out, f.Was)
	}
	return out
}

// IntoBuild finds the files. read are those of the run on the working tree, and builds
// returns a function that reports whether the build has a file with a name and text.
func (t *Tree) IntoBuild(diff *Diff, read []string, builds func() func(name string, text []byte) bool) (*IntoBuild, error) {
	out := &IntoBuild{}
	// Most changes edit no constraint and no name, and need neither of these.
	has := sync.OnceValue(builds)
	loaded := sync.OnceValue(func() map[string]bool {
		out := map[string]bool{}
		for _, f := range read {
			if name, ok := t.repo.Rel(f); ok {
				out[name] = true
			}
		}
		return out
	})
	// The run also reads files that the build leaves out, so having read one is not enough.
	in := func(now string, text []byte) bool { return loaded()[now] && has()(path.Base(now), text) }
	dirs := map[string]string{} // where the packages of the files are now, by where they were
	names := map[string][]string{}
	for _, now := range slices.Sorted(maps.Keys(diff.files)) {
		was := diff.files[now].old
		if was == "" || !isSource(now) {
			continue
		}
		text, ok := t.regular(was)
		if !ok {
			continue
		}
		current, err := os.ReadFile(t.repo.path(now))
		if err != nil {
			continue
		}
		had, have := constraintsOf(text), constraintsOf(current)
		if path.Base(was) == path.Base(now) && slices.EqualFunc(had, have, func(a, b constraintLine) bool { return a.text == b.text }) {
			continue
		}
		if !in(now, current) || has()(path.Base(was), text) {
			continue
		}
		as := path.Join(path.Dir(was), path.Base(now))
		out.Files = append(out.Files, BroughtIn{Now: now, Was: t.at(was), As: t.at(as), text: withConstraints(text, had, have)})
		dirs[path.Dir(was)] = path.Dir(now)
		names[path.Dir(was)] = append(names[path.Dir(was)], declaredIn(as, text)...)
	}
	if len(out.Files) == 0 {
		return out, nil
	}
	// What a file that was in the build became.
	became := map[string]string{}
	for now, f := range diff.files {
		if f.old != "" {
			became[f.old] = now
		}
	}
	for _, name := range slices.Sorted(maps.Keys(namesOf(diff.gone, became))) {
		dir, ok := dirs[path.Dir(name)]
		if !ok || path.Ext(name) != ".go" {
			continue
		}
		if now := became[name]; now != "" && path.Dir(now) == dir {
			if current, err := os.ReadFile(t.repo.path(now)); err == nil && in(now, current) {
				continue
			}
		}
		text, ok := t.regular(name)
		if ok && has()(path.Base(name), text) && slices.ContainsFunc(declaredIn(name, text), func(d string) bool { return slices.Contains(names[path.Dir(name)], d) }) {
			out.LeftOut = append(out.LeftOut, t.at(name))
		}
	}
	out.Files = slices.DeleteFunc(out.Files, func(f BroughtIn) bool {
		_, err := os.Lstat(f.As)
		return f.As != f.Was && err == nil && !slices.Contains(out.LeftOut, f.As)
	})
	return out, nil
}

func namesOf(gone map[string]bool, became map[string]string) map[string]bool {
	out := maps.Clone(gone)
	for name := range became {
		out[name] = true
	}
	return out
}

// isSource reports whether a build constraint can be in a file that golyze lints.
func isSource(name string) bool { return path.Ext(name) == ".go" || report.IsAssembly(name) }

// at returns the absolute name of a file of the repository in the tree.
func (t *Tree) at(name string) string {
	return filepath.Join(t.Path(t.repo.Root), filepath.FromSlash(name))
}

// regular returns the text of a file that the tree has from git, unless it is a link.
func (t *Tree) regular(name string) ([]byte, bool) {
	if _, copied := t.state.Extra[name]; copied {
		return nil, false
	}
	fi, err := os.Lstat(t.at(name))
	if err != nil || !fi.Mode().IsRegular() {
		return nil, false
	}
	text, err := os.ReadFile(t.at(name))
	return text, err == nil
}

// constraintLine is a build constraint and the index of its line.
type constraintLine struct {
	at   int
	text string
}

// constraintsOf returns the lines above the package clause that read as constraints.
// Whether go takes them for some is not asked here.
func constraintsOf(text []byte) []constraintLine {
	var out []constraintLine
	i := 0
	for line := range bytes.Lines(text) {
		if bytes.HasPrefix(line, []byte("package ")) {
			break
		}
		if s := strings.TrimSpace(string(line)); constraint.IsGoBuild(s) || constraint.IsPlusBuild(s) {
			out = append(out, constraintLine{i, s})
		}
		i++
	}
	return out
}

// withConstraints returns a text with the //go:build line that the file has now in
// place of its own constraints. No line moves, so that a finding keeps its place.
func withConstraints(text []byte, had, have []constraintLine) []byte {
	lines := bytes.Split(text, []byte("\n"))
	to := ""
	if i := slices.IndexFunc(have, func(c constraintLine) bool { return constraint.IsGoBuild(c.text) }); i >= 0 {
		to = have[i].text
	}
	for i, c := range had {
		lines[c.at] = nil
		if i == 0 {
			lines[c.at] = []byte(to)
		}
	}
	return bytes.Join(lines, []byte("\n"))
}

// declaredIn names what a Go file declares and no other file of its package can.
func declaredIn(name string, text []byte) []string {
	fset := token.NewFileSet()
	f, _ := parser.ParseFile(fset, name, text, parser.ParseComments|parser.SkipObjectResolution)
	if f == nil || f.Name == nil {
		return nil
	}
	var out []string
	for _, s := range baseline.DeclsOf(fset, f, name).Spans() {
		if !strings.Contains(s.Name, baseline.FileMark) {
			// A type cannot have a method for its values and one for its pointers.
			out = append(out, f.Name.Name+" "+withoutStar(s.Name))
		}
	}
	return out
}

// With runs do while the tree has the files in the build. A tree whose run ends before
// it has them back as they were is made again by the next one.
func (t *Tree) With(into *IntoBuild, do func() error) (err error) {
	home := filepath.Dir(t.root)
	stateFile, aside := filepath.Join(home, "state.json"), "aside"
	in, err := os.OpenRoot(home)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	if err := errors.Join(in.RemoveAll(aside), save(stateFile, treeState{})); err != nil {
		return err
	}
	local := func(name string) string {
		rel, _ := relTo(home, name)
		return rel
	}
	// Moved and not written anew, so that go takes them for the files that it knows.
	var moved []string
	put := func(name string) error {
		if err := in.MkdirAll(path.Dir(path.Join(aside, local(name))), 0o755); err != nil {
			return err
		}
		if err := in.Rename(local(name), path.Join(aside, local(name))); err != nil {
			return err
		}
		moved = append(moved, local(name))
		return nil
	}
	var made []string
	dirs := map[string]time.Time{} // when each changed before
	for _, name := range slices.Concat(into.LeftOut, into.was()) {
		dir := path.Dir(local(name))
		fi, err := in.Stat(dir)
		if err != nil {
			return err
		}
		dirs[dir] = fi.ModTime()
	}
	defer func() {
		var back []error
		for _, name := range made {
			if err := in.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
				back = append(back, err)
			}
		}
		for _, name := range moved {
			back = append(back, in.Rename(path.Join(aside, name), name))
		}
		for dir, at := range dirs {
			back = append(back, in.Chtimes(dir, at, at))
		}
		back = append(back, in.RemoveAll(aside))
		if failed := errors.Join(back...); failed != nil {
			err = errors.Join(err, failed)
			return
		}
		err = errors.Join(err, save(stateFile, t.state))
	}()
	for _, name := range into.LeftOut {
		if err := put(name); err != nil {
			return err
		}
	}
	for _, name := range into.was() {
		if err := put(name); err != nil {
			return err
		}
	}
	for _, f := range into.Files {
		made = append(made, local(f.As))
		if err := in.WriteFile(local(f.As), f.text, 0o644); err != nil {
			return err
		}
		at := timeOf(local(f.As), string(f.text))
		if err := in.Chtimes(local(f.As), at, at); err != nil {
			return err
		}
	}
	key := into.Key()
	for dir := range dirs {
		at := timeOf(dir, key)
		if err := in.Chtimes(dir, at, at); err != nil {
			return err
		}
	}
	return do()
}
