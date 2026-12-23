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
		module, err := baseline.ModuleRoot(dir)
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
		fmt.Fprintf(inv.stdout, "moved %s to %s in %s\n", countOf(n), entries[1], relativeTo(dir)(path))
		return 0
	}
}

// countOf writes a number of violations and one of suppressions, without a zero
// that says nothing.
func countOf(n baseline.Total) string {
	switch {
	case n.Suppressions == 0:
		return count(n.Violations, "finding")
	case n.Violations == 0:
		return count(n.Suppressions, "suppression")
	}
	return count(n.Violations, "finding") + " and " + count(n.Suppressions, "suppression")
}

// writeMoves names the command for each entry that a declaration that is gone
// may have become. dir is where golyze runs.
func writeMoves(w io.Writer, moves []baseline.Move, dir string) {
	for _, m := range moves {
		fmt.Fprintf(w, "%s is gone from %s. If it is %s now, run: %s\n", m.Old.Decl, m.Old.Dir, m.New.Decl, baseline.CommandIn(dir, m.Module, m.Command()))
	}
}
