package cli

import (
	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/engine"
)

// fileConfig is the configuration that a run from dir applies to a file:
// today the one it applies to every file.
func fileConfig(path, dir, _ string) (*config.Config, error) { return loadConfig(path, dir) }

func loadConfig(path, dir string) (*config.Config, error) {
	switch {
	case path != "":
		return config.Load(path, engine.Presets)
	case config.Find(dir) != "":
		return config.Load(config.Find(dir), engine.Presets)
	default:
		return config.Default(dir, engine.Presets)
	}
}
