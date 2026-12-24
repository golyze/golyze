package engine

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/golyze/golyze/internal/baseline"
	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/pattern"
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
}

// Findings returns the findings of a rule in the module in root, of a run with
// Compare, one for each line and in the order of the files. lines returns the
// lines of a file.
func (r *Result) Findings(root, rule string, lines func(file string) ([]string, error)) ([]Finding, error) {
	modules := r.modules()
	var out []Finding
	seen := map[string]bool{}
	for _, is := range r.Issues {
		if is.Rule != rule {
			continue
		}
		// The two can spell the directory with other symbolic links.
		at := fmt.Sprintf("%s:%d", is.Pos.Filename, is.Pos.Line)
		module, e, ok := entryIn(is, modules)
		if seen[at] || !ok || !sameDir(module, root) {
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
		out = append(out, Finding{Issue: is, Entry: e, Code: code})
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
	for _, r := range all[:min(len(all), SampleSize)] {
		findings[r.at].Sampled = true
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
	// Off: the rule is turned off for the file.
	Off bool
	// Detects is what a rule of the repository detects, and "" for a built-in one.
	Detects string
	// Options are those that golyze.yaml has for the file.
	Options map[string]any
}

// StateOf returns what a rule is for a file under its configuration. from is the
// directory that relative paths in it start at.
func (rr *RuleReader) StateOf(from string, c *config.Config, id, file string) RuleState {
	if c.LevelFor(id, file) == config.Off || c.Ignored(file) {
		return RuleState{Off: true}
	}
	entry, _, _ := c.OptionsIn(id, c.Matching(file))
	out := RuleState{Options: entry.Options}
	if !strings.HasPrefix(id, "local/") {
		return out
	}
	var dirs []string
	for _, dir := range c.RuleDirs {
		if !filepath.IsAbs(dir) {
			dir = filepath.Join(from, dir)
		}
		dirs = append(dirs, dir)
	}
	for _, f := range pattern.Files(dirs) {
		if "local/"+strings.TrimSuffix(filepath.Base(f), ".yaml") == id {
			out.Detects = rr.patternRule(f)
			return out
		}
	}
	for _, m := range goModules(dirs) {
		if slices.Contains(rr.homes[id], m) {
			out.Detects = rr.goRules(m)
		}
	}
	return out
}

// Counts reports whether a judgment of a finding in the file still counts.
func (s RuleState) Counts(j baseline.Judgment) bool {
	return !s.Off && j.Detects == s.Detects && sameOptions(j.Options, s.Options)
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
