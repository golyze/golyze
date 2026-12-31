package cli

import (
	"flag"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"

	"github.com/golyze/golyze/internal/engine"
	"github.com/golyze/golyze/internal/escape"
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
		lookup, err := configs(*cfgPath)
		if err != nil {
			return fail(err)
		}
		cfg, err := lookup.In(dir)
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
		writeMisnamed(stderr, lookup, []string{dir}, relativeTo(dir))
		x, err := engine.Explain(dir, cfg, inv.args[0])
		if err != nil {
			code := fail(err)
			if *cfgPath == "" {
				noteRuleBelow(stderr, dir, cfg, inv.args[0], "")
			}
			return code
		}
		printExplanation(stdout, x, shownFrom(dir))
		if *cfgPath == "" {
			noteRuleBelow(stderr, dir, cfg, inv.args[0], x.DefinedIn)
		}
		return 0
	}
}

func printExplanation(w io.Writer, x *engine.Explanation, rel func(string) string) {
	if x.Rules != nil {
		for _, r := range x.Rules {
			fmt.Fprintf(w, "%s%s\t%s\n", escape.Text(r.ID), presetMark(r.Recommended, r.Modern), escape.Text(r.Doc))
		}
		return
	}
	fmt.Fprint(w, escape.Text(x.ID))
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

	if e := x.Example; e != nil {
		section(w, e.Why+"\n")
		section(w, "Reported:\n"+indented(e.Bad))
		section(w, "Not reported:\n"+indented(e.Good))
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
	section(w, about.String())

	var options strings.Builder
	for _, o := range x.Options {
		fmt.Fprintf(&options, "  %s (%s, default %s)", escape.Text(o.Name), o.Type, formatValue(o.Default))
		if o.Usage != "" {
			fmt.Fprintf(&options, ": %s", printableLines(strings.TrimSpace(o.Usage), "    "))
		}
		options.WriteString("\n")
	}
	if options.Len() > 0 {
		section(w, "Options:\n"+options.String())
	}

	var level strings.Builder
	if x.Recommended != nil {
		except := ""
		if x.NotInTests {
			except = ", but not in test files"
		}
		fmt.Fprintf(&level, "In golyze:recommended: %s%s\n", x.Recommended, except)
		if x.Modern {
			level.WriteString("In golyze:modern: error\n")
		}
	}
	fmt.Fprintf(&level, "Level here: %s", x.Level)
	switch place := formatPlace(x.Place, rel); {
	case !x.Settable:
		level.WriteString(" (always on; .golyze.yaml cannot set it)")
	case place != "":
		fmt.Fprintf(&level, " (%s)", place)
	}
	level.WriteString("\n")
	for _, o := range x.Overrides {
		globs := escape.Text(strings.Join(o.Place.Overrides, ", "))
		o.Place.Overrides = nil
		fmt.Fprintf(&level, "  %s in %s (%s)\n", o.Level, globs, formatPlace(o.Place, rel))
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
	if at := opensAt(x.Opens, rel); at != "" {
		fmt.Fprintf(&level, "In a go.vet file: go test fails a package when the rule opens a file or reads the environment by itself, as it can here: %s\n", at)
	}
	section(w, level.String())
}

// indented is code of an example of golyze's own.
func indented(code string) string {
	return regexp.MustCompile(`(?m)^(.)`).ReplaceAllString(code, "    $1")
}

// opensAt names the first of the places where a rule opens files, or "".
func opensAt(places []string, rel func(string) string) string {
	if len(places) == 0 {
		return ""
	}
	file, use := places[0], ""
	if i := strings.LastIndex(file, ": "); i >= 0 {
		file, use = file[:i], file[i:]
	}
	at := rel(file) + escape.Text(use)
	if n := len(places) - 1; n > 0 {
		at += fmt.Sprintf(", and %d more", n)
	}
	return at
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

// printableLines is escape.Text for text of several lines, each but the first
// behind indent. Tabs stay, since Go code is indented with them.
func printableLines(s, indent string) string {
	lines := strings.Split(s, "\n")
	for i, line := range lines {
		parts := strings.Split(strings.TrimSuffix(line, "\r"), "\t")
		for j := range parts {
			parts[j] = escape.Text(parts[j])
		}
		lines[i] = strings.Join(parts, "\t")
		if i > 0 && lines[i] != "" {
			lines[i] = indent + lines[i]
		}
	}
	return strings.Join(lines, "\n")
}
