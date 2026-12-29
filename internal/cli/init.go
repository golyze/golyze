package cli

import (
	"bytes"
	_ "embed"
	"errors"
	"flag"
	"fmt"
	"go/build/constraint"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/golyze/golyze/internal/baseline"
	"github.com/golyze/golyze/internal/changed"
	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/engine"
	"github.com/golyze/golyze/internal/escape"
	"github.com/golyze/golyze/internal/fix"
	"github.com/golyze/golyze/internal/linters"
	"github.com/golyze/golyze/internal/load"
	"github.com/golyze/golyze/internal/report"
)

var initCommand = command{
	name:  "init",
	usage: "golyze init [--own-config]",
	about: "Set golyze up in a module, or in those of a workspace",
	setup: func(fs *flag.FlagSet) runFunc {
		own := fs.Bool("own-config", false, "also write a .golyze.yaml where one above applies already, and drop its settings for this module")
		return func(inv invocation) int { return runInit(inv, *own) }
	},
}

// initConfig is the .golyze.yaml that golyze init writes.
const initConfig = "extends: [golyze:recommended]\n"

// initSkill is the skill that golyze init writes. It only names the command that
// prints the instructions, so that no copy of them goes stale.
//
//go:embed initskill.md
var initSkill []byte

// oldInitSkill is the one that golyze init wrote up to v0.0.7.
var oldInitSkill = bytes.ReplaceAll(initSkill, []byte(config.FileName), []byte("golyze.yaml"))

// initSkillFiles are where Claude Code and the other agents look for skills.
var initSkillFiles = []string{".claude/skills/golyze/SKILL.md", ".agents/skills/golyze/SKILL.md"}

// initAgentsLine is for agents without skills. As a list item it does not join
// the paragraph before it.
const initAgentsLine = "- After changing Go code, lint it with golyze and fix what it reports: `golyze skill get golyze` says how."

// runInit is `golyze init`. It overwrites nothing, writes nothing through a
// symbolic link, and either writes all of it or nothing. own has it write a
// .golyze.yaml also below another one.
func runInit(inv invocation, own bool) int {
	stdout, stderr := inv.stdout, inv.stderr
	fail := func(err error) int {
		printError(stderr, err)
		return 2
	}
	dir, err := os.Getwd()
	if err != nil {
		return fail(err)
	}
	// The repository's root is found by walking up, which a link would mislead.
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return fail(err)
	}
	place, ok := placeOfInit(real)
	if !ok {
		return fail(fmt.Errorf("there is no go.mod in %s or above it: run golyze init in a Go module", dir))
	}
	repo := repositoryRoot(place.top)
	rel := shownFrom(real)
	plan, err := planInit(place, repo, rel, own)
	if err != nil {
		return fail(fmt.Errorf("%w; nothing was written", err))
	}
	if plan.skillsOnly != "" {
		if err := plan.write(nil); err != nil {
			return fail(err)
		}
		plan.writeFiles(stdout, rel)
		fmt.Fprintf(stdout, "Did nothing else, because %s applies here already.\n", rel(plan.skillsOnly))
		return 0
	}
	lookup := config.NearestWith(place.config(), []byte(initConfig), engine.Presets)
	var patterns, recorded, kept []string
	for _, m := range place.modules {
		// One with a .golyze.yaml of its own is set up already.
		if lookup.Path(m) != place.config() {
			continue
		}
		record, err := baseline.Load(m)
		switch {
		case err != nil:
			return fail(fmt.Errorf("%w; nothing was written", err))
		case record.Empty():
			patterns, recorded = append(patterns, below(place.top, m)), append(recorded, m)
		default:
			of := ""
			if place.workspace {
				of = " of " + rel(m)
			}
			kept = append(kept, fmt.Sprintf("Recorded nothing%s, because there is a record in %s already.", of, rel(filepath.Join(m, ".golyze"))))
		}
	}

	// The other .golyze.yaml files of the same runs.
	var others []string
	for _, m := range place.modules {
		if path := lookup.Path(m); path != "" && path != place.config() {
			others = append(others, path)
		}
	}
	var first []firstRecord
	var unchecked []load.OtherBuild
	broken := false // the code has errors, which can keep packages from being analyzed
	var notAnalyzed []report.Unanalyzed
	if len(patterns) > 0 {
		// The new .golyze.yaml turns no Go rule on, so this golyze lints it. Those
		// of a .golyze.yaml below run as in any run.
		found, err := findWhereCode(engine.Options{Dir: place.top, Patterns: patterns, Configs: lookup, Warn: stderr}, stderr)
		if err != nil {
			return fail(fmt.Errorf("%w\nnothing was written", err))
		}
		tagged := noteLeftOut(found.Issues, found.Tags, rel, func(tags []string) string {
			return "run " + goFlagsSetting(tags) + " golyze init"
		})
		code := found.writeUnrecordable(stderr, rel)
		notAnalyzed = report.NotAnalyzed(found.Unanalyzed)
		without := 0
		for _, p := range notAnalyzed {
			if !p.TestsOnly {
				without++
			}
		}
		switch {
		case code == 0:
		case tagged:
			// The .golyze.yaml has to have the tags.
			return fail(errors.New("golyze could not check all of the code, so nothing was written; run golyze init again with the build tags named above, or fix the errors first"))
		case code != 1 || without > 0 && without >= found.Checked:
			return fail(errors.New("golyze could not check the code, so nothing was written; fix the errors and run golyze init again"))
		default:
			broken = true
		}
		if first, err = found.first(); err != nil {
			return fail(fmt.Errorf("%w; nothing was written", err))
		}
		if unchecked, err = found.unchecked(engine.Options{Dir: place.top, Patterns: patterns, Configs: lookup}, recorded); err != nil {
			return fail(fmt.Errorf("%w; nothing was written", err))
		}
		others = append(others, slices.DeleteFunc(slices.Clone(found.Configs), func(path string) bool { return path == place.config() })...)
	}
	// A tag that no constraint can name leaves nothing out, and could break the YAML.
	unusable := func(tag string) bool {
		x, err := constraint.Parse("//go:build " + tag)
		_, one := x.(*constraint.TagExpr)
		return err != nil || !one
	}
	// Later runs have to see the code that the record is of.
	if tags := slices.DeleteFunc(load.GoFlagsTags(), unusable); len(tags) > 0 {
		plan.setTags(place.config(), tags, others, rel)
	}

	if err := plan.write(first); err != nil {
		return fail(err)
	}
	plan.writeFiles(stdout, rel)
	for _, f := range first {
		fmt.Fprintf(stdout, "Recorded %s in %s, which golyze run leaves out from now on.\n", count(f.number, "finding"), rel(baseline.Path(f.module)))
	}
	for _, line := range kept {
		fmt.Fprintln(stdout, line)
	}
	foreign := 0
	for _, f := range first {
		foreign += f.foreign
	}
	if foreign > 0 {
		are := "are comments for other linters"
		if foreign == 1 {
			are = "is a comment for another linter"
		}
		fmt.Fprintf(stdout, "%d of them %s, such as //nolint, and golyze run reports each new one. If the repository keeps such a linter, list its comments in the option allow of %s: golyze explain %[3]s describes it.\n", foreign, are, linters.ForeignSuppression)
	}
	for _, note := range plan.notes {
		fmt.Fprintln(stdout, note)
	}
	if len(unchecked) > 0 {
		files, builds := describeOtherBuilds(nil, unchecked, rel)
		command := baseline.UpdateCommand
		if place.workspace {
			command += " " + targetsOfRecorded(real, recorded, unchecked)
		}
		fmt.Fprintf(stdout, "Not checked: %s.\nWhere golyze checks another build too, as CI may do, run %s there, or here with %s.\n", files, command, builds)
	}
	writeIgnored(stdout, repo, plan, rel)
	records := map[string][]string{}
	for _, f := range first {
		records[f.module] = f.update.Paths()
	}
	writeIgnoredRecord(stdout, real, records)
	writeOtherModules(stdout, place, lookup, inv.stderr)
	writeNotSetUp(stdout, place, lookup)
	writeMisnamed(stderr, lookup, place.modules, relativeTo(real))
	if !broken {
		return 0
	}
	if len(notAnalyzed) > 0 {
		fmt.Fprintf(stdout, "Not all is recorded: golyze could not analyze %s because of the errors above. %s to record what is there.\n",
			report.DescribeNotAnalyzed(notAnalyzed, relativeTo(real)), onceItCompiles(place, repo, notAnalyzed))
	}
	fmt.Fprintln(stdout, "golyze: fail: errors in the code are not recorded, and golyze run reports them until they are fixed")
	return 1
}

// onceItCompiles says which command records the packages that golyze init could not analyze.
func onceItCompiles(place initPlace, repo string, packages []report.Unanalyzed) string {
	command := baseline.UpdateCommand
	if place.workspace {
		var modules []string
		for _, p := range packages {
			if m := load.ModuleRoot(p.Dir); !slices.Contains(modules, m) {
				modules = append(modules, m)
			}
		}
		command += " " + targetsOf(place.dir, modules)
	}
	// It compares with a commit, to tell old findings from those of a change.
	if r, err := changed.Open(repo); err != nil || !r.IsRevision("HEAD") {
		return "Once the code compiles, commit it to Git and run " + command
	}
	return "Once the code compiles, run " + command
}

// initPlace is what golyze init sets up.
type initPlace struct {
	dir string // where golyze init runs
	top string // gets the .golyze.yaml
	// modules are those whose findings it records: the one of top or, with
	// workspace, those of the go.work in top.
	modules   []string
	workspace bool
}

func (p initPlace) config() string { return filepath.Join(p.top, config.FileName) }

// placeOfInit returns what golyze init sets up in dir: its module or, in none, the
// workspace that it is in.
func placeOfInit(dir string) (initPlace, bool) {
	if module, err := baseline.ModuleRoot(dir); err == nil {
		return initPlace{dir: dir, top: module, modules: []string{module}}, true
	}
	root, used := changed.Workspace(dir)
	if root == "" || !isBelow(root, dir) {
		return initPlace{}, false
	}
	// No .golyze.yaml in root applies to the others.
	in := slices.DeleteFunc(used, func(m string) bool { return !isBelow(root, m) })
	return initPlace{dir, root, in, true}, len(in) > 0
}

// findWhereCode is findUnrecorded without the patterns of modules that have no Go
// code yet, and so nothing to record.
func findWhereCode(o engine.Options, stderr io.Writer) (unrecorded, error) {
	found, err := findUnrecorded(o, stderr)
	none, ok := errors.AsType[*engine.UsageError](err)
	if !ok {
		return found, err
	}
	var lines []string
	for _, p := range none.Patterns {
		lines = append(lines, p+" matches no packages")
	}
	// With a reason after it, something is wrong with the module.
	if none.Error() != strings.Join(lines, "\n") {
		return found, err
	}
	o.Patterns = slices.DeleteFunc(slices.Clone(o.Patterns), func(p string) bool { return slices.Contains(none.Patterns, p) })
	if len(o.Patterns) == 0 {
		return unrecorded{&engine.Result{}}, nil
	}
	return findUnrecorded(o, stderr)
}

// writeIgnored names the files of golyze init, besides the record, that git leaves
// out of a commit.
func writeIgnored(w io.Writer, dir string, plan *initPlan, rel func(string) string) {
	repo, err := changed.Open(dir)
	if err != nil {
		return // not in git
	}
	var paths []string
	for _, f := range plan.files {
		paths = append(paths, f.Name)
	}
	ignored, err := repo.Ignored(paths)
	if err != nil {
		return
	}
	for _, i := range ignored {
		then := ""
		if filepath.Base(i.Path) == config.FileName {
			then = "Other machines, such as CI, run without it and without the rules that it will turn on."
		}
		line := fmt.Sprintf("git ignores %s, by the pattern %s in %s:%d.", rel(i.Path), escape.Text(i.Pattern), rel(i.Source), i.Line)
		fmt.Fprintln(w, strings.TrimSuffix(line+" "+then, " "))
	}
}

// writeOtherModules names the modules that the new .golyze.yaml applies to besides
// those of the place and that have findings to record, with what to run for it.
func writeOtherModules(w io.Writer, place initPlace, lookup *config.Lookup, stderr io.Writer) {
	root, workspace := changed.Workspace(place.top)
	var together, commands, lines []string
	for _, m := range modulesToName(place.top) {
		if lookup.Path(m) != place.config() || slices.ContainsFunc(place.modules, func(d string) bool { return sameFile(d, m) }) {
			continue
		}
		name := shownFrom(place.dir)(m)
		used := slices.ContainsFunc(workspace, func(d string) bool { return sameFile(d, m) })
		// The go command loads a module that its workspace does not use only
		// without the workspace.
		alone := ""
		if root != "" && !used {
			alone = "GOWORK=off "
		}
		found, err := findInModule(engine.Options{Dir: m, Configs: lookup, Warn: stderr}, alone != "", stderr)
		var first []firstRecord
		if err == nil {
			first, err = found.first()
		}
		if _, none := errors.AsType[*engine.UsageError](err); none {
			continue // no Go code
		}
		if err != nil || len(found.Errors) > 0 {
			lines = append(lines, fmt.Sprintf("  %s: golyze could not check it; %sgolyze run there says why", name, alone))
			continue
		}
		for _, f := range first {
			if !sameFile(f.module, m) {
				continue
			}
			lines = append(lines, fmt.Sprintf("  %s: %s", name, count(f.number, "finding")))
			if used {
				together = append(together, baseline.ShellQuote(below(place.dir, m)))
			} else {
				commands = append(commands, baseline.CommandAt(place.dir, m, alone+baseline.UpdateCommand))
			}
		}
	}
	if len(lines) == 0 {
		return
	}
	if len(together) > 0 {
		commands = append([]string{baseline.UpdateCommand + " " + strings.Join(together, " ")}, commands...)
	}
	which := "below this one"
	if place.workspace {
		which = "that go.work does not use"
	}
	fmt.Fprintf(w, "The new .golyze.yaml also applies to modules %s, of which golyze recorded nothing:\n", which)
	fmt.Fprintln(w, strings.Join(lines, "\n"))
	if len(commands) > 0 {
		fmt.Fprintf(w, "To record what is there, run:\n  %s\n", strings.Join(commands, "\n  "))
	}
}

// modulesToName returns the modules below the one in dir. A plain golyze run leaves
// out those below a directory such as _examples without a word, but CI can lint them
// on their own. Which of these belong to the repository, git tells: a directory such
// as .cache can hold whole checkouts.
func modulesToName(dir string) []string {
	modules := engine.OtherModules(dir)
	repo, err := changed.Open(dir)
	if err != nil {
		return modules // not in git
	}
	known, err := repo.ModuleDirs()
	if err != nil {
		return modules
	}
	modules = append(modules, engine.ModulesOutsidePatterns(dir, known)...)
	slices.Sort(modules)
	return modules
}

// writeNotSetUp names the modules of the workspace that no .golyze.yaml applies to,
// with what to run for it.
func writeNotSetUp(w io.Writer, place initPlace, lookup *config.Lookup) {
	root, workspace := changed.Workspace(place.top)
	var lines, commands []string
	for _, m := range workspace {
		if !load.IsModuleRoot(m) || lookup.Path(m) != "" {
			continue
		}
		lines = append(lines, "  "+shownFrom(place.dir)(m))
		// One in the root of the workspace is enough for all below it.
		at := m
		if isBelow(root, m) {
			at = root
		}
		if c := "  " + baseline.CommandAt(place.dir, at, "golyze init"); !slices.Contains(commands, c) {
			commands = append(commands, c)
		}
	}
	if len(lines) > 0 {
		fmt.Fprintf(w, "No .golyze.yaml applies to these modules of the workspace:\n%s\nTo set them up, run:\n%s\n", strings.Join(lines, "\n"), strings.Join(commands, "\n"))
	}
}

// findInModule is findUnrecorded, alone without the workspace that the module is below.
func findInModule(o engine.Options, alone bool, stderr io.Writer) (found unrecorded, err error) {
	if !alone {
		return findUnrecorded(o, stderr)
	}
	if off := withoutWorkspace(func() { found, err = findUnrecorded(o, stderr) }); off != nil {
		return unrecorded{}, off
	}
	return found, err
}

// outsideWorkspace reports whether a module is below a go.work that does not use it. The
// go command loads such a module only without the workspace.
func outsideWorkspace(module string) bool {
	root, used := changed.Workspace(module)
	return root != "" && !slices.ContainsFunc(used, func(d string) bool { return sameFile(d, module) })
}

// withoutWorkspace calls run with GOWORK=off in the environment of the process, which
// all that a lint starts reads. The caller runs nothing beside it.
func withoutWorkspace(run func()) error {
	was, set := os.LookupEnv("GOWORK")
	if err := os.Setenv("GOWORK", "off"); err != nil {
		return err
	}
	defer func() {
		if set {
			_ = os.Setenv("GOWORK", was)
		} else {
			_ = os.Unsetenv("GOWORK")
		}
	}()
	run()
	return nil
}

// repositoryRoot returns the root of the Git working tree of a module, where
// agents are usually started, or the module's root without one.
func repositoryRoot(module string) string {
	for dir := module; ; dir = filepath.Dir(dir) {
		if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
			return dir
		}
		if dir == filepath.Dir(dir) {
			return module
		}
	}
}

// initPlan is what golyze init writes besides the record.
type initPlan struct {
	repo  string     // has all files
	files []fix.File // new ones, AGENTS.md with a line more, and skills of an earlier golyze
	notes []string
	// skillsOnly is the .golyze.yaml that applies already, when golyze init has
	// nothing to do but to bring the skills up to date.
	skillsOnly string
}

func (p *initPlan) writeFiles(w io.Writer, rel func(string) string) {
	for _, f := range p.files {
		switch {
		case f.Before == nil:
			fmt.Fprintf(w, "Wrote %s.\n", rel(f.Name))
		case bytes.Equal(f.After, initSkill):
			fmt.Fprintf(w, "Updated %s, which was from an older golyze.\n", rel(f.Name))
		default:
			fmt.Fprintf(w, "Added a line to %s.\n", rel(f.Name))
		}
	}
}

// setTags has the new .golyze.yaml in path set the build tags of GOFLAGS, or says
// to do so when a run also reads others, which would need the same tags.
func (p *initPlan) setTags(path string, tags, others []string, rel func(string) string) {
	builds := defaultBuild(tags)
	from := "The build tags of GOFLAGS (" + escape.Text(strings.Join(tags, ", ")) + ")"
	if len(others) > 0 {
		p.notes = append(p.notes, fmt.Sprintf("%s are not in %s, because one run also reads %s, and all have to set the same ones. To have golyze run without GOFLAGS check the same code, add this to each:\nbuilds:\n  %s", from, rel(path), rel(others[0]), builds))
		return
	}
	for i := range p.files {
		if p.files[i].Name == path {
			p.files[i].After = []byte(initConfig + "\nbuilds:\n  " + builds + "\n")
		}
	}
	p.notes = append(p.notes, fmt.Sprintf("%s are in builds of %s, so that golyze run without GOFLAGS checks the same code.", from, rel(path)))
}

// refresh plans only the skills that an earlier golyze wrote, where the
// configuration applies already. It reports whether there are any.
func (p *initPlan) refresh(applies string, rel func(string) string) bool {
	old := &initPlan{repo: p.repo}
	// A skill that cannot be read is no reason to stop, as nothing is set up.
	if err := old.planSkills(p.repo, rel); err != nil {
		return false
	}
	old.files = slices.DeleteFunc(old.files, func(f fix.File) bool { return f.Before == nil })
	if len(old.files) == 0 {
		return false
	}
	p.files, p.skillsOnly = old.files, applies
	return true
}

// planInit checks everything that can keep golyze init from writing.
func planInit(place initPlace, repo string, rel func(string) string, own bool) (*initPlan, error) {
	p := &initPlan{repo: repo}
	cfg := place.config()
	if config.Exists(cfg) {
		if p.refresh(cfg, rel) {
			return p, nil
		}
		return nil, fmt.Errorf("%s already exists, and golyze init overwrites nothing", rel(cfg))
	}
	p.files = append(p.files, fix.File{Name: cfg, After: []byte(initConfig)})
	above, misnamed := "", ""
	for dir := place.top; ; dir = filepath.Dir(dir) {
		if path := filepath.Join(dir, config.FileName); above == "" && dir != place.top && config.Exists(path) {
			above = path
		}
		// One of the module is a mistake also with a configuration of its own.
		if found := config.MisnamedIn(dir); misnamed == "" && above == "" && len(found) > 0 && (dir == place.top || !own) {
			misnamed = found[0]
		}
		if dir == repo || dir == filepath.Dir(dir) {
			break
		}
	}
	this, the, update := "this module", "the module", baseline.UpdateCommand
	if place.workspace {
		this, the = "this workspace", "the workspace"
		for _, m := range place.modules {
			update += " " + baseline.ShellQuote(below(place.dir, m))
		}
	}
	if misnamed != "" {
		return nil, errors.New(notRead(rel(misnamed)) + ", or remove it")
	}
	if above != "" && !own {
		if p.refresh(above, rel) {
			return p, nil
		}
		return nil, fmt.Errorf("%s applies to %s already: run %s to record what is there; golyze init --own-config writes a .golyze.yaml of its own for %s, with none of those settings", rel(above), this, update, the)
	}
	if above != "" {
		p.notes = append(p.notes, fmt.Sprintf("Until now %s applied to %s. The new .golyze.yaml takes its place, and has none of its settings.", rel(above), this))
	}
	if err := p.planSkills(repo, rel); err != nil {
		return nil, err
	}
	return p, p.planAgents(filepath.Join(repo, "AGENTS.md"), rel)
}

func (p *initPlan) planSkills(repo string, rel func(string) string) error {
	// A skill to write that a link leads to, and where that is. old: it is there, as
	// an earlier golyze wrote it.
	type linked struct {
		path, link, to string
		old            bool
	}
	var left []linked
	direct := map[string]bool{}
	for _, name := range initSkillFiles {
		path := filepath.Join(repo, filepath.FromSlash(name))
		to, link, err := follow(path)
		if err != nil {
			return err
		}
		info, err := os.Stat(path)
		switch {
		case err == nil:
			data, err := readRegular(path, info)
			if err != nil {
				return err
			}
			// git can check a file out with other line endings.
			switch text := bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n")); {
			case bytes.Equal(text, initSkill):
			case bytes.Equal(text, oldInitSkill) && link != "":
				left = append(left, linked{path, link, to, true})
			case bytes.Equal(text, oldInitSkill):
				direct[to] = true
				p.files = append(p.files, fix.File{Name: path, Before: data, After: initSkill})
			default:
				return fmt.Errorf("%s exists with other content, and golyze init overwrites nothing; move it away", rel(path))
			}
		case !errors.Is(err, fs.ErrNotExist):
			return err
		case link != "":
			left = append(left, linked{path, link, to, false})
		default:
			direct[to] = true
			p.files = append(p.files, fix.File{Name: path, After: initSkill})
		}
	}
	for _, m := range left {
		// Claude Code's directory is often a link to the other, which is written.
		switch {
		case direct[m.to]:
		case m.old:
			p.notes = append(p.notes, fmt.Sprintf("Did not update %s, because %s is a symbolic link. In its description, golyze.yaml has to be %s.", rel(m.path), rel(m.link), config.FileName))
		default:
			p.notes = append(p.notes, fmt.Sprintf("Did not write %s, because %s is a symbolic link. To have the skill there, create it with what `golyze skill get golyze` starts with, and tell the agent to run that command.", rel(m.path), rel(m.link)))
		}
	}
	return nil
}

func (p *initPlan) planAgents(path string, rel func(string) string) error {
	link, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		p.files = append(p.files, fix.File{Name: path, After: []byte(initAgentsLine + "\n")})
		return nil
	}
	if err != nil {
		return err
	}
	linked := link.Mode()&fs.ModeSymlink != 0
	info, err := os.Stat(path)
	var data []byte
	if err == nil {
		data, err = readRegular(path, info)
	}
	if err != nil && !linked {
		return err
	}
	for line := range strings.SplitSeq(string(data), "\n") {
		if strings.TrimSuffix(line, "\r") == initAgentsLine {
			return nil
		}
	}
	if linked {
		p.notes = append(p.notes, fmt.Sprintf("Did not add a line to %s, because it is a symbolic link. Add this one to the file it leads to:\n%s", rel(path), initAgentsLine))
		return nil
	}
	// Opened now, so that one that cannot be written stops golyze init early.
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		return err
	}
	eol := "\n"
	if bytes.Contains(data, []byte("\r\n")) {
		eol = "\r\n"
	}
	// A last line without a newline stays one.
	suffix := initAgentsLine + eol
	if len(data) > 0 && !bytes.HasSuffix(data, []byte("\n")) {
		suffix = eol + initAgentsLine
	}
	p.files = append(p.files, fix.File{Name: path, Before: data, After: slices.Concat(data, []byte(suffix))})
	return f.Close()
}

// readRegular reads a file, and refuses a pipe or a device, which may not end.
func readRegular(path string, info fs.FileInfo) ([]byte, error) {
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", path)
	}
	return os.ReadFile(path)
}

// follow returns where path leads, also when nothing is there, and the first
// symbolic link on the way, or "".
func follow(path string) (to, link string, err error) {
	volume := filepath.VolumeName(path)
	to = volume + string(filepath.Separator)
	rest := strings.Split(filepath.ToSlash(path[len(volume):]), "/")
	for links := 0; len(rest) > 0; {
		next := filepath.Join(to, rest[0])
		rest = rest[1:]
		info, err := os.Lstat(next)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			to = next
		case err != nil:
			return "", "", err
		case info.Mode()&fs.ModeSymlink == 0:
			to = next
		default:
			if links++; links > 40 {
				return "", "", fmt.Errorf("%s: too many symbolic links", path)
			}
			if link == "" {
				link = next
			}
			target, err := os.Readlink(next)
			if err != nil {
				return "", "", err
			}
			if !filepath.IsAbs(target) {
				target = filepath.Join(to, target)
			}
			v := filepath.VolumeName(target)
			to = v + string(filepath.Separator)
			rest = append(strings.Split(filepath.ToSlash(target[len(v):]), "/"), rest...)
		}
	}
	return to, link, nil
}

// write writes the files and the record, all of it or nothing. A signal does
// not stop it halfway.
func (p *initPlan) write(first []firstRecord) error {
	defer holdSignals()()
	b := fix.Batch{Top: p.repo, Files: p.files}
	for _, record := range first {
		b.Files = append(b.Files, record.update.Files()...)
	}
	err := fix.WriteAll(b)
	if left, ok := errors.AsType[*fix.LeftError](err); ok {
		return fmt.Errorf("%w\ngolyze init could not take back what it wrote to these files; put them right by hand, and run it again:\n%s", err, strings.Join(left.Files, "\n"))
	}
	if err != nil {
		return fmt.Errorf("%w; nothing was written, so run golyze init again once this is solved", err)
	}
	for _, record := range first {
		record.update.Clean()
	}
	return nil
}
