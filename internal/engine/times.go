package engine

import (
	"cmp"
	"fmt"
	"io"
	"maps"
	"slices"
	"time"

	"golang.org/x/tools/go/analysis"

	"github.com/golyze/golyze/internal/driver"
	"github.com/golyze/golyze/internal/linters"
	"github.com/golyze/golyze/internal/load"
)

// Times is what the rules of a run cost, with Options.Timing or, of a run that takes
// long, Options.Progress.
type Times struct {
	timer driver.Timer
	// checks are the rules that the run has on.
	checks []*linters.Check
	// timed are the packages that were linted, and all those of the run.
	timed, all map[string]bool
	others     []*TimeTable // of the other golyzes
	// loaded is how long the run took until it began to lint, and took is all of it.
	loaded, took time.Duration
}

// TimeTable is what the rules cost, which the parts of a run send.
type TimeTable struct {
	Timed   []string // import paths
	Rules   map[string]Cost
	Linters map[string]Cost
	Shared  map[string]SharedCost
}

// Cost is summed over packages.
type Cost struct {
	CPU, Elapsed time.Duration
	// Saved is the CPU time of what only this rule, or this linter, needs.
	Saved time.Duration
}

// SharedCost is what an analyzer costs that is no rule itself, or what rules
// do together.
type SharedCost struct {
	CPU, Elapsed time.Duration
	Rules        []string // that need it
}

// rulesOf returns the rules among checks that run a, the built-in ones first.
func rulesOf(checks []*linters.Check, a *analysis.Analyzer) []*linters.Check {
	return slices.DeleteFunc(linters.ChecksOf(a), func(c *linters.Check) bool { return !slices.Contains(checks, c) })
}

// timePackage is the name a package is counted by, once with its tests.
func timePackage(p *load.Package) string { return cmp.Or(p.ForTest, p.PkgPath) }

// Table returns the times, given the CPU profile of this process during the
// run, which has what the rules did in goroutines of their own. Without one, that is
// missing.
func (t *Times) Table(profile []byte) (*TimeTable, error) {
	if len(profile) > 0 {
		if err := t.timer.AddProfile(profile); err != nil {
			return nil, fmt.Errorf("reading the CPU profile: %w", err)
		}
	}
	table := &TimeTable{Timed: slices.Sorted(maps.Keys(t.timed)), Rules: map[string]Cost{}, Linters: map[string]Cost{}, Shared: map[string]SharedCost{}}
	add := func(to map[string]Cost, name string, c Cost) {
		was := to[name]
		to[name] = Cost{was.CPU + c.CPU, was.Elapsed + c.Elapsed, was.Saved + c.Saved}
	}
	for _, w := range t.timer.Works() {
		rules, of := map[string]bool{}, map[string]bool{}
		for _, a := range w.For {
			for _, c := range rulesOf(t.checks, a) {
				rules[c.ID()], of[c.Linter.Name] = true, true
			}
		}
		if own := rulesOf(t.checks, w.Analyzer); len(own) > 0 {
			c := own[0]
			add(table.Rules, c.ID(), Cost{CPU: w.CPU, Elapsed: w.Elapsed})
			add(table.Linters, c.Linter.Name, Cost{CPU: w.CPU, Elapsed: w.Elapsed})
		} else {
			table.addShared(w.Name, SharedCost{w.CPU, w.Elapsed, slices.Sorted(maps.Keys(rules))})
		}
		for name := range rules {
			if len(rules) == 1 {
				add(table.Rules, name, Cost{Saved: w.CPU})
			}
		}
		for name := range of {
			if len(of) == 1 {
				add(table.Linters, name, Cost{Saved: w.CPU})
			}
		}
	}
	// Each golyze does the shared work itself, so what a rule saves in one
	// does not depend on the others.
	for _, o := range t.others {
		table.Timed = append(table.Timed, o.Timed...)
		for name, c := range o.Rules {
			add(table.Rules, name, c)
		}
		for name, c := range o.Linters {
			add(table.Linters, name, c)
		}
		for name, c := range o.Shared {
			table.addShared(name, c)
		}
	}
	slices.Sort(table.Timed)
	table.Timed = slices.Compact(table.Timed)
	return table, nil
}

func (t *TimeTable) addShared(name string, c SharedCost) {
	was := t.Shared[name]
	rules := slices.Concat(was.Rules, c.Rules)
	slices.Sort(rules)
	t.Shared[name] = SharedCost{was.CPU + c.CPU, was.Elapsed + c.Elapsed, slices.Compact(rules)}
}

// timeRows is how many rows a table has when not all are asked for, and
// waitRows how many of them are there for their elapsed time.
const timeRows, waitRows = 10, 2

// Write prints the times for a person. profile is that of Table. Without
// every, a table has only the rows that cost the most. A nil t has no times.
func (t *Times) Write(w io.Writer, profile []byte, every bool) error {
	table := &TimeTable{}
	if t != nil {
		var err error
		if table, err = t.Table(profile); err != nil {
			return err
		}
	}
	if len(table.Rules)+len(table.Shared) == 0 {
		if len(table.Timed) > 0 {
			_, err := fmt.Fprintln(w, "\nno times: no rule is on for the packages")
			return err
		}
		_, err := fmt.Fprintln(w, "\nno times: this run analyzed no package. Results in the cache are not analyzed again; --no-cache analyzes every package")
		return err
	}
	p := &timePrinter{w: w, every: every}
	p.printf("\ntimes for %d of %d packages", len(table.Timed), len(t.all))
	if len(table.Timed) < len(t.all) {
		p.printf("; the results of the others are in the cache, and --no-cache analyzes them too")
	}
	p.printf("\n")
	for _, by := range []struct {
		title string
		rows  map[string]Cost
	}{{"rule", table.Rules}, {"linter", table.Linters}} {
		rows := make([]timeRow, 0, len(by.rows))
		for name, c := range by.rows {
			rows = append(rows, timeRow{name, c.CPU, c.Elapsed, millis(c.Saved)})
		}
		p.table(by.title, "saved if off", rows)
	}
	var rows []timeRow
	for name, c := range table.Shared {
		if len(c.Rules) > 1 {
			rows = append(rows, timeRow{name, c.CPU, c.Elapsed, fmt.Sprint(len(c.Rules))})
		}
	}
	p.table("shared by several rules", "rules", rows)
	return p.err
}

type timeRow struct {
	name         string
	cpu, elapsed time.Duration
	last         string
}

type timePrinter struct {
	w     io.Writer
	every bool
	err   error
}

func (p *timePrinter) printf(format string, args ...any) {
	if p.err == nil {
		_, p.err = fmt.Fprintf(p.w, format, args...)
	}
}

func (p *timePrinter) table(title, last string, rows []timeRow) {
	if len(rows) == 0 {
		return
	}
	shown, rest := rows, []timeRow(nil)
	if !p.every {
		shown, rest = costliest(rows)
	}
	slices.SortFunc(shown, func(a, b timeRow) int {
		return cmp.Or(cmp.Compare(b.cpu, a.cpu), cmp.Compare(b.elapsed, a.elapsed), cmp.Compare(a.name, b.name))
	})
	if len(rest) > 0 {
		sum := timeRow{name: fmt.Sprintf("%d more (-v lists them)", len(rest))}
		for _, r := range rest {
			sum.cpu, sum.elapsed = sum.cpu+r.cpu, sum.elapsed+r.elapsed
		}
		shown = append(shown, sum)
	}
	width := len(title)
	for _, r := range shown {
		width = max(width, len(r.name))
	}
	p.printf("\n%-*s  %9s  %9s  %12s\n", width, title, "cpu", "elapsed", last)
	for _, r := range shown {
		p.printf("%-*s  %9s  %9s  %12s\n", width, r.name, millis(r.cpu), millis(r.elapsed), r.last)
	}
}

// costliest splits off the rows with the most CPU time, and a few with the
// most elapsed time, since a rule that waits has no CPU time to be found by.
func costliest(rows []timeRow) (top, rest []timeRow) {
	by := func(d func(timeRow) time.Duration) []timeRow {
		return slices.SortedFunc(slices.Values(rows), func(a, b timeRow) int {
			return cmp.Or(cmp.Compare(d(b), d(a)), cmp.Compare(a.name, b.name))
		})
	}
	taken := map[string]bool{}
	take := func(rows []timeRow, until int) {
		for _, r := range rows {
			if len(top) < until && !taken[r.name] {
				taken[r.name] = true
				top = append(top, r)
			}
		}
	}
	take(by(func(r timeRow) time.Duration { return r.cpu }), timeRows-waitRows)
	take(by(func(r timeRow) time.Duration { return r.elapsed }), timeRows)
	return top, slices.DeleteFunc(slices.Clone(rows), func(r timeRow) bool { return taken[r.name] })
}

func millis(d time.Duration) string {
	if d < 10*time.Millisecond {
		return fmt.Sprintf("%.1fms", ms(d))
	}
	return fmt.Sprintf("%.0fms", ms(d))
}
