package baseline

import (
	"bytes"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"gopkg.in/yaml.v3"

	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/detects"
	"github.com/golyze/golyze/internal/escape"
)

// RulePart is a part of what a repository's own rule detects: the file of a
// pattern rule, the module that Go rules are in, a premise that a configuration
// file gives a rule, or the mark of a style rule, with which golyze rule demote
// can approve a lower level by itself. While the rule is at warning or error, the
// record beside the part has to accept it. One that no record has is new, and
// passes, unless the record of the configuration already has the rule at one of
// these levels.
type RulePart struct {
	// Dir is the directory whose .golyze has the record of the part.
	Dir string
	// Key names the part there: local/<name>, GoRules, a PremiseKey or a StyleKey.
	Key  string
	Hash string // see package detects
	// Rule is the ID of the rule.
	Rule string
	// Guess: it is one of several modules, and golyze does not know which of them
	// has the Go rule.
	Guess bool
	// File and Line are where it is written.
	File string
	Line int
}

// GoRules is the key of the Go rules in a directory. They count as one, since
// golyze cannot tell which of them a function is for.
const GoRules = localRule + "*.go"

const (
	localRule = "local/"
	premiseOf = " premise"
	styleOf   = " style"
)

// PremiseKey is the key of the premise that a configuration file has for a rule.
func PremiseKey(file, rule string) string { return file + ":" + rule + premiseOf }

// StyleKey is the key of the mark of a style rule: that of a pattern rule is in its
// own file, for which file is "", and that of a Go rule in a configuration file.
func StyleKey(file, rule string) string {
	if file != "" {
		rule = file + ":" + rule
	}
	return rule + styleOf
}

// RuleKey is a key of a RulePart, taken apart.
type RuleKey struct {
	// Name is that of the rule, without "local/", and "" for GoRules.
	Name string
	// File is the configuration file of a premise, or of the mark of a Go rule.
	File string
	// Style: it is the mark of a style rule.
	Style bool
}

// of returns the same key for another rule.
func (k RuleKey) of(id string) string {
	switch {
	case k.Style:
		return StyleKey(k.File, id)
	case k.File != "":
		return PremiseKey(k.File, id)
	}
	return id
}

// ParseRuleKey reads the key of a part, and is false for anything else that an
// approval can name, such as the configuration local/golyze.yaml.
func ParseRuleKey(key string) (RuleKey, bool) {
	if key == GoRules {
		return RuleKey{}, true
	}
	var out RuleKey
	key, out.Style = strings.CutSuffix(key, styleOf)
	premise, ok := strings.CutSuffix(key, premiseOf)
	if ok && out.Style {
		return out, false
	}
	if ok || out.Style && strings.Contains(key, ":") {
		if out.File, key, ok = strings.Cut(premise, ":"); !ok || !IsConfigName(out.File) || strings.Contains(out.File, "/") {
			return out, false
		}
	}
	name, ok := strings.CutPrefix(key, localRule)
	out.Name = name
	return out, ok && name != "" && !escape.Needed(name) && filepath.Ext(name) != extension && !strings.ContainsAny(name, "/:*") && !strings.ContainsFunc(name, unicode.IsSpace)
}

// hashes are those that a file accepts for a part: one, or a list in the summary
// while the part is none of those that were approved.
type hashes []string

// UnmarshalYAML reads a hash or a list of them.
func (h *hashes) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind == yaml.SequenceNode {
		return n.Decode((*[]string)(h))
	}
	var one string
	err := n.Decode(&one)
	*h = hashes{one}
	return err
}

func each(rules map[string]string) map[string]hashes {
	out := map[string]hashes{}
	for key, hash := range rules {
		out[key] = hashes{hash}
	}
	return out
}

func readRules(rules map[string]hashes, out map[string][]string) error {
	for _, key := range slices.Sorted(maps.Keys(rules)) {
		if _, ok := ParseRuleKey(key); !ok {
			return fmt.Errorf("%q is no rule of this repository (want %s<name>)", key, localRule)
		}
		if len(rules[key]) == 0 {
			return fmt.Errorf("%q has no value, which golyze does not write", key)
		}
		for _, hash := range rules[key] {
			if !detects.Valid(hash) {
				return fmt.Errorf("%q has the value %q, which golyze does not write", key, hash)
			}
		}
		out[key] = rules[key]
	}
	return nil
}

func writeRules(rules map[string]hashes) string {
	if len(rules) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("rules:\n")
	for _, key := range slices.Sorted(maps.Keys(rules)) {
		var quoted []string
		for _, hash := range rules[key] {
			quoted = append(quoted, strconv.Quote(hash))
		}
		value := strings.Join(quoted, ", ")
		if len(quoted) > 1 {
			value = "[" + value + "]"
		}
		fmt.Fprintf(&b, "  %s: %s\n", strconv.Quote(key), value)
	}
	return b.String()
}

// AcceptsRule reports whether the record accepts a hash for a part.
func (r *Record) AcceptsRule(key, hash string) bool { return slices.Contains(r.rules[key], hash) }

// requires reports whether the record has a rule of a configuration at warning or
// error, for some files at least.
func (r *Record) requires(file, rule string) bool {
	return r.LevelOf(file, rule) >= config.Warning || slices.ContainsFunc(r.summaries[file], func(s config.Summary) bool {
		return slices.ContainsFunc(s.Overrides, func(o config.SummaryOverride) bool { return o.Rules[rule] >= config.Warning })
	})
}

// Records are those of several directories, each read once.
type Records struct {
	by map[string]*Record
	// Read are those that In read.
	Read []*Record
}

// RecordsWith has these already.
func RecordsWith(have ...*Record) *Records {
	rs := &Records{by: map[string]*Record{}}
	for _, r := range have {
		rs.by[realDir(r.root)] = r
	}
	return rs
}

// realDir makes one name of the several that links give a directory. Two records
// of one directory would each write their own files.
func realDir(dir string) string {
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		return real
	}
	return filepath.Clean(dir)
}

// In returns the record in a directory.
func (rs *Records) In(dir string) (*Record, error) {
	name := realDir(dir)
	if rs.by[name] == nil {
		r, err := Load(dir)
		if err != nil {
			return nil, err
		}
		rs.by[name], rs.Read = r, append(rs.Read, r)
	}
	return rs.by[name], nil
}

// Verdict is what the records say of a part.
type Verdict int

const (
	Accepted Verdict = iota
	// Added: the rule is new, and needs no approval.
	Added
	// Changed: the record accepted something else.
	Changed
	// Unknown: the rule was accepted, but no record has this part of it.
	Unknown
)

// Judged is a part and what the records say of it.
type Judged struct {
	RulePart
	Verdict Verdict
}

// Judge tells what the records say of the parts of the rules that a configuration
// has at warning or error. of is the record of the configuration, which goes by file
// there. A guess that no record has is left out when one has another guess for the
// same rule.
func (rs *Records) Judge(of *Record, file string, parts []RulePart) ([]Judged, error) {
	var out []Judged
	told := map[string]bool{}
	for _, p := range parts {
		verdict, err := rs.judge(of, file, p)
		if err != nil {
			return nil, err
		}
		out = append(out, Judged{p, verdict})
		if p.Guess && (verdict == Accepted || verdict == Changed) {
			told[p.Rule] = true
		}
	}
	return slices.DeleteFunc(out, func(j Judged) bool { return j.Guess && j.Verdict == Unknown && told[j.Rule] }), nil
}

func (rs *Records) judge(of *Record, file string, p RulePart) (Verdict, error) {
	r, err := rs.In(p.Dir)
	switch {
	case err != nil:
		return Unknown, err
	case r.AcceptsRule(p.Key, p.Hash):
		return Accepted, nil
	case len(r.rules[p.Key]) > 0:
		return Changed, nil
	case of.requires(file, p.Rule):
		return Unknown, nil
	}
	return Added, nil
}

// ApproveRules adds a file to the record in root that accepts parts of rules, by
// their keys.
func ApproveRules(root string, rules map[string]string, at, reason string) (string, error) {
	data := []byte("# What a rule detects, as `golyze approve` allows it.\n" + writeRules(each(rules)))
	data = fmt.Appendf(data, "at: %s\nreason: %s\n", strconv.Quote(at), strconv.Quote(reason))
	if _, err := parse(data); err != nil {
		return "", err
	}
	return create(root, data)
}

// Rules tells a compaction about the rules of the repository.
type Rules struct {
	// Parts lists those of the rules that a configuration has at warning or error.
	Parts func(c *config.Config) []RulePart
	// Beside lists the directories of the files that a configuration is made of.
	Beside func(c *config.Config) []string
	// Now returns the hash of a part as it is, and "" when it is gone.
	Now func(dir, key string) (string, error)
	// Unmarked reports whether a key is that of the mark of a style rule that is
	// there without it.
	Unmarked func(dir, key string) (bool, error)
}

// compactRules returns what the summary file accepts of the rules in the
// directory of the record: what is there now if it was accepted, and what is new
// with a configuration of configs, which go by the names that r has for them.
// Rules in other directories get the same in the record there.
func (r *Record) compactRules(c *Compaction, configs map[string]*config.Config, in Rules) (map[string]hashes, error) {
	type place struct {
		of  *Record
		key string
	}
	records, added, unknown := RecordsWith(r), map[place]RulePart{}, map[place]bool{}
	for _, file := range slices.Sorted(maps.Keys(configs)) {
		judged, err := records.Judge(r, file, in.Parts(configs[file]))
		if err != nil {
			return nil, err
		}
		for _, j := range judged {
			p := j.RulePart
			of, _ := records.In(p.Dir)
			switch at := (place{of, p.Key}); j.Verdict {
			case Added:
				if err := p.Recordable(); err != nil {
					return nil, err
				}
				added[at] = p
			case Changed, Unknown:
				unknown[at] = true
				if !slices.ContainsFunc(c.Rules, p.Same) {
					c.Rules = append(c.Rules, p)
				}
			}
		}
	}
	// No part leads to the record beside an extended file whose mark is gone.
	for _, file := range slices.Sorted(maps.Keys(configs)) {
		for _, dir := range in.Beside(configs[file]) {
			of, err := Load(dir)
			if err != nil {
				return nil, err
			}
			if slices.ContainsFunc(slices.Collect(maps.Keys(of.rules)), func(key string) bool { k, _ := ParseRuleKey(key); return k.Style }) {
				if _, err := records.In(dir); err != nil {
					return nil, err
				}
			}
		}
	}
	settled := func(of *Record) (map[string]hashes, error) {
		out := map[string]hashes{}
		for at, p := range added {
			if at.of == of && !unknown[at] {
				out[at.key] = hashes{p.Hash}
			}
		}
		for key, accepted := range of.rules {
			now, err := in.Now(of.root, key)
			if err != nil {
				return nil, err
			}
			if k, _ := ParseRuleKey(key); k.Style && now == "" {
				// All marks have one hash, so one that a person took away would come
				// back without an approval.
				if unmarked, err := in.Unmarked(of.root, key); err != nil {
					return nil, err
				} else if unmarked {
					continue
				}
			}
			// Dropping those of a rule that is gone would make it new when it comes
			// back, also for modules that this compaction does not see.
			if out[key] = slices.Compact(slices.Sorted(slices.Values(accepted))); slices.Contains(accepted, now) {
				out[key] = hashes{now}
			}
		}
		return out, nil
	}
	for _, of := range records.Read {
		rules, err := settled(of)
		if err != nil {
			return nil, err
		}
		if err := of.foldRules(c, rules); err != nil {
			return nil, err
		}
	}
	return settled(r)
}

// Same reports whether two are about the same part, as it is now or was.
func (p RulePart) Same(other RulePart) bool { return p.Dir == other.Dir && p.Key == other.Key }

// Recordable returns an error when a record cannot name the part.
func (p RulePart) Recordable() error {
	if _, ok := ParseRuleKey(p.Key); !ok {
		return fmt.Errorf("%s cannot be recorded, because its name has a character that the baseline does not take", escape.Text(p.Rule))
	}
	return nil
}

// summaryFile returns what is in the file that only a compaction writes.
func (r *Record) summaryFile() (document, error) {
	for _, f := range r.Files[:r.snapshots] {
		if f.Path == r.summaryPath() {
			return parse(f.Data)
		}
	}
	return document{}, nil
}

// foldRules writes the rules of a record that is not the one that is compacted.
// Everything else there stays, and so do the approvals that have more than rules.
func (r *Record) foldRules(c *Compaction, rules map[string]hashes) error {
	doc, err := r.summaryFile()
	if err != nil {
		return err
	}
	var had []byte
	folded := c.Folded
	onlyRules := r.empty() && len(r.summaries)+len(r.accepted) == 0
	for _, f := range r.Files {
		if f.Path == r.summaryPath() {
			had = f.Data
			continue
		}
		approval, err := parse(f.Data)
		if err != nil {
			return err
		}
		// What stays, a snapshot for one, can have an old ID, so renames stay with it.
		if len(approval.Renames) > 0 && !onlyRules {
			// The hash of a new rule with an old ID would count for the renamed one.
			for _, key := range slices.Sorted(maps.Keys(rules)) {
				if to := r.renames.recorded(key); to != key {
					return printable(pending(r.root, key, to))
				}
			}
			continue
		}
		if len(approval.Rules)+len(approval.Renames) > 0 && len(approval.Violations)+len(approval.Suppressions)+len(approval.Summaries)+len(approval.Config) == 0 {
			c.changes = append(c.changes, change{path: f.Path, old: f.Data})
			c.Folded++
		}
	}
	if path := r.readmePath(); c.Folded > folded && !exists(path) {
		c.changes = append(c.changes, change{path: path, new: []byte(readme)})
	}
	doc.Rules = rules
	want, err := formatSummary(doc)
	if err != nil {
		return err
	}
	if string(want) != string(had) {
		c.changes = append(c.changes, change{r.summaryPath(), had, want})
		c.RulesIn = append(c.RulesIn, r.root)
	}
	return nil
}

// formatSummary writes the file that only a compaction writes, or nil when there
// is nothing for it.
func formatSummary(doc document) ([]byte, error) {
	if len(doc.Summaries)+len(doc.Config)+len(doc.Rules) == 0 {
		return nil, nil
	}
	data, err := formatConfigurations(doc)
	return append([]byte(summaryComment), data...), err
}

// differs reports whether a new summary file has other configurations than the one
// that is there, and notes in c when it has other rules.
func (r *Record) differs(c *Compaction, now document) (bool, error) {
	had, err := r.summaryFile()
	if err != nil {
		return false, err
	}
	if !maps.EqualFunc(had.Rules, now.Rules, slices.Equal[hashes]) {
		c.RulesIn = append(c.RulesIn, r.root)
	}
	had.Rules, now.Rules = nil, nil
	before, err := formatSummary(had)
	if err != nil {
		return false, err
	}
	after, err := formatSummary(now)
	return !bytes.Equal(before, after), err
}

// HasRule reports whether the record accepts anything for a part.
func (r *Record) HasRule(key string) bool { return len(r.rules[key]) > 0 }
