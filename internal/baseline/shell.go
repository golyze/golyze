package baseline

import (
	"fmt"
	"path/filepath"

	"github.com/golyze/golyze/internal/escape"
	"github.com/golyze/golyze/internal/load"
)

// ShellQuote quotes an argument for a POSIX shell.
func ShellQuote(s string) string { return escape.ShellQuote(s) }

// ModuleRoot returns the directory of the module that dir is in, whose
// baseline a command there is about.
func ModuleRoot(dir string) (string, error) {
	if root := load.ModuleRoot(dir); root != "" {
		return root, nil
	}
	return "", fmt.Errorf("there is no go.mod in %s or above it: run this in the module that has the baseline", dir)
}

// CommandIn returns what a shell in dir runs for a command about the baseline
// of a module.
func CommandIn(dir, module, command string) string {
	if root, err := ModuleRoot(dir); err == nil && root == module {
		return command
	}
	return CommandAt(dir, module, command)
}

// CommandAt returns what a shell in dir runs for a command to run in another
// directory.
func CommandAt(dir, to, command string) string {
	if rel, err := filepath.Rel(dir, to); err == nil && len(rel) < len(to) {
		to = rel
	}
	return "(cd " + ShellQuote(escape.Operand(to)) + " && " + command + ")"
}
