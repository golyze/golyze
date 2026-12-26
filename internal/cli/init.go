package cli

import (
	"bytes"
	_ "embed"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/golyze/golyze/internal/baseline"
	"github.com/golyze/golyze/internal/changed"
	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/engine"
	"github.com/golyze/golyze/internal/escape"
	"github.com/golyze/golyze/internal/linters"
)

var initCommand = command{
	name:  "init",
	usage: "golyze init [--own-config]",
	about: "Set golyze up in a module",
	setup: func(fs *flag.FlagSet) runFunc {
		own := fs.Bool("own-config", false, "also write a golyze.yaml where one above applies already, and drop its settings for this module")
		return func(inv invocation) int { return runInit(inv, *own) }
	},
}

// initConfig is the golyze.yaml that golyze init writes.
const initConfig = "extends: [golyze:recommended]\n"

// initSkill is the skill that golyze init writes. It only names the command that
// prints the instructions, so that no copy of them goes stale.
//
//go:embed initskill.md
var initSkill []byte

// initSkillFiles are where Claude Code and the other agents look for skills.
var initSkillFiles = []string{".claude/skills/golyze/SKILL.md", ".agents/skills/golyze/SKILL.md"}

// initAgentsLine is for agents without skills. As a list item it does not join
// the paragraph before it.
const initAgentsLine = "- After changing Go code, lint it with golyze and fix what it reports: `golyze skill get golyze` says how."

// runInit is `golyze init`. It overwrites nothing, writes nothing through a
// symbolic link, and either writes all of it or nothing. own has it write a
// golyze.yaml also below another one.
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
	module, err := baseline.ModuleRoot(real)
	if err != nil {
		return fail(fmt.Errorf("there is no go.mod in %s or above it: run golyze init in a Go module", dir))
	}
	repo := repositoryRoot(module)
	rel := shownFrom(real)
	plan, err := planInit(module, repo, rel, own)
	if err != nil {
		return fail(fmt.Errorf("%w; nothing was written", err))
	}
	kept := ""
	if record, err := baseline.Load(module); err != nil {
		return fail(fmt.Errorf("%w; nothing was written", err))
	} else if !record.Empty() {
		kept = "there is a record in " + rel(filepath.Join(module, ".golyze")) + " already"
	}

	var first []firstRecord
	lookup := config.NearestWith(filepath.Join(module, config.FileName), []byte(initConfig), engine.Presets)
	if kept == "" {
		// The new golyze.yaml turns no Go rule on, so this golyze lints it. Those
		// of a golyze.yaml below run as in any run.
		o := engine.Options{Dir: module, Configs: lookup, Warn: stderr}
		found, err := findUnrecorded(o, stderr)
		var none *engine.UsageError
		switch {
		// A module without Go code yet has nothing to record.
		case errors.As(err, &none) && none.Error() == "./... matches no packages":
			found = unrecorded{&engine.Result{}}
		case err != nil:
			return fail(fmt.Errorf("%w\nnothing was written", err))
		}
		if found.writeUnrecordable(stderr, rel) != 0 {
			return fail(errors.New("golyze could not check all of the code, so nothing was written; fix the errors and run golyze init again"))
		}
		if first, err = found.first(); err != nil {
			return fail(fmt.Errorf("%w; nothing was written", err))
		}
	}

	if err := plan.write(first); err != nil {
		return fail(err)
	}
	for _, f := range plan.files {
		fmt.Fprintf(stdout, "Wrote %s.\n", rel(f.path))
	}
	if plan.agents != "" {
		fmt.Fprintf(stdout, "Added a line to %s.\n", rel(plan.agents))
	}
	for _, f := range first {
		fmt.Fprintf(stdout, "Recorded %s in %s, which golyze run leaves out from now on.\n", count(f.number, "finding"), rel(baseline.Path(f.module)))
	}
	if kept != "" {
		fmt.Fprintf(stdout, "Recorded nothing, because %s.\n", kept)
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
	writeIgnored(stdout, repo, plan, first, rel)
	writeOtherModules(stdout, module, real, lookup, inv.stderr)
	return 0
}

// writeIgnored names the files of golyze init that git leaves out of a commit.
func writeIgnored(w io.Writer, dir string, plan *initPlan, first []firstRecord, rel func(string) string) {
	repo, err := changed.Open(dir)
	if err != nil {
		return // not in git
	}
	var paths []string
	for _, f := range plan.files {
		paths = append(paths, f.path)
	}
	if plan.agents != "" {
		paths = append(paths, plan.agents)
	}
	// The first file stands for the record, unless a pattern is about one rule.
	records := map[string]string{}
	for _, f := range first {
		for _, p := range f.update.Paths() {
			paths, records[p] = append(paths, p), baseline.Path(f.module)
		}
	}
	ignored, err := repo.Ignored(paths)
	if err != nil {
		return
	}
	type reason struct {
		what, source string
		line         int
	}
	said := map[reason]bool{}
	for _, i := range ignored {
		what, then := i.Path, ""
		if record, ok := records[i.Path]; ok {
			what, then = record, "Without it, golyze run reports the recorded findings on other machines, such as in CI."
		} else if filepath.Base(i.Path) == config.FileName {
			then = "Other machines, such as CI, run without it and without the rules that it will turn on."
		}
		r := reason{what, i.Source, i.Line}
		if said[r] {
			continue
		}
		said[r] = true
		line := fmt.Sprintf("git ignores %s, by the pattern %s in %s:%d.", rel(what), escape.Text(i.Pattern), rel(i.Source), i.Line)
		fmt.Fprintln(w, strings.TrimSuffix(line+" "+then, " "))
	}
}

// writeOtherModules names the modules below module that its new golyze.yaml applies
// to and that have findings to record, with what to run in dir for it.
func writeOtherModules(w io.Writer, module, dir string, lookup *config.Lookup, stderr io.Writer) {
	workspace, _ := changed.Workspace(module)
	var together, commands, lines []string
	for _, m := range engine.OtherModules(module) {
		if lookup.Path(m) != filepath.Join(module, config.FileName) {
			continue
		}
		name := shownFrom(dir)(m)
		found, err := findUnrecorded(engine.Options{Dir: m, Configs: lookup, Warn: stderr}, stderr)
		var first []firstRecord
		if err == nil {
			first, err = found.first()
		}
		if _, none := errors.AsType[*engine.UsageError](err); none {
			continue // no Go code
		}
		if err != nil || len(found.Errors) > 0 {
			lines = append(lines, fmt.Sprintf("  %s: golyze could not check it; golyze run there says why", name))
			continue
		}
		for _, f := range first {
			if !sameFile(f.module, m) {
				continue
			}
			lines = append(lines, fmt.Sprintf("  %s: %s", name, count(f.number, "finding")))
			if slices.ContainsFunc(workspace, func(d string) bool { return sameFile(d, m) }) {
				together = append(together, baseline.ShellQuote(below(dir, m)))
			} else {
				commands = append(commands, baseline.CommandAt(dir, m, baseline.UpdateCommand))
			}
		}
	}
	if len(lines) == 0 {
		return
	}
	if len(together) > 0 {
		commands = append([]string{baseline.UpdateCommand + " " + strings.Join(together, " ")}, commands...)
	}
	fmt.Fprintln(w, "The new golyze.yaml also applies to modules below this one, of which golyze recorded nothing:")
	fmt.Fprintln(w, strings.Join(lines, "\n"))
	if len(commands) > 0 {
		fmt.Fprintf(w, "To record what is there, run:\n  %s\n", strings.Join(commands, "\n  "))
	}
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
	files []initFile // new ones
	// agents is the AGENTS.md to append suffix to, or "".
	agents         string
	before, suffix []byte
	notes          []string
}

type initFile struct {
	path string
	data []byte
}

// planInit checks everything that can keep golyze init from writing.
func planInit(module, repo string, rel func(string) string, own bool) (*initPlan, error) {
	p := &initPlan{}
	cfg := filepath.Join(module, config.FileName)
	if config.Exists(cfg) {
		return nil, fmt.Errorf("%s already exists, and golyze init overwrites nothing", rel(cfg))
	}
	p.files = append(p.files, initFile{cfg, []byte(initConfig)})
	above := ""
	for dir := module; ; dir = filepath.Dir(dir) {
		if path := filepath.Join(dir, config.FileName); above == "" && dir != module && config.Exists(path) {
			above = path
		}
		if dir == repo || dir == filepath.Dir(dir) {
			break
		}
	}
	if above != "" && !own {
		return nil, fmt.Errorf("%s applies to this module already: run %s to record what is there; golyze init --own-config writes a golyze.yaml of its own for the module, with none of those settings", rel(above), baseline.UpdateCommand)
	}
	if above != "" {
		p.notes = append(p.notes, fmt.Sprintf("Until now %s applied to this module. The new golyze.yaml takes its place, and has none of its settings.", rel(above)))
	}
	if err := p.planSkills(repo, rel); err != nil {
		return nil, err
	}
	return p, p.planAgents(filepath.Join(repo, "AGENTS.md"), rel)
}

func (p *initPlan) planSkills(repo string, rel func(string) string) error {
	// A missing skill that a link leads to, and where that is.
	type linked struct{ path, link, to string }
	var missing []linked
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
			if !bytes.Equal(bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n")), initSkill) {
				return fmt.Errorf("%s exists with other content, and golyze init overwrites nothing; move it away", rel(path))
			}
		case !errors.Is(err, fs.ErrNotExist):
			return err
		case link != "":
			missing = append(missing, linked{path, link, to})
		default:
			direct[to] = true
			p.files = append(p.files, initFile{path, initSkill})
		}
	}
	for _, m := range missing {
		// Claude Code's directory is often a link to the other, which is written.
		if !direct[m.to] {
			p.notes = append(p.notes, fmt.Sprintf("Did not write %s, because %s is a symbolic link. To have the skill there, create it with what `golyze skill get golyze` starts with, and tell the agent to run that command.", rel(m.path), rel(m.link)))
		}
	}
	return nil
}

func (p *initPlan) planAgents(path string, rel func(string) string) error {
	link, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		p.files = append(p.files, initFile{path, []byte(initAgentsLine + "\n")})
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
	p.agents, p.before, p.suffix = path, data, []byte(initAgentsLine+eol)
	if len(data) > 0 && !bytes.HasSuffix(data, []byte("\n")) {
		p.suffix = []byte(eol + initAgentsLine)
	}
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

// write writes the files and then the record, and takes all of it back when one
// of them cannot be written. An interrupt does not stop it halfway.
func (p *initPlan) write(first []firstRecord) (err error) {
	interrupts := make(chan os.Signal, 1)
	signal.Notify(interrupts, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(interrupts)

	var files, dirs []string
	size := int64(-1) // of AGENTS.md, once it is appended to
	defer func() {
		if err == nil {
			return
		}
		var left []error
		for _, f := range files {
			left = append(left, os.Remove(f))
		}
		if size >= 0 {
			left = append(left, os.Truncate(p.agents, size))
		}
		// The deepest first; one with something else in it stays.
		slices.SortFunc(dirs, func(a, b string) int { return len(b) - len(a) })
		for _, d := range dirs {
			_ = os.Remove(d)
		}
		if failed := errors.Join(left...); failed != nil {
			err = errors.Join(err, failed, errors.New("remove what golyze init wrote by hand, and run it again"))
		} else {
			err = fmt.Errorf("%w; nothing was written, so run golyze init again once this is solved", err)
		}
	}()
	missing := func(dir string) {
		for ; ; dir = filepath.Dir(dir) {
			if _, err := os.Lstat(dir); !errors.Is(err, fs.ErrNotExist) {
				return
			}
			dirs = append(dirs, dir)
		}
	}
	for _, f := range p.files {
		dir := filepath.Dir(f.path)
		// The lint took a while since the check for links.
		if _, link, err := follow(dir); err != nil || link != "" {
			return errors.Join(err, fmt.Errorf("%s became a symbolic link", link))
		}
		missing(dir)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
		if err := create(f.path, f.data); err != nil {
			return err
		}
		files = append(files, f.path)
	}
	if p.agents != "" {
		before, err := os.Lstat(p.agents)
		if err != nil {
			return err
		}
		if !before.Mode().IsRegular() {
			return fmt.Errorf("%s is no regular file any more", p.agents)
		}
		f, err := os.OpenFile(p.agents, os.O_WRONLY|os.O_APPEND, 0)
		if err != nil {
			return err
		}
		// Another golyze init, in another module, may have added the line.
		info, err := f.Stat()
		var now []byte
		if err == nil {
			now, err = os.ReadFile(p.agents)
		}
		if err != nil || !os.SameFile(before, info) || !bytes.Equal(now, p.before) {
			return errors.Join(err, f.Close(), fmt.Errorf("%s changed while golyze init ran", p.agents))
		}
		size = info.Size()
		_, err = f.Write(p.suffix)
		if err := errors.Join(err, f.Close()); err != nil {
			return err
		}
	}
	for _, record := range first {
		for _, path := range record.update.Paths() {
			missing(filepath.Dir(path))
		}
		if err := record.update.Write(); err != nil {
			return err
		}
		files = append(files, record.update.Paths()...)
	}
	return nil
}

// create writes a file that must not exist.
func create(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if errors.Is(err, fs.ErrExist) {
		return fmt.Errorf("%s was created while golyze init ran", path)
	}
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err = errors.Join(err, f.Close()); err != nil {
		return errors.Join(err, os.Remove(path))
	}
	return nil
}
