package cli

import (
	"flag"
	"fmt"
	"os"

	"github.com/golyze/golyze/internal/pattern"
)

var ruleTestCommand = command{
	name:    "rule test",
	usage:   "golyze rule test [rule.yaml...]",
	maxArgs: anyArgs,
	setup:   func(*flag.FlagSet) runFunc { return ruleTest },
}

// ruleTest runs the examples of the given rules, or of every rule visible
// from the configuration.
func ruleTest(inv invocation) int {
	args, stdout, stderr := inv.args, inv.stdout, inv.stderr
	var rs []*pattern.Rule
	if len(args) > 0 {
		for _, f := range args {
			r, err := pattern.LoadFile(f)
			if err != nil {
				printError(stderr, err)
				return 2
			}
			rs = append(rs, r)
		}
	} else {
		dir, _ := os.Getwd()
		cfg, err := loadConfig("", dir)
		if err != nil {
			printError(stderr, err)
			return 2
		}
		if rs, err = pattern.Load(visibleRuleDirs(cfg, dir)); err != nil {
			printError(stderr, err)
			return 2
		}
	}
	if len(rs) == 0 {
		fmt.Fprintln(stderr, "golyze: no rules to test")
		return 2
	}
	failed := 0
	tester := pattern.NewTester()
	for _, r := range rs {
		errs := tester.Test(r)
		for _, err := range errs {
			fmt.Fprintln(stdout, "FAIL", printableLines(err.Error(), "  "))
		}
		if len(errs) > 0 {
			failed++
			continue
		}
		fmt.Fprintf(stdout, "ok   local/%s (%d invalid, %d valid)\n", printable(r.Name), len(r.Invalid), len(r.Valid))
	}
	if failed > 0 {
		return 1
	}
	return 0
}
