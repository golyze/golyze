package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/mod/modfile"
)

// buildTools builds the compared linters at the revisions the corpus pins.
func buildTools(c *Corpus, w Workdir) error {
	for name, t := range c.Tools {
		src := filepath.Join(string(w), "src", name)
		logf("build %s at %s", name, t.Rev)
		if err := checkout(src, t.Source, t.Rev); err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(w.bin(name)), 0o755); err != nil {
			return err
		}
		var args []string
		switch name {
		case "golangci-lint":
			args = []string{"go", "build", "-o", w.bin(name), "./cmd/golangci-lint"}
		case "guff":
			args = []string{"cargo", "build", "--release", "--locked", "-p", "guff-lint", "--target-dir", filepath.Join(src, "target")}
		default:
			return fmt.Errorf("no build recipe for tool %q", name)
		}
		env := c.env(w, Repo{}, nil)
		if err := mustRun(src, env, args...); err != nil {
			return err
		}
		if name == "guff" {
			if err := copyFile(filepath.Join(src, "target", "release", "guff"), w.bin(name)); err != nil {
				return err
			}
		}
	}
	return nil
}

// buildGolangci builds golangci-lint at the revision the corpus pins as bin,
// with golyze's versions of the linters, or those in other, by module.
func buildGolangci(c *Corpus, w Workdir, bin string, other map[string]string) error {
	t := c.Tools["golangci-lint"]
	src := filepath.Join(string(w), "src", "golangci-lint")
	if err := os.MkdirAll(filepath.Dir(src), 0o755); err != nil {
		return err
	}
	// Several differential runs may start at once. The lock goes with the file
	// descriptor, also when the process is killed.
	lock, err := os.Create(filepath.Join(string(w), "src", golangciAligned+".lock"))
	if err != nil {
		return err
	}
	defer func() { _ = lock.Close() }()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	if err := checkout(src, t.Source, t.Rev); err != nil {
		return err
	}
	golyze, err := os.ReadFile("go.mod")
	if err != nil {
		return err
	}
	golangci, err := os.ReadFile(filepath.Join(src, "go.mod"))
	if err != nil {
		return err
	}
	aligned, err := alignVersions(golangci, golyze, other)
	if err != nil {
		return err
	}
	// Outside the checkout, which would otherwise count as modified. The go
	// command keeps the sums in a file of the same name.
	mod := filepath.Join(string(w), "src", golangciAligned+".mod")
	if err := os.WriteFile(mod, aligned, 0o644); err != nil {
		return err
	}
	if err := copyFile(filepath.Join(src, "go.sum"), strings.TrimSuffix(mod, ".mod")+".sum"); err != nil {
		return err
	}
	logf("build golangci-lint at %s with golyze's versions of the linters", t.Rev)
	if err := mustRun(src, c.env(w, Repo{}, nil), "go", "build", "-mod=mod", "-modfile="+mod, "-o", bin, "./cmd/golangci-lint"); err != nil {
		return fmt.Errorf("golangci-lint at %s does not build with golyze's versions of the linters; a newer revision in corpus.json may: %w", t.Rev, err)
	}
	return nil
}

// writeAligned writes why the pinned golangci-lint does not build with golyze's
// versions of the linters to a file, or nothing when it does. The check of
// golangci-lint tells a revision that is too old from another error.
func writeAligned(c *Corpus, w Workdir, out string) error {
	text := ""
	if err := buildGolangci(c, w, w.bin(golangciAligned), nil); err != nil {
		logf("aligned: %v", err)
		text = strings.ReplaceAll(err.Error(), string(w), ".bench") + "\n"
	}
	return os.WriteFile(out, []byte(text), 0o644)
}

// alignVersions replaces every module golyze requires with golyze's version of
// it in golangci-lint's go.mod. A requirement would only be a lower bound. A
// copied linter gets the upstream version that golyze's go.mod names.
// other has versions, by module, that go before golyze's.
func alignVersions(golangci, golyze []byte, other map[string]string) ([]byte, error) {
	to, err := modfile.Parse("golangci-lint/go.mod", golangci, nil)
	if err != nil {
		return nil, err
	}
	from, err := modfile.Parse("go.mod", golyze, nil)
	if err != nil {
		return nil, err
	}
	for _, r := range from.Require {
		if err := to.AddReplace(r.Mod.Path, "", r.Mod.Path, r.Mod.Version); err != nil {
			return nil, err
		}
	}
	for path, version := range other {
		if err := to.AddReplace(path, "", path, version); err != nil {
			return nil, err
		}
	}
	return to.Format()
}

func copyFile(from, to string) error {
	b, err := os.ReadFile(from)
	if err != nil {
		return err
	}
	return os.WriteFile(to, b, 0o755)
}

// buildGolyze builds golyze from the working tree with the pinned toolchain,
// so every measurement uses the code as it is now. name is golyze or
// golyzeHonoring.
func buildGolyze(c *Corpus, w Workdir, name string) error {
	root, err := os.Getwd()
	if err != nil {
		return err
	}
	env := c.env(w, Repo{}, map[string]string{"GOCACHE": filepath.Join(string(w), "gocache", "golyze-build")})
	args := []string{"go", "build", "-o", w.bin(name)}
	if name == golyzeHonoring {
		args = append(args, "-tags", "golyze_honor_foreign")
	}
	return mustRun(root, env, append(args, "./cmd/golyze")...)
}
