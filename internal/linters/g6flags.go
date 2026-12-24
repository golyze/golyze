package linters

import (
	"fmt"
	"go/version"
	"strings"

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

// g6GoVersion is the Go version golangci-lint judges a module by: the
// toolchain line of its go.mod, else its go line, else golangci-lint's default
// of 1.22. golangci-lint takes the go.mod of the working directory for every
// package, and a cached result would not see an edit of that one.
func g6GoVersion(pass *analysis.Pass) string {
	data, err := readGoModFile(goModOf(pass))
	if err != nil {
		return "1.22"
	}
	return g6GoModVersion(data)
}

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
// module's go.mod says an older Go.
func g6GoAtLeast122(a *analysis.Analyzer) {
	run := a.Run
	a.Run = func(pass *analysis.Pass) (any, error) {
		if version.Compare("go"+g6GoVersion(pass), "go1.22") < 0 {
			return nil, nil
		}
		return run(pass)
	}
}
