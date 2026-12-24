package engine

import (
	"errors"
	gobuild "go/build"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/mod/modfile"

	"github.com/golyze/golyze/internal/load"
)

// noPackages says that a pattern matched no package, why, and what to type
// instead, which it proposes only when that names a package. reason is go's
// error, or "".
func (t *targets) noPackages(o load.Options, g *load.Graph, pattern, reason string) string {
	word := pattern
	if w := t.words[pattern]; w != "" {
		word = w
	}
	// go takes a word that is no path for an import path, and says where in the
	// standard library it is not, or to get a module of that name.
	if strings.Contains(reason, " is not in std") || strings.HasPrefix(reason, "no required module provides package ") {
		reason = ""
	}
	start := absolute(o.Dir, startOf(pattern))
	var hints []string
	switch {
	case isDirPattern(pattern) && !isDir(start), reason == "" && mayBePath(pattern) && !isPath(o.Dir, pattern):
		reason = "there is no such path"
		if use := fromModuleRoot(o, word); use != "" {
			hints = append(hints, "the root of the module has it: use "+use)
		} else {
			hints = append(hints, "a target is a file, a directory, or a directory with /... for all below it")
		}
	case !isDirPattern(pattern):
	case !inMainModule(o, g, start):
		if m := load.ModuleRoot(start); m != "" && m != load.ModuleRoot(o.Dir) {
			hint := "it is in another module"
			there := o
			if there.Dir = m; matches(there, "./...") {
				hint += ": run golyze in " + relative(o.Dir, m)
			}
			hints = append(hints, hint)
		}
	case !severalPackages(pattern) && slices.Contains(t.whole, pattern):
		if below := strings.TrimSuffix(word, "/") + "/..."; matches(o, packagePattern(o.Dir, below)) {
			hints = append(hints, "for the directories below it, use "+below)
		}
	}
	if uses := hidden(o, g, word); isDirPattern(pattern) && len(uses) > 0 {
		hints = append(hints, "the directory hides what "+word+" means to the go command: for that, use "+strings.Join(uses, " "))
	}
	msg := word + " matches no packages"
	if reason != "" {
		msg += ": " + reason
	}
	if len(hints) > 0 {
		msg += " (" + strings.Join(hints, "; ") + ")"
	}
	return msg
}

// mayBePath reports whether a target that names nothing can have been meant as
// a path: not one of go's words, nor a wildcard over all import paths.
func mayBePath(pattern string) bool {
	return !slices.Contains(packageSets, pattern) && !strings.HasPrefix(pattern, "...")
}

func matches(o load.Options, pattern string) bool {
	o.Patterns = []string{pattern}
	return len(load.Listed(o)) > 0
}

// fromModuleRoot returns the path from o.Dir to what word names in the root of
// the module, or "".
func fromModuleRoot(o load.Options, word string) string {
	word = filepath.ToSlash(word)
	root := load.ModuleRoot(o.Dir)
	if root == "" || root == o.Dir || filepath.IsAbs(word) || outside(path.Clean(word)) {
		return ""
	}
	up, err := filepath.Rel(o.Dir, root)
	if err != nil {
		return ""
	}
	use := path.Join(filepath.ToSlash(up), word)
	pattern := use
	if info, err := os.Stat(absolute(o.Dir, use)); err == nil && !info.IsDir() {
		if !strings.HasSuffix(use, ".go") {
			return ""
		}
		pattern = path.Dir(use)
	}
	if !matches(o, pattern) {
		return ""
	}
	return use
}

// hidden returns the paths for a word that go would take for packages of the
// main modules, had it not the name of a directory, or none.
func hidden(o load.Options, g *load.Graph, word string) []string {
	word = path.Clean(filepath.ToSlash(word))
	prefix, wild := strings.CutSuffix(word, "/...")
	if isDirPattern(word) || strings.Contains(prefix, "...") || slices.Contains(packageSets, word) && word != "work" {
		return nil
	}
	in := listingInputs{ModuleInputs: load.ReadModuleInputs(o, g.GoEnv)}
	var uses []string
	for _, s := range in.startsOf(word) {
		pattern := dirPattern(o.Dir, s.dir)
		if wild || word == "work" {
			pattern += "/..."
		}
		if use := strings.TrimPrefix(pattern, "./"); matches(o, pattern) && !slices.Contains(uses, use) {
			// Without "./", "..." would be a pattern of import paths.
			if use == "..." {
				use = pattern
			}
			uses = append(uses, use)
		}
	}
	return uses
}

// relative is dirPattern for a text.
func relative(dir, to string) string { return strings.TrimPrefix(dirPattern(dir, to), "./") }

func inMainModule(o load.Options, g *load.Graph, dir string) bool {
	root := load.ModuleRoot(dir)
	return slices.ContainsFunc(load.ReadModuleInputs(o, g.GoEnv).Modules, func(m load.LocalModule) bool {
		return m.Main && sameDir(m.Dir, root)
	})
}

// unnameable returns go's error for a pattern whose packages it leaves out
// because their directories cannot be in an import path, such as one with a
// space, or "". go lists them under the import path, not under the pattern.
func (t *targets) unnameable(o load.Options, g *load.Graph, pattern string) (string, error) {
	var reason string
	id, _, wild := strings.Cut(pattern, "...")
	if isDirPattern(pattern) {
		from := absolute(o.Dir, id)
		root := load.ModuleRoot(from)
		data, err := os.ReadFile(filepath.Join(root, "go.mod"))
		rel, relErr := filepath.Rel(root, from)
		if root == "" || err != nil || relErr != nil {
			return "", nil
		}
		id = path.Join(modfile.ModulePath(data), filepath.ToSlash(rel))
	}
	for _, p := range g.Packages {
		if p.Target && p.Dir == "" && len(p.Errors) > 0 && (p.ID == id || wild && strings.HasPrefix(p.ID, id)) {
			reason = strings.Join(p.Errors, "; ")
			break
		}
	}
	switch {
	case reason == "":
	case wild:
		o.Patterns = []string{pattern}
		if dirs, err := load.Dirs(o); err != nil || len(dirs) > 0 {
			return "", err
		}
	case t.leftOut(o, pattern):
		return "", nil
	}
	return reason, nil
}

// leftOut reports whether the build leaves out all files that a pattern of one
// directory stands for, which go does not say of one that it cannot name.
func (t *targets) leftOut(o load.Options, pattern string) bool {
	ctxt, ok := load.BuildContext(o)
	if !ok {
		return false
	}
	if !slices.Contains(t.whole, pattern) {
		return !slices.ContainsFunc(t.files, func(f namedFile) bool {
			in, err := ctxt.MatchFile(f.dir, filepath.Base(f.path))
			return dirPattern(o.Dir, f.dir) == pattern && (in || err != nil)
		})
	}
	p, err := ctxt.ImportDir(absolute(o.Dir, pattern), 0)
	var none *gobuild.NoGoError
	return errors.As(err, &none) && len(p.IgnoredGoFiles) > 0
}
