package cli

import (
	"cmp"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/mod/modfile"

	"github.com/golyze/golyze/internal/baseline"
	"github.com/golyze/golyze/internal/cache"
	"github.com/golyze/golyze/internal/changed"
	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/engine"
	"github.com/golyze/golyze/internal/escape"
	"github.com/golyze/golyze/internal/load"
	"github.com/golyze/golyze/internal/pathname"
	"github.com/golyze/golyze/internal/report"
)

var baselineCommand = command{
	takesPaths: true,
	scoped:     true,
	name:       "baseline",
	usage:      "golyze baseline [--rules <rules>] [--findings] [--config FILE] [paths, such as a.go, internal/db or internal/...]",
	about:      "List the recorded violations that are left",
	maxArgs:    anyArgs,
	setup:      setupBaseline,
}

// setupBaseline is `golyze baseline`: it lists how many recorded violations are left
// of each rule or, of one rule, in each directory.
func setupBaseline(fs *flag.FlagSet) runFunc {
	cfgPath := fs.String("config", "", "use this configuration for every file, as golyze run does")
	var only []string
	rulesFlag(fs, &only, "list only these `rules`, separated by commas, and of a single one its directories")
	findings := fs.Bool("findings", false, "list the recorded findings themselves, as golyze run lists others")
	return func(inv invocation) int {
		fail := func(err error) int {
			printError(inv.stderr, err)
			return 2
		}
		dir, err := os.Getwd()
		if err != nil {
			return fail(err)
		}
		for _, arg := range inv.args {
			if _, err := os.Stat(arg); err != nil && !strings.ContainsAny(arg, "./") && !namesPackages(dir, arg) {
				return fail(fmt.Errorf(`unknown baseline command "%s", and there is no such path: golyze baseline lists the recorded violations, and %s makes the record match the code`, escape.Text(arg), baseline.UpdateCommand()))
			}
		}
		// Targets can name the modules of a workspace from above them.
		module, noModule := baseline.ModuleRoot(dir)
		var workspace []string
		if len(inv.args) > 0 {
			workspace = workspaceModules(dir)
		}
		if noModule != nil && len(workspace) == 0 {
			if len(inv.args) > 0 {
				noModule = inModulesOf(noModule, dir, []string{"baseline"}, inv.flags, inv.args)
			}
			return fail(noModule)
		}
		lookup, err := configs(*cfgPath)
		if err != nil {
			return fail(err)
		}
		start := module
		if noModule != nil {
			start = engine.FirstDir(dir, inv.args)
		}
		if code, failed := lintWithGoRules(lookup, start, "baseline", inv.line, inv.stderr); failed {
			return code
		}
		slices.Sort(only)
		only = slices.Compact(only)
		o := engine.Options{Dir: dir, Patterns: inv.args, Named: inv.args, Config: lookup.Every(), Configs: lookup, Warn: inv.stderr, CacheDir: cache.DefaultDir(), Compare: true, Fresh: true, Progress: true, Golyzes: &golyzes{stderr: inv.stderr}}
		targets, err := engine.ResolveTargets(o)
		if err != nil {
			return fail(err)
		}
		named := []string{module}
		if len(inv.args) > 0 {
			// go says of a module outside the workspace that it does not lint it.
			named = slices.DeleteFunc(targetModules(dir, targets), func(m string) bool {
				return !pathname.Same(m, module) && !slices.ContainsFunc(workspace, func(w string) bool { return pathname.Same(w, m) })
			})
		}
		recorded := map[string]int{}
		for _, m := range named {
			record, err := loadWholeRecord(dir, m)
			if err != nil {
				return fail(err)
			}
			maps.Copy(recorded, record.Violations.Totals())
		}
		// An import path can name a module too, and which one only the run tells. It
		// needs the rules before. A record that cannot be read fails once a target
		// reaches its module.
		for _, m := range workspace {
			if record, err := baseline.Load(m); err == nil {
				maps.Copy(recorded, record.Violations.Totals())
			}
		}
		// Without a pattern that matches nothing, all of each module: the numbers are
		// those of whole packages, and those that go cannot load are missing.
		var whole []string
		for _, m := range named {
			whole = append(whole, below(dir, m))
		}
		// Above the modules, only files that are never linted were named. Without a
		// pattern go would take ./..., which names nothing there.
		if len(whole)+len(targets.Patterns()) == 0 && noModule != nil {
			whole = []string{below(dir, workspace[0])}
		}
		o.Rules = slices.Sorted(maps.Keys(recorded))
		res, _, err := lintWhole(o, whole, targets.Patterns())
		if err != nil {
			return fail(inBuildOfTargets(err, o, []string{"baseline"}, inv.flags, inv.args))
		}
		writeMisnamed(inv.stderr, lookup, packageDirs(res), relativeTo(dir))
		absent := changed.NewLeftOutFiles()
		var lefts []*baselineLeft
		for _, m := range modulesOfRun(dir, inv.args, res) {
			reached := slices.ContainsFunc(named, func(d string) bool { return pathname.Same(d, m) })
			if !reached && len(inv.args) > 0 {
				if reached, err = reaches(targets, res, m); err != nil {
					return fail(err)
				}
			}
			if !reached {
				continue
			}
			record, err := loadWholeRecord(dir, m)
			if err != nil {
				return fail(err)
			}
			left := &baselineLeft{res: res, module: m, record: record, absent: absent}
			if len(inv.args) > 0 {
				left.targets = targets
			}
			lefts = append(lefts, left)
		}
		if len(lefts) == 0 && len(named) > 0 {
			return fail(fmt.Errorf("go did not list the module in %s", strings.Join(named, ", ")))
		}
		cfg, _ := lookup.In(dir)
		for _, id := range only {
			if slices.ContainsFunc(lefts, func(l *baselineLeft) bool { _, ok := l.record.Violations.Totals()[id]; return ok }) {
				continue
			}
			if err := knownRule(configsOf(lookup, cfg, res), id, res, inv.stderr); err != nil {
				return fail(err)
			}
		}
		totals, directories := map[row]int{}, map[row]int{}
		for _, l := range lefts {
			counts, err := l.counts()
			if err != nil {
				return fail(err)
			}
			from := l.module
			if len(inv.args) == 1 {
				from = engine.FirstDir(dir, inv.args)
			}
			for note, of := range map[string]baseline.Counts{"": counts, offNote: l.off, premiseNote: l.noPremise, ignoredNote: l.ignored} {
				maps.DeleteFunc(of, func(e baseline.Entry, _ int) bool { return only != nil && !slices.Contains(only, e.Rule) })
				for rule, n := range of.Totals() {
					totals[row{rule, note}] += n
				}
				for target, n := range byDirectory(dir, l.module, from, of) {
					directories[row{target, note}] += n
				}
			}
			l.left = counts
		}
		records := map[string]*baseline.Record{}
		for _, l := range lefts {
			whole := targets.CoversAllOf(l.module) || slices.ContainsFunc(named, func(d string) bool { return pathname.Same(d, l.module) })
			records[l.module] = l.comparable(only, whole)
		}
		o.Absent = absent
		if err := res.CompareWith(records, o); err != nil {
			return fail(err)
		}
		var gone strings.Builder
		if len(res.OfBaseline.Fewer) > 0 {
			updates := &updateCommands{ranWith: newRanWith(dir, *cfgPath, res.Tags), rules: only}
			for _, l := range lefts {
				if len(res.Packages[l.module]) == 0 {
					updates.unbuilt = append(updates.unbuilt, l.module)
				}
			}
			writeFewer(&gone, res.OfBaseline, updates, renamedFiles(res), true)
		}
		switch {
		case *findings:
			writeFindings(inv.stdout, lefts, relativeTo(dir), gone.String())
		case len(only) == 1:
			writeNumbers(inv.stdout, directories, gone.String())
		default:
			writeNumbers(inv.stdout, totals, gone.String())
		}
		noteLeftOut(res.Issues, res.Tags, shownFrom(dir), tagsForRun(res, shownFrom(dir)))
		return unrecorded{res}.writeUnrecordable(inv.stderr, relativeTo(dir))
	}
}

// namesPackages reports whether a word without a dot or slash is a target of the go
// command in dir: one of its own patterns, or the path of a module.
func namesPackages(dir, word string) bool {
	if slices.Contains([]string{"all", "cmd", "std", "tool", "work"}, word) {
		return true
	}
	modules := workspaceModules(dir)
	if module, err := baseline.ModuleRoot(dir); err == nil {
		modules = append(modules, module)
	}
	return slices.ContainsFunc(modules, func(m string) bool {
		data, err := os.ReadFile(filepath.Join(m, "go.mod"))
		return err == nil && modfile.ModulePath(data) == word
	})
}

// workspaceModules returns the directories of the modules of the go.work that go
// uses in dir.
func workspaceModules(dir string) []string {
	file := load.ReadGoEnv(load.Options{Dir: dir})["GOWORK"]
	if file == "" || file == "off" {
		return nil
	}
	return modulesOfWork(file)
}

// modulesOfWork returns the directories of the modules that a go.work uses.
func modulesOfWork(file string) []string {
	data, err := os.ReadFile(file)
	if err != nil {
		return nil // go says why when it lints
	}
	work, err := modfile.ParseWork(file, data, nil)
	if err != nil {
		return nil
	}
	var out []string
	for _, use := range work.Use {
		at := filepath.FromSlash(use.Path)
		if !filepath.IsAbs(at) {
			at = filepath.Join(filepath.Dir(file), at)
		}
		out = append(out, filepath.Clean(at))
	}
	return out
}

// baselineLeft finds what is left of a record.
type baselineLeft struct {
	res     *engine.Result
	module  string
	record  *baseline.Record
	targets *engine.Targets // nil for all
	absent  engine.AbsentFiles
	// covered are the findings that the targets cover, once counts has run.
	covered []report.Issue
	// left is what of counts is listed.
	left baseline.Counts
	// off, noPremise and ignored are the numbers of the record that no run reports,
	// once counts has run.
	off, noPremise, ignored baseline.Counts
}

// isOff reports whether no linted file has a rule on.
func (l *baselineLeft) isOff(rule string) bool { return l.res.RuleLevels[rule] == config.Off }

// counts returns the number of the record or of the code, whichever is smaller, for
// each entry that a run can report. What this run could not see has that of the
// record. Those that no run reports go to off, noPremise and ignored.
func (l *baselineLeft) counts() (baseline.Counts, error) {
	there, missing := l.res.StillThere()[l.module], l.res.Missing(l.module)
	covered := there
	l.covered = l.res.Issues
	if l.targets != nil {
		in := engine.Result{Kept: engine.Kept{ModuleDirs: l.res.ModuleDirs}}
		for _, is := range l.res.Issues {
			ok, err := l.targets.Covers(is)
			if err != nil {
				return nil, err
			}
			if ok {
				in.Issues = append(in.Issues, is)
			}
		}
		covered, l.covered = in.StillThere()[l.module], in.Issues
	}
	out, reach := baseline.Counts{}, l.res.Reach(l.module)
	l.off, l.noPremise, l.ignored = baseline.Counts{}, baseline.Counts{}, baseline.Counts{}
	for e, n := range l.record.Violations {
		if there[e] == 0 {
			if at := reach(e); at != engine.Reachable {
				ok, err := l.coversEntry(e)
				if err != nil {
					return nil, err
				}
				switch {
				case !ok:
				case at == engine.RuleOff, at == engine.OffBroken:
					l.off[e] = n
				case at == engine.NoPremise:
					l.noPremise[e] = n
				default:
					l.ignored[e] = n
				}
				continue
			}
		}
		if there[e] < n && (l.isOff(e.Rule) || missing(e) || l.absent.Absent(l.module, e)) {
			ok := true
			if l.targets != nil {
				var err error
				if ok, err = l.coversEntry(e); err != nil {
					return nil, err
				}
			}
			if !ok {
				n = 0
			}
		} else {
			n = min(n, covered[e])
		}
		if n > 0 {
			out[e] = n
		}
	}
	return out, nil
}

// comparable returns the record with what the run can compare with the code: of the rules
// in only, unless that is nil, and of a module that it did not lint as a whole, of the
// packages that it linted or that are gone. The targets do not count, since a finding
// can have moved out of them.
func (l *baselineLeft) comparable(only []string, whole bool) *baseline.Record {
	out := *l.record
	out.Violations = maps.Clone(out.Violations)
	unseen := map[string]bool{}
	maps.DeleteFunc(out.Violations, func(e baseline.Entry, _ int) bool {
		if only != nil && !slices.Contains(only, e.Rule) {
			return true
		}
		if _, known := unseen[e.Dir]; !whole && !known {
			unseen[e.Dir] = !slices.Contains(l.res.Packages[l.module], filepath.Join(l.module, filepath.FromSlash(e.Dir))) &&
				len(baseline.ReadSource(l.module, e.Dir).Files) > 0
		}
		return unseen[e.Dir]
	})
	return &out
}

// coversEntry reports whether the targets have the package of an entry. A target
// that is a file stands for its package, and the package may have no file that
// the build takes.
func (l *baselineLeft) coversEntry(e baseline.Entry) (bool, error) {
	if l.targets == nil {
		return true, nil
	}
	dir := filepath.Join(l.module, filepath.FromSlash(e.Dir))
	if ok, err := l.targets.CoversPackage(dir); ok || err != nil {
		return ok, err
	}
	return l.targets.CoversFile(filepath.Join(dir, "_.go"))
}

// writeFindings lists the findings of the entries that are left of each module.
// Where the code has more than the record, nothing tells which are the old ones,
// so it lists them all. gone is what writeFewer says.
func writeFindings(w io.Writer, lefts []*baselineLeft, rel func(string) string, gone string) {
	var found []report.Issue
	unseen, off, noPremise, ignored := 0, 0, 0, 0
	for _, l := range lefts {
		off, noPremise, ignored = off+l.off.Total(), noPremise+l.noPremise.Total(), ignored+l.ignored.Total()
		there := baseline.Counts{}
		for _, is := range report.Distinct(l.covered) {
			if e, ok := l.res.StillEntryOf(is, l.module); ok && l.left[e] > 0 {
				found = append(found, is)
				there[e]++
			}
		}
		for e, n := range l.left {
			unseen += max(0, n-there[e])
		}
	}
	report.WriteText(w, found, rel)
	line := count(len(found), "recorded finding")
	if unseen > 0 {
		line += fmt.Sprintf("; %d more in the record, in code that this run did not check", unseen)
	}
	if off > 0 {
		line += fmt.Sprintf("; %d more in the record where the rule is off", off)
	}
	if noPremise > 0 {
		line += fmt.Sprintf("; %d more in the record where the premise of the rule does not hold", noPremise)
	}
	if ignored > 0 {
		line += fmt.Sprintf("; %d more in the record in ignored files", ignored)
	}
	if len(found)+unseen+off+noPremise+ignored > 0 || gone == "" {
		fmt.Fprintln(w, line)
	}
	fmt.Fprint(w, gone)
}

// byDirectory adds up the entries in each directory directly below from, by the
// target that names them for a command in dir: all below the directory, or the files
// in from itself.
func byDirectory(dir, module, from string, counts baseline.Counts) map[string]int {
	out := map[string]int{}
	for e, n := range counts {
		base, in := from, filepath.Join(module, filepath.FromSlash(e.Dir))
		rel, ok := pathname.Below(base, in)
		if !ok {
			base, rel = module, filepath.FromSlash(e.Dir)
		}
		target := below(dir, base)
		if first, _, _ := strings.Cut(filepath.ToSlash(rel), "/"); first == "." {
			target = strings.TrimSuffix(target, "/...")
		} else {
			target = below(dir, filepath.Join(base, first))
		}
		// One that starts with a dash would be a flag.
		if short := strings.TrimPrefix(target, "./"); !strings.HasPrefix(short, "-") && !strings.HasPrefix(short, "...") {
			target = short
		}
		out[target] += n
	}
	return out
}

// row is a line of the list: a rule or a directory, and what sets its number
// apart from the violations that are left.
type row struct{ name, note string }

const offNote, premiseNote, ignoredNote = " (off)", " (premise)", " (ignored)"

// writeNumbers lists the numbers, the largest first, and then gone, which is what
// writeFewer says.
func writeNumbers(w io.Writer, numbers map[row]int, gone string) {
	if len(numbers) == 0 && gone == "" {
		fmt.Fprintln(w, "no recorded violations")
		return
	}
	rows, wide, digits := slices.SortedFunc(maps.Keys(numbers), func(a, b row) int {
		return cmp.Or(numbers[b]-numbers[a], cmp.Compare(a.name, b.name), cmp.Compare(a.note, b.note))
	}), 0, 0
	for _, r := range rows {
		wide, digits = max(wide, len(r.name)), max(digits, len(strconv.Itoa(numbers[r])))
	}
	for _, r := range rows {
		fmt.Fprintf(w, "%-*s  %*d%s\n", wide, escape.Text(r.name), digits, numbers[r], r.note)
	}
	fmt.Fprint(w, gone)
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

// hides reports whether errors in the code kept golyze from analyzing a package. An
// error that only the compiler reports, such as a //go:embed without a file, does not.
func (u unrecorded) hides() bool { return len(u.Unanalyzed) > 0 }

// writeUnrecordable prints what keeps the baseline from being complete, and
// returns the exit code for it.
func (u unrecorded) writeUnrecordable(stderr io.Writer, rel func(string) string) int {
	broken := slices.DeleteFunc(slices.Clone(u.Issues), func(is report.Issue) bool { return is.Linter != "typecheck" })
	if len(broken) > 0 {
		hide := ""
		if u.hides() {
			hide = ", and hide other findings of their packages"
		}
		fmt.Fprintf(stderr, "golyze: errors in the code are not recorded%s:\n", hide)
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

// unknownRule is the error of knownRule for a rule that does not exist.
type unknownRule struct{ error }

func (e unknownRule) Unwrap() error { return e.error }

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
		if unknown == nil {
			unknown = unknownRule{err}
		}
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
