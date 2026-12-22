package cli

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"

	"github.com/golyze/golyze/internal/typediff"
)

var typeDiffCommand = command{
	name:    "internal-typediff",
	usage:   "golyze internal-typediff [packages]",
	hidden:  true,
	maxArgs: anyArgs,
	setup:   func(*flag.FlagSet) runFunc { return typeDiff },
}

// typeDiff is the hidden `golyze internal-typediff [patterns]`: it
// type-checks every package from source and compares the exported API with
// the compiler's export data (see internal/typediff).
func typeDiff(inv invocation) int {
	args, stdout, stderr := inv.args, inv.stdout, inv.stderr
	dir, _ := os.Getwd()
	if len(args) == 0 {
		args = []string{"./..."}
	}
	res, err := typediff.Run(typediff.Options{Dir: dir, Patterns: args})
	if err != nil {
		fmt.Fprintln(stderr, "golyze:", err)
		return 3
	}
	enc := json.NewEncoder(stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(res); err != nil {
		return 3
	}
	if len(res.TypeErrors)+len(res.APIDiffs) > 0 {
		return 1
	}
	return 0
}
