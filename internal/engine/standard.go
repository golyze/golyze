package engine

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/golyze/golyze/internal/load"
)

// refusedSets returns a usage error for the targets that mean the standard library
// whatever they match. It asks for GOROOT only when there is one, since a listing
// of all those packages takes long.
func (t *targets) refusedSets(o load.Options) error {
	var words []string
	for _, p := range t.whole {
		switch p {
		case "all", "...", "std", "cmd":
			words = append(words, p)
		}
	}
	if len(words) == 0 {
		return nil
	}
	goroot := load.ReadGoEnv(o)["GOROOT"]
	if goroot == "" || inGoSource(o.Dir, goroot) {
		return nil
	}
	var msgs []string
	for _, w := range words {
		if w == "std" || w == "cmd" {
			msgs = append(msgs, refusal(goroot, w))
		} else {
			msgs = append(msgs, fmt.Sprintf("%s can mean the standard library too, which golyze does not lint (for all packages of the module, use ./...)", w))
		}
	}
	return &UsageError{Err: errors.New(strings.Join(msgs, "\n")), Patterns: words}
}

// standard returns the targets that are import paths of the standard library, or
// match one, with why golyze refuses each. In the source tree of the go command
// there are none.
func (t *targets) standard(o load.Options, g *load.Graph) (msgs, patterns []string) {
	goroot := g.GoEnv["GOROOT"]
	for _, pattern := range t.whole {
		if isDirPattern(pattern) || slices.Contains(packageSets, pattern) {
			continue
		}
		matches := patternRegexp(pattern)
		// Standard does not count for an external test package or a test binary,
		// but the package that is tested is there too.
		if !slices.ContainsFunc(g.Packages, func(p *load.Package) bool { return p.Target && p.Standard && matches.MatchString(p.PkgPath) }) {
			continue
		}
		if goroot == "" || inGoSource(o.Dir, goroot) {
			return nil, nil
		}
		word := pattern
		if w := t.words[pattern]; w != "" {
			word = w
		}
		msgs, patterns = append(msgs, refusal(goroot, word)), append(patterns, pattern)
	}
	return msgs, patterns
}

// inGoSource reports whether dir is in the source tree of the go command.
func inGoSource(dir, goroot string) bool {
	real := func(name string) string {
		if to, err := filepath.EvalSymlinks(name); err == nil {
			return to
		}
		return filepath.Clean(name)
	}
	rel, err := filepath.Rel(real(filepath.Join(goroot, "src")), real(dir))
	return err == nil && filepath.IsLocal(rel)
}

func refusal(goroot, word string) string {
	src := filepath.Join(goroot, "src")
	if word == "cmd" || strings.HasPrefix(word, "cmd/") {
		src = filepath.Join(src, "cmd") // a module of its own
	}
	return fmt.Sprintf("there is no path %s here, and golyze does not lint the standard library (to lint it on purpose, run golyze in %s, with --config for the .golyze.yaml of another module)", word, src)
}
