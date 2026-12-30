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
		return !slices.ContainsFunc(roots, func(root string) bool { return sameFile(root, m) })
	})
}

// workspaceTargets returns the targets that name all modules of the workspace for a
// command in dir. modules are those that have code.
func workspaceTargets(dir string, modules []string) string {
	if !hidesWork(dir) {
		return "work"
	}
	return targetsOf(dir, modules)
}

func targetsOf(dir string, modules []string) string {
	var out []string
	for _, m := range modules {
		out = append(out, shellArg(below(dir, m)))
	}
	return strings.Join(out, " ")
}

// plainFlag matches a flag or its value that a shell takes as it is.
var plainFlag = escape.PlainWord

// noModuleHere returns the error for golyze run ./... in a directory that is in no
// module, with the command for all modules of the workspace. It is err where there is no
// workspace, or one without code.
func noModuleHere(err error, dir string, flags []string) error {
	if len(modulesWithCode(dir)) == 0 {
		return err
	}
	line := buildOfThisRun(dir) + "golyze run"
	for _, f := range flags {
		if !plainFlag.MatchString(f) {
			f = baseline.ShellQuote(f)
		}
		line += " " + f
	}
	return fmt.Errorf("there is no go.mod in %s or above it: for all modules of the workspace, run: %s", dir, line)
}

// buildOfThisRun returns what goes before a command in dir for the build of this run: the
// settings of its environment that go would not have without them, or "".
func buildOfThisRun(dir string) string {
	// Not those that load.SettingsFor finds for the files of this build: it leaves out
	// a tag that only keeps files away, and has the system of a file without anyone
	// having set it.
	var out string
	env := os.Environ()
	now := load.ReadGoEnv(load.Options{Dir: dir})
	for _, name := range []string{"GOOS", "GOARCH", "CGO_ENABLED", "GOEXPERIMENT", "GOFLAGS", "GOWORK"} {
		if os.Getenv(name) == "" {
			continue
		}
		without := slices.DeleteFunc(slices.Clone(env), func(kv string) bool { return strings.HasPrefix(kv, name+"=") })
		if load.ReadGoEnv(load.Options{Dir: dir, Env: without})[name] != now[name] {
			out += envSetting(name, now[name]) + " "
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
func moduleFor(dir, command string) (string, error) {
	root, err := moduleRootOf(dir)
	if err == nil {
		return root, nil
	}
	const most = 3
	var names []string
	for _, m := range modulesWithCode(dir) {
		names = append(names, relativeTo(dir)(m))
	}
	if len(names) == 0 {
		return "", err
	}
	return "", fmt.Errorf("%w: run %sgolyze %s in a module of the workspace, such as %s", err, buildOfThisRun(dir), command, list(names[:min(most, len(names))], "or"))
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
