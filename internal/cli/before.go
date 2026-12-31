package cli

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"

	"github.com/golyze/golyze/internal/changed"
	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/engine"
	"github.com/golyze/golyze/internal/memory"
	"github.com/golyze/golyze/internal/pathname"
)

// lintBefore lints the state before the change in a golyze of its own,
// because linters, and the go command that they run, look at the working
// directory, and some keep what they found for the whole process. After a raised `go`
// line, it does so once more: with the later lines, as the code is judged now, and with
// its own, for the number of the findings that only the raise shows and for the packages
// that it breaks. When the change brought files into the build, it lints the code another
// time with them, for the findings in these files. With a package that does not type-check
// after a change of `builds`, it asks the code with its own tags.
func lintBefore(o engine.Options, places *changed.Places, repo *changed.Repo, ref changed.Reference, run changed.Run, moved move, now conditions, warn func(string)) (*findings, *changed.Tree, error) {
	run.Was = moved.before(run.Dir)
	if o.CacheDir != "" {
		var err error
		if run.CacheDir, err = filepath.Abs(o.CacheDir); err != nil {
			return nil, nil, err
		}
	}
	tree, err := repo.Before(ref, run)
	if err != nil {
		return nil, nil, err
	}
	once := treeRun{o: o, places: places, tree: tree, was: run.Was, warn: warn}.lint
	res, err := func() (*findings, error) {
		if err := errors.Join(now.raised.find(tree), now.into.find(tree)); err != nil {
			return nil, err
		}
		later := now.raised.later()
		oldGo, raised := treeInput{OldGo: len(later) > 0}, treeInput{RaiseGo: later}
		asIs := func(*exec.Cmd) {}
		old, err := once(asIs, oldGo)
		if err != nil {
			return nil, err
		}
		withTags := func(tags []string) (*findings, error) {
			return once(func(cmd *exec.Cmd) { tree.SetTags(cmd, tags) }, oldGo)
		}
		if len(later) == 0 && len(now.into.Files) == 0 {
			return now.into.whereTagsBreak(old, tree, withTags)
		}
		inToolchain := asIs
		// go can have taken another toolchain for the later line, whose standard
		// library has findings of its own.
		if len(later) > 0 && old.Toolchain != "" && old.Toolchain != now.raised.now.Toolchain {
			inToolchain = func(cmd *exec.Cmd) {
				cmd.Env = append(cmd.Env, "GOTOOLCHAIN="+now.raised.now.Toolchain+"+auto")
			}
		}
		res := old
		if len(later) > 0 {
			if res, err = once(inToolchain, raised); err != nil {
				return nil, err
			}
		}
		if len(now.into.Files) > 0 {
			var found *findings
			raised.Files = now.into.Key()
			if err := tree.With(now.into.IntoBuild, func() (err error) {
				found, err = once(inToolchain, raised)
				return err
			}); err != nil {
				return nil, err
			}
			res = now.into.asItWas(found, res)
		}
		res.OldGo = old
		return now.into.whereTagsBreak(res, tree, withTags)
	}()
	if err != nil {
		tree.Close()
		return nil, nil, err
	}
	return res, tree, nil
}

// treeRun lints a tree with the patterns of o, which are for a run in was.
type treeRun struct {
	o      engine.Options
	places *changed.Places
	tree   *changed.Tree
	was    string
	warn   func(string)
	// config is the file to use in place of that of --config, or empty.
	config string
}

// lint runs golyze internal-findings. set completes its command, and in says in which
// conditions it lints.
func (r treeRun) lint(set func(cmd *exec.Cmd), in treeInput) (*findings, error) {
	if !r.tree.Module() {
		return &findings{}, nil // the change made the module
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	var patterns []string
	for _, p := range r.o.Patterns {
		if p, ok := r.tree.Pattern(r.was, p); ok {
			patterns = append(patterns, p)
		}
	}
	in.Root, in.Start, in.Places = r.tree.Path(string(filepath.Separator)), r.o.Dir, *r.places
	input := findingsInput{Tree: &in, Config: cmp.Or(r.config, configPath(r.o)), CacheDir: r.tree.CacheDir, Procs: r.o.Procs, Verbose: r.o.Log != nil}
	for len(patterns) > 0 {
		cmd := r.tree.Command(exe, slices.Concat([]string{findingsCommand.name, "--"}, patterns)...)
		set(cmd)
		share, ended := memory.Lend()
		cmd.Env = append(cmd.Env, share...)
		res, err := lintIn(r.tree, input, r.o.Log, r.warn, cmd)
		ended()
		if err != nil || len(res.Unmatched) == 0 {
			return res, err
		}
		// They name packages that the change added.
		left := slices.DeleteFunc(slices.Clone(patterns), func(p string) bool { return names(res.Unmatched, p) })
		if len(left) == len(patterns) {
			return nil, fmt.Errorf("%q match no packages", res.Unmatched)
		}
		patterns = left
	}
	return &findings{}, nil
}

// placedIn returns where the files of tree, a copy of the file system's root,
// are now, which decides what applies to them. It takes that from moved alone,
// which is part of the key of a cached run. start is where the run on the
// working tree was started.
func placedIn(tree, start string, moved *changed.Places) config.Place {
	// The Go rules of this golyze are known by the paths that start leads to.
	spell := func(dir string) string { return dir }
	if real, err := filepath.EvalSymlinks(start); err == nil {
		spell = spelling(start, real)
	}
	return func(dir string, goMod bool) string {
		rel, ok := pathname.Below(tree, dir)
		if !ok {
			return dir
		}
		dir = filepath.Join(string(filepath.Separator), rel)
		if goMod {
			return spell(cmp.Or(moved.Modules[dir], dir))
		}
		return spell(cmp.Or(moved.Packages[dir], dir))
	}
}

// lintIn runs golyze internal-findings, a command of the tree.
func lintIn(tree *changed.Tree, input findingsInput, log io.Writer, warn func(string), cmd *exec.Cmd) (*findings, error) {
	res, err := readFindings(cmd, input, log, func(warning string) { warn(tree.Original(warning)) })
	if err != nil {
		return nil, errors.New(tree.Original(err.Error()))
	}
	if res.Err != "" {
		err := errors.New(tree.Original(res.Err))
		if res.Config {
			err = &engine.ConfigError{Err: err}
		}
		return nil, err
	}
	for i := range res.Issues {
		res.Issues[i].Text = tree.Original(res.Issues[i].Text)
	}
	for i := range res.Errors {
		res.Errors[i] = tree.Original(res.Errors[i])
	}
	return res, nil
}

// configPath returns the file of --config, or "" without the flag.
func configPath(o engine.Options) string {
	if o.Config == nil {
		return ""
	}
	return o.Config.Path
}
