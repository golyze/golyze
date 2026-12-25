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
	usage:   "golyze rule add <package>[@version] ...",
	about:   "Add published analyzers to the rules of the repository",
	minArgs: 1,
	maxArgs: anyArgs,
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
		p.next([]string{"local/" + name}, fmt.Sprintf("edit the rule and the examples, run `%s` in %s", test, printable(p.rel(p.rules)))))
	return 0
}

// ruleAdd adds published analyzers to the Go rules, and prints what to do with
// them. golyze.yaml stays as it is.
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
	change, added, refused, err := rulemod.Add(p.module(), inv.args, p.nameTaken)
	if err != nil {
		return fail(err)
	}
	for _, r := range refused {
		err := r.Err
		if byHand := (*rulemod.ByHandError)(nil); errors.As(err, &byHand) {
			nothing := "nothing was changed"
			if len(inv.args) > 1 {
				nothing = "it was not added"
			}
			err = fmt.Errorf("%w\n%s; to add it by hand, %s", err, nothing, byHand.Steps)
		}
		if len(inv.args) > 1 {
			err = fmt.Errorf("%s: %w", r.Query, err)
		}
		printError(inv.stderr, err)
	}
	if len(added) == 0 {
		return 2
	}
	if err := p.write(change); err != nil {
		return fail(err)
	}
	list := printable(p.rel(filepath.Join(p.rules, added[0].File)))
	var ids, unnamed []string
	for _, a := range added {
		fmt.Fprintf(inv.stdout, "added %s %s to %s\n", a.Expr, a.Version, list)
		if a.Name == "" {
			unnamed = append(unnamed, a.Expr)
		} else {
			ids = append(ids, "local/"+a.Name)
		}
	}
	if len(added) == 1 && len(unnamed) == 1 {
		ids = []string{"local/<name>"}
	}
	if len(ids) > 0 {
		fmt.Fprint(inv.stdout, p.next(ids, ""))
	}
	if len(unnamed) > 0 {
		when := ""
		if p.cfg.Path == "" {
			when = ", once there is a golyze.yaml"
		}
		if len(added) == 1 {
			fmt.Fprintf(inv.stdout, "<name> is the analyzer's Name, which `golyze explain local` prints%s\n", when)
		} else {
			fmt.Fprintf(inv.stdout, "`golyze explain local` prints the names of %s%s\n", strings.Join(unnamed, ", "), when)
		}
	}
	if len(refused) > 0 {
		return 2
	}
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
	// goRules are the names of the Go rules there are, once nameTaken needed them.
	goRules []string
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
	if p.goRules == nil {
		names, err := rulemod.Names(mods)
		if err != nil {
			return fmt.Errorf("cannot tell whether a Go rule is named %s: %w", name, err)
		}
		p.goRules = append([]string{}, names...)
	}
	if slices.Contains(p.goRules, name) {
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

// next says how to try rules, after what todo says. They go into golyze.yaml
// at shadow, where their findings fail no run and they need no approval.
func (p *rulePlace) next(ids []string, todo string) string {
	lines := func(ids []string, indent string) string {
		var b strings.Builder
		for _, id := range ids {
			fmt.Fprintf(&b, "%s%s: shadow\n", indent, id)
		}
		return b.String()
	}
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
			"rules:\n" + lines(ids, "  ")
	case p.cfg.Path == "":
		// Without extends, the file would turn every other rule off.
		return then + "create golyze.yaml here with:\n" +
			"  extends:\n    - golyze:recommended\n  rules:\n" + lines(ids, "    ") +
			"golyze:recommended also compares with a record, so golyze run can then report golyze/missing-baseline or golyze/weakened-config, which say what to do\n"
	}
	where := printable(p.rel(p.cfg.Path))
	var missing []string
	var out strings.Builder
	for _, id := range ids {
		switch {
		case !slices.Contains(p.cfg.IDs(), id):
			missing = append(missing, id)
		case slices.Contains(p.cfg.Enabled(), id):
			fmt.Fprintf(&out, "%sthe configuration in %s already names %s\n", also, where, id)
		default:
			fmt.Fprintf(&out, "%sthe configuration in %s turns %s off, so set it to shadow to try the rule\n", also, where, id)
		}
	}
	switch len(missing) {
	case 0:
	case 1:
		fmt.Fprintf(&out, "%sadd %s: shadow under rules in %s\n", then, missing[0], where)
	default:
		fmt.Fprintf(&out, "%sadd under rules in %s:\n%s", then, where, lines(missing, "  "))
	}
	return out.String()
}
