package load

import (
	gobuild "go/build"
	"path/filepath"
	"slices"
)

// Known holds what an earlier listing read of the packages that it did not
// match, by import path. The directories of these packages are the same since.
type Known map[string]*listed

// Known returns the dependencies in g that none of the edited files is in, for a
// listing after a run that found nothing else changed. A listing that takes them
// from here reads only what can be another: it still resolves every import.
func (g *Graph) Known(edited []string) Known {
	dirs := map[string]bool{}
	for _, f := range edited {
		dirs[filepath.Dir(f)] = true
	}
	k := Known{}
	for _, r := range g.listed {
		if r.DepOnly && r.ForTest == "" && r.Error == nil && len(r.InvalidGoFiles) == 0 && !dirs[r.Dir] {
			k[r.ImportPath] = r
		}
	}
	return k
}

// read returns what go/build says of a package, or nil when it is not known.
func (k Known) read(path, dir string) *gobuild.Package {
	r := k[path]
	if r == nil || r.Dir != dir {
		return nil
	}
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
