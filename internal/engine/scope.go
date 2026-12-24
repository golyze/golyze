package engine

import (
	"cmp"
	"errors"
	"fmt"
	"go/build"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"golang.org/x/mod/modfile"
	"golang.org/x/tools/go/analysis"

	"github.com/golyze/golyze/internal/cache"
	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/driver"
	"github.com/golyze/golyze/internal/linters"
	"github.com/golyze/golyze/internal/load"
	"github.com/golyze/golyze/internal/pattern"
)

// lookup returns how a run finds the configuration of a file.
func (o Options) lookup() *config.Lookup {
	if o.Config != nil {
		return config.Every(o.Config)
	}
	return o.Configs
}

// scope is the configurations of a run and where each applies. A package has
// one for its files, which are all in its directory, and one for the go.mod
// of its module, which can be in a directory above.
type scope struct {
	*fileOptions
	lookup  *config.Lookup
	configs []*config.Config
	files   map[*load.Package]*config.Config
	goMods  map[*load.Package]*config.Config
	// elsewhere are the configurations of files that another golyze lints, with
	// the directories of its Go rules (see Golyzes).
	elsewhere map[*config.Config][]string
	// aside is what the build of files that the run leaves out depends on:
	// their configurations, and the files when their build tags are others.
	aside aside
	// retired are the rules that a root reports nothing of, as their premise
	// does not hold in its module.
	retired map[*load.Package]map[*linters.Check]bool
	// tested has, for each root that is an external test, the root it tests.
	tested map[*load.Package]*load.Package
	// premiseFiles are the go.mod files that premises were read from or looked
	// for in. Those of the run on the code before a change, and of nested
	// modules, are no files of its packages.
	premiseFiles []string
	// comparedFiles are what the configurations of moduleConfigs are read from,
	// and packages the directories of the targets. Of both, some can have no
	// root.
	comparedFiles []string
	packages      []string
	// under are the modules found under a directory.
	under map[string]map[string]*modfile.File
}

type aside struct {
	configs, files []string
	// unread: one of the configurations has a mistake, so that the files it
	// extends are not known.
	unread bool
}

// newScope finds the configurations of the roots.
func newScope(o Options, lookup *config.Lookup, roots []*load.Package) (*scope, error) {
	s := &scope{lookup: lookup, files: map[*load.Package]*config.Config{}, goMods: map[*load.Package]*config.Config{}, elsewhere: map[*config.Config][]string{}, tested: testedRoots(roots)}
	var failed []string
	errs := map[string]error{}
	in := func(path string) *config.Config {
		c, err := lookup.File(path)
		if err != nil && errs[path] == nil {
			errs[path], failed = err, append(failed, path)
		}
		return c
	}
	uses, bare := map[*config.Config]use{}, map[*config.Config]bool{}
	if c := lookup.Every(); c != nil {
		// Also without a root, so that a mistake in it never passes.
		s.configs, uses[c] = []*config.Config{c}, forFiles
		bare[c] = len(goRuleDirs(c)) == 0
	}
	for _, p := range roots {
		c := in(lookup.Path(p.Dir))
		s.files[p] = c
		if c != nil && uses[c] == forGoMod {
			uses[c] = forFiles
			dirs, here := o.linterOf(c)
			if bare[c] = len(dirs) == 0; !here {
				uses[c], s.elsewhere[c] = forOthers, dirs
			}
		}
		if p.Module != nil && p.Module.Main {
			s.goMods[p] = in(lookup.GoModPath(p.Module.Dir))
		}
		for _, c := range []*config.Config{c, s.goMods[p]} {
			if c != nil && !slices.Contains(s.configs, c) {
				s.configs = append(s.configs, c)
			}
		}
	}
	if len(failed) > 0 {
		slices.Sort(failed)
		var all []error
		for _, path := range failed {
			all = append(all, errs[path])
		}
		return nil, &ConfigError{errors.Join(all...)}
	}
	// The outer ones first, whatever the order of the roots.
	slices.SortFunc(s.configs, func(a, b *config.Config) int { return cmp.Compare(a.Path, b.Path) })
	if o.Part && len(s.elsewhere) > 0 {
		return s, nil // the run that this one is a part of checks them all
	}
	var err error
	s.fileOptions, err = configure(s.configs, func(c *config.Config) []string {
		if bare[c] {
			// It turns no Go rule on. What a run says of it must not depend on
			// whether this golyze happens to have the rules it sees.
			return nil
		}
		return GoRuleModules
	}, func(c *config.Config) use { return uses[c] })
	return s, err
}

func testedRoots(roots []*load.Package) map[*load.Package]*load.Package {
	byPath := map[string]*load.Package{}
	for _, p := range roots {
		byPath[p.PkgPath] = p
	}
	tested := map[*load.Package]*load.Package{}
	for _, p := range roots {
		if beside := byPath[p.ForTest]; beside != nil && p.PkgPath == p.ForTest+"_test" {
			tested[p] = beside
		}
	}
	return tested
}

// of returns the configuration for what p reports in a file. A file that is
// none of p's, which only a //line directive names, has that of p: a cache
// entry of p covers no other.
func (s *scope) of(file string, p *load.Package) *config.Config {
	if c := s.goMods[p]; c != nil && filepath.Base(file) == "go.mod" {
		return c
	}
	return s.files[p]
}

// runsOn reports whether a configuration turns chk on for the files of p, or
// for the go.mod of its module when chk looks at that.
func (s *scope) runsOn(chk *linters.Check, p *load.Package) bool {
	if c := s.goMods[p]; c != nil && chk.GoMod {
		return s.on(c, chk)
	}
	return s.on(s.files[p], chk)
}

// selection returns driver.Options.Select: a rule runs only on the packages
// whose configuration turns it on. Nil when all have the same rules.
func (s *scope) selection() func(*load.Package) *driver.Selection {
	if len(s.configs) < 2 {
		return nil
	}
	type pair struct{ files, goMod *config.Config }
	made := map[pair]*driver.Selection{}
	return func(p *load.Package) *driver.Selection {
		k := pair{s.files[p], s.goMods[p]}
		if made[k] == nil {
			made[k] = &driver.Selection{}
			for _, chk := range s.checks {
				if s.runsOn(chk, p) {
					made[k].Analyzers = append(made[k].Analyzers, chk.Analyzer)
				}
			}
		}
		return made[k]
	}
}

// keys returns the part of the cache keys that the configurations decide: of
// what every package of the run has, its facts, and of a root's issues. Only
// the rules with facts are in the first, so another configuration in the run
// leaves the entries of a package valid.
func (s *scope) keys(o Options) (facts cache.Key, root func(*load.Package) cache.Key) {
	h := cache.NewHasher("facts").String(BinaryID()).Int(boolInt(o.HonorForeign)).Int(boolInt(goRuleHeld(s.checks)))
	var withFacts []string
	set := map[*linters.Linter]*optionSet{}
	for _, chk := range s.checks {
		if !driver.NeedsFacts([]*analysis.Analyzer{chk.Analyzer}) {
			continue
		}
		signature, l := "", chk.Linter
		if len(s.first[l]) > 0 {
			if set[l] == nil {
				set[l] = newOptionSet(s.fileOptions, l, s.first[l])
			}
			signature = set[l].signatures[chk.Name]
		}
		withFacts = append(withFacts, chk.ID()+"\n"+signature)
	}
	// By name, since the configurations that apply decide the order.
	slices.Sort(withFacts)
	for _, w := range withFacts {
		h.String(w)
	}
	facts = h.Sum()
	configs := map[*config.Config]cache.Key{}
	for _, c := range s.configs {
		configs[c] = s.configKey(c)
	}
	return facts, func(p *load.Package) cache.Key {
		module := ""
		if s.goMods[p] != nil {
			module = p.Module.Dir
		}
		h := cache.NewHasher("root").Key(facts).Key(configs[s.files[p]]).String(s.lookup.PlaceKey(p.Dir, module))
		for _, v := range s.files[p].Views(p.Dir, module) {
			h.String("view").String(v.Dir).String(v.Files).String(v.Rel)
		}
		for _, id := range s.retiredIDs(p) {
			h.String("retired").String(id)
		}
		if c := s.goMods[p]; c != nil && c != s.files[p] {
			file := filepath.Join(p.Module.Dir, "go.mod")
			for _, chk := range s.checks {
				if chk.GoMod && s.on(c, chk) {
					r, _ := c.RuleFor(chk.ID(), file)
					h.String(chk.ID()).Int(int64(r.Level)).String(fmt.Sprint(r.Options)).Int(boolInt(c.Ignored(file)))
				}
			}
		}
		return h.Sum()
	}
}

// configKey covers what of a configuration decides the issues of a package.
func (s *scope) configKey(c *config.Config) cache.Key {
	h := cache.NewHasher("config").String(c.Path)
	for _, f := range configFiles(c) {
		b, ok := c.Unsaved[f]
		if !ok {
			b, _ = os.ReadFile(f)
		}
		h.String(f).Bytes(b)
	}
	for _, id := range slices.Sorted(maps.Keys(c.OldIDs)) {
		h.String(id).String(c.OldIDs[id])
	}
	// They decide whether a local rule ID in a comment is a mistake.
	h.Int(boolInt(s.unbuilt[c]))
	for _, name := range slices.Sorted(maps.Keys(s.local.byConfig[c])) {
		h.String(name)
	}
	return h.Sum()
}

// compare notes what the configurations to compare with the records depend on.
func (s *scope) compare(paths map[string][]string, g *load.Graph) error {
	for _, all := range paths {
		for _, path := range all {
			c, err := s.lookup.File(path)
			if err != nil {
				return &ConfigError{err}
			}
			s.comparedFiles = append(s.comparedFiles, configFiles(c)...)
		}
	}
	for _, p := range g.Packages {
		if p.Target && p.Dir != "" {
			s.packages = append(s.packages, p.Dir)
		}
	}
	return nil
}

// paths lists the golyze.yaml files that apply to a root.
func (s *scope) paths() []string {
	var out []string
	for _, c := range s.configs {
		if c.Path != "" {
			out = append(out, c.Path)
		}
	}
	return out
}

// views lists how the globs see the files of the run, where links decide it. One
// for each module is enough: a link below its directory has its own name.
func (s *scope) views() []config.View {
	type way struct{ dir, module string }
	seen := map[way]bool{}
	var out []config.View
	add := func(c *config.Config, dir, module string) {
		module = filepath.Dir(c.Current(filepath.Join(module, "go.mod")))
		for _, v := range c.Views(dir, "") {
			if w := (way{v.Dir, module}); !seen[w] {
				seen[w] = true
				out = append(out, v.To(module))
			}
		}
	}
	for p, c := range s.files {
		if goMod := s.goMods[p]; goMod != nil {
			add(c, p.Dir, p.Module.Dir)
			add(goMod, p.Module.Dir, p.Module.Dir)
		} else {
			add(c, p.Dir, p.Dir)
		}
	}
	return out
}

// configFiles lists the files that make up the configuration: golyze.yaml,
// the files it extends, and the visible rule files.
func configFiles(c *config.Config) []string {
	return append(slices.Clone(c.Files), pattern.Files(c.RuleDirs)...)
}

// absent lists the paths that hold nothing and would change a configuration
// of the run if they did.
func (s *scope) absent() []string {
	dirs, modules := map[string]bool{}, map[string]bool{}
	for _, dir := range s.packages {
		dirs[dir] = true
	}
	for p := range s.files {
		dirs[p.Dir] = true
		if s.goMods[p] != nil {
			modules[p.Module.Dir] = true
		}
	}
	out := s.lookup.Absent(slices.Collect(maps.Keys(dirs)), slices.Collect(maps.Keys(modules)))
	for _, c := range s.configs {
		for _, f := range c.Files {
			if rules := config.RuleDir(f); !slices.Contains(c.RuleDirs, rules) {
				out = append(out, rules)
			}
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// builds is what of the configurations decides how a run lists its packages.
type builds struct {
	tags  []string
	tests bool
	// by is the configuration that the tags are from, if one was asked.
	by *config.Config
}

// FirstDir returns the directory of the first target of a run in dir, whose
// configuration most likely applies to a file of the run.
func FirstDir(dir string, targets []string) string {
	if len(targets) == 0 {
		return dir
	}
	first, _, _ := strings.Cut(targets[0], "...")
	path := first
	if !filepath.IsAbs(path) {
		path = filepath.Join(dir, path)
	}
	if info, err := os.Stat(path); err == nil && !info.IsDir() {
		return filepath.Dir(path)
	}
	if build.IsLocalImport(strings.TrimSuffix(first, "/")) || filepath.IsAbs(first) {
		return filepath.Clean(path)
	}
	return dir
}

// guessBuilds returns the builds a run most likely has: those of the last
// one, or of the configuration where the first target is.
func guessBuilds(dir string, lookup *config.Lookup, t *targets, prev *manifest) builds {
	if c := lookup.Every(); c != nil {
		return builds{tags: c.Tags, tests: !c.IgnoresTests(), by: c}
	}
	if prev != nil {
		return builds{tags: prev.Tags, tests: prev.Tests}
	}
	c, err := lookup.In(FirstDir(dir, t.patterns))
	if err != nil {
		// It fails the run only if it applies to a file of it.
		return builds{tests: true}
	}
	return builds{tags: c.Tags, tests: !c.IgnoresTests()}
}

// wanted returns the builds that the configurations of the listed packages
// ask for, given those the listing was made with, or an error when they
// differ between two of them.
func (b builds) wanted(o load.Options, lookup *config.Lookup, g *load.Graph) (builds, error) {
	if lookup.Every() != nil {
		return b, nil
	}
	var configs []*config.Config
	for _, p := range g.Packages {
		if !p.Target || p.Dir == "" {
			continue
		}
		// newScope reports a configuration that cannot be read.
		if c, err := lookup.In(p.Dir); err == nil && !slices.Contains(configs, c) {
			configs = append(configs, c)
		}
	}
	slices.SortFunc(configs, func(a, c *config.Config) int { return cmp.Compare(a.Path, c.Path) })
	if !slices.ContainsFunc(configs, func(c *config.Config) bool { return sameTags(c.Tags, b.tags) }) {
		// The tags may leave out every file of the configuration that sets
		// others.
		others, _ := leftOut(o, lookup, moduleAbove(o.Dir))
		configs = append(configs, others...)
	}
	if b.by != nil {
		configs = append([]*config.Config{b.by}, configs...)
	}
	out := b
	for i, c := range configs {
		if i == 0 {
			out.by, out.tags = c, c.Tags
		} else if !sameTags(c.Tags, out.tags) {
			return b, differentBuilds(out.by, c)
		}
		out.tests = out.tests || !c.IgnoresTests()
	}
	return out, nil
}

func (b builds) same(o builds) bool { return sameTags(b.tags, o.tags) && b.tests == o.tests }

func sameTags(a, b []string) bool {
	set := func(tags []string) []string { return slices.Compact(slices.Sorted(slices.Values(tags))) }
	return slices.Equal(set(a), set(b))
}

func differentBuilds(a, b *config.Config) error {
	name := func(c *config.Config) string {
		tags := "sets no build tags"
		if len(c.Tags) > 0 {
			tags = "sets the build tags " + strings.Join(c.Tags, ",")
		}
		return fmt.Sprintf("%s %s", cmp.Or(c.Path, "the default configuration, of the files without a "+config.FileName+","), tags)
	}
	return &ConfigError{fmt.Errorf("one run cannot have different builds, but %s and %s: run golyze on the files of each separately, or give both the same tags", name(a), name(b))}
}

// patternDirs is load.PatternDirs for all package patterns, also those that name
// no directory. modules has the directories of the modules by their paths.
func patternDirs(o load.Options, modules map[string]string, fn func(dir string, entries []fs.DirEntry)) {
	var plain, others []string
	for _, p := range o.Patterns {
		from := strings.TrimSuffix(p, "/...")
		if (build.IsLocalImport(from) || filepath.IsAbs(from)) && !strings.Contains(from, "...") {
			plain = append(plain, p)
		} else {
			others = append(others, p)
		}
	}
	if len(plain) > 0 || len(others) == 0 {
		o.Patterns = plain
		load.PatternDirs(o, fn)
	}
	if len(others) == 0 || len(modules) == 0 {
		return
	}
	o.Patterns = nil
	for _, dir := range modules {
		o.Patterns = append(o.Patterns, filepath.ToSlash(dir)+"/...")
	}
	var mu sync.Mutex
	t := &Targets{o: Options{Dir: o.Dir}, real: map[string]string{}}
	load.PatternDirs(o, func(dir string, entries []fs.DirEntry) {
		mu.Lock()
		matches := slices.ContainsFunc(others, func(p string) bool { return p == "work" || t.matches(p, t.realDir(dir)) })
		mu.Unlock()
		if matches {
			fn(dir, entries)
		}
	})
}

// moduleAbove returns the directory of the module that dir is in, by its path.
func moduleAbove(dir string) map[string]string {
	for ; ; dir = filepath.Dir(dir) {
		if data, err := os.ReadFile(filepath.Join(dir, "go.mod")); err == nil {
			return map[string]string{modfile.ModulePath(data): dir}
		}
		if filepath.Dir(dir) == dir {
			return nil
		}
	}
}

// leftOut lists the configurations with other build tags than o's that have
// a Go file, in a directory the patterns match, that is part of their build,
// and what that depends on. go says nothing of a directory whose files its
// tags leave out. modules has the directories of the modules by their paths.
func leftOut(o load.Options, lookup *config.Lookup, modules map[string]string) ([]*config.Config, aside) {
	var mu sync.Mutex
	var out []*config.Config
	read, files, unread := map[string]bool{}, []string{}, false
	patternDirs(o, modules, func(dir string, entries []fs.DirEntry) {
		var names []string
		for _, e := range entries {
			if name := e.Name(); !e.IsDir() && strings.HasSuffix(name, ".go") {
				names = append(names, name)
			}
		}
		if len(names) == 0 {
			return
		}
		c, err := lookup.In(dir)
		if err == nil && sameTags(c.Tags, o.Tags) {
			mu.Lock()
			defer mu.Unlock()
			for _, f := range c.Files {
				read[f] = true
			}
			return
		}
		for _, module := range modules {
			if rel, err := filepath.Rel(module, dir); err == nil && filepath.IsLocal(rel) && load.IgnoredByGoMod(module, dir) {
				return
			}
		}
		mu.Lock()
		defer mu.Unlock()
		if path := lookup.Path(dir); path != "" {
			read[path] = true
		}
		if err != nil {
			unread = true
			return
		}
		for _, f := range c.Files {
			read[f] = true
		}
		for _, name := range names {
			files = append(files, filepath.Join(dir, name))
		}
		o := o
		o.Tags = c.Tags
		ctxt, ok := load.BuildContext(o)
		if !ok || slices.Contains(out, c) {
			return
		}
		for _, name := range names {
			if strings.HasSuffix(name, "_test.go") && c.IgnoresTests() {
				continue
			}
			if in, err := ctxt.MatchFile(dir, name); err == nil && in {
				out = append(out, c)
				return
			}
		}
	})
	slices.SortFunc(out, func(a, b *config.Config) int { return cmp.Compare(a.Path, b.Path) })
	return out, aside{slices.Sorted(maps.Keys(read)), files, unread}
}

// checkLeftOut returns an error when a configuration of files that the build
// tags of the run leave out sets other ones, and otherwise sets s.aside. seen
// lists the golyze.yaml files in the modules' directories; without it, their
// directories are read.
func (s *scope) checkLeftOut(o load.Options, seen []string, listed bool) error {
	if s.lookup.Every() != nil || len(s.configs) == 0 {
		return nil
	}
	linted := map[string]bool{}
	for _, c := range s.files {
		linted[c.Path] = true
	}
	for _, c := range s.configs {
		seen = append(seen, c.Path) // also one above the module
	}
	if listed && !slices.ContainsFunc(seen, func(path string) bool { return !linted[path] }) {
		return nil
	}
	modules := map[string]string{}
	for p := range s.files {
		if p.Module != nil && p.Module.Main {
			modules[p.Module.Path] = p.Module.Dir
		}
	}
	others, of := leftOut(o, s.lookup, modules)
	for _, c := range others {
		for _, p := range s.configs {
			if sameTags(p.Tags, o.Tags) {
				return differentBuilds(p, c)
			}
		}
	}
	s.aside = of
	return nil
}
