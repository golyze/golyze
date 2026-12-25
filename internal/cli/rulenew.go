package cli

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"slices"
	"strings"
	"time"

	"github.com/golyze/golyze/internal/baseline"
	"github.com/golyze/golyze/internal/cache"
	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/engine"
	"github.com/golyze/golyze/internal/pattern"
	"github.com/golyze/golyze/internal/rulemod"
	"golang.org/x/mod/semver"
)

var ruleNewCommand = command{
	name:    "rule new",
	usage:   "golyze rule new <name>",
	about:   "Write a rule in Go to start from, with a test",
	minArgs: 1,
	maxArgs: 1,
	setup:   func(*flag.FlagSet) runFunc { return ruleNew },
}

var ruleAddCommand = command{
	name:    "rule add",
	usage:   "golyze rule add <package>[@version]",
	about:   "Add a published analyzer to the rules of the repository",
	minArgs: 1,
	maxArgs: 1,
	setup:   func(*flag.FlagSet) runFunc { return ruleAdd },
}

// ruleNamePattern is a Go identifier, as analysis.Validate asks of the name of
// an analyzer, in lower case.
var ruleNamePattern = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

// ruleNew writes a Go rule to start from, and prints what to do with it.
// golyze.yaml stays as it is.
func ruleNew(inv invocation) int {
	name := inv.args[0]
	fail := func(err error) int {
		printError(inv.stderr, err)
		return 2
	}
	if !ruleNamePattern.MatchString(name) {
		instead := strings.ReplaceAll(strings.ToLower(name), "-", "_")
		if instead != name && ruleNamePattern.MatchString(instead) {
			return fail(fmt.Errorf("%q cannot name a rule: use lower-case letters, digits and _, as in %s", name, instead))
		}
		return fail(fmt.Errorf("%q cannot name a rule: use lower-case letters, digits and _, and start with a letter", name))
	}
	defer lockRules()()
	p, err := findRulePlace()
	if err != nil {
		return fail(err)
	}
	if err := p.nameTaken(name); err != nil {
		return fail(err)
	}
	made, err := rulemod.New(p.module(), name)
	if err != nil {
		return fail(err)
	}
	if err := p.write(made.Change); err != nil {
		return fail(err)
	}
	at := func(name string) string { return printable(p.rel(filepath.Join(p.rules, filepath.FromSlash(name)))) }
	test := "go test ./..."
	if inWorkspace(p.home) {
		test = "GOWORK=off " + test // the workspace does not have the module
	}
	fmt.Fprintf(inv.stdout, "wrote %s, with a test in %s and its examples in %s\n%s", at(made.Rule), at(made.Test), at(made.Data),
		p.next("local/"+name, fmt.Sprintf("edit the rule and the examples, run `%s` in %s", test, printable(p.rel(p.rules)))))
	return 0
}

// ruleAdd adds a published analyzer to the Go rules, and prints what to do with
// it. golyze.yaml stays as it is.
func ruleAdd(inv invocation) int {
	fail := func(err error) int {
		printError(inv.stderr, err)
		return 2
	}
	defer lockRules()()
	p, err := findRulePlace()
	if err != nil {
		return fail(err)
	}
	added, err := rulemod.Add(p.module(), inv.args[0])
	if byHand := (*rulemod.ByHandError)(nil); errors.As(err, &byHand) {
		return fail(fmt.Errorf("%w\nnothing was changed; to add it by hand, %s", err, byHand.Steps))
	}
	if err != nil {
		return fail(err)
	}
	if added.Name != "" {
		if err := p.nameTaken(added.Name); err != nil {
			return fail(err)
		}
	}
	if err := p.write(added.Change); err != nil {
		return fail(err)
	}
	list := printable(p.rel(filepath.Join(p.rules, added.File)))
	fmt.Fprintf(inv.stdout, "added %s %s to %s\n", added.Expr, added.Version, list)
	if added.Name == "" {
		when := ""
		if p.cfg.Path == "" {
			when = ", once there is a golyze.yaml"
		}
		fmt.Fprintf(inv.stdout, "%s<name> is the analyzer's Name, which `golyze explain local` prints%s\n", p.next("local/<name>", ""), when)
		return 0
	}
	fmt.Fprint(inv.stdout, p.next("local/"+added.Name, ""))
	return 0
}

// lockRules makes commands that add rules at the same time take turns, as an
// agent that runs several at once needs. Without the lock, rulemod.Write still
// writes over nothing: the later command fails.
func lockRules() (unlock func()) {
	dir := cache.DefaultDir()
	if dir == "" {
		return func() {}
	}
	dir = filepath.Join(dir, "rules")
	if os.MkdirAll(dir, 0o755) != nil {
		return func() {}
	}
	f, err := cache.Lock(filepath.Join(dir, "lock"), time.Minute)
	if err != nil {
		return func() {}
	}
	return func() { _ = f.Close() }
}

// rulePlace is where a command adds a Go rule.
type rulePlace struct {
	dir   string // the working directory
	home  string // has golyze.yaml, or is dir without one
	rules string // the rule module, which need not exist
	cfg   *config.Config
	rel   func(string) string
}

func findRulePlace() (*rulePlace, error) {
	dir, err := os.Getwd()
	if err != nil {
		return nil, err
	}
	cfg, err := loadConfig("", dir)
	if err != nil {
		return nil, err
	}
	p := &rulePlace{dir: dir, home: dir, cfg: cfg, rel: relativeTo(dir)}
	if cfg.Path != "" {
		p.home = cfg.Dir
	}
	p.rules = config.RuleDir(filepath.Join(p.home, config.FileName))
	return p, nil
}

func (p *rulePlace) module() rulemod.Module {
	top, err := baseline.ModuleRoot(p.home)
	if err != nil {
		top = ""
	}
	return rulemod.Module{Dir: p.rules, Path: rulemod.NewPath(top, p.home), Tools: toolsVersion(), Shown: printable(p.rel(p.rules))}
}

// toolsVersion is the version of golang.org/x/tools in this golyze, which the
// rules are built with unless they ask for a newer one.
func toolsVersion() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return ""
	}
	i := slices.IndexFunc(info.Deps, func(m *debug.Module) bool { return m.Path == "golang.org/x/tools" })
	if i < 0 || !semver.IsValid(info.Deps[i].Version) {
		return ""
	}
	return info.Deps[i].Version
}

func (p *rulePlace) write(c *rulemod.Change) error {
	top, err := baseline.ModuleRoot(p.home)
	if err != nil {
		top = p.home
	}
	err = rulemod.Write(top, p.rules, c)
	if taken := (*rulemod.ErrTaken)(nil); errors.As(err, &taken) {
		return fmt.Errorf("%s already exists", printable(p.rel(taken.What)))
	}
	if err != nil {
		return fmt.Errorf("cannot write the rule: %w", err)
	}
	return nil
}

// inWorkspace reports whether the go command takes dir for a part of a
// workspace.
func inWorkspace(dir string) bool {
	cmd := exec.Command("go", "env", "GOWORK")
	cmd.Dir = dir
	out, err := cmd.Output()
	work := strings.TrimSpace(string(out))
	return err == nil && work != "" && work != "off"
}

// visibleRuleDirs are the rule directories that golyze rule test reads in dir.
// Without a golyze.yaml, which golyze run needs to see any, they are the one
// that golyze rule new writes to there.
func visibleRuleDirs(cfg *config.Config, dir string) []string {
	if cfg.Path != "" {
		return cfg.RuleDirs
	}
	return []string{config.RuleDir(filepath.Join(dir, config.FileName))}
}

// nameTaken returns an error when a rule that the configuration sees has the
// name. It reads the source of the Go rules, and does not run them.
func (p *rulePlace) nameTaken(name string) error {
	dirs := visibleRuleDirs(p.cfg, p.dir)
	files, err := pattern.List(dirs)
	if err != nil {
		return err
	}
	for _, f := range files {
		if filepath.Base(f) == name+".yaml" {
			return fmt.Errorf("local/%s is already a rule: %s", name, printable(p.rel(f)))
		}
	}
	var mods []string
	for _, m := range engine.GoModules(dirs) {
		if hasGoFiles(m) {
			mods = append(mods, m)
		}
	}
	names, err := rulemod.Names(mods)
	if err != nil {
		return fmt.Errorf("cannot tell whether a Go rule is named %s: %w", name, err)
	}
	if slices.Contains(names, name) {
		return fmt.Errorf("local/%s is already a Go rule", name)
	}
	return nil
}

// hasGoFiles reports whether the Go module in dir has the package that golyze
// takes rules from. One that was only initialized has no rules, and does not
// build.
func hasGoFiles(dir string) bool {
	entries, _ := os.ReadDir(dir)
	return slices.ContainsFunc(entries, func(e os.DirEntry) bool {
		return strings.HasSuffix(e.Name(), ".go") && !strings.HasSuffix(e.Name(), "_test.go")
	})
}

func isModuleRoot(dir string) bool {
	top, err := baseline.ModuleRoot(dir)
	return err == nil && top == dir
}

// next says how to try the rule, after what todo says. It goes into golyze.yaml
// at shadow, where its findings fail no run and it needs no approval.
func (p *rulePlace) next(id, todo string) string {
	then, also := "next: ", "next: "
	if todo != "" {
		then, also = "next: "+todo+", then ", "next: "+todo+"; "
	}
	switch {
	// golyze init writes golyze.yaml at the root of a module, next to the rule
	// only when that is where the rule is.
	case p.cfg.Path == "" && isModuleRoot(p.home):
		// Not indented: it goes below the one line that golyze init writes. init
		// records what is there, which is the user's decision.
		return then + "ask the user, and after they agree run `golyze init` and add to golyze.yaml:\n" +
			"rules:\n  " + id + ": shadow\n"
	case p.cfg.Path == "":
		// Without extends, the file would turn every other rule off.
		return then + "create golyze.yaml here with:\n" +
			"  extends:\n    - golyze:recommended\n  rules:\n    " + id + ": shadow\n" +
			"golyze:recommended also compares with a record, so golyze run can then report golyze/missing-baseline or golyze/weakened-config, which say what to do\n"
	case slices.Contains(p.cfg.IDs(), id) && !slices.Contains(p.cfg.Enabled(), id):
		return also + fmt.Sprintf("the configuration in %s turns %s off, so set it to shadow to try the rule\n", printable(p.rel(p.cfg.Path)), id)
	case slices.Contains(p.cfg.IDs(), id):
		return also + fmt.Sprintf("the configuration in %s already names %s\n", printable(p.rel(p.cfg.Path)), id)
	}
	return then + fmt.Sprintf("add %s: shadow under rules in %s\n", id, printable(p.rel(p.cfg.Path)))
}
