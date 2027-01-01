// Package uncached keeps go test from caching the result of a test package.
package uncached

import (
	"flag"
	"os"
	"path/filepath"
	"testing"
)

// Run runs the tests like m.Run, but go test does not keep their result. It is
// for the TestMain of a package whose tests
//
//   - run golyze in their own process: go test logs every file they look up, and
//     keeps up to hundreds of megabytes of that in the build cache for each run.
//   - read this repository through another process, such as go build: go test does
//     not see what that reads, and would report an old result as (cached).
func Run(m *testing.M) int {
	flag.Parse()
	// The alternative, -count=1, has to be on every command line.
	if err := flag.Set("test.testlogfile", ""); err != nil {
		panic(err) // this release of Go names the flag differently
	}
	// On macOS the temporary directory is behind a link, and the go command names
	// files by the path that the link leads to, which no test expects.
	dir, err := filepath.EvalSymlinks(os.TempDir())
	if err == nil {
		err = os.Setenv("TMPDIR", dir)
	}
	if err != nil {
		panic(err)
	}
	return m.Run()
}
