package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/golyze/golyze/internal/baseline"
	"github.com/golyze/golyze/internal/cache"
	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/engine"
	"github.com/golyze/golyze/internal/escape"
	"github.com/golyze/golyze/internal/linters"
	"github.com/golyze/golyze/internal/load"
	"github.com/golyze/golyze/internal/rename"
	"github.com/golyze/golyze/internal/report"
)

var ruleSampleCommand = command{
	name:    "rule sample",
	usage:   "golyze rule sample <rule> [--config FILE]",
	about:   "Print findings of a rule to judge",
	minArgs: 1,
	maxArgs: 1,
	setup:   setupRuleSample,
}

var feedbackCommand = command{
	name:    "feedback",
	usage:   "golyze feedback <rule> <file>:<line> --useful | --not-useful --reason \"...\" [--config FILE]",
	about:   "Record whether a finding was useful",
	minArgs: 2,
	maxArgs: 2,
	setup:   setupFeedback,
}

// judging has what the findings of one rule in one module are judged with.
type judging struct {
	dir, root, rule string
	lookup          *config.Lookup
	rules           *engine.RuleReader
	res             *engine.Result
	findings        []engine.Finding
	files           map[string][]string
}

// judge lints the module in root for a rule, or for every rule when rule is
// empty, and then has no findings. done is true with the exit code when
// there is nothing more to do, after a failure or as another golyze.
func judge(inv invocation, command, cfgPath, dir, root, rule string) (j *judging, code int, done bool) {
	stderr := inv.stderr
	fail := func(err error) (*judging, int, bool) {
		printError(stderr, err)
		return nil, 2, true
	}
	var only []string
	if rule != "" {
		if linter, _, ok := strings.Cut(rule, "/"); !ok {
			return fail(fmt.Errorf("%q is no rule ID", rule))
		} else if report.AboutGolyze(linter, rule) {
			return fail(fmt.Errorf("%s is about golyze's comments or configuration, and is not judged", rule))
		}
		only = []string{rule}
	}
	lookup, err := configs(cfgPath)
	if err != nil {
		return fail(err)
	}
	toBuild := lookup
	if command == "rule held" {
		// The run turns the rule on everywhere, so a Go rule that is off needs
		// its golyze all the same.
		toBuild = lookup.Everywhere(rule)
	}
	if code, failed := lintWithGoRules(toBuild, root, command, inv.line, stderr); failed {
		return nil, code, true
	}
	// Compare keeps every finding, also those at shadow, those that the baseline
	// allows and those that share a line with another rule's.
	o := engine.Options{Dir: root, Config: lookup.Every(), Configs: lookup, Warn: stderr, CacheDir: cache.DefaultDir(), Compare: true, Golyzes: &golyzes{stderr: stderr}, Rules: only, Sole: only != nil, Held: command == "rule held"}
	if o.Held {
		// The run keeps only the findings of these rules, and HeldBack has to know
		// which comments suppress nothing.
		o.Rules = append(o.Rules, linters.InvalidSuppression)
	}
	res, err := engine.Run(o)
	linted := []string{dir}
	if err == nil {
		linted = append(linted, packageDirs(res)...)
	}
	// First, since a rule can be unknown for that reason alone.
	writeMisnamed(stderr, lookup, linted, relativeTo(dir))
	if err != nil {
		return fail(err)
	}
	if len(res.Errors) > 0 {
		for _, e := range res.Errors {
			printError(stderr, e)
		}
		return nil, 2, true
	}
	if level, linted := res.RuleLevels[rule]; rule != "" && level == config.Off {
		// As for golyze run, the engine reports one that cannot be read.
		start, _ := lookup.In(root)
		if err := knownRule(configsOf(lookup, start, res), rule, res, stderr); err != nil {
			return fail(err)
		}
		// golyze rule stats shows the judgments that still count, which can be of
		// files that are gone.
		if linted && command != "rule stats" {
			return fail(fmt.Errorf("%s is off for every file, and golyze finds nothing for a rule that is off", rule))
		}
	}
	if len(res.Untyped) > 0 {
		of, there := "", ""
		if !sameFile(root, load.ModuleRoot(dir)) {
			of, there = " of "+shownFrom(real(dir))(real(root)), " there"
		}
		fmt.Fprintf(stderr, "golyze: findings can be missing, since some packages%s do not compile; golyze run%s says why\n", of, there)
	}
	j = &judging{dir: dir, root: root, rule: rule, lookup: lookup, res: res, rules: res.RuleReader(), files: map[string][]string{}}
	if rule == "" {
		return j, 0, false
	}
	if j.findings, err = j.findingsOf(rule); err != nil {
		return fail(err)
	}
	return j, 0, false
}

// findingsOf returns the findings of a rule, or of the rules with its ID.
func (j *judging) findingsOf(rule string) ([]engine.Finding, error) {
	return j.res.Findings(j.root, rule, j.lines, func(is report.Issue) (string, error) {
		return j.homeOf(is.Written().Filename, rule)
	})
}

// homeOf tells apart the rules of the repository that have one ID, each in a
// directory of rules that the other's files do not see: it is that directory for
// the file, and "" for a built-in rule.
func (j *judging) homeOf(file, rule string) (string, error) {
	if !strings.HasPrefix(rule, "local/") {
		return "", nil
	}
	c, err := j.lookup.In(filepath.Dir(file))
	if err != nil {
		return "", err
	}
	return j.homeIn(c, rule), nil
}

// homeIn is homeOf for the files of a configuration.
func (j *judging) homeIn(c *config.Config, rule string) string {
	if home := j.rules.HomeOf(j.root, c, rule); home != "" {
		return real(home)
	}
	return ""
}

// sayUnshown names, for the rule of j or for every rule, what golyze run leaves
// out at shadow without a message: without it, a rule that reports nothing else
// looks like one that finds nothing.
func (j *judging) sayUnshown(w io.Writer) {
	packages := map[string]int{}
	for _, u := range j.res.Unshown {
		packages[u.Rule]++
	}
	for _, u := range j.res.Unshown {
		n := packages[u.Rule]
		if n == 0 || j.rule != "" && u.Rule != j.rule {
			continue
		}
		packages[u.Rule] = 0
		others := ""
		if n > 1 {
			others = fmt.Sprintf(", and the same in %s", count(n-1, "other package"))
		}
		fmt.Fprintf(w, "golyze: %s%s; golyze run leaves it out at shadow, and fails at warning and error\n", escape.Line(u.Text), others)
	}
}

// lines returns the lines of a file.
func (j *judging) lines(file string) ([]string, error) {
	if out, ok := j.files[file]; ok {
		return out, nil
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	out := strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
	j.files[file] = out
	return out, nil
}

// state is what the rule is for the file of a finding.
func (j *judging) state(f engine.Finding) (engine.RuleState, error) {
	// As the engine does: the configuration is that of the file as written, and the
	// level in it that of the file that the position names, which a //line
	// directive can change.
	return j.stateOf(f.Issue.Written().Filename, f.Issue.Pos.Filename)
}

// stateOf is state for a file that has its configuration next to written.
func (j *judging) stateOf(written, file string) (engine.RuleState, error) {
	c, err := j.lookup.In(filepath.Dir(written))
	if err != nil {
		return engine.RuleState{}, err
	}
	if engine.NotNeededIn(j.root, c, j.rule) {
		return engine.RuleState{Off: true}, nil
	}
	return j.rules.StateOf(j.root, c, j.rule, file), nil
}

// judgments returns those of the module's code, of what read returns for a module. The
// modules above it in the repository can have some from before it was a module.
func (j *judging) judgments(read func(module string) ([]baseline.Judgment, error)) ([]baseline.Judgment, error) {
	var out []baseline.Judgment
	add := func(from, root string) error {
		all, err := read(from)
		if err != nil {
			return err
		}
		for _, g := range all {
			if g, ok := g.Within(from, root); ok {
				out = append(out, g)
			}
		}
		return nil
	}
	if err := add(j.root, j.root); err != nil {
		return nil, err
	}
	root := real(j.root)
	top, err := rename.Top(root)
	if err != nil {
		return out, nil // in no repository
	}
	for dir := root; dir != top; {
		if dir = filepath.Dir(dir); !load.IsModuleRoot(dir) {
			continue
		}
		if err := add(dir, root); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// judged returns, for each finding, the judgments of it that still count.
func (j *judging) judged() ([][]baseline.Judgment, error) {
	all, err := j.judgments(baseline.Judgments)
	if err != nil {
		return nil, err
	}
	return j.judgedOf(slices.DeleteFunc(all, func(g baseline.Judgment) bool { return g.Rule != j.rule }))
}

// judgedOf is judged with the judgments of the rule.
func (j *judging) judgedOf(all []baseline.Judgment) ([][]baseline.Judgment, error) {
	out := engine.JudgmentsOf(j.findings, all)
	for i, f := range j.findings {
		if len(out[i]) == 0 {
			continue
		}
		state, err := j.state(f)
		if err != nil {
			return nil, err
		}
		out[i] = slices.DeleteFunc(out[i], func(g baseline.Judgment) bool { return !state.Counts(g) })
	}
	return out, nil
}

// unmatched returns the judgments of all that still count and are of none of the
// findings, as after one was fixed.
func (j *judging) unmatched(all []baseline.Judgment) ([]baseline.Judgment, error) {
	has := map[string]bool{}
	for _, judgments := range engine.JudgmentsOf(j.findings, all) {
		for _, g := range judgments {
			has[g.Path] = true
		}
	}
	var out []baseline.Judgment
	for _, g := range all {
		name, _ := g.Place()
		// The files are of the repository, and its author chose the name.
		if has[g.Path] || !filepath.IsLocal(filepath.FromSlash(name)) {
			continue
		}
		file := filepath.Join(j.root, filepath.FromSlash(name))
		state, err := j.stateOf(file, file)
		if err != nil {
			return nil, err
		}
		if state.Counts(g) {
			out = append(out, g)
		}
	}
	return out, nil
}

// endedBy says what ended a judgment: the source of the rules, the options, or both.
type endedBy struct{ source, options bool }

// ended returns the judgments of the rule that a change ended, for each finding
// and, by homeOf, those of none of them. why has the change by Path.
func (j *judging) ended(all []baseline.Judgment) (of [][]baseline.Judgment, others map[string][]baseline.Judgment, why map[string]endedBy, err error) {
	of, others, why = engine.JudgmentsOf(j.findings, all), map[string][]baseline.Judgment{}, map[string]endedBy{}
	seen := map[string]bool{}
	has := func(g baseline.Judgment, state engine.RuleState) bool {
		source, options := state.Changed(g)
		if seen[g.Path] = true; !source && !options {
			return false
		}
		why[g.Path] = endedBy{source, options}
		return true
	}
	for i, judgments := range of {
		if len(judgments) == 0 {
			continue
		}
		state, err := j.state(j.findings[i])
		if err != nil {
			return nil, nil, nil, err
		}
		of[i] = slices.DeleteFunc(judgments, func(g baseline.Judgment) bool { return !has(g, state) })
	}
	for _, g := range all {
		name, _ := g.Place()
		// As unmatched.
		if seen[g.Path] || !filepath.IsLocal(filepath.FromSlash(name)) {
			continue
		}
		file := filepath.Join(j.root, filepath.FromSlash(name))
		state, err := j.stateOf(file, file)
		if err != nil {
			return nil, nil, nil, err
		}
		if !has(g, state) {
			continue
		}
		home, err := j.homeOf(file, j.rule)
		if err != nil {
			return nil, nil, nil, err
		}
		others[home] = append(others[home], g)
	}
	return of, others, why, nil
}

// setupRuleSample is `golyze rule sample`: it prints the findings of a rule that
// are to be read, to judge the rule by them.
func setupRuleSample(fs *flag.FlagSet) runFunc {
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
		root, err := moduleFor(dir, "rule sample")
		if err != nil {
			return fail(err)
		}
		j, code, done := judge(inv, "rule sample", *cfgPath, dir, root, inv.args[0])
		if done {
			return code
		}
		j.sayUnshown(inv.stderr)
		judged, err := j.judged()
		if err != nil {
			return fail(err)
		}
		if err := j.writeSample(inv.stdout, judged, *cfgPath); err != nil {
			return fail(err)
		}
		return 0
	}
}

// plainWord is an argument, such as a rule ID, that a shell takes as it is.
var plainWord = regexp.MustCompile(`^[A-Za-z0-9_./-]+$`)

// moduleRootOf returns the directory of the module that dir is in.
func moduleRootOf(dir string) (string, error) {
	if root := load.ModuleRoot(dir); root != "" {
		return root, nil
	}
	return "", fmt.Errorf("there is no go.mod in %s or above it", escape.Text(dir))
}

// shown is how many lines of code a finding of a sample has, from its own on.
const shown = 3

// writeSample prints the sampled findings and how to judge them. cfgPath is the
// --config that found them, which a judgment needs too.
func (j *judging) writeSample(w io.Writer, judged [][]baseline.Judgment, cfgPath string) error {
	rel := relativeTo(j.dir)
	sampled, read := 0, 0
	for i, f := range j.findings {
		if !f.Sampled {
			continue
		}
		sampled++
		mark := ""
		if len(judged[i]) > 0 {
			read++
			mark = " [judged: " + verdicts(judged[i]) + "]"
		}
		is := f.Issue
		fmt.Fprintf(w, "%s:%d:%d: %s: %s%s\n", escape.Text(rel(is.Pos.Filename)), is.Pos.Line, is.Pos.Column, escape.Text(is.Rule), escape.Line(report.RelativeText(is, rel)), mark)
		written := is.Written()
		src, err := j.lines(written.Filename)
		if err != nil {
			return err
		}
		if written.Line < 1 || written.Line > len(src) {
			continue
		}
		code := src[written.Line-1:]
		code = code[:min(len(code), shown)]
		for len(code) > 1 && strings.TrimSpace(code[len(code)-1]) == "" {
			code = code[:len(code)-1]
		}
		indent := commonIndent(code)
		for _, line := range code {
			line = strings.ReplaceAll(strings.TrimPrefix(line, indent), "\t", "    ")
			fmt.Fprintln(w, strings.TrimRight("    "+escape.Text(line), " "))
		}
	}
	fmt.Fprintf(w, "%d of %s, %d judged\n", sampled, count(len(j.findings), "finding"), read)
	if read < sampled {
		feedback := "      golyze feedback " + shellWord(j.rule) + " <file>:<line>"
		if cfgPath != "" {
			feedback += " --config " + shellWord(cfgPath)
		}
		fmt.Fprintf(w, "next: for each finding, run\n%s --useful\n%s --not-useful --reason \"...\"\n", feedback, feedback)
	}
	return nil
}

// commonIndent is the space that all lines with more than space start with.
func commonIndent(lines []string) string {
	var out string
	first := true
	for _, line := range lines {
		text := strings.TrimLeft(line, " \t")
		if text == "" {
			continue
		}
		indent := line[:len(line)-len(text)]
		if first {
			out, first = indent, false
		}
		for !strings.HasPrefix(indent, out) {
			out = out[:len(out)-1]
		}
	}
	return out
}

func verdicts(judgments []baseline.Judgment) string {
	var out []string
	for _, useful := range []bool{true, false} {
		if slices.ContainsFunc(judgments, func(j baseline.Judgment) bool { return j.Useful == useful }) {
			out = append(out, map[bool]string{true: "useful", false: "not useful"}[useful])
		}
	}
	return strings.Join(out, " and ")
}

// setupFeedback is `golyze feedback`: it records, in a new file, whether a finding
// was useful.
func setupFeedback(fs *flag.FlagSet) runFunc {
	useful := fs.Bool("useful", false, "the finding is worth fixing")
	notUseful := fs.Bool("not-useful", false, "the finding is not worth fixing")
	reason := fs.String("reason", "", "why, which --not-useful needs")
	cfgPath := fs.String("config", "", "use this configuration for every file, as golyze run does")
	return func(inv invocation) int {
		fail := func(err error) int {
			printError(inv.stderr, err)
			return 2
		}
		if *useful == *notUseful {
			return fail(errors.New("say with --useful or --not-useful what the finding is"))
		}
		if *notUseful && strings.TrimSpace(*reason) == "" {
			return fail(errors.New("say with --reason why the finding is not useful"))
		}
		dir, err := os.Getwd()
		if err != nil {
			return fail(err)
		}
		file, line, err := placeArg(inv.args[1])
		if err != nil {
			return fail(err)
		}
		if !filepath.IsAbs(file) {
			file = filepath.Join(dir, file)
		}
		root, err := moduleRootOf(filepath.Dir(file))
		if err != nil {
			return fail(err)
		}
		j, code, done := judge(inv, "feedback", *cfgPath, dir, root, inv.args[0])
		if done {
			return code
		}
		at := slices.IndexFunc(j.findings, func(f engine.Finding) bool {
			// The names alone, for a //line directive that names no file.
			return f.Issue.Pos.Line == line && (realPlace(f.Issue.Pos.Filename) == realPlace(file) || sameFile(f.Issue.Pos.Filename, file))
		})
		if at < 0 {
			return fail(fmt.Errorf("there is no finding of %s at %s:%d", j.rule, escape.Text(relativeTo(dir)(file)), line))
		}
		f := j.findings[at]
		state, err := j.state(f)
		if err != nil {
			return fail(err)
		}
		name, err := fromRoot(root, f.Issue.Pos.Filename)
		if err != nil {
			return fail(err)
		}
		g := baseline.Judgment{
			Rule: j.rule, Detects: state.Detects, Options: state.Options,
			Useful: *useful, Sampled: f.Sampled,
			Entry: f.Entry.String(), At: name + ":" + strconv.Itoa(line), Code: f.Code, Nth: f.Nth, Of: f.Of, Reason: strings.TrimSpace(*reason),
		}
		if state.Detects == "" {
			if strings.HasPrefix(j.rule, "local/") {
				return fail(fmt.Errorf("golyze does not know what %s detects, so the judgment would never count", j.rule))
			}
			g.Golyze = version()
		}
		judged, unread := j.judged()
		path, err := baseline.AddJudgment(root, g)
		if err != nil {
			return fail(err)
		}
		fmt.Fprintf(inv.stdout, "wrote %s\n", escape.Text(relativeTo(dir)(path)))
		if unread != nil {
			// The new judgment needs none of the others.
			fmt.Fprintf(inv.stderr, "golyze: cannot tell whether the finding has another judgment: %s\n", escape.Line(unread.Error()))
			return 0
		}
		sayOther(inv.stderr, g, judged[at], relativeTo(dir))
		return 0
	}
}

// sayOther names the judgments of a finding that contradict a new one, which
// replaces none of them.
func sayOther(w io.Writer, g baseline.Judgment, before []baseline.Judgment, rel func(string) string) {
	other := slices.DeleteFunc(slices.Clone(before), func(b baseline.Judgment) bool { return b.Useful == g.Useful })
	if len(other) == 0 {
		return
	}
	var files []string
	for _, b := range other {
		files = append(files, escape.Text(rel(b.Path)))
	}
	fmt.Fprintf(w, "golyze: the finding is also judged %s, in %s; to take a judgment back, delete its file\n", verdicts(other), strings.Join(files, " and "))
}

// fromRoot is the path of a file of the module from its root, with slashes,
// however the two spell the directory.
func fromRoot(root, file string) (string, error) {
	rel, err := filepath.Rel(real(root), realPlace(file))
	return filepath.ToSlash(rel), err
}

// realPlace resolves the links of the directories of a file, which may not be
// there, as one that a //line directive names. The name itself stays.
func realPlace(file string) string {
	return filepath.Join(realDir(filepath.Dir(file)), filepath.Base(file))
}

// realDir is real for the part of a directory that exists.
func realDir(dir string) string {
	if _, err := os.Stat(dir); err == nil || filepath.Dir(dir) == dir {
		return real(dir)
	}
	return filepath.Join(realDir(filepath.Dir(dir)), filepath.Base(dir))
}

// placeArg reads <file>:<line>, which a column can follow, as the findings have it.
func placeArg(arg string) (file string, line int, err error) {
	parts := strings.Split(arg, ":")
	n := len(parts)
	number := func(s string) (int, bool) {
		v, err := strconv.Atoi(s)
		return v, err == nil && v > 0
	}
	if n >= 3 {
		if _, ok := number(parts[n-1]); ok {
			if line, ok := number(parts[n-2]); ok {
				return strings.Join(parts[:n-2], ":"), line, nil
			}
		}
	}
	if n >= 2 {
		if line, ok := number(parts[n-1]); ok {
			return strings.Join(parts[:n-1], ":"), line, nil
		}
	}
	return "", 0, fmt.Errorf(`"%s" is no place (want <file>:<line>)`, escape.Text(arg))
}
