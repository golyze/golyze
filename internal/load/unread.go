package load

import (
	"errors"
	gobuild "go/build"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// UnreadFile is a Go file that go leaves out of its package because it cannot
// read it, or the directory of a package that it cannot read.
type UnreadFile struct {
	Path string
	// Err is go's reason, which can name the file without its directory.
	Err error
}

// Denied reports whether go has no permission to read the file.
func (u UnreadFile) Denied() bool { return errors.Is(u.Err, fs.ErrPermission) }

// Unread returns what go tries to read for the package in dir and cannot: dir
// itself, without permission, or Go files in it, such as a link that leads
// nowhere or one with a malformed //go:build line. A file that its name leaves
// out of the build of g is one that go never opens.
//
// InvalidGoFiles of go list is no answer. It holds files that go does list, and
// go leaves it empty when it takes the package from its index, as it does for
// one that was not edited in the last seconds.
func Unread(g *Graph, tags []string, dir string) []UnreadFile {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrPermission) {
		return []UnreadFile{{dir, err}}
	}
	ctxt := fileContext(g.GoEnv, tags)
	var out []UnreadFile
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") {
			continue
		}
		path := filepath.Join(dir, name)
		// go passes over a link to a directory. Opening a pipe might not end;
		// go has read a device to its end or to its first NUL.
		if fi, err := os.Stat(path); err == nil && fi.Mode()&(fs.ModeDir|fs.ModeNamedPipe) != 0 {
			continue
		}
		if _, err := ctxt.MatchFile(dir, name); err != nil {
			out = append(out, UnreadFile{path, err})
		}
	}
	return out
}

// fileContext is what decides which files of a directory a build has. env is
// that of Graph.GoEnv.
func fileContext(env map[string]string, tags []string) gobuild.Context {
	ctxt := gobuild.Default
	ctxt.GOOS, ctxt.GOARCH, ctxt.BuildTags = env["GOOS"], env["GOARCH"], buildTags(tags, env["GOFLAGS"])
	ctxt.CgoEnabled = env["CGO_ENABLED"] == "1"
	return ctxt
}

// LeavesOut reports whether a build leaves out a Go file, by its constraints,
// its name or its use of cgo. It asks no go list, which has no files of a
// directory whose package go cannot import.
func LeavesOut(env map[string]string, tags []string, file string) bool {
	return leavesOut(fileContext(env, tags), file)
}

// InPackages returns a function that reports whether a Go file of the module in root is in
// a package that ./... matches there: the build of env has it, and go skips no directory on
// the way to it. It asks no go list, which would take a process for each module.
func InPackages(root string, env map[string]string) func(file string) bool {
	ctxt, ignored := fileContext(env, nil), Ignores(root)
	return func(file string) bool {
		if fi, err := os.Stat(file); err != nil || fi.IsDir() || Endless(fi) {
			return false
		}
		for dir := filepath.Dir(file); dir != root; dir = filepath.Dir(dir) {
			if dir == filepath.Dir(dir) || SkippedDir(filepath.Base(dir)) || IsModuleRoot(dir) || ignored(dir) {
				return false
			}
		}
		return !leavesOut(ctxt, file)
	}
}

func leavesOut(ctxt gobuild.Context, file string) bool {
	fi, err := os.Stat(file)
	if err != nil {
		return false
	}
	name := filepath.Base(file)
	// Opening another file of the directory might not end, if it is a pipe.
	ctxt.ReadDir = func(string) ([]fs.FileInfo, error) { return []fs.FileInfo{namedInfo{fi, name}}, nil }
	p, _ := ctxt.ImportDir(filepath.Dir(file), 0)
	return p != nil && (slices.Contains(p.IgnoredGoFiles, name) || slices.Contains(p.IgnoredOtherFiles, name))
}

// namedInfo has the name of a link, with the rest of what the link leads to.
type namedInfo struct {
	fs.FileInfo
	name string
}

func (i namedInfo) Name() string { return i.name }

// Endless reports whether reading a file whole might not end, as that of a link
// to /dev/zero: go stops at the first NUL of a Go file.
func Endless(fi fs.FileInfo) bool { return fi.Mode()&(fs.ModeNamedPipe|fs.ModeDevice) != 0 }

// ReadFile is os.ReadFile, but an Endless file is an error. It is for files whose names come
// from a directory or from git, and not from the packages that go lists.
func ReadFile(name string) ([]byte, error) {
	fi, err := os.Stat(name)
	if err != nil {
		return nil, err
	}
	if Endless(fi) {
		return nil, &fs.PathError{Op: "read", Path: name, Err: errors.New("not a regular file")}
	}
	return os.ReadFile(name)
}

// refuseDenied gives the packages with a Go file that golyze has no permission to read
// the error that go has for them. go takes a package that was not edited in the last
// seconds from its index and opens none of its files, so it does not notice, and the
// permissions change no time of the file.
func refuseDenied(all []*listed, o Options, env map[string]string) {
	modcache := ModCacheOf(env)
	for _, l := range all {
		if l.Standard || l.Error != nil || modcache.Holds(l.Dir) {
			continue
		}
		var files []string
		refused := func(name string) bool {
			path := name // that of a test main is absolute
			if !filepath.IsAbs(path) {
				path = filepath.Join(l.Dir, name)
			}
			if o.Edited[path] != "" || !denied(path) {
				return false
			}
			files = append(files, name)
			if l.Error == nil {
				err := &fs.PathError{Op: "open", Path: path, Err: fs.ErrPermission}
				l.Error = &struct{ Pos, Err string }{Err: err.Error()}
			}
			return true
		}
		l.GoFiles = slices.DeleteFunc(slices.Clone(l.GoFiles), refused)
		l.CgoFiles = slices.DeleteFunc(slices.Clone(l.CgoFiles), refused)
		l.InvalidGoFiles = append(slices.Clip(l.InvalidGoFiles), files...)
	}
}

// dropEndless takes the Endless files that the build leaves out from a listing.
// go never opens them, but golyze hashes such files and analyzers read them.
// The module cache holds regular files only.
func dropEndless(all []*listed, modcache ModCache) {
	for _, l := range all {
		if l.Standard || modcache.Holds(l.Dir) {
			continue
		}
		is := func(name string) bool {
			fi, err := os.Stat(filepath.Join(l.Dir, name))
			return err == nil && Endless(fi)
		}
		for _, files := range []*[]string{&l.IgnoredGoFiles, &l.IgnoredOtherFiles} {
			// The variants of a package can share the slice.
			if slices.ContainsFunc(*files, is) {
				*files = slices.DeleteFunc(slices.Clone(*files), is)
			}
		}
	}
}
