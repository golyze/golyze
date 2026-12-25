package load

import (
	"go/version"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/mod/modfile"
	"golang.org/x/mod/module"
	"golang.org/x/mod/semver"
)

// vendorList is what a vendor/modules.txt says, read as the go command does
// (readVendorList in cmd/go/internal/modload/vendor.go).
type vendorList struct {
	workspace bool // go work vendor wrote it
	modules   map[modVersion]*vendoredModule
	packages  map[string]modVersion
}

type vendoredModule struct {
	explicit  bool
	replaced  string // as modules.txt has it, the path and perhaps the version
	goVersion string
}

func readVendor(dir, toolchain string) (*vendorList, error) {
	data, err := os.ReadFile(filepath.Join(dir, "modules.txt"))
	if err != nil {
		return nil, decline("reading vendor/modules.txt: %v", err)
	}
	v := &vendorList{modules: map[modVersion]*vendoredModule{}, packages: map[string]modVersion{}}
	var cur modVersion
	first := true
	for line := range strings.SplitSeq(string(data), "\n") {
		notes, noted := strings.CutPrefix(line, "## ")
		if first && noted {
			v.workspace = slices.Contains(splitNotes(notes), "workspace")
		}
		first = false
		if header, ok := strings.CutPrefix(line, "# "); ok {
			fs := strings.Fields(header)
			if len(fs) < 2 {
				continue
			}
			switch {
			case semver.IsValid(fs[1]):
				cur, fs = modVersion{fs[0], fs[1]}, fs[2:]
			case fs[1] == "=>":
				cur, fs = modVersion{fs[0], ""}, fs[1:]
			default:
				return nil, decline("vendor/modules.txt: %s", line)
			}
			if v.modules[cur] == nil {
				v.modules[cur] = &vendoredModule{}
			}
			if len(fs) > 0 {
				if fs[0] != "=>" || len(fs) != 2 && (len(fs) != 3 || !semver.IsValid(fs[2])) {
					return nil, decline("vendor/modules.txt: %s", line)
				}
				v.modules[cur].replaced = strings.Join(fs[1:], " ")
			}
			continue
		}
		if cur.path == "" {
			if line != "" && !strings.HasPrefix(line, "#") {
				return nil, decline("vendor/modules.txt: package line outside a module")
			}
			continue
		}
		if noted {
			for _, note := range splitNotes(notes) {
				if note == "explicit" {
					v.modules[cur].explicit = true
				}
				if need, ok := strings.CutPrefix(note, "go "); ok {
					v.modules[cur].goVersion = need
					if version.Compare("go"+need, toolchain) > 0 {
						return nil, decline("%s needs go %s", cur.path, need)
					}
				}
			}
			continue
		}
		if fs := strings.Fields(line); len(fs) == 1 && module.CheckImportPath(fs[0]) == nil {
			v.packages[fs[0]] = cur
		}
	}
	return v, nil
}

func splitNotes(s string) []string {
	notes := strings.Split(s, ";")
	for i := range notes {
		notes[i] = strings.TrimSpace(notes[i])
	}
	return notes
}

// useVendor takes every package outside the main modules from the vendor
// directory dir. files are the go.mod files of the main modules, and workReplace
// what the go.work in wdir replaces. It declines when they disagree with
// modules.txt, which go treats as fatal (checkVendorConsistency).
func (ms *moduleSet) useVendor(v *vendorList, dir, wdir string, files []*modfile.File, workReplace []*modfile.Replace) error {
	required := map[modVersion]bool{}
	replaces := slices.Clone(workReplace)
	for _, f := range files {
		for _, r := range f.Require {
			m := modVersion{r.Mod.Path, r.Mod.Version}
			if required[m] = true; v.modules[m] == nil || !v.modules[m].explicit {
				return decline("vendor/modules.txt is inconsistent with go.mod for %s", m.path)
			}
		}
		replaces = append(replaces, f.Replace...)
	}
	for _, r := range replaces {
		m := modVersion{r.Old.Path, r.Old.Version}
		want, err := ms.vendorReplacement(m, wdir, workReplace)
		if err != nil {
			return err
		}
		if got := v.modules[m]; want != "" && got == nil || got != nil && got.replaced != want {
			return decline("vendor/modules.txt replaces %s@%s differently", m.path, m.version)
		}
	}
	for m, meta := range v.modules {
		if meta.replaced == "" {
			continue
		}
		if want, err := ms.vendorReplacement(m, wdir, workReplace); err != nil {
			return err
		} else if want == "" {
			return decline("vendor/modules.txt replaces %s@%s, which nothing else does", m.path, m.version)
		}
	}
	ms.vendorDir, ms.vendored = dir, map[string]*Module{}
	records := map[modVersion]*Module{}
	for pkg, m := range v.packages {
		if records[m] == nil {
			if v.modules[m].explicit && !required[m] {
				return decline("vendor/modules.txt lists %s as explicit, which no go.mod requires", m.path)
			}
			records[m] = &Module{Path: m.path, Version: m.version, GoVersion: v.modules[m].goVersion}
		}
		ms.vendored[pkg] = records[m]
	}
	return nil
}

// vendorReplacement returns what modules.txt says that m is replaced by, or
// nothing. In a workspace, a directory from a go.mod is relative to the
// workspace (canonicalizeReplacePath).
func (ms *moduleSet) vendorReplacement(m modVersion, wdir string, workReplace []*modfile.Replace) (string, error) {
	if m.version == "" && slices.ContainsFunc(ms.mains, func(main *mainModule) bool { return main.Path == m.path }) {
		return "", nil
	}
	r, ok, err := ms.replacement(m.path, m.version)
	if !ok || err != nil {
		return "", err
	}
	if r.New.Version != "" {
		return r.New.Path + " " + r.New.Version, nil
	}
	// replacement made the directory absolute; where it is written so, modules.txt
	// has it so too.
	written := func(in []*modfile.Replace) (string, bool) {
		for _, w := range in {
			if w.Old == r.Old {
				return w.New.Path, true
			}
		}
		return "", false
	}
	if path, ok := written(workReplace); ok {
		return path, nil
	}
	for _, main := range slices.Backward(ms.mains) {
		w, ok := main.replace[r.Old.Path+"@"+r.Old.Version]
		if !ok {
			continue
		}
		if wdir == "" || filepath.IsAbs(w.New.Path) {
			return w.New.Path, nil
		}
		break
	}
	rel, err := filepath.Rel(wdir, r.New.Path)
	if err != nil {
		return "", decline("%s is replaced by %s: %v", m.path, r.New.Path, err)
	}
	if rel = filepath.ToSlash(rel); rel != "." && rel != ".." && !strings.HasPrefix(rel, "../") {
		rel = "./" + rel
	}
	return rel, nil
}
