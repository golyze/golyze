package upstream

import (
	"bytes"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/mod/module"
	"golang.org/x/mod/semver"
)

// Since is the upstream version up to which the copy needs nothing: the copied
// one, or the reviewed one after it, which can be of a later major version.
func (c Copy) Since() Module {
	if c.Reviewed != nil {
		return atVersion(c.Module.Module, c.Reviewed.Version)
	}
	return c.Module
}

// atVersion returns the module that has the version: a major version from 2 on
// has a path of its own, unless it is from before modules.
func atVersion(modulePath, version string) Module {
	prefix, major, ok := module.SplitPathVersion(modulePath)
	if ok && !strings.HasPrefix(major, ".") && module.CheckPathMajor(version, major) != nil {
		modulePath = prefix
		if m := semver.Major(version); m != "v0" && m != "v1" {
			modulePath += "/" + m
		}
	}
	return Module{Module: modulePath, Version: version}
}

// FileChange is an upstream file that differs between two versions and that a
// copy holds all or a part of.
type FileChange struct {
	Path    string // upstream
	Removed bool
	// In are golyze's files with something of it, by their path from the
	// repository's root, with what golyze changed there, or "".
	In map[string]string
}

// changedFiles compares the upstream files that the copy name holds something
// of in two versions of its module. added are the Go files that the later
// version adds to a directory that the copy has files from at their own paths.
func (r *Records) changedFiles(root, name string, from, to Source) (changed []FileChange, added []string, err error) {
	c := r.Copies[name]
	files, err := filesIn(filepath.Join(root, CopiesDir, name))
	if err != nil {
		return nil, nil, err
	}
	in := map[string]map[string]string{} // by upstream file
	hold := func(upstream, file, change string) {
		if in[upstream] == nil {
			in[upstream] = map[string]string{}
		}
		in[upstream][file] = change
	}
	dirs := map[string]bool{}
	for f := range files {
		for _, u := range c.Upstream(f) {
			hold(u, path.Join(CopiesDir, name, f), c.Files[f].Change)
			if u == f && path.Ext(f) == ".go" {
				dirs[path.Dir(f)] = true
			}
		}
	}
	for f, file := range c.Outside {
		for _, u := range file.From {
			hold(u, f, file.Change)
		}
	}

	for _, u := range slices.Sorted(maps.Keys(in)) {
		before, err := os.ReadFile(filepath.Join(from.Dir, filepath.FromSlash(u)))
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, nil, err
		}
		gone := err != nil // since a reviewed version, which the copy is behind
		after, err := os.ReadFile(filepath.Join(to.Dir, filepath.FromSlash(u)))
		switch {
		case errors.Is(err, fs.ErrNotExist):
			if !gone {
				changed = append(changed, FileChange{Path: u, Removed: true, In: in[u]})
			}
		case err != nil:
			return nil, nil, err
		// A new major version changes the paths of the module's own imports.
		case gone || !bytes.Equal(before, bytes.ReplaceAll(after, []byte(to.Path), []byte(from.Path))):
			changed = append(changed, FileChange{Path: u, In: in[u]})
		}
	}

	for _, dir := range slices.Sorted(maps.Keys(dirs)) {
		entries, err := os.ReadDir(filepath.Join(to.Dir, filepath.FromSlash(dir)))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		} else if err != nil {
			return nil, nil, err
		}
		for _, e := range entries {
			f := path.Join(dir, e.Name())
			if path.Ext(f) != ".go" || strings.HasSuffix(f, "_test.go") {
				continue
			}
			if _, err := os.Stat(filepath.Join(from.Dir, filepath.FromSlash(f))); errors.Is(err, fs.ErrNotExist) {
				added = append(added, f)
			} else if err != nil {
				return nil, nil, err
			}
		}
	}
	return changed, added, nil
}

// diffItems returns the items that only one of two versions of a module has. A
// flag that only one of them names after its analyzer, because the number of
// analyzers with flags changed, is in both.
func diffItems(from, to map[Item]string) (added, removed []Item) {
	only := func(a, b map[Item]string) []Item {
		var out []Item
		for _, i := range slices.Sorted(maps.Keys(a)) {
			if _, ok := b[i]; !ok {
				out = append(out, i)
			}
		}
		return out
	}
	added, removed = only(to, from), only(from, to)
	bare := func(i Item) Item {
		if _, flag, ok := strings.Cut(i.name(), "."); ok && i.kind() == "flag" {
			return Item("flag " + flag)
		}
		return i
	}
	without := func(items, others []Item) []Item {
		return slices.DeleteFunc(slices.Clone(items), func(i Item) bool {
			return i.kind() == "flag" && slices.ContainsFunc(others, func(o Item) bool { return bare(i) == o || i == bare(o) })
		})
	}
	return without(added, removed), without(removed, added)
}

// covered returns the entry with a * in the module's options that stands for
// item, or "". golyze needs no change for such an item.
func (o Options) covered(item Item) Item {
	patterns := slices.Collect(maps.Keys(o.OfferedAs))
	for _, d := range o.NotOffered {
		patterns = append(patterns, d.Items...)
	}
	slices.Sort(patterns)
	for _, p := range patterns {
		if strings.HasSuffix(string(p), "*") && p.matches(item) {
			return p
		}
	}
	return ""
}
