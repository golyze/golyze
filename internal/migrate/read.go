package migrate

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Find returns the golangci-lint configuration in dir. With several, it is the
// one golangci-lint takes, which looks for the extensions in this order.
func Find(dir string) (string, error) {
	for _, name := range []string{".golangci.json", ".golangci.toml", ".golangci.yaml", ".golangci.yml"} {
		p := filepath.Join(dir, name)
		if _, err := os.Stat(p); err == nil {
			return p, nil
		} else if !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
	}
	return "", errors.New("no .golangci.yml or .golangci.yaml in this directory; name the file with -config")
}

// Read reads the golangci-lint configuration at path.
func Read(path string) (*Golangci, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	const v1 = "for a version 1 file, `golangci-lint migrate --format yml` does it"
	switch strings.ToLower(filepath.Ext(path)) {
	case ".toml":
		return nil, fmt.Errorf("%s: golyze reads only YAML; rewrite it as .golangci.yml and run this again with -config .golangci.yml (%s)", path, v1)
	case ".json":
		return nil, fmt.Errorf("%s: golyze reads only YAML, and JSON is valid YAML; copy it to .golangci.yml and run this again with -config .golangci.yml (%s)", path, v1)
	}
	g, err := Parse(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return g, nil
}
