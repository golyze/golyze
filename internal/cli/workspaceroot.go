package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/golyze/golyze/internal/baseline"
	"github.com/golyze/golyze/internal/changed"
	"github.com/golyze/golyze/internal/engine"
	"github.com/golyze/golyze/internal/escape"
	"github.com/golyze/golyze/internal/load"
	"github.com/golyze/golyze/internal/pathname"
)

// modulesWithCode returns the modules of the workspace that have a package, for a
// command in a directory that is in no module, and nothing in any other.
func modulesWithCode(dir string) []string {
	if load.ModuleRoot(dir) != "" {
		return nil
	}
	modules := workspaceModules(dir)
	if len(modules) == 0 {
		return nil
	}
	o := load.Options{Dir: dir, Tests: true}
	for _, m := range modules {
		o.Patterns = append(o.Patterns, below(dir, m))
	}
	var roots []string
	for _, d := range load.Listed(o) {
		if root := load.ModuleRoot(d); root != "" && !slices.Contains(roots, root) {
			roots = append(roots, root)
		}
	}
	return slices.DeleteFunc(modules, func(m string) bool {
		return !slices.ContainsFunc(roots, func(root string) bool { return pathname.Same(root, m) })
	})
}

// workspaceTargets returns the targets that name all modules of the workspace for a
// command in dir. modules are those that have code.
func workspaceTargets(dir string, modules []string) []string {
	if !hidesWork(dir) {
		return []string{"work"}
	}
	return targetsOf(dir, modules)
}

func targetsOf(dir string, modules []string) []string {
	var out []string
	for _, m := range modules {
		out = append(out, below(dir, m))
	}
	return out
}

// noModuleHere returns the error for golyze run ./... in a directory that is in no
// module, with the command for all modules of the workspace. It is err where there is no
// workspace, or one without code.
func noModuleHere(err error, dir string, flags []string) error {
	if len(modulesWithCode(dir)) == 0 {
		return err
	}
	return fmt.Errorf("there is no go.mod in %s or above it: for all modules of the workspace, run: %s", dir, runWith(dir, flags).Raw())
}

// runWith returns a golyze run with these flags and the build of this run.
func runWith(dir string, flags []string) escape.Command {
	return buildOfThisRun(dir).Words("golyze", "run").Words(flags...)
}

// inModulesBelow returns the error for a golyze run in a directory that is in no module
// and no workspace, with the commands for the modules that the targets are in, or for
// those below dir. go proposes to create a module in dir, which would be a second one
// beside them. It is err where there are none, and for any other error.
func inModulesBelow(err error, dir string, flags, targets []string) error {
	_, failed := errors.AsType[*load.ListError](err)
	if none, ok := errors.AsType[*engine.UsageError](err); ok && slices.Equal(none.Patterns, []string{"work"}) {
		failed, targets = true, nil
	}
	if !failed && !matchesNoneHere(err, dir) || load.ModuleRoot(dir) != "" {
		return err
	}
	if env := load.ReadGoEnv(load.Options{Dir: dir}); env["GOMOD"] != os.DevNull || env["GOWORK"] != "" && env["GOWORK"] != "off" {
		return err
	}
	const most = 3
	var modules, in, out []string // out are the targets that are in no module
	for _, t := range targets {
		start, _ := cutPattern(t)
		at := pathname.In(dir, start)
		if _, err := os.Stat(at); err != nil {
			out = append(out, t)
		} else if m := load.ModuleRoot(at); m == "" {
			out = append(out, t)
		} else {
			if pathname.Same(at, m) {
				t = start + "/..." // its root need not have a package
			}
			in = append(in, t)
			if !slices.Contains(modules, m) {
				modules = append(modules, m)
			}
		}
	}
	where, more := "", ""
	if len(modules) == 0 {
		out = nil
		modules = notIgnored(dir, engine.NearestModules(dir, 20))
		if len(modules) == 0 {
			return err
		}
		if len(modules) > most {
			modules, more = modules[:most], ", and the same in the other modules below"
		}
		slices.Sort(modules)
		where = ", only below it"
	}
	var commands []string
	for _, m := range modules {
		commands = append(commands, baseline.CommandAt(dir, m, runWith(dir, flagsFrom(dir, m, flags)).With(sameScope(dir, m, in, nil))).Raw())
	}
	if len(out) > 0 {
		more = "; in no module: " + escape.Text(strings.Join(out, ", "))
	}
	return fmt.Errorf("there is no go.mod in %s or above it%s: run: %s%s", dir, where, strings.Join(commands, "; "), more)
}

// notIgnored returns those of the modules that git does not ignore.
func notIgnored(dir string, modules []string) []string {
	repo, err := changed.Open(dir)
	if err != nil {
		return modules
	}
	ignored, err := repo.Ignored(modules)
	if err != nil {
		return modules
	}
	return slices.DeleteFunc(modules, func(m string) bool {
		return slices.ContainsFunc(ignored, func(i changed.Ignored) bool { return i.Path == m })
	})
}

// flagsFrom returns the flags of a run in dir for one in another directory, from where a
// relative path of a file is another.
func flagsFrom(dir, to string, flags []string) []string {
	out := slices.Clone(flags)
	names := []string{"config", "cpuprofile", "memprofile", "trace"}
	for i, f := range flags {
		name, value, inline := strings.Cut(strings.TrimLeft(f, "-"), "=")
		at := i
		if !inline {
			if at++; at == len(flags) {
				break
			}
			value = flags[at]
		}
		if !strings.HasPrefix(f, "-") || !slices.Contains(names, name) || value == "" || filepath.IsAbs(value) {
			continue
		}
		rel, err := filepath.Rel(to, filepath.Join(dir, value))
		if err != nil {
			continue
		}
		if out[at] = rel; inline {
			out[at] = strings.TrimSuffix(f, value) + rel
		}
	}
	return out
}

// buildOfThisRun returns what goes before a command in dir for the build of this run: the
// settings of its environment that go would not have without them.
func buildOfThisRun(dir string) escape.Command {
	// Not those that load.SettingsFor finds for the files of this build: it leaves out
	// a tag that only keeps files away, and has the system of a file without anyone
	// having set it.
	var out escape.Command
	env := os.Environ()
	now := load.ReadGoEnv(load.Options{Dir: dir})
	for _, name := range []string{"GOOS", "GOARCH", "CGO_ENABLED", "GOEXPERIMENT", "GOFLAGS", "GOWORK"} {
		if os.Getenv(name) == "" {
			continue
		}
		without := slices.DeleteFunc(slices.Clone(env), func(kv string) bool { return strings.HasPrefix(kv, name+"=") })
		if load.ReadGoEnv(load.Options{Dir: dir, Env: without})[name] != now[name] {
			out = out.Set(name, now[name])
		}
	}
	return out
}

// matchesNoneHere reports whether err only says that there is no package in dir and
// below, as of golyze run ./...
func matchesNoneHere(err error, dir string) bool {
	none, ok := errors.AsType[*engine.UsageError](err)
	return ok && len(none.Patterns) > 0 && !slices.ContainsFunc(none.Patterns, func(p string) bool {
		from, rest := splitPattern(dir, p)
		return from != filepath.Clean(dir) || rest != "/..."
	})
}

// moduleFor returns the root of the module that dir is in, for a command that is about
// one module.
func moduleFor(dir string, command ...string) (string, error) {
	root, err := moduleRootOf(dir)
	if err == nil {
		return root, nil
	}
	const most = 3
	var names []string
	for _, m := range modulesWithCode(dir) {
		names = append(names, relativeTo(dir)(m))
	}
	where := "of the workspace"
	if len(names) == 0 {
		where = "below it"
		for _, m := range notIgnored(dir, engine.NearestModules(dir, most)) {
			names = append(names, relativeTo(dir)(m))
		}
	}
	if len(names) == 0 {
		return "", err
	}
	return "", fmt.Errorf("%w: run %s in a module %s, such as %s", err, buildOfThisRun(dir).Words("golyze").Words(command...).Raw(), where, list(names[:min(most, len(names))], "or"))
}

// outsideWorkspace reports whether a module is below a go.work that does not use it. The
// go command loads such a module only without the workspace.
func outsideWorkspace(module string) bool {
	root, used := changed.Workspace(module)
	return root != "" && !slices.ContainsFunc(used, func(d string) bool { return pathname.Same(d, module) })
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
