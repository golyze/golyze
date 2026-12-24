package linters

import (
	"os"
	"path/filepath"
	"slices"

	glconfig "github.com/godoc-lint/godoc-lint/pkg/config"
	"github.com/godoc-lint/godoc-lint/pkg/model"
	"github.com/godoc-lint/godoc-lint/pkg/util"
)

// godoclintConfigs are godoclint's configurations, by directory. Unlike
// upstream's they leave out the rules that only another version of godoclint
// knows, for which the file in the repository can be written.
type godoclintConfigs struct {
	*glconfig.ConfigBuilder
	baseDir string
}

func newGodoclintConfigs(baseDir string, plain *glconfig.PlainConfig) model.ConfigBuilder {
	b := glconfig.NewConfigBuilder(baseDir).WithBaseDirPlainConfig(plain)
	return glconfig.NewOnceConfigBuilder(godoclintConfigs{b, baseDir})
}

func (b godoclintConfigs) GetConfig(dir string) (model.Config, error) {
	conf, err := b.ConfigBuilder.GetConfig(dir)
	if err == nil {
		return conf, nil
	}
	file := godoclintFile(b.baseDir, dir)
	if file == "" {
		return nil, err
	}
	plain, fileErr := glconfig.FromYAMLFile(file)
	if fileErr != nil {
		return nil, err
	}
	// A list that becomes empty must not become nil, which means the default.
	unknown := func(name string) bool { return !model.AllRules.Has(model.Rule(name)) }
	plain.Enable = slices.DeleteFunc(plain.Enable, unknown)
	plain.Disable = slices.DeleteFunc(plain.Disable, unknown)
	// In the directory of the file, upstream would take the file over plain.
	// Below the file itself it finds none.
	conf, plainErr := glconfig.NewConfigBuilder(file).WithBaseDirPlainConfig(plain).GetConfig(file)
	if plainErr != nil {
		return nil, err
	}
	return godoclintConfig{conf, file}, nil
}

// godoclintConfig is a configuration that upstream built for file as if that
// was the directory it applies to.
type godoclintConfig struct {
	model.Config
	file string
}

func (c godoclintConfig) GetCWD() string { return filepath.Dir(c.file) }

func (c godoclintConfig) GetConfigFilePath() string { return c.file }

func (c godoclintConfig) IsPathApplicable(path string) bool {
	if rel, err := filepath.Rel(c.GetCWD(), path); err == nil {
		path = filepath.Join(c.file, rel)
	}
	return c.Config.IsPathApplicable(path)
}

// godoclintNames are the names of godoclint's configuration file. In one
// directory, the first that exists counts.
var godoclintNames = []string{
	".godoc-lint.yaml", ".godoc-lint.yml", ".godoc-lint.json",
	".godoclint.yaml", ".godoclint.yml", ".godoclint.json",
}

// godoclintFile returns the configuration file that upstream uses for the
// packages in dir, or "" without one.
func godoclintFile(baseDir, dir string) string {
	if !util.IsPathUnderBaseDir(baseDir, dir) {
		dir = baseDir
	}
	for {
		for _, name := range godoclintNames {
			file := filepath.Join(dir, name)
			if fi, err := os.Stat(file); err == nil && !fi.IsDir() { //golyze:ignore local/linter-input -- the file that upstream reads, of which the cache sees no change yet
				return file
			}
		}
		if rel, err := filepath.Rel(baseDir, dir); err != nil || rel == "." {
			return ""
		}
		dir = filepath.Dir(dir)
	}
}
