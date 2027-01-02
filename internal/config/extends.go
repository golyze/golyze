package config

import (
	"os"
	"path/filepath"
	"slices"

	"gopkg.in/yaml.v3"

	"github.com/golyze/golyze/internal/yamldoc"
)

// Extends lists the entries of `extends` in the content of a configuration file.
func Extends(data []byte) []string {
	var f struct{ Extends []string }
	if yamldoc.Unmarshal(data, &f) != nil {
		return nil
	}
	return f.Extends
}

// Chain lists the file at path and those that it extends, directly or not, also
// ones that are missing or that Load refuses. read reads each of them.
func Chain(path string, read func(string) ([]byte, error)) []string {
	out := []string{path}
	for i := 0; i < len(out); i++ {
		data, err := read(out[i])
		if err != nil {
			continue
		}
		for _, e := range Extends(data) {
			if p, ok := extended(filepath.Dir(out[i]), e); ok && !slices.Contains(out, p) {
				out = append(out, p)
			}
		}
	}
	return out
}

// LoadWithout reads a configuration as if its files, or those that they extend, had
// no longer some entries of `extends`: without has them by the path of the file. at
// tells where to read a file. The lines of the result are of no use.
func LoadWithout(path string, at func(path string) string, without map[string][]string, presets Presets) (*Config, error) {
	return load(path, source{presets: presets, readFile: func(p string) ([]byte, error) {
		data, err := os.ReadFile(at(p))
		if err != nil || len(without[p]) == 0 {
			return data, err
		}
		var doc map[string]any
		if err := yamldoc.Unmarshal(data, &doc); err != nil {
			return nil, err
		}
		doc["extends"] = slices.DeleteFunc(Extends(data), func(e string) bool { return slices.Contains(without[p], e) })
		return yaml.Marshal(doc)
	}}, nil, "")
}
