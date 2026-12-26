package rulemod

import (
	_ "embed"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"

	"golang.org/x/mod/modfile"
	"golang.org/x/tools/go/packages"
)

// golyze builds Go rules with its own copy of this module, whatever version
// they require. The go command in the rule module sees the published one, and
// a released golyze has no source to look into.
const (
	copyModule  = "honnef.co/go/tools"
	copyVersion = "v0.8.2"
)

// copyList has the directories of the copy's packages, a line for each.
// TestCopyPackages keeps it.
//
//go:embed honnef.txt
var copyList string

var copied = strings.Fields(copyList)

// copyLacks reports whether the copy leaves out a package of the module.
func copyLacks(pkg string) bool {
	rel, ok := strings.CutPrefix(pkg, copyModule+"/")
	return ok && !slices.Contains(copied, rel)
}

// inCopy returns an error when golyze cannot build a package, because it or
// what it imports is left out of the copy.
func (d *draft) inCopy(pkgPath string) error {
	// Without a requirement of the module, nothing imports it, and the load
	// below can be spared.
	mod, err := os.ReadFile(d.modFile())
	if err != nil {
		return err
	}
	f, err := modfile.ParseLax(d.modFile(), mod, nil)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(f.Require, func(r *modfile.Require) bool { return r.Mod.Path == copyModule }) {
		return nil
	}
	queue, err := packages.Load(&packages.Config{
		Mode:       packages.NeedName | packages.NeedImports | packages.NeedDeps,
		Dir:        d.dir,
		Env:        goEnv(),
		BuildFlags: []string{"-mod=mod", "-modfile=" + d.modFile()},
	}, pkgPath)
	if err != nil {
		return err
	}
	seen := map[*packages.Package]bool{}
	for i := 0; i < len(queue); i++ {
		p := queue[i]
		if copyLacks(p.PkgPath) {
			why := ""
			if p.PkgPath != pkgPath {
				why = ", which needs " + p.PkgPath
			}
			return fmt.Errorf("golyze cannot build the rules with %s%s:\ngolyze builds Go rules with its own copy of %s %s, whatever version they require, and leaves out the packages that it does not use itself",
				pkgPath, why, copyModule, copyVersion)
		}
		// What a package of the copy imports is what the copy's source says.
		if strings.HasPrefix(p.PkgPath, copyModule+"/") {
			continue
		}
		for _, name := range slices.Sorted(maps.Keys(p.Imports)) {
			if next := p.Imports[name]; !seen[next] {
				seen[next] = true
				queue = append(queue, next)
			}
		}
	}
	return nil
}
