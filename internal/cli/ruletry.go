package cli

import (
	"flag"
	"fmt"
	"os"

	"github.com/golyze/golyze/internal/pattern"
)

var ruleTryCommand = command{
	name:    "rule try",
	usage:   "golyze rule try <rule.yaml> <file.go>",
	minArgs: 2,
	maxArgs: 2,
	setup:   func(*flag.FlagSet) runFunc { return ruleTry },
}

// ruleTry prints what a rule reports on a file, for writing a rule in a
// loop.
func ruleTry(inv invocation) int {
	args, stdout, stderr := inv.args, inv.stdout, inv.stderr
	r, err := pattern.LoadFile(args[0])
	if err != nil {
		fmt.Fprintln(stderr, "golyze:", err)
		return 2
	}
	src, err := os.ReadFile(args[1])
	if err != nil {
		fmt.Fprintln(stderr, "golyze:", err)
		return 2
	}
	opts, err := r.Resolve(nil)
	if err != nil {
		fmt.Fprintln(stderr, "golyze:", err)
		return 2
	}
	msgs, err := pattern.NewTester().Run(r, string(src), opts)
	if err != nil {
		fmt.Fprintln(stderr, "golyze:", err)
		return 2
	}
	for _, m := range msgs {
		fmt.Fprintln(stdout, m)
	}
	if len(msgs) > 0 {
		return 1
	}
	return 0
}
