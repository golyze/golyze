package worker

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"go/version"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/mod/modfile"
)

// A binary belongs to the rule directories that it was built for: it knows them, and
// its key has their paths. Another checkout with the same rules gets an entry of its
// own all the same, with a hard link to the binary, which spares it the link step
// and the space.

// Origin is the build that a binary was taken from.
type Origin struct {
	RuleDirs []string
	Dirs     map[string]string // Info.Dirs of that build
}

// content is what goes into a build, wherever the modules are.
type content struct {
	sum  string
	lang string            // the language version of its Go
	dirs map[string]string // Info.Dirs
	// stamps are of this checkout alone, and no part of sum.
	stamps *stamps
}

// same is the Info.Same of the build with this content, in full or from the packages
// of a release. It is empty when that cannot be told: contentOf asked the user's Go,
// and one of another language version can leave other files out.
func (c content) same(prebuilt bool, r Release) string {
	switch {
	case !prebuilt:
		return c.sum
	case version.Lang(r.Go) != c.lang:
		return ""
	}
	return c.sum + " " + r.Go + " " + r.Sum
}

// builtPackage is a package as go list describes it.
type builtPackage struct {
	ImportPath, Dir     string
	Standard            bool
	GoFiles, EmbedFiles []string
	// Files of the kinds below can include others that the go command does not list.
	CgoFiles, CFiles, CXXFiles, MFiles, HFiles, FFiles, SFiles, SwigFiles, SwigCXXFiles, SysoFiles []string

	Module *struct{ Path, Dir, GoVersion string }
}

func (p *builtPackage) notGo() []string {
	return slices.Concat(p.CgoFiles, p.CFiles, p.CXXFiles, p.MFiles, p.HFiles, p.FFiles, p.SFiles, p.SwigFiles, p.SwigCXXFiles, p.SysoFiles)
}

// contentOf asks the go command what it builds in dir, the generated workspace. The
// key of hashInputs would not do: what it misses, such as a file for a later Go than
// golyze's, can differ between two checkouts at the same time. An error means that
// the build cannot be compared with others.
func contentOf(o Options, dir string, src source, mods []string, goLine string, golyze *modfile.File, env []string) (content, error) {
	goEnv := map[string]string{}
	out, err := goOutput(dir, env, "env", "-json")
	if err == nil {
		err = json.Unmarshal(out, &goEnv)
	}
	if err != nil {
		return content{}, err
	}
	modcache, lang := goEnv["GOMODCACHE"], version.Lang(goEnv["GOVERSION"])
	// These have the path of the workspace, or decide nothing about the binary.
	for _, name := range []string{"GOBIN", "GOCACHE", "GOGCCFLAGS", "GOMOD", "GOTMPDIR", "GOWORK"} {
		delete(goEnv, name)
	}
	h := sha256.New()
	fmt.Fprintf(h, "%q\x00%q\x00%q\x00%q\x00%s\x00%q\x00", o.BuildID, o.SourceDir, o.Published, mods, goLine, goEnv)

	// Without -e, a package that go refuses is an error.
	const fields = "ImportPath,Dir,Standard,GoFiles,EmbedFiles,CgoFiles,CFiles,CXXFiles,MFiles,HFiles,FFiles,SFiles,SwigFiles,SwigCXXFiles,SysoFiles,Module"
	if out, err = goOutput(dir, env, "list", "-deps", "-json="+fields, "."); err != nil {
		return content{}, err
	}
	// A file gets its stamp before it is read, and is as the stamp says until the one
	// after the build. The list above can be of an earlier state, and is another one then.
	files := newStamps()
	if name := goEnv["GOENV"]; filepath.IsAbs(name) {
		files.add(name)
		files.add(filepath.Dir(name))
	}
	files.add(filepath.Join(src.dir, "cmd", "golyze", "default.pgo"))
	for _, rules := range o.RuleDirs {
		files.add(rules)
		files.add(filepath.Join(rules, "go.mod"))
		mf, err := readMod(rules)
		if err != nil {
			return content{}, err
		}
		// Also those without a package in the build have a say in the versions.
		for _, to := range replacedDirs(mf, rules) {
			files.add(filepath.Join(to, "go.mod"))
		}
	}
	// The directories whose content the key above has: golyze's own.
	own := map[string]bool{dir: true, src.dir: true}
	for _, r := range golyze.Replace {
		if modfile.IsDirectoryPath(r.New.Path) {
			own[filepath.Join(src.dir, filepath.FromSlash(r.New.Path))] = true
		}
	}
	dirs := map[string]string{}
	for dec := json.NewDecoder(bytes.NewReader(out)); dec.More(); {
		var p builtPackage
		if err := dec.Decode(&p); err != nil {
			return content{}, err
		}
		if p.Standard {
			continue
		}
		if p.Module == nil || p.Module.Dir == "" {
			return content{}, fmt.Errorf("%s has no module", p.ImportPath)
		}
		if p.Module.Dir != dir && !inDir(p.Dir, modcache) {
			files.addPackage(p.Dir, p.Module.Dir, p.EmbedFiles)
		}
		if own[p.Module.Dir] {
			continue
		}
		fmt.Fprintf(h, "%q\x00", []string{p.ImportPath, p.Module.Path, p.Module.GoVersion})
		if inDir(p.Dir, modcache) {
			fmt.Fprintf(h, "%q\x00", p.Dir)
			continue
		}
		if files := p.notGo(); len(files) > 0 {
			return content{}, fmt.Errorf("%s has files that are not Go", p.ImportPath)
		}
		dirs[p.Module.Path] = p.Module.Dir
		if err := hashFiles(h, p.Dir, slices.Concat(p.GoFiles, p.EmbedFiles)); err != nil {
			return content{}, err
		}
	}
	return content{sum: hex.EncodeToString(h.Sum(nil)), lang: lang, dirs: dirs, stamps: files}, nil
}

// hashFiles hashes files by their names in dir.
func hashFiles(h io.Writer, dir string, names []string) error {
	fmt.Fprintf(h, "%d\x00", len(names))
	for _, n := range names {
		b, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(n)))
		if err != nil {
			return err
		}
		fmt.Fprintf(h, "%q\x00%d\x00", n, len(b))
		_, _ = h.Write(b)
	}
	return nil
}

func inDir(path, dir string) bool {
	return dir != "" && strings.HasPrefix(path, dir+string(filepath.Separator))
}

func goOutput(dir string, env []string, args ...string) ([]byte, error) {
	cmd := exec.Command("go", args...)
	cmd.Dir, cmd.Env = dir, env
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("go %s: %w: %s", args[0], err, strings.TrimSpace(stderr.String()))
	}
	return out, nil
}

// takeSame links the binary of an entry in root whose Info.Same is same into dir, and
// returns the Info of that entry.
func takeSame(root, same, dir string) (Info, bool) {
	if same == "" {
		return Info{}, false
	}
	entries, _ := os.ReadDir(root)
	for _, e := range entries {
		from := filepath.Join(root, e.Name(), binFile)
		info := InfoOf(from)
		if info.Same != same {
			continue
		}
		// Another run can remove the entry now, and some file systems have no links.
		if os.Link(from, filepath.Join(dir, binFile)) == nil {
			return info, true
		}
	}
	return Info{}, false
}

// at is the Info of a binary that is taken from the build with Info i, for the same
// rules in other directories.
func (i Info) at(ruleDirs []string, dirs map[string]string) Info {
	move := mover(i.Dirs, dirs)
	lines := func(in []string) []string {
		out := slices.Clone(in)
		for j := range out {
			out[j] = move.Replace(out[j])
		}
		return out
	}
	if i.Origin == nil {
		i.Origin = &Origin{RuleDirs: i.RuleDirs, Dirs: i.Dirs}
	}
	i.RuleDirs, i.Dirs = ruleDirs, dirs
	i.Held = lines(i.Held)
	i.Stateful, i.Opening = slices.Clone(i.Stateful), slices.Clone(i.Opening)
	for j := range i.Stateful {
		i.Stateful[j].Writes = lines(i.Stateful[j].Writes)
	}
	for j := range i.Opening {
		i.Opening[j].Uses = lines(i.Opening[j].Uses)
	}
	return i
}

// Here returns text, such as the stack of a panic, with the files of the rules where
// they are in RuleDirs. The binary has the paths of the directories it was built for.
func (i Info) Here(text string) string {
	if i.Origin == nil {
		return text
	}
	return mover(i.Origin.Dirs, i.Dirs).Replace(text)
}

// mover replaces the directories of modules in from by those in to.
func mover(from, to map[string]string) *strings.Replacer {
	const slash = string(filepath.Separator)
	// The first pair that matches wins, and one module can be inside another.
	mods := slices.SortedFunc(maps.Keys(from), func(a, b string) int { return len(from[b]) - len(from[a]) })
	var pairs []string
	for _, m := range mods {
		if to[m] != "" {
			pairs = append(pairs, from[m]+slash, to[m]+slash)
		}
	}
	return strings.NewReplacer(pairs...)
}
