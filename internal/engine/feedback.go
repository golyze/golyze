package engine

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/golyze/golyze/internal/baseline"
	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/lazyregexp"
	"github.com/golyze/golyze/internal/linters"
	"github.com/golyze/golyze/internal/pathname"
	"github.com/golyze/golyze/internal/report"
)

// SampleSize is how many findings of a rule are read to judge it: with none of
// them wrong, the share of wrong ones is below 10% with 95% confidence.
const SampleSize = 30

// Finding is a finding of a rule that can be judged.
type Finding struct {
	Issue report.Issue
	Entry baseline.Entry
	// Code is the line of the finding, without the space around it.
	Code string
	// Nth counts, from 0 and in the order of the files, the findings before this
	// one that have its code in its declaration.
	Nth int
	// Of is how many findings have that code there, and 0 when this is the only one.
	Of int
	// Sampled: it is one of those to read.
	Sampled bool
	// Home is what tells apart the rules that have one ID, as home of
	// Findings returned it.
	Home string
}

// Findings returns the findings of a rule in the module in root, of a run with
// Compare, one for each line and in the order of the files. lines returns the
// lines of a file, and home which of the rules with the ID a finding is of,
// each of which has its own sample.
func (r *Result) Findings(root, rule string, lines func(file string) ([]string, error), home func(report.Issue) (string, error)) ([]Finding, error) {
	modules := r.modules()
	var out []Finding
	seen := map[string]bool{}
	for _, is := range r.Issues {
		if is.Rule != rule || is.Related {
			continue
		}
		// The two can spell the directory with other symbolic links.
		at := fmt.Sprintf("%s:%d", is.Pos.Filename, is.Pos.Line)
		module, e, ok := entryIn(is, modules)
		if seen[at] || !ok || !pathname.Same(module, root) {
			continue
		}
		seen[at] = true
		written := is.Written()
		src, err := lines(written.Filename)
		if err != nil {
			return nil, err
		}
		var code string
		if written.Line >= 1 && written.Line <= len(src) {
			code = strings.TrimSpace(src[written.Line-1])
		}
		of, err := home(is)
		if err != nil {
			return nil, err
		}
		out = append(out, Finding{Issue: is, Entry: e, Code: code, Home: of})
	}
	sample(out)
	return out, nil
}

// sample marks the findings to read. The choice depends only on the code of each
// finding, without its line number, so an edit elsewhere keeps it, and so does a
// rename of the rule. Findings with the same code in one declaration are told
// apart by their order: as one, they would be picked all or none, and the sample
// would say little about the rest.
func sample(findings []Finding) {
	type ranked struct {
		key string
		at  int
	}
	same := map[string]int{}
	all := make([]ranked, len(findings))
	identity := func(f Finding) string {
		return fmt.Sprintf("%q %t %q %q", f.Entry.Dir, f.Entry.Test, f.Entry.Decl, f.Code)
	}
	for i, f := range findings {
		id := identity(f)
		findings[i].Nth = same[id]
		same[id]++
		sum := sha256.Sum256([]byte(id + " " + strconv.Itoa(findings[i].Nth)))
		all[i] = ranked{hex.EncodeToString(sum[:]), i}
	}
	for i, f := range findings {
		if n := same[identity(f)]; n > 1 {
			findings[i].Of = n
		}
	}
	slices.SortFunc(all, func(a, b ranked) int { return cmp.Compare(a.key, b.key) })
	picked := map[string]int{}
	for _, r := range all {
		if home := findings[r.at].Home; picked[home] < SampleSize {
			picked[home]++
			findings[r.at].Sampled = true
		}
	}
}

// JudgmentsOf returns, for each finding, the judgments that are of it. A
// judgment is of a finding with its code in its declaration. Of several, it is
// the one at the same position among them while there are as many as then, since
// lines move. Otherwise one of them was added or removed, and it is the one at
// its line or none, so that fixing one does not move its mark to another. A line
// that was removed can still bring another of them to that number.
func JudgmentsOf(findings []Finding, judgments []baseline.Judgment) [][]baseline.Judgment {
	out := make([][]baseline.Judgment, len(findings))
	for _, j := range judgments {
		e, err := baseline.ParseEntry(j.Entry)
		if err != nil {
			continue
		}
		var same []int
		for i, f := range findings {
			if f.Entry.Dir == e.Dir && f.Entry.Test == e.Test && f.Entry.Decl == e.Decl && f.Code == j.Code {
				same = append(same, i)
			}
		}
		_, line := j.Place()
		best := slices.IndexFunc(same, func(i int) bool { return findings[i].Issue.Pos.Line == line })
		if len(same) == max(j.Of, 1) {
			best = j.Nth
		}
		if best >= 0 {
			out[same[best]] = append(out[same[best]], j)
		}
	}
	return out
}

// RuleState is what a rule is for one file. A judgment of a finding there counts
// as long as the rule detects the same.
type RuleState struct {
	// Off: the rule is turned off for the file, or its premise does not hold in the
	// module.
	Off bool
	// Detects is what a rule of the repository detects, and "" for a built-in one.
	Detects string
	// Options are those that .golyze.yaml has for the file.
	Options map[string]any
}

// ConfiguredState is StateOf with what the configuration says alone.
func ConfiguredState(c *config.Config, id, file string) RuleState {
	if c.LevelFor(id, file) == config.Off || c.Ignored(file) {
		return RuleState{Off: true}
	}
	entry, _, _ := c.OptionsIn(id, c.Matching(file))
	return RuleState{Options: entry.Options}
}

// StateOf returns what a rule is for a file under its configuration. from is the
// directory that relative paths in it start at.
func (rr *RuleReader) StateOf(from string, c *config.Config, id, file string) RuleState {
	out := ConfiguredState(c, id, file)
	if out.Off {
		return out
	}
	if !strings.HasPrefix(id, "local/") {
		return out
	}
	if home := rr.HomeOf(from, c, id); home != "" {
		out.Detects = rr.goRules(home)
	}
	return out
}

// HomeOf returns the directory of rules that has the rule with an ID for a
// configuration, and "" for a built-in rule or when none that it sees has it.
// from is that of StateOf.
func (rr *RuleReader) HomeOf(from string, c *config.Config, id string) string {
	var dirs []string
	for _, dir := range c.RuleDirs {
		if !filepath.IsAbs(dir) {
			dir = filepath.Join(from, dir)
		}
		dirs = append(dirs, dir)
	}
	var out string
	for _, m := range GoModules(dirs) {
		if slices.Contains(rr.homes[id], m) {
			out = m
		}
	}
	return out
}

// IsStyle reports whether a rule is marked as one about style under a
// configuration: golyze marks its own, and a repository those that it has.
func IsStyle(c *config.Config, id string) (bool, error) {
	if !strings.HasPrefix(id, "local/") {
		chk, err := linters.Lookup(id)
		return err == nil && chk.Style, err
	}
	return marked(c, id), nil
}

// marked reports whether .golyze.yaml marks a Go rule as one about style.
func marked(c *config.Config, id string) bool {
	style := c.Rules[id].Style
	return style != nil && *style
}

// Counts reports whether a judgment of a finding in the file still counts.
func (s RuleState) Counts(j baseline.Judgment) bool {
	source, options := s.Changed(j)
	return !s.Off && !source && !options
}

// Changed reports whether the source of the rules, or the options, are others than
// when the finding was judged, in a file that has the rule on.
func (s RuleState) Changed(j baseline.Judgment) (source, options bool) {
	if s.Off {
		return false, false
	}
	return j.Detects != s.Detects, !sameOptions(j.Options, s.Options)
}

// sameOptions compares what two sets of options say, whichever types hold it.
func sameOptions(a, b map[string]any) bool {
	text := func(m map[string]any) string {
		if len(m) == 0 {
			return ""
		}
		data, err := yaml.Marshal(m)
		if err != nil {
			return err.Error()
		}
		return string(data)
	}
	return text(a) == text(b)
}

// Usefulness is what the judgments of a rule that still count say about it, by
// the findings they are of.
type Usefulness struct {
	// Judged counts the findings that `golyze rule sample` had picked, and
	// NotUseful those of them that are not useful.
	Judged, NotUseful int
	// Others counts the findings that were only judged when they were reported on
	// their own. Those are mostly bad ones.
	Others int
	// All: every finding that the rule has now is one of Judged.
	All bool
}

// Known reports whether there are enough judgments to give the share of findings
// that are not useful.
func (u Usefulness) Known() bool { return u.Judged >= SampleSize || u.All }

// AboveBar reports whether more than 10% of the judged findings are not useful,
// and BelowBar whether less than 10% are. Both are false at exactly 10%.
func (u Usefulness) AboveBar() bool { return u.NotUseful*10 > u.Judged }

// BelowBar is described at AboveBar.
func (u Usefulness) BelowBar() bool { return u.NotUseful*10 < u.Judged }

var identifier = lazyregexp.New(`[\p{L}_][\p{L}\p{Nd}_]*`)

// judgedCode is what a judgment tells of its finding under another name.
type judgedCode struct{ kind, code, decl string }

// codeOf leaves out the line, which can move. A function takes no name of a
// file, so it cannot have been what stands outside one, and neither can an init
// be a _.
func codeOf(j baseline.Judgment) judgedCode {
	e, err := baseline.ParseEntry(j.Entry)
	if err != nil {
		return judgedCode{kind: j.Path, code: j.Code}
	}
	kind, _, outside := strings.Cut(e.Decl, baseline.FileMark)
	if !outside {
		return judgedCode{"named", j.Code, e.Decl}
	}
	return judgedCode{kind: kind, code: j.Code}
}

// sameAs reports whether the two can be of one line, before and after a rename.
// The line of a finding on a signature has the name that changed, so the names
// of both declarations are left out of both lines: a body can use one of them
// for something else.
func (c judgedCode) sameAs(d judgedCode) bool {
	if c.kind != d.kind {
		return false
	}
	names := identifier.Get().FindAllString(c.decl+" "+d.decl, -1)
	without := func(code string) string {
		return identifier.Get().ReplaceAllStringFunc(code, func(word string) string {
			if slices.Contains(names, word) {
				return "?"
			}
			return word
		})
	}
	return without(c.code) == without(d.code)
}

// declaredIn reports whether a package of the module in root still has the
// declaration of an entry.
func declaredIn(root string) func(baseline.Entry) bool {
	sources := map[string]*baseline.Source{}
	return func(e baseline.Entry) bool {
		if sources[e.Dir] == nil {
			sources[e.Dir] = baseline.ReadSource(root, e.Dir)
		}
		return sources[e.Dir].Declares(e)
	}
}

// keyOf is the same for the judgments of one finding. A judgment that lost its
// finding, as after its line moved among equal ones, can be of a finding that
// another judgment still has.
func keyOf(j baseline.Judgment) string {
	e, err := baseline.ParseEntry(j.Entry)
	if err != nil {
		return j.Path
	}
	return fmt.Sprintf("%q %t %q %q %d %d", e.Dir, e.Test, e.Decl, j.Code, j.Nth, j.Of)
}

// Measure counts the judgments of one rule in the module in root, all of which
// still count. current has, for each finding that the rule has now, those that
// are of it, as JudgmentsOf returns them, and gone has the others. A judgment of a
// finding that was fixed or suppressed counts as before: otherwise fixing what is
// right would leave a rule with what is wrong. A finding is not useful when one of
// its judgments from the sample says so.
//
// A judgment whose declaration is gone can be of a finding that has another name
// or file now, and was judged again. It counts with a judged finding that has its
// code, apart from the names of the two declarations, as one, whether that one
// is still a finding or not.
func Measure(root string, current [][]baseline.Judgment, gone []baseline.Judgment) Usefulness {
	type finding struct {
		sampled, notUseful bool
		// code is what an earlier name of the finding has too, and taken is set
		// once one counts with it.
		code  judgedCode
		taken bool
	}
	declared := declaredIn(root)
	add := func(f *finding, j baseline.Judgment) {
		f.sampled = f.sampled || j.Sampled
		f.notUseful = f.notUseful || j.Sampled && !j.Useful
	}
	byKey, byPlace := map[string]*finding{}, map[string][]*finding{}
	var all, earlier, declaredStill []*finding
	out := Usefulness{All: len(current) > 0}
	now := make([]*finding, len(current))
	for i, judgments := range current {
		if len(judgments) == 0 {
			out.All = false
			continue
		}
		now[i] = &finding{code: codeOf(judgments[0])}
		all = append(all, now[i])
		for _, j := range judgments {
			add(now[i], j)
			byKey[keyOf(j)] = now[i]
			byPlace[j.At] = append(byPlace[j.At], now[i])
		}
	}
	for _, j := range gone {
		f := byKey[keyOf(j)]
		e, err := baseline.ParseEntry(j.Entry)
		renamed := err == nil && !declared(e)
		// The same code at the same line under another name is one finding,
		// however often it was renamed.
		if renamed && f == nil {
			i := slices.IndexFunc(byPlace[j.At], func(f *finding) bool { return f.code.sameAs(codeOf(j)) })
			if i >= 0 {
				f = byPlace[j.At][i]
				f.taken = true
			}
		}
		if f == nil {
			f = &finding{code: codeOf(j)}
			all = append(all, f)
			if renamed {
				earlier = append(earlier, f)
			} else {
				declaredStill = append(declaredStill, f)
			}
		}
		byKey[keyOf(j)] = f
		if renamed {
			byPlace[j.At] = append(byPlace[j.At], f)
		}
		add(f, j)
	}
	for _, f := range now {
		if f != nil && !f.sampled {
			out.All = false
		}
	}
	// A judgment under the new name outlasts its finding, as after a fix. Those
	// that the rule has now come first.
	later := slices.Concat(now, declaredStill)
	// Those with the same verdict first, so that the share stays what it was.
	merged := map[*finding]bool{}
	for _, alike := range []func(a, b *finding) bool{
		func(a, b *finding) bool { return a.sampled == b.sampled && a.notUseful == b.notUseful },
		func(a, b *finding) bool { return a.sampled == b.sampled },
		func(a, b *finding) bool { return true },
	} {
		for _, old := range earlier {
			if merged[old] {
				continue
			}
			i := slices.IndexFunc(later, func(f *finding) bool {
				return f != nil && !f.taken && f.code.sameAs(old.code) && alike(old, f)
			})
			if i < 0 {
				continue
			}
			f := later[i]
			f.sampled, f.notUseful = f.sampled || old.sampled, f.notUseful || old.notUseful
			f.taken, merged[old] = true, true
		}
	}
	for _, f := range all {
		switch {
		case merged[f]:
		case !f.sampled:
			out.Others++
		case f.notUseful:
			out.Judged++
			out.NotUseful++
		default:
			out.Judged++
		}
	}
	return out
}

// Judged is a rule's findings with the judgments of them.
type Judged struct {
	Findings []Finding
	// Current has the judgments that count for each finding, and Others those of
	// none of them.
	Current [][]baseline.Judgment
	Others  []baseline.Judgment
	// Ended and EndedOthers are the same for those that a change ended.
	Ended       [][]baseline.Judgment
	EndedOthers []baseline.Judgment
}

// NotAgain returns the ended judgments whose finding has none that counts: open
// has those of a finding that the rule still has, again these findings, and lost
// those of a finding that is gone.
//
// An ended judgment that lost its place, as after a rename, goes one for one with
// a finding that has its code and no ended judgment of its own, first with one
// that was judged since. One that nobody judged has to be in the sample: whether
// the old one was renamed or removed is unknown, and the sample is to be read
// anyway.
func (r Judged) NotAgain(root string) (open []baseline.Judgment, again []Finding, lost []baseline.Judgment) {
	taken := make([]bool, len(r.Findings))
	for i, ended := range r.Ended {
		if len(ended) == 0 {
			continue
		}
		taken[i] = true
		if len(r.Current[i]) == 0 {
			open, again = append(open, ended...), append(again, r.Findings[i])
		}
	}
	since := map[string]baseline.Judgment{}
	for _, j := range r.Others {
		since[keyOf(j)] = j
	}
	var keys []string
	byKey := map[string][]baseline.Judgment{}
	for _, j := range r.EndedOthers {
		key := keyOf(j)
		if byKey[key] == nil {
			keys = append(keys, key)
		}
		byKey[key] = append(byKey[key], j)
	}
	keys = slices.DeleteFunc(keys, func(key string) bool {
		_, ok := since[key]
		delete(since, key)
		return ok
	})
	declared := declaredIn(root)
	for _, key := range keys {
		ended := byKey[key]
		// A record that is read has an entry that parses.
		e, _ := baseline.ParseEntry(ended[0].Entry)
		code, renamed := codeOf(ended[0]), !declared(e)
		alike := func(j baseline.Judgment) bool {
			at, _ := baseline.ParseEntry(j.Entry)
			same := at.Dir == e.Dir && at.Test == e.Test && at.Decl == e.Decl && j.Code == ended[0].Code
			return same || renamed && code.sameAs(codeOf(j))
		}
		find := func(judged bool) int {
			for i, f := range r.Findings {
				if !taken[i] && (len(r.Current[i]) > 0) == judged && (judged || f.Sampled) &&
					alike(baseline.Judgment{Entry: f.Entry.String(), Code: f.Code}) {
					taken[i] = true
					return i
				}
			}
			return -1
		}
		if find(true) >= 0 {
			continue
		}
		if i := find(false); i >= 0 {
			open, again = append(open, ended...), append(again, r.Findings[i])
			continue
		}
		fixed := slices.Sorted(maps.Keys(since))
		if i := slices.IndexFunc(fixed, func(k string) bool { return alike(since[k]) }); i >= 0 {
			delete(since, fixed[i])
			continue
		}
		lost = append(lost, ended...)
	}
	return open, again, lost
}
