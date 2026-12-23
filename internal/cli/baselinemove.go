package cli

import (
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/golyze/golyze/internal/baseline"
)

var baselineMoveCommand = command{
	name:    "baseline move",
	usage:   "golyze baseline move '<old entry>' '<new entry>'",
	minArgs: 2,
	maxArgs: 2,
	setup:   setupBaselineMove,
}

// setupBaselineMove is `golyze baseline move`: it gives what the baseline
// allows for a declaration that is gone to the one it has become.
func setupBaselineMove(*flag.FlagSet) runFunc {
	return func(inv invocation) int {
		fail := func(code int, err error) int {
			fmt.Fprintln(inv.stderr, "golyze:", err)
			return code
		}
		dir, err := os.Getwd()
		if err != nil {
			return fail(3, err)
		}
		module, err := moduleRoot(dir)
		if err != nil {
			return fail(2, err)
		}
		var entries [2]baseline.Entry
		for i, arg := range inv.args {
			if entries[i], err = baseline.ParseEntry(arg); err != nil {
				return fail(2, err)
			}
		}
		record, err := baseline.Load(module)
		if err != nil {
			return fail(2, err)
		}
		path, n, err := record.Move(entries[0], entries[1])
		if err != nil {
			return fail(2, err)
		}
		fmt.Fprintf(inv.stdout, "moved %s to %s in %s\n", count(n, "finding"), entries[1], relativeTo(dir)(path))
		return 0
	}
}

// moduleRoot returns the directory of the module that dir is in, whose
// baseline a command is about.
func moduleRoot(dir string) (string, error) {
	for at := dir; ; at = filepath.Dir(at) {
		if fi, err := os.Stat(filepath.Join(at, "go.mod")); err == nil && !fi.IsDir() {
			return at, nil
		}
		if at == filepath.Dir(at) {
			return "", fmt.Errorf("there is no go.mod in %s or above it: run this in the module that has the baseline", dir)
		}
	}
}

// writeMoves names the command for each entry that a declaration that is gone
// may have become. dir is where golyze runs.
func writeMoves(w io.Writer, moves []baseline.Move, dir string) {
	for _, m := range moves {
		command := m.Command()
		if module, err := moduleRoot(dir); err != nil || module != m.Module {
			command = "(cd " + baseline.ShellQuote(relativeTo(dir)(m.Module)) + " && " + command + ")"
		}
		fmt.Fprintf(w, "%s is gone from %s. If it is %s now, run: %s\n", m.Old.Decl, m.Old.Dir, m.New.Decl, command)
	}
}
