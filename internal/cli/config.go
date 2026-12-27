package cli

import (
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

// packageDirs are the directories of the packages that a run linted.
func packageDirs(res *engine.Result) []string {
	var dirs []string
	for _, in := range res.Packages {
		dirs = append(dirs, in...)
	}
	return dirs
}

// loadConfig is the configuration that a run applies to the files in dir.
func loadConfig(path, dir string) (*config.Config, error) {
	l, err := configs(path)
	if err != nil {
		return nil, err
	}
	return l.In(dir)
}
