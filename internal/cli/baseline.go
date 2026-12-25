package cli

import (
	"cmp"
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
	"github.com/golyze/golyze/internal/report"
)

var baselineRecordCommand = command{
	name:    "baseline record",
	usage:   "golyze baseline record [--rules <rules>] [--config FILE] [paths, such as a.go, internal/db or internal/...]",
	about:   "Record the violations that exist",
	maxArgs: anyArgs,
	setup:   setupBaselineRecord,
}

// setupBaselineRecord is `golyze baseline record`: it allows, in one new file
// for each module, the findings that golyze run would report.
func setupBaselineRecord(fs *flag.FlagSet) runFunc {
	cfgPath := fs.String("config", "", "use this configuration for every file, as golyze run does")
	var only []string
	rulesFlag(fs, &only, "record only these `rules`, separated by commas")
	return func(inv invocation) int {
		stdout, stderr := inv.stdout, inv.stderr
		fail := func(err error) int {
			printError(stderr, err)
			return 2
		}
		dir, err := os.Getwd()
		if err != nil {
			return fail(err)
		}
		lookup, err := configs(*cfgPath)
		if err != nil {
			return fail(err)
		}
		// As for golyze run, the engine reports one that cannot be read.
		cfg, _ := lookup.In(dir)
		if code, failed := lintWithGoRules(lookup, engine.FirstDir(dir, inv.args), "baseline record", inv.line, stderr); failed {
			return code
		}
		o := engine.Options{Dir: dir, Patterns: inv.args, Config: lookup.Every(), Configs: lookup, Warn: stderr}
		found, err := findUnrecorded(o, stderr)
		if err != nil {
			return fail(err)
		}
		for _, id := range only {
			err := knownRule(configsOf(lookup, cfg, found.Result), id, found.Result, stderr)
			if err != nil {
				return fail(err)
			}
		}
		above, err := found.above(only)
		if err != nil {
			return fail(err)
		}
		files, err := addRecords(above)
		for _, f := range files {
			fmt.Fprintf(stdout, "recorded %s in %s\n", f, relativeTo(dir)(f.path))
		}
		if err != nil {
			return fail(err)
		}
		if len(files) == 0 {
			fmt.Fprintln(stdout, "nothing to record: no finding at the error or warning level is outside the baseline")
		}
		return found.writeUnrecordable(stderr, relativeTo(dir))
	}
}

// rulesFlag declares --rules, which adds the rule IDs of its value to rules.
func rulesFlag(fs *flag.FlagSet, rules *[]string, usage string) {
	fs.Func("rules", usage, func(s string) error {
		for id := range strings.SplitSeq(s, ",") {
			if id = strings.TrimSpace(id); !strings.Contains(id, "/") {
				return fmt.Errorf("%q is no rule ID", id)
			}
			*rules = append(*rules, id)
		}
		return nil
	})
}

// unrecorded is a run whose findings can go into the baseline.
type unrecorded struct{ *engine.Result }

func findUnrecorded(o engine.Options, stderr io.Writer) (unrecorded, error) {
	o.CacheDir, o.HonorForeign, o.Compare, o.Golyzes = cache.DefaultDir(), honorForeign, true, &golyzes{stderr: stderr}
	res, err := engine.Run(o)
	return unrecorded{res}, err
}

// above returns what the code has beyond the baseline of each module, of the rules
// in only, or of all when it is nil.
func (u unrecorded) above(only []string) (map[string]baseline.Counts, error) {
	entries, out := u.Entries(), map[string]baseline.Counts{}
	for _, module := range u.ModuleDirs {
		r, err := baseline.Load(module)
		if err != nil {
			return nil, err
		}
		more := r.Above(entries[module])
		maps.DeleteFunc(more, func(e baseline.Entry, _ int) bool { return only != nil && !slices.Contains(only, e.Rule) })
		if err := r.Fits(more); err != nil {
			return nil, err
		}
		if len(more) > 0 {
			out[module] = more
		}
	}
	return out, nil
}

// recordedIn is a new file of a record, and the number of findings in it.
type recordedIn struct {
	path     string
	findings int
}

func (r recordedIn) String() string { return count(r.findings, "finding") }

// addRecords writes one file for each module, and returns those it wrote.
func addRecords(above map[string]baseline.Counts) ([]recordedIn, error) {
	var out []recordedIn
	for _, module := range slices.Sorted(maps.Keys(above)) {
		path, err := baseline.Add(module, above[module])
		if err != nil {
			return out, err
		}
		out = append(out, recordedIn{path, above[module].Total()})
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
		return 2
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

func count(n int, what string) string {
	if n != 1 {
		what += "s"
	}
	return fmt.Sprintf("%d %s", n, what)
}
