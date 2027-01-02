// Package outcomes keeps on the machine how the findings that `golyze run --new`
// showed ended: totals for each rule of a module, and the findings that are still
// open. It holds no source code, and nothing reads it to decide what a run reports.
package outcomes

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"syscall"
	"time"

	"golang.org/x/mod/module"

	"github.com/golyze/golyze/internal/cache"
	"github.com/golyze/golyze/internal/lazyregexp"
)

// Outcome is how a finding ended.
type Outcome string

const (
	// Fixed: its declaration is still there and its line changed, and no other
	// outcome applies. The line can have changed for another reason.
	Fixed Outcome = "fixed"
	// Removed: its line, declaration or file is gone.
	Removed Outcome = "removed"
	// Suppressed: a suppression comment covers it.
	Suppressed Outcome = "suppressed"
	// RuleChanged: the rule is off, or its level, its options or what it detects
	// changed.
	RuleChanged Outcome = "rule-changed"
	// LineUnchanged: other code changed, on another line or in another file.
	LineUnchanged Outcome = "line-unchanged"
)

// Totals are the numbers of a rule in a module.
type Totals struct {
	New           int `json:"new"`
	Fixed         int `json:"fixed"`
	Removed       int `json:"removed"`
	Suppressed    int `json:"suppressed"`
	RuleChanged   int `json:"rule-changed"`
	LineUnchanged int `json:"line-unchanged"`
	// RunsUntilGone has, for each finding with an outcome, how many runs showed it.
	RunsUntilGone []int `json:"runs-until-gone"`
}

func (t *Totals) end(o Outcome, runs int) {
	switch o {
	case Fixed:
		t.Fixed++
	case Removed:
		t.Removed++
	case Suppressed:
		t.Suppressed++
	case RuleChanged:
		t.RuleChanged++
	case LineUnchanged:
		t.LineUnchanged++
	}
	t.RunsUntilGone = append(t.RunsUntilGone, runs)
}

// Open is a finding that a run showed and that has no outcome yet.
type Open struct {
	// Entry is its package, declaration and rule, as the baseline writes them.
	Entry string `json:"entry"`
	// File is from the module root, with slashes.
	File string `json:"file"`
	Line int    `json:"line"`
	// Lines are hashes of its line, at index At, and of those around it.
	Lines []string `json:"lines"`
	At    int      `json:"at"`
	// Rule is a hash of what the rule was, and View one of what else decides
	// what a run finds, such as the build.
	Rule string `json:"rule"`
	View string `json:"view"`
	// Commit and Branch, as in refs/heads/main, are what was checked out.
	Commit string `json:"commit"`
	Branch string `json:"branch,omitempty"`
	// Runs is how many runs showed it.
	Runs int `json:"runs"`
	// Seen is the day, in UTC, of the last run that found it.
	Seen string `json:"seen"`
}

const (
	totalsFile = "outcomes.json"
	lockFile   = totalsFile + ".lock"
	openPrefix = "open-"

	// maxAge is how long a finding stays open that no run finds, as when its
	// checkout was deleted.
	maxAge = 30 * 24 * time.Hour
	// lockWait is far longer than an update takes.
	lockWait = 2 * time.Second
)

// Day is a time as Open.Seen has it.
func Day(t time.Time) string { return t.UTC().Format(time.DateOnly) }

// Expired reports whether no run has found the finding for too long.
func (o Open) Expired(now time.Time) bool {
	seen, err := time.Parse(time.DateOnly, o.Seen)
	return err != nil || now.Sub(seen) > maxAge+24*time.Hour // Seen has no time of day
}

// Read returns the totals of each rule and the findings that are open in any
// checkout, without the expired ones. Both are empty when nothing was noted.
func (m Module) Read(now time.Time) (map[string]*Totals, []Open, error) {
	// Updates replace whole files, so a reader needs no lock, which would make
	// the directory.
	var totals map[string]*Totals
	absent := func(err error) bool { return errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) }
	if err := (&file{name: filepath.Join(m.dir, totalsFile)}).read(&totals); err != nil && !absent(err) {
		return nil, nil, err
	}
	entries, err := os.ReadDir(m.dir)
	if err != nil && !absent(err) {
		return nil, nil, err
	}
	var open []Open
	for _, e := range entries {
		if !openName.Get().MatchString(e.Name()) || !e.Type().IsRegular() {
			continue
		}
		var some []Open
		if err := (&file{name: filepath.Join(m.dir, e.Name())}).read(&some); err != nil {
			return nil, nil, err
		}
		open = append(open, slices.DeleteFunc(some, func(o Open) bool { return o.Expired(now) })...)
	}
	return totals, open, nil
}

// openName matches the names that open gives.
var openName = lazyregexp.New(`^` + openPrefix + `[0-9a-f]{8}\.json$`)

// DefaultDir is GOLYZE_STATE, or golyze's directory among those where programs
// keep their state. It is empty when there is none.
func DefaultDir() string {
	if d := os.Getenv("GOLYZE_STATE"); d != "" {
		abs, err := filepath.Abs(d)
		if err != nil {
			return ""
		}
		return abs
	}
	if runtime.GOOS == "darwin" {
		d, err := os.UserConfigDir() // Application Support
		if err != nil {
			return ""
		}
		return filepath.Join(d, "golyze")
	}
	if d := os.Getenv("XDG_STATE_HOME"); filepath.IsAbs(d) {
		return filepath.Join(d, "golyze")
	}
	home, err := os.UserHomeDir()
	if err != nil || !filepath.IsAbs(home) {
		return ""
	}
	return filepath.Join(home, ".local", "state", "golyze")
}

// Module is where the numbers of a module are, for all its checkouts.
type Module struct{ dir string }

// In returns the place of a module in a state directory.
func In(state, modulePath string) (Module, error) {
	// A path such as ../x would lead out of the directory.
	if err := module.CheckImportPath(modulePath); err != nil {
		return Module{}, err
	}
	return Module{filepath.Join(state, filepath.FromSlash(modulePath))}, nil
}

func (m Module) open(checkout string) string {
	return filepath.Join(m.dir, openPrefix+Hash(checkout)+".json")
}

// HasOpen reports whether findings of a checkout are open.
func (m Module) HasOpen(checkout string) bool {
	_, err := os.Lstat(m.open(checkout))
	return err == nil
}

// Changes are what a run makes of the open findings of its checkout.
type Changes struct {
	totals map[string]*Totals
}

func (c *Changes) of(rule string) *Totals {
	if c.totals[rule] == nil {
		c.totals[rule] = &Totals{RunsUntilGone: []int{}}
	}
	return c.totals[rule]
}

// Add counts a finding of a rule that a run shows for the first time.
func (c *Changes) Add(rule string) { c.of(rule).New++ }

// End counts the outcome of a finding of a rule.
func (c *Changes) End(rule string, o Outcome, runs int) { c.of(rule).end(o, runs) }

// Update gives the open findings of a checkout to change, which returns those that
// stay open, and writes the result. No other update of the module goes on at the
// same time, and after an error nothing has changed. Between the two files, a crash
// can count what the next run then counts again.
func (m Module) Update(checkout string, change func(open []Open, c *Changes) []Open) error {
	if err := os.MkdirAll(m.dir, 0o700); err != nil {
		return err
	}
	lock, err := cache.Lock(filepath.Join(m.dir, lockFile), lockWait)
	if err != nil {
		return err
	}
	defer func() { _ = lock.Close() }()
	c := &Changes{}
	totals := file{name: filepath.Join(m.dir, totalsFile)}
	if err := totals.read(&c.totals); err != nil {
		return err
	}
	if c.totals == nil {
		c.totals = map[string]*Totals{}
	}
	var open []Open
	opens := file{name: m.open(checkout)}
	if err := opens.read(&open); err != nil {
		return err
	}
	open = change(open, c)
	var left any
	if len(open) > 0 {
		left = open
	}
	defer totals.discard()
	defer opens.discard()
	if err := errors.Join(totals.prepare(c.totals), opens.prepare(left)); err != nil {
		return err
	}
	if err := totals.commit(); err != nil {
		return err
	}
	if err := opens.commit(); err != nil {
		return errors.Join(err, totals.restore())
	}
	m.removeOld(opens.name)
	return nil
}

// removeOld removes the open findings of the other checkouts in which no run has
// found one for maxAge. A run that finds one writes its file once a day. The
// directory can hold other files, as when GOLYZE_STATE is where the sources are.
func (m Module) removeOld(own string) {
	entries, _ := os.ReadDir(m.dir)
	for _, e := range entries {
		name := filepath.Join(m.dir, e.Name())
		if name == own || !openName.Get().MatchString(e.Name()) {
			continue
		}
		fi, err := e.Info()
		if err != nil || !fi.Mode().IsRegular() || time.Since(fi.ModTime()) <= maxAge+24*time.Hour {
			continue
		}
		var open []Open
		if f := (file{name: name}); f.read(&open) == nil && len(open) > 0 && open[0].Entry != "" {
			_ = os.Remove(name)
		}
	}
}

// file is one that an update replaces as a whole.
type file struct {
	name string
	was  []byte // nil when it was not there
	tmp  string
	gone bool
	// replaced: commit put new contents there.
	replaced bool
}

func (f *file) read(into any) error {
	data, err := os.ReadFile(f.name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	f.was = data
	if err := json.Unmarshal(data, into); err != nil {
		return fmt.Errorf("%s: %w", f.name, err)
	}
	return nil
}

// prepare writes the new contents beside the file when they differ. nil is for a
// file that goes.
func (f *file) prepare(v any) error {
	if v == nil {
		f.gone = f.was != nil
		return nil
	}
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if bytes.Equal(data, f.was) {
		return nil
	}
	return f.write(data)
}

func (f *file) write(data []byte) error {
	//golyze:ignore local/tempdir a small file, which a signal can leave only until commit or discard
	tmp, err := os.CreateTemp(filepath.Dir(f.name), ".tmp-")
	if err != nil {
		return err
	}
	f.tmp = tmp.Name()
	_, err = tmp.Write(data)
	return errors.Join(err, tmp.Close())
}

func (f *file) commit() error {
	if f.gone {
		return os.Remove(f.name)
	}
	if f.tmp == "" {
		return nil
	}
	err := os.Rename(f.tmp, f.name)
	if err == nil {
		f.tmp, f.replaced = "", true
	}
	return err
}

// restore puts back what the file had before commit. When it cannot, the file keeps
// the new contents.
func (f *file) restore() error {
	switch {
	case !f.replaced:
		return nil
	case f.was == nil:
		return os.Remove(f.name)
	}
	if err := f.write(f.was); err != nil {
		return err
	}
	return f.commit()
}

func (f *file) discard() {
	if f.tmp != "" {
		_ = os.Remove(f.tmp)
	}
}
