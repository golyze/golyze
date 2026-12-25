package moduleroot

import (
	"os"
	"path/filepath"
)

func stat(d string) bool {
	_, err := os.Stat(filepath.Join(d, "go.mod")) // want "A go.mod that is there does not make a module"
	return err == nil
}

func lstat(d string) bool {
	fi, err := os.Lstat(filepath.Join(d, "sub", "go.mod")) // want "A go.mod that is there does not make a module"
	return err == nil && !fi.IsDir()
}

func sum(d string) bool {
	_, err := os.Stat(filepath.Join(d, "go.sum"))
	return err == nil
}

func read(d string) ([]byte, error) { return os.ReadFile(filepath.Join(d, "go.mod")) }
