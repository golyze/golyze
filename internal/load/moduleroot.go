package load

import (
	"os"
	"path/filepath"
)

// IsModuleRoot reports whether dir is the root of a module: whether it has a
// go.mod that is not a directory, which go does not take for one.
func IsModuleRoot(dir string) bool {
	fi, err := os.Stat(filepath.Join(dir, "go.mod")) //golyze:ignore local/module-root -- the function that the rule names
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
