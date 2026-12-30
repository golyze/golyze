// Package load resolves packages with `go list` and builds the package graph
// that the type checker and the analysis driver walk.
package load

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/gob"
	"encoding/json"
	"errors"
	"fmt"
	"go/parser"
	"go/token"
	"go/version"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Module is the part of `go list`'s module record golyze uses.
type Module struct {
	Path      string
	Version   string
	Main      bool
	Dir       string
	GoMod     string
	GoVersion string
}

// Package is one `go list` package, test variants included. ID is the
// variant-qualified import path ("p [p.test]"), which is the only unique key
// once -test is given.
type Package struct {
	ID         string
	PkgPath    string
	Name       string
	Dir        string
	Sources    []string // the absolute paths of the Go files as written (see Built)
	OtherFiles []string // non-Go sources (assembly, C), for asmdecl and friends
	Ignored    []string // files excluded by build constraints, for buildtag
	Invalid    []string // Go files that go cannot open or parse, some of them in Sources too
	Embed      []string
	// EmbedPatterns are those of the go:embed lines, also in the tests of the
	// package when it is listed with them.
	EmbedPatterns []string
	Module        *Module
	Standard      bool
	ForTest       string
	Errors        []string
	// ErrorAt is where go puts Errors[0] when that is in Sources; without
	// one, its Filename is empty.
	ErrorAt token.Position
	// StrayTest is set when Errors[0] is about a test file that a run without the
	// tests does not read.
	StrayTest *StrayTest
	// Untested: a target whose test files the run does not read.
	Untested bool
	Target   bool // matched by the patterns, not only a dependency
	// Reported: a run reports the errors of this package, which is a target or
	// a copy that go made of one for a test. See Unreport.
	Reported bool
	Cgo      bool // has files that import "C"
	RunsCgo  bool // is checked from cgo's output (see chooseCgo)

	// ImportMap maps an import path as written in source to the ID of the
	// package it resolves to.
	ImportMap map[string]string
	Imports   []*Package
	// SrcImports are the import paths as written in the package's files.
	SrcImports []string

	// refused maps the import paths, as written in source, that Imports leaves
	// out because of an import cycle to what is wrong.
	refused   map[string]string
	toolchain string
	cgo       cgoInfo
	built     Built
	cgoStep   <-chan struct{} // closed when built is final; nil without RunsCgo
}

// GoVersion is the language version the package is type-checked with:
// its module's `go` line, or the toolchain's version for the standard
// library and packages outside modules.
func (p *Package) GoVersion() string {
	if p.Module == nil || p.Module.GoVersion == "" {
		return p.toolchain
	}
	return "go" + strings.TrimPrefix(p.Module.GoVersion, "go")
}

// RaiseGo has the packages of main modules type-checked and linted as if go.mod had
// the later `go` lines in to, which are by module path. What Listing encodes stays
// as go listed it.
func (g *Graph) RaiseGo(to map[string]string) {
	raised := map[*Module]*Module{}
	for _, p := range g.Packages {
		m := p.Module
		if m == nil || !m.Main || to[m.Path] == "" || version.Compare("go"+to[m.Path], p.GoVersion()) <= 0 {
			continue
		}
		if raised[m] == nil {
			later := *m
			later.GoVersion = to[m.Path]
			raised[m] = &later
		}
		p.Module = raised[m]
	}
}

// IsTestMain reports the generated main package of a test binary.
func (p *Package) IsTestMain() bool {
	return p.Name == "main" && strings.HasSuffix(p.PkgPath, ".test")
}

// Graph is the result of one `go list` run.
type Graph struct {
	Packages []*Package // dependency order: every package after its imports
	ByID     map[string]*Package
	Roots    []*Package // the packages whose diagnostics are reported
	// Unmatched are the patterns go warned that no package matched.
	Unmatched []string
	// Toolchain is the version of the Go installation, such as go1.27.5.
	Toolchain string
	// GoEnv holds the go command's settings that golyze depends on, from
	// `go env` (see readGoEnv).
	GoEnv map[string]string
	// ListCPU is the CPU time of the go list and go env processes.
	ListCPU, EnvCPU time.Duration
	// OwnWall is the wall time of golyze's own lister when it listed the
	// packages, and OwnFallback why it declined when it did not.
	OwnWall     time.Duration
	OwnFallback string
	// Sources holds the files the own lister read; nil after go list.
	Sources *Sources

	listed     []*listed
	edited     map[string]string // Options.Edited
	pkgConfigs *pkgConfigs
	cgo        chan struct{} // closed when the cgo packages have their files
	cgoErr     error
	// lacksCgo holds the packages with CgoErrors and all that import one of
	// them, directly or not.
	lacksCgo map[*Package]bool
	// stopCgo gives up on the files.
	stopCgo context.CancelFunc
	// removeCgo removes the files of cgo's of a load without Options.CgoDir.
	removeCgo func()
}

// WaitCgo waits until the packages that use cgo have the files cgo
// generates, which with Options.AsyncCgo may come after Load returns. A
// package without them has Built.CgoErrors; the error is one that no package is to
// blame for.
func (g *Graph) WaitCgo() error {
	if g.cgo == nil {
		return nil
	}
	<-g.cgo
	return g.cgoErr
}

// CgoFailed reports whether any package is known to have no files of cgo's,
// without waiting. A package that uses cgo, or imports one that does, is
// checked after that is known.
func (g *Graph) CgoFailed() bool {
	select {
	case <-g.cgo:
		return g.cgoErr != nil || len(g.lacksCgo) > 0
	default:
		return false
	}
}

// LacksCgo reports whether p, or a package that it imports, directly or not,
// is known to have no files of cgo's, as CgoFailed does.
func (g *Graph) LacksCgo(p *Package) bool {
	return g.CgoFailed() && (g.cgoErr != nil || g.lacksCgo[p])
}

// StopCgo ends what still produces the files WaitCgo waits for, with the
// processes it started. A run that computes no package has not waited. It also
// removes those files when the load had no directory to keep them in, so call
// it once they are read.
func (g *Graph) StopCgo() {
	if g.cgo != nil {
		g.stopCgo()
		<-g.cgo
	}
	if g.removeCgo != nil {
		g.removeCgo()
	}
}

// startCgo produces the cgo packages' files, before returning or, with
// AsyncCgo, in the background.
func (g *Graph) startCgo(o Options, spec *speculation) error {
	g.cgo = make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	g.stopCgo = cancel
	g.pkgConfigs = newPkgConfigs(ctx, o.Env, g.GoEnv["PKG_CONFIG"])
	chooseCgo(g, o)
	for _, p := range g.Packages {
		if p.RunsCgo {
			p.cgoStep = g.cgo
		}
	}
	compile := func() {
		defer close(g.cgo)
		if g.cgoErr = compileCgo(ctx, g, o, spec); g.cgoErr != nil {
			return
		}
		g.lacksCgo = map[*Package]bool{}
		for _, p := range g.Packages { // in dependency order
			if len(p.built.CgoErrors) > 0 || slices.ContainsFunc(p.Imports, func(d *Package) bool { return g.lacksCgo[d] }) {
				g.lacksCgo[p] = true
			}
		}
	}
	if !o.AsyncCgo {
		compile()
		if g.cgoErr != nil {
			g.StopCgo() // a caller drops a graph that failed
		}
		return g.cgoErr
	}
	// The imports change the graph's order, which the caller reads at
	// once; only the file lists wait.
	for _, p := range g.Packages {
		if p.RunsCgo {
			addCgoImports(g, p)
		}
	}
	go compile()
	return nil
}

// listing is what Reload needs to rebuild a graph without go list.
type listing struct {
	Packages []*listed
	GoEnv    map[string]string
	Tests    bool
}

// Listing encodes the go list output behind the graph.
func (g *Graph) Listing(tests bool) ([]byte, error) {
	var buf bytes.Buffer
	err := gob.NewEncoder(&buf).Encode(listing{Packages: g.listed, GoEnv: g.GoEnv, Tests: tests})
	return buf.Bytes(), err
}

// Reload rebuilds the graph from a Listing, as Load would from the same go
// list output; cgo output comes from o.CgoDir or is produced again.
func Reload(b []byte, o Options) (*Graph, error) {
	var l listing
	if err := gob.NewDecoder(bytes.NewReader(b)).Decode(&l); err != nil {
		return nil, err
	}
	if l.Tests != o.Tests {
		return nil, fmt.Errorf("listing made with tests=%v", l.Tests)
	}
	g := build(l.Packages, l.Tests, o.Edited)
	g.placeErrors(o)
	g.GoEnv = l.GoEnv
	return g, g.startCgo(o, nil)
}

type listed struct {
	ImportPath         string
	Name               string
	Dir                string
	GoFiles            []string
	CgoFiles           []string
	CompiledGoFiles    []string
	CFiles             []string
	CXXFiles           []string
	MFiles             []string
	HFiles             []string
	FFiles             []string
	SFiles             []string
	SwigFiles          []string
	SwigCXXFiles       []string
	SysoFiles          []string
	IgnoredGoFiles     []string
	IgnoredOtherFiles  []string
	InvalidGoFiles     []string
	EmbedPatterns      []string
	TestEmbedPatterns  []string
	XTestEmbedPatterns []string
	EmbedFiles         []string
	Imports            []string
	ImportMap          map[string]string
	Module             *Module
	Standard           bool
	DepOnly            bool
	CgoCFLAGS          []string
	CgoCPPFLAGS        []string
	CgoPkgConfig       []string
	ForTest            string
	Error              *struct{ Pos, Err string }
	DepsErrors         []*struct{ Err string }
}

const listFields = "ImportPath,Name,Dir,GoFiles,CgoFiles,CFiles,CXXFiles,MFiles,HFiles,FFiles,SFiles," +
	"SwigFiles,SwigCXXFiles,SysoFiles,IgnoredGoFiles,IgnoredOtherFiles,InvalidGoFiles,EmbedPatterns,TestEmbedPatterns,XTestEmbedPatterns,EmbedFiles,Imports,ImportMap," +
	"Module,Standard,DepOnly,ForTest,Error,CgoCFLAGS,CgoCPPFLAGS,CgoPkgConfig"

// Options control one load.
type Options struct {
	Dir      string
	Patterns []string
	Tests    bool
	Tags     []string
	Env      []string // nil means the current environment
	// CgoDir keeps cgo's output between runs; empty keeps none (see
	// Graph.StopCgo).
	CgoDir string
	// AsyncCgo returns before the cgo packages have their files; see
	// Graph.WaitCgo.
	AsyncCgo bool
	// EarlyCgo starts listing cgo's files beside the first listing, from a
	// scan for `import "C"`. It pays only when CgoDir lacks them, as on
	// the first run with a cache; otherwise it takes cores for nothing.
	EarlyCgo bool
	// overlay gives contents to compile cgo files from instead of those on
	// disk, as editedCgo fills it.
	overlay map[string][]byte
	// cgoStart is when something in this load can first have read what cgo reads.
	cgoStart time.Time
	// Edited maps Go files to the files whose text the listing takes for
	// theirs. A file need not be on disk. The names in the graph stay the
	// original ones.
	Edited map[string]string
	// TempDir is where Load puts what it writes for Edited, or empty for the
	// system's directory.
	TempDir string
	// Known are dependencies that need not be read again; golyze's own lister
	// takes them, go list does not.
	Known *Known
	// Dependencies is set when the packages that the patterns name are not
	// linted, only used by others (see chooseCgo).
	Dependencies bool
}

// goListArgs are the arguments of the listing golyze runs.
func goListArgs(o Options) []string {
	args := []string{"list", "-e", "-deps", "-json=" + listFields}
	if o.Tests {
		args = append(args, "-test")
	}
	if len(o.Tags) > 0 {
		args = append(args, "-tags", strings.Join(o.Tags, ","))
	}
	args = append(args, "--")
	patterns := o.Patterns
	if len(patterns) == 0 {
		patterns = []string{"./..."}
	}
	return append(args, patterns...)
}

// Load runs `go list -deps` and returns the package graph.
func Load(o Options) (*Graph, error) {
	var ownFallback string
	buildCache := hasBuildCache(o)
	goEnv := make(chan map[string]string, 1)
	var envCPU time.Duration
	var noPort error
	go func() {
		var m map[string]string
		m, envCPU, noPort = readGoEnv(o)
		goEnv <- m
	}()
	// Started after this listing, the listing of cgo's files added its whole
	// time to go-sqlite3's run; a scan for `import "C"` starts it now, and
	// compileCgo checks it against this listing.
	specs := make(chan *speculation, 1)
	go func() { specs <- speculate(o, buildCache) }()
	// GOLYZE_LISTER=go lists with go list alone, to compare the two.
	var quick error
	if os.Getenv("GOLYZE_LISTER") != "go" {
		quick = quickDecline(o)
	}
	if os.Getenv("GOLYZE_LISTER") != "go" && quick == nil {
		ctxc := startOwnContext(o)
		env := <-goEnv
		goEnv <- env
		start := time.Now()
		all, src, err := listOwnWith(o, env, ctxc)
		// A decline before the context is read leaves the go command
		// running; it is cancelled without waiting, as go list starts now.
		ctxc.cancel()
		var u *unsupported
		switch {
		case err == nil:
			dropEndless(all, ModCacheOf(env))
			g := build(all, o.Tests, o.Edited)
			g.Sources = src
			g.GoEnv = <-goEnv
			g.EnvCPU = envCPU
			g.OwnWall = time.Since(start)
			return g, g.startCgo(o, <-specs)
		case errors.As(err, &u):
			ownFallback = u.reason
		default:
			(<-specs).stop()
			return nil, err
		}
	}
	if u, ok := quick.(*unsupported); ok {
		ownFallback = u.reason
	}
	listOptions := o
	var err error
	if listOptions.Patterns, err = expandSkipped(o); err != nil {
		(<-specs).stop()
		return nil, err
	}
	args := goListArgs(listOptions)
	if len(o.Edited) > 0 {
		overlay, err := listEdited(o.TempDir, o.Edited)
		if err != nil {
			(<-specs).stop()
			return nil, err
		}
		defer func() { _ = os.Remove(overlay) }()
		args = slices.Insert(args, 1, "-overlay="+overlay)
	}
	cmd := exec.Command("go", args...)
	cmd.Dir = o.Dir
	cmd.Env = o.Env
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		(<-specs).stop()
		return nil, &ListError{err, strings.TrimSpace(stderr.String())}
	}
	all, err := decodeListing(&stdout)
	if err != nil {
		(<-specs).stop()
		return nil, err
	}
	// Only here: golyze's own lister takes no other pairs than some that go has.
	env := <-goEnv
	if noPort != nil {
		(<-specs).stop()
		return nil, noPort
	}
	dropEndless(all, ModCacheOf(env))
	g := build(all, o.Tests, o.Edited)
	g.placeErrors(o)
	g.Unmatched = unmatched(stderr.String())
	g.GoEnv = env
	g.ListCPU = cmd.ProcessState.UserTime() + cmd.ProcessState.SystemTime()
	g.EnvCPU = envCPU
	g.OwnFallback = ownFallback
	return g, g.startCgo(o, <-specs)
}

// listEdited writes the file that the go command's flag -overlay names.
func listEdited(dir string, edited map[string]string) (string, error) {
	data, err := json.Marshal(struct{ Replace map[string]string }{edited})
	if err != nil {
		return "", err
	}
	//golyze:ignore local/tempdir dir is that of the edited files, which goes as a whole
	f, err := os.CreateTemp(dir, "golyze-overlay-*.json")
	if err != nil {
		return "", err
	}
	_, err = f.Write(data)
	if err = errors.Join(err, f.Close()); err != nil {
		_ = os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}

// unmatched reads the patterns go warns of, which `go list -e` otherwise
// accepts in silence.
func unmatched(stderr string) []string {
	var out []string
	for line := range strings.Lines(stderr) {
		s, ok := strings.CutPrefix(strings.TrimSpace(line), "go: warning: ")
		if !ok {
			continue
		}
		if s, ok = strings.CutSuffix(s, " matched no packages"); ok {
			if p, err := strconv.Unquote(s); err == nil {
				out = append(out, p)
			}
		}
	}
	return out
}

// Dirs returns the directories of the packages o's patterns match.
// Without -buildvcs=false, go would run git or hg, with the repository's hooks,
// for each main package.
func Dirs(o Options) ([]string, error) {
	var err error
	if o.Patterns, err = expandSkipped(o); err != nil {
		return nil, err
	}
	args := []string{"list", "-e", "-find", "-buildvcs=false", "-f", "{{.Dir}}"}
	if len(o.Tags) > 0 {
		args = append(args, "-tags", strings.Join(o.Tags, ","))
	}
	if len(o.Edited) > 0 {
		overlay, err := listEdited(o.TempDir, o.Edited)
		if err != nil {
			return nil, err
		}
		defer func() { _ = os.Remove(overlay) }()
		args = append(args, "-overlay="+overlay)
	}
	cmd := exec.Command("go", append(append(args, "--"), o.Patterns...)...)
	cmd.Dir = o.Dir
	cmd.Env = o.Env
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("go list: %w", err)
	}
	var dirs []string
	for line := range strings.Lines(string(out)) {
		if line = strings.TrimRight(line, "\r\n"); line != "" {
			dirs = append(dirs, line)
		}
	}
	return dirs, nil
}

// ListError is a go list that failed as a whole, as it does outside of every module.
type ListError struct {
	Err    error
	Stderr string
}

func (e *ListError) Error() string { return fmt.Sprintf("go list: %v: %s", e.Err, e.Stderr) }

func (e *ListError) Unwrap() error { return e.Err }

// Listed returns the directories of the packages with Go files for this build
// that o's patterns match, or none when go cannot list them. A package that go
// only reports an error for is not among them, unlike in Dirs.
func Listed(o Options) []string {
	patterns, err := expandSkipped(o)
	if err != nil {
		return nil
	}
	o.Patterns = patterns
	dirs, err := listedDirs(o, o.Tests)
	if err != nil {
		return nil
	}
	return dirs
}

// listedDirs is Listed for patterns that go list takes as they are.
func listedDirs(o Options, tests bool) ([]string, error) {
	files := ".GoFiles .CgoFiles .InvalidGoFiles"
	if tests {
		files += " .TestGoFiles .XTestGoFiles"
	}
	args := []string{"list", "-e", "-find", "-buildvcs=false", "-f", "{{if or " + files + "}}{{.Dir}}{{end}}"}
	if len(o.Tags) > 0 {
		args = append(args, "-tags", strings.Join(o.Tags, ","))
	}
	if len(o.Edited) > 0 {
		overlay, err := listEdited(o.TempDir, o.Edited)
		if err != nil {
			return nil, err
		}
		defer func() { _ = os.Remove(overlay) }()
		args = append(args, "-overlay="+overlay)
	}
	cmd := exec.Command("go", append(append(args, "--"), o.Patterns...)...)
	cmd.Dir = o.Dir
	cmd.Env = o.Env
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, &ListError{err, strings.TrimSpace(stderr.String())}
	}
	var dirs []string
	for line := range strings.Lines(string(out)) {
		if line = strings.TrimRight(line, "\r\n"); line != "" {
			dirs = append(dirs, line)
		}
	}
	return dirs, nil
}

// Excluded returns the Go and assembly files that the build leaves out, by their
// build constraints or names, in the directories that o.Patterns name.
func Excluded(o Options) ([]string, error) {
	// Quoted: a file name can hold a line break.
	// go builds no assembly where the constraints leave out every Go file.
	const format = `{{$dir := .Dir}}{{range .IgnoredGoFiles}}{{printf "%q" $dir}} {{printf "%q" .}}
{{end}}{{range .IgnoredOtherFiles}}{{printf "%q" $dir}} {{printf "%q" .}}
{{end}}{{if and .IgnoredGoFiles (not .GoFiles) (not .CgoFiles) (not .TestGoFiles) (not .XTestGoFiles)}}{{range .SFiles}}{{printf "%q" $dir}} {{printf "%q" .}}
{{end}}{{end}}`
	args := []string{"list", "-e", "-find", "-buildvcs=false", "-f", format}
	if len(o.Tags) > 0 {
		args = append(args, "-tags", strings.Join(o.Tags, ","))
	}
	cmd := exec.Command("go", append(append(args, "--"), o.Patterns...)...)
	cmd.Dir = o.Dir
	cmd.Env = o.Env
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, &ListError{err, strings.TrimSpace(stderr.String())}
	}
	var files []string
	for line := range strings.Lines(string(out)) {
		var dir, name string
		if _, err := fmt.Sscanf(line, "%q %q", &dir, &name); err == nil && (strings.HasSuffix(name, ".go") || strings.HasSuffix(name, ".s")) {
			files = append(files, filepath.Join(dir, name))
		}
	}
	return files, nil
}

// FileStatus tells what go makes of the Go or assembly file name in the
// directory o.Patterns names: excluded by the build, or not loaded at all, with
// go's reason.
func FileStatus(o Options, name string) (excluded bool, problem string, err error) {
	// Quoted: a file name can hold a line break, and forge a line.
	const format = `{{range .IgnoredGoFiles}}ignored {{printf "%q" .}}
{{end}}{{range .GoFiles}}built {{printf "%q" .}}
{{end}}{{range .CgoFiles}}built {{printf "%q" .}}
{{end}}{{range .TestGoFiles}}built {{printf "%q" .}}
{{end}}{{range .XTestGoFiles}}built {{printf "%q" .}}
{{end}}{{range .InvalidGoFiles}}built {{printf "%q" .}}
{{end}}{{range .SFiles}}built {{printf "%q" .}}
{{end}}{{range .IgnoredOtherFiles}}ignored {{printf "%q" .}}
{{end}}{{with .Error}}error {{printf "%q" .Err}}
{{end}}`
	args := []string{"list", "-e", "-find", "-buildvcs=false", "-f", format}
	if len(o.Tags) > 0 {
		args = append(args, "-tags", strings.Join(o.Tags, ","))
	}
	cmd := exec.Command("go", append(append(args, "--"), o.Patterns...)...)
	cmd.Dir = o.Dir
	cmd.Env = o.Env
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	// With -e a package's own problem is in .Error, so a failed command is
	// the environment's, as it is for a run.
	if err != nil {
		return false, "", &ListError{err, strings.TrimSpace(stderr.String())}
	}
	// go builds no assembly where the constraints leave out every Go file.
	var goBuilt, goIgnored, built bool
	for line := range strings.Lines(string(out)) {
		kind, quoted, _ := strings.Cut(strings.TrimRight(line, "\r\n"), " ")
		value, err := strconv.Unquote(quoted)
		if err != nil {
			continue
		}
		isGo := strings.HasSuffix(value, ".go")
		goBuilt = goBuilt || isGo && kind == "built"
		goIgnored = goIgnored || isGo && kind == "ignored"
		switch {
		case value == name && kind == "ignored":
			return true, "", nil
		case value == name && kind == "built":
			built = true
		case kind == "error":
			problem, _, _ = strings.Cut(value, "\n")
		}
	}
	if built {
		return strings.HasSuffix(name, ".s") && goIgnored && !goBuilt, "", nil
	}
	if problem == "" {
		problem = "go list does not name it"
	}
	return false, problem, nil
}

// GoEnvNames are the settings of the go command that golyze depends on.
var GoEnvNames = []string{
	"GOOS", "GOARCH", "CGO_ENABLED", "GOEXPERIMENT", "GOFLAGS", "GOMODCACHE", "GOENV", "CC", "CGO_CFLAGS", "CGO_CPPFLAGS",
	"CGO_CFLAGS_ALLOW", "CGO_CFLAGS_DISALLOW", "CGO_CPPFLAGS_ALLOW", "CGO_CPPFLAGS_DISALLOW", "GOTOOLDIR", "PKG_CONFIG",
	"GOROOT", "GOVERSION", "GOMOD", "GOWORK", "GO111MODULE", "GOFIPS140",
}

// ReadGoEnv returns what Graph.GoEnv has, without a listing.
func ReadGoEnv(o Options) map[string]string {
	env, _, _ := readGoEnv(o)
	return env
}

// readGoEnv runs alongside go list; a failure leaves the map empty, which
// only turns off what depends on it. The error is only for a GOOS and GOARCH that
// go has no port for: go list takes any names, and leaves out the files of the
// system that a misspelled one was to be. go env refuses them, since the flags of
// cgo are among GoEnvNames.
func readGoEnv(o Options) (map[string]string, time.Duration, error) {
	cmd := exec.Command("go", append([]string{"env", "-json"}, GoEnvNames...)...)
	cmd.Dir = o.Dir
	cmd.Env = o.Env
	out, err := cmd.Output()
	m := map[string]string{}
	if err == nil {
		_ = json.Unmarshal(out, &m)
	}
	var cpu time.Duration
	if cmd.ProcessState != nil {
		cpu = cmd.ProcessState.UserTime() + cmd.ProcessState.SystemTime()
	}
	return m, cpu, unsupportedPort(err)
}

// unsupportedPort returns go's message that it has no port for GOOS and GOARCH,
// when err, of a go command, has it.
func unsupportedPort(err error) error {
	exit, ok := errors.AsType[*exec.ExitError](err)
	if !ok {
		return nil
	}
	for line := range strings.Lines(string(exit.Stderr)) {
		if line = strings.TrimPrefix(strings.TrimSpace(line), "go: "); strings.HasPrefix(line, "unsupported GOOS/GOARCH pair ") {
			return errors.New(line)
		}
	}
	return nil
}

// decodeListing reads the JSON objects `go list -json` prints.
func decodeListing(r io.Reader) ([]*listed, error) {
	dec := json.NewDecoder(r)
	var all []*listed
	for {
		var l listed
		if err := dec.Decode(&l); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return nil, fmt.Errorf("go list output: %w", err)
		}
		if l.DepOnly {
			// The own lister does not read the tests of a dependency, and no
			// result needs them.
			l.TestEmbedPatterns, l.XTestEmbedPatterns = nil, nil
		}
		all = append(all, &l)
	}
	return all, nil
}

func build(all []*listed, tests bool, edited map[string]string) *Graph {
	g := &Graph{ByID: make(map[string]*Package, len(all)), listed: all}
	for _, l := range all {
		p := &Package{
			ID:        l.ImportPath,
			PkgPath:   pkgPath(l.ImportPath),
			Name:      l.Name,
			Dir:       l.Dir,
			Module:    l.Module,
			Standard:  l.Standard,
			ForTest:   l.ForTest,
			Target:    !l.DepOnly,
			ImportMap: map[string]string{},
		}
		abs := func(files ...[]string) []string {
			var out []string
			for _, fs := range files {
				for _, f := range fs {
					if !filepath.IsAbs(f) {
						f = filepath.Join(l.Dir, f)
					}
					out = append(out, f)
				}
			}
			return out
		}
		// Cgo files are type-checked as written, with `import "C"` faked:
		// running cgo for CompiledGoFiles would compile C code.
		p.Sources = abs(l.GoFiles, l.CgoFiles)
		p.cgo = cgoInfo{files: abs(l.CgoFiles), cflags: l.CgoCFLAGS, cppflags: l.CgoCPPFLAGS, pkgConfig: l.CgoPkgConfig}
		p.Cgo = len(l.CgoFiles) > 0
		p.OtherFiles = abs(l.CFiles, l.CXXFiles, l.MFiles, l.HFiles, l.FFiles, l.SFiles, l.SwigFiles, l.SwigCXXFiles, l.SysoFiles)
		p.Ignored = abs(l.IgnoredGoFiles, l.IgnoredOtherFiles)
		p.Invalid = abs(l.InvalidGoFiles)
		p.Embed = abs(l.EmbedFiles)
		p.EmbedPatterns = slices.Concat(l.EmbedPatterns, l.TestEmbedPatterns, l.XTestEmbedPatterns)
		if l.Error != nil {
			p.Errors = append(p.Errors, l.Error.Err)
		}
		for _, imp := range l.Imports {
			p.ImportMap[imp] = imp
		}
		src := map[string]string{}
		for s, id := range l.ImportMap {
			p.ImportMap[s] = id
			src[id] = s
		}
		for _, imp := range l.Imports {
			if s, ok := src[imp]; ok {
				imp = s
			}
			p.SrcImports = append(p.SrcImports, imp)
		}
		slices.Sort(p.SrcImports)
		p.SrcImports = slices.Compact(p.SrcImports)
		g.ByID[p.ID] = p
	}
	toolchain := toolchainVersion(all)
	g.Toolchain = toolchain
	for _, p := range g.ByID {
		p.toolchain = toolchain
	}
	// `go list -deps` prints dependencies before dependents, so without an
	// import cycle this order is already topological.
	for _, l := range all {
		p := g.ByID[l.ImportPath]
		seen := map[string]bool{}
		for _, imp := range l.Imports {
			if imp == "C" || imp == "unsafe" || seen[imp] {
				continue
			}
			seen[imp] = true
			if dep := g.ByID[imp]; dep != nil {
				p.Imports = append(p.Imports, dep)
			}
		}
		g.Packages = append(g.Packages, p)
	}
	refuseCycles(g)
	mergeCopies(g)
	nameExternalTests(g, edited)
	g.edited = edited
	if !tests {
		for _, p := range g.Packages {
			p.withoutTests(edited)
		}
	}
	for _, p := range g.Packages {
		plain := g.ByID[p.PkgPath]
		p.Reported = p.Target || plain != nil && plain.Target
	}
	g.Roots = roots(g, tests)
	return g
}

// Unreport takes the packages of which ignored covers every file from those that a run
// reports the errors of.
func (g *Graph) Unreport(ignored func(p *Package, file string) bool) {
	// A package and its copy with the tests have the same errors.
	key := func(p *Package) string {
		if p.IsExternalTest() {
			return p.PkgPath
		}
		return cmp.Or(p.ForTest, p.PkgPath)
	}
	shown := map[string]bool{}
	for _, p := range g.Packages {
		if p.Reported && !shown[key(p)] {
			shown[key(p)] = slices.ContainsFunc(p.Sources, func(f string) bool { return !ignored(p, f) })
		}
	}
	for _, p := range g.Packages {
		p.Reported = p.Reported && shown[key(p)]
	}
}

// IsExternalTest reports whether p is the package of the _test files that
// import the package beside them.
func (p *Package) IsExternalTest() bool {
	return p.ForTest != "" && p.PkgPath == p.ForTest+"_test"
}

// nameExternalTests corrects the name that each external test package has to
// have. go names a directory after its first file, which can be a test file
// copied from elsewhere, so where go found several names, this one comes from
// the file that the type check of the package under test takes its name from.
func nameExternalTests(g *Graph, edited map[string]string) {
	for _, p := range g.Packages {
		if !p.IsExternalTest() {
			continue
		}
		under := g.ByID[p.ForTest+" ["+p.ForTest+".test]"]
		if under == nil {
			under = g.ByID[p.ForTest]
		}
		if under == nil || len(under.Invalid) == 0 || len(under.Sources) == 0 {
			continue
		}
		f, _ := parser.ParseFile(token.NewFileSet(), cmp.Or(edited[under.Sources[0]], under.Sources[0]), nil, parser.PackageClauseOnly)
		if f != nil && f.Name != nil && f.Name.Name != "" {
			p.Name = f.Name.Name + "_test"
		}
	}
}

// placeErrors sets ErrorAt. go writes a position relative to its working
// directory.
func (g *Graph) placeErrors(o Options) {
	cwd, err := goCwd(o)
	if err != nil {
		return
	}
	for _, l := range g.listed {
		if l.Error == nil {
			continue
		}
		rest, column, ok := cutNumber(l.Error.Pos)
		name, line, ok2 := cutNumber(rest)
		if !ok || !ok2 {
			continue
		}
		if !filepath.IsAbs(name) {
			name = filepath.Join(cwd, name)
		}
		fi, err := os.Stat(name)
		p := g.ByID[l.ImportPath]
		i := slices.IndexFunc(p.Sources, func(f string) bool {
			if f == name {
				return true
			}
			other, otherErr := os.Stat(f)
			return err == nil && otherErr == nil && os.SameFile(fi, other)
		})
		if i >= 0 {
			p.ErrorAt = token.Position{Filename: p.Sources[i], Line: line, Column: column}
		}
	}
}

// cutNumber cuts the number after the last colon off s.
func cutNumber(s string) (rest string, n int, ok bool) {
	rest, number, ok := strings.CutLast(s, ":")
	n, err := strconv.Atoi(number)
	return rest, n, ok && err == nil
}

// mergeCopies makes one package of the variants go list splits off without
// changing them: with a PGO profile, the dependencies of a main package and
// of its test get copies (`testing [cmd/x]`, `testing [cmd/x.test]`) that
// have the same files and, recursively, the same imports. The compiler
// identifies such copies by import path, so `*testing.T` from one is the
// type from the other; checked apart, they would be different types. A
// variant whose files or imports differ, such as a package that imports the
// package under test, stays separate.
func mergeCopies(g *Graph) {
	key := make(map[*Package]string, len(g.Packages))
	first := map[string]int{}
	rep := map[string]*Package{}
	for i, p := range g.Packages {
		h := sha256.New()
		var refused []string
		for _, path := range slices.Sorted(maps.Keys(p.refused)) {
			refused = append(refused, path, p.refused[path])
		}
		for _, s := range [][]string{{p.PkgPath, p.Name, p.Dir, fmt.Sprint(p.Standard, p.Cgo)}, p.Sources, p.OtherFiles, p.Ignored, p.Embed, p.Errors, refused} {
			for _, x := range s {
				h.Write([]byte(x))
				h.Write([]byte{0})
			}
			h.Write([]byte{1})
		}
		if p.Module != nil {
			fmt.Fprintf(h, "%s@%s\x00%s", p.Module.Path, p.Module.Version, p.Module.GoVersion)
		}
		imps := make([]string, 0, len(p.Imports))
		for _, dep := range p.Imports {
			imps = append(imps, key[dep])
		}
		slices.Sort(imps)
		h.Write([]byte(strings.Join(imps, ",")))
		k := string(h.Sum(nil))
		key[p] = k
		if _, ok := first[k]; !ok {
			first[k] = i
		}
		// Of a group, keep the variant without ForTest: facts and roots
		// treat that one as the package itself.
		if r := rep[k]; r == nil || r.ForTest != "" && p.ForTest == "" {
			rep[k] = p
		}
	}
	if len(rep) == len(g.Packages) {
		return
	}
	for id, p := range g.ByID {
		r := rep[key[p]]
		r.Target = r.Target || p.Target
		g.ByID[id] = r
	}
	// A group sits where its first member was: its imports, the same for
	// every member, all come before that.
	var out []*Package
	for i, p := range g.Packages {
		k := key[p]
		if first[k] != i {
			continue
		}
		r := rep[k]
		var imps []*Package
		for _, dep := range r.Imports {
			if d := rep[key[dep]]; !slices.Contains(imps, d) {
				imps = append(imps, d)
			}
		}
		r.Imports = imps
		// Package.Import looks in Imports for the ID that ImportMap has.
		for path, id := range r.ImportMap {
			if d := g.ByID[id]; d != nil {
				r.ImportMap[path] = d.ID
			}
		}
		out = append(out, r)
	}
	g.Packages = out
}

// roots picks the packages to report on. With tests, a package's test
// variant replaces it, since the variant holds the same files plus the
// tests; otherwise code used only by tests would look unused.
func roots(g *Graph, tests bool) []*Package {
	hasTestVariant := map[string]bool{}
	if tests {
		for _, p := range g.Packages {
			if p.Target && p.ForTest != "" && p.PkgPath == p.ForTest {
				hasTestVariant[p.PkgPath] = true
			}
		}
	}
	var out []*Package
	for _, p := range g.Packages {
		if !p.Target || p.IsTestMain() || len(p.Sources) == 0 {
			continue
		}
		if p.ForTest == "" && hasTestVariant[p.PkgPath] {
			continue
		}
		out = append(out, p)
	}
	return out
}

// DropTests makes the packages in the directories that in reports the roots
// without their test files, as a graph listed without tests has them.
func (g *Graph) DropTests(in func(dir string) bool) {
	with := g.Roots
	g.Roots = nil
	var without []*Package
	for _, p := range roots(g, false) {
		if p.ForTest == "" && in(p.Dir) {
			p.withoutTests(g.edited)
			without = append(without, p)
		}
	}
	for _, p := range with {
		if !in(p.Dir) {
			g.Roots = append(g.Roots, p)
		}
	}
	g.Roots = append(g.Roots, without...)
}

// toolchainVersion reads the version of the Go installation the standard
// library packages come from.
func toolchainVersion(all []*listed) string {
	for _, l := range all {
		if !l.Standard || l.Dir == "" {
			continue
		}
		i := strings.LastIndex(l.Dir, string(filepath.Separator)+"src"+string(filepath.Separator))
		if i < 0 {
			continue
		}
		b, err := os.ReadFile(filepath.Join(l.Dir[:i], "VERSION"))
		if err != nil {
			return ""
		}
		v, _, _ := strings.Cut(string(b), "\n")
		if strings.HasPrefix(v, "go1.") {
			return strings.TrimSpace(v)
		}
		return ""
	}
	return ""
}

func pkgPath(id string) string {
	if before, _, ok := strings.Cut(id, " "); ok {
		return before
	}
	return id
}

// Env returns the environment for go commands, with overrides applied.
func Env(overrides map[string]string) []string {
	env := os.Environ()
	for k, v := range overrides {
		env = slices.DeleteFunc(env, func(e string) bool { return strings.HasPrefix(e, k+"=") })
		env = append(env, k+"="+v)
	}
	return env
}
