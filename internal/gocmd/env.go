package gocmd

import (
	"cmp"
	"os"
	"path/filepath"
	"strings"
)

// EnvFile returns the file of go env -w that a go command in dir reads, or "",
// and its text.
func EnvFile(dir string) (string, []byte) {
	file := os.Getenv("GOENV")
	if config, err := os.UserConfigDir(); file == "" && err == nil {
		file = filepath.Join(config, "go", "env")
	}
	if file == "" || file == "off" {
		return "", nil
	}
	if !filepath.IsAbs(file) {
		file = filepath.Join(dir, file)
	}
	data, _ := os.ReadFile(file)
	return file, data
}

// TempParent returns the directory for temporary files of a go command in dir with env.
func TempParent(dir string, env []string) (string, error) {
	lookup := func(name string) (value string) {
		for _, kv := range env {
			if v, ok := strings.CutPrefix(kv, name+"="); ok {
				value = v
			}
		}
		return value
	}
	var set string
	_, file := EnvFile(dir)
	for line := range strings.Lines(string(file)) {
		if value, ok := strings.CutPrefix(line, "GOTMPDIR="); ok {
			set = strings.TrimRight(value, "\r\n")
		}
	}
	return filepath.Abs(cmp.Or(lookup("GOTMPDIR"), set, lookup("TMPDIR"), os.TempDir()))
}
