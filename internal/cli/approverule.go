package cli

import (
	"fmt"
	"maps"
	"path/filepath"
	"slices"

	"github.com/golyze/golyze/internal/baseline"
	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/engine"
)

// approveRule accepts what a rule of the repository detects now, in the record
// beside the rule, and returns the path of the new file. dir is where to look for
// the rule, and above it. It needs neither a lint nor a go.mod.
func approveRule(dir, key, reason string) (string, error) {
	in, hash, err := engine.NewRuleReader().Nearest(dir, key)
	if err != nil {
		return "", err
	}
	k, _ := baseline.ParseRuleKey(key)
	at := filepath.ToSlash(filepath.Join(".golyze", "rules", k.Name+".yaml"))
	switch {
	case k.File != "":
		at = k.File
	case k.Name == "":
		at = ".golyze/rules"
	}
	if in == "" {
		return "", fmt.Errorf("there is no %q in this directory or one above it: %s does not have it; run this where the rule is", key, at)
	}
	record, err := baseline.Load(in)
	if err != nil {
		return "", err
	}
	if record.AcceptsRule(key, hash) {
		return "", fmt.Errorf("the baseline accepts %q as it is, so there is nothing to approve", key)
	}
	return baseline.ApproveRules(in, map[string]string{key: hash}, at, reason)
}

// acceptedRules are what rules detect, by the key of a baseline.RulePart, as
// baseline.Approve takes them.
type acceptedRules map[string]string

// byRecord sorts parts of rules by the directory of their record, which is one of
// modules when that is another name of it.
func byRecord(parts []baseline.RulePart, modules []string) map[string]acceptedRules {
	out := map[string]acceptedRules{}
	for _, p := range parts {
		dir := p.Dir
		for _, m := range modules {
			if sameFile(m, dir) {
				dir = m
			}
		}
		if out[dir] == nil {
			out[dir] = acceptedRules{}
		}
		out[dir][p.Key] = p.Hash
	}
	return out
}

// rulesToRecord returns, by the directory of their record, what the rules of the
// repository detect that no record accepts.
func (u unrecorded) rulesToRecord(o engine.Options) (map[string]acceptedRules, error) {
	var all []baseline.RulePart
	for _, module := range u.ModuleDirs {
		r, err := baseline.Load(module)
		if err != nil {
			return nil, err
		}
		parts, err := u.RulesToRecord(o, module, r)
		if err != nil {
			return nil, err
		}
		all = append(all, parts...)
	}
	return byRecord(all, u.ModuleDirs), nil
}

// approveNewConfig accepts a new configuration together with the rules that no
// record knows yet. Without those, the next run would miss them. It returns the new
// files, that of the configuration first.
func approveNewConfig(o engine.Options, module string, record *baseline.Record, c baseline.ConfigChange, now *config.Config, reason string) ([]string, error) {
	parts, err := engine.NewRuleReader().NewRules(o, module, record, c.File, now)
	if err != nil {
		return nil, err
	}
	rules := byRecord(parts, []string{module})
	own := rules[module]
	delete(rules, module)
	var others []string
	for _, dir := range slices.Sorted(maps.Keys(rules)) {
		path, err := baseline.ApproveRules(dir, rules[dir], c.File, reason)
		if err != nil {
			return nil, err
		}
		others = append(others, path)
	}
	path, err := baseline.ApproveConfig(module, c, own, c.File, reason)
	return append([]string{path}, others...), err
}

// isRuleKey reports whether an argument of golyze approve is about what a rule of
// the repository detects, such as local/no-time-now.
func isRuleKey(entry string) bool {
	_, ok := baseline.ParseRuleKey(entry)
	return ok
}
