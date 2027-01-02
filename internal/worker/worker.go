// Package worker builds golyze with a repository's Go rules.
//
// Go rules live in a Go module of their own in .golyze/rules, which exports
// its analyzers as `var Analyzers []*analysis.Analyzer`. golyze generates a
// main package that passes them to golyzemain.Main, builds it in a workspace
// with golyze's own module and every rule module in effect (minimal version
// selection combines their requirements, as go.work does), and keeps the
// binary by a key over golyze's build, the user's Go with its settings, and the
// files of each rule module and of what it uses outside the module cache (see
// readInputs). The rules then
// run in the same process, driver and cache as built-in rules.
package worker

import (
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
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"golang.org/x/mod/modfile"
	"golang.org/x/mod/semver"

	"github.com/golyze/golyze/internal/cache"
	"github.com/golyze/golyze/internal/gocmd"
	"github.com/golyze/golyze/internal/load"
	"github.com/golyze/golyze/internal/pathname"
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
	// Once says why no later run finds the binary, and is empty for others.
	Once string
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
	if i.Once != "" {
		how += "; for this run alone: " + i.Once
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
	b, err := identified(o, nil)
	if err != nil {
		return "", err
	}
	if bin := b.cached(); bin != "" {
		return bin, nil
	}
	// The stamps cost a run that finds its binary more than they are worth.
	if b, err = settled(o); err != nil {
		return "", err
	}
	if bin := b.cached(); bin != "" {
		return bin, nil
	}
	// Only now: a binary in the cache needs neither the source nor the network.
	defer sayIfSlow(o)()
	if err := b.readSource(); err != nil {
		return "", err
	}
	if err := os.MkdirAll(b.root, 0o755); err != nil {
		return "", err
	}
	// Renamed to dir once complete, since another run can build the same
	// binary at the same time.
	tmp, held, err := cache.MkdirHeld(b.root)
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
	if b.real, err = filepath.EvalSymlinks(tmp); err != nil {
		return "", err
	}
	b.tmp = tmp
	if err := b.generate(); err != nil {
		return "", err
	}
	before, incomparable := b.content()
	if incomparable == nil {
		for _, key := range b.keys {
			if from, ok := takeSame(b.root, before.same(key == b.preKey, o.Release), b.real); ok {
				from.Version = o.Version
				return b.store(from.at(o.RuleDirs, before.dirs), key)
			}
		}
	}
	key, err := b.compile()
	if err != nil {
		return "", err
	}
	b.compare(before, incomparable, key == b.preKey)
	return b.store(b.info, key)
}

// builder builds one binary, for Build.
type builder struct {
	o     Options
	mods  []string        // the paths of the rule modules
	files []*modfile.File // the go.mod files of the rule modules, and then golyze's
	env   []string        // for the go command
	info  Info

	inputs *inputs
	// seen are the stamps of the inputs, from before they were read.
	seen *stamps

	// root has the binaries, each in the directory of its key. keys are those of the
	// binaries that will do: fullKey is that of a build from source, and preKey that of
	// one with the packages of the release.
	root            string
	keys            []string
	fullKey, preKey string

	src    source
	golyze *modfile.File
	goLine string // of go.mod and go.work
	// tmp is the directory of the build, and real the same without links.
	tmp, real string

	exits []string // see rulescan.Result
}

// identified returns a builder with the keys for what the rules are now.
func identified(o Options, seen *stamps) (*builder, error) {
	b := &builder{o: o, seen: seen, info: Info{RuleDirs: o.RuleDirs, SourceDir: o.SourceDir, BuildID: o.BuildID, Version: o.Version, Published: o.Published, Release: o.Release}}
	return b, b.identify()
}

// settled is identified with stamps that tell of every later change, where the file
// system can.
func settled(o Options) (*builder, error) {
	b, err := identified(o, newStamps())
	if err == nil && b.seen.wait > 0 {
		time.Sleep(b.seen.wait)
		b, err = identified(o, newStamps())
	}
	return b, err
}

// edited says what has changed since b was identified, and is empty when nothing has.
func (b *builder) edited() string {
	now, err := identified(b.o, newStamps())
	if err != nil {
		return err.Error()
	}
	if why := now.seen.changed(b.seen); why != "" {
		return why
	}
	if now.fullKey != b.fullKey {
		return "the rules or a setting of the go command changed during the build"
	}
	return ""
}

// cached is the path of a binary that will do, or "" when the cache has none.
func (b *builder) cached() string {
	for _, key := range b.keys {
		if dir := filepath.Join(b.root, key); cache.UseDir(dir, binFile) {
			return filepath.Join(dir, binFile)
		}
	}
	return ""
}

// identify reads the rule modules and sets the keys.
func (b *builder) identify() error {
	h := sha256.New()
	fmt.Fprintf(h, "worker\x00%s\x00%s\x00%q\x00", b.o.BuildID, b.o.SourceDir, b.o.Published)
	var rules []ruleModule
	replaced := map[string][]string{}
	for _, dir := range b.o.RuleDirs {
		if b.seen != nil {
			b.seen.add(filepath.Join(dir, "go.mod"))
		}
		mf, err := readMod(dir)
		if err != nil {
			return err
		}
		b.files = append(b.files, mf)
		b.mods = append(b.mods, mf.Module.Mod.Path)
		rules = append(rules, ruleModule{path: mf.Module.Mod.Path, dir: dir})
		for m, dirs := range replacedDirs(mf, dir) {
			replaced[m] = append(replaced[m], dirs...)
		}
	}
	// The binary numbers the modules in this order, which readInputs does
	// not tell apart.
	fmt.Fprintf(h, "modules\x00%q\x00", b.mods)
	// The binary runs here, whatever system the run is about.
	b.env = append(envOrCurrent(b.o.Env), "GOOS="+runtime.GOOS, "GOARCH="+runtime.GOARCH)
	settings := settingsOf(b.env)
	var err error
	if b.inputs, err = readInputs(rules, replaced, settings, b.seen); err != nil {
		return err
	}
	b.inputs.hash(h)
	fmt.Fprintf(h, "go\x00%q\x00%q\x00", userGo(b.env), settings.ofBuild())
	b.root = cache.Worker.In(b.o.CacheDir)
	b.fullKey = hex.EncodeToString(h.Sum(nil))[:32]
	// Both binaries stay in the cache, to compare them.
	fmt.Fprintf(h, "prebuilt\x00%q\x00", b.o.Release)
	b.preKey = hex.EncodeToString(h.Sum(nil))[:32]
	for _, key := range []*string{&b.fullKey, &b.preKey} {
		*key = keyHere(b.root, *key)
	}
	b.keys = []string{b.fullKey}
	switch b.o.RuleBuild {
	case BuildPrebuilt:
		b.keys = []string{b.preKey}
	case BuildAuto:
		b.keys = []string{b.preKey, b.fullKey}
	}
	b.info.Modules = b.mods
	return nil
}

// readSource finds the source of golyze.
func (b *builder) readSource() error {
	var err error
	b.src, err = findSource(b.o, b.env)
	if err != nil && b.o.RuleBuild == BuildPrebuilt {
		// The user's Go can be too old for golyze's source.
		if pre, unfit := fitting(b.o, goVersion(b.files), b.env); unfit == nil {
			if again, e := findSource(b.o, pre.env(b.env)); e == nil {
				b.src, err = again, nil
			}
		}
	}
	if err != nil {
		return err
	}
	b.golyze, err = readMod(b.src.dir)
	if err != nil {
		return err
	}
	b.files = append(b.files, b.golyze)
	return nil
}

// generate writes the module of the binary, and the workspace that has it.
func (b *builder) generate() error {
	var imports, lists, counts strings.Builder
	for i, m := range b.mods {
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
	b.goLine = "go " + goVersion(b.files) + "\n\n"
	generated := map[string]string{
		"main.go": main,
		"go.mod":  "module golyze.local/worker\n\n" + b.goLine,
		"go.work": b.goLine + "use (\n\t" + quote(b.real) + "\n\t" + quote(b.src.dir) + "\n" + useLines(b.o.RuleDirs) + ")\n" + replaceLines(b.src.replaced),
	}
	for name, content := range generated {
		if err := os.WriteFile(filepath.Join(b.real, name), []byte(content), 0o644); err != nil {
			return err
		}
	}
	if err := b.inputs.writeSnapshot(b.real); err != nil {
		return err
	}
	// The worker module requires nothing itself: the workspace provides
	// golyze and the rule modules, whose own go.sum files pin the rest.
	b.env = append(b.env, "GOWORK="+filepath.Join(b.real, "go.work"), "GOFLAGS=-mod=readonly")
	return nil
}

func (b *builder) content() (content, error) {
	return contentOf(b.o, b.real, b.src, b.mods, b.goLine, b.golyze, b.env)
}

// flags are those of a build from source. The main package has no profile of its own,
// which golyze's command is optimized with. A cache inside the user's repository would
// otherwise have the go command ask git for a revision that says nothing about golyze,
// and git refuses a checkout of another user.
func (b *builder) flags() []string {
	return []string{"-buildvcs=false", "-overlay=" + filepath.Join(b.real, overlayFile), "-pgo=" + filepath.Join(b.src.dir, "cmd", "golyze", "default.pgo")}
}

// withoutCgo is env for a build that needs no C library. That of macOS is part of the
// system, and used without cgo too.
func withoutCgo(env []string) []string {
	if runtime.GOOS == "darwin" {
		return env
	}
	return append(slices.Clip(env), "CGO_ENABLED=0")
}

// fullEnv is the environment of a build from source. With cgo, the binary would run only
// on systems with the C library of this one, while others can use the same cache.
func (b *builder) fullEnv() []string {
	if runtime.GOOS == "darwin" {
		return b.env
	}
	// After an error, the build says what is wrong with the rules.
	if _, cgo, err := listWithCgo(b.real, b.mods, b.env); err != nil || cgo {
		return b.env
	}
	return withoutCgo(b.env)
}

// goBuild runs go build, and returns what it said.
func (b *builder) goBuild(env []string, flags ...string) (string, error) {
	args := slices.Concat([]string{"build"}, b.flags(), flags, []string{"-o", binFile, "."})
	r, err := gocmd.In{Dir: b.real, Env: env}.RunClean(args...)
	if failed, ok := errors.AsType[*gocmd.Error](err); ok {
		err = failed.Err // the caller shows what go said
	}
	return b.inputs.originals(r.Stderr, b.real), err
}

// prebuilt returns the packages of the release, or why the build does not use them. The
// caller closes them.
func (b *builder) prebuilt() (*prebuilt, error) {
	pre, err := fitting(b.o, goVersion(b.files), b.env)
	if err != nil {
		return nil, err
	}
	if b.o.RuleBuild == BuildAuto {
		if err := pre.worth(b.o, b.real, b.golyze, withoutCgo(b.env), b.flags()); err != nil {
			return nil, err
		}
	}
	if err := pre.fetch(b.o, b.env); err != nil {
		return nil, err
	}
	return pre, nil
}

// compile builds the binary, looks at the source of the rules beside that, and returns
// the key of the binary.
func (b *builder) compile() (key string, err error) {
	var pre *prebuilt
	var inFull error // why
	env := b.env
	if b.o.RuleBuild == BuildAuto || b.o.RuleBuild == BuildPrebuilt {
		if pre, inFull = b.prebuilt(); inFull == nil {
			defer pre.close()
			env = pre.env(env)
		}
	}
	scanned := make(chan bool)
	go func() {
		defer close(scanned)
		b.scan(env)
	}()
	said := ""
	broken := false // the rules, whichever way they are built
	if pre != nil {
		var flags, flagEnv []string
		if flags, flagEnv, err = pre.flags(b.real, b.mods, b.golyze, env); err == nil {
			said, err = b.goBuild(flagEnv, flags...)
			said, b.info.Compiled = withoutPackages(said)
			if err != nil {
				broken = rulesFault(said, b.mods)
				err = fmt.Errorf("%w\n%s", err, strings.TrimSpace(said))
			}
		}
		inFull = err
	}
	key = b.preKey
	if !broken && (pre == nil || inFull != nil) {
		// When it is the rules that do not build, this says so.
		said, err = b.goBuild(b.fullEnv())
		b.info.Compiled = nil
		if inFull != nil {
			b.info.InFull = inFull.Error()
		}
		if b.o.RuleBuild != BuildPrebuilt {
			key = b.fullKey
		} else if err == nil && inFull != nil && b.o.InFull != nil {
			b.o.InFull(inFull)
		}
	}
	if err != nil {
		for i, dir := range b.o.RuleDirs {
			if err := wrongPackage(dir, fmt.Sprintf("rules%d.Analyzers", i), said); err != nil {
				return "", err
			}
		}
		if err := needsLaterGo("building golyze with the Go rules of "+strings.Join(b.o.RuleDirs, ", "), said); err != nil {
			return "", err
		}
		return "", fmt.Errorf("building golyze with the Go rules of %s failed:\n%s%s", strings.Join(b.o.RuleDirs, ", "), strings.TrimSpace(said), ownCopy(b.golyze, b.files, said))
	}
	<-scanned
	if len(b.exits) > 0 {
		return "", fmt.Errorf("the Go rules of %s can end the run as if it had passed:\n%s\nreturn an error from Run instead, which is reported with the rule and the package", strings.Join(b.o.RuleDirs, ", "), strings.Join(b.exits, "\n"))
	}
	return key, nil
}

// scan notes what the source says of the rules.
func (b *builder) scan(env []string) {
	res, err := rulescan.Scan(load.Options{Dir: b.real, Patterns: b.mods, Env: env})
	if err != nil {
		why := fmt.Sprintf("the source could not be checked: %v", err)
		res = rulescan.Result{Held: []string{why}, Stateful: rulescan.AllStateful(b.mods, why)}
		b.info.Alone = why
	}
	b.info.Follows, b.info.Held, b.info.Stateful, b.info.Opening = res.Follows, res.Held, res.Stateful, res.Opening
	b.exits = res.Exits
	if len(res.Located) > 0 {
		b.info.Alone = res.Located[0]
	}
}

// compare notes whether other directories with the same rules can use the binary. before
// is the content that was compared before the build, or incomparable why there is none.
func (b *builder) compare(before content, incomparable error, prebuilt bool) {
	b.info.Dirs = before.dirs
	if incomparable != nil {
		b.info.Alone = incomparable.Error()
	}
	if b.info.Alone == "" {
		// The go command read the files some time after contentOf did.
		if after, err := b.content(); err != nil || after.sum != before.sum {
			b.info.Alone = "the rules changed during the build"
		} else {
			b.info.Alone = after.stamps.touched(before.stamps)
		}
	}
	if b.info.Alone == "" {
		if b.info.Same = before.same(prebuilt, b.o.Release); b.info.Same == "" {
			b.info.Alone = "its Go is another one than that of the release"
		}
	}
}

// store puts the binary into the cache.
func (b *builder) store(info Info, key string) (string, error) {
	// The key is that of the rules from before the build, which another run would take
	// the binary for after the edit is undone.
	if info.Once = b.edited(); info.Once != "" {
		key = cache.TempName()
		if info.Origin == nil {
			info.Same, info.Alone = "", info.Once
		}
	}
	if err := errors.Join(os.RemoveAll(filepath.Join(b.real, snapshotDir)), os.RemoveAll(filepath.Join(b.real, overlayFile))); err != nil {
		return "", err
	}
	encoded, err := json.Marshal(info)
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(b.real, infoFile), encoded, 0o644); err != nil {
		return "", err
	}
	dir := filepath.Join(b.root, key)
	if err := os.Rename(b.tmp, dir); err != nil && !cache.UseDir(dir, binFile) {
		// What is there has lost its binary.
		if err := errors.Join(os.RemoveAll(dir), os.Rename(b.tmp, dir)); err != nil {
			return "", err
		}
	}
	cache.Worker.KeepLast(b.o.CacheDir, key, Kept)
	return filepath.Join(dir, binFile), nil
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
// from, by the path of the module. There can be one for each version, and only go knows
// which version a build has.
func replacedDirs(mf *modfile.File, dir string) map[string][]string {
	dirs := map[string][]string{}
	for _, r := range mf.Replace {
		if r.New.Version == "" { // a directory
			to := filepath.FromSlash(r.New.Path)
			to = pathname.In(pathname.Real(dir), to)
			dirs[r.Old.Path] = append(dirs[r.Old.Path], to)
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
		fmt.Fprintf(&b, "\t%s\n", quote(pathname.Real(d)))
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

// ruleFiles lists go.mod, go.sum and every Go file under dir. golangci-lint
// module plugins returned stale results when their key missed the source
// in subdirectories.
//
// The names start with dir also when it is a symbolic link: a binary knows the
// rule directories it was built for, so two links to one directory need two.
//
// Unless seen is nil, it gets the stamps of the directories.
func ruleFiles(dir string, seen *stamps) ([]string, error) {
	var names []string
	// WalkDir does not go into a root that is a symbolic link.
	real := pathname.Real(dir)
	err := filepath.WalkDir(real, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path != real && (strings.HasPrefix(d.Name(), ".") || d.Name() == "testdata") {
				return filepath.SkipDir
			}
			if seen != nil {
				seen.add(path)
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
