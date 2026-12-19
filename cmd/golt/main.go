// Command golt is a fast Go linter built for AI coding agents.
package main

import (
	"os"

	"github.com/wadackel/golt/internal/cli"
)

func main() {
	os.Exit(cli.Main(os.Args[1:], os.Stdout, os.Stderr))
}
