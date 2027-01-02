package cli

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/golyze/golyze/internal/escape"
	"github.com/golyze/golyze/internal/load"
	"github.com/golyze/golyze/internal/pathname"
)

// ranWith is what decides which code a command checked, and by which rules. A command that
// it prints about the same findings needs that too: without it, it can fail, or pass since
// it checks other code.
type ranWith struct {
	dir, config string   // where golyze runs, and --config as it was given
	tags        []string // those that it built with
	// env and goflags are what the environment sets, once for all commands, as go has
	// to be asked.
	env, goflags func() escape.Command
}

func newRanWith(dir, config string, tags []string) ranWith {
	return ranWith{
		dir: dir, config: config, tags: tags,
		env:     sync.OnceValue(func() escape.Command { return setHere(dir, "GOEXPERIMENT", "GOWORK") }),
		goflags: sync.OnceValue(func() escape.Command { return setHere(dir, "GOFLAGS") }),
	}
}

// again returns a command of golyze, without its targets, that sees the same in some files
// as the run did. It is for a shell in the directory in, on any system.
func (r ranWith) again(in string, files []string, command escape.Command) escape.Command {
	env, tags := load.SettingsFor(r.tags, files)
	set := r.env().With(buildSetting(env, tags))
	if tags == nil && choosesCode(os.Getenv("GOFLAGS")) {
		set = set.With(r.goflags())
	}
	command = set.With(command)
	if r.config == "" {
		return command
	}
	return command.Flag("--config", r.configFrom(in))
}

// choosesCode reports whether flags of GOFLAGS other than -tags, which load.SettingsFor
// knows, decide which code a build has.
func choosesCode(goflags string) bool {
	return slices.ContainsFunc(load.SplitGoFlags(goflags), func(flag string) bool {
		name, _, _ := strings.Cut(strings.TrimLeft(flag, "-"), "=")
		return slices.Contains([]string{"mod", "modfile", "overlay"}, name)
	})
}

// configFrom returns the path of --config for a command in another directory.
func (r ranWith) configFrom(to string) string {
	if to == r.dir || filepath.IsAbs(r.config) {
		return r.config
	}
	at := filepath.Join(pathname.Real(r.dir), r.config)
	if rel, err := filepath.Rel(to, at); err == nil && filepath.Join(pathname.Real(to), rel) == at {
		return rel
	}
	return at
}

// setHere returns what goes before a command in dir for those of these settings in the
// environment that go would not have without them.
func setHere(dir string, names ...string) escape.Command {
	var out escape.Command
	env := os.Environ()
	now := sync.OnceValue(func() map[string]string { return load.ReadGoEnv(load.Options{Dir: dir}) })
	for _, name := range names {
		if os.Getenv(name) == "" {
			continue
		}
		without := slices.DeleteFunc(slices.Clone(env), func(kv string) bool { return strings.HasPrefix(kv, name+"=") })
		was := load.ReadGoEnv(load.Options{Dir: dir, Env: without})[name]
		if was == now()[name] || name == "GOWORK" && was == "" && now()[name] == "off" {
			continue
		}
		out = out.Set(name, now()[name])
	}
	return out
}
