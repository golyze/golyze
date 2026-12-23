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
			fmt.Fprintln(stderr, "golyze:", err)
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
		res, err := engine.Run(engine.Options{Dir: dir, Patterns: inv.args, Config: lookup.Every(), Configs: lookup, Warn: stderr, CacheDir: cache.DefaultDir(), HonorForeign: honorForeign, Compare: true, Golyzes: &golyzes{stderr: stderr}})
		var ce *engine.ConfigError
		var ue *engine.UsageError
		if errors.As(err, &ce) || errors.As(err, &ue) {
			return fail(2, err)
		} else if err != nil {
			return fail(3, err)
		}
		for _, id := range only {
			err := knownRule(configsOf(lookup, cfg, res), id, res, stderr)
			if errors.As(err, &ce) {
				return fail(2, err)
			} else if err != nil {
				return fail(3, err)
			}
		}
		rel := relativeTo(dir)
		entries := res.Entries()
		above := map[string]map[baseline.Entry]int{}
		for _, module := range res.ModuleDirs {
			r, err := baseline.Load(module)
			if err != nil {
				return fail(2, err)
			}
			more := r.Above(entries[module])
			maps.DeleteFunc(more, func(e baseline.Entry, _ int) bool { return only != nil && !slices.Contains(only, e.Rule) })
			if len(more) > 0 {
				above[module] = more
			}
		}
		for _, module := range slices.Sorted(maps.Keys(above)) {
			path, err := baseline.Approve(module, above[module])
			if err != nil {
				return fail(3, err)
			}
			n := 0
			for _, more := range above[module] {
				n += more
			}
			fmt.Fprintf(stdout, "recorded %s in %s\n", count(n, "finding"), rel(path))
		}
		if len(above) == 0 {
			fmt.Fprintln(stdout, "nothing to record: no finding at the error or warn level is outside the baseline")
		}
		broken := slices.DeleteFunc(res.Issues, func(is report.Issue) bool { return is.Linter != "typecheck" })
		if len(broken) > 0 {
			fmt.Fprintln(stderr, "golyze: errors in the code are not recorded, and hide other findings of their packages:")
			report.WriteText(stderr, broken, rel)
		}
		for _, e := range res.Errors {
			fmt.Fprintln(stderr, "golyze:", e)
		}
		switch {
		case len(res.Errors) > 0:
			return 3
		case len(broken) > 0:
			return 1
		}
		return 0
	}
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
		_, err := engine.Explain(cfg, id)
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
