package load

import (
	"errors"
	gobuild "go/build"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Unreadable returns what go reads to load the package in dir and has no
// permission to: dir itself, or Go files in it. A file that its name leaves
// out of the build of g is one that go never opens. A link that leads nowhere,
// or to itself, or a socket is not a matter of permission.
func Unreadable(g *Graph, tags []string, dir string) []string {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrPermission) {
		return []string{dir}
	}
	ctxt := gobuild.Default
	ctxt.GOOS, ctxt.GOARCH, ctxt.BuildTags = g.GoEnv["GOOS"], g.GoEnv["GOARCH"], tags
	var out []string
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") {
			continue
		}
		path := filepath.Join(dir, name)
		// Opening a pipe would not end.
		if fi, err := os.Stat(path); err == nil && !fi.Mode().IsRegular() {
			continue
		}
		if _, err := ctxt.MatchFile(dir, name); errors.Is(err, fs.ErrPermission) {
			out = append(out, path)
		}
	}
	return out
}
