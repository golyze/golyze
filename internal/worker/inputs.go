package worker

import (
	"fmt"
	"go/build"
	"io"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/golyze/golyze/internal/load"
)

// ruleModule is a module of Go rules.
type ruleModule struct{ path, dir string }

// hashInputs hashes what a build of the rule modules reads outside the module
// cache: the modules themselves, the files their packages embed, and the
// packages they import from modules that a replace directive takes from a
// directory, given in replaced by module path.
//
// It hashes the packages used and not the whole directory: a rule module can
// import a package of the repository it checks, and a key over the
// repository would build golyze again after every edit.
func hashInputs(h io.Writer, rules []ruleModule, replaced map[string]string, env []string) error {
	src := map[string][]byte{}
	read := func(name string) error {
		if _, ok := src[name]; ok {
			return nil
		}
		b, err := os.ReadFile(name)
		src[name] = b
		return err
	}
	var queue []string
	for _, m := range rules {
		names, err := ruleFiles(m.dir)
		if err != nil {
			return err
		}
		for _, n := range names {
			if err := read(n); err != nil {
				return err
			}
			if strings.HasSuffix(n, ".go") {
				queue = append(queue, filepath.Dir(n))
			}
		}
	}
	ctxt := buildContext(env)
	seen := map[string]bool{}
	for len(queue) > 0 {
		dir := queue[len(queue)-1]
		queue = queue[:len(queue)-1]
		if seen[dir] {
			continue
		}
		seen[dir] = true
		more, imports := packageInputs(ctxt, dir)
		for _, n := range more {
			if err := read(n); err != nil {
				return err
			}
		}
		for _, path := range imports {
			// A package behind a symbolic link, which ruleFiles does not
			// follow: the link can lead to the whole repository.
			for _, m := range rules {
				if inModule(path, m.path) {
					queue = append(queue, packageDir(path, m.path, m.dir))
				}
			}
			mod, to := moduleOf(path, replaced)
			if mod == "" {
				continue
			}
			gomod := filepath.Join(to, "go.mod")
			if err := read(gomod); err != nil {
				return fmt.Errorf("module %s: %w", mod, err)
			}
			queue = append(queue, packageDir(path, mod, to))
		}
	}
	for _, n := range slices.Sorted(maps.Keys(src)) {
		fmt.Fprintf(h, "%s\x00%d\x00", n, len(src[n]))
		_, _ = h.Write(src[n])
	}
	return nil
}

// buildContext selects files as the go command does for a build with env on
// this machine.
func buildContext(env []string) *build.Context {
	ctxt := build.Default
	ctxt.GOOS, ctxt.GOARCH = runtime.GOOS, runtime.GOARCH
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, "CGO_ENABLED="); ok {
			ctxt.CgoEnabled = v != "0"
		}
	}
	return &ctxt
}

// packageInputs returns the files a build of the package in dir reads, and
// the import paths in them. A directory the go command would refuse gives
// what can be told: the build reports the error.
func packageInputs(ctxt *build.Context, dir string) (files, imports []string) {
	p, _ := ctxt.ImportDir(dir, 0)
	if p == nil {
		return nil, nil
	}
	for _, names := range [][]string{p.GoFiles, p.CgoFiles, p.CFiles, p.CXXFiles, p.MFiles, p.HFiles, p.FFiles, p.SFiles, p.SwigFiles, p.SwigCXXFiles, p.SysoFiles, p.InvalidGoFiles} {
		for _, n := range names {
			files = append(files, filepath.Join(dir, n))
		}
	}
	embedded, _ := load.ResolveEmbed(dir, p.EmbedPatterns)
	for _, n := range embedded {
		files = append(files, filepath.Join(dir, filepath.FromSlash(n)))
	}
	return files, p.Imports
}

// moduleOf finds the replaced module that provides the import path, and its
// directory.
func moduleOf(path string, replaced map[string]string) (mod, dir string) {
	for m, d := range replaced {
		if inModule(path, m) && len(m) > len(mod) {
			mod, dir = m, d
		}
	}
	return mod, dir
}

// inModule reports whether the module mod can have the package path.
func inModule(path, mod string) bool {
	return path == mod || strings.HasPrefix(path, mod+"/")
}

// packageDir returns the directory of the package path of the module mod in dir.
func packageDir(path, mod, dir string) string {
	return filepath.Join(dir, filepath.FromSlash(strings.TrimPrefix(path, mod)))
}
