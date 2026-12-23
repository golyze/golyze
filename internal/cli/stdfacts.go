package cli

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/golyze/golyze/internal/engine"
	"github.com/golyze/golyze/internal/stdfacts"
)

var stdFactsCommand = command{
	name:    "internal-stdfacts",
	usage:   "golyze internal-stdfacts <dir>",
	hidden:  true,
	minArgs: 1,
	maxArgs: 1,
	setup:   func(*flag.FlagSet) runFunc { return genStdFacts },
}

// genStdFacts writes the standard library facts bundle for the current go
// environment into dir, for `just stdfacts`.
func genStdFacts(inv invocation) int {
	args, stderr := inv.args, inv.stderr
	b, err := engine.StdFacts(".")
	if err != nil {
		printError(stderr, err)
		return 3
	}
	path := filepath.Join(args[0], b.Key+".gob.gz")
	f, err := os.Create(path)
	if err != nil {
		printError(stderr, err)
		return 3
	}
	if err := stdfacts.Write(f, b); err != nil {
		_ = f.Close()
		printError(stderr, err)
		return 3
	}
	if err := f.Close(); err != nil {
		printError(stderr, err)
		return 3
	}
	tpath := filepath.Join(args[0], b.Key+".types.gob")
	tf, err := os.Create(tpath)
	if err != nil {
		printError(stderr, err)
		return 3
	}
	if err := stdfacts.WriteTypes(tf, b.Key, b.Types); err != nil {
		_ = tf.Close()
		printError(stderr, err)
		return 3
	}
	if err := tf.Close(); err != nil {
		printError(stderr, err)
		return 3
	}
	fmt.Fprintf(stderr, "golyze: wrote %s and %s (%d packages)\n", path, tpath, len(b.Packages))
	return 0
}
