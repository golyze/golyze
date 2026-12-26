package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/golyze/golyze/internal/baseline"
	"github.com/golyze/golyze/internal/cache"
	"github.com/golyze/golyze/internal/changed"
	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/engine"
	"github.com/golyze/golyze/internal/escape"
	"github.com/golyze/golyze/internal/linters"
	"github.com/golyze/golyze/internal/report"
)

var baselineUpdateCommand = command{
	name:  "baseline update",
	usage: "golyze baseline update [--base=REV] [--config FILE]",
	about: "Make the record of existing violations match the code",
	setup: setupBaselineUpdate,
}

// setupBaselineUpdate is `golyze baseline update`: it records the violations that the
// change did not write, lowers the numbers of what the change touched, and refuses
// the violations in new code.
func setupBaselineUpdate(fs *flag.FlagSet) runFunc {
	cfgPath := fs.String("config", "", "use this configuration for every file, as golyze run does")
	since := newFlag{set: true, base: true}
	fs.Func("base", "compare with this `revision` instead of the merge base with the remote's default branch", func(s string) error {
		if since.rev = s; s == "" {
			return errors.New("it needs a revision")
		}
		return nil
	})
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
		if code, failed := lintWithGoRules(lookup, module, "baseline update", inv.line, inv.stderr); failed {
			return code
		}
		u := &recordUpdate{lookup: lookup, stderr: inv.stderr}
		// Read before the code is linted, so that a file that changes in the
		// meantime is noticed.
		if u.record, err = baseline.Load(module); err != nil {
			return fail(err)
		}
		o := engine.Options{Dir: module, Config: lookup.Every(), Configs: lookup, Warn: inv.stderr, CacheDir: cache.DefaultDir(), Fresh: true, Progress: true, Golyzes: &golyzes{stderr: inv.stderr}}
		if err := u.lint(o, since); err != nil {
			return fail(err)
		}
		if len(u.now.Errors) > 0 {
			for _, e := range u.now.Errors {
				printError(inv.stderr, e)
			}
			fmt.Fprintln(inv.stderr, "golyze: the record is as it was, because findings can be missing")
			return 2
		}
		i := slices.IndexFunc(u.now.ModuleDirs, func(d string) bool { return sameFile(d, module) })
		if i < 0 {
			return fail(fmt.Errorf("go did not list the module in %s", module))
		}
		u.module = u.now.ModuleDirs[i]
		u.numbers()
		if err := u.allowed(); err != nil {
			return fail(err)
		}
		update, err := u.record.With(u.want)
		if err != nil {
			return fail(err)
		}
		// An interrupt would leave half of it.
		interrupts := make(chan os.Signal, 1)
		signal.Notify(interrupts, os.Interrupt, syscall.SIGTERM)
		defer signal.Stop(interrupts)
		if err := update.Write(); err != nil {
			return fail(err)
		}
		return u.write(inv.stdout, relativeTo(dir))
	}
}

// recordUpdate finds the numbers that a record should have.
type recordUpdate struct {
	lookup *config.Lookup
	stderr io.Writer
	record *baseline.Record
	module string
	now    *engine.Result
	// change is what the change did, and nil without the code before it, of which
	// noBase then says why.
	change *comparison
	noBase error

	want    baseline.Counts
	refused []report.Issue
}

// lint lints the module and, if there is one, the state before the change.
func (u *recordUpdate) lint(o engine.Options, since newFlag) error {
	c, err := runChanged(o, since, false)
	if _, ok := errors.AsType[*changed.ReferenceError](err); ok && since.rev == "" {
		u.noBase = err
		o.Compare = true
		u.now, err = engine.Run(o)
		return err
	}
	if err != nil {
		return err
	}
	u.change, u.now = c, c.now
	for _, e := range c.before {
		fmt.Fprintf(u.stderr, "golyze: at %s: %s\n", c.reference.Name, printableLines(e, "  "))
	}
	return nil
}

// numbers finds what to record, and what not.
func (u *recordUpdate) numbers() {
	if u.change != nil {
		for _, is := range u.change.wrote {
			if module, _, ok := u.now.EntryOf(is); ok && module == u.module {
				u.refused = append(u.refused, is)
			}
		}
	}
	refused := (&engine.Result{Issues: u.refused, ModuleDirs: u.now.ModuleDirs}).Entries()[u.module]
	found, there := u.now.Entries()[u.module], u.now.StillThere()[u.module]
	u.want = maps.Clone(u.record.Violations)
	for e, n := range found {
		u.want[e] = max(u.want[e], n-refused[e])
	}
	totals, missing := there.Totals(), u.now.Missing(u.module)
	whole := u.change == nil || u.change.diff.Empty()
	unknown := map[string]bool{}
	for rule := range u.record.Violations.Totals() {
		unknown[rule] = totals[rule] == 0 && !u.exists(rule)
	}
	for e, n := range u.record.Violations {
		left := there[e] - refused[e]
		switch {
		case unknown[e.Rule]:
			delete(u.want, e)
		case left >= n, !whole && totals[e.Rule] > 0 && !u.change.edits.Touched(u.module, e), missing(e):
		case left == 0:
			delete(u.want, e)
		default:
			u.want[e] = left
		}
	}
	maps.DeleteFunc(u.want, func(_ baseline.Entry, n int) bool { return n == 0 })
}

// exists reports whether there is a rule, on or off. One of which golyze cannot tell
// exists.
func (u *recordUpdate) exists(rule string) bool {
	start, _ := u.lookup.In(u.module)
	_, unknown := errors.AsType[unknownRule](knownRule(configsOf(u.lookup, start, u.now), rule, u.now, u.stderr))
	return !unknown
}

// allowed returns an error when there is something to record of which golyze cannot
// tell whether the change wrote it.
func (u *recordUpdate) allowed() error {
	if u.noBase == nil {
		return nil
	}
	n := u.record.Above(u.want).Total()
	if n == 0 {
		return nil
	}
	are := "are"
	if n == 1 {
		are = "is"
	}
	return fmt.Errorf("%s %s not in the record, and golyze cannot tell whether a change wrote the code, so nothing was written: %w", count(n, "finding"), are, u.noBase)
}

// write prints what became of the record, and returns the exit code.
func (u *recordUpdate) write(w io.Writer, rel func(string) string) int {
	refused := slices.Clone(u.refused)
	for i := range refused {
		next := "fix the code, or add a //golyze:ignore comment with a reason"
		if report.AboutGolyze(refused[i].Linter, refused[i].Rule) && refused[i].Rule != linters.ForeignSuppression {
			next = "fix the code"
		}
		refused[i].Note = "not recorded, since this change wrote the code\nnext: " + next
	}
	report.WriteText(w, refused, rel)
	before, after := u.record.Violations.Totals(), u.want.Totals()
	more, fewer, moved := u.differences()
	rules := maps.Clone(before)
	maps.Copy(rules, after)
	for _, rule := range slices.Sorted(maps.Keys(rules)) {
		var parts []string
		if n := more[rule]; n > 0 {
			parts = append(parts, fmt.Sprintf("%d more", n))
		}
		if n := fewer[rule]; n > 0 {
			parts = append(parts, fmt.Sprintf("%d fewer", n))
		}
		if n := moved[rule]; n > 0 && len(parts) == 0 {
			parts = append(parts, fmt.Sprintf("%d moved", n))
		}
		if after[rule] == 0 {
			parts = []string{"no recorded violations left"}
		}
		if len(parts) > 0 {
			fmt.Fprintf(w, "%s: %s\n", escape.Text(rule), strings.Join(parts, ", "))
		}
	}
	code := unrecorded{u.now}.writeUnrecordable(u.stderr, rel)
	switch n := len(u.refused); {
	case n == 1:
		fmt.Fprintln(w, "golyze: fail: 1 finding was not recorded")
	case n > 1:
		fmt.Fprintf(w, "golyze: fail: %d findings were not recorded\n", n)
	case code != 0:
		fmt.Fprintln(w, "golyze: fail: errors in the code hide other findings")
	default:
		fmt.Fprintln(w, "golyze: pass: the record matches the code")
	}
	if len(u.refused) > 0 {
		return max(code, 1)
	}
	return code
}

// differences returns, by rule, how many violations the record has more and fewer
// than before, without those of declarations that were renamed or moved.
func (u *recordUpdate) differences() (more, fewer, moved map[string]int) {
	more, fewer, moved = map[string]int{}, map[string]int{}, map[string]int{}
	left := baseline.Counts{}
	for e, n := range u.record.Violations {
		if n > u.want[e] {
			left[e] = n - u.want[e]
		}
	}
	for e, n := range u.record.Above(u.want) {
		if u.change != nil {
			if old, ok := u.change.edits.MovedFrom(u.module, e); ok {
				same := min(n, left[old])
				moved[e.Rule] += same
				left[old] -= same
				n -= same
			}
		}
		more[e.Rule] += n
	}
	for e, n := range left {
		fewer[e.Rule] += n
	}
	return more, fewer, moved
}

// sameFile reports whether two names are of one file or directory.
func sameFile(a, b string) bool {
	x, err := os.Stat(a)
	if err != nil {
		return false
	}
	y, err := os.Stat(b)
	return err == nil && os.SameFile(x, y)
}

// writeFewer says how many recorded violations are gone from the declarations that
// the change edited, removed or moved. dir is where golyze runs.
func writeFewer(w io.Writer, dir string, fewer map[string]baseline.Fewer, edits *changed.Edits) {
	for _, module := range slices.Sorted(maps.Keys(fewer)) {
		n := 0
		for entry, less := range fewer[module] {
			if e, err := baseline.ParseEntry(entry); err == nil && edits.Touched(module, e) {
				n += less
			}
		}
		if n == 0 {
			continue
		}
		are := "are"
		if n == 1 {
			are = "is"
		}
		fmt.Fprintf(w, "%s %s gone; run: %s\n", count(n, "recorded finding"), are, baseline.CommandIn(dir, module, baseline.UpdateCommand))
	}
}

// coversRecord reports whether a run with these targets lints the whole module that
// dir is in, and that has a record.
func coversRecord(dir string, targets []string) bool {
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return false
	}
	module, err := baseline.ModuleRoot(real)
	if err != nil {
		return false
	}
	if _, err := os.Stat(baseline.Path(module)); err != nil {
		return false
	}
	if len(targets) == 0 {
		return module == real
	}
	return slices.ContainsFunc(targets, func(p string) bool {
		from, rest := splitPattern(real, p)
		return rest == "/..." && isBelow(from, module)
	})
}

// editsBefore finds what the change did to the declarations, which a run that
// compares knows. It is nil when git cannot tell.
func editsBefore(c *comparison, dir string) *changed.Edits {
	if c != nil {
		return c.edits
	}
	repo, ref, err := openForBase(dir, "")
	if err != nil {
		return nil
	}
	diff, err := repo.Diff(ref)
	if err != nil {
		return nil
	}
	edits, err := repo.Edits(ref, diff, func(_ string, data []byte) []byte { return data })
	if err != nil {
		return nil
	}
	return edits
}

// openForBase finds the code before the change for the record. A repository without a
// remote has no default branch that the change started from, so that is the last
// commit.
func openForBase(dir, rev string) (*changed.Repo, changed.Reference, error) {
	repo, err := changed.OpenForBase(dir)
	if err != nil {
		return nil, changed.Reference{}, err
	}
	ref, err := repo.Reference(rev)
	if errors.Is(err, changed.ErrNoRemote) && repo.IsRevision("HEAD") {
		ref, err = repo.Reference("HEAD")
	}
	return repo, ref, err
}
