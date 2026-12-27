package engine

import (
	"cmp"
	"go/token"
	"path/filepath"
	"slices"
	"strings"

	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/linters"
	"github.com/golyze/golyze/internal/load"
)

// moduleConfigs lists, for the directory of each main module with a package to
// lint, the .golyze.yaml files that apply to those or to its go.mod, the nearest
// to that first. A package that is none of the roots, since its .golyze.yaml
// ignores the only files that it has, its tests, counts too. A module of the
// workspace that is only imported does not.
func moduleConfigs(lookup *config.Lookup, g *load.Graph) map[string][]string {
	out := map[string][]string{}
	for _, p := range g.Packages {
		if !p.Target || p.Dir == "" || p.Module == nil || !p.Module.Main {
			continue
		}
		if _, ok := out[p.Module.Dir]; !ok {
			out[p.Module.Dir] = nil
		}
		for _, path := range []string{lookup.Path(p.Dir), lookup.GoModPath(p.Module.Dir)} {
			if path != "" && !slices.Contains(out[p.Module.Dir], path) {
				out[p.Module.Dir] = append(out[p.Module.Dir], path)
			}
		}
	}
	for _, paths := range out {
		slices.SortFunc(paths, func(a, b string) int { return cmp.Or(len(a)-len(b), cmp.Compare(a, b)) })
	}
	return out
}

// knownRule reports whether this golyze has a rule. One of the repository counts
// always: it is the repository that removed it.
func knownRule(id string) bool {
	if strings.HasPrefix(id, "local/") {
		return true
	}
	_, err := linters.Lookup(id)
	return err == nil
}

// ConfigName is the name of a configuration file in a module: its path from the module's directory, with slashes.
func ConfigName(o Options, module, path string) string {
	if !filepath.IsAbs(path) {
		path = filepath.Join(o.Dir, path)
	}
	name, err := filepath.Rel(module, path)
	if err != nil {
		return filepath.ToSlash(path)
	}
	if !filepath.IsLocal(name) {
		// go and a shell can spell a directory differently that has links above.
		if root, err := filepath.EvalSymlinks(module); err == nil {
			if real, err := filepath.EvalSymlinks(filepath.Dir(path)); err == nil {
				if rel, err := filepath.Rel(root, filepath.Join(real, filepath.Base(path))); err == nil {
					name = rel
				}
			}
		}
	}
	return filepath.ToSlash(name)
}

// goModConfig returns the go.mod of a module as a configuration that has only
// `ignores`. Without it, one line there would take a directory with its
// .golyze.yaml out of the comparison.
func goModConfig(module string) (*config.Config, error) {
	path := filepath.Join(module, "go.mod")
	ignores, err := load.GoModIgnores(module)
	if err != nil {
		return nil, err
	}
	c := &config.Config{Path: path, Dir: module, Files: []string{path}}
	for _, ig := range ignores {
		pattern := ig.Path
		if strings.HasPrefix(pattern, "!") {
			pattern = `\` + pattern // takes nothing back here
		}
		c.Ignores = append(c.Ignores, config.Glob{Pattern: pattern, Source: path, Line: ig.Line})
	}
	return c, nil
}

// placeOfLine returns where a line of a configuration is, or the start of its file
// for what no line of it, or of a file that it extends, says.
func placeOfLine(o Options, c *config.Config, source string, line int) token.Position {
	if line < 1 || !slices.Contains(c.Files, source) {
		source, line = c.Path, 1
	}
	if !filepath.IsAbs(source) {
		source = filepath.Join(o.Dir, source)
	}
	return token.Position{Filename: source, Line: line, Column: 1}
}
