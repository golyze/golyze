package load

import (
	"errors"
	gobuild "go/build"
	"io/fs"
	"os"
	"path/filepath"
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
	ctxt := gobuild.Default
	ctxt.GOOS, ctxt.GOARCH, ctxt.BuildTags = g.GoEnv["GOOS"], g.GoEnv["GOARCH"], tags
	var out []UnreadFile
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") {
			continue
		}
		path := filepath.Join(dir, name)
		// go passes over a link to a directory. Reading a pipe or a device
		// might not end.
		if fi, err := os.Stat(path); err == nil && fi.Mode()&(fs.ModeDir|fs.ModeNamedPipe|fs.ModeDevice) != 0 {
			continue
		}
		if _, err := ctxt.MatchFile(dir, name); err != nil {
			out = append(out, UnreadFile{path, err})
		}
	}
	return out
}
