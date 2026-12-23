package cli

import (
	"fmt"
	"io"
	"strings"

	"github.com/golyze/golyze/internal/report"
)

// writeNotNeeded writes one line for each rule, module and part of a premise
// that does not hold.
func writeNotNeeded(w io.Writer, notNeeded []report.NotNeeded, rel func(string) string) {
	for _, n := range notNeeded {
		var at []string
		for _, e := range n.Config {
			at = append(at, fmt.Sprintf("%s:%d", printable(rel(e.Filename)), e.Line))
		}
		why := fmt.Sprintf("it applies to %s, and %s %s", printable(n.Premise), printable(rel(n.GoMod)), found(n.Found, n.Module))
		if n.Removable {
			fmt.Fprintf(w, "%s is no longer needed: %s. Remove it from %s\n", printable(n.Rule), why, strings.Join(at, " and "))
		} else {
			fmt.Fprintf(w, "%s is not needed in this module: %s (set in %s)\n", printable(n.Rule), why, strings.Join(at, " and "))
		}
	}
}

// found says what go.mod has in place of the premise.
func found(version, module string) string {
	switch {
	case version != "":
		return "has " + printable(version)
	case module != "":
		return "does not require it"
	}
	return "has no go line, which means 1.16"
}
