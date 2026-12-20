package linters

import (
	"fmt"
	"go/version"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"golang.org/x/mod/modfile"
	"golang.org/x/tools/go/analysis"
)

// g6SetFlags sets analyzer flags the way golangci-lint's wrappers do with
// their settings; the defaults it sets are golangci-lint's, not the
// analyzer's own.
func g6SetFlags(a *analysis.Analyzer, flags map[string]any) {
	for name, v := range flags {
		if err := a.Flags.Set(name, g6FlagValue(v)); err != nil {
			panic(fmt.Sprintf("%s: flag %q: %v", a.Name, name, err))
		}
	}
}

func g6FlagValue(v any) string {
	switch v := v.(type) {
	case []string:
		return strings.Join(v, ",")
	default:
		return fmt.Sprint(v)
	}
}

// g6FlagOptions applies the options of one check to analyzer flags. keys
// maps a golangci-lint settings key to a flag name; bool flags take
// booleans, the others strings or lists of strings (joined by commas).
func g6FlagOptions(id string, a *analysis.Analyzer, opts map[string]any, keys map[string]string) error {
	for k, v := range opts {
		name, ok := keys[k]
		if !ok {
			return unknownOption(k, "%s: unknown option %q", id, k)
		}
		f := a.Flags.Lookup(name)
		if b, isBool := f.Value.(interface{ IsBoolFlag() bool }); isBool && b.IsBoolFlag() {
			bv, err := boolOpt(v)
			if err != nil {
				return fmt.Errorf("%s: option %q: %w", id, k, err)
			}
			v = bv
		} else if _, ok := v.([]any); ok {
			list, err := stringList(v)
			if err != nil {
				return fmt.Errorf("%s: option %q: %w", id, k, err)
			}
			v = list
		}
		if err := a.Flags.Set(name, g6FlagValue(v)); err != nil {
			return fmt.Errorf("%s: option %q: %w", id, k, err)
		}
	}
	return nil
}

// g6RootGoVersion is the Go version golangci-lint judges a run by: the
// toolchain line of the go.mod enclosing the working directory, else its
// go line, else golangci-lint's default of 1.22.
var g6RootGoVersion = sync.OnceValue(func() string {
	dir, err := os.Getwd()
	for err == nil {
		data, rerr := os.ReadFile(filepath.Join(dir, "go.mod"))
		if rerr == nil {
			return g6GoModVersion(data)
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return "1.22"
})

func g6GoModVersion(data []byte) string {
	f, err := modfile.Parse("go.mod", data, nil)
	if err != nil {
		return "1.22"
	}
	switch {
	case f.Toolchain != nil && f.Toolchain.Name != "":
		return strings.TrimPrefix(f.Toolchain.Name, "go")
	case f.Go != nil && f.Go.Version != "":
		return f.Go.Version
	}
	return "1.22"
}

// g6GoAtLeast122 wraps an analyzer the way golangci-lint's no-op fallback
// does for linters that need Go 1.22: nothing is reported when the
// repository's go.mod says an older Go.
func g6GoAtLeast122(a *analysis.Analyzer) {
	run := a.Run
	a.Run = func(pass *analysis.Pass) (any, error) {
		if version.Compare("go"+g6RootGoVersion(), "go1.22") < 0 {
			return nil, nil
		}
		return run(pass)
	}
}
