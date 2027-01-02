package load

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	gobuild "go/build"
	"go/version"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/mod/modfile"
	"golang.org/x/mod/module"

	"github.com/golyze/golyze/internal/pathname"
)

// unsupported is the own lister declining an input it does not reproduce
// `go list` on; the run lists with `go list` instead.
type unsupported struct{ reason string }

func (u *unsupported) Error() string { return "own lister: " + u.reason }

func decline(format string, args ...any) error {
	return &unsupported{fmt.Sprintf(format, args...)}
}

// ownPkg is one package the own lister loaded, before test variants.
type ownPkg struct {
	path     string // import path, the vendor/ path for std's vendored packages
	dir      string
	bp       *gobuild.Package
	module   *Module
	standard bool
	matched  bool
	// imports are the resolved packages of bp.Imports, in that order,
	// and deps the implicit ones (cgo's runtime/cgo, a main package's
	// linker dependencies) that are not in Imports.
	imports []*ownPkg
	deps    []*ownPkg
	// importMap maps an import as written to the path it resolved to,
	// where they differ.
	importMap map[string]string
	embed     []string

	testImports, xtestImports []*ownPkg
	testEmbed, xtestEmbed     []string
}

// ownLister holds one run of the own lister.
type ownLister struct {
	o    Options
	env  map[string]string
	ctxt gobuild.Context
	mod  *moduleSet

	// reading holds a place for each directory that is read at the same time. There are
	// more places than CPUs, for a disk that has to be waited for.
	reading chan struct{}

	mu    sync.Mutex
	pkgs  map[string]*ownPkg
	loads map[string]*ownLoad
	err   error
	folds map[string]string // lower-cased import path → import path
	found map[foundKey]found
	src   *Sources
	cwd   string // the go command's working directory, see goCwd
	// added are the Options.Edited files that are not on disk, by directory.
	added map[string][]fs.FileInfo
}

// ownLoad is a package that is read once, whoever asks for it first.
type ownLoad struct {
	once sync.Once
	p    *ownPkg
	err  error
}

// An import path resolves the same way from every importer but std,
// which sees GOROOT/src/vendor.
type foundKey struct {
	imp string
	std bool
}

type found struct {
	ip, dir string
	m       *Module
	std     bool
	err     error
}

// listOwn lists o's packages as `go list -e -deps [-test] -json` would,
// in dependency order, or returns *unsupported.
func listOwn(o Options, env map[string]string) ([]*listed, error) {
	c := startOwnContext(o)
	defer c.stop()
	out, _, err := listOwnWith(o, env, c)
	return out, err
}

func listOwnWith(o Options, env map[string]string, c *ownContextCall) ([]*listed, *Sources, error) {
	l, err := newOwnLister(o, env, c)
	if err != nil {
		return nil, nil, err
	}
	matched, err := l.match()
	if err != nil {
		return nil, nil, err
	}
	if err := l.loadAll(matched); err != nil {
		return nil, nil, err
	}
	if l.importCycle() {
		return nil, nil, decline("import cycle")
	}
	all, err := l.output(matched)
	return all, l.src, err
}

// allowedGoFlags are the GOFLAGS the own lister reproduces; any other flag
// can change what go list reports.
var allowedGoFlags = map[string]bool{"-tags": true, "-mod": true, "-buildvcs": true, "-trimpath": true, "-p": true}

func newOwnLister(o Options, env map[string]string, c *ownContextCall) (*ownLister, error) {
	for _, k := range []string{"GOROOT", "GOVERSION", "GOOS", "GOARCH", "GOMODCACHE"} {
		if env[k] == "" {
			return nil, decline("go env %s is empty", k)
		}
	}
	workspace := env["GOWORK"] != "" && env["GOWORK"] != "off"
	if env["GO111MODULE"] == "off" || !workspace && env["GOMOD"] == os.DevNull {
		return nil, decline("not in module mode")
	}
	if f := env["GOFIPS140"]; f != "" && f != "off" && f != "latest" {
		return nil, decline("GOFIPS140=%s", f)
	}
	if !sameMinor(env["GOVERSION"], runtime.Version()) {
		return nil, decline("toolchain %s, golyze built with %s", env["GOVERSION"], runtime.Version())
	}
	switch env["GOOS"] + "/" + env["GOARCH"] {
	case "linux/amd64", "linux/arm64", "darwin/amd64", "darwin/arm64", "windows/amd64", "windows/arm64":
	default:
		return nil, decline("platform %s/%s", env["GOOS"], env["GOARCH"])
	}
	modFlag := ""
	for f := range strings.FieldsSeq(env["GOFLAGS"]) {
		name, val, _ := strings.Cut(f, "=")
		name = "-" + strings.TrimLeft(name, "-")
		if !allowedGoFlags[name] {
			return nil, decline("GOFLAGS %s", f)
		}
		if name == "-mod" {
			if val != "vendor" && val != "readonly" {
				return nil, decline("GOFLAGS %s", f)
			}
			modFlag = val
		}
	}
	mod, err := loadModuleSet(env, modFlag)
	if err != nil {
		return nil, err
	}
	<-c.done
	if c.err != nil {
		return nil, c.err
	}
	if o.Known != nil && o.Known.goVersion != env["GOVERSION"] {
		o.Known = nil // an update of Go can keep the path of its files
	}
	ctx := c.ctxt
	ctx.GOROOT = env["GOROOT"]
	ctx.GOOS = env["GOOS"]
	ctx.GOARCH = env["GOARCH"]
	ctx.BuildTags = buildTags(o.Tags, env["GOFLAGS"])
	l := &ownLister{o: o, env: env, ctxt: ctx, mod: mod, pkgs: map[string]*ownPkg{}, loads: map[string]*ownLoad{}, reading: make(chan struct{}, 4*runtime.GOMAXPROCS(0)), folds: map[string]string{}, found: map[foundKey]found{}, src: &Sources{m: map[string]source{}}}
	if l.cwd, err = goCwd(o); err != nil {
		return nil, decline("working directory: %v", err)
	}
	if l.added, err = addedFiles(o.Edited); err != nil {
		return nil, err
	}
	return l, nil
}

// addedFiles returns the edited files that are not on disk, by directory. It
// declines the first Go file of a directory: the walk of a pattern and the
// search for an import look for a package on disk.
func addedFiles(edited map[string]string) (map[string][]fs.FileInfo, error) {
	added := map[string][]fs.FileInfo{}
	for _, name := range slices.Sorted(maps.Keys(edited)) {
		if _, err := os.Lstat(name); !errors.Is(err, fs.ErrNotExist) {
			continue
		}
		dir := filepath.Dir(name)
		if !isGoDir(dir) {
			return nil, decline("%s is the first Go file of its directory", name)
		}
		added[dir] = append(added[dir], entryInfo{newFile(filepath.Base(name))})
	}
	return added, nil
}

// newFile is the directory entry of a file that is not on disk.
type newFile string

func (f newFile) Name() string               { return string(f) }
func (newFile) IsDir() bool                  { return false }
func (newFile) Type() fs.FileMode            { return 0 }
func (f newFile) Info() (fs.FileInfo, error) { return entryInfo{f}, nil }

// withAdded is read, or the directory itself when it is nil, with the files
// added. The tests of a package that no pattern matches are left out.
func withAdded(read func(string) ([]fs.FileInfo, error), added []fs.FileInfo, tests bool) func(string) ([]fs.FileInfo, error) {
	if read == nil {
		read = func(dir string) ([]fs.FileInfo, error) {
			es, err := os.ReadDir(dir)
			if err != nil {
				return nil, err
			}
			out := make([]fs.FileInfo, len(es))
			for i, e := range es {
				out[i] = entryInfo{e}
			}
			return out, nil
		}
	}
	return func(dir string) ([]fs.FileInfo, error) {
		out, err := read(dir)
		if err != nil {
			return nil, err
		}
		for _, f := range added {
			if tests || !strings.HasSuffix(f.Name(), "_test.go") {
				out = append(out, f)
			}
		}
		slices.SortFunc(out, func(a, b fs.FileInfo) int { return strings.Compare(a.Name(), b.Name()) })
		return out, nil
	}
}

func sameMinor(a, b string) bool {
	minor := func(v string) string {
		v = strings.TrimPrefix(v, "go")
		parts := strings.SplitN(v, ".", 3)
		if len(parts) < 2 {
			return v
		}
		n := parts[1]
		if i := strings.IndexAny(n, "-+abcdefghijklmnopqrstuvwxyz "); i >= 0 {
			n = n[:i]
		}
		return parts[0] + "." + n
	}
	return minor(a) == minor(b)
}

// ownContextCall reads the build context beside go env, which it does not
// need, so neither waits for the other.
type ownContextCall struct {
	done   chan struct{}
	cancel context.CancelFunc
	ctxt   gobuild.Context
	err    error
}

func startOwnContext(o Options) *ownContextCall {
	ctx, cancel := context.WithCancel(context.Background())
	c := &ownContextCall{done: make(chan struct{}), cancel: cancel}
	go func() {
		defer close(c.done)
		c.ctxt, c.err = ownContext(ctx, o)
	}()
	return c
}

// stop ends the call, which a decline leaves unread, and waits for the go
// command to exit.
func (c *ownContextCall) stop() {
	c.cancel()
	<-c.done
}

// ownContext asks the go command for the parts of its build context that
// go env does not show: the tool tags (experiments on by default, the
// architecture level) and the release tags.
func ownContext(ctx context.Context, o Options) (gobuild.Context, error) {
	out, err := o.goCommand().Output(ctx, "list", "-e", "-f", "{{context.CgoEnabled}}|{{join context.ToolTags \",\"}}|{{join context.ReleaseTags \",\"}}", "unsafe")
	if err != nil {
		return gobuild.Context{}, decline("reading the build context: %v", err)
	}
	parts := strings.Split(strings.TrimSpace(string(out)), "|")
	if len(parts) != 3 {
		return gobuild.Context{}, decline("build context %q", out)
	}
	c := gobuild.Default
	c.GOPATH = ""
	c.CgoEnabled = parts[0] == "true"
	c.ToolTags = splitNonEmpty(parts[1])
	c.ReleaseTags = splitNonEmpty(parts[2])
	c.Dir = o.Dir
	return c, nil
}

func splitNonEmpty(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(s, ",")
}

// match finds the packages the patterns name: the walk `go list` does for
// ./... and its relatives within the main modules.
func (l *ownLister) match() ([]*ownPkg, error) {
	patterns := l.o.Patterns
	if len(patterns) == 0 {
		patterns = []string{"./..."}
	}
	var dirs []string
	seen := map[string]bool{}
	perPattern := make([][]string, len(patterns))
	n := 0
	add := func(d string) {
		perPattern[n] = append(perPattern[n], d)
		if !seen[d] {
			seen[d] = true
			dirs = append(dirs, d)
		}
	}
	for i, pat := range patterns {
		n = i
		rel, wild := strings.CutSuffix(pat, "/...")
		if pat == "..." {
			rel, wild = ".", true
		}
		if rel != "." && !strings.HasPrefix(rel, "./") || strings.ContainsAny(rel, "*?[\\") || strings.Contains(rel, "...") || slices.Contains(strings.Split(rel, "/"), "vendor") {
			return nil, decline("pattern %s", pat)
		}
		start := filepath.Join(l.cwd, filepath.FromSlash(rel))
		if !wild {
			add(start)
			continue
		}
		// go takes the ignore directives of the last main module, in
		// go.work's order, whose tree holds the pattern's directory.
		var root *mainModule
		for _, m := range l.mod.mains {
			if pathname.Within(m.Dir, start) {
				root = m
			}
		}
		if root == nil {
			return nil, decline("pattern %s outside the main modules", pat)
		}
		if err := walkPattern(start, func(d string) bool { return ignored(root, d) }, add); err != nil {
			return nil, decline("walking %s: %v", start, err)
		}
	}
	loads := make([]func() (*ownPkg, error), len(dirs))
	paths := make([]string, len(dirs))
	for i, dir := range dirs {
		m := l.mod.mainFor(dir)
		if m == nil {
			return nil, decline("%s is outside the main modules", dir)
		}
		rel, _ := filepath.Rel(m.Dir, dir)
		ip := m.Path
		if rel != "." {
			ip += "/" + filepath.ToSlash(rel)
		}
		// A module can have the name of a package of the standard library, as sort or log.
		if first, _, _ := strings.Cut(ip, "/"); !strings.Contains(first, ".") && stdDirs.has(filepath.Join(l.ctxt.GOROOT, "src", filepath.FromSlash(ip))) {
			return nil, decline("ambiguous import %s: in the standard library and in %s", ip, dir)
		}
		mod := m.Module
		paths[i] = ip
		loads[i] = started(func() (*ownPkg, error) { return l.load(ip, dir, &mod, false, true) })
	}
	var out []*ownPkg
	held := map[string]bool{}
	for i, dir := range dirs {
		ip := paths[i]
		p, err := loads[i]()
		if err != nil {
			if _, ok := errors.AsType[*gobuild.NoGoError](err); ok {
				continue
			}
			return nil, err
		}
		// go checks the path only of a directory that holds a package.
		if err := module.CheckImportPath(ip); err != nil {
			return nil, decline("%v", err)
		}
		if strings.HasPrefix(ip, "mod/") {
			return nil, decline("import path %s, which go does not allow", ip)
		}
		// go -pgo=auto builds a main package with a default.pgo, and
		// its dependencies, apart; go list shows those copies.
		if p.bp.Name == "main" {
			if _, err := os.Stat(filepath.Join(dir, "default.pgo")); err == nil {
				return nil, decline("%s has a PGO profile", ip)
			}
		}
		out = append(out, p)
		held[dir] = true
	}
	// go says which pattern matched nothing.
	for i, pat := range patterns {
		if !slices.ContainsFunc(perPattern[i], func(d string) bool { return held[d] }) {
			return nil, decline("pattern %s matched no packages", pat)
		}
	}
	return out, nil
}

// ignored reports whether a go.mod ignore directive of m covers dir: one
// starting with ./ covers that directory under the module root, any other
// a directory of that name anywhere in the module.
func ignored(m *mainModule, dir string) bool {
	if len(m.ignore) == 0 {
		return false
	}
	rel, err := filepath.Rel(m.Dir, dir)
	if err != nil || rel == "." {
		return false
	}
	norm := func(p string) string {
		p = filepath.ToSlash(p)
		if !strings.HasPrefix(p, "/") {
			p = "/" + p
		}
		if !strings.HasSuffix(p, "/") {
			p += "/"
		}
		return p
	}
	d := norm(rel)
	for _, pat := range m.ignore {
		if r, ok := strings.CutPrefix(pat, "./"); ok {
			if strings.HasPrefix(d, norm(r)) {
				return true
			}
		} else if strings.Contains(d, norm(pat)) {
			return true
		}
	}
	return false
}

// IgnoredByGoMod reports whether an ignore directive of the go.mod in root
// keeps dir out of patterns such as ./...; an unreadable go.mod ignores
// nothing.
func IgnoredByGoMod(root, dir string) bool { return Ignores(root)(dir) }

// Ignores is IgnoredByGoMod for many directories of one module, whose go.mod
// it reads once.
func Ignores(root string) func(dir string) bool {
	m := &mainModule{Module: Module{Dir: root}}
	ignores, err := GoModIgnores(root)
	if err == nil {
		for _, ig := range ignores {
			m.ignore = append(m.ignore, ig.Path)
		}
	}
	return func(dir string) bool { return ignored(m, dir) }
}

// GoModIgnore is an ignore directive of a go.mod.
type GoModIgnore struct {
	Path string
	Line int
}

// GoModIgnores lists the ignore directives of the go.mod in root.
func GoModIgnores(root string) ([]GoModIgnore, error) {
	path := filepath.Join(root, "go.mod")
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	f, err := modfile.Parse(path, data, nil)
	if err != nil {
		return nil, err
	}
	var out []GoModIgnore
	for _, ig := range f.Ignore {
		out = append(out, GoModIgnore{ig.Path, ig.Syntax.Start.Line})
	}
	return out, nil
}

// started runs f in the background and returns a function that waits for its result.
func started[T any](f func() (T, error)) func() (T, error) {
	f = sync.OnceValues(f)
	go func() { _, _ = f() }()
	return f
}

// load reads the package at dir once; matched packages keep their test
// files. They are loaded before all others.
func (l *ownLister) load(ip, dir string, m *Module, std, matched bool) (*ownPkg, error) {
	l.mu.Lock()
	ld := l.loads[ip]
	if ld == nil {
		ld = &ownLoad{}
		l.loads[ip] = ld
	}
	l.mu.Unlock()
	ld.once.Do(func() { ld.p, ld.err = l.read(ip, dir, m, std, matched) })
	if ld.err != nil {
		// A matched directory without Go files is no error, an import of it is.
		l.mu.Lock()
		if l.loads[ip] == ld {
			delete(l.loads, ip)
		}
		l.mu.Unlock()
	}
	return ld.p, ld.err
}

func (l *ownLister) read(ip, dir string, m *Module, std, matched bool) (*ownPkg, error) {
	l.reading <- struct{}{}
	defer func() { <-l.reading }()
	ctxt := l.ctxt
	if !matched {
		// The tests of a dependency are not listed: skip reading them.
		ctxt.ReadDir = func(d string) ([]fs.FileInfo, error) {
			es, err := os.ReadDir(d)
			if err != nil {
				return nil, err
			}
			out := make([]fs.FileInfo, 0, len(es))
			for _, e := range es {
				if strings.HasSuffix(e.Name(), "_test.go") {
					continue
				}
				out = append(out, entryInfo{e})
			}
			return out, nil
		}
	}
	if !std {
		// Read whole once: the parser and the hasher take these bytes.
		ctxt.OpenFile = func(name string) (io.ReadCloser, error) {
			if !strings.HasSuffix(name, ".go") {
				return os.Open(name)
			}
			info, err := os.Stat(cmp.Or(l.o.Edited[name], name))
			if err != nil {
				return nil, err
			}
			// go list says what is wrong with it.
			if Endless(info) {
				return nil, fmt.Errorf("%s is a device or a pipe", name)
			}
			b, err := os.ReadFile(cmp.Or(l.o.Edited[name], name))
			if err != nil {
				return nil, err
			}
			l.src.put(name, b, info)
			return io.NopCloser(bytes.NewReader(b)), nil
		}
	}
	// go/build looks for the root that dir is below, which resolves the symbolic links of
	// every directory on the way. Nothing here reads what it finds.
	ctxt.HasSubdir = func(string, string) (string, bool) { return "", false }
	if added := l.added[dir]; len(added) > 0 {
		ctxt.ReadDir = withAdded(ctxt.ReadDir, added, matched)
	}
	importDir := ctxt.ImportDir
	if std && !matched {
		importDir = stdDirs.reader(ctxt)
	}
	var bp *gobuild.Package
	if !matched {
		bp = l.o.Known.read(ip, dir)
	}
	var err error
	if bp == nil {
		bp, err = importDir(dir, 0)
	}
	if err != nil {
		var noGo *gobuild.NoGoError
		if errors.As(err, &noGo) && matched {
			return nil, err
		}
		return nil, decline("%s: %v", ip, err)
	}
	if len(bp.InvalidGoFiles) > 0 {
		return nil, decline("%s: invalid files %v", ip, bp.InvalidGoFiles)
	}
	if err := checkNames(ip, dir, bp, nil); err != nil {
		return nil, err
	}
	p := &ownPkg{path: ip, dir: dir, bp: bp, module: m, standard: std, matched: matched, importMap: map[string]string{}}
	if !l.ctxt.CgoEnabled {
		// go clears these rather than ignore them when cgo is off.
		bp.CFiles, bp.CXXFiles, bp.MFiles, bp.SwigFiles, bp.SwigCXXFiles = nil, nil, nil, nil, nil
	}
	if len(bp.CFiles)+len(bp.CXXFiles)+len(bp.MFiles)+len(bp.FFiles) > 0 && len(bp.CgoFiles) == 0 {
		return nil, decline("%s: C sources without cgo", ip)
	}
	if len(bp.SwigFiles)+len(bp.SwigCXXFiles) > 0 {
		return nil, decline("%s: SWIG", ip)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	low := strings.ToLower(ip)
	if other, ok := l.folds[low]; ok && other != ip {
		return nil, decline("case-insensitive import collision %s and %s", ip, other)
	}
	l.folds[low] = ip
	l.pkgs[ip] = p
	return p, nil
}

// stdDirs holds the packages of the standard library that this process has
// read. The tests run golyze hundreds of times in a process, each time with an
// empty cache, and spent most of their time opening these files again.
var stdDirs sharedDirs

// sharedDirs reads each directory once per build context.
type sharedDirs struct {
	m     sync.Map
	found sync.Map // directory with Go files -> its fs.FileInfo when it was read
}

// has is isGoDir, which reads a directory with Go files again only after its list of
// names changed. To keep a yes for good would save no more CPU time in the tests, and
// miss a package that goes away.
func (s *sharedDirs) has(dir string) bool {
	now, err := os.Stat(dir)
	if err != nil {
		return false
	}
	if was, ok := s.found.Load(dir); ok {
		if was := was.(fs.FileInfo); os.SameFile(was, now) && was.ModTime().Equal(now.ModTime()) {
			return true
		}
	}
	if !isGoDir(dir) {
		return false
	}
	s.found.Store(dir, now)
	return true
}

type sharedDir struct {
	dir, goroot, goos, goarch, tags string
	cgo                             bool
}

// reader returns ctxt.ImportDir, with the results shared. The contexts passed
// to it may differ in the fields of sharedDir only.
func (s *sharedDirs) reader(ctxt gobuild.Context) func(string, gobuild.ImportMode) (*gobuild.Package, error) {
	tags := fmt.Sprintf("%q", [][]string{ctxt.BuildTags, ctxt.ToolTags, ctxt.ReleaseTags})
	return func(dir string, mode gobuild.ImportMode) (*gobuild.Package, error) {
		key := sharedDir{dir: dir, goroot: ctxt.GOROOT, goos: ctxt.GOOS, goarch: ctxt.GOARCH, tags: tags, cgo: ctxt.CgoEnabled}
		read, _ := s.m.LoadOrStore(key, sync.OnceValues(func() (*gobuild.Package, error) {
			return ctxt.ImportDir(dir, mode)
		}))
		bp, err := read.(func() (*gobuild.Package, error))()
		if err != nil {
			s.m.Delete(key)
			return nil, err
		}
		// A copy, because load clears fields.
		own := *bp
		return &own, nil
	}
}

// checkNames declines a package for the names that go rejects: its own, and those
// of its files, also of one that the build leaves out.
func checkNames(ip, dir string, bp *gobuild.Package, embed []string) error {
	if !safeArg(ip) || !safeArg(path.Base(ip)) || strings.ContainsAny(dir, "\r\n") {
		return decline("%s: name of the directory", ip)
	}
	seen := map[string]string{}
	for _, list := range [][]string{bp.GoFiles, bp.CgoFiles, bp.IgnoredGoFiles, bp.IgnoredOtherFiles, bp.TestGoFiles, bp.XTestGoFiles, bp.CFiles, bp.CXXFiles, bp.MFiles, bp.HFiles, bp.FFiles, bp.SFiles, bp.SysoFiles, bp.SwigFiles, bp.SwigCXXFiles, embed} {
		for _, f := range list {
			if strings.HasPrefix(f, "_cgo_") || !safeArg(f) {
				return decline("%s: file name %s", ip, f)
			}
			low := strings.ToLower(f)
			if other, ok := seen[low]; ok && other != f {
				return decline("%s: case-insensitive file collision", ip)
			}
			seen[low] = f
		}
	}
	return nil
}

// loadAll loads the dependencies of the matched packages, their tests'
// dependencies included.
func (l *ownLister) loadAll(matched []*ownPkg) error {
	var wg sync.WaitGroup
	var visit func(p *ownPkg)
	done := map[*ownPkg]bool{}
	var mu sync.Mutex
	fail := func(err error) {
		l.mu.Lock()
		if l.err == nil {
			l.err = err
		}
		l.mu.Unlock()
	}
	visit = func(p *ownPkg) {
		mu.Lock()
		if done[p] {
			mu.Unlock()
			return
		}
		done[p] = true
		mu.Unlock()
		wg.Go(func() {
			if err := l.resolveImports(p); err != nil {
				fail(err)
				return
			}
			for _, q := range p.imports {
				visit(q)
			}
			for _, q := range p.deps {
				visit(q)
			}
			for _, q := range p.testImports {
				visit(q)
			}
			for _, q := range p.xtestImports {
				visit(q)
			}
		})
	}
	for _, p := range matched {
		visit(p)
	}
	if l.o.Tests {
		for _, ip := range append(slices.Clone(testMainDeps), "runtime") {
			q, err := l.stdPackage(ip)
			if err != nil {
				fail(err)
				break
			}
			visit(q)
		}
	}
	wg.Wait()
	return l.err
}

// resolveImports resolves p's imports, and its tests' when it is matched.
func (l *ownLister) resolveImports(p *ownPkg) error {
	bp := p.bp
	res := func(imps []string) ([]*ownPkg, error) {
		imps = slices.DeleteFunc(slices.Clone(imps), func(imp string) bool { return imp == "C" })
		out := make([]*ownPkg, len(imps))
		errs := make([]error, len(imps))
		var wg sync.WaitGroup
		for i, imp := range imps {
			resolve := func() { out[i], errs[i] = l.resolve(p, imp) }
			if l.loaded(imp, p.standard) {
				resolve()
			} else {
				wg.Go(resolve)
			}
		}
		wg.Wait()
		for i, imp := range imps {
			q, err := out[i], errs[i]
			if err != nil {
				return nil, err
			}
			if q.path != imp {
				p.importMap[imp] = q.path
			}
		}
		return out, nil
	}
	var err error
	if p.imports, err = res(bp.Imports); err != nil {
		return err
	}
	if len(bp.CgoFiles) > 0 {
		for _, imp := range cgoDeps(p.path) {
			q, err := l.resolve(p, imp)
			if err != nil {
				return err
			}
			p.deps = append(p.deps, q)
		}
	}
	if bp.Name == "main" && p.matched {
		q, err := l.resolve(p, "runtime")
		if err != nil {
			return err
		}
		p.deps = append(p.deps, q)
	}
	// The patterns are resolved against the disk, which lacks the added files.
	if len(bp.EmbedPatterns)+len(bp.TestEmbedPatterns)+len(bp.XTestEmbedPatterns) > 0 {
		for dir := range l.added {
			if pathname.Within(p.dir, dir) {
				return decline("%s: embeds beside a file that is not on disk", p.path)
			}
		}
	}
	if p.embed, err = ResolveEmbed(p.dir, bp.EmbedPatterns); err != nil {
		return decline("%s: %v", p.path, err)
	}
	if len(p.embed) > 0 {
		if err := checkNames(p.path, p.dir, bp, p.embed); err != nil {
			return err
		}
	}
	if !p.matched {
		return nil
	}
	if p.testImports, err = res(bp.TestImports); err != nil {
		return err
	}
	if p.xtestImports, err = res(bp.XTestImports); err != nil {
		return err
	}
	if p.testEmbed, err = ResolveEmbed(p.dir, bp.TestEmbedPatterns); err != nil {
		return decline("%s: %v", p.path, err)
	}
	if p.xtestEmbed, err = ResolveEmbed(p.dir, bp.XTestEmbedPatterns); err != nil {
		return decline("%s: %v", p.path, err)
	}
	return nil
}

// importCycle reports whether packages import each other in a circle, tests
// left out.
func (l *ownLister) importCycle() bool {
	const onPath, done = 1, 2
	state := make(map[*ownPkg]int, len(l.pkgs))
	var visit func(p *ownPkg) bool
	visit = func(p *ownPkg) bool {
		switch state[p] {
		case onPath:
			return true
		case done:
			return false
		}
		state[p] = onPath
		if slices.ContainsFunc(p.imports, visit) || slices.ContainsFunc(p.deps, visit) {
			return true
		}
		state[p] = done
		return false
	}
	for _, p := range l.pkgs {
		if visit(p) {
			return true
		}
	}
	return false
}

// cgoDeps are the packages go adds to a cgo package's dependencies.
func cgoDeps(ip string) []string {
	deps := []string{"unsafe"}
	if ip != "runtime/cgo" {
		deps = append(deps, "runtime/cgo")
	}
	switch ip {
	case "runtime/cgo", "runtime/race", "runtime/msan", "runtime/asan":
	default:
		deps = append(deps, "syscall")
	}
	return deps
}

// resolve finds the package imp names in importer.
func (l *ownLister) resolve(importer *ownPkg, imp string) (*ownPkg, error) {
	if imp == "" || strings.HasPrefix(imp, ".") || strings.HasPrefix(imp, "/") || strings.Contains(imp, "@") ||
		imp == "all" || imp == "std" || imp == "cmd" || strings.HasPrefix(imp, "mod/") ||
		imp == "appengine" || strings.HasPrefix(imp, "appengine/") || strings.HasPrefix(imp, "appengine_internal") {
		return nil, decline("import %q", imp)
	}
	if imp == "simd" || strings.HasPrefix(imp, "simd/") {
		return nil, decline("import %q", imp)
	}
	if strings.Contains("/"+imp+"/", "/vendor/") {
		return nil, decline("import %q", imp)
	}
	if err := module.CheckImportPath(imp); err != nil {
		return nil, decline("%v", err)
	}
	f := l.find(imp, importer.standard)
	if f.err != nil {
		return nil, f.err
	}
	if err := checkInternal(importer, f); err != nil {
		return nil, err
	}
	if err := l.mod.checkDirect(importer, f.m); err != nil {
		return nil, err
	}
	p, err := l.load(f.ip, f.dir, f.m, f.std, false)
	if err != nil {
		return nil, err
	}
	if p.bp.Name == "main" && p.dir != importer.dir {
		return nil, decline("import of main package %s", f.ip)
	}
	return p, nil
}

// loaded reports whether resolve has nothing to wait for.
func (l *ownLister) loaded(imp string, fromStd bool) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	f, ok := l.found[foundKey{imp, fromStd}]
	return ok && l.pkgs[f.ip] != nil
}

// find locates the directory of imp, once per import path.
func (l *ownLister) find(imp string, fromStd bool) found {
	k := foundKey{imp, fromStd}
	l.mu.Lock()
	f, ok := l.found[k]
	l.mu.Unlock()
	if ok {
		return f
	}
	f = l.locate(imp, fromStd)
	l.mu.Lock()
	l.found[k] = f
	l.mu.Unlock()
	return f
}

func (l *ownLister) locate(imp string, fromStd bool) found {
	var (
		ip  = imp
		dir string
		m   *Module
		std bool
	)
	first, _, _ := strings.Cut(imp, "/")
	if fromStd && strings.Contains(first, ".") {
		// std vendors golang.org/x/... under GOROOT/src/vendor.
		vd := filepath.Join(l.ctxt.GOROOT, "src", "vendor", filepath.FromSlash(imp))
		if stdDirs.has(vd) {
			ip, dir, std = "vendor/"+imp, vd, true
		}
	}
	if dir == "" && !strings.Contains(first, ".") && first != "testdata" {
		if d := filepath.Join(l.ctxt.GOROOT, "src", filepath.FromSlash(imp)); stdDirs.has(d) {
			dir, std = d, true
		}
	}
	switch {
	case dir == "":
		var err error
		dir, m, err = l.mod.locate(imp)
		if err != nil {
			return found{err: err}
		}
	case !fromStd:
		if own, _, err := l.mod.locate(imp); err == nil {
			return found{err: decline("ambiguous import %s: in the standard library and in %s", imp, own)}
		}
	}
	return found{ip: ip, dir: dir, m: m, std: std}
}

// checkInternal declines an import that breaks the internal rule.
func checkInternal(importer *ownPkg, f found) error {
	i := strings.LastIndex("/"+f.ip+"/", "/internal/")
	if i < 0 {
		return nil
	}
	parent := ""
	if i > 0 {
		parent = f.ip[:i-1]
	}
	from := importer.path
	// The parent of internal/x of the standard library holds that library alone.
	within := parent == "" || from == parent || strings.HasPrefix(from, parent+"/")
	if within && (importer.standard || !f.std) {
		return nil
	}
	return decline("%s imports internal package %s", from, f.ip)
}

// isGoDir reports whether dir holds a .go file, which is what go asks of
// a directory to provide a package.
func isGoDir(dir string) bool {
	es, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, e := range es {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".go") {
			return true
		}
	}
	return false
}

var testMainDeps = []string{"os", "reflect", "testing", "testing/internal/testdeps"}

// record is go list's record of p with the given files and imports.
func (l *ownLister) record(p *ownPkg, goFiles []string, embed []string) *listed {
	bp := p.bp
	r := &listed{
		ImportPath:         p.path,
		Name:               bp.Name,
		Dir:                p.dir,
		GoFiles:            goFiles,
		CgoFiles:           bp.CgoFiles,
		CFiles:             bp.CFiles,
		CXXFiles:           bp.CXXFiles,
		MFiles:             bp.MFiles,
		HFiles:             bp.HFiles,
		FFiles:             bp.FFiles,
		SFiles:             bp.SFiles,
		SwigFiles:          bp.SwigFiles,
		SwigCXXFiles:       bp.SwigCXXFiles,
		SysoFiles:          bp.SysoFiles,
		IgnoredGoFiles:     bp.IgnoredGoFiles,
		IgnoredOtherFiles:  bp.IgnoredOtherFiles,
		EmbedPatterns:      bp.EmbedPatterns,
		TestEmbedPatterns:  bp.TestEmbedPatterns,
		XTestEmbedPatterns: bp.XTestEmbedPatterns,
		EmbedFiles:         embed,
		Module:             p.module,
		Standard:           p.standard,
		CgoCFLAGS:          bp.CgoCFLAGS,
		CgoCPPFLAGS:        bp.CgoCPPFLAGS,
		CgoPkgConfig:       bp.CgoPkgConfig,
	}
	return r
}

// entryInfo is a directory entry as the fs.FileInfo go/build's ReadDir
// hook returns: go/build reads only its name and type, and DirEntry.Info
// would cost a stat for each file.
type entryInfo struct{ fs.DirEntry }

func (e entryInfo) Size() int64        { return 0 }
func (e entryInfo) Mode() fs.FileMode  { return e.Type() }
func (e entryInfo) ModTime() time.Time { return time.Time{} }
func (e entryInfo) Sys() any           { return nil }

// goCwd is the working directory go sees, which its paths start from: on
// Unix, $PWD when it names the directory (exec sets it only when it builds
// the environment itself), otherwise the directory with symbolic links
// resolved, as getcwd reports it.
func goCwd(o Options) (string, error) {
	dir := o.Dir
	if dir == "" {
		d, err := os.Getwd()
		if err != nil {
			return "", err
		}
		dir = d
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	if runtime.GOOS == "windows" || runtime.GOOS == "plan9" {
		return dir, nil
	}
	pwd := dir
	if o.Env != nil {
		pwd = ""
		for _, kv := range o.Env {
			if v, ok := strings.CutPrefix(kv, "PWD="); ok {
				pwd = v
			}
		}
		if o.Dir == "" {
			pwd = os.Getenv("PWD")
		}
	}
	if filepath.IsAbs(pwd) {
		a, errA := os.Stat(pwd)
		b, errB := os.Stat(dir)
		if errA == nil && errB == nil && os.SameFile(a, b) {
			return pwd, nil
		}
	}
	return filepath.EvalSymlinks(dir)
}

// quickDecline finds, from the files alone, a main module the own lister
// declines for its go line, so that go list starts without waiting for go
// env. It looks only where go env would: GOWORK, a go.work above the
// directory, else the nearest go.mod. A wrong guess (a go env file that
// sets GOWORK) only sends a run to go list, which lists it correctly.
func quickDecline(o Options) error {
	look := envLookup(o)
	if look("GO111MODULE") == "off" {
		return nil
	}
	dir := o.Dir
	if dir == "" {
		dir = "."
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		return nil
	}
	if w := look("GOWORK"); w != "" && w != "off" {
		return nil
	}
	for d := dir; ; {
		if look("GOWORK") != "off" {
			if _, err := os.Stat(filepath.Join(d, "go.work")); err == nil {
				return nil
			}
		}
		gomod := filepath.Join(d, "go.mod")
		if data, err := os.ReadFile(gomod); err == nil {
			f, err := modfile.ParseLax(gomod, data, nil)
			if err != nil {
				return nil
			}
			if f.Go == nil {
				return decline("%s has no go line", gomod)
			}
			if version.Compare("go"+f.Go.Version, "go1.17") < 0 {
				return decline("go %s: module graph is not pruned", f.Go.Version)
			}
			return nil
		}
		parent := filepath.Dir(d)
		if parent == d {
			return nil
		}
		d = parent
	}
}
