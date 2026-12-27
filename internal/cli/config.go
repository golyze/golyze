package cli

import (
	"path/filepath"

	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/engine"
)

// configs is how golyze run finds the configuration of each file: path, the
// value of --config, for every file, or else the nearest .golyze.yaml.
func configs(path string) (*config.Lookup, error) {
	if path == "" {
		return config.Nearest(engine.Presets), nil
	}
	c, err := config.Load(path, engine.Presets)
	if err != nil {
		return nil, err
	}
	return config.Every(c), nil
}

// fileConfig is the configuration that a run applies to a file.
func fileConfig(path, file string) (*config.Config, error) {
	return loadConfig(path, filepath.Dir(file))
}

// loadConfig is the configuration that a run applies to the files in dir.
func loadConfig(path, dir string) (*config.Config, error) {
	l, err := configs(path)
	if err != nil {
		return nil, err
	}
	return l.In(dir)
}
