package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"gopkg.in/yaml.v3"

	"github.com/golyze/golyze/internal/engine"
)

var configShowCommand = command{
	name:    "config show",
	usage:   "golyze config show [--config FILE] <file.go>",
	minArgs: 1,
	maxArgs: 1,
	setup:   setupConfigShow,
}

func setupConfigShow(flags *flag.FlagSet) runFunc {
	cfgPath := flags.String("config", "", "use this configuration, as golyze run does")
	return func(inv invocation) int {
		stdout, stderr := inv.stdout, inv.stderr
		dir, err := os.Getwd()
		if err != nil {
			fmt.Fprintln(stderr, "golyze:", err)
			return 3
		}
		file := inv.args[0]
		if !filepath.IsAbs(file) {
			file = filepath.Join(dir, file)
		}
		switch info, err := os.Stat(file); {
		case errors.Is(err, fs.ErrNotExist):
			fmt.Fprintf(stderr, "golyze: %s: no such file\n", inv.args[0])
			return 2
		case err != nil:
			fmt.Fprintln(stderr, "golyze:", err)
			return 2
		case info.IsDir():
			fmt.Fprintf(stderr, "golyze: %s is a directory; config show takes a file\n", inv.args[0])
			return 2
		}
		cfg, err := fileConfig(*cfgPath, file)
		if err != nil {
			fmt.Fprintln(stderr, "golyze:", err)
			return 2
		}
		// Only that golyze knows the Go rules' options and their defaults.
		if code, failed := runWithGoRules(cfg, "config show", inv.line, stderr); failed {
			return code
		}
		shown, err := engine.Show(dir, cfg, file)
		var ce *engine.ConfigError
		switch {
		case errors.As(err, &ce):
			fmt.Fprintln(stderr, "golyze:", err)
			return 2
		case err != nil:
			fmt.Fprintln(stderr, "golyze:", err)
			return 3
		}
		printShown(stdout, shown, cfg.Path, func(p string) string {
			if r, err := filepath.Rel(dir, p); err == nil {
				return printable(filepath.ToSlash(r))
			}
			return printable(p)
		})
		return 0
	}
}

// printShown prints the configuration in effect for a file; path is the
// configuration file read, "" for the built-in default.
func printShown(w io.Writer, s *engine.Shown, path string, rel func(string) string) {
	if path == "" {
		fmt.Fprintln(w, "configuration: golyze:recommended without the rules that need a baseline (there is no golyze.yaml)")
	} else {
		fmt.Fprintln(w, "configuration:", rel(path))
	}
	fmt.Fprintln(w)
	if s.NotLinted != "" {
		fmt.Fprintln(w, "not linted:", printable(s.NotLinted))
		return
	}
	if s.Note != "" {
		fmt.Fprintf(w, "note: %s\n\n", printable(s.Note))
	}
	width := 0
	for _, r := range s.Rules {
		width = max(width, len(r.ID))
	}
	for _, r := range s.Rules {
		place := formatPlace(r.Place, rel)
		if place == "" {
			place = "always on"
		}
		fmt.Fprintf(w, "%-*s  %-6s  %s\n", width, printable(r.ID), r.Level, place)
		for _, o := range r.Options {
			fmt.Fprintf(w, "    %s: %s", printable(o.Name), formatValue(o.Value))
			// The option can come from another entry than the level.
			if o.Place.Source != r.Place.Source || o.Place.Line != r.Place.Line {
				fmt.Fprintf(w, "  %s", formatPlace(o.Place, rel))
			}
			fmt.Fprintln(w)
		}
		if r.Fix != "" {
			fmt.Fprintf(w, "    fix: %s\n", r.Fix)
		}
		if r.Premise != "" {
			fmt.Fprintf(w, "    premise: %s", printable(r.Premise))
			if r.Unmet != nil {
				fmt.Fprintf(w, "  (does not hold: go.mod %s)", found(r.Unmet.Found, r.Unmet.Module))
			}
			fmt.Fprintln(w)
		}
		if r.DefinedIn != "" {
			fmt.Fprintf(w, "    defined in %s\n", rel(r.DefinedIn))
		}
		if r.Unchecked {
			fmt.Fprintln(w, "    name not checked: Go rules are built only when one is enabled")
		}
	}
}

// formatPlace writes a place as file:line, or the name of a preset.
func formatPlace(p engine.Place, rel func(string) string) string {
	// Not by the line: a file of the repository must be quoted even when its
	// line is unknown.
	if p.Source == "" || strings.HasPrefix(p.Source, "golyze:") {
		return printable(p.Source)
	}
	out := rel(p.Source)
	if p.Line > 0 {
		out += fmt.Sprintf(":%d", p.Line)
	}
	var how []string
	if p.Extended {
		how = append(how, "extends")
	}
	if len(p.Overrides) > 0 {
		how = append(how, "overrides: "+printable(strings.Join(p.Overrides, ", ")))
	}
	if len(how) > 0 {
		out += " (" + strings.Join(how, ", ") + ")"
	}
	return out
}

// printable quotes text from the configuration that could forge a line of
// the output or drive the terminal.
func printable(s string) string {
	if !utf8.ValidString(s) {
		return strconv.Quote(s)
	}
	if strings.ContainsFunc(s, func(r rune) bool { return !unicode.IsPrint(r) }) {
		return strconv.Quote(s)
	}
	return s
}

// formatValue writes an option's value on one line, as YAML.
func formatValue(v any) string {
	var n yaml.Node
	if err := n.Encode(v); err != nil {
		return fmt.Sprint(v)
	}
	flow(&n)
	b, err := yaml.Marshal(&n)
	if err != nil {
		return fmt.Sprint(v)
	}
	// YAML leaves characters such as the bidirectional controls as they are.
	return printable(strings.TrimSuffix(string(b), "\n"))
}

// flow puts every collection and multi-line string of n on one line.
func flow(n *yaml.Node) {
	switch {
	case n.Kind == yaml.MappingNode || n.Kind == yaml.SequenceNode:
		n.Style = yaml.FlowStyle
	case n.Kind == yaml.ScalarNode && strings.Contains(n.Value, "\n"):
		n.Style = yaml.DoubleQuotedStyle
	}
	for _, c := range n.Content {
		flow(c)
	}
}
