package cli

import (
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/engine"
)

var explainCommand = command{
	name:    "explain",
	usage:   "golyze explain [--config FILE] <rule or linter>",
	about:   "Print what a rule checks, what to do instead, its options and its level",
	minArgs: 1,
	maxArgs: 1,
	setup:   setupExplain,
}

func setupExplain(flags *flag.FlagSet) runFunc {
	cfgPath := flags.String("config", "", "use this configuration, as golyze run does")
	return func(inv invocation) int {
		stdout, stderr := inv.stdout, inv.stderr
		dir, err := os.Getwd()
		if err != nil {
			printError(stderr, err)
			return 2
		}
		// Errors quote names from the repository.
		fail := func(err error) int {
			printError(stderr, err)
			return 2
		}
		cfg, err := loadConfig(*cfgPath, dir)
		if err != nil {
			return fail(err)
		}
		dirs, err := engine.ExplainGoRuleDirs(cfg, inv.args[0])
		if err != nil {
			return fail(err)
		}
		if len(dirs) > 0 && !engine.IsWorker {
			return execWithGoRules(dirs, "explain", inv.line, stderr)
		}
		x, err := engine.Explain(dir, cfg, inv.args[0])
		if err != nil {
			code := fail(err)
			if *cfgPath == "" {
				noteRuleBelow(stderr, dir, cfg, inv.args[0], "")
			}
			return code
		}
		printExplanation(stdout, x, func(p string) string {
			if r, err := filepath.Rel(dir, p); err == nil {
				return printable(filepath.ToSlash(r))
			}
			return printable(p)
		})
		if *cfgPath == "" {
			noteRuleBelow(stderr, dir, cfg, inv.args[0], x.DefinedIn)
		}
		return 0
	}
}

func printExplanation(w io.Writer, x *engine.Explanation, rel func(string) string) {
	if x.Rules != nil {
		for _, r := range x.Rules {
			fmt.Fprintf(w, "%s%s\t%s\n", printable(r.ID), recommendedMark(r.Recommended), printable(r.Doc))
		}
		return
	}
	fmt.Fprint(w, printable(x.ID))
	if x.Summary != "" {
		fmt.Fprint(w, ": ", printableLines(x.Summary, ""))
	}
	fmt.Fprintln(w)
	// Indented, so that text of the repository cannot pass for a line of
	// golyze's own.
	indent := ""
	if x.DefinedIn != "" {
		indent = "  "
	}
	if d := strings.Trim(x.Description, "\n"); d != "" {
		fmt.Fprintf(w, "\n%s%s\n", indent, printableLines(d, indent))
	}

	var about strings.Builder
	field := func(label, text string) {
		text = strings.TrimRight(text, "\n")
		switch {
		case text == "":
		case strings.Contains(text, "\n"):
			fmt.Fprintf(&about, "%s:\n  %s\n", label, printableLines(text, "  "))
		default:
			fmt.Fprintf(&about, "%s: %s\n", label, printableLines(text, ""))
		}
	}
	field("URL", x.URL)
	field("Instead", x.Hint)
	if p := x.Written; p != nil {
		field("Pattern", p.Pattern)
		if p.Fix != "" {
			field("Fix", p.Fix)
			field("Applied by", "golyze run "+fixFlag(x.FixSafe))
		}
		for _, c := range []struct {
			label    string
			patterns []string
		}{{"Inside", p.Inside}, {"Not inside", p.NotInside}, {"Has", p.Has}, {"Not has", p.NotHas}} {
			for _, s := range c.patterns {
				field(c.label, s)
			}
		}
		for _, name := range slices.Sorted(maps.Keys(p.Where)) {
			field("Where "+printable("$"+name), formatValue(p.Where[name]))
		}
	}
	section(w, about.String())

	var options strings.Builder
	for _, o := range x.Options {
		fmt.Fprintf(&options, "  %s (%s, default %s)", printable(o.Name), o.Type, formatValue(o.Default))
		if o.Usage != "" {
			fmt.Fprintf(&options, ": %s", printableLines(strings.TrimSpace(o.Usage), "    "))
		}
		options.WriteString("\n")
	}
	if options.Len() > 0 {
		section(w, "Options:\n"+options.String())
	}

	var reported []string
	for _, e := range x.Invalid {
		text := e.Code
		if e.Fixed != "" {
			text = strings.TrimRight(text, "\n") + "\nfixed to:\n  " + strings.ReplaceAll(strings.TrimRight(e.Fixed, "\n"), "\n", "\n  ")
		}
		reported = append(reported, text)
	}
	var examples strings.Builder
	for _, e := range []struct {
		label    string
		examples []string
	}{{"Reported", reported}, {"Not reported", x.Valid}} {
		if len(e.examples) == 0 {
			continue
		}
		fmt.Fprintf(&examples, "%s:\n", e.label)
		for i, s := range e.examples {
			// A blank line tells where an example of several lines ends.
			if i > 0 && (strings.Contains(strings.TrimRight(s, "\n"), "\n") || strings.Contains(strings.TrimRight(e.examples[i-1], "\n"), "\n")) {
				examples.WriteString("\n")
			}
			fmt.Fprintf(&examples, "  %s\n", printableLines(strings.TrimRight(s, "\n"), "  "))
		}
	}
	section(w, examples.String())

	var level strings.Builder
	if x.Recommended != nil {
		except := ""
		if x.NotInTests {
			except = ", but not in test files"
		}
		fmt.Fprintf(&level, "In golyze:recommended: %s%s\n", x.Recommended, except)
	}
	fmt.Fprintf(&level, "Level here: %s", x.Level)
	switch place := formatPlace(x.Place, rel); {
	case !x.Settable:
		level.WriteString(" (always on; golyze.yaml cannot set it)")
	case place != "":
		fmt.Fprintf(&level, " (%s)", place)
	}
	level.WriteString("\n")
	for _, o := range x.Overrides {
		globs := printable(strings.Join(o.Place.Overrides, ", "))
		o.Place.Overrides = nil
		fix := ""
		if o.FixSafe != x.FixSafe && o.Level > config.Shadow {
			fix = ", with its fix applied by golyze run " + fixFlag(o.FixSafe)
		}
		fmt.Fprintf(&level, "  %s in %s (%s)%s\n", o.Level, globs, formatPlace(o.Place, rel), fix)
	}
	if x.Style {
		level.WriteString("About style: golyze rule demote can lower it from error to warning\n")
	}
	if x.Premise != "" {
		fmt.Fprintf(&level, "Premise: %s\n", premiseText(x.Premised))
	}
	if x.DefinedIn != "" {
		fmt.Fprintf(&level, "Defined in: %s\n", rel(x.DefinedIn))
	}
	section(w, level.String())
}

// fixFlag is the first flag that applies a fix.
func fixFlag(safe bool) string {
	if safe {
		return "--fix"
	}
	return "--fix-suggestions"
}

// section writes lines after a blank line, unless there are none.
func section(w io.Writer, lines string) {
	if lines != "" {
		fmt.Fprintf(w, "\n%s", lines)
	}
}

// PrintError prints an error that ends golyze before Main has a command.
func PrintError(w io.Writer, err error) { printError(w, err) }

// printError prints an error of golyze. The text can hold names and values from
// the repository, which must not look like a line of golyze's own.
func printError(w io.Writer, err error) {
	fmt.Fprintln(w, "golyze:", printableLines(err.Error(), "  "))
}

// printableLines is printable for text of several lines, each but the first
// behind indent. Tabs stay, since Go code is indented with them.
func printableLines(s, indent string) string {
	lines := strings.Split(s, "\n")
	for i, line := range lines {
		parts := strings.Split(strings.TrimSuffix(line, "\r"), "\t")
		for j := range parts {
			parts[j] = printable(parts[j])
		}
		lines[i] = strings.Join(parts, "\t")
		if i > 0 && lines[i] != "" {
			lines[i] = indent + lines[i]
		}
	}
	return strings.Join(lines, "\n")
}
