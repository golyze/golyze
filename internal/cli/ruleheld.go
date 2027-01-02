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

	"github.com/golyze/golyze/internal/baseline"
	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/engine"
	"github.com/golyze/golyze/internal/escape"
	"github.com/golyze/golyze/internal/load"
	"github.com/golyze/golyze/internal/pathname"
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
		root, err := moduleFor(dir, "rule", "held")
		if err != nil {
			return fail(err)
		}
		rule := inv.args[0]
		j, code, done := judge(inv, "rule held", *cfgPath, dir, root, rule)
		if done {
			return code
		}
		j.sayUnshown(inv.stderr)
		held, others, err := j.res.HeldBack(j.lookup, rule)
		if err != nil {
			return fail(err)
		}
		options, err := j.res.OptionsSet(j.lookup, rule)
		if err != nil {
			return fail(err)
		}
		writeHeld(inv.stdout, rule, held, others, options, engine.OpensFiles(rule), relativeTo(dir))
		elsewhere, err := j.notRun(shownFrom(dir))
		if err != nil {
			return fail(err)
		}
		nested, err := j.nested(dir)
		if err != nil {
			return fail(err)
		}
		elsewhere = append(elsewhere, nested...)
		for _, line := range elsewhere {
			fmt.Fprintln(inv.stdout, line)
		}
		return 0
	}
}

// notRun says where in the module no golyze run runs the rule, so that its findings
// there are not known.
func (j *judging) notRun(rel func(string) string) ([]string, error) {
	var out []string
	for _, n := range j.res.NotNeeded {
		if n.Rule == j.rule && pathname.Same(filepath.Dir(n.GoMod), j.root) {
			out = append(out, fmt.Sprintf("not run in this module: it applies to %s, and %s %s", escape.Text(n.Premise), rel(n.GoMod), found(n.Found, n.Module)))
		}
	}
	if len(out) > 0 {
		return out, nil
	}
	without := map[string][]string{} // directories by their configuration
	for module, dirs := range j.res.Packages {
		if !pathname.Same(module, j.root) {
			continue
		}
		for _, dir := range dirs {
			c, err := j.lookup.In(dir)
			if err != nil {
				return nil, err
			}
			_, has := c.Rules[j.rule]
			if !has && !slices.ContainsFunc(c.Overrides, func(o config.Override) bool { _, ok := o.Rules[j.rule]; return ok }) {
				without[c.Path] = append(without[c.Path], dir)
			}
		}
	}
	for _, path := range slices.Sorted(maps.Keys(without)) {
		why := "no .golyze.yaml applies there"
		if path != "" {
			why = rel(path) + " does not have it"
		}
		out = append(out, fmt.Sprintf("not run in %s: %s", some(without[path], "directory", "directories", rel), why))
	}
	var excluded []string
	for _, f := range j.res.Excluded {
		if c, err := j.lookup.In(filepath.Dir(f)); err != nil {
			return nil, err
		} else if load.ModuleRoot(filepath.Dir(f)) == load.ModuleRoot(j.root) && !c.Ignored(f) {
			excluded = append(excluded, f)
		}
	}
	if len(excluded) > 0 {
		slices.Sort(excluded)
		out = append(out, fmt.Sprintf("not run in %s: the build leaves it out; set GOFLAGS=-tags=... or GOOS=... to look there", some(excluded, "file", "files", rel)))
	}
	return out, nil
}

// nested names the modules below this one where the rule is on, for a command in dir.
// No run or go.vet file here reaches their code.
func (j *judging) nested(dir string) ([]string, error) {
	var in []string
	for _, module := range engine.OtherModules(j.root) {
		c, err := j.lookup.In(module)
		if err != nil {
			return nil, err
		}
		on := func(rules map[string]config.Rule) bool { return rules[j.rule].Level != config.Off }
		if on(c.Rules) || slices.ContainsFunc(c.Overrides, func(o config.Override) bool { return on(o.Rules) }) {
			in = append(in, module)
		}
	}
	if len(in) == 0 {
		return nil, nil
	}
	what, command := "another module", baseline.CommandAt(dir, in[0], escape.NewCommand("golyze", "rule", "held", j.rule)).String()
	if len(in) > 1 {
		what, command = "other modules", command+" and the same in each of the others"
	}
	return []string{fmt.Sprintf("not run in %s: %s where the rule is on; run: %s", some(in, "module", "modules", shownFrom(dir)), what, command)}, nil
}

// some names up to three paths, and the number of the rest.
func some(paths []string, one, more string, rel func(string) string) string {
	var out []string
	for _, p := range paths[:min(len(paths), 3)] {
		out = append(out, rel(p))
	}
	names := strings.Join(out, ", ")
	switch n := len(paths) - len(out); n {
	case 0:
		return names
	case 1:
		return names + " and 1 other " + one
	default:
		return fmt.Sprintf("%s and %d other %s", names, n, more)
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
		fmt.Fprintf(w, "can open files or read the environment by itself, which may keep it out of a go.vet file: %s\n", at)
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
