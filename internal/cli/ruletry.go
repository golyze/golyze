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
	// Errors quote names and source from the repository.
	fail := func(err error) int {
		fmt.Fprintln(stderr, "golyze:", printableLines(err.Error(), "  "))
		return 2
	}
	r, err := pattern.LoadFile(args[0])
	if err != nil {
		return fail(err)
	}
	src, err := os.ReadFile(args[1])
	if err != nil {
		return fail(err)
	}
	opts, err := r.Resolve(nil)
	if err != nil {
		return fail(err)
	}
	t := pattern.NewTester()
	pkg, err := packageSource(t, args[1], src, stderr)
	if err != nil {
		return fail(err)
	}
	var msgs []string
	if pkg != nil {
		msgs = pkg.Report(r, opts)
	} else if msgs, err = t.Run(r, string(src), opts); err != nil {
		return fail(err)
	}
	for _, m := range msgs {
		fmt.Fprintln(stdout, m)
	}
	if len(msgs) > 0 {
		return 1
	}
	return 0
}
