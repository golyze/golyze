package config

import (
	"os"
	"slices"

	"gopkg.in/yaml.v3"
)

// Extends lists the entries of `extends` in the content of a configuration file.
func Extends(data []byte) []string {
	var f struct{ Extends []string }
	if yaml.Unmarshal(data, &f) != nil {
		return nil
	}
	return f.Extends
}

// LoadWithout reads a configuration as if its files, or those that they extend, had
// no longer some entries of `extends`: without has them by the path of the file. at
// tells where to read a file. The lines of the result are of no use.
func LoadWithout(path string, at func(path string) string, without map[string][]string, presets Presets) (*Config, error) {
	return load(path, source{presets, func(p string) ([]byte, error) {
		data, err := os.ReadFile(at(p))
		if err != nil || len(without[p]) == 0 {
			return data, err
		}
		var doc map[string]any
		if err := yaml.Unmarshal(data, &doc); err != nil {
			return nil, err
		}
		doc["extends"] = slices.DeleteFunc(Extends(data), func(e string) bool { return slices.Contains(without[p], e) })
		return yaml.Marshal(doc)
	}}, nil)
}
