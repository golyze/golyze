// Package migrate converts a golangci-lint v2 configuration into a golyze
// configuration (see "Migration from .golangci.yml" in docs/design.md).
//
// Every enabled check is written out by its rule ID, so the result does not
// change when a golyze preset grows. Exclusions become `ignores`, `overrides`,
// rules that are off, and rule options. What golyze.yaml cannot express, such
// as an exclusion by source text, is listed in the report, and its rules stay
// on.
package migrate

import (
	"bytes"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/linters"
)

// Golangci is the part of golangci-lint's v2 configuration golyze reads.
type Golangci struct {
	Version string `yaml:"version"`
	Run     struct {
		Tests            *bool    `yaml:"tests"`
		BuildTags        []string `yaml:"build-tags"`
		RelativePathMode string   `yaml:"relative-path-mode"`
	} `yaml:"run"`
	Issues struct {
		Fix bool `yaml:"fix"`
	} `yaml:"issues"`
	Linters struct {
		Default    string                    `yaml:"default"`
		Enable     []string                  `yaml:"enable"`
		Disable    []string                  `yaml:"disable"`
		Settings   map[string]map[string]any `yaml:"settings"`
		Exclusions Exclusions                `yaml:"exclusions"`
	} `yaml:"linters"`
	Formatters struct {
		Enable []string `yaml:"enable"`
	} `yaml:"formatters"`
}

// Exclusions is golangci-lint's `linters.exclusions`.
type Exclusions struct {
	Generated   string          `yaml:"generated"`
	WarnUnused  bool            `yaml:"warn-unused"`
	Presets     []string        `yaml:"presets"`
	Rules       []ExclusionRule `yaml:"rules"`
	Paths       []string        `yaml:"paths"`
	PathsExcept []string        `yaml:"paths-except"`
}

// ExclusionRule is one entry of `linters.exclusions.rules`.
type ExclusionRule struct {
	Path       string     `yaml:"path"`
	PathExcept string     `yaml:"path-except"`
	Linters    StringList `yaml:"linters"`
	Text       string     `yaml:"text"`
	Source     string     `yaml:"source"`
}

// StringList is a list that golangci-lint also accepts as one string with
// commas.
type StringList []string

func (l *StringList) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind == yaml.ScalarNode {
		if n.Value != "" {
			*l = strings.Split(n.Value, ",")
		}
		return nil
	}
	return n.Decode((*[]string)(l))
}

// Parse reads a golangci-lint configuration.
func Parse(data []byte) (*Golangci, error) {
	// The version comes first: keys of version 1 can have other types.
	var v struct {
		Version string `yaml:"version"`
	}
	if err := yaml.Unmarshal(data, &v); err != nil {
		return nil, err
	}
	if v.Version != "2" {
		return nil, fmt.Errorf("golangci-lint configuration version %q: only version 2 is supported (run `golangci-lint migrate` first)", v.Version)
	}
	var g Golangci
	if err := yaml.Unmarshal(data, &g); err != nil {
		return nil, err
	}
	for name, settings := range g.Linters.Settings {
		dropNulls(name, settings)
		dropEmptyLists(name, settings)
	}
	return &g, nil
}

// dropNulls removes the keys without a value, for which golangci-lint keeps its
// default. In the lists of gomodguard, a key is the name of a module, so it stays,
// without settings.
func dropNulls(linter string, v any) {
	switch v := v.(type) {
	case map[string]any:
		for k, x := range v {
			if x == nil {
				delete(v, k)
			} else {
				dropNulls(linter, x)
			}
		}
	case []any:
		for _, x := range v {
			if modules, ok := x.(map[string]any); ok && linter == "gomodguard" {
				for name, settings := range modules {
					if settings == nil {
						modules[name] = map[string]any{}
					}
				}
			}
			dropNulls(linter, x)
		}
	}
}

// keptEmpty are the lists that golangci-lint takes as written when they are
// empty, not for its default, with what an empty one means to it.
var keptEmpty = map[string]string{
	"staticcheck.dot-import-whitelist":       "no import is allowed",
	"staticcheck.http-status-code-whitelist": "no status code is allowed",
	"staticcheck.initialisms":                "no initialism is known",
}

// dropEmptyLists removes the empty lists for which golangci-lint keeps its
// default. golyze would take some of them for no entries, and reject others.
func dropEmptyLists(linter string, settings map[string]any) {
	for k, v := range settings {
		if list, ok := v.([]any); ok && len(list) == 0 && keptEmpty[linter+"."+k] == "" {
			delete(settings, k)
		}
	}
}

// nolintLinter is golangci-lint's linter for //nolint comments.
const nolintLinter = "nolintlint"

// leftOut are the settings that golyze has no place for, with the reason that the
// report gives.
var leftOut = map[string]string{
	"revive.error-code":       "the levels of golyze's rules decide its exit code",
	"revive.max-open-files":   "it is for revive's own command; golyze opens the files itself",
	"revive.warning-code":     "the levels of golyze's rules decide its exit code",
	"unqueryvet.custom-rules": "unqueryvet's analyzer never applies them; write pattern rules instead",
}

// standard is golangci-lint's `linters.default: standard` set.
var standard = []string{"errcheck", "govet", "ineffassign", "staticcheck", "unused"}

// Result of a conversion.
type Result struct {
	YAML []byte
	Tags []string // the build tags in it
	// Notes says what was not converted, and what was but hides something else
	// than before or matches nothing here that would confirm it.
	Notes []Note

	claims []claimIn
	// enabled are the rules that are on in some file.
	enabled map[string]bool
	// skipsTests: with these ignores golyze does not load the tests, which
	// golangci-lint did.
	skipsTests bool
}

// Note is a line of the report.
type Note struct {
	Text string
	// Converted: the setting has its place in golyze.yaml, but not without a
	// difference.
	Converted bool
	// entry is the exclusion it is about, by index in entries, or -1.
	entry int
}

// Options says where the configuration is read from and written to.
type Options struct {
	// ConfigDir is the directory of the golangci-lint configuration: the
	// base of its paths and placeholders, and part of the tree whose files
	// decide how a path is written and which count as generated. Empty
	// leaves the placeholders and the files out.
	ConfigDir string
	// OutDir is the directory golyze.yaml goes to; the paths written into it
	// are relative to it.
	OutDir string
	// Renamed: the file there has another name than golyze.yaml, so a run applies
	// it with --config, to every file.
	Renamed bool
	// LintDir is the directory whose packages are linted, OutDir without one.
	LintDir string
	// KeepComments leaves the suppression comments of other tools alone.
	KeepComments bool
}

// Convert builds golyze.yaml from a golangci-lint configuration. What it hides
// follows from the exclusions alone; Check also compares it by linting.
func Convert(g *Golangci, o Options) (*Result, error) {
	paths, err := newPathGlobs(o, basePath(g, o, func(string, ...any) {}))
	if err != nil {
		return nil, err
	}
	return convert(g, o, paths, adjustment{})
}

// adjustment is what linting changes about a conversion.
type adjustment struct {
	// without leaves every exclusion out.
	without bool
	// undo holds what not to claim, with the findings it would hide too.
	undo map[claim]string
	// names are the functions and symbols that the findings here are about, by
	// rule ID.
	names map[string][]string
	// handled are the functions whose every finding here an exclusion hides,
	// at least one the preset std-error-handling.
	handled []string
	// loadTests writes a glob for the test files that does not keep golyze
	// from loading them.
	loadTests bool
	// foreignLeft: suppression comments of other tools stay, so the rule that
	// reports them is no error yet.
	foreignLeft bool
}

func convert(g *Golangci, o Options, paths *pathGlobs, adjust adjustment) (*Result, error) {
	res := &Result{}
	note := func(format string, args ...any) {
		res.Notes = append(res.Notes, Note{Text: fmt.Sprintf(format, args...), entry: -1})
	}
	expand, err := placeholders(o, basePath(g, o, note))
	if err != nil {
		return nil, err
	}
	enabled := map[string]bool{}
	switch g.Linters.Default {
	case "", "standard":
		for _, n := range standard {
			enabled[n] = true
		}
	case "none":
	case "all":
		for _, l := range linters.All() {
			if l.Name != "local" && l.Name != "golyze" {
				enabled[l.Name] = true
			}
		}
		enabled[nolintLinter] = true
		note("linters.default: all enables every linter golyze has; golangci-lint's own list may differ")
	default:
		return nil, fmt.Errorf("linters.default: %q is not supported", g.Linters.Default)
	}
	for _, n := range g.Linters.Enable {
		enabled[n] = true
	}
	off := map[string]bool{}
	for _, n := range g.Linters.Disable {
		off[n] = true
		delete(enabled, n)
		if c := linters.Canonical(n); c != n {
			note("linters.disable: %s is part of %s; only %s under linters.enable was undone", n, c, n)
		}
	}
	// golangci-lint's older names have no rule IDs of their own.
	names := map[string]bool{}
	for n := range enabled {
		if c := linters.Canonical(n); !off[c] {
			names[c] = true
		}
	}
	rules := map[string]any{}
	for _, name := range slices.Sorted(maps.Keys(names)) {
		if name == nolintLinter {
			if err := nolintlint(expand(g.Linters.Settings[name]), rules, note); err != nil {
				return nil, err
			}
			continue
		}
		l := linters.Get(name)
		if l == nil {
			note("linter %s: golyze does not have it", name)
			continue
		}
		checks, unknown, err := l.FromGolangci(expand(g.Linters.Settings[name]))
		if err != nil {
			return nil, err
		}
		if err := relativeToOut(l, checks, g.Linters.Settings[name], o); err != nil {
			return nil, err
		}
		dropped := func(key string) {
			note("linters.settings.%s: %q is not a setting golyze reads; golangci-lint ignores keys it does not know, so it was dropped", name, key)
		}
		for _, u := range unknown {
			if u.Fails {
				note("linters.settings.%s: %q is not a setting golyze reads, so it was dropped; golangci-lint stops with an error at it", name, u.Key)
			} else {
				dropped(u.Key)
			}
		}
		for key, reason := range leftOut {
			if of, key, _ := strings.Cut(key, "."); of == name && g.Linters.Settings[name][key] != nil {
				note("linters.settings.%s: %s: %s", name, key, reason)
			}
		}
		dropUnknown(l, checks, dropped)
		for _, check := range slices.Sorted(maps.Keys(checks)) {
			id := name + "/" + check
			if opts := checks[check]; len(opts) > 0 {
				rules[id] = map[string]any{"level": "error", "options": opts}
			} else {
				rules[id] = "error"
			}
		}
	}
	for name := range g.Linters.Settings {
		if c := linters.Canonical(name); c != name {
			note("linters.settings.%s: golangci-lint reads these settings under %s; dropped", name, c)
		} else if !names[name] {
			note("linters.settings.%s: the linter is not enabled; settings dropped", name)
		}
	}
	out := map[string]any{"rules": rules}
	ex := g.Linters.Exclusions
	generated := ex.Generated
	if adjust.without {
		ex = Exclusions{}
	}
	e := &exclusions{rules: rules, paths: paths, adjustment: adjust}
	if err := e.convert(ex); err != nil {
		return nil, err
	}
	// Rules that are off come last, so that an entry with options does not
	// turn one on again.
	var overrides []any
	for _, o := range e.ignoredByFiles() {
		overrides = append(overrides, o)
	}
	for _, o := range e.merged() {
		overrides = append(overrides, o)
	}
	if len(overrides) > 0 {
		out["overrides"] = overrides
	}
	// The globs with "!" that paths-except needs are the first of these.
	ignores := e.ignores
	if g.Run.Tests != nil && !*g.Run.Tests {
		ignores = append(ignores, config.TestFiles)
	} else if globs, err := config.CompileGlobs(ignores); err != nil {
		return nil, err
	} else if (&config.Config{Ignores: globs}).IgnoresTests() {
		if adjust.loadTests {
			// go builds no file named _test.go, so both globs cover the same.
			const loaded = "**/*?_test.go"
			ignores = slices.Clone(ignores)
			for i, g := range ignores {
				if g == config.TestFiles {
					ignores[i] = loaded
				}
			}
			e.check("linters.exclusions.paths: ignores has %s instead of %s, with which golyze would not load the tests; what it reports in other files can depend on them", loaded, config.TestFiles)
		} else {
			res.skipsTests = true
			e.check("linters.exclusions.paths: with %s in ignores, golyze does not load the tests either, so unused also reports what only tests use", config.TestFiles)
		}
	}
	if res.Tags = g.Run.BuildTags; len(res.Tags) > 0 {
		out["builds"] = map[string]any{"default": map[string]any{"tags": g.Run.BuildTags}}
	}
	switch generated {
	case "", "strict":
	case "lax":
		if o.ConfigDir == "" {
			note("linters.exclusions.generated: lax; golyze excludes only files with the `// Code generated ... DO NOT EDIT.` header (strict); list other generated files in `ignores`")
			break
		}
		ignores = append(ignores, laxGenerated(paths.files)...)
	default:
		note("linters.exclusions.generated: %s; golyze always excludes files with the `// Code generated ... DO NOT EDIT.` header", generated)
	}
	if g.Issues.Fix {
		note("issues.fix: golyze fixes only when asked; run `golyze run --fix` for the safe fixes")
	}
	if len(ignores) > 0 {
		out["ignores"] = ignores
	}
	for _, f := range g.Formatters.Enable {
		note("formatters: %s is a formatter; golyze does not format code", f)
	}
	res.Notes = append(res.Notes, e.notes...)
	res.claims, res.enabled = e.claims, map[string]bool{}
	for id := range rules {
		res.enabled[id] = e.enabled(id)
	}
	// The exclusions are not about this rule, which golangci-lint does not have.
	rules[linters.ForeignSuppression] = "error"
	if adjust.foreignLeft {
		rules[linters.ForeignSuppression] = "warning"
	}
	// Moving over does not change how a team works with suppressions.
	for _, id := range guards {
		rules[id] = "off"
	}
	extends, rest := usePresets(rules)
	if out["rules"] = rest; len(extends) > 0 {
		out["extends"] = extends
	}
	slices.SortStableFunc(res.Notes, func(a, b Note) int { return strings.Compare(a.Text, b.Text) })
	var doc yaml.Node
	if err := doc.Encode(out); err != nil {
		return nil, err
	}
	explainGuards(&doc, o.Renamed)
	var buf bytes.Buffer
	buf.WriteString("# Converted from .golangci.yml by `golyze migrate golangci-lint`.\n")
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(&doc); err != nil {
		return nil, err
	}
	res.YAML = buf.Bytes()
	return res, nil
}

// guards are the rules that compare with what a person approved, in the order of
// golyze.yaml.
var guards = []string{linters.MissingBaseline, linters.NewSuppression, linters.WeakenedConfig}

// GuardCommand records what is there when the guards are turned on.
const GuardCommand = "golyze baseline record --rules " + linters.NewSuppression + "," + linters.WeakenedConfig

// explainGuards says at the first of the guards what they are for. Without their
// lines they would stay off too, since no preset of a linter has them.
func explainGuards(doc *yaml.Node, renamed bool) {
	command := GuardCommand
	if renamed {
		command += " --config <this file>"
	}
	for i := 0; i+1 < len(doc.Content); i += 2 {
		if doc.Content[i].Value != "rules" {
			continue
		}
		for _, key := range doc.Content[i+1].Content {
			if key.Value == guards[0] {
				key.HeadComment = "# " + guards[0] + ", " + guards[1] + " and\n# " + guards[2] +
					" report new suppressions and weaker configuration until\n# a person approves them. To turn them on, set the three to error, and run:\n# " + command
				return
			}
		}
	}
}

// nolintlint carries over what the linter asks of //nolint comments to the rules
// about //golyze:ignore, which always names rules (require-specific).
func nolintlint(settings, rules map[string]any, note func(string, ...any)) error {
	on := map[string]bool{}
	for _, key := range slices.Sorted(maps.Keys(settings)) {
		v := settings[key]
		switch key {
		case "allow-unused", "require-explanation", "require-specific":
			b, ok := v.(bool)
			if !ok {
				return fmt.Errorf("nolintlint: %q: want true or false, got %v", key, v)
			}
			on[key] = b
		case "allow-no-explanation":
			note("linters.settings.nolintlint: allow-no-explanation: %s asks for a reason whatever rule a comment names", linters.SuppressionReason)
		default:
			note("linters.settings.nolintlint: %q is not a setting golyze reads; golangci-lint ignores keys it does not know, so it was dropped", key)
		}
	}
	if !on["allow-unused"] {
		rules[linters.UnusedSuppression] = "error"
	}
	if on["require-explanation"] {
		rules[linters.SuppressionReason] = "error"
	}
	return nil
}

// dropUnknown removes the keys that the linter rejects as unknown inside the
// values of the checks' options, which golangci-lint ignores, reporting each.
func dropUnknown(l *linters.Linter, checks map[string]map[string]any, dropped func(key string)) {
	for range 100 {
		opts := map[string]map[string]any{}
		for c, o := range checks {
			if len(o) > 0 {
				opts[c] = o
			}
		}
		var u *linters.UnknownOptionError
		if len(opts) == 0 || !errors.As(l.Configure(opts), &u) {
			return
		}
		found := false
		for _, o := range checks {
			found = dropKey(o, u.Key) || found
		}
		if !found {
			return
		}
		dropped(u.Key)
	}
}

// dropKey deletes key from every map in v, nested ones included.
func dropKey(v any, key string) bool {
	found := false
	switch v := v.(type) {
	case map[string]any:
		if _, ok := v[key]; ok {
			delete(v, key)
			found = true
		}
		for _, x := range v {
			found = dropKey(x, key) || found
		}
	case []any:
		for _, x := range v {
			found = dropKey(x, key) || found
		}
	}
	return found
}

// basePath is the directory golangci-lint matches paths from, and
// ${base-path}.
func basePath(g *Golangci, o Options, note func(string, ...any)) string {
	base := o.ConfigDir
	if base == "" {
		return ""
	}
	switch g.Run.RelativePathMode {
	case "", "cfg":
	case "gomod", "gitroot":
		marker := map[string]string{"gomod": "go.mod", "gitroot": ".git"}[g.Run.RelativePathMode]
		for d := o.ConfigDir; ; d = filepath.Dir(d) {
			if _, err := os.Stat(filepath.Join(d, marker)); err == nil {
				base = d
				break
			}
			if filepath.Dir(d) == d {
				break
			}
		}
	default:
		note("run.relative-path-mode: %s; ${base-path} and the paths of exclusions are taken from the configuration's directory", g.Run.RelativePathMode)
	}
	return base
}

// placeholders returns a function that expands golangci-lint's
// ${config-path} and ${base-path} in setting values, as paths relative to
// golyze.yaml. golyze resolves the path options that hold them against the
// configuration's directory.
func placeholders(o Options, base string) (func(map[string]any) map[string]any, error) {
	if o.ConfigDir == "" {
		return func(m map[string]any) map[string]any { return m }, nil
	}
	rel := func(dir string) (string, error) { return filepath.Rel(o.OutDir, dir) }
	cfgRel, err := rel(o.ConfigDir)
	if err != nil {
		return nil, err
	}
	baseRel, err := rel(base)
	if err != nil {
		return nil, err
	}
	var pairs []string
	for _, p := range [][2]string{{"${config-path}", cfgRel}, {"${base-path}", baseRel}} {
		if p[1] == "." {
			pairs = append(pairs, p[0]+"/", "")
		}
		pairs = append(pairs, p[0], filepath.ToSlash(p[1]))
	}
	r := strings.NewReplacer(pairs...)
	var walk func(v any) any
	walk = func(v any) any {
		switch v := v.(type) {
		case string:
			return r.Replace(v)
		case map[string]any:
			out := make(map[string]any, len(v))
			for k, x := range v {
				out[k] = walk(x)
			}
			return out
		case []any:
			out := make([]any, len(v))
			for i, x := range v {
				out[i] = walk(x)
			}
			return out
		}
		return v
	}
	return func(m map[string]any) map[string]any {
		if m == nil {
			return nil
		}
		return walk(m).(map[string]any)
	}, nil
}

// relativeToOut rewrites the relative paths in options, which golangci-lint
// reads from the directory it runs in, for a golyze.yaml in another one. Those
// that start with a placeholder are written for it already.
func relativeToOut(l *linters.Linter, checks map[string]map[string]any, settings map[string]any, o Options) error {
	if o.LintDir == "" || o.LintDir == o.OutDir {
		return nil
	}
	base, err := filepath.Rel(o.OutDir, o.LintDir)
	if err != nil {
		return err
	}
	written, _, err := l.FromGolangci(settings)
	if err != nil {
		return err
	}
	for _, chk := range l.Checks {
		opts := checks[chk.Name]
		for name, v := range opts {
			opt, _ := chk.Option(name)
			s, _ := v.(string)
			as, _ := written[chk.Name][name].(string)
			paths, before := opt.Paths(s), opt.Paths(as)
			if paths == nil || len(paths) != len(before) {
				continue
			}
			for i, p := range paths {
				if p != "" && !filepath.IsAbs(p) && !strings.HasPrefix(before[i], "${") {
					paths[i] = filepath.ToSlash(filepath.Join(base, p))
				}
			}
			opts = maps.Clone(opts) // checks can share it
			opts[name] = strings.Join(paths, ",")
		}
		if opts != nil {
			checks[chk.Name] = opts
		}
	}
	return nil
}

// laxMarkers are the phrases golangci-lint's `generated: lax` looks for in
// a file's comments up to its package clause, ignoring case.
var laxMarkers = []string{"code generated", "do not edit", "autogenerated file", "* generated by: swagger codegen "}

// laxGenerated lists, relative to golyze.yaml, the Go files that lax mode
// treats as generated and golyze's strict detection does not.
func laxGenerated(files []goFile) []string {
	var out []string
	for _, file := range files {
		if !strings.HasSuffix(file.path, ".go") {
			continue
		}
		// golangci-lint parses up to the package clause; the comments read
		// on the way, which may include ones after it, decide.
		f, err := parser.ParseFile(token.NewFileSet(), file.path, nil, parser.PackageClauseOnly|parser.ParseComments)
		if err != nil || ast.IsGenerated(f) {
			continue
		}
		var doc []string
		for _, c := range f.Comments {
			doc = append(doc, strings.TrimSpace(c.Text()))
		}
		text := strings.ToLower(strings.Join(doc, "\n"))
		if slices.ContainsFunc(laxMarkers, func(m string) bool { return strings.Contains(text, m) }) {
			out = append(out, file.out)
		}
	}
	sort.Strings(out)
	return out
}

// name is what the report calls the rule.
func (r ExclusionRule) name() string { return "linters.exclusions.rules: " + r.describe() }

func (r ExclusionRule) describe() string {
	var parts []string
	for _, kv := range [][2]string{{"path", r.Path}, {"path-except", r.PathExcept}, {"text", r.Text}, {"source", r.Source}} {
		if kv[1] != "" {
			parts = append(parts, fmt.Sprintf("%s %q", kv[0], kv[1]))
		}
	}
	if len(r.Linters) > 0 {
		parts = append(parts, "linters "+strings.Join(r.Linters, ","))
	}
	return strings.Join(parts, ", ")
}
