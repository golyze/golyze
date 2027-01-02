package baseline

import (
	"fmt"
	"path/filepath"

	"github.com/golyze/golyze/internal/escape"
	"github.com/golyze/golyze/internal/load"
)

// ModuleRoot returns the directory of the module that dir is in, whose
// baseline a command there is about.
func ModuleRoot(dir string) (string, error) {
	if root := load.ModuleRoot(dir); root != "" {
		return root, nil
	}
	return "", fmt.Errorf("there is no go.mod in %s or above it: run this in the module that has the baseline", dir)
}

// Concerns reports whether a command in dir is about the baseline of a module.
func Concerns(dir, module string) bool {
	root, err := ModuleRoot(dir)
	return err == nil && root == module
}

// CommandAt returns what a shell in dir runs for a command to run in another
// directory.
func CommandAt(dir, to string, command escape.Command) escape.Command {
	if rel, err := filepath.Rel(dir, to); err == nil && len(rel) < len(to) {
		to = rel
	}
	return command.In(to)
}
