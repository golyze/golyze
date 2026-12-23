package upstream

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/tools/go/packages"
)

// Dependency is a module that a linter is built from, or a copy of a part of
// one.
type Dependency struct {
	Module string
	// Copy is the directory in CopiesDir, for a copy that golyze imports under a
	// path of its own next to the module.
	Copy string
}

// Version is the state of a Dependency. Sum changes with the code of a copy
// that the linter uses, and is empty for a module that no copy replaces.
type Version struct{ Version, Sum string }

// Dependencies returns what each linter of the repository at root is built
// from, directly or not.
func (r *Records) Dependencies(root string) (map[string]map[Dependency]Version, error) {
	graph, err := load(root, lintersPath, packages.NeedName|packages.NeedImports|packages.NeedDeps|packages.NeedModule|packages.NeedFiles|packages.NeedEmbedFiles)
	if err != nil {
		return nil, err
	}
	named, unnamed, err := linterPackages(root, lintersPath)
	if err != nil {
		return nil, err
	}
	sums := map[string]string{}
	out := map[string]map[Dependency]Version{}
	for name, paths := range named {
		used := map[string]*packages.Package{}
		for _, set := range []map[string]bool{paths, unnamed[name]} {
			for p := range set {
				reach(graph.Imports[p], used)
			}
		}
		deps, files := map[Dependency]Version{}, map[Dependency][]string{}
		for _, p := range used {
			d, version, isCopy := r.dependency(p)
			if d.Module == "" {
				continue
			}
			deps[d] = Version{Version: version}
			if isCopy {
				files[d] = append(files[d], slices.Concat(p.GoFiles, p.OtherFiles, p.EmbedFiles)...)
			}
		}
		for d, fs := range files {
			sum, err := sumOf(fs, sums)
			if err != nil {
				return nil, err
			}
			deps[d] = Version{deps[d].Version, sum}
		}
		out[name] = deps
	}
	return out, nil
}

// reach adds p and everything that it imports outside the standard library to
// out, by path.
func reach(p *packages.Package, out map[string]*packages.Package) {
	if p == nil || p.Module == nil || out[p.PkgPath] != nil {
		return
	}
	out[p.PkgPath] = p
	for _, imported := range p.Imports {
		reach(imported, out)
	}
}

// dependency returns no Dependency for golyze's own code.
func (r *Records) dependency(p *packages.Package) (d Dependency, version string, isCopy bool) {
	if !p.Module.Main {
		return Dependency{Module: p.Module.Path}, p.Module.Version, p.Module.Replace != nil
	}
	if rel, ok := strings.CutPrefix(p.PkgPath, p.Module.Path+"/"+CopiesDir+"/"); ok {
		name, _, _ := strings.Cut(rel, "/")
		if c, ok := r.Copies[name]; ok {
			return Dependency{Module: c.Module.Module, Copy: name}, c.Version, true
		}
	}
	return Dependency{}, "", false
}

// sumOf hashes the contents of files. sums keeps those of one file.
func sumOf(files []string, sums map[string]string) (string, error) {
	slices.Sort(files)
	h := sha256.New()
	for _, f := range files {
		if sums[f] == "" {
			data, err := os.ReadFile(f)
			if err != nil {
				return "", err
			}
			sum := sha256.Sum256(data)
			sums[f] = hex.EncodeToString(sum[:])
		}
		// Without the directory, which is another one for each commit.
		fmt.Fprintf(h, "%s %s\n", filepath.Base(f), sums[f])
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// Change is a Dependency that differs between two commits, with the linters
// that use it. Base or Head is empty when no linter uses it there; the two are
// the same when only the code of a copy changed.
type Change struct {
	Module  string   `json:"module"`
	Copy    string   `json:"copy,omitempty"`
	Base    string   `json:"base"`
	Head    string   `json:"head"`
	Linters []string `json:"linters"`
}

// Changes compares what Dependencies returned for two commits. A linter that
// only one of them has is left out: golyze gained or lost it, not upstream.
func Changes(base, head map[string]map[Dependency]Version) []Change {
	found := map[Dependency]*Change{}
	for _, name := range slices.Sorted(maps.Keys(head)) {
		before, ok := base[name]
		if !ok {
			continue
		}
		all := maps.Clone(before)
		maps.Copy(all, head[name])
		for d := range all {
			if before[d] == head[name][d] {
				continue
			}
			if found[d] == nil {
				found[d] = &Change{Module: d.Module, Copy: d.Copy}
			}
			c := found[d]
			c.Base, c.Head = cmp.Or(c.Base, before[d].Version), cmp.Or(c.Head, head[name][d].Version)
			c.Linters = append(c.Linters, name)
		}
	}
	var out []Change
	for _, c := range found {
		out = append(out, *c)
	}
	slices.SortFunc(out, func(a, b Change) int {
		return cmp.Or(cmp.Compare(a.Module, b.Module), cmp.Compare(a.Copy, b.Copy))
	})
	return out
}

// Behind is a copy of a part of a module whose version is not the one that
// golyze imports.
type Behind struct {
	Copy     string `json:"copy"`
	Module   string `json:"module"`
	Copied   string `json:"copied"`
	Imported string `json:"imported"`
	// Changed are the upstream files that the copy holds something of and that
	// differ between the two versions.
	Changed []string `json:"changed,omitempty"`
	// Reviewed is why the changes up to ReviewedTo do not matter for the copy.
	Reviewed   string `json:"reviewed,omitempty"`
	ReviewedTo string `json:"reviewedTo,omitempty"`
}

// Behind returns the copies of the modules, given at the versions that golyze
// imports, that were taken from another version. A copy that replaces its
// module has the version in go.mod, which CheckGoMod sees to.
func (r *Records) Behind(root string, imported []Module) ([]Behind, error) {
	var out []Behind
	for _, m := range imported {
		for _, name := range slices.Sorted(maps.Keys(r.Copies)) {
			c := r.Copies[name]
			if c.Module.Module != m.Module || c.Version == m.Version {
				continue
			}
			b := Behind{Copy: name, Module: m.Module, Copied: c.Version, Imported: m.Version}
			if c.Reviewed != nil {
				b.Reviewed, b.ReviewedTo = c.Reviewed.Reason, c.Reviewed.Version
			}
			covered, err := c.covered(filepath.Join(root, CopiesDir, name))
			if err != nil {
				return nil, err
			}
			sources, err := Fetch(c.Module, m)
			if err != nil {
				return nil, err
			}
			for _, f := range covered {
				same, err := sameFile(filepath.Join(sources[c.Module].Dir, filepath.FromSlash(f)), filepath.Join(sources[m].Dir, filepath.FromSlash(f)))
				if err != nil {
					return nil, err
				}
				if !same {
					b.Changed = append(b.Changed, f)
				}
			}
			out = append(out, b)
		}
	}
	return out, nil
}

// covered lists the upstream files that the copy in dir and the files outside
// it hold something of.
func (c Copy) covered(dir string) ([]string, error) {
	files, err := filesIn(dir)
	if err != nil {
		return nil, err
	}
	set := map[string]bool{}
	for f := range files {
		for _, from := range c.Upstream(f) {
			set[path.Clean(from)] = true
		}
	}
	for _, f := range c.Outside {
		for _, from := range f.From {
			set[path.Clean(from)] = true
		}
	}
	return slices.Sorted(maps.Keys(set)), nil
}
