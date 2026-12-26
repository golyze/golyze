package worker

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"go/build"
	"go/version"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"

	"golang.org/x/mod/semver"
)

// KitEnv names a kit. EXPERIMENT.
//
// A kit is what golyze needs to link itself with Go rules without the toolchain of
// the user: Go's compiler and linker, and golyze, its dependencies and the standard
// library, compiled by them. Only the packages of the rules are compiled. The go
// command of the user, of any version, finds and downloads their modules.
//
// The rules can need a later version of a module than golyze has. Theirs is then
// linked beside golyze's, under another path, and an adapter turns the analyzers of
// one golang.org/x/tools into those of the other.
const KitEnv = "GOLYZE_EXPERIMENT_KIT"

// IsolatedPrefix starts the path of a package that golyze has in another version.
const IsolatedPrefix = "golyze.rules/"

// Kit is kit.json.
type Kit struct {
	Go       string
	Packages map[string]KitPackage
}

// KitPackage is a compiled package.
type KitPackage struct {
	File            string
	Standard        bool
	Module, Version string
	Imports         []string
}

// errKit means that the kit cannot build the rules, and the go command has to.
type errKit struct{ why string }

func (e *errKit) Error() string { return "the kit cannot build the Go rules: " + e.why }

const analysisPath = "golang.org/x/tools/go/analysis"

type rulePackage struct {
	path, link string // link is the path that the linker knows it by
	dir        string
	lang       string
	files      []string
	embed      *build.Package
	imports    []string
	out        string
	done       chan struct{}
	err        error
}

type kitBuild struct {
	kit    Kit
	dir    string // of the kit
	tmp    string
	listed map[string]listedPackage
	mods   map[string]*rulePackage
	// reused has whether a package of the kit serves the rules.
	reused map[string]bool
	order  []*rulePackage
}

type listedPackage struct {
	ImportPath, Dir string
	Standard        bool
	Module          *struct{ Path, Version, GoVersion string }
}

// usableKit returns the directory of the kit, unpacked when it is an archive, or
// nothing when the user has a later Go than the kit. A golyze of the kit's Go could
// not check the standard library of that one.
func usableKit(kit, cacheDir string, env []string) (string, error) {
	if strings.HasSuffix(kit, ".zip") {
		dir, err := unpackObjects(kit, cacheDir)
		if err != nil {
			return "", err
		}
		for _, tool := range []string{"compile", "link"} {
			if err := os.Chmod(filepath.Join(dir, tool), 0o755); err != nil {
				return "", err
			}
		}
		kit = dir
	}
	cmd := exec.Command("go", "env", "GOVERSION")
	cmd.Env = env
	out, err := cmd.Output()
	if err != nil {
		return "", err
	}
	if v := strings.TrimSpace(string(out)); version.Compare(version.Lang(v), version.Lang(runtime.Version())) > 0 {
		return "", nil
	}
	return kit, nil
}

// buildWithKit builds bin from main and the rules of one module.
func buildWithKit(kitDir, tmp, bin, main string, ruleDirs, rulePaths, env []string) error {
	if len(ruleDirs) != 1 {
		return &errKit{"several rule modules"} // not in the experiment
	}
	ruleDir := ruleDirs[0]
	if err := os.Mkdir(tmp, 0o755); err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	b := &kitBuild{dir: kitDir, tmp: tmp, listed: map[string]listedPackage{}, mods: map[string]*rulePackage{}, reused: map[string]bool{}}
	data, err := os.ReadFile(filepath.Join(kitDir, "kit.json"))
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, &b.kit); err != nil {
		return err
	}
	cmd := exec.Command("go", append([]string{"list", "-e", "-deps", "-json=ImportPath,Dir,Standard,Module"}, rulePaths...)...)
	cmd.Dir = ruleDir
	cmd.Env = append(slices.Clip(env), "GOWORK=off", "GOFLAGS=-mod=readonly", "CGO_ENABLED=0")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("%w\n%s", err, stderr.String())
	}
	for dec := json.NewDecoder(bytes.NewReader(out)); dec.More(); {
		var p listedPackage
		if err := dec.Decode(&p); err != nil {
			return err
		}
		b.listed[p.ImportPath] = p
	}
	for _, p := range rulePaths {
		if err := b.add(p); err != nil {
			return err
		}
	}
	cfg := b.cfgOf([]string{"github.com/golyze/golyze/golyzemain"})
	sources := map[string]string{"main.go": main}
	cfg += b.cfgOf(rulePaths)
	if b.mods[analysisPath] != nil {
		// Two versions of the package: main takes the rules through the adapter.
		sources["main.go"] = strings.Replace(main, "slices.Concat(", "adapt(", 1)
		sources["main.go"] = strings.Replace(sources["main.go"], "\t\"slices\"\n", "", 1)
		sources["adapt.go"] = adapterSource
		cfg += b.cfgOf([]string{analysisPath}) // the rules'
		cfg = strings.Replace(cfg, "importmap "+analysisPath+"=", "importmap "+IsolatedPrefix+analysisPath+"=", 1)
		cfg += "packagefile " + analysisPath + "=" + filepath.Join(b.dir, b.kit.Packages[analysisPath].File) + "\n"
	}
	for _, std := range []string{"os", "slices", "flag", "go/types", "go/token", "reflect"} {
		cfg += "packagefile " + std + "=" + filepath.Join(b.dir, b.kit.Packages[std].File) + "\n"
	}
	sem := make(chan struct{}, runtime.GOMAXPROCS(0))
	var wg sync.WaitGroup
	for _, p := range b.order {
		wg.Go(func() {
			defer close(p.done)
			for _, imp := range p.imports {
				if q := b.mods[imp]; q != nil {
					<-q.done
					if q.err != nil {
						p.err = errors.New("an import failed")
						return
					}
				}
			}
			sem <- struct{}{}
			defer func() { <-sem }()
			p.err = b.compile(p)
		})
	}
	var files []string
	for name, src := range sources {
		file := filepath.Join(tmp, name)
		if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
			return err
		}
		files = append(files, file)
	}
	wg.Wait()
	var errs []error
	for _, p := range b.order {
		if p.err != nil {
			errs = append(errs, p.err)
		}
	}
	if len(errs) > 0 {
		return errors.Join(errs...)
	}
	mainCfg, mainOut := filepath.Join(tmp, "main.cfg"), filepath.Join(tmp, "main.a")
	if err := os.WriteFile(mainCfg, []byte(cfg), 0o644); err != nil {
		return err
	}
	if err := b.tool("compile", append([]string{"-p", "main", "-o", mainOut, "-complete", "-pack", "-dwarf=false", "-importcfg", mainCfg, "-trimpath", tmp + "=>golyze.local/worker"}, files...)...); err != nil {
		return err
	}
	var link strings.Builder
	for _, path := range slices.Sorted(maps.Keys(b.kit.Packages)) {
		fmt.Fprintf(&link, "packagefile %s=%s\n", path, filepath.Join(b.dir, b.kit.Packages[path].File))
	}
	for _, p := range b.order {
		fmt.Fprintf(&link, "packagefile %s=%s\n", p.link, p.out)
	}
	linkCfg := filepath.Join(tmp, "link.cfg")
	if err := os.WriteFile(linkCfg, []byte(link.String()), 0o644); err != nil {
		return err
	}
	return b.tool("link", "-s", "-w", "-buildmode=exe", "-importcfg", linkCfg, "-o", bin, mainOut)
}

// serves reports whether the package path of the kit is what the rules ask for:
// of the version that go would select together with golyze, with all it imports.
func (b *kitBuild) serves(path string) bool {
	if ok, known := b.reused[path]; known {
		return ok
	}
	k, ok := b.kit.Packages[path]
	if ok && !k.Standard {
		l := b.listed[path]
		// An import that the rules' version does not have is not listed.
		if l.ImportPath != "" && l.Module != nil {
			ok = l.Module.Version != "" && k.Version != "" && semver.Compare(l.Module.Version, k.Version) <= 0
		}
		for _, imp := range k.Imports {
			ok = ok && (imp == "C" || imp == "unsafe" || b.serves(imp))
		}
	}
	b.reused[path] = ok
	return ok
}

func (b *kitBuild) add(path string) error {
	if path == "unsafe" || b.mods[path] != nil || b.serves(path) {
		return nil
	}
	l, ok := b.listed[path]
	if !ok || l.Dir == "" {
		return &errKit{"no package " + path}
	}
	if l.Standard {
		return &errKit{"the standard library of " + b.kit.Go + " has no " + path}
	}
	// The files for the kit's Go, which can be others than for the user's.
	ctxt := build.Default
	ctxt.CgoEnabled, ctxt.GOOS, ctxt.GOARCH, ctxt.BuildTags = false, runtime.GOOS, runtime.GOARCH, nil
	bp, err := ctxt.ImportDir(l.Dir, 0)
	if err != nil {
		return &errKit{err.Error()}
	}
	if len(bp.SFiles) > 0 {
		return &errKit{path + " has assembly"}
	}
	p := &rulePackage{path: path, link: path, dir: l.Dir, embed: bp, done: make(chan struct{})}
	if _, both := b.kit.Packages[path]; both {
		p.link = IsolatedPrefix + path
	}
	if l.Module != nil && l.Module.GoVersion != "" {
		p.lang = l.Module.GoVersion
	}
	for _, f := range bp.GoFiles {
		p.files = append(p.files, filepath.Join(l.Dir, f))
	}
	b.mods[path] = p
	for _, imp := range bp.Imports {
		if imp == "unsafe" || imp == "C" {
			continue
		}
		if err := b.add(imp); err != nil {
			return err
		}
		p.imports = append(p.imports, imp)
	}
	p.out = filepath.Join(b.tmp, fmt.Sprintf("p%d.a", len(b.order)))
	b.order = append(b.order, p)
	return nil
}

// cfgOf is the importcfg for importing paths.
func (b *kitBuild) cfgOf(paths []string) string {
	var w strings.Builder
	for _, path := range paths {
		if p := b.mods[path]; p != nil {
			if p.link != path {
				fmt.Fprintf(&w, "importmap %s=%s\n", path, p.link)
			}
			fmt.Fprintf(&w, "packagefile %s=%s\n", p.link, p.out)
		} else {
			fmt.Fprintf(&w, "packagefile %s=%s\n", path, filepath.Join(b.dir, b.kit.Packages[path].File))
		}
	}
	return w.String()
}

func (b *kitBuild) compile(p *rulePackage) error {
	cfg := strings.TrimSuffix(p.out, ".a") + ".cfg"
	if err := os.WriteFile(cfg, []byte(b.cfgOf(p.imports)), 0o644); err != nil {
		return err
	}
	args := []string{"-p", p.link, "-o", p.out, "-complete", "-pack", "-dwarf=false", "-importcfg", cfg, "-trimpath", p.dir + "=>" + p.path}
	if p.lang != "" {
		f := strings.SplitN(p.lang, ".", 3)
		if len(f) >= 2 {
			args = append(args, "-lang=go"+f[0]+"."+digits(f[1]))
		}
	}
	if len(p.embed.EmbedPatterns) > 0 {
		file := strings.TrimSuffix(p.out, ".a") + ".embed"
		if err := writeEmbed(file, p.dir, p.embed.EmbedPatterns); err != nil {
			return &errKit{p.path + ": " + err.Error()}
		}
		args = append(args, "-embedcfg", file)
	}
	files := slices.Clone(p.files)
	for i, name := range files {
		src, err := os.ReadFile(name)
		if err != nil {
			return err
		}
		if !bytes.Contains(src, []byte("//go:linkname ")) {
			continue
		}
		// A directive names the package by its path in the binary. The line keeps its number.
		changed := linkname.ReplaceAllFunc(src, func(line []byte) []byte {
			f := strings.Fields(string(line))
			dot := strings.LastIndex(f[2], ".")
			if q := b.mods[f[2][:max(dot, 0)]]; q != nil {
				f[2] = q.link + f[2][dot:]
			}
			return []byte(strings.Join(f, " "))
		})
		files[i] = fmt.Sprintf("%s.%d.go", strings.TrimSuffix(p.out, ".a"), i)
		if err := os.WriteFile(files[i], changed, 0o644); err != nil {
			return err
		}
	}
	return b.tool("compile", append(args, files...)...)
}

var linkname = regexp.MustCompile(`(?m)^//go:linkname +\S+ +\S+`)

// writeEmbed writes what the compiler reads about the files that a package embeds.
func writeEmbed(file, dir string, patterns []string) error {
	cfg := struct {
		Patterns map[string][]string
		Files    map[string]string
	}{map[string][]string{}, map[string]string{}}
	for _, pattern := range patterns {
		glob, all := strings.CutPrefix(pattern, "all:")
		names, err := filepath.Glob(filepath.Join(dir, filepath.FromSlash(glob)))
		if err != nil || len(names) == 0 {
			return fmt.Errorf("pattern %s matches no files", pattern)
		}
		for _, top := range names {
			err := filepath.WalkDir(top, func(path string, d fs.DirEntry, err error) error {
				if err != nil {
					return err
				}
				if path != top && !all && (d.Name()[0] == '.' || d.Name()[0] == '_') {
					if d.IsDir() {
						return filepath.SkipDir
					}
					return nil
				}
				if d.IsDir() {
					if _, err := os.Stat(filepath.Join(path, "go.mod")); err == nil && path != dir {
						return filepath.SkipDir
					}
					return nil
				}
				rel, err := filepath.Rel(dir, path)
				if err != nil {
					return err
				}
				rel = filepath.ToSlash(rel)
				cfg.Files[rel] = path
				cfg.Patterns[pattern] = append(cfg.Patterns[pattern], rel)
				return nil
			})
			if err != nil {
				return err
			}
		}
	}
	data, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	return os.WriteFile(file, data, 0o644)
}

func digits(s string) string {
	end := strings.IndexFunc(s, func(r rune) bool { return r < '0' || r > '9' })
	return cmp.Or(s[:max(end, 0)], s)
}

func (b *kitBuild) tool(name string, args ...string) error {
	cmd := exec.Command(filepath.Join(b.dir, name), args...)
	cmd.Env = append(os.Environ(), "GOROOT=", "GOOS="+runtime.GOOS, "GOARCH="+runtime.GOARCH, "GOEXPERIMENT=", "GOAMD64=", "GOARM64=")
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s: %w\n%s", name, err, out)
	}
	return nil
}
