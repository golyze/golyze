package globdir

import (
	"go/build"
	"io/fs"
	"os"
	"path/filepath"
)

const include = "/usr/include"

var local = "/usr/local/include"

type config struct{ dir string }

func globQuote(s string) string { return s }

func below(dir string) ([]string, error) {
	return filepath.Glob(filepath.Join(dir, "*.go")) // want "filepath.Glob reads a . or . in the name of a directory"
}

func deeper(dir string) ([]string, error) {
	return filepath.Glob(filepath.Join(include, dir, "*.go")) // want "filepath.Glob reads"
}

func whole(pattern string) ([]string, error) {
	return filepath.Glob(pattern) // want "filepath.Glob reads"
}

func concatenated(dir string) ([]string, error) {
	return filepath.Glob(dir + "/*.go") // want "filepath.Glob reads"
}

func field(c config) ([]string, error) {
	return filepath.Glob(filepath.Join(c.dir, "*.go")) // want "filepath.Glob reads"
}

func called(dir func() string) ([]string, error) {
	return filepath.Glob(filepath.Join(dir(), "*.go")) // want "filepath.Glob reads"
}

func spread(elems []string) ([]string, error) {
	return filepath.Glob(filepath.Join(elems...)) // want "filepath.Glob reads"
}

func quoted(dir string) ([]string, error) {
	return filepath.Glob(filepath.Join(globQuote(dir), "sub", "*.go"))
}

func constant() ([]string, error) { return filepath.Glob(filepath.Join(include, "sys", "*.h")) }

func variable() ([]string, error) { return filepath.Glob(filepath.Join(local, "*.h")) }

func imported() ([]string, error) { return filepath.Glob(filepath.Join(build.ToolDir, "*")) }

func rooted(dir string) ([]string, error) { return fs.Glob(os.DirFS(dir), "*.go") }
