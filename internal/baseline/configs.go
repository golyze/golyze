package baseline

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/golyze/golyze/internal/config"
)

// configurations are what a record, or a file of it, has about golyze.yaml
// files. Each goes by its path from the module's root, with slashes: one above
// the module starts with "../".
type configurations struct {
	// summaries are configurations accepted as a whole. Each stands by itself,
	// so none takes back what another accepts.
	summaries map[string][]config.Summary
	// accepted has, by configEntry, what was accepted besides.
	accepted map[string][]string
}

// What an approval accepts, besides a level.
const (
	ignored = "ignored" // files that `ignores` leaves out
	removed = "removed" // a configuration that is gone
)

func newConfigurations() configurations {
	return configurations{map[string][]config.Summary{}, map[string][]string{}}
}

func (c configurations) add(more configurations) {
	for file, s := range more.summaries {
		c.summaries[file] = append(c.summaries[file], s...)
	}
	for entry, values := range more.accepted {
		c.accepted[entry] = append(c.accepted[entry], values...)
	}
}

// IsConfigName reports whether a record can name a configuration so.
func IsConfigName(file string) bool {
	return file != "" && path.Clean(file) == file && !path.IsAbs(file) && !strings.Contains(file, ":") && Printable(file)
}

// configEntry is what an approval names a weakening by, such as
// golyze.yaml:errcheck/unchecked-error. Without a key it is the whole file.
func configEntry(file, key string) string {
	if key == "" {
		return file
	}
	return file + ":" + key
}

// ConfigFile returns the file of an entry about a configuration, and false for
// the entry of a suppression, which has a declaration between its colons. That
// has no slash, and is not `ignores` with globs behind it.
func ConfigFile(entry string) (string, bool) {
	file, rest, more := strings.Cut(entry, ":")
	key, _, three := strings.Cut(rest, ":")
	return file, !more || !three || strings.Contains(key, "/") || strings.HasPrefix(key, "ignores ")
}

// readConfigurations checks what a file has about configurations.
func readConfigurations(doc document) (configurations, error) {
	out := newConfigurations()
	for _, file := range slices.Sorted(maps.Keys(doc.Summaries)) {
		if !IsConfigName(file) {
			return out, fmt.Errorf("%q is no path of a configuration from the module's root", file)
		}
		s := doc.Summaries[file]
		for _, id := range slices.Sorted(maps.Keys(rulesOf(s))) {
			if linter, check, _ := strings.Cut(id, "/"); linter == "" || check == "" || !Printable(id) || strings.Contains(id, " ") {
				return out, fmt.Errorf("%q is no rule ID", id)
			}
		}
		out.summaries[file] = []config.Summary{s}
	}
	for _, entry := range slices.Sorted(maps.Keys(doc.Config)) {
		value := doc.Config[entry]
		if _, ok := ConfigFile(entry); !ok || !Printable(entry) {
			return out, fmt.Errorf("%q is no entry of a configuration (want <golyze.yaml>:<rule>)", entry)
		}
		want := []string{config.Off.String(), config.Shadow.String(), config.Warn.String()}
		if _, key, more := strings.Cut(entry, ":"); !more {
			want = []string{removed}
		} else if strings.HasPrefix(key, "ignores ") {
			want = []string{ignored}
		}
		if !slices.Contains(want, value) {
			return out, fmt.Errorf("%q has the value %q (want %s)", entry, value, strings.Join(want, ", "))
		}
		out.accepted[entry] = []string{value}
	}
	return out, nil
}

func rulesOf(s config.Summary) map[string]config.Level {
	all := maps.Clone(s.Rules)
	if all == nil {
		all = map[string]config.Level{}
	}
	for _, o := range s.Overrides {
		maps.Copy(all, o.Rules)
	}
	return all
}

// levelOf is the lowest level that a value accepts.
func levelOf(value string) (config.Level, bool) {
	for _, l := range []config.Level{config.Off, config.Shadow, config.Warn} {
		if l.String() == value {
			return l, true
		}
	}
	return config.Off, value == ignored
}

// Summarized lists the configurations that the record has a summary of.
func (r *Record) Summarized() []string { return slices.Sorted(maps.Keys(r.summaries)) }

// acceptedFor returns the levels accepted besides the summaries of a file.
func (r *Record) acceptedFor(file string) func(key string) (config.Level, bool) {
	return func(key string) (config.Level, bool) {
		least, ok := config.Error, false
		for _, value := range r.accepted[configEntry(file, key)] {
			if l, is := levelOf(value); is {
				least, ok = min(least, l), true
			}
		}
		return least, ok
	}
}

// LevelOf returns the level of a rule that the record has for a configuration,
// overrides aside: the lowest that was accepted.
func (r *Record) LevelOf(file, rule string) config.Level {
	all := r.summaries[file]
	if len(all) == 0 {
		return config.Off
	}
	least := config.Error
	for _, s := range all {
		least = min(least, s.Rules[rule])
	}
	if l, ok := r.acceptedFor(file)(rule); ok {
		least = min(least, l)
	}
	return least
}

// HighestLevelOf returns the highest LevelOf a rule among the configurations of
// the record.
func (r *Record) HighestLevelOf(rule string) config.Level {
	level := config.Off
	for file := range r.summaries {
		level = max(level, r.LevelOf(file, rule))
	}
	return level
}

// LookAround finds, for a record without a summary of a configuration, others
// that the module's files may have been in: a go.mod that is added, moved or
// removed changes which record they have. It looks above the module, up to the
// first record with a summary, and between the module and dirs, directories of
// its packages.
func (r *Record) LookAround(dirs []string) error {
	if len(r.summaries) > 0 {
		return nil
	}
	seen := map[string]bool{}
	for _, dir := range dirs {
		for ; len(dir) > len(r.root) && !seen[dir]; dir = filepath.Dir(dir) {
			seen[dir] = true
			in := filepath.Join(dir, dirName)
			if _, err := os.Lstat(in); err != nil {
				r.Absent = append(r.Absent, in)
				continue
			}
			if err := r.takeAround(dir); err != nil {
				return err
			}
		}
	}
	for dir := filepath.Dir(r.root); dir != filepath.Dir(dir); dir = filepath.Dir(dir) {
		in := filepath.Join(dir, dirName)
		if _, err := os.Lstat(in); err != nil {
			r.Absent = append(r.Absent, in)
			continue
		}
		if err := r.takeAround(dir); err != nil {
			return err
		}
		if len(r.Around[len(r.Around)-1].summaries) > 0 {
			break
		}
	}
	return nil
}

// TakeAround does what LookAround does with the directories that it found.
func (r *Record) TakeAround(roots []string) error {
	r.Around = nil
	if len(r.summaries) > 0 {
		return nil
	}
	for _, root := range roots {
		if err := r.takeAround(root); err != nil {
			return err
		}
	}
	return nil
}

func (r *Record) takeAround(root string) error {
	around, err := Load(root)
	if err == nil {
		r.Around = append(r.Around, around)
	}
	return err
}

// Root returns the directory that has the record.
func (r *Record) Root() string { return r.root }

// AroundRoots lists the directories of the records around this one that have a
// summary.
func (r *Record) AroundRoots() []string {
	var out []string
	for _, a := range r.Around {
		if len(a.summaries) > 0 {
			out = append(out, a.root)
		}
	}
	return out
}

// LevelAround returns the highest level that a rule has in the records around
// this one, and the directory of the first that has it.
func (r *Record) LevelAround(rule string) (level config.Level, root string) {
	for _, a := range r.Around {
		if l := a.HighestLevelOf(rule); l > level {
			level, root = l, a.root
		}
	}
	return level, root
}

// GoneAround returns a configuration that a record around this one has for files
// of this module, and that is no longer there, or "". exists tells whether it is.
func (r *Record) GoneAround(exists func(path string) bool) string {
	within := func(dir, path string) bool {
		rel, err := filepath.Rel(dir, path)
		return err == nil && filepath.IsLocal(rel)
	}
	for _, a := range r.Around {
		for _, file := range a.Summarized() {
			path := filepath.Join(a.root, filepath.FromSlash(file))
			applied := within(r.root, path) || within(filepath.Dir(path), r.root)
			if applied && !slices.Contains(a.accepted[configEntry(file, "")], removed) && !exists(path) {
				return path
			}
		}
	}
	return ""
}

// ConfigChange is what is weaker in a configuration than in the record.
type ConfigChange struct {
	// File is the configuration, and Entry what `golyze approve` takes.
	File, Entry string
	// New: there is no summary of the configuration, and Gone: there is one, but
	// no configuration. Otherwise Weakening says what it is.
	New, Gone bool
	config.Weakening
	// whole is what an approval of a new configuration accepts.
	whole config.Summary
}

// Same reports whether an approval of one change would accept the same as that
// of the other one.
func (c ConfigChange) Same(other ConfigChange) bool {
	return c.Entry == other.Entry && c.New == other.New && c.Gone == other.Gone && c.To == other.To && reflect.DeepEqual(c.whole, other.whole)
}

// ConfigChanges compares the configuration of a file, nil when it is gone, with
// the record. known tells which rules golyze has.
func (r *Record) ConfigChanges(file string, now *config.Config, known func(id string) bool) []ConfigChange {
	switch was := r.summaries[file]; {
	case now == nil && len(was) == 0:
		return nil
	case now == nil && slices.Contains(r.accepted[configEntry(file, "")], removed):
		return nil
	case now == nil:
		return []ConfigChange{{File: file, Entry: file, Gone: true}}
	case len(was) == 0:
		return []ConfigChange{{File: file, Entry: file, New: true, whole: now.Summary()}}
	default:
		var out []ConfigChange
		for _, w := range now.Weaker(was, r.acceptedFor(file), known) {
			out = append(out, ConfigChange{File: file, Entry: configEntry(file, w.Key), Weakening: w})
		}
		return out
	}
}

// ApproveConfig adds a file to the module in root that accepts one change.
func ApproveConfig(root string, c ConfigChange, at, reason string) (string, error) {
	doc := document{Config: map[string]string{c.Entry: c.To.String()}}
	switch {
	case c.New:
		doc = document{Summaries: map[string]config.Summary{c.Entry: c.whole}}
	case c.Gone:
		doc.Config[c.Entry] = removed
	case c.Rule == "":
		doc.Config[c.Entry] = ignored
	}
	data := []byte("# A weaker configuration that `golyze approve` allows.\n")
	if c.New {
		data = []byte("# A new configuration that `golyze approve` allows.\n")
	}
	more, err := formatConfigurations(doc)
	if err != nil {
		return "", err
	}
	data = fmt.Appendf(append(data, more...), "at: %s\nreason: %s\n", strconv.Quote(at), strconv.Quote(reason))
	if _, err := parse(data); err != nil {
		return "", err
	}
	return create(root, data)
}

// formatConfigurations writes the sections about configurations.
func formatConfigurations(doc document) ([]byte, error) {
	var b bytes.Buffer
	if len(doc.Config) > 0 {
		b.WriteString("config:\n")
		for _, entry := range slices.Sorted(maps.Keys(doc.Config)) {
			fmt.Fprintf(&b, "  %s: %s\n", strconv.Quote(entry), strconv.Quote(doc.Config[entry]))
		}
	}
	if len(doc.Summaries) > 0 {
		enc := yaml.NewEncoder(&b)
		enc.SetIndent(2)
		err := enc.Encode(struct {
			Summaries map[string]config.Summary `yaml:"summaries"`
		}{doc.Summaries})
		if err := errors.Join(err, enc.Close()); err != nil {
			return nil, err
		}
	}
	return b.Bytes(), nil
}

// Configs tells a compaction about the configurations.
type Configs struct {
	// Read returns the configuration of a file, by its path from the module's
	// root, and nil when it is gone.
	Read func(file string) (*config.Config, error)
	// Known reports whether golyze has a rule.
	Known func(id string) bool
}

const summaryComment = "# The configurations that the baseline allows. Only `golyze baseline compact` writes this file.\n"

func (r *Record) summaryPath() string {
	return filepath.Join(r.root, dirName, configDir, summaryName)
}

// tighten returns the summary file that takes the place of what the record has
// about configurations, or nil when nothing is left, and the changes that nobody
// accepted, for which it stays as it was.
//
// It has no summary of a configuration that had none, or removing the record and
// compacting would accept anything.
func (r *Record) tighten(in Configs) ([]byte, []ConfigChange, error) {
	doc := document{Config: map[string]string{}, Summaries: map[string]config.Summary{}}
	var left []ConfigChange
	for _, file := range r.Summarized() {
		now, err := in.Read(file)
		if err != nil {
			return nil, nil, err
		}
		changes := r.ConfigChanges(file, now, in.Known)
		left = append(left, changes...)
		if now == nil && len(changes) == 0 {
			continue
		}
		// What is accepted stays next to what stays as it was.
		stays := func(string) bool { return true }
		if now == nil {
			doc.Summaries[file] = config.Loosest(r.summaries[file])
		} else {
			summary, weaker := now.Tightened(r.summaries[file], r.acceptedFor(file), in.Known)
			doc.Summaries[file] = summary
			stays = func(key string) bool {
				return slices.ContainsFunc(weaker, func(w config.Weakening) bool { return w.Concerns(key) })
			}
		}
		for entry := range r.accepted {
			key, ok := strings.CutPrefix(entry, file+":")
			level, isLevel := r.acceptedFor(file)(key)
			if ok && isLevel && stays(key) {
				doc.Config[entry] = level.String()
				if strings.HasPrefix(key, "ignores ") {
					doc.Config[entry] = ignored
				}
			}
		}
	}
	if len(doc.Summaries) == 0 {
		return nil, left, nil
	}
	data, err := formatConfigurations(doc)
	return append([]byte(summaryComment), data...), left, err
}
