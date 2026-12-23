package main

import (
	"fmt"
	"os"
	"path/filepath"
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
