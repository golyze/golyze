package baseline

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// ShellQuote quotes an argument for a POSIX shell.
func ShellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// ModuleRoot returns the directory of the module that dir is in, whose
// baseline a command there is about.
func ModuleRoot(dir string) (string, error) {
	for at := dir; ; at = filepath.Dir(at) {
		if fi, err := os.Stat(filepath.Join(at, "go.mod")); err == nil && !fi.IsDir() {
			return at, nil
		}
		if at == filepath.Dir(at) {
			return "", fmt.Errorf("there is no go.mod in %s or above it: run this in the module that has the baseline", dir)
		}
	}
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
	return "(cd " + ShellQuote(to) + " && " + command + ")"
}
