// Command golt is a fast Go linter built for AI coding agents.
package main

import (
	"os"

	"github.com/wadackel/golt/goltmain"
)

func main() {
	os.Exit(goltmain.Main(os.Args[1:], os.Stdout, os.Stderr, nil))
}
