// Package worker builds golyze with a repository's Go rules.
//
// Go rules live in a Go module of their own in .golyze/rules, which exports
// its analyzers as `var Analyzers []*analysis.Analyzer`. golyze generates a
// main package that passes them to golyzemain.Main, builds it in a workspace
// with golyze's own module and every rule module in effect (minimal version
// selection combines their requirements, as go.work does), and keeps the
// binary by a key over golyze's build and the files of each rule module and
// of what it uses outside the module cache (see hashInputs). The rules then
// run in the same process, driver and cache as built-in rules.
package worker

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"go/parser"
	"go/token"
	"go/version"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"golang.org/x/mod/modfile"
	"golang.org/x/mod/semver"

	"github.com/golyze/golyze/internal/cache"
	"github.com/golyze/golyze/internal/load"
	"github.com/golyze/golyze/internal/rulescan"
)

const (
	binFile = "golyze"
	// infoFile holds, next to a binary, its Info.
	infoFile = "info.json"
)

// Kept is how many binaries stay in the cache. Only tests change it.
var Kept = 10

// Info is what a golyze built with Go rules knows of its build.
type Info struct {
	RuleDirs []string
	// Held, Follows, Stateful and Opening are what rulescan.Scan says of the rules.
	Held    []string
	Follows rulescan.Follows
	// Modules are the import paths of the modules in RuleDirs, by which Stateful
	// and Opening name them.
	Modules  []string
	Stateful []rulescan.Stateful
	Opening  []rulescan.Opening
	// To build golyze with other rules as this one was.
	SourceDir, BuildID string
	// Version is that of the golyze that built this one, which go does not know here.
	Version   string
	Published Published
	Release   Release
	// Compiled are the packages that a build from the packages of Release compiled. It
	// is nil for a full build, and InFull says why it was one.
	Compiled []string
	InFull   string
	// Dirs are the directories of the modules that the binary has from outside the
	// module cache, by path. Origin is nil when it was built for them.
	Dirs   map[string]string
	Origin *Origin
	// Same is equal for builds that differ in nothing but Dirs. It is empty when only
	// RuleDirs can use the binary, and Alone says why.
	Same, Alone string
}

// Build says how the binary was built, for the log.
func (i Info) Build() string {
	how := "built in full"
	switch {
	case i.Compiled != nil:
		how = fmt.Sprintf("built from the compiled packages of %s, with %s; packages compiled: %d", i.Published.Version, i.Release.Go, len(i.Compiled))
	case i.InFull != "":
		how += ": " + i.InFull
	}
	switch {
	case i.Origin != nil:
		// First, since nothing was built for this directory.
		how = fmt.Sprintf("taken from %s, which has the same rules, and %s", strings.Join(i.Origin.RuleDirs, ", "), how)
	case i.Alone != "":
		how += "; not for other directories with the same rules: " + i.Alone
	}
	return how
}

// Options for a build.
type Options struct {
	CacheDir  string   // where binaries are kept
	RuleDirs  []string // rule directories that hold a go.mod
	SourceDir string   // golyze's module root; empty to download the source of Published
	Published Published
	RuleBuild string // BuildAuto, BuildPrebuilt or, also when empty, BuildFull
	Release   Release
	BuildID   string          // identifies the running golyze build
	Version   string          // what the running golyze says that it is
	InFull    func(why error) // told when a build with BuildPrebuilt was a full one all the same
	Env       []string        // environment for the go command; nil is the current one
	Log       io.Writer       // where to say why the first build of a release takes long; nil for nowhere
}

// Build returns the path of the golyze binary with the rules in o.RuleDirs,
// building it when the cache has none. Another run can remove the binary at any
// time, when it stores one more than Kept; see Hold. The binary of other directories
// with the same rules is taken from there where that makes no difference to them.
func Build(o Options) (string, error) {
	h := sha256.New()
	fmt.Fprintf(h, "worker\x00%s\x00%s\x00%q\x00", o.BuildID, o.SourceDir, o.Published)
	var files []*modfile.File
	var mods []string
	var rules []ruleModule
	replaced := map[string]string{}
	for _, dir := range o.RuleDirs {
		mf, err := readMod(dir)
		if err != nil {
			return "", err
		}
		files = append(files, mf)
		mods = append(mods, mf.Module.Mod.Path)
		rules = append(rules, ruleModule{path: mf.Module.Mod.Path, dir: dir})
		maps.Copy(replaced, replacedDirs(mf, dir))
	}
	// The binary numbers the modules in this order, which hashInputs does
	// not tell apart.
	fmt.Fprintf(h, "modules\x00%q\x00", mods)
	// The binary runs here, whatever system the run is about.
	env := append(envOrCurrent(o.Env), "GOOS="+runtime.GOOS, "GOARCH="+runtime.GOARCH)
	if err := hashInputs(h, rules, replaced, env); err != nil {
		return "", err
	}
	root := cache.Worker.In(o.CacheDir)
	fullKey := hex.EncodeToString(h.Sum(nil))[:32]
	// Both binaries stay in the cache, to compare them.
	fmt.Fprintf(h, "prebuilt\x00%q\x00", o.Release)
	preKey := hex.EncodeToString(h.Sum(nil))[:32]
	keys := []string{fullKey}
	switch o.RuleBuild {
	case BuildPrebuilt:
		keys = []string{preKey}
	case BuildAuto:
		keys = []string{preKey, fullKey}
	}
	for _, key := range keys {
		if dir := filepath.Join(root, key); cache.UseDir(dir, binFile) {
			return filepath.Join(dir, binFile), nil
		}
	}
	// Only now: a binary in the cache needs neither the source nor the network.
	defer sayIfSlow(o)()
	src, err := findSource(o, env)
	if err != nil && o.RuleBuild == BuildPrebuilt {
		// The user's Go can be too old for golyze's source.
		if pre, unfit := fitting(o, goVersion(files), env); unfit == nil {
			if again, e := findSource(o, pre.env(env)); e == nil {
				src, err = again, nil
			}
		}
	}
	if err != nil {
		return "", err
	}
	golyze, err := readMod(src.dir)
	if err != nil {
		return "", err
	}
	files = append(files, golyze)
	if err := os.MkdirAll(root, 0o755); err != nil {
		return "", err
	}
	// Renamed to dir once complete, since another run can build the same
	// binary at the same time.
	tmp, held, err := cache.MkdirHeld(root)
	if err != nil {
		return "", err
	}
	defer func() { _ = held.Close() }()
	defer func() { _ = os.RemoveAll(tmp) }()
	if err := os.Chmod(tmp, 0o755); err != nil {
		return "", err
	}
	// The go command compares the working directory with the workspace's
	// paths after resolving symbolic links (macOS's /var is one).
	real, err := filepath.EvalSymlinks(tmp)
	if err != nil {
		return "", err
	}
	var imports, lists, counts strings.Builder
	for i, m := range mods {
		fmt.Fprintf(&imports, "\trules%d %q\n", i, m)
		fmt.Fprintf(&lists, "rules%d.Analyzers, ", i)
		fmt.Fprintf(&counts, "len(rules%d.Analyzers), ", i)
	}
	main := fmt.Sprintf(`// Code generated by golyze. DO NOT EDIT.

package main

import (
	"os"
	"slices"

	"github.com/golyze/golyze/golyzemain"
%s)

func main() {
	golyzemain.RuleModules(%s)
	os.Exit(golyzemain.Main(os.Args[1:], os.Stdout, os.Stderr, slices.Concat(%s)))
}
`, imports.String(), counts.String(), lists.String())
	goLine := "go " + goVersion(files) + "\n\n"
	generated := map[string]string{
		"main.go": main,
		"go.mod":  "module golyze.local/worker\n\n" + goLine,
		"go.work": goLine + "use (\n\t" + quote(real) + "\n\t" + quote(src.dir) + "\n" + useLines(o.RuleDirs) + ")\n" + replaceLines(src.replaced),
	}
	for name, content := range generated {
		if err := os.WriteFile(filepath.Join(real, name), []byte(content), 0o644); err != nil {
			return "", err
		}
	}
	// The worker module requires nothing itself: the workspace provides
	// golyze and the rule modules, whose own go.sum files pin the rest.
	flags := "-mod=readonly"
	env = append(env, "GOWORK="+filepath.Join(real, "go.work"), "GOFLAGS="+flags)
	info := Info{RuleDirs: o.RuleDirs, Modules: mods, SourceDir: o.SourceDir, BuildID: o.BuildID, Version: o.Version, Published: o.Published, Release: o.Release}
	store := func(info Info, key string) (string, error) {
		encoded, err := json.Marshal(info)
		if err != nil {
			return "", err
		}
		if err := os.WriteFile(filepath.Join(real, infoFile), encoded, 0o644); err != nil {
			return "", err
		}
		dir := filepath.Join(root, key)
		if err := os.Rename(tmp, dir); err != nil && !cache.UseDir(dir, binFile) {
			// What is there has lost its binary.
			if err := errors.Join(os.RemoveAll(dir), os.Rename(tmp, dir)); err != nil {
				return "", err
			}
		}
		cache.Worker.KeepLast(o.CacheDir, key, Kept)
		return filepath.Join(dir, binFile), nil
	}
	fullEnv := env
	contentNow := func() (content, error) { return contentOf(o, real, src, mods, goLine, golyze, fullEnv) }
	before, incomparable := contentNow()
	if incomparable == nil {
		for _, key := range keys {
			if from, ok := takeSame(root, before.same(key == preKey, o.Release), real); ok {
				from.Version = o.Version
				return store(from.at(o.RuleDirs, before.dirs), key)
			}
		}
	}
	fullFlags := []string{"-buildvcs=false", "-pgo=" + filepath.Join(src.dir, "cmd", "golyze", "default.pgo")}
	var pre *prebuilt
	var inFull error // why
	if o.RuleBuild == BuildAuto || o.RuleBuild == BuildPrebuilt {
		pre, inFull = fitting(o, goVersion(files), env)
		if inFull == nil && o.RuleBuild == BuildAuto {
			inFull = pre.worth(o, real, golyze, env, fullFlags)
		}
		if inFull == nil {
			inFull = pre.fetch(o, env)
		}
		if inFull == nil {
			defer pre.close()
			env = pre.env(env)
		} else {
			pre = nil
		}
	}
	scanned := make(chan bool)
	go func() {
		defer close(scanned)
		res, err := rulescan.Scan(load.Options{Dir: real, Patterns: mods, Env: env})
		if err != nil {
			why := fmt.Sprintf("the source could not be checked: %v", err)
			res = rulescan.Result{Held: []string{why}, Stateful: rulescan.AllStateful(mods, why)}
			info.Alone = why
		}
		info.Follows, info.Held, info.Stateful, info.Opening = res.Follows, res.Held, res.Stateful, res.Opening
		if len(res.Located) > 0 {
			info.Alone = res.Located[0]
		}
	}()
	// The main package has no profile of its own, which golyze's command is
	// optimized with. A cache inside the user's repository would otherwise have
	// the go command ask git for a revision that says nothing about golyze, and
	// git refuses a checkout of another user.
	var out bytes.Buffer
	build := func(env []string, flags ...string) error {
		out.Reset()
		args := slices.Concat([]string{"build"}, fullFlags, flags, []string{"-o", binFile, "."})
		cmd := exec.Command("go", args...)
		cmd.Dir, cmd.Env, cmd.Stdout, cmd.Stderr = real, env, &out, &out
		return cmd.Run()
	}
	said := ""
	broken := false // the rules, whichever way they are built
	if pre != nil {
		var flags, flagEnv []string
		if flags, flagEnv, err = pre.flags(real, mods, golyze, env); err == nil {
			err = build(flagEnv, flags...)
			said, info.Compiled = withoutPackages(out.String())
			if err != nil {
				broken = rulesFault(said, mods)
				err = fmt.Errorf("%w\n%s", err, strings.TrimSpace(said))
			}
		}
		inFull = err
	}
	key := preKey
	if !broken && (pre == nil || inFull != nil) {
		// When it is the rules that do not build, this says so.
		err = build(fullEnv)
		said, info.Compiled = out.String(), nil
		if inFull != nil {
			info.InFull = inFull.Error()
		}
		if o.RuleBuild != BuildPrebuilt {
			key = fullKey
		} else if err == nil && inFull != nil && o.InFull != nil {
			o.InFull(inFull)
		}
	}
	if err != nil {
		for i, dir := range o.RuleDirs {
			if err := wrongPackage(dir, fmt.Sprintf("rules%d.Analyzers", i), said); err != nil {
				return "", err
			}
		}
		return "", fmt.Errorf("building golyze with the Go rules of %s failed:\n%s%s", strings.Join(o.RuleDirs, ", "), strings.TrimSpace(said), ownCopy(golyze, files, said))
	}
	<-scanned
	info.Dirs = before.dirs
	if incomparable != nil {
		info.Alone = incomparable.Error()
	}
	if info.Alone == "" {
		// The go command read the files some time after contentOf did.
		if after, err := contentNow(); err != nil || after.sum != before.sum {
			info.Alone = "the rules changed during the build"
		} else {
			info.Alone = after.stamps.touched(before.stamps)
		}
	}
	if info.Alone == "" {
		if info.Same = before.same(key == preKey, o.Release); info.Same == "" {
			info.Alone = "its Go is another one than that of the release"
		}
	}
	return store(info, key)
}

// wrongPackage says what is wrong with the package of a rule module that did not
// build, when that is nothing that its author can tell from what the go command said
// about the main package here. list is how that one names the rules.
func wrongPackage(dir, list, said string) error {
	const want = "`var Analyzers = []*analysis.Analyzer{...}`"
	files, _ := fs.Glob(os.DirFS(dir), "*.go")
	files = slices.DeleteFunc(files, func(f string) bool { return strings.HasSuffix(f, "_test.go") })
	if len(files) == 0 {
		return fmt.Errorf("%s has no Go files: the package there has to declare the rules, as %s", dir, want)
	}
	mains := 0
	for _, file := range files {
		if f, _ := parser.ParseFile(token.NewFileSet(), filepath.Join(dir, file), nil, parser.PackageClauseOnly); f != nil && f.Name != nil && f.Name.Name == "main" {
			mains++
		}
	}
	switch {
	case mains == len(files):
		return fmt.Errorf("%s has package main, which nothing can import: give the package another name, such as rules, and declare the rules there, as %s", dir, want)
	case strings.Contains(said, "undefined: "+list):
		return fmt.Errorf("the package in %s does not declare Analyzers, which golyze takes the rules from: declare it there, as %s", dir, want)
	case strings.Contains(said, list+" (") || strings.Contains(said, list+")"):
		return fmt.Errorf("Analyzers in %s is no list of analyzers, which golyze takes the rules from: declare it as %s\n%s", dir, want, strings.TrimSpace(said)) //golyze:ignore staticcheck/ST1005 Analyzers is the name of a variable
	}
	return nil
}

// ownCopy says that golyze has a copy of a module in place of the one that the
// rules require, when that can be why they did not build: they import a package
// that the copy leaves out, or require a later version.
func ownCopy(golyze *modfile.File, rules []*modfile.File, said string) string {
	versions := func(f *modfile.File, m string) (out []string) {
		for _, r := range f.Require {
			if r.Mod.Path == m {
				out = append(out, r.Mod.Version)
			}
		}
		return out
	}
	var b strings.Builder
	for _, r := range golyze.Replace {
		m := r.Old.Path
		has := versions(golyze, m)
		if !modfile.IsDirectoryPath(r.New.Path) || len(has) == 0 {
			continue
		}
		later := slices.ContainsFunc(rules, func(f *modfile.File) bool {
			return slices.ContainsFunc(versions(f, m), func(v string) bool { return semver.Compare(v, has[0]) > 0 })
		})
		if later || strings.Contains(said, "package "+m+"/") {
			fmt.Fprintf(&b, "\ngolyze builds Go rules with its own copy of %s %s, whatever version they require, and leaves out the packages that it does not use itself", m, has[0])
		}
	}
	return b.String()
}

func readMod(dir string) (*modfile.File, error) {
	path := filepath.Join(dir, "go.mod")
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	// ParseLax leaves out the replace directives.
	mf, err := modfile.Parse(path, data, nil)
	if err != nil {
		return nil, err
	}
	if mf.Module == nil {
		return nil, fmt.Errorf("%s: no module line", path)
	}
	return mf, nil
}

// replacedDirs has the directories that the go.mod of the module in dir takes modules
// from, by the path of the module.
func replacedDirs(mf *modfile.File, dir string) map[string]string {
	dirs := map[string]string{}
	for _, r := range mf.Replace {
		if r.New.Version == "" { // a directory
			to := filepath.FromSlash(r.New.Path)
			if !filepath.IsAbs(to) {
				to = filepath.Join(realDir(dir), to)
			}
			dirs[r.Old.Path] = to
		}
	}
	return dirs
}

// goVersion returns the highest go line of the modules. The go command
// refuses a workspace whose go line is below that of a module it uses.
func goVersion(mods []*modfile.File) string {
	highest := "1.16" // what the go command assumes without a go line
	for _, m := range mods {
		if m.Go != nil && version.Compare("go"+m.Go.Version, "go"+highest) > 0 {
			highest = m.Go.Version
		}
	}
	return highest
}

// InfoOf returns the Info of the binary bin. Its Held says why the findings of
// the rules may depend on more than the cutoffs know (see rulescan.Scan), and
// is empty when they do not.
func InfoOf(bin string) Info {
	var info Info
	b, err := os.ReadFile(filepath.Join(filepath.Dir(bin), infoFile))
	if err == nil {
		err = json.Unmarshal(b, &info)
	}
	if err != nil {
		return Info{Held: []string{fmt.Sprintf("the result of checking the source is missing: %v", err)}}
	}
	return info
}

func quote(s string) string { return fmt.Sprintf("%q", s) }

func useLines(dirs []string) string {
	var b strings.Builder
	for _, d := range dirs {
		fmt.Fprintf(&b, "\t%s\n", quote(realDir(d)))
	}
	return b.String()
}

// replaceLines says where golyze's go.mod finds modules. Those of go.work win
// over the replace directives of the modules in use.
func replaceLines(dirs map[string]string) string {
	var b strings.Builder
	for _, mod := range slices.Sorted(maps.Keys(dirs)) {
		fmt.Fprintf(&b, "\nreplace %s => %s\n", mod, quote(dirs[mod]))
	}
	return b.String()
}

// realDir returns dir without symbolic links, as go.work names a rule module
// and as the go command resolves the relative paths in its go.mod.
func realDir(dir string) string {
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		return real
	}
	return dir
}

// ruleFiles lists go.mod, go.sum and every Go file under dir. golangci-lint
// module plugins returned stale results when their key missed the source
// in subdirectories.
//
// The names start with dir also when it is a symbolic link: a binary knows the
// rule directories it was built for, so two links to one directory need two.
func ruleFiles(dir string) ([]string, error) {
	var names []string
	// WalkDir does not go into a root that is a symbolic link.
	real := realDir(dir)
	err := filepath.WalkDir(real, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path != real && (strings.HasPrefix(d.Name(), ".") || d.Name() == "testdata") {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(path, ".go") || d.Name() == "go.mod" || d.Name() == "go.sum" {
			names = append(names, filepath.Join(dir, strings.TrimPrefix(path, real)))
		}
		return nil
	})
	return names, err
}

func envOrCurrent(env []string) []string {
	if env == nil {
		return os.Environ()
	}
	return env
}
