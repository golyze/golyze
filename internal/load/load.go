// Package load resolves packages with `go list` and builds the package graph
// that the type checker and the analysis driver walk.
package load

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

// Module is the part of `go list`'s module record golt uses.
type Module struct {
	Path      string
	Version   string
	Main      bool
	Dir       string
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
	GoFiles    []string // absolute paths
	OtherFiles []string // non-Go sources (assembly, C), for asmdecl and friends
	Ignored    []string // files excluded by build constraints, for buildtag
	Embed      []string
	Module     *Module
	Standard   bool
	ForTest    string
	Errors     []string
	Target     bool // matched by the patterns, not only a dependency
	Cgo        bool // has files that import "C"
	Compiled   bool // GoFiles are cgo's output

	// ImportMap maps an import path as written in source to the ID of the
	// package it resolves to.
	ImportMap map[string]string
	Imports   []*Package

	toolchain string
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

// IsTestMain reports the generated main package of a test binary.
func (p *Package) IsTestMain() bool {
	return p.Name == "main" && strings.HasSuffix(p.PkgPath, ".test")
}

// Graph is the result of one `go list` run.
type Graph struct {
	Packages []*Package // dependency order: every package after its imports
	ByID     map[string]*Package
	Roots    []*Package // the packages whose diagnostics are reported
	// Toolchain is the version of the Go installation, such as go1.27.5.
	Toolchain string
	// GoEnv holds the go command's GOOS, GOARCH, CGO_ENABLED, GOEXPERIMENT
	// and GOFLAGS.
	GoEnv map[string]string
}

type listed struct {
	ImportPath        string
	Name              string
	Dir               string
	GoFiles           []string
	CgoFiles          []string
	CompiledGoFiles   []string
	CFiles            []string
	CXXFiles          []string
	MFiles            []string
	HFiles            []string
	FFiles            []string
	SFiles            []string
	SwigFiles         []string
	SwigCXXFiles      []string
	SysoFiles         []string
	IgnoredGoFiles    []string
	IgnoredOtherFiles []string
	EmbedFiles        []string
	Imports           []string
	ImportMap         map[string]string
	Module            *Module
	Standard          bool
	DepOnly           bool
	ForTest           string
	Error             *struct{ Err string }
	DepsErrors        []*struct{ Err string }
}

const listFields = "ImportPath,Name,Dir,GoFiles,CgoFiles,CFiles,CXXFiles,MFiles,HFiles,FFiles,SFiles," +
	"SwigFiles,SwigCXXFiles,SysoFiles,IgnoredGoFiles,IgnoredOtherFiles,EmbedFiles,Imports,ImportMap," +
	"Module,Standard,DepOnly,ForTest,Error"

// Options control one load.
type Options struct {
	Dir      string
	Patterns []string
	Tests    bool
	Tags     []string
	Env      []string // nil means the current environment
}

// Load runs `go list -deps` and returns the package graph.
func Load(o Options) (*Graph, error) {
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
	args = append(args, patterns...)
	goEnv := make(chan map[string]string, 1)
	go func() { goEnv <- readGoEnv(o) }()
	cmd := exec.Command("go", args...)
	cmd.Dir = o.Dir
	cmd.Env = o.Env
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("go list: %v: %s", err, strings.TrimSpace(stderr.String()))
	}
	g, err := parse(&stdout, o.Tests)
	if err != nil {
		return nil, err
	}
	g.GoEnv = <-goEnv
	return g, compileCgo(g, o)
}

// readGoEnv runs alongside go list; a failure leaves the map empty, which
// only turns off what depends on it.
func readGoEnv(o Options) map[string]string {
	cmd := exec.Command("go", "env", "-json", "GOOS", "GOARCH", "CGO_ENABLED", "GOEXPERIMENT", "GOFLAGS")
	cmd.Dir = o.Dir
	cmd.Env = o.Env
	out, err := cmd.Output()
	m := map[string]string{}
	if err == nil {
		_ = json.Unmarshal(out, &m)
	}
	return m
}

// compileCgo replaces the files of packages that use cgo with the files
// cgo generates, so they type-check exactly: a faked `import "C"` gives C
// constants no value, and code that uses them in a dependency's API breaks
// (map keys built from them collide). The standard library keeps its files
// and fakes `import "C"`, since its API exposes no C types.
func compileCgo(g *Graph, o Options) error {
	var paths []string
	seen := map[string]bool{}
	for _, p := range g.Packages {
		if p.Cgo && !p.Standard && !seen[p.PkgPath] {
			seen[p.PkgPath] = true
			paths = append(paths, p.PkgPath)
		}
	}
	if len(paths) == 0 {
		return nil
	}
	args := []string{"list", "-e", "-compiled", "-json=ImportPath,Dir,CompiledGoFiles"}
	if o.Tests {
		args = append(args, "-test")
	}
	if len(o.Tags) > 0 {
		args = append(args, "-tags", strings.Join(o.Tags, ","))
	}
	args = append(append(args, "--"), paths...)
	cmd := exec.Command("go", args...)
	cmd.Dir = o.Dir
	cmd.Env = o.Env
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("go list -compiled: %v: %s", err, strings.TrimSpace(stderr.String()))
	}
	dec := json.NewDecoder(&stdout)
	for {
		var l struct {
			ImportPath      string
			Dir             string
			CompiledGoFiles []string
		}
		if err := dec.Decode(&l); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return fmt.Errorf("go list -compiled output: %w", err)
		}
		p := g.ByID[l.ImportPath]
		if p == nil || !p.Cgo || len(l.CompiledGoFiles) == 0 {
			continue
		}
		p.GoFiles = p.GoFiles[:0]
		for _, f := range l.CompiledGoFiles {
			if !filepath.IsAbs(f) {
				f = filepath.Join(l.Dir, f)
			}
			p.GoFiles = append(p.GoFiles, f)
		}
		p.Compiled = true
		// The files cgo writes import these packages, which the
		// package's own Imports do not list.
		for _, implicit := range []string{"runtime/cgo", "syscall"} {
			if dep := g.ByID[implicit]; dep != nil && !slices.Contains(p.Imports, dep) {
				p.Imports = append(p.Imports, dep)
			}
		}
	}
	return nil
}

func parse(r io.Reader, tests bool) (*Graph, error) {
	dec := json.NewDecoder(r)
	var all []*listed
	for {
		var l listed
		if err := dec.Decode(&l); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return nil, fmt.Errorf("go list output: %w", err)
		}
		all = append(all, &l)
	}
	g := &Graph{ByID: make(map[string]*Package, len(all))}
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
		p.GoFiles = abs(l.GoFiles, l.CgoFiles)
		p.Cgo = len(l.CgoFiles) > 0
		p.OtherFiles = abs(l.CFiles, l.CXXFiles, l.MFiles, l.HFiles, l.FFiles, l.SFiles, l.SwigFiles, l.SwigCXXFiles, l.SysoFiles)
		p.Ignored = abs(l.IgnoredGoFiles, l.IgnoredOtherFiles)
		p.Embed = abs(l.EmbedFiles)
		if l.Error != nil {
			p.Errors = append(p.Errors, l.Error.Err)
		}
		for _, imp := range l.Imports {
			p.ImportMap[imp] = imp
		}
		for src, id := range l.ImportMap {
			p.ImportMap[src] = id
		}
		g.ByID[p.ID] = p
	}
	toolchain := toolchainVersion(all)
	g.Toolchain = toolchain
	for _, p := range g.ByID {
		p.toolchain = toolchain
	}
	// `go list -deps` prints dependencies before dependents, so this order
	// is already topological.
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
	g.Roots = roots(g, tests)
	return g, nil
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
		if !p.Target || p.IsTestMain() || len(p.GoFiles) == 0 {
			continue
		}
		if p.ForTest == "" && hasTestVariant[p.PkgPath] {
			continue
		}
		out = append(out, p)
	}
	return out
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
	if i := strings.IndexByte(id, ' '); i >= 0 {
		return id[:i]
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
