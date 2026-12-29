package load

import (
	gobuild "go/build"
	"path/filepath"
	"slices"
)

// Known holds what an earlier listing read that is the same since: the settings
// of the go command, and the packages that it did not match, by import path.
type Known struct {
	goEnv    map[string]string
	context  goContext
	packages map[string]*listed
}

// Known returns what a listing need not read again when only the edited files
// changed since that of g: all but these files' directories and the packages of
// the patterns. Such a listing still resolves every import.
func (g *Graph) Known(edited []string) *Known {
	dirs := map[string]bool{}
	for _, f := range edited {
		dirs[filepath.Dir(f)] = true
	}
	k := &Known{goEnv: g.GoEnv, context: g.context, packages: map[string]*listed{}}
	for _, r := range g.listed {
		if r.DepOnly && r.ForTest == "" && r.Error == nil && len(r.InvalidGoFiles) == 0 && !dirs[r.Dir] {
			k.packages[r.ImportPath] = r
		}
	}
	return k
}

// read returns what go/build says of a package, or nil when it is not known.
func (k *Known) read(path, dir string) *gobuild.Package {
	if k == nil || k.packages[path] == nil || k.packages[path].Dir != dir {
		return nil
	}
	r := k.packages[path]
	written := map[string]string{}
	for w, resolved := range r.ImportMap {
		written[resolved] = w
	}
	imports := slices.Clone(r.Imports)
	for i, imp := range imports {
		if w, ok := written[imp]; ok {
			imports[i] = w
		}
	}
	return &gobuild.Package{
		Name: r.Name, Imports: imports, EmbedPatterns: r.EmbedPatterns,
		GoFiles: r.GoFiles, CgoFiles: r.CgoFiles, CFiles: r.CFiles, CXXFiles: r.CXXFiles, MFiles: r.MFiles, HFiles: r.HFiles, FFiles: r.FFiles,
		SFiles: r.SFiles, SwigFiles: r.SwigFiles, SwigCXXFiles: r.SwigCXXFiles, SysoFiles: r.SysoFiles,
		IgnoredGoFiles: r.IgnoredGoFiles, IgnoredOtherFiles: r.IgnoredOtherFiles,
		CgoCFLAGS: r.CgoCFLAGS, CgoCPPFLAGS: r.CgoCPPFLAGS, CgoPkgConfig: r.CgoPkgConfig,
	}
}
