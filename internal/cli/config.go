package cli

import (
	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/engine"
)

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
