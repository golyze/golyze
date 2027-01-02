package engine

import (
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/golyze/golyze/internal/load"
	"github.com/golyze/golyze/internal/pathname"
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
	// standard library it is not, or to get a module of that name, or that a vendor
	// directory keeps it from looking for one.
	if strings.Contains(reason, " is not in std") || strings.HasPrefix(reason, "no required module provides package ") || strings.Contains(reason, ": import lookup disabled by -mod=") {
		reason = ""
	}
	before, _, _ := strings.Cut(pattern, "...")
	asWritten := pathname.In(o.Dir, before)
	if !strings.HasSuffix(before, "/") && severalPackages(pattern) {
		asWritten = filepath.Dir(asWritten)
	}
	hint := ""
	switch {
	case slices.Contains(packageSets, pattern) || strings.HasPrefix(pattern, "..."):
	case !isDir(asWritten) || !isDirPattern(pattern) && importable(pattern) == nil:
		// Of a path that is not UTF-8, go only says that it is malformed.
		if reason == "" || isDirPattern(pattern) || !utf8.ValidString(pattern) {
			reason = "there is no such path"
			hint = "a target is a file, a directory, or a directory with /... for all below it"
		}
		if use := fromModuleRoot(o, word); use != "" {
			hint = "the root of the module has it: use " + use
		}
	case !isDirPattern(pattern):
		// go does not say so of a wildcard.
		if reason == "" {
			reason = importable(pattern).Error()
		}
	default:
		hint = t.instead(o, g, pattern, word, reason)
	}
	msg := word + " matches no packages"
	if reason != "" {
		msg += ": " + reason
	}
	if hint != "" {
		msg += " (" + hint + ")"
	}
	return msg
}

// instead proposes what to type for a directory that exists.
func (t *targets) instead(o load.Options, g *load.Graph, pattern, word, reason string) string {
	modules := load.ReadModuleInputs(o, g.GoEnv).Modules
	root := load.ModuleRoot(pathname.In(o.Dir, startOf(pattern)))
	if root != "" && root != load.ModuleRoot(o.Dir) && !slices.ContainsFunc(modules, func(m load.LocalModule) bool { return m.Main && pathname.Same(m.Dir, root) }) {
		there := o
		there.Dir, there.Patterns = root, []string{"./..."}
		if len(load.Listed(there)) > 0 {
			return "it is in another module: run golyze in " + relative(o.Dir, root)
		}
		return "it is in another module"
	}
	if root != "" && len(modules) > 0 && !slices.ContainsFunc(modules, func(m load.LocalModule) bool { return m.Main && pathname.Same(m.Dir, root) }) {
		const alone = "to lint the module by itself, run golyze with GOWORK=off"
		switch {
		case strings.HasPrefix(reason, "no Go files"):
			return ""
		case strings.Contains(reason, "go work use"):
			return alone
		}
		return "go.work does not use this module: run go work use " + relative(o.Dir, root) + ", or " + alone
	}
	below := ""
	if !severalPackages(pattern) && slices.Contains(t.whole, pattern) {
		below = strings.TrimSuffix(pattern, "/") + "/..."
	}
	hidden := importPathDirs(o.Dir, modules, word)
	o.Patterns = slices.DeleteFunc(append(slices.Clone(hidden), below), func(p string) bool { return p == "" })
	if len(o.Patterns) == 0 {
		return ""
	}
	// One listing for all proposals.
	names := &Targets{o: Options{Dir: o.Dir}, t: t, real: map[string]string{}}
	dirs := load.Listed(o)
	matchesNone := func(p string) bool {
		return p == "" || !slices.ContainsFunc(dirs, func(d string) bool { return names.matches(p, names.realDir(d)) })
	}
	var hints []string
	if !matchesNone(below) {
		hints = append(hints, "for the directories below it, use "+strings.TrimSuffix(word, "/")+"/...")
	}
	if hidden = slices.DeleteFunc(hidden, matchesNone); len(hidden) > 0 {
		hints = append(hints, "the directory hides what "+word+" means to the go command: for that, use "+strings.Join(hidden, " "))
	}
	return strings.Join(hints, "; ")
}

// importPathDirs returns the patterns of directories for what go takes a word
// for in the main modules.
func importPathDirs(dir string, modules []load.LocalModule, word string) []string {
	// Before Clean, which takes the "./" away.
	if isDirPattern(word) {
		return nil
	}
	word = path.Clean(filepath.ToSlash(word))
	before, tail, wild := strings.Cut(word, "...")
	var out []string
	for _, m := range modules {
		if !m.Main {
			continue
		}
		at := dirPattern(dir, m.Dir)
		if rest, ok := strings.CutPrefix(word, m.Path); ok && (rest == "" || rest[0] == '/') {
			out = append(out, at+rest)
		} else if word == "work" || wild && tail == "" && strings.HasPrefix(m.Path, before) {
			out = append(out, at+"/...")
		}
	}
	return out
}

// fromModuleRoot returns the path from o.Dir to what word names in the root of
// the module, or "".
func fromModuleRoot(o load.Options, word string) string {
	word = filepath.ToSlash(word)
	root := load.ModuleRoot(o.Dir)
	if root == "" || root == o.Dir || filepath.IsAbs(word) || !filepath.IsLocal(path.Clean(word)) {
		return ""
	}
	up, err := filepath.Rel(o.Dir, root)
	if err != nil {
		return ""
	}
	use := path.Join(filepath.ToSlash(up), word)
	o.Patterns = []string{use}
	if info, err := os.Stat(pathname.In(o.Dir, use)); err == nil && !info.IsDir() {
		if !strings.HasSuffix(use, ".go") {
			return ""
		}
		o.Patterns = []string{path.Dir(use)}
	}
	if len(load.Listed(o)) == 0 {
		return ""
	}
	return use
}

// relative is dirPattern for a text.
func relative(dir, to string) string { return strings.TrimPrefix(dirPattern(dir, to), "./") }
