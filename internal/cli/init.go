package cli

import (
	"bytes"
	_ "embed"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/golyze/golyze/internal/baseline"
	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/engine"
)

var initCommand = command{
	name:  "init",
	usage: "golyze init",
	about: "Set golyze up in a module",
	setup: func(*flag.FlagSet) runFunc { return runInit },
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
// symbolic link, and either writes all of it or nothing.
func runInit(inv invocation) int {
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
	rel := relativeTo(real)
	plan, err := planInit(module, repo, rel)
	if err != nil {
		return fail(fmt.Errorf("%w; nothing was written", err))
	}
	kept, err := keptRecord(module, repo, nil, rel)
	if err != nil {
		return fail(fmt.Errorf("%w; nothing was written", err))
	}

	var record initRecord
	if kept == "" {
		lookup := config.NearestWith(filepath.Join(module, config.FileName), []byte(initConfig), engine.Presets)
		// The new golyze.yaml turns no Go rule on, so this golyze lints it. Those
		// of a golyze.yaml below run as in any run.
		o := engine.Options{Dir: module, Configs: lookup, Warn: stderr}
		found, err := findUnrecorded(o, stderr)
		var none *engine.UsageError
		switch {
		// A module without Go code yet has its configuration to record, so that
		// the first code is compared with it.
		case errors.As(err, &none) && none.Error() == "./... matches no packages":
			found = unrecorded{&engine.Result{ModuleDirs: []string{module}, ModuleConfigs: map[string][]string{module: {filepath.Join(module, config.FileName)}}}}
		case err != nil:
			return fail(fmt.Errorf("%w\nnothing was written", err))
		}
		if found.writeUnrecordable(stderr, rel) != 0 {
			return fail(errors.New("golyze could not check all of the code, so nothing was written; fix the errors and run golyze init again"))
		}
		if kept, err = keptRecord(module, repo, found.Packages[module], rel); err != nil {
			return fail(fmt.Errorf("%w; nothing was written", err))
		}
		if kept == "" {
			if record, kept, err = toRecord(found, o, module, rel); err != nil {
				return fail(fmt.Errorf("%w; nothing was written", err))
			}
		}
	}

	recorded, err := plan.write(record)
	if err != nil {
		return fail(err)
	}
	for _, f := range plan.files {
		fmt.Fprintf(stdout, "Wrote %s.\n", rel(f.path))
	}
	if plan.agents != "" {
		fmt.Fprintf(stdout, "Added a line to %s.\n", rel(plan.agents))
	}
	for _, f := range recorded {
		fmt.Fprintf(stdout, "Recorded %s in %s, which golyze run leaves out from now on.\n", f, rel(f.path))
	}
	if kept != "" {
		fmt.Fprintf(stdout, "Recorded nothing, because %s. golyze run reports what nobody approved: ask the user before you record it.\n", kept)
	}
	for _, note := range plan.notes {
		fmt.Fprintln(stdout, note)
	}
	return 0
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

// keptRecord says why golyze init must not record in a module: a record says
// something about it already, and only a person accepts what that one does not.
// Recording there would accept a new module below a record, or a golyze.yaml
// written anew beside one. dirs are those of the module's packages.
func keptRecord(module, repo string, dirs []string, rel func(string) string) (string, error) {
	record, err := baseline.Load(module)
	if err == nil {
		err = errors.Join(baseline.InPlace(module), record.LookAround(dirs))
	}
	switch {
	case err != nil:
		return "", err
	case !record.Empty():
		return "there is a record in " + rel(filepath.Join(module, ".golyze")) + " already", nil
	case len(record.Around) > 0:
		return fmt.Sprintf("the record of %s covers this module", rel(filepath.Join(record.Around[0].Dir(), ".golyze"))), nil
	}
	// LookAround passes over a record without the summary of a configuration, such
	// as violations alone, and stops below the file system's root.
	var others []string
	within := func(dir, root string) bool {
		at, err := filepath.Rel(root, dir)
		return err == nil && filepath.IsLocal(at)
	}
	for dir := module; dir != repo && dir != filepath.Dir(dir); {
		dir = filepath.Dir(dir)
		others = append(others, dir)
	}
	for _, dir := range dirs {
		for ; dir != module && within(dir, module); dir = filepath.Dir(dir) {
			others = append(others, dir)
		}
	}
	for _, dir := range others {
		other, err := baseline.Load(dir)
		if err != nil {
			return "", err
		}
		if !other.Empty() {
			return "there is a record in " + rel(filepath.Join(dir, ".golyze")), nil
		}
	}
	return "", nil
}

// initRecord is what golyze baseline record would write, by the directory of
// each record.
type initRecord struct {
	above   map[string]baseline.Counts
	configs map[string]acceptedConfigs
	rules   map[string]acceptedRules
}

func (r initRecord) dirs() []string {
	var out []string
	for dir := range r.above {
		out = append(out, dir)
	}
	for dir := range r.configs {
		out = append(out, dir)
	}
	for dir := range r.rules {
		out = append(out, dir)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// toRecord returns all that the run found: violations, suppressions,
// configurations and rules. Rules that are not the module's own are a reason to
// record nothing: a record that does not cover this module can cover them.
func toRecord(found unrecorded, o engine.Options, module string, rel func(string) string) (initRecord, string, error) {
	var r initRecord
	var err error
	if r.above, err = found.above(func(string, bool) bool { return true }); err != nil {
		return r, "", err
	}
	if r.configs, err = found.configsToRecord(o); err != nil {
		return r, "", err
	}
	if r.rules, err = found.rulesToRecord(o); err != nil {
		return r, "", err
	}
	for _, dir := range r.dirs() {
		if dir == module {
			continue
		}
		// Through a link, or in another module, golyze init would write a record
		// elsewhere, in a record that another module goes by.
		real, err := filepath.EvalSymlinks(dir)
		if err != nil {
			return r, "", err
		}
		owner, err := baseline.ModuleRoot(real)
		if err != nil || real != dir || owner != module {
			return initRecord{}, "the rules in " + rel(filepath.Join(dir, ".golyze")) + " are not this module's own", nil
		}
		other, err := baseline.Load(dir)
		if err != nil {
			return r, "", err
		}
		if !other.Empty() {
			return initRecord{}, fmt.Sprintf("there is a record in %s already", filepath.Join(dir, ".golyze")), nil
		}
	}
	return r, "", nil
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
func planInit(module, repo string, rel func(string) string) (*initPlan, error) {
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
	if above != "" {
		p.notes = append(p.notes, fmt.Sprintf("Until now %s applied to this module. The new golyze.yaml takes its place, and has none of its settings.", rel(above)))
	}
	p.planModules(module, rel)
	if err := p.planSkills(repo, rel); err != nil {
		return nil, err
	}
	return p, p.planAgents(filepath.Join(repo, "AGENTS.md"), rel)
}

// planModules names the modules below that golyze run will report: the run that
// lints this module does not reach them.
func (p *initPlan) planModules(module string, rel func(string) string) {
	var unrecorded []string
	// OtherModules stops at the first module on each way down.
	for queue := []string{module}; len(queue) > 0; queue = queue[1:] {
		for _, dir := range engine.OtherModules(queue[0], nil, queue[:1]) {
			queue = append(queue, dir)
			// golyze run there says what is wrong with a record that cannot be read.
			if record, err := baseline.Load(dir); err == nil && len(record.Summarized()) == 0 {
				unrecorded = append(unrecorded, printable(rel(dir)))
			}
		}
	}
	if len(unrecorded) == 0 {
		return
	}
	slices.Sort(unrecorded)
	p.notes = append(p.notes, fmt.Sprintf("golyze run reports golyze/missing-baseline when it lints a module below this one that has no record of its own: %s. Its next: line says what to do there.", strings.Join(unrecorded, ", ")))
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
func (p *initPlan) write(record initRecord) (recorded []recordedIn, err error) {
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
			return nil, errors.Join(err, fmt.Errorf("%s became a symbolic link", link))
		}
		missing(dir)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, err
		}
		if err := create(f.path, f.data); err != nil {
			return nil, err
		}
		files = append(files, f.path)
	}
	if p.agents != "" {
		before, err := os.Lstat(p.agents)
		if err != nil {
			return nil, err
		}
		if !before.Mode().IsRegular() {
			return nil, fmt.Errorf("%s is no regular file any more", p.agents)
		}
		f, err := os.OpenFile(p.agents, os.O_WRONLY|os.O_APPEND, 0)
		if err != nil {
			return nil, err
		}
		// Another golyze init, in another module, may have added the line.
		info, err := f.Stat()
		var now []byte
		if err == nil {
			now, err = os.ReadFile(p.agents)
		}
		if err != nil || !os.SameFile(before, info) || !bytes.Equal(now, p.before) {
			return nil, errors.Join(err, f.Close(), fmt.Errorf("%s changed while golyze init ran", p.agents))
		}
		size = info.Size()
		_, err = f.Write(p.suffix)
		if err := errors.Join(err, f.Close()); err != nil {
			return nil, err
		}
	}
	for _, dir := range record.dirs() {
		missing(filepath.Join(dir, ".golyze", "approvals"))
	}
	recorded, err = approve(record.above, record.configs, record.rules)
	for _, f := range recorded {
		files = append(files, f.path)
	}
	return recorded, err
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
