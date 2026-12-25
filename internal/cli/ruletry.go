package cli

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/golyze/golyze/internal/pattern"
)

var ruleTryCommand = command{
	name:    "rule try",
	usage:   "golyze rule try <rule.yaml> <file.go>",
	about:   "Print where a pattern rule matches in a file",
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
		// A syntax error starts with its line and column.
		sep := ": "
		if msg := err.Error(); msg != "" && msg[0] >= '0' && msg[0] <= '9' {
			sep = ":"
		}
		return fail(fmt.Errorf("%s%s%w", args[1], sep, err))
	}
	// The path as golyze run shows it.
	path := args[1]
	if dir, err := os.Getwd(); err == nil {
		if abs, err := filepath.Abs(path); err == nil {
			path = relativeTo(dir)(abs)
		}
	}
	path = printable(path)
	for _, name := range t.Missing() {
		fmt.Fprintf(stderr, "golyze: the rule reports nothing that depends on the type %s, which golyze cannot find from %s\n", printable(name), path)
	}
	if len(found) == 0 {
		fmt.Fprintf(stdout, "local/%s matches nothing in %s\n", printable(r.Name), path)
	}
	for _, f := range found {
		// Indented more than the lines below, which it could pass for.
		fmt.Fprintf(stdout, "%s:%d:%d: %s\n", path, f.Pos.Line, f.Pos.Column, printableLines(f.Message, "    "))
		if f.Fixed != "" {
			fmt.Fprintf(stdout, "  fixed to:\n    %s\n", printableLines(f.Fixed, "    "))
		}
		if f.NoFix != nil {
			fmt.Fprintf(stdout, "  no fix here: %s\n", printableLines(f.NoFix.Error(), "    "))
		}
	}
	// A match is what the author of a rule looks for, not a fault.
	return 0
}
