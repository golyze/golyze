package main

import (
	"fmt"
	"os"
	"path/filepath"

	"golang.org/x/mod/modfile"
)

const (
	staticcheckModule = "honnef.co/go/tools"
	xtoolsModule      = "golang.org/x/tools"
)

// buildTool builds one of the programs that golyze is compared with, in the
// versions of the linters that golyze has: a difference between two versions
// would look like a bug in golyze.
func buildTool(c *Corpus, w Workdir, name string) error {
	switch name {
	case staticcheckTool:
		version, err := requiredVersion("go.mod", staticcheckModule)
		if err != nil {
			return err
		}
		return buildStaticcheck(c, w, w.bin(name), version)
	case vetTool:
		return buildVetTool(c, w, w.bin(name), "")
	case compareTool:
		return buildHere(c, w, w.bin(name), "./internal/upstream/compare")
	case "golyze":
		return buildHere(c, w, w.bin(name), "./cmd/golyze")
	}
	return fmt.Errorf("no build recipe for tool %q", name)
}

// buildHere builds a package of the working tree with the pinned toolchain, so
// every measurement uses the code as it is now.
func buildHere(c *Corpus, w Workdir, bin, pkg string, flags ...string) error {
	root, err := os.Getwd()
	if err != nil {
		return err
	}
	env := c.env(w, Repo{}, map[string]string{"GOCACHE": filepath.Join(string(w), "gocache", "golyze-build")})
	args := append([]string{"go", "build", "-o", bin}, flags...)
	return mustRun(root, env, append(args, pkg)...)
}

// buildStaticcheck builds the released staticcheck, without golyze's changes of
// its copy.
func buildStaticcheck(c *Corpus, w Workdir, bin, version string) error {
	logf("build staticcheck %s", version)
	// go install names the program itself, and each version gets another bin.
	dir, err := os.MkdirTemp("", "golyze-bench-staticcheck-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	env := c.env(w, Repo{}, map[string]string{"GOBIN": dir, "GOCACHE": filepath.Join(string(w), "gocache", "golyze-build")})
	if err := mustRun(dir, env, "go", "install", staticcheckModule+"/cmd/staticcheck@"+version); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(bin), 0o755); err != nil {
		return err
	}
	return copyFile(filepath.Join(dir, "staticcheck"), bin)
}

// buildVetTool builds bench/vettool, with x/tools at the version if there is one.
func buildVetTool(c *Corpus, w Workdir, bin, xtools string) error {
	if xtools == "" {
		return buildHere(c, w, bin, "./bench/vettool")
	}
	logf("build the vet tool with %s %s", xtoolsModule, xtools)
	data, err := os.ReadFile("go.mod")
	if err != nil {
		return err
	}
	if data, err = replaceVersion(data, xtoolsModule, xtools); err != nil {
		return err
	}
	dir, err := os.MkdirTemp("", "golyze-bench-vettool-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	// The go command keeps the sums in a file of the same name.
	mod := filepath.Join(dir, "vettool.mod")
	if err := os.WriteFile(mod, data, 0o644); err != nil {
		return err
	}
	if err := copyFile("go.sum", filepath.Join(dir, "vettool.sum")); err != nil {
		return err
	}
	return buildHere(c, w, bin, "./bench/vettool", "-mod=mod", "-modfile="+mod)
}

// replaceVersion returns a go.mod that builds with the version of a module. A
// requirement would only be a lower bound.
func replaceVersion(data []byte, path, version string) ([]byte, error) {
	mod, err := modfile.Parse("go.mod", data, nil)
	if err != nil {
		return nil, err
	}
	if err := mod.AddReplace(path, "", path, version); err != nil {
		return nil, err
	}
	return mod.Format()
}

func requiredVersion(name, path string) (string, error) {
	data, err := os.ReadFile(name)
	if err != nil {
		return "", err
	}
	mod, err := modfile.Parse(name, data, nil)
	if err != nil {
		return "", err
	}
	for _, r := range mod.Require {
		if r.Mod.Path == path {
			return r.Mod.Version, nil
		}
	}
	return "", fmt.Errorf("%s does not require %s", name, path)
}

func copyFile(from, to string) error {
	b, err := os.ReadFile(from)
	if err != nil {
		return err
	}
	// A program that is replaced in place would keep its signature on macOS.
	if err := removeAll(to); err != nil {
		return err
	}
	return os.WriteFile(to, b, 0o755)
}
