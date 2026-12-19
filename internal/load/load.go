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

	// ImportMap maps an import path as written in source to the ID of the
	// package it resolves to.
	ImportMap map[string]string
	Imports   []*Package
}

// GoVersion is the language version the package is type-checked with.
func (p *Package) GoVersion() string {
	if p.Module == nil || p.Module.GoVersion == "" {
		return ""
	}
	return "go" + p.Module.GoVersion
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
	cmd := exec.Command("go", args...)
	cmd.Dir = o.Dir
	cmd.Env = o.Env
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("go list: %v: %s", err, strings.TrimSpace(stderr.String()))
	}
	return parse(&stdout, o.Tests)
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
