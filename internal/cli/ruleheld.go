package cli

import (
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/engine"
	"github.com/golyze/golyze/internal/escape"
	"github.com/golyze/golyze/internal/report"
)

var ruleHeldCommand = command{
	name:    "rule held",
	usage:   "golyze rule held <rule> [--config FILE]",
	about:   "List the findings of a rule that golyze run holds back, and why",
	minArgs: 1,
	maxArgs: 1,
	setup:   setupRuleHeld,
}

// setupRuleHeld is `golyze rule held`: it lists what a rule finds and golyze run
// leaves out, which comes back where no golyze runs the rule, as with a go.vet file.
func setupRuleHeld(fs *flag.FlagSet) runFunc {
	cfgPath := fs.String("config", "", "use this configuration for every file, as golyze run does")
	return func(inv invocation) int {
		fail := func(err error) int {
			printError(inv.stderr, err)
			return 2
		}
		dir, err := os.Getwd()
		if err != nil {
			return fail(err)
		}
		root, err := moduleRootOf(dir)
		if err != nil {
			return fail(err)
		}
		rule := inv.args[0]
		j, code, done := judge(inv, "rule held", *cfgPath, dir, root, rule)
		if done {
			return code
		}
		j.sayUnshown(inv.stderr)
		held, others, err := j.res.HeldBack(j.lookup, rule, j.res.Issues)
		if err != nil {
			return fail(err)
		}
		options, err := j.res.OptionsSet(j.lookup, rule)
		if err != nil {
			return fail(err)
		}
		writeHeld(inv.stdout, rule, held, others, options, engine.OpensFiles(rule), relativeTo(dir))
		return 0
	}
}

func writeHeld(w io.Writer, rule string, held []engine.Held, others []report.Issue, options []engine.SetOption, opens []string, rel func(string) string) {
	shown := func(p string) string { return escape.Text(rel(p)) }
	for _, h := range held {
		is := h.Issue
		fmt.Fprintf(w, "%s:%d:%d: %s\n", shown(is.Pos.Filename), is.Pos.Line, is.Pos.Column, escape.Line(report.RelativeText(is, rel)))
		for _, why := range reasonsHeld(h, shown) {
			fmt.Fprintf(w, "    %s\n", why)
		}
	}
	if len(held) > 0 {
		fmt.Fprintln(w)
	}
	if len(held) == 0 {
		fmt.Fprintf(w, "golyze holds back no finding of %s\n", escape.Text(rule))
	} else {
		fmt.Fprintf(w, "golyze holds back %s of %s\n", count(len(held), "finding"), escape.Text(rule))
	}
	if n := len(others); n > 0 {
		fmt.Fprintf(w, "%s more, which golyze run reports, the baseline has or the rule has at shadow\n", count(n, "finding"))
	}
	if len(options) > 0 {
		var set []string
		for _, o := range options {
			set = append(set, fmt.Sprintf("%s (%s)", escape.Text(o.Name), formatPlace(o.Place, shown)))
		}
		fmt.Fprintf(w, "options, which only golyze applies: %s\n", strings.Join(set, ", "))
	}
	if at := opensAt(opens, shown); at != "" {
		fmt.Fprintf(w, "opens files or reads the environment by itself, for which go test fails a package with a go.vet file: %s\n", at)
	}
}

// reasonsHeld says why golyze run leaves a finding out, one line for each reason.
func reasonsHeld(h engine.Held, rel func(string) string) []string {
	var out []string
	if h.Generated {
		out = append(out, "in a generated file")
	}
	if g := h.Ignored; g != nil {
		out = append(out, fmt.Sprintf("ignores: %s (%s:%d)", escape.Text(g.Pattern), rel(g.Source), g.Line))
	}
	if h.Level < config.Warning {
		out = append(out, fmt.Sprintf("%s: %s", h.Level, formatPlace(h.Place, rel)))
	}
	if c := h.Comment; c != nil {
		why := escape.Line(c.Reason)
		if why == "" {
			why = "no reason given"
		}
		out = append(out, fmt.Sprintf("comment at line %d: %s", c.Pos.Line, why))
	}
	return out
}
