package cli

import (
	"flag"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"golang.org/x/mod/modfile"

	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/pattern"
)

var ruleTestCommand = command{
	name:    "rule test",
	usage:   "golyze rule test [rule.yaml...]",
	about:   "Run the examples in pattern rules",
	maxArgs: anyArgs,
	setup:   func(*flag.FlagSet) runFunc { return ruleTest },
}

// ruleTest runs the examples of the given rules, or of every rule visible
// from the configuration.
func ruleTest(inv invocation) int {
	args, stdout, stderr := inv.args, inv.stdout, inv.stderr
	var rs []*pattern.Rule
	// cfg is the configuration that the rules are visible from, or nil when
	// the arguments name them.
	var cfg *config.Config
	noteLeftOut := func() {}
	if len(args) > 0 {
		for _, f := range args {
			r, err := pattern.LoadFile(f)
			if err != nil {
				printError(stderr, err)
				return 2
			}
			rs = append(rs, r)
		}
	} else {
		dir, _ := os.Getwd()
		var err error
		cfg, err = loadConfig("", dir)
		if err != nil {
			printError(stderr, err)
			return 2
		}
		dirs := visibleRuleDirs(cfg, dir)
		if rs, err = pattern.Load(dirs); err != nil {
			printError(stderr, err)
			return 2
		}
		noteLeftOut = func() { noteUntestedBelow(stderr, dir, cfg, dirs) }
	}
	if len(rs) == 0 {
		fmt.Fprintln(stderr, "golyze: no rules to test")
		noteLeftOut()
		return 2
	}
	failed := 0
	tester := pattern.NewTester()
	names := newNameCheck(cfg)
	for _, r := range rs {
		wrong, doubts := names.check(r)
		errs := append(wrong, tester.Test(r)...)
		for _, err := range errs {
			fmt.Fprintln(stdout, "FAIL", printableLines(err.Error(), "  "))
		}
		if len(errs) > 0 {
			failed++
		} else {
			fmt.Fprintf(stdout, "ok   local/%s (%d invalid, %d valid)\n", printable(r.Name), len(r.Invalid), len(r.Valid))
		}
		for _, note := range doubts {
			fmt.Fprintln(stdout, "note", printableLines(note, "  "))
		}
	}
	noteLeftOut()
	if failed > 0 {
		return 1
	}
	return 0
}

// nameCheck judges the names in the conditions of rules.
type nameCheck struct {
	cfg     *config.Config
	objects *pattern.Objects
}

func newNameCheck(cfg *config.Config) nameCheck {
	modules := sync.OnceValue(func() []string {
		dir, _ := os.Getwd()
		if cfg != nil && cfg.Path != "" {
			dir = cfg.Dir
		}
		return repositoryModules(dir)
	})
	hasModule := func(element string) bool {
		return slices.ContainsFunc(modules(), func(m string) bool { return m == element || strings.HasPrefix(m, element+"/") })
	}
	return nameCheck{cfg, pattern.NewObjects(sync.OnceValue(buildPackages), hasModule)}
}

// buildPackages lists the packages outside the standard library that the
// modules of the current directory or workspace build with. It is asked for
// only when a name is of none of the standard library.
func buildPackages() map[string]bool {
	out := map[string]bool{}
	listed, _ := exec.Command("go", "list", "-e", "-deps", "-test", "-f", "{{if not .Standard}}{{.ImportPath}}{{end}}", "all").Output()
	for line := range strings.Lines(string(listed)) {
		// A test variant is written "p [q.test]".
		if p, _, _ := strings.Cut(strings.TrimSpace(line), " "); p != "" {
			out[p] = true
		}
	}
	return out
}

// repositoryModules lists the module paths of every go.mod in the repository
// of dir, or below dir outside one, and those that they require or replace:
// a replaced module can be anywhere.
func repositoryModules(dir string) []string {
	var out []string
	for _, file := range goModFiles(dir) {
		data, err := os.ReadFile(file)
		if err != nil {
			continue
		}
		out = append(out, modfile.ModulePath(data))
		// One that a newer Go wrote may not parse.
		f, err := modfile.Parse(file, data, nil)
		if err != nil {
			continue
		}
		for _, r := range f.Require {
			out = append(out, r.Mod.Path)
		}
		for _, r := range f.Replace {
			out = append(out, r.Old.Path)
		}
	}
	return out
}

// goModFiles lists those files. Git tells them without the directories that
// it ignores, which can be large.
func goModFiles(dir string) []string {
	root := dir
	for d := dir; ; d = filepath.Dir(d) {
		if _, err := os.Stat(filepath.Join(d, ".git")); err == nil {
			root = d
			break
		}
		if d == filepath.Dir(d) {
			break
		}
	}
	var out []string
	// Without fsmonitor, which the repository's configuration can make a
	// command.
	listed, err := exec.Command("git", "-C", root, "-c", "core.fsmonitor=false", "-c", "safe.bareRepository=explicit",
		"ls-files", "-z", "--cached", "--others", "--exclude-standard", "--", ":(glob)**/go.mod").Output()
	if err == nil {
		for file := range strings.SplitSeq(string(listed), "\x00") {
			if file != "" {
				out = append(out, filepath.Join(root, file))
			}
		}
		return out
	}
	_ = filepath.WalkDir(root, func(p string, e fs.DirEntry, err error) error {
		switch {
		case err != nil:
		case e.IsDir() && p != root && (strings.HasPrefix(e.Name(), ".") || e.Name() == "node_modules" || e.Name() == "vendor"):
			return fs.SkipDir
		case e.Name() == "go.mod":
			out = append(out, p)
		}
		return nil
	})
	return out
}

// check returns what is wrong with the names of r, and what is in doubt.
func (c nameCheck) check(r *pattern.Rule) (wrong []error, doubts []string) {
	judge := func(place, name string) {
		v := c.objects.Check(name)
		if v.Wrong != "" {
			wrong = append(wrong, fmt.Errorf("%s: local/%s: object %q matches nothing: %s", place, r.Name, name, v.Wrong))
		}
		if v.Doubt != "" {
			doubts = append(doubts, fmt.Sprintf("%s: local/%s: object %q may match nothing: %s", place, r.Name, name, v.Doubt))
		}
	}
	for _, n := range r.Names() {
		judge(fmt.Sprintf("%s:%d", r.File, n.Line), n.Name)
	}
	if c.cfg == nil {
		return wrong, doubts
	}
	entries := []config.Rule{c.cfg.Rules["local/"+r.Name]}
	for _, o := range c.cfg.Overrides {
		entries = append(entries, o.Rules["local/"+r.Name])
	}
	for _, e := range entries {
		for _, option := range r.ObjectOptions() {
			names, _ := r.Options[option].Convert(e.Options[option])
			list, _ := names.([]string)
			for _, name := range list {
				judge(fmt.Sprintf("%s:%d", e.Source, e.Line), name)
			}
		}
	}
	return wrong, doubts
}
