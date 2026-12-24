package cli

import (
	"cmp"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"strings"

	"github.com/golyze/golyze/internal/baseline"
	"github.com/golyze/golyze/internal/cache"
	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/engine"
	"github.com/golyze/golyze/internal/linters"
	"github.com/golyze/golyze/internal/report"
)

var baselineRecordCommand = command{
	name:    "baseline record",
	usage:   "golyze baseline record [--rules <rules>] [--config FILE] [packages or files]",
	maxArgs: anyArgs,
	setup:   setupBaselineRecord,
}

// setupBaselineRecord is `golyze baseline record`: it allows, in one new file
// for each module, the findings that golyze run would report.
func setupBaselineRecord(fs *flag.FlagSet) runFunc {
	cfgPath := fs.String("config", "", "use this configuration for every file, as golyze run does")
	var only []string
	fs.Func("rules", "record only these `rules`, separated by commas", func(s string) error {
		for id := range strings.SplitSeq(s, ",") {
			if id = strings.TrimSpace(id); !strings.Contains(id, "/") {
				return fmt.Errorf("%q is no rule ID", id)
			}
			only = append(only, id)
		}
		return nil
	})
	return func(inv invocation) int {
		stdout, stderr := inv.stdout, inv.stderr
		fail := func(code int, err error) int {
			printError(stderr, err)
			return code
		}
		dir, err := os.Getwd()
		if err != nil {
			return fail(3, err)
		}
		lookup, err := configs(*cfgPath)
		if err != nil {
			return fail(2, err)
		}
		// As for golyze run, the engine reports one that cannot be read.
		cfg, _ := lookup.In(dir)
		if code, failed := lintWithGoRules(lookup, engine.FirstDir(dir, inv.args), "baseline record", inv.line, stderr); failed {
			return code
		}
		o := engine.Options{Dir: dir, Patterns: inv.args, Config: lookup.Every(), Configs: lookup, Warn: stderr}
		found, err := findUnrecorded(o, stderr)
		if err != nil {
			return fail(exitCodeOf(err), err)
		}
		for _, id := range only {
			err := knownRule(configsOf(lookup, cfg, found.Result), id, found.Result, stderr)
			if err != nil {
				return fail(exitCodeOf(err), err)
			}
		}
		above, err := found.above(recordOnly(only))
		if err != nil {
			return fail(2, err)
		}
		var weaker map[string]acceptedConfigs
		var changed map[string]acceptedRules
		if slices.Contains(only, linters.WeakenedConfig) {
			if weaker, err = found.configsToRecord(o); err != nil {
				return fail(2, err)
			}
			if changed, err = found.rulesToRecord(o); err != nil {
				return fail(2, err)
			}
		}
		files, err := approve(above, weaker, changed)
		for _, f := range files {
			fmt.Fprintf(stdout, "recorded %s in %s\n", f, relativeTo(dir)(f.path))
		}
		if err != nil {
			return fail(3, err)
		}
		if len(files) == 0 {
			what := []string{"no finding at the error or warning level"}
			if slices.Contains(only, linters.NewSuppression) {
				what = append(what, "no suppression")
			}
			if slices.Contains(only, linters.WeakenedConfig) {
				what = append(what, "no weaker configuration", "no change to a rule")
			}
			fmt.Fprintf(stdout, "nothing to record: %s is outside the baseline\n", strings.Join(what, " and "))
		}
		if err := found.writeLeftOut(stdout, only); err != nil {
			return fail(2, err)
		}
		return found.writeUnrecordable(stderr, relativeTo(dir))
	}
}

// exitCodeOf is the exit code for an error of engine.Run.
func exitCodeOf(err error) int {
	var ce *engine.ConfigError
	var ue *engine.UsageError
	if errors.As(err, &ce) || errors.As(err, &ue) {
		return 2
	}
	return 3
}

// unrecorded is a run whose findings can go into the baseline.
type unrecorded struct{ *engine.Result }

func findUnrecorded(o engine.Options, stderr io.Writer) (unrecorded, error) {
	o.CacheDir, o.HonorForeign, o.Compare, o.Golyzes = cache.DefaultDir(), honorForeign, true, &golyzes{stderr: stderr}
	res, err := engine.Run(o)
	return unrecorded{res}, err
}

// writeLeftOut says how many suppressions a person who records these rules, or
// all when only is nil, may take for recorded.
func (u unrecorded) writeLeftOut(w io.Writer, only []string) error {
	n, why := 0, "without an approval ("+linters.NewSuppression+")"
	switch {
	case slices.Contains(only, linters.NewSuppression):
		why = "where " + linters.NewSuppression + " is off"
		for _, s := range engine.OfTheBuild(u.Suppressions) {
			if _, _, ok := u.EntryOfSuppression(s); ok && !s.On() {
				n++
			}
		}
	case only == nil:
		left, err := u.above(func(_ string, suppression bool) bool { return suppression })
		if err != nil {
			return err
		}
		for _, more := range left {
			n += more.Total().Suppressions
		}
	}
	if n > 0 {
		fmt.Fprintf(w, "left out %s %s\n", count(n, "suppression"), why)
	}
	return nil
}

// recordable tells what of the violations and suppressions of a rule to record.
type recordable func(rule string, suppression bool) bool

// recordOnly records the violations of some rules, or of all when only is nil,
// and the suppressions when golyze/new-suppression is one of them.
func recordOnly(only []string) recordable {
	return func(rule string, suppression bool) bool {
		if suppression {
			return slices.Contains(only, linters.NewSuppression)
		}
		return only == nil || slices.Contains(only, rule)
	}
}

// above returns what the code has beyond the baseline of each module, of what is
// to be recorded.
func (u unrecorded) above(want recordable) (map[string]baseline.Counts, error) {
	entries, suppressed, out := u.Entries(), u.Suppressed(engine.Suppression.On), map[string]baseline.Counts{}
	for _, module := range u.ModuleDirs {
		r, err := baseline.Load(module)
		if err != nil {
			return nil, err
		}
		more := r.Above(baseline.Counts{Violations: entries[module], Suppressions: suppressed[module]})
		maps.DeleteFunc(more.Violations, func(e baseline.Entry, _ int) bool { return !want(e.Rule, false) })
		maps.DeleteFunc(more.Suppressions, func(e baseline.Entry, _ int) bool { return !want(e.Rule, true) })
		if err := r.Fits(more); err != nil {
			return nil, err
		}
		if more.Total() != (baseline.Total{}) {
			out[module] = more
		}
	}
	return out, nil
}

// acceptedConfigs are configurations to accept as they are, as baseline.Approve
// takes them.
type acceptedConfigs map[string]*config.Summary

// configsToRecord returns, by module, the configurations that the baselines have
// not, or that are weaker than there, whatever their level of
// golyze/weakened-config.
func (u unrecorded) configsToRecord(o engine.Options) (map[string]acceptedConfigs, error) {
	out := map[string]acceptedConfigs{}
	for _, module := range u.ModuleDirs {
		r, err := baseline.Load(module)
		if err != nil {
			return nil, err
		}
		found, err := u.ConfigsToRecord(o, module, r)
		if err != nil {
			return nil, err
		}
		if len(found) > 0 {
			out[module] = found
		}
	}
	return out, nil
}

type recordedIn struct {
	path     string
	recorded baseline.Total
	configs  int
	rules    int
}

func (r recordedIn) String() string {
	var what []string
	if r.recorded != (baseline.Total{}) {
		what = append(what, countOf(r.recorded))
	}
	if r.configs > 0 {
		what = append(what, count(r.configs, "configuration"))
	}
	if r.rules > 0 {
		what = append(what, count(r.rules, "rule"))
	}
	return strings.Join(what, " and ")
}

// approve writes one approval file for each module, and for each other directory
// with rules, and returns those it wrote.
func approve(above map[string]baseline.Counts, configs map[string]acceptedConfigs, rules map[string]acceptedRules) ([]recordedIn, error) {
	modules := map[string]bool{}
	for module := range above {
		modules[module] = true
	}
	for dir := range rules {
		modules[dir] = true
	}
	for module := range configs {
		modules[module] = true
	}
	var out []recordedIn
	for _, module := range slices.Sorted(maps.Keys(modules)) {
		path, err := baseline.Approve(module, above[module], configs[module], rules[module])
		if err != nil {
			return out, err
		}
		out = append(out, recordedIn{path, above[module].Total(), len(configs[module]), len(rules[module])})
	}
	return out, nil
}

// writeUnrecordable prints what keeps the baseline from being complete, and
// returns the exit code for it.
func (u unrecorded) writeUnrecordable(stderr io.Writer, rel func(string) string) int {
	broken := slices.DeleteFunc(slices.Clone(u.Issues), func(is report.Issue) bool { return is.Linter != "typecheck" })
	if len(broken) > 0 {
		fmt.Fprintln(stderr, "golyze: errors in the code are not recorded, and hide other findings of their packages:")
		report.WriteText(stderr, broken, rel)
	}
	for _, e := range u.Errors {
		printError(stderr, e)
	}
	switch {
	case len(u.Errors) > 0:
		return 3
	case len(broken) > 0:
		return 1
	}
	return 0
}

// configsOf returns the configurations of a run with Compare, with that of the
// start directory, if it could be read, first.
func configsOf(lookup *config.Lookup, start *config.Config, res *engine.Result) []*config.Config {
	var out []*config.Config
	if start != nil {
		out = append(out, start)
	}
	for _, path := range res.Configs {
		if c, err := lookup.File(path); err == nil && !slices.Contains(out, c) {
			out = append(out, c)
		}
	}
	return out
}

// knownRule returns an error when neither a finding nor one of the
// configurations tells of a rule. It builds golyze with Go rules that the run
// did without only when nothing else knows the ID.
func knownRule(cfgs []*config.Config, id string, res *engine.Result, stderr io.Writer) error {
	if res.HasGoRule(id) || slices.ContainsFunc(res.Issues, func(is report.Issue) bool { return is.Rule == id }) {
		return nil
	}
	var unknown, failed error
	for _, cfg := range cfgs {
		_, err := engine.Explain(".", cfg, id)
		if err == nil {
			return nil
		}
		unknown = cmp.Or(unknown, err)
	}
	name, local := strings.CutPrefix(id, "local/")
	asked := map[string]bool{}
	for _, cfg := range cfgs {
		dirs := res.OtherGoRuleDirs(cfg)
		key := strings.Join(dirs, "\x00")
		if !local || len(dirs) == 0 || asked[key] {
			continue
		}
		asked[key] = true
		names, err := goRuleNames(dirs, stderr)
		if slices.Contains(names, name) {
			return nil
		}
		failed = cmp.Or(failed, err)
	}
	return cmp.Or(failed, unknown)
}

// writeInBaseline writes the last line of the text formats when findings are
// hidden.
func writeInBaseline(w io.Writer, shown, hidden int) {
	if hidden > 0 {
		fmt.Fprintf(w, "%s (%d in the baseline not shown)\n", count(shown, "finding"), hidden)
	}
}
