package cli

import (
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"syscall"

	"github.com/golyze/golyze/internal/baseline"
	"github.com/golyze/golyze/internal/cache"
	"github.com/golyze/golyze/internal/engine"
)

var baselineCompactCommand = command{
	name:  "baseline compact",
	usage: "golyze baseline compact [--config FILE]",
	about: "Lower the recorded numbers to what is left in the code",
	setup: setupBaselineCompact,
}

// setupBaselineCompact is `golyze baseline compact`: it lowers the numbers in
// the baseline to those in the code, and folds the approval files into one
// snapshot for each package.
func setupBaselineCompact(fs *flag.FlagSet) runFunc {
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
		module, err := baseline.ModuleRoot(dir)
		if err != nil {
			return fail(err)
		}
		lookup, err := configs(*cfgPath)
		if err != nil {
			return fail(err)
		}
		if code, failed := lintWithGoRules(lookup, module, "baseline compact", inv.line, inv.stderr); failed {
			return code
		}
		// Read before the code is linted, so that an approval that comes with new
		// code in the meantime is not folded in.
		record, err := baseline.Load(module)
		if err != nil {
			return fail(err)
		}
		if len(record.Files) == 0 {
			fmt.Fprintln(inv.stdout, "nothing to compact: there is no baseline")
			return 0
		}
		// From the module's root, whatever directory this is.
		o := engine.Options{Dir: dir, Patterns: []string{below(dir, module)}, Config: lookup.Every(), Configs: lookup, Warn: inv.stderr, CacheDir: cache.DefaultDir(), HonorForeign: honorForeign, Compare: true, Fresh: true, Golyzes: &golyzes{stderr: inv.stderr}}
		res, err := engine.Run(o)
		if err != nil {
			return fail(err)
		}
		if len(res.Errors) > 0 {
			for _, e := range res.Errors {
				printError(inv.stderr, e)
			}
			fmt.Fprintln(inv.stderr, "golyze: the baseline is as it was, because findings can be missing")
			return 2
		}
		// go can spell the directory without its symbolic links.
		i := slices.IndexFunc(res.ModuleDirs, func(d string) bool { return sameFile(d, module) })
		if i < 0 {
			return fail(fmt.Errorf("go did not list the module in %s", module))
		}
		c, err := res.Compact(o, res.ModuleDirs[i], record)
		if err != nil {
			return fail(err)
		}
		if c.Changes() {
			// An interrupt would leave half of it.
			interrupts := make(chan os.Signal, 1)
			signal.Notify(interrupts, os.Interrupt, syscall.SIGTERM)
			defer signal.Stop(interrupts)
			if err := c.Write(); err != nil {
				return fail(err)
			}
			fmt.Fprintf(inv.stdout, "folded in %s; the baseline has %s, %d fewer than before", count(c.Folded, "approval file"), count(c.After.Violations, "finding"), c.Before.Violations-c.After.Violations)
			if c.Before.Suppressions > 0 {
				fmt.Fprintf(inv.stdout, ", and %s, %d fewer", count(c.After.Suppressions, "suppression"), c.Before.Suppressions-c.After.Suppressions)
			}
			fmt.Fprintln(inv.stdout)
		} else {
			fmt.Fprintf(inv.stdout, "nothing to compact: the baseline has %s\n", allOf(c.After, c.Before))
		}
		if c.Configured {
			fmt.Fprintln(inv.stdout, "updated the summary of the configurations")
		}
		for _, w := range c.Weaker {
			fmt.Fprintf(inv.stdout, "kept what the summary has for %s: the change is not approved\n", w.Entry)
		}
		for _, in := range c.RulesIn {
			fmt.Fprintf(inv.stdout, "updated the summary of the rules in %s\n", relativeTo(dir)(filepath.Join(in, ".golyze")))
		}
		for _, p := range c.Rules {
			fmt.Fprintf(inv.stdout, "kept what the summary has for %s: the change is not approved\n", p.Key)
		}
		if c.Unseen != (baseline.Total{}) {
			fmt.Fprintf(inv.stdout, "kept %s that this run could not check: the rule is off or not needed, the package or one that it imports does not type-check, or the file is ignored or not in this build\n", countOf(c.Unseen))
		}
		return 0
	}
}

// allOf writes both numbers when the baseline had suppressions, also a zero.
func allOf(n, before baseline.Total) string {
	if before.Suppressions == 0 {
		return count(n.Violations, "finding")
	}
	return count(n.Violations, "finding") + " and " + count(n.Suppressions, "suppression")
}

func sameFile(a, b string) bool {
	x, err := os.Stat(a)
	if err != nil {
		return false
	}
	y, err := os.Stat(b)
	return err == nil && os.SameFile(x, y)
}
