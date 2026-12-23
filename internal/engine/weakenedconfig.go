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
	// Change is what is weaker, nil for golyze/missing-baseline.
	Change *baseline.ConfigChange
}

// Same reports whether the finding is about the same change as another one, of
// the module at another time.
func (f ConfigFinding) Same(other ConfigFinding) bool {
	if f.Rule != other.Rule || f.Change == nil || other.Change == nil {
		return f.Rule == other.Rule
	}
	return f.Change.Same(*other.Change)
}

// moduleConfigs lists, for the directory of each main module, the golyze.yaml
// files that apply to its packages or its go.mod, the nearest to that first. A
// package that is none of the roots, since its golyze.yaml ignores the only files
// that it has, its tests, counts too.
func moduleConfigs(lookup *config.Lookup, g *load.Graph) map[string][]string {
	out := map[string][]string{}
	for dir := range mainModuleDirs(g) {
		out[dir] = nil
	}
	for _, p := range g.Packages {
		if !p.Target || p.Dir == "" || p.Module == nil || !p.Module.Main {
			continue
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

// configName is the name that the baseline of a module has for a configuration
// file: its path from the module's directory, with slashes.
func configName(o Options, module, path string) string {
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

// ConfigChanges compares the configurations of a module, the files at paths,
// with its record. Without --config it also tells which of those that the record
// has are gone.
func ConfigChanges(o Options, module string, paths []string, record *baseline.Record) (map[string]*config.Config, []baseline.ConfigChange, error) {
	lookup, used := o.lookup(), map[string]*config.Config{}
	var out []baseline.ConfigChange
	for _, path := range paths {
		c, err := lookup.File(path)
		if err != nil {
			return nil, nil, &ConfigError{err}
		}
		name := configName(o, module, path)
		used[name] = c
		out = append(out, record.ConfigChanges(name, c, knownRule)...)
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
// its record, or that it has none of them.
//
// The findings have the highest level that the rule has in one of them, now or in
// the record. Lowering it is a change that nobody approved yet, and a nested
// golyze.yaml mostly does not name the rule.
func ConfigFindings(o Options, module string, paths []string, record *baseline.Record) ([]ConfigFinding, error) {
	if len(record.Summarized()) == 0 {
		return missingBaseline(o, module, paths, record)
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
		return nil, nil
	}
	var out []ConfigFinding
	for _, change := range changes {
		pos := token.Position{Filename: filepath.Join(module, filepath.FromSlash(change.File)), Line: 1, Column: 1}
		if c := used[change.File]; c != nil {
			pos = placeOfLine(o, c, change.Source, change.Line)
		}
		is := configIssue(linters.WeakenedConfig, level, pos)
		is.Text, is.Hint = describe(change), approveConfigHint(o, module, change)
		out = append(out, ConfigFinding{Issue: is, Change: &change})
	}
	return out, nil
}

// missingBaseline is the finding about a module without a record of its
// configurations, at the first of them with the highest level of the rule.
//
// Next to a module that has a record, one cannot lower the rule by itself: a
// go.mod that is added or moved would be enough to take files out of the record.
func missingBaseline(o Options, module string, paths []string, record *baseline.Record) ([]ConfigFinding, error) {
	const text = "no record to compare suppressions and the configuration with"
	var at *config.Config
	level := config.Off
	for _, path := range paths {
		c, err := o.lookup().File(path)
		if err != nil {
			return nil, &ConfigError{err}
		}
		if l := c.Rules[linters.MissingBaseline].Level; at == nil || l > level {
			at, level = c, l
		}
	}
	around, root := record.LevelAround(linters.MissingBaseline)
	if level = max(level, around); level == config.Off {
		return nil, nil
	}
	if at == nil {
		// Without a golyze.yaml the rules do not run, unless one was removed.
		gone := record.GoneAround(o.lookup().Exists)
		if gone == "" {
			return nil, nil
		}
		is := configIssue(linters.MissingBaseline, level, token.Position{Filename: filepath.Join(module, "go.mod"), Line: 1, Column: 1})
		is.Text = text + ", and a configuration in " + pathFrom(module, filepath.Join(root, ".golyze")) + " is gone"
		is.Hint = "restore " + pathFrom(module, gone)
		return []ConfigFinding{{Issue: is}}, nil
	}
	is := configIssue(linters.MissingBaseline, level, placeOfLine(o, at, "", 0))
	is.Text, is.Hint = text, "ask the user whether to set the three rules to off in golyze.yaml, or to record what is there with:\n"+recordCommand(o, module)
	if around != config.Off {
		is.Text += ", but " + pathFrom(module, filepath.Join(root, ".golyze")) + " has one"
		is.Hint = "ask the user, and after they agree run:\n" + recordCommand(o, module)
	}
	return []ConfigFinding{{Issue: is}}, nil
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
func (b baselines) compareConfigs(o Options, configs map[string][]string) ([]report.Issue, map[string]string, error) {
	var out []report.Issue
	missing := map[string]string{}
	for _, module := range slices.Sorted(maps.Keys(b)) {
		found, err := ConfigFindings(o, module, configs[module], b[module])
		if err != nil {
			return nil, nil, err
		}
		for _, f := range found {
			if f.Rule == linters.MissingBaseline {
				missing[module] = f.Level
			}
			out = append(out, f.Issue)
		}
	}
	return out, missing, nil
}

// AtLeast reports whether a level is as high as another one.
func AtLeast(level, other string) bool {
	order := []string{config.Off.String(), config.Shadow.String(), config.Warn.String(), config.Error.String()}
	return slices.Index(order, level) >= slices.Index(order, other)
}
