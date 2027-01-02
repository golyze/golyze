package load

import (
	"bytes"
	"context"
	"go/ast"
	gobuild "go/build"
	"go/parser"
	"go/token"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/golyze/golyze/internal/pathname"
)

// speculation is a `go list -compiled` started with the first listing, for
// the packages a scan of file headers expects to use cgo. The first listing
// stays the source of truth: compileCgo takes from it only the packages
// the listing says use cgo, and lists again any it did not cover.
type speculation struct {
	root     string // the directory the patterns are relative to
	resolved string // root with symbolic links resolved
	start    time.Time
	dirs     []string // the scanned package directories, relative to root
	done     chan struct{}
	building chan struct{} // closed when go list starts building
	files    map[string][]string
	err      error
	cancel   context.CancelFunc
}

// speculate scans the directories of the patterns for packages that use
// cgo and starts listing their compiled files. It returns nil when there is
// nothing to list. buildCache tells whether the Go build cache existed
// before the go commands of this load started.
func speculate(o Options, buildCache bool) *speculation {
	// Without a build cache the listing has to build and stops at its
	// first command, having only taken cores from the first listing
	// (go-sqlite3's ci-cold CPU time, +6%).
	if !o.EarlyCgo || !buildCache {
		return nil
	}
	root, ctxt, ok := scanContext(o)
	if !ok {
		return nil
	}
	return startSpeculation(o, root, scanCgoDirs(root, o.Patterns, ctxt))
}

// hasBuildCache reports whether the go command's build cache directory
// exists; a GOCACHE set in the go env file is not seen.
func hasBuildCache(o Options) bool {
	dir := envLookup(o)("GOCACHE")
	if dir == "off" {
		return false
	}
	if dir == "" {
		ucd, err := os.UserCacheDir()
		if err != nil {
			return false
		}
		dir = filepath.Join(ucd, "go-build")
	}
	_, err := os.Stat(dir)
	return err == nil
}

// envLookup reads the environment the go commands of the load run with.
func envLookup(o Options) func(string) string {
	if o.Env == nil {
		return os.Getenv
	}
	return func(k string) string {
		v := ""
		for _, kv := range o.Env {
			if key, val, ok := strings.Cut(kv, "="); ok && key == k {
				v = val
			}
		}
		return v
	}
}

func startSpeculation(o Options, root string, dirs []string) *speculation {
	if len(dirs) == 0 {
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	s := newSpeculation(root, dirs, cancel)
	patterns := make([]string, len(dirs))
	for i, d := range dirs {
		patterns[i] = "." + string(filepath.Separator) + d
	}
	go func() {
		defer close(s.done)
		var once sync.Once
		// A go list that has to build compiles all of the C code, and the
		// cgo tool compileCgo starts wins that race; left running from here,
		// it only took cores from the first listing (go-sqlite3's ci-cold).
		building := func() {
			once.Do(func() {
				close(s.building)
				cancel()
			})
		}
		// With -deps it also lists the cgo packages of other modules that
		// these import, such as fyne's go-gl bindings; without, they waited
		// for a listing of their own after the first.
		var c *compiled
		if c, s.err = listCompiled(ctx, o, patterns, true, building); s.err == nil {
			s.files = c.files
		}
	}()
	return s
}

func newSpeculation(root string, dirs []string, cancel context.CancelFunc) *speculation {
	s := &speculation{root: root, dirs: dirs, start: time.Now(), done: make(chan struct{}), building: make(chan struct{}), cancel: cancel}
	s.resolved, _ = filepath.EvalSymlinks(root)
	return s
}

// covers reports whether the speculation listed the package's directory.
func (s *speculation) covers(p *Package) bool {
	if s == nil {
		return false
	}
	for _, root := range []string{s.root, s.resolved} {
		if root == "" {
			continue
		}
		rel, err := filepath.Rel(root, p.Dir)
		if err == nil && slices.Contains(s.dirs, rel) {
			return true
		}
	}
	return false
}

// reach returns the packages the speculation lists: those in its
// directories and their dependencies.
func (s *speculation) reach(g *Graph) map[*Package]bool {
	out := map[*Package]bool{}
	if s == nil {
		return out
	}
	var visit func(p *Package)
	visit = func(p *Package) {
		if out[p] {
			return
		}
		out[p] = true
		for _, dep := range p.Imports {
			visit(dep)
		}
	}
	for _, p := range g.Packages {
		if p.ForTest == "" && s.covers(p) {
			visit(p)
		}
	}
	return out
}

// stop ends the listing and waits for it.
func (s *speculation) stop() {
	if s != nil {
		s.cancel()
		<-s.done
	}
}

// scanContext returns the directory the patterns are relative to and the
// build context the go command would apply, as far as the environment
// tells without asking it, when cgo is enabled.
func scanContext(o Options) (string, *gobuild.Context, bool) {
	root, ctxt, ok := buildContext(o)
	if !ok || !ctxt.CgoEnabled {
		return "", nil, false
	}
	return root, ctxt, true
}

func buildContext(o Options) (string, *gobuild.Context, bool) {
	ctxt := gobuild.Default
	getenv := envLookup(o)
	if v := getenv("GOOS"); v != "" {
		ctxt.GOOS = v
	}
	if v := getenv("GOARCH"); v != "" {
		ctxt.GOARCH = v
	}
	switch getenv("CGO_ENABLED") {
	case "0":
		ctxt.CgoEnabled = false
	case "1":
		ctxt.CgoEnabled = true
	}
	ctxt.BuildTags = o.Tags
	root := o.Dir
	if root == "" {
		wd, err := os.Getwd()
		if err != nil {
			return "", nil, false
		}
		root = wd
	}
	if !filepath.IsAbs(root) {
		abs, err := filepath.Abs(root)
		if err != nil {
			return "", nil, false
		}
		root = abs
	}
	return root, &ctxt, true
}

// BuildContext returns the build context the go command would apply, as
// far as the environment tells without asking it.
func BuildContext(o Options) (*gobuild.Context, bool) {
	_, ctxt, ok := buildContext(o)
	return ctxt, ok
}

// PatternDirs calls fn, from several goroutines at once, with each
// directory the patterns would match and its entries. The patterns must
// all be directories ("./x", "./x/..."), as golyze is run; for any other
// pattern it calls fn for nothing and returns false, since resolving
// import paths is go list's work.
func PatternDirs(o Options, fn func(dir string, entries []fs.DirEntry)) bool {
	root, _, ok := buildContext(o)
	return ok && walkPatterns(root, o.Patterns, fn)
}

// scanCgoDirs returns the directories, relative to root, that hold a Go
// file importing "C" under ctxt, or nothing when a pattern is not a
// directory.
func scanCgoDirs(root string, patterns []string, ctxt *gobuild.Context) []string {
	var mu sync.Mutex
	var found []string
	walkPatterns(root, patterns, func(dir string, entries []fs.DirEntry) {
		if !importsC(ctxt, dir, entries) {
			return
		}
		if rel, ok := pathname.Below(root, dir); ok {
			mu.Lock()
			found = append(found, rel)
			mu.Unlock()
		}
	})
	slices.Sort(found)
	return slices.Compact(found)
}

// walkPatterns calls fn with each directory the patterns match, relative
// to root, and reports whether every pattern was a directory.
func walkPatterns(root string, patterns []string, fn func(dir string, entries []fs.DirEntry)) bool {
	if len(patterns) == 0 {
		patterns = []string{"./..."}
	}
	type walk struct {
		dir       string
		recursive bool
	}
	var walks []walk
	for _, pat := range patterns {
		dir, recursive := strings.CutSuffix(pat, "/...")
		if pat == "..." {
			dir, recursive = ".", true
		}
		if !gobuild.IsLocalImport(dir) && !filepath.IsAbs(dir) || strings.Contains(dir, "...") {
			return false
		}
		if !filepath.IsAbs(dir) {
			dir = filepath.Join(root, dir)
		}
		walks = append(walks, walk{dir, recursive})
	}
	var wg sync.WaitGroup
	sem := make(chan struct{}, 8)
	// visit reads each directory once, for its Go files and its
	// subdirectories; filepath.WalkDir would read it a second time.
	var visit func(dir string, recursive, top bool)
	visit = func(dir string, recursive, top bool) {
		sem <- struct{}{}
		entries, err := os.ReadDir(dir)
		nested := !top && slices.ContainsFunc(entries, func(e fs.DirEntry) bool { return e.Name() == "go.mod" && !e.IsDir() })
		entries = slices.DeleteFunc(entries, func(e fs.DirEntry) bool { return EndlessGoFile(dir, e) })
		if err == nil && !nested {
			fn(dir, entries)
		}
		<-sem
		if nested || !recursive {
			return
		}
		for _, e := range entries {
			name := e.Name()
			if !e.IsDir() || SkippedDir(name) {
				continue
			}
			wg.Go(func() { visit(filepath.Join(dir, name), true, false) })
		}
	}
	for _, w := range walks {
		wg.Go(func() { visit(w.dir, w.recursive, true) })
	}
	wg.Wait()
	return true
}

// EndlessGoFile is Endless for the entry of a Go file in dir. Most need no stat.
func EndlessGoFile(dir string, e fs.DirEntry) bool {
	if e.IsDir() || e.Type().IsRegular() || !strings.HasSuffix(e.Name(), ".go") {
		return false
	}
	fi, err := os.Stat(filepath.Join(dir, e.Name()))
	return err == nil && Endless(fi)
}

// GoFilesIn returns the files in dir that go takes for Go files by their names, but for
// those that are Endless.
func GoFilesIn(dir string) []string {
	entries, _ := os.ReadDir(dir)
	var out []string
	for _, e := range entries {
		name := e.Name()
		if !e.IsDir() && strings.HasSuffix(name, ".go") && !strings.HasPrefix(name, ".") && !strings.HasPrefix(name, "_") && !EndlessGoFile(dir, e) {
			out = append(out, filepath.Join(dir, name))
		}
	}
	return out
}

var quotedC = []byte(`"C"`)

// importsC reports whether a Go file of the directory that the build
// context includes imports "C".
func importsC(ctxt *gobuild.Context, dir string, entries []fs.DirEntry) bool {
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil || !bytes.Contains(b, quotedC) {
			continue
		}
		f, err := parser.ParseFile(token.NewFileSet(), name, b, parser.ImportsOnly)
		if err != nil || !usesC(f) {
			continue
		}
		c := *ctxt
		c.OpenFile = func(string) (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(b)), nil }
		if ok, err := c.MatchFile(dir, name); err == nil && ok {
			return true
		}
	}
	return false
}

func usesC(f *ast.File) bool {
	return slices.ContainsFunc(f.Imports, func(s *ast.ImportSpec) bool { return s.Path.Value == `"C"` })
}
