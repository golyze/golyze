package cli

import (
	"cmp"
	"errors"
	"io"
	"path/filepath"
	"slices"
	"strings"

	"github.com/golyze/golyze/internal/baseline"
	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/engine"
	"github.com/golyze/golyze/internal/pattern"
)

// configBelow is a golyze.yaml below the current directory, whose rules a run
// from there applies to the files next to it and below.
type configBelow struct {
	dir string
	cfg *config.Config
	// patterns are the files of the pattern rules that it sees.
	patterns []string
	// err is why its rules are unknown.
	err error
}

// configsBelow lists the configurations below dir, without cfg, which is the one
// of dir. Those with rules next to them come first, so that a rule that others
// take through extends is named where it is.
func configsBelow(dir string, cfg *config.Config) []configBelow {
	lookup := config.Nearest(engine.Presets)
	var out []configBelow
	for _, path := range engine.ConfigsBelow(dir) {
		if path == cfg.Path {
			continue
		}
		b := configBelow{dir: filepath.Dir(path)}
		if b.cfg, b.err = lookup.File(path); b.err == nil {
			b.patterns, b.err = pattern.List(b.cfg.RuleDirs)
		}
		out = append(out, b)
	}
	owns := func(b configBelow) int {
		if b.cfg != nil && slices.Contains(b.cfg.RuleDirs, config.RuleDir(b.cfg.Path)) {
			return 0
		}
		return 1
	}
	slices.SortStableFunc(out, func(a, b configBelow) int { return cmp.Compare(owns(a), owns(b)) })
	return out
}

// noteRuleBelow says where golyze explain describes the rules with an ID that
// configurations below dir have, other than the one of cfg, whose file or Go
// module is home, or "" without one.
func noteRuleBelow(w io.Writer, dir string, cfg *config.Config, id, home string) {
	name, ok := strings.CutPrefix(id, "local/")
	if !ok {
		return
	}
	var dirs []string
	// Configurations can share a rule through extends. One that sees all that
	// another takes the rule from has the same rule.
	var known [][]string
	if home != "" {
		known = append(known, []string{home})
	}
	for _, b := range configsBelow(dir, cfg) {
		// golyze run stops on this one, and reports no rule.
		if b.err != nil {
			continue
		}
		homes := engine.GoModules(b.cfg.RuleDirs)
		if i := slices.IndexFunc(b.patterns, func(file string) bool { return filepath.Base(file) == name+".yaml" }); i >= 0 {
			homes = b.patterns[i : i+1]
		} else if !slices.Contains(b.cfg.IDs(), id) {
			// The names of Go rules are unknown until they are built. One that a
			// run reports is in the configuration.
			continue
		}
		same := func(others []string) bool {
			return !slices.ContainsFunc(others, func(h string) bool { return !slices.Contains(homes, h) })
		}
		if len(homes) == 0 || slices.ContainsFunc(known, same) {
			continue
		}
		known = append(known, homes)
		dirs = append(dirs, b.dir)
	}
	printBelow(w, "configurations below have their own rule with this ID:", dir, dirs, "golyze explain "+shellRuleID(id))
}

// noteUntestedBelow says where golyze rule test runs the pattern rules that
// configurations below dir see and that are in none of tested, which are the
// rule directories of cfg.
func noteUntestedBelow(w io.Writer, dir string, cfg *config.Config, tested []string) {
	var dirs []string
	known := map[string]bool{}
	for _, file := range pattern.Files(tested) {
		known[file] = true
	}
	for _, b := range configsBelow(dir, cfg) {
		untested := b.err != nil
		for _, file := range b.patterns {
			untested = untested || !known[file]
			known[file] = true
		}
		if untested {
			dirs = append(dirs, b.dir)
		}
	}
	printBelow(w, "rules of configurations below are not tested here:", dir, dirs, "golyze rule test")
}

// printBelow prints the command to run in each of dirs, seen from dir.
func printBelow(w io.Writer, what, dir string, dirs []string, command string) {
	if len(dirs) == 0 {
		return
	}
	for _, d := range dirs {
		what += "\n" + baseline.CommandAt(dir, d, command)
	}
	printError(w, errors.New(what))
}

// shellRuleID is a rule ID as an argument for a POSIX shell.
func shellRuleID(id string) string {
	if plainRuleID.MatchString(id) {
		return id
	}
	return baseline.ShellQuote(id)
}
