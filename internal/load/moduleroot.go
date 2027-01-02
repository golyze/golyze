package load

import (
	"os"
	"path/filepath"
)

// IsModuleRoot reports whether dir is the root of a module: whether it has a
// go.mod that is not a directory, which go does not take for one.
func IsModuleRoot(dir string) bool {
	fi, err := os.Stat(filepath.Join(dir, "go.mod")) //golyze:ignore local/moduleroot -- the function that the rule names
	return err == nil && !fi.IsDir()
}

// ModuleRoot returns the root of the module that dir is in, the nearest one
// from dir upwards, or "".
func ModuleRoot(dir string) string {
	for ; ; dir = filepath.Dir(dir) {
		if IsModuleRoot(dir) {
			return dir
		}
		if filepath.Dir(dir) == dir {
			return ""
		}
	}
}

// WorkFile returns the go.work that go reads in dir, or "". It finds it without go,
// which takes longer to say so than golyze takes for a run without changes.
func WorkFile(dir string) string {
	switch file := os.Getenv("GOWORK"); file { // go env -w cannot set it
	case "off":
		return ""
	case "", "auto":
		for ; ; dir = filepath.Dir(dir) {
			file := filepath.Join(dir, "go.work")
			if fi, err := os.Stat(file); err == nil && !fi.IsDir() {
				return file
			}
			if dir == filepath.Dir(dir) {
				return ""
			}
		}
	default:
		return file
	}
}
