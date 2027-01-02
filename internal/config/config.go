// Package config reads .golyze.yaml.
package config

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"syscall"
	"unicode"

	"gopkg.in/yaml.v3"

	"github.com/golyze/golyze/internal/escape"
	"github.com/golyze/golyze/internal/lettercase"
	goload "github.com/golyze/golyze/internal/load"
	"github.com/golyze/golyze/internal/pathname"
	"github.com/golyze/golyze/internal/premise"
	"github.com/golyze/golyze/internal/yamldoc"
)

// Level of a rule.
type Level int

const (
	Off Level = iota
	Shadow
	Warning
	Error
)

func (l Level) String() string {
	return [...]string{"off", "shadow", "warning", "error"}[l]
}

func parseLevel(s string) (Level, error) {
	switch s {
	case "off":
		return Off, nil
	case "shadow":
		return Shadow, nil
	case "warning":
		return Warning, nil
	case "error":
		return Error, nil
	}
	if s == "" {
		return Off, errors.New("level is missing (want off, shadow, warning or error)")
	}
	if s == "warn" {
		return Off, fmt.Errorf("unknown level %q (did you mean warning?)", s)
	}
	return Off, fmt.Errorf("unknown level %q (want off, shadow, warning or error)", s)
}

// AtLeast reports whether a level is as high as another one, both by name.
func AtLeast(level, other string) bool {
	order := []string{Off.String(), Shadow.String(), Warning.String(), Error.String()}
	return slices.Index(order, level) >= slices.Index(order, other)
}

// Rule is the value of one rule.
type Rule struct {
	Level   Level
	Options map[string]any
	// NotInTests: the preset leaves the rule out of test files. Another entry for
	// the rule replaces all of this one, and with it the limit.
	NotInTests bool
	// Fix says whether the fixes of the rule are safe: FixSafe, FixSuggestion,
	// or "" for the default of the rule.
	Fix string
	// Premise is what the rule depends on, or nil; only an entry under
	// `rules` has one.
	Premise *premise.Premise
	// Style says whether a Go rule is about style, or is nil; only an entry under
	// `rules` has it.
	Style *bool
	// Source is the file or preset that set the value.
	Source string
	// Line is the line of the rule's entry in Source; 0 for a preset.
	Line int
	// Replaces: the entry replaces one of a file that this one extends, which
	// would apply again without it.
	Replaces *Rule
	// TurnedOn: the configuration has the rule off, and Lookup.Everywhere on.
	TurnedOn bool
}

// replacing returns r with prev at the end of what it replaces: removing r
// and those brings prev back.
func (r Rule) replacing(prev Rule) Rule {
	if r.Replaces != nil {
		prev = r.Replaces.replacing(prev)
	}
	r.Replaces = &prev
	return r
}

// The values of `fix`.
const (
	FixSafe       = "safe"
	FixSuggestion = "suggestion"
)

type ruleValue struct {
	Level   string         `yaml:"level"`
	Options map[string]any `yaml:"options"`
	// A node, which tells an empty value from no value.
	Fix     yaml.Node `yaml:"fix"`
	Premise yaml.Node `yaml:"premise"`
	Style   *bool     `yaml:"style"`
}

// UnmarshalYAML reads a level that stands for the whole value, or a mapping.
//
// It takes a function and not the node: Node.Decode accepts unknown keys, and a
// copy of the node for a strict decoder has no anchors from the rest of the file.
func (r *ruleValue) UnmarshalYAML(unmarshal func(any) error) error {
	if unmarshal(&r.Level) == nil {
		return nil
	}
	type plain ruleValue
	return unmarshal((*plain)(r))
}

type file struct {
	Extends   []string             `yaml:"extends"`
	Rules     map[string]ruleValue `yaml:"rules"`
	Overrides []struct {
		Files []string             `yaml:"files"`
		Rules map[string]ruleValue `yaml:"rules"`
	} `yaml:"overrides"`
	Ignores []string             `yaml:"ignores"`
	Builds  map[string]fileBuild `yaml:"builds"`
}

// fileBuild is an entry of builds.
type fileBuild struct {
	Tags []string `yaml:"tags"`
}

// Override applies rules to the files its globs match.
type Override struct {
	Files []Glob
	Rules map[string]Rule
	// dir is the directory of the file it is written in, or nil for a preset.
	dir *globDir
}

// Config is a resolved configuration.
type Config struct {
	Path      string // the file read, "" for the built-in default
	Dir       string // the directory of Path
	Rules     map[string]Rule
	Overrides []Override
	Ignores   []Glob
	// tags returns those of builds, which BuildTags reads; nil without them.
	tags func() []string
	// ignoresDir is Override.dir of Ignores.
	ignoresDir *globDir
	// OldIDs is set by Lookup.WithOldIDs. A rule that was removed has "".
	OldIDs map[string]string
	// place is that of the Lookup the configuration is from.
	place Place
	// RuleDirs are the .golyze/rules directories whose rules are visible,
	// nearest configuration first.
	RuleDirs []string
	// Files lists every configuration file read, extended ones included.
	Files []string
	// read holds the text of each of Files that is from disk.
	read map[string][]byte
	// Unsaved: the content of one of Files did not come from disk. The file
	// can hold something else or not exist.
	Unsaved bool
}

// BuildTags returns the tags that builds sets for a run, and none when GOFLAGS
// has -tags: go then reads those, as for a configuration without builds.
func (c *Config) BuildTags() []string {
	if c.tags == nil {
		return nil
	}
	return c.tags()
}

// Presets maps a preset name to rule IDs; it is filled in by the caller,
// which knows the linters.
type Presets func(name string) (map[string]Rule, error)

// Recommended is the preset that applies without a .golyze.yaml, and Modern the
// one with the rules that rewrite code to a newer form.
const (
	Recommended = "golyze:recommended"
	Modern      = "golyze:modern"
)

// source is what configuration files are read from.
type source struct {
	presets  Presets
	readFile func(path string) ([]byte, error)
	onDisk   bool // readFile reads the paths themselves
}

func disk(presets Presets) source { return source{presets, os.ReadFile, true} }

// ReadAs reports whether the files hold what the configuration was read from.
func (c *Config) ReadAs() bool {
	for path, text := range c.read {
		if now, err := os.ReadFile(path); err != nil || !bytes.Equal(now, text) {
			return false
		}
	}
	return true
}

// Load reads a configuration file and everything it extends.
func Load(path string, presets Presets) (*Config, error) {
	abs, err := absolute(path)
	if err != nil {
		return nil, err
	}
	return load(lettercase.OnDisk(abs), disk(presets), nil, "")
}

// Parse is Load for content that is not written to path yet.
func Parse(path string, data []byte, presets Presets) (*Config, error) {
	abs, err := absolute(path)
	if err != nil {
		return nil, err
	}
	c, err := parse(abs, data, disk(presets), []string{abs})
	if err != nil {
		return nil, err
	}
	c.Unsaved = true
	return c, c.limitToCode()
}

// Default is the configuration used when no file exists.
func Default(dir string, presets Presets) (*Config, error) {
	rules, err := presets(Recommended)
	if err != nil {
		return nil, err
	}
	c := &Config{Dir: dir, Rules: rules}
	return c, c.limitToCode()
}

// load reads the file at path. by is the file and line of the entry of extends
// that names it, or "" when no entry does.
func load(path string, from source, stack []string, by string) (*Config, error) {
	if slices.Contains(stack, path) {
		return nil, fmt.Errorf("%s: extends itself through %s", path, strings.Join(stack, " -> "))
	}
	stack = append(stack, path)
	data, err := from.readFile(path)
	switch {
	case err != nil && by != "":
		return nil, fmt.Errorf("%s: extends: %w", by, err)
	case err != nil:
		return nil, err
	}
	c, err := parse(path, data, from, stack)
	if err != nil {
		return c, err
	}
	if from.onDisk {
		if c.read == nil {
			c.read = map[string][]byte{}
		}
		c.read[path] = data
	}
	if len(stack) > 1 {
		return c, nil
	}
	return c, c.limitToCode()
}

// parse reads the content of the file at path, the last of stack.
func parse(path string, data []byte, from source, stack []string) (*Config, error) {
	f, err := decode(path, data)
	if err != nil {
		return nil, err
	}
	lines, err := readLines(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %v", path, err)
	}
	dir := filepath.Dir(path)
	globsIn := &globDir{path: dir, given: dir == filepath.Dir(stack[0])}
	c := &Config{Path: path, Dir: dir, Rules: map[string]Rule{}, Files: []string{path}}
	for i, e := range f.Extends {
		at := path
		if i < len(lines.extends) {
			at = fmt.Sprintf("%s:%d", path, lines.extends[i])
		}
		base, err := loadBase(e, dir, at, from, stack)
		if err != nil {
			return nil, err
		}
		c.inherit(base)
	}
	rules, err := convertRules(f.Rules, path, lines.rules, false)
	if err != nil {
		return nil, err
	}
	c.setRules(rules)
	for i, o := range f.Overrides {
		if len(o.Files) == 0 {
			return nil, fmt.Errorf("%s: overrides[%d]: files is required", path, i)
		}
		var at overrideLines
		if i < len(lines.overrides) {
			at = lines.overrides[i]
		}
		globs, err := globsIn.read(o.Files, path, at.files)
		if err != nil {
			return nil, fmt.Errorf("%s: overrides[%d]: %v", path, i, err)
		}
		rules, err := convertRules(o.Rules, path, at.rules, true)
		if err != nil {
			return nil, err
		}
		c.Overrides = append(c.Overrides, Override{Files: globs, Rules: rules, dir: globsIn})
	}
	if f.Ignores != nil {
		if c.Ignores, err = globsIn.read(f.Ignores, path, lines.ignores); err != nil {
			return nil, fmt.Errorf("%s: ignores: %v", path, err)
		}
		c.ignoresDir = globsIn
	}
	if err := c.setBuilds(f.Builds, lines.builds); err != nil {
		return nil, err
	}
	rd := RuleDir(path)
	// A directory that cannot be looked at stays, for loading its rules to say
	// why: leaving it out reports them as unknown, or not at all.
	fi, err := os.Stat(rd)
	if err == nil && fi.IsDir() || err != nil && !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, syscall.ENOTDIR) {
		c.RuleDirs = append([]string{rd}, slices.DeleteFunc(c.RuleDirs, func(dir string) bool { return sameDir(dir, rd) })...)
	}
	return c, nil
}

// sameDir reports whether two paths are of one directory. By the paths alone, rules that
// are reached through a symbolic link too would be there twice, and go refuses that.
func sameDir(a, b string) bool { return a == b || pathname.Same(a, b) }

// decode returns the one YAML document of a configuration file.
func decode(path string, data []byte) (file, error) {
	var f file
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	switch err := dec.Decode(&f); {
	case errors.Is(err, io.EOF):
	case err != nil:
		return f, explain(path, data, err)
	default:
		line, err := yamldoc.Second(dec)
		if err != nil {
			return f, fmt.Errorf("%s: %v", path, err)
		}
		if line != 0 {
			return f, fmt.Errorf("%s:%d: a second YAML document: a configuration file holds one", path, line)
		}
	}
	return f, nil
}

// loadBase returns what an entry of extends in a file of dir stands for. at is where it is
// written.
func loadBase(entry, dir, at string, from source, stack []string) (*Config, error) {
	if IsPreset(entry) {
		rules, err := from.presets(entry)
		if err != nil {
			return nil, fmt.Errorf("%s: extends: %v", at, err)
		}
		return &Config{Rules: rules}, nil
	}
	p, ok := extended(dir, entry)
	if !ok {
		return nil, fmt.Errorf(`%s: extends "%s": %s`, at, escape.Text(entry), escape.Text(wrongExtends(entry, dir, from)))
	}
	return load(lettercase.OnDisk(p), from, stack, at)
}

// presetPrefix starts the names of the presets.
const presetPrefix = "golyze:"

// IsPreset reports whether an entry of extends, or the Source of a rule, is a preset and not a
// file.
func IsPreset(name string) bool { return strings.HasPrefix(name, presetPrefix) }

// setRules sets rules over those that c has.
func (c *Config) setRules(rules map[string]Rule) {
	for id, r := range rules {
		// Of two files that set a rule, the first applies again without the second.
		if prev, ok := c.Rules[id]; ok && !IsPreset(prev.Source) {
			r = r.replacing(prev)
		}
		c.Rules[id] = r
	}
}

// inherit adds what an entry of extends has.
func (c *Config) inherit(base *Config) {
	c.setRules(base.Rules)
	c.Overrides = append(c.Overrides, base.Overrides...)
	if base.Ignores != nil {
		c.Ignores, c.ignoresDir = base.Ignores, base.ignoresDir
	}
	if base.tags != nil {
		c.tags = base.tags
	}
	for _, dir := range base.RuleDirs { // that of a file beside another one is the same
		if !slices.ContainsFunc(c.RuleDirs, func(had string) bool { return sameDir(had, dir) }) {
			c.RuleDirs = append(c.RuleDirs, dir)
		}
	}
	c.Files = append(c.Files, base.Files...)
	if c.read == nil {
		c.read = base.read
	} else {
		maps.Copy(c.read, base.read)
	}
}

// setBuilds sets the build tags. lines are those of the builds.
func (c *Config) setBuilds(builds map[string]fileBuild, lines []buildLines) error {
	for _, at := range lines {
		for i, tag := range builds[at.name].Tags {
			// go list splits such an entry and golyze's own listing does not,
			// which leaves the files of the tags out without a word.
			if strings.ContainsFunc(tag, separatesTags) {
				where := c.Path
				if i < len(at.tags) {
					where = fmt.Sprintf("%s:%d", c.Path, at.tags[i])
				}
				return fmt.Errorf("%s: builds: %s: tags: %q is not one build tag: write each tag as its own entry, without spaces, commas or quotes", where, escape.Text(at.name), tag)
			}
		}
	}
	if len(lines) > 1 {
		var runs []string
		for _, at := range lines[1:] {
			run := escape.Command{}.Set("GOFLAGS", goload.GoFlagsWithTags(builds[at.name].Tags)).Words("golyze", "run")
			runs = append(runs, run.Raw()+" for "+escape.Text(at.name))
		}
		second := lines[1]
		return fmt.Errorf("%s:%d: builds: %s: builds can have one entry today: keep only %s, and run %s",
			c.Path, second.line, escape.Text(second.name), escape.Text(lines[0].name), strings.Join(runs, ", "))
	}
	for _, b := range builds {
		c.tags = nil
		if tags := b.Tags; tags != nil {
			// Asked only of the runs that reach the build, as it can start go.
			c.tags = sync.OnceValue(func() []string {
				if goload.GoFlagsSetTags() {
					return nil
				}
				return tags
			})
		}
	}
	return nil
}

// separatesTags reports whether go can read r in -tags as more than a part of
// a tag.
func separatesTags(r rune) bool { return r == ',' || r == '\'' || unicode.IsSpace(r) }

// extended returns the file that an entry of extends in dir names, if it names one
// by its path.
func extended(dir, entry string) (string, bool) {
	switch {
	case filepath.IsAbs(entry):
		return join("", entry), true
	case strings.HasPrefix(entry, "./") || strings.HasPrefix(entry, "../"):
		return join(dir, entry), true
	}
	return "", false
}

// wrongExtends says what to write for an entry of extends that is neither a
// preset nor a path. dir is the directory of the file it is in.
func wrongExtends(entry, dir string, from source) string {
	if _, err := from.readFile(filepath.Join(dir, entry)); err == nil {
		return fmt.Sprintf("a path starts with ./ or ../: write ./%s", filepath.ToSlash(filepath.Clean(entry)))
	}
	preset := presetPrefix + entry
	if _, err := from.presets(preset); err == nil {
		return fmt.Sprintf("did you mean %s?", preset)
	}
	if first, _, _ := strings.Cut(entry, "/"); strings.Contains(first, ".") && strings.Contains(entry, "/") {
		return "extends takes no modules: copy the configuration into the repository and write its path, such as ./.golyze.base.yaml"
	}
	return "want golyze:recommended, golyze:modern, or the path of a configuration file that starts with ./ or ../"
}

// RuleDir is where the rules next to a configuration file are.
func RuleDir(path string) string { return filepath.Join(filepath.Dir(path), ".golyze", "rules") }

func convertRules(in map[string]ruleValue, path string, lines map[string]int, override bool) (map[string]Rule, error) {
	out := make(map[string]Rule, len(in))
	// In the order of the file, so that the first of several mistakes is reported.
	for _, id := range slices.SortedFunc(maps.Keys(in), func(a, b string) int {
		return cmp.Or(cmp.Compare(lines[a], lines[b]), strings.Compare(a, b))
	}) {
		v := in[id]
		at := path
		if line := lines[id]; line > 0 {
			at = fmt.Sprintf("%s:%d", path, line)
		}
		lvl, err := parseLevel(v.Level)
		if err != nil {
			return nil, fmt.Errorf("%s: rules: %s: %v", at, id, err)
		}
		fix := resolve(&v.Fix)
		if !fix.IsZero() && fix.Value != FixSafe && fix.Value != FixSuggestion {
			return nil, fmt.Errorf("%s: rules: %s: unknown fix %q (want %s or %s)", at, id, fix.Value, FixSafe, FixSuggestion)
		}
		pr, err := premise.Parse(&v.Premise)
		if err == nil && pr != nil && override {
			return nil, fmt.Errorf("%s:%d: rules: %s: premise is allowed under rules only, not in overrides", path, v.Premise.Line, id)
		}
		if wrong, ok := errors.AsType[*premise.Error](err); ok {
			return nil, fmt.Errorf("%s:%d: rules: %s: %v", path, wrong.Line, id, err)
		}
		if v.Style != nil && override {
			return nil, fmt.Errorf("%s:%d: rules: %s: style is allowed under rules only, not in overrides", path, lines[id], id)
		}
		out[id] = Rule{Level: lvl, Options: v.Options, Fix: fix.Value, Premise: pr, Style: v.Style, Source: path, Line: lines[id]}
	}
	return out, nil
}

// LevelFor returns the level of a rule in a file, overrides applied.
func (c *Config) LevelFor(id, file string) Level {
	r, _ := c.RuleFor(id, file)
	return r.Level
}

// RuleFor returns the entry that decides a rule's level in a file, and the
// override it is in, or nil when no override applies.
func (c *Config) RuleFor(id, file string) (Rule, *Override) {
	rule := c.Rules[id]
	if len(c.Overrides) == 0 {
		return rule, nil
	}
	var by *Override
	at := seenFrom{file: c.placed(file)}
	for i := range c.Overrides {
		o := &c.Overrides[i]
		if r, ok := o.Rules[id]; ok && matchAny(o.Files, at.dir(o.dir)) {
			rule, by = r, o
		}
	}
	return rule, by
}

// seenFrom is a file whose path relative to a directory is asked for again and
// again, mostly the same one: the overrides of one configuration are written
// in few files.
type seenFrom struct {
	file string
	from *globDir
	rel  relPath
}

func (s *seenFrom) dir(dir *globDir) relPath {
	if s.rel.path == "" || s.from != dir {
		s.from, s.rel = dir, dir.rel(s.file)
	}
	return s.rel
}

// Matching lists, by index in Overrides, the overrides that apply to a file.
func (c *Config) Matching(file string) []int {
	var out []int
	at := seenFrom{file: c.placed(file)}
	for i, o := range c.Overrides {
		if matchAny(o.Files, at.dir(o.dir)) {
			out = append(out, i)
		}
	}
	return out
}

// LevelIn returns the level of a rule in a file that these overrides apply to.
func (c *Config) LevelIn(id string, overrides []int) Level {
	rule := c.Rules[id]
	for _, i := range overrides {
		if r, ok := c.Overrides[i].Rules[id]; ok {
			rule = r
		}
	}
	return rule.Level
}

// OptionsIn returns the entry whose options a rule runs with in a file that
// these overrides apply to, and the override it is in: the last entry that
// does not turn the rule off. It is false when there is none.
func (c *Config) OptionsIn(id string, overrides []int) (Rule, *Override, bool) {
	rule := c.Rules[id]
	var by *Override
	for _, i := range overrides {
		if r := c.Overrides[i].Rules[id]; r.Level != Off {
			rule, by = r, &c.Overrides[i]
		}
	}
	return rule, by, rule.Level != Off
}

// IgnoredBy returns the glob of ignores that drops the diagnostics in file.
func (c *Config) IgnoredBy(file string) (Glob, bool) {
	if !c.Ignored(file) {
		return Glob{}, false
	}
	rel := c.ignoresDir.rel(c.placed(file))
	var by Glob
	for _, g := range c.Ignores {
		if !g.Negate && rel.match(g) {
			by = g
		}
	}
	return by, true
}

// Ignored reports whether diagnostics in file are dropped.
func (c *Config) Ignored(file string) bool {
	return len(c.Ignores) > 0 && matchAny(c.Ignores, c.ignoresDir.rel(c.placed(file)))
}

// TestFiles is the glob that, in `ignores`, also keeps test files from being
// loaded.
const TestFiles = "**/*_test.go"

// IgnoresTests reports whether no test file needs loading: `ignores` has the glob
// TestFiles, in a file whose globs are about every linted file. dir is a directory in
// their repository.
func (c *Config) IgnoresTests(dir string) bool {
	return c.hasTestFiles() && (c.ignoresDir == nil || c.ignoresDir.everywhere(dir))
}

// IgnoresTestsIn is IgnoresTests for the test files in dir.
func (c *Config) IgnoresTestsIn(dir string) bool {
	return c.hasTestFiles() && !c.ignoresDir.rel(c.placed(filepath.Join(dir, "a_test.go"))).outside
}

// hasTestFiles reports whether `ignores` has the glob TestFiles. Another one
// that covers every test file, such as **/*test**, only drops what is reported
// in them: without the tests, unused would report what only they use.
func (c *Config) hasTestFiles() bool {
	for _, g := range slices.Backward(c.Ignores) {
		if g.Negate {
			return false
		}
		if g.clean == TestFiles {
			return true
		}
	}
	return false
}

// IDs lists, sorted, the rule IDs the configuration names, at any level.
func (c *Config) IDs() []string {
	return c.ids(func(Level) bool { return true })
}

// Enabled lists, sorted, the rule IDs that are not off everywhere.
func (c *Config) Enabled() []string {
	return c.ids(func(l Level) bool { return l != Off })
}

func (c *Config) ids(keep func(Level) bool) []string {
	set := map[string]bool{}
	for id, r := range c.Rules {
		if keep(r.Level) {
			set[id] = true
		}
	}
	for _, o := range c.Overrides {
		for id, r := range o.Rules {
			if keep(r.Level) {
				set[id] = true
			}
		}
	}
	out := make([]string, 0, len(set))
	for id := range set {
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

// Glob is one pattern, negated with a leading "!". One with {a,b} in the
// configuration is several.
type Glob struct {
	Pattern string
	Negate  bool
	// clean is the glob as it is matched, without "!".
	clean string
	// up is true for one that starts with ../.
	up bool
	// Source and Line say where the pattern is written.
	Source string
	Line   int
	re     *regexp.Regexp
}

// CompileGlobs reads the globs of a `files` or `ignores` list.
func CompileGlobs(patterns []string) ([]Glob, error) {
	return compileGlobs(patterns, "", nil)
}

// read is compileGlobs for a list in a configuration file, where one that starts by
// taking files out is a mistake: nothing is in yet. So is one by whose path no file goes.
func (d *globDir) read(patterns []string, source string, lines []int) ([]Glob, error) {
	if len(patterns) > 0 && strings.HasPrefix(patterns[0], "!") {
		return nil, fmt.Errorf(`%sthe list starts with "%s", which takes files out before any is in; for every file but these, put "**" first`, lineOf(lines, 0), escape.Text(patterns[0]))
	}
	globs, err := compileGlobs(patterns, source, lines)
	for _, g := range globs {
		if dir, is, write, ok := d.renamed(g.clean); ok {
			if g.Negate {
				write = "!" + write
			}
			return nil, fmt.Errorf(`%sthe glob "%s" matches no file: %s is %s without symbolic links and "..", so write "%s"`,
				atLine(g.Line), escape.Text(g.Pattern), escape.Text(dir), escape.Text(is), escape.Text(write))
		}
	}
	return globs, err
}

func compileGlobs(patterns []string, source string, lines []int) ([]Glob, error) {
	out := make([]Glob, 0, len(patterns))
	for i, written := range patterns {
		wrong := func(format string, args ...any) error {
			return fmt.Errorf(`%sthe glob "%s" %s`, lineOf(lines, i), escape.Text(written), fmt.Sprintf(format, args...))
		}
		p, negate := strings.CutPrefix(written, "!")
		// Not only pairs: a name such as [id].go reads as a class elsewhere, and
		// taking it for a name would leave [ab] without a word again.
		if at := strings.IndexAny(p, "[]"); at >= 0 {
			return nil, wrong("has a %c, but [ab] is not supported: write {a,b}, or ? for such a character in a name", p[at])
		}
		expanded, err := expand(p)
		if err != nil {
			return nil, wrong("%v", err)
		}
		for _, p := range expanded {
			switch {
			case strings.HasPrefix(p, "/"):
				return nil, wrong("starts with /, but globs are relative to the directory of the configuration file")
			case len(expanded) > 1 && strings.HasPrefix(p, "!"):
				return nil, wrong("has a ! inside braces: write it in front of the glob")
			}
			g := Glob{Pattern: p, Negate: negate, Source: source}
			if negate {
				g.Pattern = "!" + p
			}
			if i < len(lines) {
				g.Line = lines[i]
			}
			g.clean = cleanGlob(p)
			g.up = g.clean == ".." || strings.HasPrefix(g.clean, "../")
			if g.re, err = globRegexp(g.clean); err != nil {
				return nil, err
			}
			out = append(out, g)
		}
	}
	return out, nil
}

// lineOf starts an error about the i-th glob of a list, when its line is known.
func lineOf(lines []int, i int) string {
	if i >= len(lines) {
		return ""
	}
	return atLine(lines[i])
}

func atLine(line int) string {
	if line == 0 {
		return ""
	}
	return fmt.Sprintf("line %d: ", line)
}

// globRegexp supports *, ** and ?, matched against slash-separated paths
// relative to the directory of the file they are written in. A glob that ends
// in a name without wildcards also matches the files below a directory of that
// name, since no linted file has the name of a directory.
func globRegexp(p string) (*regexp.Regexp, error) {
	slash := strings.HasSuffix(p, "/")
	p = strings.TrimRight(p, "/")
	last := p[strings.LastIndex(p, "/")+1:]
	var b strings.Builder
	b.WriteString("^")
	for i := 0; i < len(p); i++ {
		switch ch := p[i]; ch {
		case '*':
			if i+1 < len(p) && p[i+1] == '*' {
				i++
				if i+1 < len(p) && p[i+1] == '/' {
					i++
					b.WriteString("(?:.*/)?")
				} else {
					b.WriteString(".*")
				}
			} else {
				b.WriteString("[^/]*")
			}
		case '?':
			b.WriteString("[^/]")
		default:
			// Not string(ch), which reads one byte of a character outside
			// ASCII as a character of its own.
			b.WriteString(regexp.QuoteMeta(p[i : i+1]))
		}
	}
	switch {
	case slash:
		b.WriteString("/.*")
	case last != "" && !strings.ContainsAny(last, "*?"):
		b.WriteString("(?:/.*)?")
	}
	b.WriteString("$")
	return regexp.Compile(b.String())
}

func matchAny(globs []Glob, file relPath) bool {
	matched := false
	for _, g := range globs {
		if file.match(g) {
			matched = !g.Negate
		}
	}
	return matched
}

// testFiles is the glob of the files that Rule.NotInTests is about.
const testFiles = "**/*_test.go"

// limitToCode applies Rule.NotInTests, as an override before all others. It is
// for a configuration with everything it extends, whose entries can lift the limit.
func (c *Config) limitToCode() error {
	off := map[string]Rule{}
	for id, r := range c.Rules {
		if r.NotInTests {
			off[id] = Rule{Level: Off, Source: r.Source}
		}
	}
	if len(off) == 0 {
		return nil
	}
	globs, err := CompileGlobs([]string{testFiles})
	if err != nil {
		return err
	}
	c.Overrides = append([]Override{{Files: globs, Rules: off}}, c.Overrides...)
	return nil
}
