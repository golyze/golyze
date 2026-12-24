package cli

import (
	"bytes"
	"cmp"
	"flag"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"github.com/golyze/golyze/internal/baseline"
	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/detects"
	"github.com/golyze/golyze/internal/engine"
	"github.com/golyze/golyze/internal/fix"
	"github.com/golyze/golyze/internal/linters"
	"github.com/golyze/golyze/internal/rename"
)

var migrateNamesCommand = command{
	name:    "migrate",
	usage:   "golyze migrate",
	maxArgs: anyArgs,
	setup:   setupMigrateNames,
}

// setupMigrateNames is `golyze migrate`: it rewrites what the repository names by a
// name that this golyze does not have any more.
func setupMigrateNames(*flag.FlagSet) runFunc {
	return func(inv invocation) int {
		fail := func(code int, err error) int {
			printError(inv.stderr, err)
			return code
		}
		if len(inv.args) > 0 {
			fmt.Fprintf(inv.stderr, "golyze: unknown migrate command %q\n", inv.args[0])
			return 2
		}
		dir, err := os.Getwd()
		if err != nil {
			return fail(3, err)
		}
		m, err := newNamesMigration(dir)
		if err != nil {
			return fail(2, err)
		}
		if err := m.plan(); err != nil {
			return fail(2, fmt.Errorf("%w; nothing was written", err))
		}
		if len(m.edits) == 0 {
			fmt.Fprintln(inv.stdout, "Nothing here has a name that golyze changed or removed.")
			return 0
		}
		if _, err := writeEdits(m.top, m.edits, nil); err != nil {
			return fail(3, fmt.Errorf("nothing was migrated: %w", err))
		}
		for _, line := range m.report {
			fmt.Fprintln(inv.stdout, line)
		}
		return 0
	}
}

// upgradedConfig is the text of a golyze.yaml after `golyze migrate`.
func upgradedConfig(data []byte) ([]byte, error) {
	out, _, err := rename.UpgradeConfig(data, linters.Gone)
	return out, err
}

// namesMigration finds what `golyze migrate` changes.
type namesMigration struct {
	top    string
	rel    func(path string) string
	tree   *rename.Tree
	lookup *config.Lookup
	edits  map[string]fix.File
	report []string
}

func newNamesMigration(dir string) (*namesMigration, error) {
	dir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return nil, err
	}
	top, err := rename.Top(dir)
	if err != nil {
		return nil, err
	}
	// A preset that is gone would stop the configurations from loading.
	lookup := config.NearestIn(func(path string) string { return path }, upgradedConfig, engine.Presets)
	return &namesMigration{top: top, rel: relativeTo(dir), lookup: lookup, edits: map[string]fix.File{}}, nil
}

func (m *namesMigration) plan() (err error) {
	if m.tree, err = rename.Walk(m.top); err != nil {
		return err
	}
	for _, path := range slices.Concat(m.tree.YAML, m.tree.Links, m.tree.Other) {
		if filepath.Ext(path) == ".go" {
			continue
		}
		if err := m.migrateConfig(path); err != nil {
			return err
		}
	}
	for _, path := range slices.Concat(m.tree.Go, m.tree.Links) {
		if filepath.Ext(path) != ".go" {
			continue
		}
		if err := m.edit(path, func(data []byte) ([]byte, []rename.Change, error) {
			after, changes := rename.UpgradeComments(data, linters.Gone)
			return after, changes, nil
		}); err != nil {
			return err
		}
	}
	for _, dir := range m.tree.Records {
		if err := m.migrateRecord(dir); err != nil {
			return err
		}
	}
	return nil
}

// migrateConfig rewrites a file if it is a configuration, which can have any name with
// --config, and those that a golyze.yaml extends, wherever they are.
func (m *namesMigration) migrateConfig(path string) error {
	files := []string{path}
	if filepath.Base(path) == config.FileName {
		if c, err := m.lookup.File(path); err == nil {
			files = c.Files
		}
	} else {
		data, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		if _, changes, err := rename.UpgradeConfig(data, linters.Gone); err == nil && len(changes) == 0 {
			return nil
		}
		anyPreset := func(string) (map[string]config.Rule, error) { return nil, nil }
		if _, err := config.Parse(path, data, anyPreset); err != nil {
			return nil
		}
	}
	for _, file := range files {
		if err := m.edit(file, func(data []byte) ([]byte, []rename.Change, error) { return rename.UpgradeConfig(data, linters.Gone) }); err != nil {
			return err
		}
	}
	return nil
}

// edit notes the new text of a file and what changed in it.
func (m *namesMigration) edit(path string, upgrade func([]byte) ([]byte, []rename.Change, error)) error {
	path = spelledIn(m.edits, path)
	if _, ok := m.edits[path]; ok {
		return nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	name := printable(m.rel(path))
	after, changes, err := upgrade(data)
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	if len(changes) == 0 {
		return nil
	}
	if !rename.Within(m.top, path) {
		return fmt.Errorf("%s:%d has %s and is outside this repository or in a copy of another one: change it there first", name, changes[0].Line, printable(changes[0].Old))
	}
	m.edits[path] = fix.File{Name: path, Before: data, After: after}
	for _, c := range changes {
		m.report = append(m.report, fmt.Sprintf("%s:%d: %s", name, c.Line, describeChange(c)))
	}
	return nil
}

func describeChange(c rename.Change) string {
	old := printable(c.Old)
	if c.Rule != "" {
		old = fmt.Sprintf("option %s of %s", old, printable(c.Rule))
	}
	out := fmt.Sprintf("%s -> %s", old, printable(c.Now))
	switch {
	case c.Now == "":
		out = old + " was removed; " + cmp.Or(c.Instead, "golyze has nothing in its place")
	case c.Differs:
		out += ", which is there already with another value: that stays, and the one of the old name is gone"
	case c.Taken:
		out += ", which is there already"
	}
	if c.Comment != "" {
		out += "; the comment named no other rule and is gone: " + printable(c.Comment)
	}
	return out
}

// migrateRecord tells the baseline in a directory about the new IDs.
func (m *namesMigration) migrateRecord(dir string) error {
	record, err := baseline.Load(dir)
	if err != nil {
		return err
	}
	renames := baseline.Renames{}
	for id, now := range record.Gone() {
		if _, ok := linters.Gone(id); ok && now != "" {
			renames[id] = now
		}
	}
	rules := m.goRulesOf(dir, record)
	if len(renames)+len(rules) == 0 {
		return nil
	}
	path, data, err := record.ApproveRenames(renames, rules)
	if err != nil {
		return err
	}
	m.edits[path] = fix.File{Name: path, After: data}
	where := printable(m.rel(path)) + ": "
	for _, id := range slices.Sorted(maps.Keys(renames)) {
		m.report = append(m.report, where+fmt.Sprintf("what the baseline has for %s counts for %s", id, renames[id]))
	}
	if len(rules) > 0 {
		m.report = append(m.report, where+"the baseline accepts the Go rules with their new comments")
	}
	return nil
}

// goRulesOf returns the hash of the Go rules beside a record with their new comments,
// when it accepted them as they are.
func (m *namesMigration) goRulesOf(dir string, record *baseline.Record) map[string]string {
	rules := filepath.Join(dir, ".golyze", "rules")
	if !record.HasRule(baseline.GoRules) || !record.AcceptsRule(baseline.GoRules, detects.ReadGoModule(rules).Hash) {
		return nil
	}
	after := detects.ReadGoModuleAs(rules, func(path string, data []byte) []byte {
		if f, ok := m.edits[real(path)]; ok && bytes.Equal(f.Before, data) {
			return f.After
		}
		return data
	}).Hash
	if record.AcceptsRule(baseline.GoRules, after) {
		return nil
	}
	return map[string]string{baseline.GoRules: after}
}
