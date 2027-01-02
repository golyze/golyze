package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"github.com/golyze/golyze/internal/baseline"
	"github.com/golyze/golyze/internal/changed"
	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/engine"
	"github.com/golyze/golyze/internal/escape"
	"github.com/golyze/golyze/internal/fix"
	"github.com/golyze/golyze/internal/load"
	"github.com/golyze/golyze/internal/pathname"
)

var initCommand = command{
	name:  "init",
	usage: "golyze init",
	about: "Write a first .golyze.yaml for a module, a workspace or the modules below",
	setup: func(*flag.FlagSet) runFunc { return runInit },
}

// initConfig is the .golyze.yaml that golyze init writes.
const initConfig = "extends: [golyze:recommended]\n"

// initSkills has an agent do the rest of the setup or, by hand, installs the skill in
// skills/golyze, which has agents run golyze.
const initSkills = `To have an agent look at the repository and propose the rest of the setup, tell it:
  Run ` + "`golyze skill get golyze-setup`" + ` and follow it to set up golyze in this repository.
Or do it by hand. To have agents lint the Go code that they edit, install the skill for those that you use:
  gh skill install golyze/golyze golyze --agent claude-code   # .claude/skills
  gh skill install golyze/golyze golyze --agent codex         # .agents/skills, which Cursor, Gemini CLI and others read too
`

// runInit is `golyze init`. It writes the .golyze.yaml and nothing else, overwrites
// nothing, and does not lint: what to do about the findings is the user's decision.
func runInit(inv invocation) int {
	fail := func(err error) int {
		printError(inv.stderr, err)
		return 2
	}
	dir, err := os.Getwd()
	if err != nil {
		return fail(err)
	}
	// The repository's root is found by walking up, which a link would mislead.
	if dir, err = filepath.EvalSymlinks(dir); err != nil {
		return fail(err)
	}
	place, err := placeOfInit(dir)
	if err != nil {
		return fail(err)
	}
	if err := place.write(); err != nil {
		code := fail(fmt.Errorf("%w; nothing was written", err))
		// The setup that the first golyze init started needs them still.
		if errors.Is(err, errInitialized) && len(place.modules) > 0 {
			place.report(inv.stdout, "")
		}
		return code
	}
	place.report(inv.stdout, "Wrote ")
	fmt.Fprint(inv.stdout, initSkills)
	return 0
}

// errInitialized is the error of write where golyze init has nothing left to write.
var errInitialized = errors.New("already exists, and golyze init overwrites nothing")

// initPlace is what golyze init sets up.
type initPlace struct {
	dir string // where golyze init runs
	top string // gets the .golyze.yaml
	// modules are those that the .golyze.yaml applies to, the one of top first.
	modules []string
	// is says what top is, for an error.
	is     string
	lookup *config.Lookup // as it is with the new file
}

func (p initPlace) config() string { return filepath.Join(p.top, config.FileName) }

// placeOfInit returns what golyze init sets up in dir: its module or, in none, the
// workspace that it is in or the modules below.
func placeOfInit(dir string) (initPlace, error) {
	p := initPlace{dir: dir, top: dir, is: "the modules below"}
	root, used := changed.Workspace(dir)
	// No .golyze.yaml in root applies to the others.
	used = slices.DeleteFunc(used, func(m string) bool { return !pathname.Within(root, m) || !load.IsModuleRoot(m) })
	module := load.ModuleRoot(dir)
	switch {
	case module != "":
		p.top, p.is = module, "this module"
	case len(used) > 0 && pathname.Within(root, dir):
		p.top, p.is = root, "this workspace"
	}
	modules := modulesBelow(p.top, slices.DeleteFunc(used, func(m string) bool { return !pathname.Within(p.top, m) }))
	if module != "" {
		modules = slices.Insert(slices.DeleteFunc(modules, func(m string) bool { return m == module }), 0, module)
	}
	if len(modules) == 0 {
		return p, noModules(dir)
	}
	p.lookup = config.NearestWith(p.config(), []byte(initConfig), engine.Presets)
	p.modules = slices.DeleteFunc(withPackages(p.top, modules), func(m string) bool { return p.lookup.Path(m) != p.config() })
	if len(p.modules) == 0 && module != "" {
		p.modules = []string{module} // the others have a .golyze.yaml of their own
	}
	return p, nil
}

// noModules says why golyze init has nothing to set up in dir.
func noModules(dir string) error {
	var mods []string
	for _, m := range engine.OtherModules(dir) {
		mods = append(mods, filepath.Join(m, "go.mod"))
	}
	if repo, err := changed.Open(dir); err == nil {
		if ignored, _ := repo.Ignored(mods); len(ignored) > 0 {
			mod := ignored[0].Path
			return fmt.Errorf("there is no go.mod in %s or above it, and Git ignores those below it, such as %s: to set one up all the same, run: %s",
				dir, relativeTo(dir)(mod), baseline.CommandAt(dir, filepath.Dir(mod), escape.NewCommand("golyze", "init")).Raw())
		}
	}
	// There can be some in a repository of its own, or in a directory such as testdata.
	return fmt.Errorf("found no go.mod in %s, above it or below it: run golyze init in a Go module, or in a directory that has some", dir)
}

// modulesBelow returns the modules below dir, those in used among them.
func modulesBelow(dir string, used []string) []string {
	modules := engine.OtherModules(dir)
	if repo, err := changed.Open(dir); err != nil {
		modules = slices.DeleteFunc(modules, func(m string) bool { return inOtherRepository(dir, m) })
	} else if files, err := repo.Named("go.mod"); err == nil {
		// Git tells which belong to the repository: directories such as node_modules
		// and .cache can hold others.
		var known []string
		for _, f := range files {
			known = append(known, filepath.Dir(f))
		}
		modules = slices.DeleteFunc(modules, func(m string) bool { return !slices.Contains(known, m) })
		modules = append(modules, engine.ModulesOutsidePatterns(dir, known)...)
	}
	modules = append(modules, used...)
	slices.Sort(modules)
	return slices.Compact(modules)
}

// withPackages returns those of the modules in which golyze run finds a package, or all
// when none has one yet. A go.mod without any can be there to keep the go command out of a
// directory, or to pin the versions of tools.
func withPackages(dir string, modules []string) []string {
	env := load.ReadGoEnv(load.Options{Dir: dir})
	has, known := map[string]bool{}, map[string]bool{}
	if repo, err := changed.Open(dir); err == nil {
		mods, _ := repo.Named("go.mod")
		files, err := repo.Named("*.go")
		for _, f := range mods {
			// Git ignores a node_modules, whose packages can have Go files.
			known[filepath.Dir(f)] = err == nil
		}
		roots, inPackages := map[string]string{}, map[string]func(string) bool{}
		for _, f := range files {
			at := filepath.Dir(f)
			m, ok := roots[at]
			if !ok {
				m = load.ModuleRoot(at)
				roots[at] = m
			}
			if has[m] || !slices.Contains(modules, m) {
				continue
			}
			if inPackages[m] == nil {
				inPackages[m] = load.InPackages(m, env)
			}
			has[m] = inPackages[m](f)
		}
	}
	with := slices.DeleteFunc(slices.Clone(modules), func(m string) bool {
		return !has[m] && (known[m] || !hasPackage(m, env))
	})
	if len(with) == 0 {
		return modules
	}
	return with
}

// hasPackage reports whether golyze run finds a package in a module.
func hasPackage(module string, env map[string]string) bool {
	inPackages, found := load.InPackages(module, env), false
	_ = filepath.WalkDir(module, func(path string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return nil // golyze run says why
		case d.IsDir() && path != module && (load.SkippedDir(d.Name()) || load.IsModuleRoot(path)):
			return fs.SkipDir
		case filepath.Ext(path) == ".go" && inPackages(path):
			found = true
			return fs.SkipAll
		}
		return nil
	})
	return found
}

// inOtherRepository reports whether a directory below dir is in a Git working tree
// that is below dir too.
func inOtherRepository(dir, name string) bool {
	root, ok := workingTree(name)
	return ok && root != dir && pathname.Within(dir, root)
}

// workingTree returns the root of the Git working tree that dir is in, if any.
func workingTree(dir string) (string, bool) {
	for ; ; dir = filepath.Dir(dir) {
		if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
			return dir, true
		}
		if dir == filepath.Dir(dir) {
			return "", false
		}
	}
}

// write writes the .golyze.yaml, unless there is one that applies already.
func (p initPlace) write() error {
	rel, cfg := shownFrom(p.dir), p.config()
	if config.Exists(cfg) {
		return fmt.Errorf("%s %w", rel(cfg), errInitialized)
	}
	repo, ok := workingTree(p.top)
	if !ok {
		repo = p.top
	}
	for dir := p.top; ; dir = filepath.Dir(dir) {
		if path := filepath.Join(dir, config.FileName); config.Exists(path) {
			in := ""
			if p.is == "the modules below" {
				in = " in each of them"
			}
			return fmt.Errorf("%s applies to %s already: run %s%s to record what is there", rel(path), p.is, baseline.UpdateCommand(), in)
		}
		if found := config.MisnamedIn(dir); len(found) > 0 {
			return errors.New(notRead(rel(found[0])) + ", or remove it")
		}
		if dir == repo || dir == filepath.Dir(dir) {
			break
		}
	}
	if len(p.modules) == 0 {
		return fmt.Errorf("each module in %s has a .golyze.yaml already", p.top)
	}
	defer holdSignals()()
	return fix.WriteAll(fix.Batch{Top: p.top, Files: []fix.File{{Name: cfg, After: []byte(initConfig)}}})
}

// mostCommands is how many commands golyze init prints for the modules, of which a
// repository can have more than a hundred.
const mostCommands = 3

// report says what the file applies to, and the commands for it. wrote comes before its
// name.
func (p initPlace) report(w io.Writer, wrote string) {
	which := ""
	if wrote != "" {
		which = ", which"
	}
	fmt.Fprintf(w, "%s%s%s applies to %s.\n", wrote, shownFrom(p.dir)(p.config()), which, p.describe())
	p.writeIgnored(w)
	commands := p.commands()
	shown := commands[:min(len(commands), mostCommands)]
	same := ""
	if left := commands[len(shown):]; len(left) > 0 {
		same = "and the same for the other " + count(len(left), "module")
		// The first line does not tell them from those that one command covers together.
		if commands[0].together {
			var names []string
			for _, c := range left {
				names = append(names, shownFrom(p.dir)(c.at))
			}
			same += ": " + list(names, "and")
		}
		same += "\n"
	}
	write := func(title string, command escape.Command) {
		fmt.Fprintf(w, "%s:\n", title)
		for _, c := range shown {
			fmt.Fprintf(w, "  %s\n", c.with(p.dir, command))
		}
		fmt.Fprint(w, same)
	}
	write("To see what the code breaks, run", escape.NewCommand("golyze", "run"))
	when := ""
	// The update compares with a commit, to tell old findings from those of a change.
	if repo, err := changed.Open(p.top); err != nil || !repo.IsRevision("HEAD") {
		when = "commit the code to Git and "
	}
	write("To record what you do not fix now, "+when+"run", baseline.UpdateCommand())
}

// describe names all modules that the file applies to: the commands are only for the
// first ones, and golyze run names fewer.
func (p initPlace) describe() string {
	here := load.ModuleRoot(p.dir)
	if len(p.modules) == 1 && p.modules[0] == here {
		return "this module"
	}
	var names []string
	for _, m := range p.modules {
		if m == here {
			names = append(names, "this one")
		} else {
			names = append(names, shownFrom(p.dir)(m))
		}
	}
	return count(len(names), "module") + ": " + list(names, "and")
}

// initCommandFor is how to run a golyze command for some modules.
type initCommandFor struct {
	at      string         // the directory to run it in, "" for the one of golyze init
	env     escape.Command // goes before it
	targets []string       // go after it
	// together says that it is for all modules of the workspace, and not for the one in at.
	together bool
}

func (c initCommandFor) with(dir string, command escape.Command) escape.Command {
	command = c.env.With(command).Paths(c.targets...)
	if c.at == "" {
		return command
	}
	return baseline.CommandAt(dir, c.at, command)
}

// commands returns how to run a golyze command for all modules of the place.
func (p initPlace) commands() []initCommandFor {
	root, used := changed.Workspace(p.dir)
	here := load.ModuleRoot(p.dir)
	inWorkspace := func(m string) bool {
		return slices.ContainsFunc(used, func(d string) bool { return pathname.Same(d, m) })
	}
	var together []string
	var out []initCommandFor
	for _, m := range p.modules {
		c := initCommandFor{at: m}
		if m == here {
			c.at = ""
		}
		switch {
		case root == "":
		case inWorkspace(m):
			together = append(together, m)
			continue
		default:
			// go loads a module that its workspace does not use only without it.
			c.env = c.env.Set("GOWORK", "off")
		}
		out = append(out, c)
	}
	if len(together) == 0 {
		return out
	}
	c := initCommandFor{together: true}
	// One command would also be about a module that nobody set up.
	others := slices.ContainsFunc(used, func(m string) bool { return load.IsModuleRoot(m) && p.lookup.Path(m) == "" })
	switch {
	case here != "" && len(together) == 1 && together[0] == here:
	case others:
		c.targets = targetsOf(p.dir, together)
	case here != "":
		c.targets = workspaceTargets(p.dir, together)
	}
	return slices.Insert(out, 0, c)
}

// writeIgnored says when git leaves the file out of a commit.
func (p initPlace) writeIgnored(w io.Writer) {
	repo, err := changed.Open(p.top)
	if err != nil {
		return // not in git
	}
	ignored, err := repo.Ignored([]string{p.config()})
	if err != nil {
		return
	}
	rel := shownFrom(p.dir)
	for _, i := range ignored {
		fmt.Fprintf(w, "git ignores %s, by the pattern %s in %s:%d. Other machines, such as CI, run without it and without the rules that it will turn on.\n", rel(i.Path), escape.Text(i.Pattern), rel(i.Source), i.Line)
	}
}
