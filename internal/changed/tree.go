package changed

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/mod/modfile"

	"github.com/golyze/golyze/internal/cache"
	"github.com/golyze/golyze/internal/pathname"
	"github.com/golyze/golyze/internal/tempdir"
)

// Tree holds the files of the working tree as they were at a reference: the
// files git has there, and the files of the working tree that git ignores,
// such as generated code, so that their absence causes no type errors.
//
// It is a copy and not an overlay over the working tree, because analyzers
// open files themselves. A file keeps its absolute path below the copy's
// root, so what the repository refers to outside itself, such as a module
// in ../lib, is found through symbolic links next to it.
type Tree struct {
	// CacheDir is the cache for a run in the tree. It is empty when the tree
	// is a temporary one, whose name would be in the key of every result.
	CacheDir string

	repo  *Repo
	root  string
	dir   string // where a run starts, as a path of the working tree
	ran   string // where the run on the working tree started
	typed string // ran as the user spelled it
	ref   Reference
	state treeState
	lock  *os.File // nil for a temporary tree
	flags []string // those in GOFLAGS
	// settings are those of goEnv for the working tree.
	settings map[string]string
	links    func() linkedNames
	close    func()
	// typesOnly are the names in Extra of which TypesOnly is true.
	typesOnly map[string]bool
}

// treeState says what a tree in the cache holds.
type treeState struct {
	// Commit is empty while the tree is being changed: a run that was
	// interrupted then leaves a tree that is made again.
	Commit string
	// Extra are the files copied from the working tree, by their name here.
	Extra map[string]extraFile
}

// TypesOnly reports whether a file of the tree is there only for the code at
// the reference to type-check: the run on the working tree did not read it, so
// what it has can stand for nothing that run found.
func (t *Tree) TypesOnly(file string) bool {
	name, ok := t.name(file)
	return ok && t.typesOnly[name]
}

type extraFile struct {
	// Package is what its package clause says here, when the change renamed
	// the package.
	Package string
	From    string // its name in the working tree
	Size    int64
	MTime   int64
}

// errNoLock is returned where golyze has no way to lock a file.
var errNoLock = errors.New("file locks are not supported on this system")

// Run is the run on the working tree that a Tree is compared with.
type Run struct {
	Dir      string   // where it ran, symbolic links resolved
	Typed    string   // Dir as the user spelled it
	Was      string   // what Dir was at the reference; "" when it did not move
	CacheDir string   // "" for none
	Files    []string // that it depended on
	Headers  []string // that the C compiler read for it, but for those of the system
	// Workspace: it lints several modules, so that nothing can be compared
	// without a workspace. A new workspace file then serves the old code too.
	Workspace bool
	// Diff returns the difference between the reference and the working tree.
	Diff func() (*Diff, error)
	// Without are directories, as Suspects returns them, that get no file
	// that is there only to type-check. Such a tree is kept beside the other
	// one, so that a run finds both as the run before left them, and what was
	// linted in them is still cached.
	Without []string
}

// Before makes the files as they were at ref. The tree is kept in the cache
// and brought up to date by the next call, which waits until this one is
// closed; without a cache it is removed on Close.
func (r *Repo) Before(ref Reference, run Run) (*Tree, error) {
	t, home, err := r.openTree(run.CacheDir, len(run.Without) > 0)
	if err != nil {
		return nil, err
	}
	if err := t.prepare(ref, home, run); err != nil {
		t.Close()
		return nil, err
	}
	return t, nil
}

func (t *Tree) prepare(ref Reference, home string, run Run) error {
	work := goWork(run.Dir)
	t.ref, t.ran, t.typed = ref, run.Dir, cmp.Or(run.Typed, run.Dir)
	var err error
	t.settings = goEnv(t.repo.Root)
	if t.flags, err = splitQuoted(t.settings["GOFLAGS"]); err != nil {
		return fmt.Errorf("GOFLAGS: %w", err)
	}
	if err := t.update(ref, home, run, append(slices.Concat(run.Files, headerFiles(run.Headers)), t.moduleFiles(run.Dir, work)...)); err != nil {
		return err
	}
	t.dir = cmp.Or(run.Was, run.Dir)
	if rel, ok := t.repo.Rel(t.dir); ok && run.Workspace && !t.hasDir(t.dir) {
		// A workspace can move as a whole, with a go.work that git ignores.
		diff, err := run.Diff()
		if err != nil {
			return err
		}
		moves, err := t.repo.movesTo(ref, diff)
		if err != nil {
			return err
		}
		t.dir = filepath.Join(t.repo.Root, filepath.FromSlash(path.Dir(moves.before(rel+"/go.work"))))
	}
	for !t.hasDir(t.dir) {
		t.dir = filepath.Dir(t.dir)
	}
	t.links = sync.OnceValue(func() linkedNames { return linkedNamesIn(t.Path(t.repo.Root), t.goWork()) })
	return t.outside(run, work)
}

// Close lets another run use the tree.
func (t *Tree) Close() { t.close() }

// Path returns where the tree has the file or directory at an absolute path.
func (t *Tree) Path(name string) string {
	if rel, ok := t.repo.Rel(name); ok {
		name = filepath.Join(t.repo.Root, rel)
	}
	return filepath.Join(t.root, strings.TrimPrefix(name, filepath.VolumeName(name)))
}

// Original returns text with the paths of the tree turned into those of the
// working tree.
func (t *Tree) Original(text string) string {
	return strings.ReplaceAll(text, t.root+string(filepath.Separator), filepath.VolumeName(t.repo.Root)+string(filepath.Separator))
}

// resolver returns a function that spells the paths in a message on the
// working tree as Original does, without the symbolic links of the directory
// that the run was started in.
func (t *Tree) resolver() func(string) string {
	typed, real := t.typed, t.ran
	for typed != real && filepath.Base(typed) == filepath.Base(real) && filepath.Dir(typed) != filepath.VolumeName(typed)+string(filepath.Separator) {
		typed, real = filepath.Dir(typed), filepath.Dir(real)
	}
	if typed == real {
		return func(text string) string { return text }
	}
	// /tmp is also the end of /private/tmp.
	from := typed + string(filepath.Separator)
	// regexp refuses bytes that are not UTF-8 in an expression and matches them
	// in a text as U+FFFD, so a match can be of another directory.
	path := regexp.MustCompile(`(^|[^\pL\pN_./\\-])` + string([]rune(regexp.QuoteMeta(from))))
	return func(text string) string {
		return path.ReplaceAllStringFunc(text, func(m string) string {
			before, ok := strings.CutSuffix(m, from)
			if !ok {
				return m
			}
			return before + real + string(filepath.Separator)
		})
	}
}

// Command returns a command that runs in the tree, in the directory that Before
// was given or, where the tree does not have it, the nearest one above it.
func (t *Tree) Command(name string, args ...string) *exec.Cmd {
	cmd := exec.Command(name, args...)
	cmd.Dir = t.Path(t.dir)
	cmd.Env = cmd.Environ()
	if os.Getenv("GOWORK") != "off" {
		// Without it, the go command could find one above the tree.
		work := t.goWork()
		if work == "" {
			work = "off"
		}
		cmd.Env = append(cmd.Env, "GOWORK="+work)
	}
	flags, _ := joinQuoted(t.goFlags()) // see sealed
	cmd.Env = append(cmd.Env, "GOFLAGS="+flags)
	cmd.Env = append(cmd.Env, t.environment()...)
	cmd.ExtraFiles = t.held()
	return cmd
}

// SetTags has a Command lint with these build tags, in place of those that the
// configurations set now.
func (t *Tree) SetTags(cmd *exec.Cmd, tags []string) {
	flags, _ := joinQuoted(append(t.goFlags(), "-tags="+strings.Join(tags, ","))) // see sealed
	cmd.Env = append(cmd.Env, "GOFLAGS="+flags)
}

// held are the files that a command on the tree inherits. The lock then lasts
// until Close, or until the command ends when this process is killed before it.
func (t *Tree) held() []*os.File {
	if t.lock == nil {
		return nil
	}
	return []*os.File{t.lock}
}

// Pattern returns what a package pattern of a run in dir is for a Command. It
// reports false when the tree does not have the directory it starts from.
func (t *Tree) Pattern(dir, pattern string) (string, bool) {
	pattern = filepath.ToSlash(pattern)
	if !filepath.IsAbs(pattern) && !strings.HasPrefix(pattern, ".") {
		return pattern, true // an import path
	}
	base, rest := pattern, ""
	if i := strings.Index(pattern, "..."); i >= 0 {
		i = strings.LastIndex(pattern[:i], "/") + 1
		base, rest = pattern[:i], "/"+pattern[i:]
	}
	at := local(filepath.Join(dir, "go.mod"), base)
	if !t.hasDir(at) {
		return "", false
	}
	rel, err := filepath.Rel(t.Path(t.dir), t.PathForGo(at))
	if err != nil {
		return "", false
	}
	if rel = filepath.ToSlash(rel); rel != "." && !strings.HasPrefix(rel, "../") && rel != ".." {
		rel = "./" + rel
	}
	return rel + rest, true
}

// hasDir reports whether the tree has a directory. In the repository, git can
// have a file in its place, or a symbolic link that leads out of the tree.
func (t *Tree) hasDir(dir string) bool {
	rel, ok := t.repo.Rel(dir)
	if !ok {
		fi, err := os.Stat(t.Path(dir))
		return err == nil && fi.IsDir()
	}
	for p := rel; p != "."; p = path.Dir(p) {
		if fi, err := os.Lstat(filepath.Join(t.Path(t.repo.Root), p)); err != nil || !fi.IsDir() {
			return false
		}
	}
	return true
}

// openTree returns the tree of the repository, locked, and the directory
// that holds what belongs to it. The directory is the user's alone, because
// the repository can be.
func (r *Repo) openTree(cacheDir string, without bool) (*Tree, string, error) {
	if cacheDir != "" {
		key := cache.NewHasher("changed").String("links").String(r.Root)
		if without {
			key = key.String("without")
		}
		home := filepath.Join(cache.Changed.In(cacheDir), key.Sum().String()[:16])
		if err := cache.MakeDir(home); err == nil {
			// The cache can be in the repository, where git would offer the
			// copies as the new names of files.
			if f, err := os.OpenFile(filepath.Join(home, ".gitignore"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644); err == nil {
				_, _ = f.WriteString("*\n")
				_ = f.Close()
			}
			// Without a lock, two runs would change the tree under each other.
			if file, err := lock(filepath.Join(home, "lock")); err == nil {
				if home, err = filepath.EvalSymlinks(home); err == nil {
					return &Tree{CacheDir: cacheDir, repo: r, root: filepath.Join(home, "root"), lock: file, close: func() { unlock(file) }}, home, nil
				}
				unlock(file)
			}
		}
	}
	home, remove, err := tempdir.Make("golyze-changed-")
	if err != nil {
		return nil, "", err
	}
	real, err := filepath.EvalSymlinks(home)
	if err != nil {
		remove()
		return nil, "", err
	}
	return &Tree{repo: r, root: filepath.Join(real, "root"), close: remove}, real, nil
}

// update brings the tree to ref with the ignored ones of files.
func (t *Tree) update(ref Reference, home string, run Run, files []string) error {
	stateFile, index := filepath.Join(home, "state.json"), filepath.Join(home, "index")
	if data, err := os.ReadFile(stateFile); err == nil {
		_ = json.Unmarshal(data, &t.state)
	}
	top := t.Path(t.repo.Root)
	if t.state.Commit != "" && !t.whole(index) {
		t.state = treeState{}
	}
	if t.state.Commit == "" {
		for _, name := range []string{t.root, index, index + ".lock"} {
			if err := os.RemoveAll(name); err != nil {
				return err
			}
		}
		if err := tempdir.MkdirIn(home, top); err != nil {
			return err
		}
		t.state.Extra = nil
	}
	in, err := os.OpenRoot(top)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	if t.state.Commit != ref.Commit {
		// The copies go first: at another commit a name can be git's own.
		if err := t.change(stateFile, func() error {
			for name := range t.state.Extra {
				if err := removeIn(in, name); err != nil {
					return err
				}
			}
			t.state = treeState{Commit: ref.Commit}
			return t.checkOut(ref, index)
		}); err != nil {
			return err
		}
	}
	unread, err := t.unread(ref, run, files)
	if err != nil {
		return err
	}
	want, err := t.extras(in, ref, run, append(files, unread...))
	if err != nil {
		return err
	}
	read := map[string]bool{}
	for _, f := range files {
		if name, ok := t.repo.Rel(f); ok {
			read[name] = true
		}
	}
	t.typesOnly = map[string]bool{}
	for name, extra := range want {
		switch {
		case read[extra.From]:
		case slices.Contains(run.Without, path.Dir(name)):
			delete(want, name)
		default:
			t.typesOnly[name] = true
		}
	}
	if maps.Equal(want, t.state.Extra) {
		return nil
	}
	return t.change(stateFile, func() error {
		for name, had := range t.state.Extra {
			if want[name] != had {
				if err := removeIn(in, name); err != nil {
					return err
				}
			}
		}
		for name, now := range want {
			if t.state.Extra[name] == now {
				continue
			}
			copied, err := t.copyIn(in, now, name)
			if err != nil {
				return err
			}
			if !copied {
				delete(want, name)
			}
		}
		t.state.Extra = want
		return nil
	})
}

// removeIn removes a file and the directories that it leaves empty: an empty
// vendor directory means something to the go command.
func removeIn(in *os.Root, name string) error {
	if err := in.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	for dir := path.Dir(name); dir != "."; dir = path.Dir(dir) {
		if in.Remove(dir) != nil {
			break
		}
	}
	return nil
}

// whole reports whether the tree still has all of its files: a cache can be
// cleaned file by file.
func (t *Tree) whole(index string) bool {
	top := t.Path(t.repo.Root)
	for name := range t.state.Extra {
		// See own for a workspace file that is not there.
		if _, err := os.Lstat(filepath.Join(top, name)); err != nil && path.Ext(name) != ".work" {
			return false
		}
	}
	if _, err := os.Stat(index); err != nil {
		return false
	}
	for dir := top; len(dir) >= len(t.root); dir = filepath.Dir(dir) {
		if fi, err := os.Lstat(dir); err != nil || !fi.IsDir() {
			return false
		}
	}
	gone, err := t.repo.git(call{env: []string{"GIT_WORK_TREE=" + top, "GIT_INDEX_FILE=" + index}}, "ls-files", "--deleted")
	return err == nil && len(gone) == 0
}

// change runs do, which changes the tree and its state, and saves the state.
// Until do has ended the saved state has no commit.
func (t *Tree) change(stateFile string, do func() error) error {
	if err := save(stateFile, treeState{}); err != nil {
		return err
	}
	if err := do(); err != nil {
		return err
	}
	return save(stateFile, t.state)
}

func save(name string, s treeState) error {
	data, err := json.Marshal(s)
	if err != nil {
		return err
	}
	if err := os.WriteFile(name+".tmp", data, 0o644); err != nil {
		return err
	}
	return os.Rename(name+".tmp", name)
}

// checkOut writes git's files at ref. An index of its own keeps the user's
// as it is, and lets git write only what differs from the tree's last commit.
func (t *Tree) checkOut(ref Reference, index string) error {
	env := []string{
		"GIT_WORK_TREE=" + t.Path(t.repo.Root), "GIT_INDEX_FILE=" + index,
		// Nothing golyze reads is kept in LFS, whose files can need the network.
		"GIT_LFS_SKIP_SMUDGE=1",
	}
	_, err := t.repo.git(call{env: env, files: t.held()}, "-c", "checkout.workers=0", "-c", "submodule.recurse=false", "-c", "core.sparseCheckout=false", "read-tree", "--reset", "-u", ref.Commit)
	if err != nil {
		return err
	}
	return t.relink(index)
}

// extras returns those of files that the tree gets from the working tree:
// the ones in it that git ignores, and those of submodules.
func (t *Tree) extras(in *os.Root, ref Reference, run Run, files []string) (map[string]extraFile, error) {
	var names []string
	seen := map[string]bool{}
	for _, f := range files {
		name, ok := t.repo.Rel(f)
		if !ok || seen[name] {
			continue
		}
		seen[name] = true
		if _, extra := t.state.Extra[name]; !extra {
			if _, err := in.Lstat(name); err == nil {
				continue // git's
			}
		}
		names = append(names, name)
	}
	slices.Sort(names)
	ignored, err := t.repo.ignored(names)
	if err != nil {
		return nil, err
	}
	if work := goWork(run.Dir); run.Workspace {
		for _, name := range names {
			if full := filepath.Join(t.repo.Root, name); (full == work || full == work+".sum") && !slices.Contains(ignored, name) {
				ignored = append(ignored, name)
			}
		}
	}
	names = withoutVendor(ignored)
	out := map[string]extraFile{}
	if len(names) == 0 {
		return out, nil
	}
	diff, err := run.Diff()
	if err != nil {
		return nil, err
	}
	renamed := t.renamedPackages(diff)
	moves, err := t.repo.movesTo(ref, diff)
	if err != nil {
		return nil, err
	}
	for _, name := range names {
		fi, err := os.Stat(filepath.Join(t.repo.Root, name))
		if err != nil || !fi.Mode().IsRegular() {
			continue
		}
		extra := extraFile{From: name, Size: fi.Size(), MTime: fi.ModTime().UnixNano()}
		old := moves.before(name)
		if _, taken := out[old]; taken && old != name {
			continue
		}
		if path.Ext(name) == ".go" {
			is, _ := packageName(filepath.Join(t.repo.Root, name))
			is, test := strings.CutSuffix(is, "_test")
			extra.Package = renamed[packageMove{path.Dir(old), path.Dir(name), is}]
			if test && extra.Package != "" {
				extra.Package += "_test"
			}
		}
		out[old] = extra
	}
	return out, nil
}

// withoutVendor leaves out vendor directories. The working tree's holds the
// packages that the current code imports, and the go command refuses one that
// does not fit the go.mod; without it, modules come from the module cache.
func withoutVendor(names []string) []string {
	var vendors []string
	for _, name := range names {
		if dir := path.Dir(name); path.Base(name) == "modules.txt" && path.Base(dir) == "vendor" {
			vendors = append(vendors, dir+"/")
		}
	}
	return slices.DeleteFunc(names, func(name string) bool {
		return slices.ContainsFunc(vendors, func(dir string) bool { return strings.HasPrefix(name, dir) })
	})
}

// copyIn copies a file of the working tree. It reports false when the file
// is gone, or git has something else in its place at the reference.
func (t *Tree) copyIn(in *os.Root, extra extraFile, name string) (bool, error) {
	if _, err := in.Lstat(name); err == nil {
		return false, nil
	}
	for dir := path.Dir(name); dir != "."; dir = path.Dir(dir) {
		// Not through a symbolic link, which can lead out of the tree.
		if fi, err := in.Lstat(dir); err == nil && !fi.IsDir() {
			return false, nil
		}
	}
	from := filepath.Join(t.repo.Root, extra.From)
	src, err := os.Open(from)
	if err != nil {
		return false, nil
	}
	defer func() { _ = src.Close() }()
	fi, err := src.Stat()
	if err != nil {
		return false, err
	}
	if err := in.MkdirAll(path.Dir(name), 0o755); err != nil {
		return false, err
	}
	dst, err := in.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, fi.Mode().Perm())
	if err != nil {
		return false, err
	}
	if extra.Package == "" {
		_, err = io.Copy(dst, src)
	} else {
		var text []byte
		if text, err = repackage(from, extra.Package); err == nil {
			_, err = dst.Write(text)
		}
	}
	if err := errors.Join(err, dst.Close()); err != nil {
		return false, err
	}
	if extra.Package != "" {
		// go takes a file for unchanged by its size and time, and an earlier copy of
		// this one can have had another package name of the same length.
		return true, nil
	}
	return true, in.Chtimes(name, time.Now(), fi.ModTime())
}

// Rel returns the name of a file relative to the working tree's top, as git spells
// it and with slashes, and false for one outside it. A link that is the file itself stays,
// since git has such a file too: RelDir is for a directory.
func (r *Repo) Rel(file string) (string, bool) {
	name, ok := r.rel(file)
	if ok {
		name = r.spelled(name)
	}
	return name, ok
}

// RelDir is Rel for a directory, which can be a link itself. It can also be gone.
func (r *Repo) RelDir(dir string) (string, bool) {
	if name, ok := r.Rel(pathname.Resolved(dir)); ok {
		return name, true
	}
	return r.Rel(dir)
}

func (r *Repo) rel(file string) (string, bool) {
	if name, ok := relTo(r.Root, file); ok {
		return r.forGit(name), true
	}
	if r.typed != "" {
		if name, ok := relTo(r.typed, file); ok {
			return r.forGit(name), true
		}
	}
	// The working directory can have been reached through a symbolic link.
	dir, err := filepath.EvalSymlinks(filepath.Dir(file))
	if err != nil {
		return "", false
	}
	return relTo(r.Root, filepath.Join(dir, filepath.Base(file)))
}

func relTo(dir, file string) (string, bool) {
	rel, ok := pathname.Below(dir, file)
	return filepath.ToSlash(rel), ok
}

// outside makes the tree's surroundings anew: what the go command reads next
// to the repository. That is the workspace file above it, the modules that the
// workspace or a replace directive takes from a directory, and C headers.
func (t *Tree) outside(run Run, work string) error {
	for dir := t.Path(t.repo.Root); dir != t.root; dir = filepath.Dir(dir) {
		entries, err := os.ReadDir(filepath.Dir(dir))
		if err != nil {
			return err
		}
		for _, e := range entries {
			if e.Name() != filepath.Base(dir) {
				if err := os.RemoveAll(filepath.Join(filepath.Dir(dir), e.Name())); err != nil {
					return err
				}
			}
		}
	}
	in, err := os.OpenRoot(t.root)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	files := append(t.goFilesOf(run.Dir, work), t.goFilesOf(t.dir, "")...)
	owned := map[string]bool{}
	if err := t.ownAll(in, run, work, files, owned); err != nil {
		return err
	}
	dirs, err := t.relativeAll(in)
	if err != nil {
		return err
	}
	// Of a relative path in #cgo flags, such as -I${SRCDIR}/../../lib.
	for _, h := range headerFiles(run.Headers) {
		if _, inRepo := t.repo.Rel(h); !inRepo {
			dirs = append(dirs, t.Path(filepath.Dir(h)))
		}
	}
	for _, dir := range dirs {
		if err := t.linkDir(in, dir); err != nil {
			return err
		}
	}
	replaces, err := t.shareReplaces(in)
	if err != nil {
		return err
	}
	if err := t.relativeVendors(in, replaces); err != nil {
		return err
	}
	// A linked directory can bring a go.mod above the repository.
	if err := t.ownAll(in, run, work, nil, owned); err != nil {
		return err
	}
	return t.sealed(in)
}

// written returns the files of the tree that the go command can write to when
// it runs as Command says: those that say which modules it uses, and their
// checksums.
func (t *Tree) written() []string {
	var out []string
	if work := t.goWork(); work != "" {
		out = append(out, work, work+".sum")
	}
	for _, mod := range []string{t.up("go.mod"), modFlag(t.goFlags())} {
		if mod != "" {
			out = append(out, mod, strings.TrimSuffix(mod, ".mod")+".sum")
		}
	}
	return out
}

// ownAll runs own on files and on what the go command uses then, which can be
// other files when own has removed one. It leaves those in owned as they are,
// and adds the others to it.
func (t *Tree) ownAll(in *os.Root, run Run, work string, files []string, owned map[string]bool) error {
	for {
		for _, name := range t.written() {
			files = append(files, t.Original(name))
		}
		files = slices.DeleteFunc(files, func(name string) bool { return owned[name] })
		if len(files) == 0 {
			return nil
		}
		if err := t.own(in, run, work, files); err != nil {
			return err
		}
		for _, name := range files {
			owned[name] = true
		}
		files = nil
	}
}

// sealed returns an error when GOFLAGS cannot be written for the tree, or when
// what the go command can write to is not a regular file of the tree.
func (t *Tree) sealed(in *os.Root) error {
	if _, err := joinQuoted(t.goFlags()); err != nil {
		return fmt.Errorf("GOFLAGS: %w", err)
	}
	for _, name := range t.written() {
		rel, ok := relTo(t.root, name)
		if !ok {
			return fmt.Errorf("%s is outside the copy of the repository", name)
		}
		for p := rel; p != "."; p = path.Dir(p) {
			fi, err := in.Lstat(p)
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if err != nil {
				return err
			}
			if p == rel && !fi.Mode().IsRegular() || p != rel && !fi.IsDir() {
				return fmt.Errorf("the go command would write to %s through a symbolic link", t.Original(name))
			}
		}
	}
	return nil
}

// own gives the tree regular files of its own for those that decide which
// modules the go command uses, because the go command can write to them: a
// link of ours, or one that git has, would lead it to the user's file. Those
// that git does not have come from the working tree.
func (t *Tree) own(in *os.Root, run Run, work string, files []string) error {
	for _, name := range files {
		at, from := t.Path(name), name
		if rel, inRepo := t.repo.Rel(name); inRepo {
			if !t.hasDir(filepath.Dir(name)) {
				continue
			}
			extra, copied := t.state.Extra[rel]
			if from = filepath.Join(t.repo.Root, extra.From); !copied {
				if fi, err := os.Lstat(at); err != nil || fi.Mode()&fs.ModeSymlink == 0 {
					continue
				}
				from = at
			}
		}
		data, readErr := os.ReadFile(from)
		if readErr != nil && from != at {
			continue
		}
		isWork := from != at && (name == work || from == work || filepath.Base(name) == "go.work")
		if isWork {
			var err error
			if data, err = t.usable(run, from, data, from != name); err != nil {
				return err
			}
		}
		to, err := filepath.Rel(t.root, at)
		if err != nil {
			return err
		}
		if isWork && data == nil {
			_ = in.Remove(to)
			// Else link could make its directory one of the user's.
			if err := in.MkdirAll(filepath.Dir(to), 0o755); err != nil {
				return err
			}
			continue
		}
		if fi, err := in.Lstat(to); err == nil {
			if had, err := os.ReadFile(at); err == nil && fi.Mode().IsRegular() && bytes.Equal(had, data) {
				continue
			}
			if err := in.Remove(to); err != nil {
				return err
			}
		}
		if readErr != nil {
			continue // a link that led nowhere
		}
		if err := in.MkdirAll(filepath.Dir(to), 0o755); err != nil {
			return err
		}
		if err := in.WriteFile(to, data, 0o600); err != nil {
			return err
		}
	}
	return nil
}

// usable returns a workspace file for the tree. The go command goes on only
// when all modules in it are there, so those that the change moved are named
// where they were, and those that it added are left out. Absolute names lead
// into the tree, and so do all when the file itself is moved. It returns nil
// when no module is left.
func (t *Tree) usable(run Run, work string, data []byte, moved bool) ([]byte, error) {
	f, err := modfile.ParseWork(work, data, nil)
	if err != nil {
		return data, nil // go reports it
	}
	// place returns the name for a module's directory, or "" when the tree
	// does not have the module.
	place := func(name string) (string, error) {
		dir := local(work, name)
		if rel, in := t.repo.Rel(dir); in && !isFile(filepath.Join(t.Path(dir), "go.mod")) {
			diff, err := run.Diff()
			if err != nil {
				return "", err
			}
			m, err := t.repo.movesTo(t.ref, diff)
			if err != nil {
				return "", err
			}
			was := filepath.Join(t.Path(t.repo.Root), m.module(rel))
			if m.module(rel) == "" || !isFile(filepath.Join(was, "go.mod")) {
				return "", nil
			}
			return filepath.ToSlash(was), nil
		}
		if moved || filepath.IsAbs(name) {
			return filepath.ToSlash(t.Path(dir)), nil
		}
		return name, nil
	}
	for _, name := range usePaths(f) {
		to, err := place(name)
		if err != nil {
			return nil, err
		}
		if to == name {
			continue
		}
		if err := f.DropUse(name); err != nil {
			return nil, err
		}
		if to != "" {
			if err := f.AddUse(to, ""); err != nil {
				return nil, err
			}
		}
	}
	for _, rep := range f.Replace {
		if rep.New.Version != "" {
			continue
		}
		to, err := place(rep.New.Path)
		if err != nil {
			return nil, err
		}
		if to != "" {
			// Not by AddReplace: given no version of the module, it takes out the
			// replacements of single versions too. The path ends the line.
			rep.Syntax.Token[len(rep.Syntax.Token)-1] = modfile.AutoQuote(to)
		}
	}
	f.Cleanup()
	if len(f.Use) == 0 {
		return nil, nil
	}
	return modfile.Format(f.Syntax), nil
}

func usePaths(f *modfile.WorkFile) []string {
	var out []string
	for _, u := range f.Use {
		out = append(out, u.Path)
	}
	return out
}

// local resolves a path in a module or workspace file.
func local(file, name string) string {
	if name = filepath.FromSlash(name); filepath.IsAbs(name) {
		return filepath.Clean(name)
	}
	return filepath.Join(filepath.Dir(file), name)
}

// linkDir links the directory of a module. A file named in place of one is
// left out: it can be a go.work, which own has to copy.
func (t *Tree) linkDir(in *os.Root, name string) error {
	if fi, err := os.Stat(t.Original(name)); err != nil || !fi.IsDir() {
		return nil
	}
	return t.link(in, name)
}

// link makes a path of the tree outside the repository a symbolic link to
// what it stands for. Where the tree already has a directory, as above the
// repository, it links what is missing in there.
func (t *Tree) link(in *os.Root, name string) error {
	rel, inRoot := relTo(t.root, name)
	if !inRoot || sameDir(name, t.Path(t.repo.Root)) != "" {
		return nil
	}
	real := t.Original(name)
	fi, err := in.Lstat(rel)
	switch {
	case err == nil && fi.IsDir():
		entries, err := os.ReadDir(real)
		if err != nil {
			return nil
		}
		for _, e := range entries {
			if strings.EqualFold(e.Name(), "go.work") || strings.EqualFold(e.Name(), "go.work.sum") {
				continue // see own
			}
			if err := t.link(in, filepath.Join(name, e.Name())); err != nil {
				return err
			}
		}
		return nil
	case !errors.Is(err, fs.ErrNotExist):
		return nil // linked, or below what is
	}
	if _, err := os.Stat(real); err != nil {
		return nil
	}
	if err := in.MkdirAll(filepath.Dir(rel), 0o755); err != nil {
		return err
	}
	return in.Symlink(real, rel)
}

// goWork returns the tree's workspace file, or "".
func (t *Tree) goWork() string {
	if w := os.Getenv("GOWORK"); filepath.IsAbs(w) {
		w = goWork(t.dir)
		if rel, ok := t.repo.Rel(w); ok {
			// One that git ignores can be where its directory was.
			for name, extra := range t.state.Extra {
				if extra.From == rel {
					w = filepath.Join(t.repo.Root, name)
				}
			}
		}
		if !t.hasDir(filepath.Dir(w)) || !isFile(t.Path(w)) {
			return ""
		}
		return t.Path(w)
	}
	return t.up("go.work")
}

// up returns the nearest file of a name in the tree's directory or above it.
func (t *Tree) up(name string) string {
	for dir := t.Path(t.dir); len(dir) > len(t.root); dir = filepath.Dir(dir) {
		if f := filepath.Join(dir, name); isFile(f) {
			return f
		}
	}
	return ""
}

func isFile(name string) bool {
	fi, err := os.Stat(name)
	return err == nil && fi.Mode().IsRegular()
}

// goWork returns the workspace file that the go command uses in dir, or "".
func goWork(dir string) string {
	switch w := os.Getenv("GOWORK"); {
	case w == "off":
		return ""
	case filepath.IsAbs(w):
		if real, err := filepath.EvalSymlinks(w); err == nil {
			return real
		}
		return w
	}
	return above(dir, "go.work")
}

// above returns the nearest file of a name in dir or above it, or "".
func above(dir, name string) string {
	for {
		if f := filepath.Join(dir, name); isFile(f) {
			return f
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}

// Module reports whether the tree has a module or workspace to run in.
func (t *Tree) Module() bool { return t.up("go.mod") != "" || t.goWork() != "" }

// moduleFiles returns the files that decide which modules the go command uses
// in dir and that git can ignore: the workspace file, the go.mod of each
// module in it, and what -modfile names in GOFLAGS.
func (t *Tree) moduleFiles(dir, work string) []string {
	out := t.goFilesOf(dir, work)
	if data, err := os.ReadFile(work); err == nil {
		if f, err := modfile.ParseWork(work, data, nil); err == nil {
			for _, name := range usePaths(f) {
				out = append(out, filepath.Join(local(work, name), "go.mod"))
			}
		}
	}
	return out
}

// goFilesOf returns the workspace file and the one that -modfile names, with
// their checksums.
func (t *Tree) goFilesOf(dir, work string) []string {
	var out []string
	if work != "" {
		out = append(out, work, work+".sum")
	}
	if name := modFlag(t.flags); name != "" {
		mod := local(filepath.Join(dir, "go.mod"), name)
		out = append(out, mod, strings.TrimSuffix(mod, ".mod")+".sum")
	}
	return out
}

func (t *Tree) vendored() bool {
	return slices.ContainsFunc([]string{t.goWork(), t.up("go.mod")}, func(f string) bool {
		return f != "" && isFile(filepath.Join(filepath.Dir(f), "vendor", "modules.txt"))
	})
}

// Workspace returns the directories of the workspace's modules that are in the
// repository, for a run in dir. It reports false when there is no workspace.
func (r *Repo) Workspace(dir string) ([]string, bool) {
	root, modules := Workspace(dir)
	var out []string
	for _, m := range modules {
		if rel, in := r.Rel(m); in {
			out = append(out, r.path(r.NameForGo(rel)))
		}
	}
	return out, root != ""
}

// Workspace returns the directory of the go.work that go uses for a run in dir, and
// those of its modules. The first is "" when there is no workspace.
func Workspace(dir string) (root string, modules []string) { return workspaceOf(goWork(dir)) }

func workspaceOf(work string) (root string, modules []string) {
	data, err := os.ReadFile(work)
	if err != nil {
		return "", nil
	}
	f, err := modfile.ParseWork(work, data, nil)
	if err != nil {
		return "", nil
	}
	for _, name := range usePaths(f) {
		modules = append(modules, local(work, name))
	}
	return filepath.Dir(work), modules
}
