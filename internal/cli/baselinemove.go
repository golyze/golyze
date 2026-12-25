package cli

import (
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/golyze/golyze/internal/baseline"
)

var baselineMoveCommand = command{
	name:    "baseline move",
	usage:   "golyze baseline move '<old entry>' '<new entry>'",
	about:   "Carry a record over to the new name of a function",
	minArgs: 2,
	maxArgs: 2,
	setup:   setupBaselineMove,
}

// setupBaselineMove is `golyze baseline move`: it gives what the baseline
// allows for a declaration that is gone to the one it has become, for one rule
// or for all.
func setupBaselineMove(*flag.FlagSet) runFunc {
	return func(inv invocation) int {
		fail := func(err error) int {
			printError(inv.stderr, err)
			return 2
		}
		dir, err := os.Getwd()
		if err != nil {
			return fail(err)
		}
		module, err := baseline.ModuleRoot(dir)
		if err != nil {
			return fail(err)
		}
		var entries [2]baseline.Entry
		for i, arg := range inv.args {
			if entries[i], err = baseline.ParseMoved(arg); err != nil {
				return fail(err)
			}
		}
		record, err := baseline.Load(module)
		if err != nil {
			return fail(err)
		}
		path, n, err := record.Move(entries[0], entries[1])
		if err != nil {
			return fail(err)
		}
		fmt.Fprintf(inv.stdout, "moved %s to %s in %s\n", count(n, "finding"), entries[1], relativeTo(dir)(path))
		return 0
	}
}

// writeMoves names the command for each entry that a declaration that is gone
// may have become. dir is where golyze runs.
func writeMoves(w io.Writer, moves []baseline.Move, dir string) {
	for _, m := range moves {
		fmt.Fprintf(w, "%s is gone from %s. If it is %s now, run: %s\n", m.Old.Decl, m.Old.Dir, m.New.Decl, baseline.CommandIn(dir, m.Module, m.Command()))
	}
}
