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
		printError(stderr, err)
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
	var found []pattern.Finding
	if pkg != nil {
		found = pkg.Report(r, opts)
	} else if found, err = t.Run(r, string(src), opts); err != nil {
		return fail(err)
	}
	for _, f := range found {
		// Indented more than the lines below, which it could pass for.
		fmt.Fprintln(stdout, printableLines(f.Message, "    "))
		if f.Fixed != "" {
			fmt.Fprintf(stdout, "  fixed to:\n    %s\n", printableLines(f.Fixed, "    "))
		}
		if f.NoFix != nil {
			fmt.Fprintf(stdout, "  no fix here: %s\n", printableLines(f.NoFix.Error(), "    "))
		}
	}
	if len(found) > 0 {
		return 1
	}
	return 0
}
