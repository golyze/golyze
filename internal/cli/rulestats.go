package cli

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/mod/modfile"

	"github.com/golyze/golyze/internal/baseline"
	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/engine"
	"github.com/golyze/golyze/internal/escape"
	"github.com/golyze/golyze/internal/outcomes"
	"github.com/golyze/golyze/internal/pathname"
	"github.com/golyze/golyze/internal/report"
)

var ruleStatsCommand = command{
	name:    "rule stats",
	usage:   "golyze rule stats [<rule>] [--config FILE] [--format text|json]",
	about:   "Print what is known about the usefulness of each rule",
	maxArgs: 1,
	setup:   setupRuleStats,
}

// ruleStats are the numbers of golyze rule stats, as its json format has them.
type ruleStats struct {
	Rules []ruleNumbers
	// Local is what golyze run --new noted on the machine, and nil when it noted
	// nothing.
	Local []localNumbers `json:",omitempty"`
}

// ruleNumbers is what a run and the committed judgments say about a rule.
type ruleNumbers struct {
	Rule string
	// Dir is the directory of the rule's Go files, set only when another rule has
	// the ID.
	Dir string `json:",omitempty"`
	// Level is the highest of the rule in the linted files.
	Level                       string
	Findings, Judged, NotUseful int
	Suppressed, OtherReports    int
	// Outdated are the judgments that a change of the rules or of the options ended
	// and whose findings were not judged again.
	Outdated int
	// outdated says so in the text, and is empty without any.
	outdated string
	// TooFew: the judgments are not enough for the share.
	TooFew bool
	// AboveBar and MeetsBar say what more or less than 10% not useful means.
	AboveBar, MeetsBar bool
	// Reasons are those of the findings that are not useful, with a rule named
	// on the command line.
	Reasons []notUsefulReason `json:",omitempty"`
}

type notUsefulReason struct {
	At, Reason string
	// Sampled: the judgment is of a finding that golyze rule sample had picked.
	Sampled bool
}

type localNumbers struct {
	Rule                                                        string
	New, Fixed, LineUnchanged, Removed, Suppressed, RuleChanged int
	Open                                                        int
	// RunsUntilGone is the median, and nil while no finding is gone.
	RunsUntilGone *float64
}

// setupRuleStats is `golyze rule stats`: it prints what is known about the
// usefulness of each rule. It fails no run for any number.
func setupRuleStats(fs *flag.FlagSet) runFunc {
	cfgPath := fs.String("config", "", "use this configuration for every file, as golyze run does")
	format := fs.String("format", "text", "output format: text, json")
	return func(inv invocation) int {
		fail := func(err error) int {
			printError(inv.stderr, err)
			return 2
		}
		if *format != "text" && *format != "json" {
			return fail(fmt.Errorf("unknown format %q", *format))
		}
		dir, err := os.Getwd()
		if err != nil {
			return fail(err)
		}
		root, err := moduleFor(dir, "rule", "stats")
		if err != nil {
			return fail(err)
		}
		var rule string
		if len(inv.args) > 0 {
			if rule = inv.args[0]; rule == "" {
				return fail(errors.New(`"" is no rule ID`))
			}
		}
		j, code, done := judge(inv, "rule stats", *cfgPath, dir, root, rule)
		if done {
			return code
		}
		j.sayUnshown(inv.stderr)
		judgments, err := j.judgments(baseline.Judgments)
		if err != nil {
			return fail(err)
		}
		j.sayGone(inv.stderr, judgments)
		stats := ruleStats{}
		if stats.Rules, err = j.measure(*cfgPath); err != nil {
			return fail(err)
		}
		// The log is no part of the repository, and a broken one stops nothing.
		if stats.Local, err = localStats(root, rule, time.Now()); err != nil {
			fmt.Fprintf(inv.stderr, "golyze: the numbers of this machine are left out: %s\n", escape.Line(err.Error()))
		}
		if *format == "json" {
			enc := json.NewEncoder(inv.stdout)
			if err := enc.Encode(stats); err != nil {
				return fail(err)
			}
			return 0
		}
		stats.write(inv.stdout)
		return 0
	}
}

// sayGone names the judgments of rules that no directory of rules has any more. After a
// merge, those that a branch recorded before a rename have the old ID.
func (j *judging) sayGone(w io.Writer, judgments []baseline.Judgment) {
	gone := map[string][]string{}
	start, _ := j.lookup.In(j.root)
	exists := map[string]bool{}
	for _, g := range judgments {
		if !strings.HasPrefix(g.Rule, local) {
			continue
		}
		if _, ok := exists[g.Rule]; !ok {
			_, unknown := errors.AsType[unknownRule](knownRule(configsOf(j.lookup, start, j.res), g.Rule, j.res, w))
			exists[g.Rule] = !unknown
		}
		if !exists[g.Rule] {
			gone[g.Rule] = append(gone[g.Rule], g.Path)
		}
	}
	for _, id := range slices.Sorted(maps.Keys(gone)) {
		do := "do"
		if len(gone[id]) == 1 {
			do = "does"
		}
		id, files := escape.Text(id), gone[id]
		fmt.Fprintf(w, "golyze: %s of %s %s not count, since there is no such rule: %s. If the rule was renamed, run golyze rule rename %s <new ID>; if it is gone, delete the files\n", count(len(files), "judgment"), id, do, escape.Text(some(files, "file", "files", relativeTo(j.dir))), id)
	}
}

// measure returns the numbers of the rule of j, or of every rule that has a
// finding, a suppression or a judgment, unless the rule is off for what was judged.
// cfgPath is the --config of the run.
func (j *judging) measure(cfgPath string) ([]ruleNumbers, error) {
	var module string
	for _, dir := range j.res.ModuleDirs {
		if pathname.Real(dir) == pathname.Real(j.root) {
			module = dir
		}
	}
	// A comment can name a rule twice, and a line has one comment.
	type comment struct {
		file, rule string
		line       int
	}
	counted, suppressed := map[comment]bool{}, map[string]map[string]int{}
	for _, s := range j.res.Suppressions {
		c := comment{s.Pos.Filename, s.Rule, s.Pos.Line}
		if s.Covers && !counted[c] && j.res.ModuleOf(s) == module {
			counted[c] = true
			home, err := j.homeOf(s.Pos.Filename, s.Rule)
			if err != nil {
				return nil, err
			}
			if suppressed[s.Rule] == nil {
				suppressed[s.Rule] = map[string]int{}
			}
			suppressed[s.Rule][home]++
		}
	}
	judgments, err := j.judgments(baseline.Judgments)
	if err != nil {
		return nil, err
	}
	ids := []string{j.rule}
	if j.rule == "" {
		ids = judgedRules(judgments)
		for _, is := range j.res.Issues {
			if is.Linter != "typecheck" {
				ids = append(ids, is.Rule)
			}
		}
		for id := range suppressed {
			ids = append(ids, id)
		}
		slices.Sort(ids)
		// As golyze feedback refuses them: a comment or a file can name one of the
		// rules about golyze's comments and configuration.
		ids = slices.DeleteFunc(slices.Compact(ids), func(id string) bool {
			linter, _, _ := strings.Cut(id, "/")
			return report.AboutGolyze(linter, id)
		})
	}
	out := []ruleNumbers{}
	// From the module root, as At of a reason: from a directory below, another
	// rule's directory would read as .golyze/rules.
	rel := relativeTo(pathname.Real(j.root))
	for _, id := range ids {
		r, rules, err := j.judgedFor(id, judgments, slices.Collect(maps.Keys(suppressed[id])))
		if err != nil {
			return nil, err
		}
		for _, of := range rules {
			u := engine.Measure(j.root, of.Current, of.Others)
			// Findings can be missing where a package does not compile, and those that
			// golyze cannot show are.
			unshown := slices.ContainsFunc(j.res.Unshown, func(f engine.Unshown) bool { return f.Rule == id })
			if len(j.res.Untyped) > 0 || unshown {
				u.All = false
			}
			n := ruleNumbers{Rule: id, Findings: len(of.Findings), Judged: u.Judged, NotUseful: u.NotUseful, Suppressed: suppressed[id][of.home], OtherReports: u.Others, TooFew: !u.Known()}
			open, again, lost := of.NotAgain(j.root)
			// Once a judgment counts, nobody takes the rule for one that was never judged,
			// and a finding that is gone cannot be judged again.
			if u.Judged+u.Others > 0 {
				lost = nil
			}
			n.Outdated = len(open) + len(lost)
			if j.rule == "" && n.Findings == 0 && n.Suppressed == 0 && n.Judged == 0 && n.OtherReports == 0 && n.Outdated == 0 {
				continue
			}
			n.AboveBar, n.MeetsBar = u.Known() && u.AboveBar(), u.Known() && u.BelowBar() && !unshown
			if of.home != "" && j.shares(id) {
				n.Dir = rel(of.home)
			}
			if n.Outdated > 0 {
				n.outdated = r.sayOutdated(n, of, append(open, lost...))
				n.outdated += r.sayAgain(n, again, len(lost) > 0, cfgPath)
			}
			level, err := r.level(of.home)
			if err != nil {
				return nil, err
			}
			n.Level = level.String()
			if j.rule != "" {
				n.Reasons = reasons(append(slices.Concat(of.Current...), of.Others...))
			}
			out = append(out, n)
		}
	}
	return out, nil
}

// sayOutdated says how many judgments of a rule no longer count and why.
func (j *judging) sayOutdated(n ruleNumbers, of *ofRule, outdated []baseline.Judgment) string {
	// From the module root, as the rest of what stats prints.
	top := pathname.Real(j.root)
	rel := shownFrom(top)
	source := slices.ContainsFunc(outdated, func(g baseline.Judgment) bool { return of.why[g.Path].source })
	options := slices.ContainsFunc(outdated, func(g baseline.Judgment) bool { return of.why[g.Path].options })
	var why []string
	if source {
		why = append(why, "the source of the rules in "+rel(of.home))
	}
	if options {
		why = append(why, "the options of the rule")
	}
	var in []string
	for _, g := range outdated {
		if dir := rel(pathname.Real(filepath.Dir(g.Path))); !slices.Contains(in, dir) {
			in = append(in, dir)
		}
	}
	do, has := "count", "has"
	if n.Outdated == 1 {
		do = "counts"
	}
	if options {
		has = "have"
	}
	return fmt.Sprintf("%s: %s in %s no longer %s, since %s %s changed.", n.name(), count(n.Outdated, "judgment"), strings.Join(in, " and "), do, strings.Join(why, " and "), has)
}

// sayAgain says how to end the line of sayOutdated. again has the findings to judge,
// and lost is set when there are judgments of others.
func (j *judging) sayAgain(n ruleNumbers, again []engine.Finding, lost bool, cfgPath string) string {
	if n.Findings == 0 {
		return " The rule finds nothing now, so there is nothing to judge."
	}
	var config escape.Command
	if cfgPath != "" {
		config = config.Flag("--config", cfgPath)
	}
	if lost || slices.ContainsFunc(again, func(f engine.Finding) bool { return f.Sampled }) {
		return " To judge the findings again, run " + escape.NewCommand("golyze", "rule", "sample", n.Rule).With(config).String()
	}
	// From the working directory, as golyze feedback takes them.
	rel := relativeTo(j.dir)
	var places []string
	for _, f := range again {
		places = append(places, fmt.Sprintf("%s:%d", rel(f.Issue.Pos.Filename), f.Issue.Pos.Line))
	}
	at := escape.Text(some(places, "finding", "findings", func(p string) string { return p }))
	return fmt.Sprintf(" golyze rule sample does not list the findings: %s. To judge them again, run %s --useful, or --not-useful --reason \"...\"", at, feedbackOn(n.Rule).With(config))
}

// shares reports whether two rules of the repository have the ID. It goes by the
// rules and not by the rows, since one of the two can have nothing to list.
func (j *judging) shares(id string) bool {
	homes := j.rules.HomesOf(id)
	return slices.ContainsFunc(homes, func(home string) bool { return pathname.Real(home) != pathname.Real(homes[0]) })
}

// judgedRules returns the ID of the rule of each judgment.
func judgedRules(judgments []baseline.Judgment) []string {
	var out []string
	for _, g := range judgments {
		out = append(out, g.Rule)
	}
	return out
}

// ofRule is what one of the rules with an ID has.
type ofRule struct {
	// home is that of judging.homeOf.
	home string
	engine.Judged
	// why has what ended the judgments that do not count any more, by Path.
	why map[string]endedBy
}

// judgedFor returns j for one ID with its findings, and for each rule that has
// the ID what it has. more names rules that are listed without a finding or a
// judgment that counts. There is at least one.
func (j *judging) judgedFor(id string, judgments []baseline.Judgment, more []string) (r judging, rules []*ofRule, err error) {
	r = *j
	r.rule = id
	if r.findings, err = r.findingsOf(id); err != nil {
		return r, nil, err
	}
	about := slices.DeleteFunc(slices.Clone(judgments), func(g baseline.Judgment) bool { return g.Rule != id })
	current, err := r.judgedOf(about)
	if err != nil {
		return r, nil, err
	}
	others, err := r.unmatched(about)
	if err != nil {
		return r, nil, err
	}
	ended, endedOthers, why, err := r.ended(about)
	if err != nil {
		return r, nil, err
	}
	byHome := map[string]*ofRule{}
	of := func(home string) *ofRule {
		if byHome[home] == nil {
			byHome[home] = &ofRule{home: home, why: why}
		}
		return byHome[home]
	}
	for i, f := range r.findings {
		rule := of(f.Home)
		rule.Findings = append(rule.Findings, f)
		rule.Current, rule.Ended = append(rule.Current, current[i]), append(rule.Ended, ended[i])
	}
	for _, g := range others {
		// As unmatched, which found the file in the repository.
		name, _ := g.Place()
		home, err := r.homeOf(filepath.Join(r.root, filepath.FromSlash(name)), id)
		if err != nil {
			return r, nil, err
		}
		of(home).Others = append(of(home).Others, g)
	}
	for home, judgments := range endedOthers {
		of(home).EndedOthers = judgments
	}
	for _, home := range more {
		of(home)
	}
	if len(byHome) == 0 {
		of("")
	}
	for _, home := range slices.Sorted(maps.Keys(byHome)) {
		rules = append(rules, byHome[home])
	}
	return r, rules, nil
}

// level is the highest that the rule has in a linted file of the module, of those
// that have the rule of home unless that is "".
func (j *judging) level(home string) (config.Level, error) {
	dirs := map[string]bool{}
	for module, in := range j.res.Packages {
		if pathname.Real(module) == pathname.Real(j.root) {
			for _, dir := range in {
				dirs[dir] = true
			}
		}
	}
	var files []string
	excluded := map[string]bool{}
	for _, f := range j.res.Excluded {
		excluded[f] = true
	}
	for _, f := range j.res.Files {
		if strings.HasSuffix(f, ".go") && dirs[filepath.Dir(f)] && !excluded[f] {
			files = append(files, f)
		}
	}
	// Only a rule that reads go.mod has a level there, and it shows one.
	for _, f := range j.findings {
		if filepath.Base(f.Issue.Pos.Filename) == "go.mod" {
			files = append(files, f.Issue.Pos.Filename)
		}
	}
	out := config.Off
	for _, f := range files {
		c, err := j.lookup.In(filepath.Dir(f))
		if err != nil {
			return out, err
		}
		if !c.Ignored(f) && (home == "" || j.homeIn(c, j.rule) == home) && !engine.NotNeededIn(j.root, c, j.rule) {
			out = max(out, c.LevelFor(j.rule, f))
		}
	}
	return out, nil
}

func reasons(judgments []baseline.Judgment) []notUsefulReason {
	var out []notUsefulReason
	for _, g := range judgments {
		if !g.Useful {
			out = append(out, notUsefulReason{At: g.At, Reason: g.Reason, Sampled: g.Sampled})
		}
	}
	slices.SortFunc(out, func(a, b notUsefulReason) int {
		return strings.Compare(a.At+"\x00"+a.Reason, b.At+"\x00"+b.Reason)
	})
	return out
}

// localStats reads what golyze run --new noted about the module in root.
func localStats(root, rule string, now time.Time) ([]localNumbers, error) {
	state := outcomes.DefaultDir()
	if state == "" {
		return nil, nil
	}
	data, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		return nil, err
	}
	module, err := outcomes.In(state, modfile.ModulePath(data))
	if err != nil {
		return nil, nil // golyze run --new notes nothing for such a path
	}
	totals, open, err := module.Read(now)
	if err != nil {
		return nil, err
	}
	rules := map[string]*localNumbers{}
	of := func(id string) *localNumbers {
		if rules[id] == nil {
			rules[id] = &localNumbers{Rule: id}
		}
		return rules[id]
	}
	for id, t := range totals {
		if t == nil {
			continue
		}
		n := of(id)
		n.New, n.Fixed, n.LineUnchanged, n.Removed, n.Suppressed, n.RuleChanged = t.New, t.Fixed, t.LineUnchanged, t.Removed, t.Suppressed, t.RuleChanged
		n.RunsUntilGone = median(t.RunsUntilGone)
	}
	for _, o := range open {
		if e, err := baseline.ParseEntry(o.Entry); err == nil {
			of(e.Rule).Open++
		}
	}
	var out []localNumbers
	for id, n := range rules {
		if rule == "" || id == rule {
			out = append(out, *n)
		}
	}
	slices.SortFunc(out, func(a, b localNumbers) int { return strings.Compare(a.Rule, b.Rule) })
	return out, nil
}

func median(values []int) *float64 {
	if len(values) == 0 {
		return nil
	}
	sorted := slices.Sorted(slices.Values(values))
	out := float64(sorted[(len(sorted)-1)/2]+sorted[len(sorted)/2]) / 2
	return &out
}

// name is the rule of a row or of a verdict in the text.
func (n ruleNumbers) name() string {
	if n.Dir == "" {
		return escape.Text(n.Rule)
	}
	return escape.Text(n.Rule) + " (" + escape.Text(n.Dir) + ")"
}

// share is how many of the judged findings are not useful. Rounding never makes
// it read as the bar that it is above or below.
func share(n ruleNumbers) string {
	if n.TooFew {
		return "too few"
	}
	percent := 0.0
	if n.Judged > 0 {
		percent = float64(n.NotUseful) * 100 / float64(n.Judged)
	}
	text := strconv.FormatFloat(percent, 'f', 0, 64)
	if text == "10" && n.NotUseful*10 != n.Judged {
		text = strconv.FormatFloat(percent, 'f', 1, 64)
	}
	return fmt.Sprintf("%d (%s%%)", n.NotUseful, text)
}

func (s ruleStats) write(w io.Writer) {
	if len(s.Rules) == 0 {
		fmt.Fprintln(w, "no rule has a finding, a suppression or a judgment")
	} else {
		rows := [][]string{{"rule", "level", "findings", "judged", "not useful", "suppressed", "other reports"}}
		for _, n := range s.Rules {
			rows = append(rows, []string{n.name(), n.Level, strconv.Itoa(n.Findings), strconv.Itoa(n.Judged), share(n), strconv.Itoa(n.Suppressed), strconv.Itoa(n.OtherReports)})
		}
		writeTable(w, rows, 2)
	}
	var verdicts []string
	for _, n := range s.Rules {
		if n.AboveBar {
			verdicts = append(verdicts, fmt.Sprintf("%s: %d of %d judged findings are not useful, above 10%%. Narrow the rule or turn it off.", n.name(), n.NotUseful, n.Judged))
		}
	}
	for _, n := range s.Rules {
		if n.MeetsBar {
			verdicts = append(verdicts, n.name()+": meets the 10% bar.")
		}
	}
	for _, n := range s.Rules {
		if n.outdated != "" {
			verdicts = append(verdicts, n.outdated)
		}
	}
	if len(verdicts) > 0 {
		fmt.Fprintf(w, "\n%s\n", strings.Join(verdicts, "\n"))
	}
	for _, n := range s.Rules {
		if len(n.Reasons) == 0 {
			continue
		}
		fmt.Fprintln(w, "\nWhy findings are not useful:")
		for _, r := range n.Reasons {
			own := ""
			if !r.Sampled {
				own = " (reported on its own)"
			}
			fmt.Fprintf(w, "  %s%s: %s\n", escape.Text(r.At), own, escape.Line(r.Reason))
		}
	}
	if len(s.Local) == 0 {
		return
	}
	fmt.Fprintln(w, "\nOn this machine, from golyze run --new:")
	rows := [][]string{{"rule", "new", "fixed*", "line unchanged", "removed", "suppressed", "open", "runs until gone (median)"}}
	for _, n := range s.Local {
		runs := "-"
		if n.RunsUntilGone != nil {
			runs = strconv.FormatFloat(*n.RunsUntilGone, 'f', -1, 64)
		}
		rows = append(rows, []string{escape.Text(n.Rule), strconv.Itoa(n.New), strconv.Itoa(n.Fixed), strconv.Itoa(n.LineUnchanged), strconv.Itoa(n.Removed), strconv.Itoa(n.Suppressed), strconv.Itoa(n.Open), runs})
	}
	writeTable(w, rows, 1)
	fmt.Fprintln(w, "* Its line changed, which can have another reason: in merged commits, 60 of 98 such changes were fixes.\n  A fix on another line is under \"line unchanged\".")
}

// writeTable writes rows as columns two spaces apart. The first left columns are
// aligned to the left, and the numbers in the others to the right.
func writeTable(w io.Writer, rows [][]string, left int) {
	widths := make([]int, len(rows[0]))
	for _, row := range rows {
		for i, cell := range row {
			widths[i] = max(widths[i], utf8.RuneCountInString(cell))
		}
	}
	for _, row := range rows {
		var line strings.Builder
		for i, cell := range row {
			if i > 0 {
				line.WriteString("  ")
			}
			pad := strings.Repeat(" ", widths[i]-utf8.RuneCountInString(cell))
			if i < left {
				line.WriteString(cell + pad)
			} else {
				line.WriteString(pad + cell)
			}
		}
		fmt.Fprintln(w, strings.TrimRight(line.String(), " "))
	}
}
