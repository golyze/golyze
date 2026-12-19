package load

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
)

type cgoInfo struct {
	files     []string // absolute paths of the files that import "C"
	cflags    []string // from #cgo CFLAGS
	cppflags  []string // from #cgo CPPFLAGS
	pkgConfig []string // from #cgo pkg-config
}

// compileCgo replaces the files of packages that use cgo with the files
// cgo generates, so they type-check exactly: a faked `import "C"` gives C
// constants no value, and code that uses them in a dependency's API breaks
// (map keys built from them collide). The standard library keeps its files
// and fakes `import "C"`, since its API exposes no C types.
//
// Two ways produce the files, and the first to finish wins. `go list
// -compiled` is quick when the Go build cache already holds the package's
// cgo step, but otherwise compiles and links all of the package's C code
// (8 seconds for mattn/go-sqlite3), which type checking does not need.
// Running the cgo tool alone writes only the Go side (0.3 seconds there),
// and its output is kept under Options.CgoDir by the hash of its inputs.
func compileCgo(g *Graph, o Options) error {
	var pkgs []*Package
	seen := map[string]bool{}
	for _, p := range g.Packages {
		if p.Cgo && !p.Standard && !seen[p.PkgPath] {
			seen[p.PkgPath] = true
			pkgs = append(pkgs, p)
		}
	}
	if len(pkgs) == 0 {
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	type result struct {
		files map[string][]string // by package path: the Go files to check
		err   error
	}
	results := make(chan result, 2)
	go func() {
		f, err := cgoTool(ctx, g, o, pkgs)
		results <- result{f, err}
	}()
	go func() {
		f, err := listCompiled(ctx, o, pkgs)
		results <- result{f, err}
	}()
	var errs []error
	for range 2 {
		r := <-results
		if r.err != nil {
			errs = append(errs, r.err)
			continue
		}
		cancel()
		apply(g, r.files)
		return nil
	}
	return errors.Join(errs...)
}

// apply puts the compiled files of each package path in place of the Go
// files of every variant of the package.
func apply(g *Graph, files map[string][]string) {
	for _, p := range g.Packages {
		compiled, ok := files[p.PkgPath]
		if !ok || !p.Cgo || p.Standard {
			continue
		}
		var gofiles []string
		for _, f := range p.Sources {
			if !slices.Contains(p.cgo.files, f) {
				gofiles = append(gofiles, f)
			}
		}
		p.GoFiles = append(gofiles, compiled...)
		p.Compiled = true
		// The files cgo writes import these packages, which the
		// package's own Imports do not list.
		for _, implicit := range []string{"runtime/cgo", "syscall"} {
			if dep := g.ByID[implicit]; dep != nil && !slices.Contains(p.Imports, dep) {
				p.Imports = append(p.Imports, dep)
			}
		}
	}
}

// listCompiled asks go list for the compiled files, and returns the files
// that come from cgo (go list lists the plain Go files first).
func listCompiled(ctx context.Context, o Options, pkgs []*Package) (map[string][]string, error) {
	args := []string{"list", "-e", "-compiled", "-json=ImportPath,Dir,GoFiles,CompiledGoFiles"}
	if len(o.Tags) > 0 {
		args = append(args, "-tags", strings.Join(o.Tags, ","))
	}
	args = append(args, "--")
	for _, p := range pkgs {
		args = append(args, p.PkgPath)
	}
	cmd := exec.CommandContext(ctx, "go", args...)
	cmd.Dir = o.Dir
	cmd.Env = o.Env
	killGroup(cmd)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("go list -compiled: %v: %s", err, strings.TrimSpace(stderr.String()))
	}
	out := map[string][]string{}
	dec := json.NewDecoder(&stdout)
	for {
		var l struct {
			ImportPath      string
			Dir             string
			GoFiles         []string
			CompiledGoFiles []string
		}
		if err := dec.Decode(&l); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return nil, fmt.Errorf("go list -compiled output: %w", err)
		}
		if len(l.CompiledGoFiles) <= len(l.GoFiles) {
			continue
		}
		var files []string
		for _, f := range l.CompiledGoFiles[len(l.GoFiles):] {
			if !filepath.IsAbs(f) {
				f = filepath.Join(l.Dir, f)
			}
			files = append(files, f)
		}
		out[l.ImportPath] = files
	}
	return out, nil
}

// cgoTool runs the cgo tool on each package as the go command does, in the
// package directory with the same flags, and returns _cgo_gotypes.go and
// the .cgo1.go files in the order go list gives them.
func cgoTool(ctx context.Context, g *Graph, o Options, pkgs []*Package) (map[string][]string, error) {
	tooldir := g.GoEnv["GOTOOLDIR"]
	if tooldir == "" {
		return nil, errors.New("cgo: GOTOOLDIR unknown")
	}
	root := o.CgoDir
	if root == "" {
		root = filepath.Join(os.TempDir(), "golt-cgo")
	}
	var mu sync.Mutex
	out := map[string][]string{}
	var errs []error
	var wg sync.WaitGroup
	for _, p := range pkgs {
		wg.Go(func() {
			files, err := cgoPackage(ctx, g, o, tooldir, root, p)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				errs = append(errs, fmt.Errorf("cgo %s: %w", p.PkgPath, err))
				return
			}
			out[p.PkgPath] = files
		})
	}
	wg.Wait()
	if len(errs) > 0 {
		return nil, errors.Join(errs...)
	}
	return out, nil
}

func cgoPackage(ctx context.Context, g *Graph, o Options, tooldir, root string, p *Package) ([]string, error) {
	flags := strings.Fields(g.GoEnv["CGO_CPPFLAGS"])
	flags = append(flags, strings.Fields(g.GoEnv["CGO_CFLAGS"])...)
	flags = append(flags, p.cgo.cppflags...)
	flags = append(flags, p.cgo.cflags...)
	if len(p.cgo.pkgConfig) > 0 {
		pc := g.GoEnv["PKG_CONFIG"]
		if pc == "" {
			pc = "pkg-config"
		}
		cmd := exec.CommandContext(ctx, pc, append([]string{"--cflags", "--"}, p.cgo.pkgConfig...)...)
		cmd.Dir = p.Dir
		cmd.Env = o.Env
		b, err := cmd.Output()
		if err != nil {
			return nil, fmt.Errorf("pkg-config: %w", err)
		}
		flags = append(flags, strings.Fields(string(b))...)
	}
	// The key covers what the generated Go files depend on: the cgo files,
	// the package's C headers and sources, the flags and the compiler.
	// Headers outside the package directory are not covered.
	h := sha256.New()
	fmt.Fprintf(h, "%s\x00%s\x00%s\x00%s\x00%q\x00", g.Toolchain, p.PkgPath, p.Dir, g.GoEnv["CC"], flags)
	for _, f := range append(slices.Clone(p.cgo.files), p.OtherFiles...) {
		b, err := os.ReadFile(f)
		if err != nil {
			return nil, err
		}
		fmt.Fprintf(h, "%s\x00%d\x00", f, len(b))
		h.Write(b)
	}
	dir := filepath.Join(root, hex.EncodeToString(h.Sum(nil))[:32])
	files := []string{filepath.Join(dir, "_cgo_gotypes.go")}
	args := []string{"-objdir", "", "-importpath", p.PkgPath, "--", "-I", ""}
	args = append(args, flags...)
	for _, f := range p.cgo.files {
		base := filepath.Base(f)
		files = append(files, filepath.Join(dir, strings.TrimSuffix(base, ".go")+".cgo1.go"))
		args = append(args, "./"+base)
	}
	if _, err := os.Stat(filepath.Join(dir, "done")); err == nil {
		return files, nil
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		return nil, err
	}
	tmp, err := os.MkdirTemp(root, ".tmp-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	args[1], args[6] = tmp+string(filepath.Separator), tmp+string(filepath.Separator)
	cmd := exec.CommandContext(ctx, filepath.Join(tooldir, "cgo"), args...)
	cmd.Dir = p.Dir
	cmd.Env = append(slices.Clone(envOrCurrent(o.Env)), "CC="+g.GoEnv["CC"], "TERM=dumb")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("%v: %s", err, strings.TrimSpace(stderr.String()))
	}
	if err := os.WriteFile(filepath.Join(tmp, "done"), nil, 0o644); err != nil {
		return nil, err
	}
	if err := os.Rename(tmp, dir); err != nil {
		// Another run finished the same package first.
		if _, serr := os.Stat(filepath.Join(dir, "done")); serr != nil {
			return nil, err
		}
	}
	return files, nil
}

func envOrCurrent(env []string) []string {
	if env == nil {
		return os.Environ()
	}
	return env
}
