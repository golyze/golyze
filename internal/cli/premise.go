package cli

import (
	"fmt"
	"io"
	"strings"

	"github.com/golyze/golyze/internal/engine"
	"github.com/golyze/golyze/internal/escape"
	"github.com/golyze/golyze/internal/report"
)

// writeNotNeeded writes one line for each rule, module and part of a premise
// that does not hold.
func writeNotNeeded(w io.Writer, notNeeded []report.NotNeeded, rel func(string) string) {
	for _, n := range notNeeded {
		var at []string
		for _, e := range n.Config {
			at = append(at, fmt.Sprintf("%s:%d", escape.Text(rel(e.Filename)), e.Line))
		}
		why := fmt.Sprintf("it applies to %s, and %s %s", escape.Text(n.Premise), escape.Text(rel(n.GoMod)), found(n.Found, n.Module))
		if n.Removable {
			fmt.Fprintf(w, "%s is no longer needed: %s. Remove it from %s\n", escape.Text(n.Rule), why, strings.Join(at, " and "))
		} else {
			fmt.Fprintf(w, "%s is not needed in this module: %s (set in %s)\n", escape.Text(n.Rule), why, strings.Join(at, " and "))
		}
	}
}

// premiseText is the premise of a rule and, when it does not hold, why.
func premiseText(p engine.Premised) string {
	if p.Unmet == nil {
		return escape.Text(p.Premise)
	}
	return fmt.Sprintf("%s  (does not hold: go.mod %s)", escape.Text(p.Premise), found(p.Unmet.Found, p.Unmet.Module))
}

// found says what go.mod has in place of the premise.
func found(version, module string) string {
	switch {
	case version != "":
		return "has " + escape.Text(version)
	case module != "":
		return "does not require it"
	}
	return "has no go line, which means 1.16"
}
