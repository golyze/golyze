package engine

import (
	"errors"
	"go/build"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/golyze/golyze/internal/cache"
	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/pattern"
)

// checkExamples checks the examples of the enabled pattern rules that have
// not passed as their files are now, and returns how many rules it checked.
// A rule that stopped matching reports nothing, which looks like a clean
// result.
func checkExamples(c *config.Config, store *cache.Store) (int, error) {
	rules, err := pattern.Load(c.RuleDirs)
	if err != nil {
		return 0, err
	}
	enabled := c.Enabled()
	var tester *pattern.Tester
	// Computed once a rule needs it: without the GOROOT golyze was built
	// with, it starts the go command.
	env := sync.OnceValue(examplesEnv)
	var errs []error
	checked := 0
	for _, r := range rules {
		if _, on := slices.BinarySearch(enabled, "local/"+r.Name); !on || len(r.Invalid)+len(r.Valid) == 0 {
			continue
		}
		k := cache.NewHasher("examples").Key(env()).String(r.Name).Bytes(r.Content).Sum()
		if store != nil {
			if _, passed := store.Get("examples", k); passed {
				continue
			}
		}
		if tester == nil {
			tester = pattern.NewTester()
		}
		checked++
		failed := tester.Check(r)
		errs = append(errs, failed...)
		if len(failed) == 0 && store != nil {
			_ = store.Put("examples", k, nil)
		}
	}
	return checked, errors.Join(errs...)
}

// examplesEnv covers what decides whether examples hold besides the rule:
// golyze, and the standard library they are type-checked against.
func examplesEnv() cache.Key {
	goroot := pattern.GOROOT()
	version, _ := os.ReadFile(filepath.Join(goroot, "VERSION"))
	cgo := int64(0)
	if build.Default.CgoEnabled {
		cgo = 1
	}
	return cache.NewHasher("examples").String(binaryID()).
		String(goroot).Bytes(version).String(build.Default.GOOS).String(build.Default.GOARCH).Int(cgo).
		// GOEXPERIMENT adds packages to the standard library.
		String(strings.Join(build.Default.ToolTags, ",")).Sum()
}
