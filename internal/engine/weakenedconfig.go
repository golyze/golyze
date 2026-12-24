package engine

import (
	"cmp"
	"fmt"
	"go/token"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/golyze/golyze/internal/baseline"
	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/linters"
	"github.com/golyze/golyze/internal/load"
	"github.com/golyze/golyze/internal/report"
)

// ConfigFinding is a finding of golyze/weakened-config, or the one of
// golyze/missing-baseline of a module.
type ConfigFinding struct {
	report.Issue
	// Change is what is weaker, or Part the part of a rule that changed. Both are
	// nil for golyze/missing-baseline.
	Change *baseline.ConfigChange
	Part   *baseline.RulePart
	// File is the configuration that turns the rule of Part on, by its name in the
	// record.
	File string
	// Around is the record that golyze/missing-baseline goes by, by its path from
	// the module, or "" when only the configuration asks for one.
	Around string
	// Unrecorded: the module has no record itself, so that the finding stands for
	// those about its suppressions too.
	Unrecorded bool
}

// Same reports whether the finding is about the same change as another one, of
// the module at an earlier time.
func (f ConfigFinding) Same(other ConfigFinding) bool {
	switch {
	case f.Rule != other.Rule || (f.Change == nil) != (other.Change == nil) || (f.Part == nil) != (other.Part == nil):
		return false
	case f.Change != nil:
		return f.Change.Same(*other.Change)
	case f.Part != nil:
		return f.Part.Key == other.Part.Key && f.Part.Hash == other.Part.Hash
	}
	return f.Around == other.Around && (other.Unrecorded || !f.Unrecorded)
}

// Renamed returns the finding with the IDs that rules have now.
func (f ConfigFinding) Renamed(rs baseline.Renames) ConfigFinding {
	if f.Change != nil {
		change := rs.Of(*f.Change)
		f.Change = &change
	}
	if f.Part != nil {
		part := rs.OfPart(f.File, *f.Part)
		f.Part = &part
	}
	return f
}

// Config returns the name that the record has for the configuration that the
// finding is about, and "" when it is about none that is there.
func (f ConfigFinding) Config() string {
	if f.Change != nil && !f.Change.Gone {
		return f.Change.File
	}
	return f.File
}

// moduleConfigs lists, for the directory of each main module with a package to
// lint, the golyze.yaml files that apply to those or to its go.mod, the nearest
// to that first. A package that is none of the roots, since its golyze.yaml
// ignores the only files that it has, its tests, counts too. A module of the
// workspace that is only imported does not.
func moduleConfigs(lookup *config.Lookup, g *load.Graph) map[string][]string {
	out := map[string][]string{}
	for _, p := range g.Packages {
		if !p.Target || p.Dir == "" || p.Module == nil || !p.Module.Main {
			continue
		}
		if _, ok := out[p.Module.Dir]; !ok {
			out[p.Module.Dir] = nil
		}
		for _, path := range []string{lookup.Path(p.Dir), lookup.GoModPath(p.Module.Dir)} {
			if path != "" && !slices.Contains(out[p.Module.Dir], path) {
				out[p.Module.Dir] = append(out[p.Module.Dir], path)
			}
		}
	}
	for _, paths := range out {
		slices.SortFunc(paths, func(a, b string) int { return cmp.Or(len(a)-len(b), cmp.Compare(a, b)) })
	}
	return out
}

// knownRule reports whether this golyze has a rule. One of the repository counts
// always: it is the repository that removed it.
func knownRule(id string) bool {
	if strings.HasPrefix(id, "local/") {
		return true
	}
	_, err := linters.Lookup(id)
	return err == nil
}

// ConfigName is the name that the baseline of a module has for a configuration
// file: its path from the module's directory, with slashes.
func ConfigName(o Options, module, path string) string {
	if !filepath.IsAbs(path) {
		path = filepath.Join(o.Dir, path)
	}
	name, err := filepath.Rel(module, path)
	if err != nil {
		return filepath.ToSlash(path)
	}
	if !filepath.IsLocal(name) {
		// go and a shell can spell a directory differently that has links above.
		if root, err := filepath.EvalSymlinks(module); err == nil {
			if real, err := filepath.EvalSymlinks(filepath.Dir(path)); err == nil {
				if rel, err := filepath.Rel(root, filepath.Join(real, filepath.Base(path))); err == nil {
					name = rel
				}
			}
		}
	}
	return filepath.ToSlash(name)
}

// goModConfig returns the go.mod of a module as a configuration that has only
// `ignores`. Without it, one line there would take a directory with its
// golyze.yaml out of the comparison.
func goModConfig(module string) (*config.Config, error) {
	path := filepath.Join(module, baseline.GoMod)
	ignores, err := load.GoModIgnores(module)
	if err != nil {
		return nil, err
	}
	c := &config.Config{Path: path, Dir: module, Files: []string{path}}
	for _, ig := range ignores {
		pattern := ig.Path
		if strings.HasPrefix(pattern, "!") {
			pattern = `\` + pattern // takes nothing back here
		}
		c.Ignores = append(c.Ignores, config.Glob{Pattern: pattern, Source: path, Line: ig.Line})
	}
	return c, nil
}

// ConfigChanges compares the configurations of a module, the files at paths and
// its go.mod, with its record. Without --config it also tells which of those that
// the record has are gone.
func ConfigChanges(o Options, module string, paths []string, record *baseline.Record) (map[string]*config.Config, []baseline.ConfigChange, error) {
	lookup, used := o.lookup(), map[string]*config.Config{}
	var out []baseline.ConfigChange
	for _, path := range paths {
		c, err := lookup.File(path)
		if err != nil {
			return nil, nil, &ConfigError{err}
		}
		name := ConfigName(o, module, path)
		used[name] = c
		out = append(out, record.ConfigChanges(name, c, knownRule)...)
	}
	// A go.mod alone makes no record of a configuration.
	if len(paths) > 0 || len(record.Summarized()) > 0 {
		c, err := goModConfig(module)
		if err != nil {
			return nil, nil, &ConfigError{err}
		}
		used[baseline.GoMod] = c
		out = append(out, record.ConfigChanges(baseline.GoMod, c, knownRule)...)
	}
	if lookup.Every() != nil {
		return used, out, nil
	}
	for _, name := range record.Summarized() {
		if used[name] == nil && !lookup.Exists(filepath.Join(module, filepath.FromSlash(name))) {
			out = append(out, record.ConfigChanges(name, nil, knownRule)...)
		}
	}
	return used, out, nil
}

// ConfigsToRecord returns the configurations of a module, as Approve takes them,
// that the record has not as they are, or that are weaker there.
func (r *Result) ConfigsToRecord(o Options, module string, record *baseline.Record) (map[string]*config.Summary, error) {
	if _, ok := r.ModuleConfigs[module]; !ok {
		return nil, nil // not linted
	}
	used, changes, err := ConfigChanges(o, module, r.ModuleConfigs[module], record)
	if err != nil {
		return nil, err
	}
	out := map[string]*config.Summary{}
	for _, change := range changes {
		if change.Gone {
			out[change.File] = nil
			continue
		}
		if !baseline.IsConfigName(change.File) {
			return nil, &ConfigError{fmt.Errorf("%q cannot be recorded, because the path has a colon or a character that cannot be printed", change.File)}
		}
		s := used[change.File].Summary()
		out[change.File] = &s
	}
	return out, nil
}

// ConfigFindings reports how the configurations of a module are weaker than in
// its record, and that it has none, or not that of files that it took over.
//
// The findings have the highest level that the rule has in one of them, now or in
// the record. Lowering it is a change that nobody approved yet, and a nested
// golyze.yaml mostly does not name the rule.
func ConfigFindings(o Options, module string, paths []string, record *baseline.Record, rules *RuleReader) ([]ConfigFinding, error) {
	out, err := missingBaseline(o, module, paths, record)
	if err != nil || len(record.Summarized()) == 0 {
		return out, err
	}
	used, changes, err := ConfigChanges(o, module, paths, record)
	if err != nil {
		return nil, err
	}
	level := record.HighestLevelOf(linters.WeakenedConfig)
	for _, c := range used {
		level = max(level, c.Rules[linters.WeakenedConfig].Level)
	}
	if level == config.Off {
		return out, nil
	}
	for _, change := range changes {
		pos := token.Position{Filename: filepath.Join(module, filepath.FromSlash(change.File)), Line: 1, Column: 1}
		if c := used[change.File]; c != nil {
			pos = placeOfLine(o, c, change.Source, change.Line)
		}
		is := configIssue(linters.WeakenedConfig, level, pos)
		is.Text, is.Hint = describe(change), approveConfigHint(o, module, change)
		out = append(out, ConfigFinding{Issue: is, Change: &change})
	}
	records := baseline.RecordsWith(record)
	for _, name := range slices.Sorted(maps.Keys(used)) {
		found, err := rules.changedRules(o, records, record, name, used[name], level)
		if err != nil {
			return nil, err
		}
		out = append(out, found...)
	}
	rules.records = append(rules.records, records.Read...)
	return out, nil
}

const noRecord = "no record to compare suppressions and the configuration with"

// missingBaseline is the finding that a module has no record, or that another
// record covers files of the module that it does not read. No configuration
// decides about the second: see baseline.Record.LookAround.
func missingBaseline(o Options, module string, paths []string, record *baseline.Record) ([]ConfigFinding, error) {
	unrecorded := len(record.Summarized()) == 0
	level, at, err := missingLevel(o, module, paths)
	if err != nil {
		return nil, err
	}
	if !unrecorded {
		level = config.Off
	}
	around, dir := record.LevelAround(linters.MissingBaseline)
	if level = max(level, around); level == config.Off {
		return nil, nil
	}
	f := ConfigFinding{Issue: configIssue(linters.MissingBaseline, level, at), Unrecorded: unrecorded}
	f.Text, f.Hint = noRecord, "ask the user whether to set the three rules to off in golyze.yaml, or to record what is there with:\n"+recordCommand(o, module)
	if around == config.Off {
		return []ConfigFinding{f}, nil
	}
	f.Around = pathFrom(module, filepath.Join(dir, ".golyze"))
	if len(dir) < len(module) {
		f.Text, f.Hint = coveredBy(o, module, f.Around, len(paths) > 0)
	} else {
		f.Text, f.Hint = unread(o, module, f.Around)
	}
	return []ConfigFinding{f}, nil
}

func unread(o Options, module, record string) (text, hint string) {
	return record + " has a record that nothing reads, because there is no go.mod beside it",
		"restore the go.mod; if it has to go, ask the user, and after they agree remove " + record + " and run:\n" + recordCommand(o, module)
}

// UnreadRecord is the finding that a change removed the go.mod beside the record
// in dir, below the module, where a run lints nothing.
func UnreadRecord(o Options, module string, paths []string, dir string, level config.Level) (ConfigFinding, error) {
	_, at, err := missingLevel(o, module, paths)
	f := ConfigFinding{Issue: configIssue(linters.MissingBaseline, level, at), Around: pathFrom(module, filepath.Join(dir, ".golyze"))}
	f.Text, f.Hint = unread(o, module, f.Around)
	return f, err
}

// missingLevel returns the highest level of golyze/missing-baseline in the
// configurations of a module, and where to report it: at the first that has it,
// or at the go.mod when there is none.
func missingLevel(o Options, module string, paths []string) (config.Level, token.Position, error) {
	level, at := config.Off, token.Position{Filename: filepath.Join(module, "go.mod"), Line: 1, Column: 1}
	for i, path := range paths {
		c, err := o.lookup().File(path)
		if err != nil {
			return level, at, &ConfigError{err}
		}
		if l := c.Rules[linters.MissingBaseline].Level; i == 0 || l > level {
			level, at = l, placeOfLine(o, c, "", 0)
		}
	}
	return level, at, nil
}

// coveredBy says that a module without a record is in a directory that another
// one covers, and what to do.
func coveredBy(o Options, module, record string, configured bool) (text, hint string) {
	agree := "after they agree run:\n"
	if !configured {
		agree = "after they agree add a golyze.yaml and run:\n"
	}
	return noRecord + ", but " + record + " has one for this directory",
		"undo a change that made this a module of its own; if it has to be one, ask the user, and " + agree + recordCommand(o, module)
}

// NewModule is the finding about a module that a change added in a directory
// that the record in dir covers, and that a run in the module of that record does
// not lint any more.
func NewModule(o Options, module, dir string, level config.Level) ConfigFinding {
	at := token.Position{Filename: filepath.Join(module, "go.mod"), Line: 1, Column: 1}
	f := ConfigFinding{Issue: configIssue(linters.MissingBaseline, level, at), Unrecorded: true, Around: pathFrom(module, filepath.Join(dir, ".golyze"))}
	f.Text, f.Hint = coveredBy(o, module, f.Around, o.lookup().Path(module) != "")
	return f
}

// LostRecord is the finding that a change removed the record in dir, which
// covered files of a module and had a higher level than what is there now.
func LostRecord(o Options, module string, paths []string, dir string, level config.Level) (ConfigFinding, error) {
	_, at, err := missingLevel(o, module, paths)
	f := ConfigFinding{Issue: configIssue(linters.MissingBaseline, level, at), Around: pathFrom(module, filepath.Join(dir, ".golyze"))}
	f.Text = "the change removed the record in " + f.Around + ", so nothing tells what it turned off"
	f.Hint = "restore " + f.Around + "; if the record has to go, ask the user"
	return f, err
}

// pathFrom names a file or a directory by its path from a module.
func pathFrom(module, path string) string {
	rel, err := filepath.Rel(module, path)
	if err != nil || !baseline.Printable(rel) {
		return "another module"
	}
	return filepath.ToSlash(rel)
}

func configIssue(rule string, level config.Level, pos token.Position) report.Issue {
	return report.Issue{
		Rule: rule, Linter: report.OwnLinter, Level: level.String(), Pos: pos,
		Place: report.Place{Dir: filepath.Dir(pos.Filename), Decl: baseline.FileMark + filepath.Base(pos.Filename)},
	}
}

// placeOfLine returns where a line of a configuration is, or the start of its file
// for what no line of it, or of a file that it extends, says.
func placeOfLine(o Options, c *config.Config, source string, line int) token.Position {
	if line < 1 || !slices.Contains(c.Files, source) {
		source, line = c.Path, 1
	}
	if !filepath.IsAbs(source) {
		source = filepath.Join(o.Dir, source)
	}
	return token.Position{Filename: source, Line: line, Column: 1}
}

func describe(c baseline.ConfigChange) string {
	switch {
	case c.New:
		return "this configuration is new, and not approved"
	case c.Gone:
		return "this configuration is gone, which is not approved"
	case c.File == baseline.GoMod:
		return fmt.Sprintf("the ignore directives have %s in addition, which is not approved", c.Where)
	case c.Rule == "":
		return fmt.Sprintf("ignores has %s in addition, which is not approved", c.Where)
	}
	where := ""
	if c.Where != "" {
		where = " in " + c.Where
	}
	return fmt.Sprintf("%s went from %s to %s%s, which is not approved", c.Rule, c.From, c.To, where)
}

func approveConfigHint(o Options, module string, c baseline.ConfigChange) string {
	fix := "undo the change, and fix the code instead"
	if c.New {
		fix = "remove the file, and fix the code instead"
	}
	command := baseline.CommandIn(o.Dir, module, "golyze approve "+baseline.ShellQuote(c.Entry)+configFlag(o, module)+" --reason '...'")
	if !baseline.IsConfigName(c.File) || !baseline.Printable(command) {
		return fix + "; it cannot be approved, because the path has a colon or a character that cannot be printed"
	}
	return fix + "; if it has to stay, ask the user, and after they agree run:\n" + command
}

// recordCommand writes the first record of a module.
func recordCommand(o Options, module string) string {
	command := baseline.CommandIn(o.Dir, module, "golyze baseline record --rules "+linters.NewSuppression+","+linters.WeakenedConfig+configFlag(o, module))
	if !baseline.Printable(command) {
		command = "golyze baseline record --rules " + linters.NewSuppression + "," + linters.WeakenedConfig
	}
	return command
}

// configFlag is the --config of a command about a module, when the run has one.
func configFlag(o Options, module string) string {
	c := o.lookup().Every()
	if c == nil || c.Path == "" {
		return ""
	}
	path := c.Path
	if root, err := baseline.ModuleRoot(o.Dir); err != nil || root != module {
		path, _ = filepath.Abs(path)
	} else if rel, err := filepath.Rel(o.Dir, path); err == nil && len(rel) < len(path) {
		path = rel
	}
	return " --config " + baseline.ShellQuote(path)
}

// compareConfigs reports what is weaker in the configurations of the modules of
// a run than in their records, and returns the level of golyze/missing-baseline
// for those that have none.
func (b baselines) compareConfigs(o Options, configs map[string][]string, rules *RuleReader) ([]report.Issue, map[string]string, error) {
	var out []report.Issue
	missing := map[string]string{}
	for _, module := range slices.Sorted(maps.Keys(b)) {
		paths, linted := configs[module]
		if !linted {
			continue
		}
		found, err := ConfigFindings(o, module, paths, b[module], rules)
		if err != nil {
			return nil, nil, err
		}
		for _, f := range found {
			if f.Unrecorded {
				missing[module] = f.Level
			}
			out = append(out, f.Issue)
		}
	}
	return DistinctIssues(out), missing, nil
}

// DistinctIssues keeps one of the findings about a rule that several
// configurations or modules turn on, with the highest level.
func DistinctIssues(issues []report.Issue) []report.Issue {
	var out []report.Issue
	for _, is := range issues {
		i := slices.IndexFunc(out, func(o report.Issue) bool {
			return o.Rule == is.Rule && o.Pos == is.Pos && o.Text == is.Text && o.Hint == is.Hint
		})
		if i < 0 {
			out = append(out, is)
		} else if !AtLeast(out[i].Level, is.Level) {
			out[i].Level = is.Level
		}
	}
	return out
}

// AtLeast reports whether a level is as high as another one.
func AtLeast(level, other string) bool {
	order := []string{config.Off.String(), config.Shadow.String(), config.Warn.String(), config.Error.String()}
	return slices.Index(order, level) >= slices.Index(order, other)
}
