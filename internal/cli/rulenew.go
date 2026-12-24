package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/golyze/golyze/internal/baseline"
	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/engine"
	"github.com/golyze/golyze/internal/pattern"
)

var ruleNewCommand = command{
	name:    "rule new",
	usage:   "golyze rule new <name>",
	minArgs: 1,
	maxArgs: 1,
	setup:   func(*flag.FlagSet) runFunc { return ruleNew },
}

var newRuleName = regexp.MustCompile(`^[a-z0-9-]+$`)

// ruleNew writes a pattern rule to start from, and prints what to do with it.
// golyze.yaml stays as it is.
func ruleNew(inv invocation) int {
	name := inv.args[0]
	fail := func(code int, err error) int {
		printError(inv.stderr, err)
		return code
	}
	if !newRuleName.MatchString(name) {
		return fail(2, fmt.Errorf("%q cannot name a rule: use lower-case letters, digits and -", name))
	}
	dir, err := os.Getwd()
	if err != nil {
		return fail(3, err)
	}
	cfg, err := loadConfig("", dir)
	if err != nil {
		return fail(2, err)
	}
	home := dir
	if cfg.Path != "" {
		home = cfg.Dir
	}
	path := filepath.Join(config.RuleDir(filepath.Join(home, config.FileName)), name+".yaml")
	rel := relativeTo(dir)
	if err := nameTaken(name, path, visibleRuleDirs(cfg, dir), rel, inv.stderr); err != nil {
		code := 2
		if _, ok := errors.AsType[*goRulesError](err); ok {
			code = exitCodeOf(errors.Unwrap(err))
		}
		return fail(code, err)
	}
	if err := writeNewRule(home, path); errors.Is(err, errRuleExists) {
		return fail(2, fmt.Errorf("%s already exists", rel(path)))
	} else if err != nil {
		return fail(3, fmt.Errorf("cannot write %s: %w", rel(path), err))
	}
	fmt.Fprintf(inv.stdout, "wrote %s\n%s", printable(rel(path)), nextForNewRule("local/"+name, home, cfg, rel))
	return 0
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

// errRuleExists tells a rule file that is there from a file that stands where
// one of its directories goes, which the system reports the same way.
var errRuleExists = errors.New("the rule file exists")

// goRulesError is that the names of the Go rules could not be listed.
type goRulesError struct {
	name string
	err  error
}

func (e *goRulesError) Error() string {
	return fmt.Sprintf("cannot tell whether a Go rule is named %s: %v", e.name, e.err)
}

func (e *goRulesError) Unwrap() error { return e.err }

// nameTaken returns an error when a rule in dirs has the name. It builds and
// runs the Go rules there, which only the golyze built with them can name.
func nameTaken(name, path string, dirs []string, rel func(string) string, stderr io.Writer) error {
	for _, f := range pattern.Files(dirs) {
		switch {
		case filepath.Base(f) != name+".yaml":
		case f == path:
			return fmt.Errorf("%s already exists", rel(f))
		default:
			return fmt.Errorf("local/%s is already a rule: %s", name, rel(f))
		}
	}
	var mods []string
	for _, m := range engine.GoModules(dirs) {
		if hasGoFiles(m) {
			mods = append(mods, m)
		}
	}
	if len(mods) == 0 {
		return nil
	}
	names, err := goRuleNames(mods, stderr)
	if err != nil {
		return &goRulesError{name, err}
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

// writeNewRule creates the rule file at path, which is below home. It never
// writes over a file, and follows no symbolic link out of the module of home,
// or out of home without one.
func writeNewRule(home, path string) (err error) {
	top, err := baseline.ModuleRoot(home)
	if err != nil {
		top = home
	}
	name, err := filepath.Rel(top, path)
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(top)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, root.Close()) }()
	if err := root.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		return err
	}
	f, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if errors.Is(err, fs.ErrExist) {
		return errRuleExists
	}
	if err != nil {
		return err
	}
	_, err = f.Write(pattern.Template)
	if err = errors.Join(err, f.Close()); err != nil {
		err = errors.Join(err, root.Remove(name))
	}
	return err
}

func isModuleRoot(dir string) bool {
	top, err := baseline.ModuleRoot(dir)
	return err == nil && top == dir
}

// nextForNewRule says how to try the rule. It goes into golyze.yaml at shadow,
// where its findings fail no run and it needs no approval.
func nextForNewRule(id, home string, cfg *config.Config, rel func(string) string) string {
	const edit = "next: edit the pattern and the examples, run `golyze rule test`"
	switch {
	// golyze init writes golyze.yaml at the root of a module, next to the rule
	// only when that is where the rule is.
	case cfg.Path == "" && isModuleRoot(home):
		// Not indented: it goes below the one line that golyze init writes. init
		// records what is there, which is the user's decision.
		return edit + ", then ask the user, and after they agree run `golyze init` and add to golyze.yaml:\n" +
			"rules:\n  " + id + ": shadow\n" +
			"With a golangci-lint configuration, golyze init names the command to run instead: add " + id + ": shadow under the rules that it writes.\n"
	case cfg.Path == "":
		// Without extends, the file would turn every other rule off.
		return edit + ", then create golyze.yaml here with:\n" +
			"  extends:\n    - golyze:recommended\n  rules:\n    " + id + ": shadow\n" +
			"golyze:recommended also compares with a record, so golyze run can then report golyze/missing-baseline or golyze/weakened-config, which say what to do\n"
	case slices.Contains(cfg.IDs(), id) && !slices.Contains(cfg.Enabled(), id):
		return edit + fmt.Sprintf("; the configuration in %s turns %s off, so set it to shadow to try the rule\n", printable(rel(cfg.Path)), id)
	case slices.Contains(cfg.IDs(), id):
		return edit + fmt.Sprintf("; the configuration in %s already names %s\n", printable(rel(cfg.Path)), id)
	}
	return edit + fmt.Sprintf(", then add %s: shadow under rules in %s\n", id, printable(rel(cfg.Path)))
}
