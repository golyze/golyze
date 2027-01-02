package worker

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"go/version"
	"io"
	"io/fs"
	"maps"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/mod/modfile"

	"github.com/golyze/golyze/internal/cache"
	"github.com/golyze/golyze/internal/gocmd"
)

const (
	// buildEnv chooses how golyze builds itself with Go rules.
	buildEnv = "GOLYZE_RULE_BUILD"
	// urlEnv replaces releaseURL, for a mirror. Nobody has to trust it: the archive
	// has to have the checksum in the binary.
	urlEnv     = "GOLYZE_PREBUILT_URL"
	releaseURL = "https://github.com/golyze/golyze/releases/download"

	// objectsDir holds, in an entry of cache.Objects, the build cache of the go
	// command that a release offers.
	objectsDir = "gocache"
	// failedSuffix ends the name of a file beside an entry of cache.Objects. It says
	// since when the entry cannot be had.
	failedSuffix = ".failed"
	// failedFor is how long BuildAuto does not try again.
	failedFor = time.Hour

	// worthwhile is how many packages the compiled ones of a release have to spare the
	// go command, for BuildAuto to download them: that and the unpacking take as long.
	worthwhile = 100
)

// The values of buildEnv.
const (
	BuildAuto     = "auto"     // the faster one of the two others, as far as golyze can tell
	BuildPrebuilt = "prebuilt" // from the compiled packages of Options.Release where that works
	BuildFull     = "full"     // compiles everything that the go command has not compiled yet
)

// patience limits the downloads.
type patience struct {
	all     time.Duration // of the archive and Go
	connect time.Duration
	answer  time.Duration
	// after is when to give a download up that would not end within all at the speed it
	// has had. It is 0 to wait for all.
	after time.Duration
}

var (
	// asked is for a user who chose BuildPrebuilt. The full build takes less.
	asked = patience{all: 2 * time.Minute, connect: 10 * time.Second, answer: 20 * time.Second}
	// unasked is for BuildAuto, where nobody knows what golyze is waiting for.
	unasked = patience{all: 30 * time.Second, connect: 5 * time.Second, answer: 5 * time.Second, after: 5 * time.Second}
)

// prebuiltSum is the checksum of the archive for this platform. release/build.sh
// sets it when it links a release, which leaves the packages in the archive as
// they are.
var prebuiltSum string

// Release says what a released golyze needs to build Go rules from the packages
// that the release has compiled already: an archive of the go command's build
// cache, with golyze, its dependencies and the standard library. Compiled packages
// fit only the Go that compiled them, so the rules are built with that one too.
type Release struct{ Go, Sum string }

// ThisRelease is the Release of this binary. Its Sum is empty when it is none.
func ThisRelease() Release { return Release{Go: runtime.Version(), Sum: prebuiltSum} }

// RuleBuild reads buildEnv.
func RuleBuild() (string, error) {
	switch v := os.Getenv(buildEnv); v {
	case "":
		return BuildAuto, nil
	case BuildAuto, BuildPrebuilt, BuildFull:
		return v, nil
	default:
		return "", fmt.Errorf("%s is %q: set it to auto, prebuilt or full", buildEnv, v)
	}
}

// prebuilt is what a build from the packages of a release uses.
type prebuilt struct {
	toolchain string
	goroot    string   // of the user's Go
	objects   string   // the build cache of the go command
	held      *os.File // keeps objects
	// current is false when the go command has to look for a later Go than the user's
	// for a full build.
	current bool
}

func (p *prebuilt) close() { _ = p.held.Close() }

// env is env with the Go of the release.
func (p *prebuilt) env(env []string) []string {
	return append(slices.Clip(env), "GOTOOLCHAIN="+p.toolchain)
}

// archiveSettings are what release/build.sh compiles the archive with, by the
// variable of the go command: other values need other packages.
func archiveSettings() [][2]string {
	settings := [][2]string{{"GOEXPERIMENT", ""}, {"GOFIPS140", "off"}}
	switch runtime.GOARCH {
	case "amd64":
		settings = append(settings, [2]string{"GOAMD64", "v1"})
	case "arm64":
		settings = append(settings, [2]string{"GOARM64", "v8.0"})
	}
	return settings
}

// goEnv returns what go env prints for names, outside any workspace and where no
// go.mod asks for another Go.
func goEnv(ctx context.Context, env []string, names ...string) ([]string, error) {
	in := gocmd.In{Dir: string(filepath.Separator), Env: append(slices.Clip(env), "GOWORK=off")}
	out, err := in.Output(ctx, append([]string{"env"}, names...)...)
	if ctx.Err() != nil {
		return nil, context.Cause(ctx)
	}
	if err != nil {
		return nil, err
	}
	values := strings.Split(strings.TrimSuffix(strings.ReplaceAll(string(out), "\r", ""), "\n"), "\n")
	if len(values) != len(names) {
		return nil, fmt.Errorf("go env printed %q", out)
	}
	return values, nil
}

// fitting tells without the network whether the compiled packages of o.Release fit
// this environment. need is the go line of the build. An error says why it has to be
// a full build.
func fitting(o Options, need string, env []string) (*prebuilt, error) {
	if o.Release.Sum == "" || o.Published.Version == "" {
		return nil, errors.New("this golyze is not from the archive of a release, which alone has compiled packages")
	}
	settings := archiveSettings()
	names := []string{"GOVERSION", "GOROOT", "GOTOOLCHAIN"}
	for _, s := range settings {
		names = append(names, s[0])
	}
	user, err := goEnv(context.Background(), env, names...)
	if err != nil {
		return nil, err
	}
	p := &prebuilt{toolchain: o.Release.Go, goroot: user[1], current: version.Compare(user[0], "go"+need) >= 0}
	// golyze built with a Go cannot check the standard library of a later one.
	if version.Compare(version.Lang(user[0]), version.Lang(p.toolchain)) > 0 {
		return nil, fmt.Errorf("the packages of this release are for %s, and you have %s", p.toolchain, user[0])
	}
	if version.Compare("go"+need, p.toolchain) > 0 {
		return nil, fmt.Errorf("the packages of this release are for %s, and the rules need go %s", p.toolchain, need)
	}
	for i, s := range settings {
		if got := user[3+i]; got != s[1] {
			return nil, fmt.Errorf("the packages of this release are for %s=%s, and you have %s=%s", s[0], s[1], s[0], got)
		}
	}
	// Who asked for the packages has asked for their Go too.
	if choice := user[2]; o.RuleBuild == BuildAuto && user[0] != p.toolchain && choice != "auto" && !strings.HasSuffix(choice, "+auto") {
		return nil, fmt.Errorf("the packages of this release are for %s, and you have %s with GOTOOLCHAIN=%s", p.toolchain, user[0], choice)
	}
	return p, nil
}

// fetch downloads what is missing of the archive and of the Go that o.Release names.
// An error says why it has to be a full build.
func (p *prebuilt) fetch(o Options, env []string) error {
	wait := asked
	if o.RuleBuild == BuildAuto {
		wait = unasked
	}
	timeout, cancelTimeout := context.WithTimeoutCause(context.Background(), wait.all, fmt.Errorf("downloading the compiled packages of this release and its Go took longer than %s", wait.all))
	defer cancelTimeout()
	// The first of the two that fails ends the other.
	ctx, cancel := context.WithCancelCause(timeout)
	defer cancel(nil)
	var wg sync.WaitGroup
	wg.Go(func() {
		// The go command downloads and verifies it like a module.
		got, err := goEnv(ctx, p.env(env), "GOVERSION")
		if err == nil && got[0] != p.toolchain {
			err = fmt.Errorf("the go command ran %s", got[0])
		}
		if err != nil {
			cancel(fmt.Errorf("%s, which built this release, cannot be used: %w", p.toolchain, err))
		}
	})
	wg.Go(func() {
		var err error
		if p.objects, p.held, err = fetchObjects(ctx, o, wait); err != nil {
			cancel(err)
		}
	})
	wg.Wait()
	err := context.Cause(ctx)
	// Those of other releases are of no use anymore.
	root := filepath.Dir(objectsEntry(o))
	old, _ := fs.Glob(os.DirFS(root), "*"+failedSuffix)
	for _, name := range old {
		_ = os.Remove(filepath.Join(root, name))
	}
	if err != nil {
		p.close()
		_ = os.WriteFile(objectsEntry(o)+failedSuffix, nil, 0o644)
	}
	return err
}

// ArchiveName is what release/build.sh calls the archive of a platform. It does
// not end like an archive, among which installers look for golyze itself.
func ArchiveName(goos, goarch string) string { return "golyze_" + goos + "_" + goarch + ".gocache" }

// objectsEntry is where the unpacked archive of o.Release is kept.
func objectsEntry(o Options) string {
	return filepath.Join(cache.Objects.In(o.CacheDir), o.Release.Sum[:min(32, len(o.Release.Sum))])
}

// fetchObjects returns the unpacked archive of o.Release, which stays in the cache
// until held is closed.
func fetchObjects(ctx context.Context, o Options, wait patience) (dir string, held *os.File, err error) {
	sum := o.Release.Sum
	if len(sum) != sha256.Size*2 {
		return "", nil, fmt.Errorf("%q is no checksum", sum)
	}
	entry := objectsEntry(o)
	root := filepath.Dir(entry)
	dir = filepath.Join(entry, objectsDir)
	if held, ok := cache.HoldDir(entry, objectsDir); ok {
		return dir, held, nil
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		return "", nil, err
	}
	tmp, err := cache.MkdirTemp(root)
	if err != nil {
		return "", nil, err
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	base := os.Getenv(urlEnv)
	if base == "" {
		base = releaseURL
	}
	from, err := url.JoinPath(base, o.Published.Version, ArchiveName(runtime.GOOS, runtime.GOARCH))
	if err != nil {
		return "", nil, err
	}
	archive := filepath.Join(tmp, "archive")
	if err := fetch(ctx, from, archive, sum, wait); err != nil {
		return "", nil, fmt.Errorf("the compiled packages of this release cannot be used: %w", err)
	}
	if err := unzip(archive, filepath.Join(tmp, objectsDir)); err != nil {
		return "", nil, fmt.Errorf("unpacking the compiled packages of this release: %w", err)
	}
	if err := os.Remove(archive); err != nil {
		return "", nil, err
	}
	renameErr := os.Rename(tmp, entry)
	// Another run may have been first.
	held, ok := cache.HoldDir(entry, objectsDir)
	if !ok {
		return "", nil, cmpErr(renameErr, "the compiled packages are gone from the cache")
	}
	return dir, held, nil
}

func cmpErr(err error, or string) error {
	if err == nil {
		err = errors.New(or)
	}
	return err
}

// fetch downloads a file that has to have the checksum sum.
func fetch(ctx context.Context, from, to, sum string, wait patience) error {
	u, err := url.Parse(from)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	var body io.ReadCloser
	var size int64
	if u.Scheme == "file" {
		if body, size, err = openFile(ctx, filepath.FromSlash(u.Path)); err != nil {
			return err
		}
	} else {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, from, nil)
		if err != nil {
			return err
		}
		// A network that drops packets should not hold a run up.
		transport := &http.Transport{
			Proxy:                 http.ProxyFromEnvironment,
			DialContext:           (&net.Dialer{Timeout: wait.connect}).DialContext,
			TLSHandshakeTimeout:   wait.connect,
			ResponseHeaderTimeout: wait.answer,
		}
		defer transport.CloseIdleConnections()
		res, err := (&http.Client{Transport: transport}).Do(req)
		if err != nil {
			return err
		}
		body, size = res.Body, res.ContentLength
		if res.StatusCode != http.StatusOK {
			_ = body.Close()
			return fmt.Errorf("%s: %s", u.Redacted(), res.Status)
		}
	}
	defer func() { _ = body.Close() }()
	if wait.after > 0 {
		counted := &countingBody{ReadCloser: body}
		body = counted
		defer time.AfterFunc(wait.after, func() {
			if n := counted.n.Load(); float64(n)*float64(wait.all) < float64(size)*float64(wait.after) {
				cancel(fmt.Errorf("it would take longer than %s: %d of %d bytes came in %s", wait.all, n, size, wait.after))
			}
		}).Stop()
	}
	f, err := os.Create(to)
	if err != nil {
		return err
	}
	h := sha256.New()
	_, err = io.Copy(io.MultiWriter(f, h), body)
	if err := errors.Join(err, f.Close()); err != nil {
		if ctx.Err() != nil {
			err = context.Cause(ctx)
		}
		return fmt.Errorf("%s: %w", u.Redacted(), err)
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != sum {
		return fmt.Errorf("%s has the checksum %s, not %s", u.Redacted(), got, sum)
	}
	return nil
}

// openFile opens a file for as long as ctx lasts, and returns its size. Nothing ends a
// system call that waits for a network share or a named pipe, so a goroutine makes
// these calls, and is left behind when ctx ends first.
func openFile(ctx context.Context, name string) (io.ReadCloser, int64, error) {
	r, w := io.Pipe()
	context.AfterFunc(ctx, func() { _ = r.CloseWithError(context.Cause(ctx)) })
	type result struct {
		size int64
		err  error
	}
	opened := make(chan result, 1)
	go func() {
		f, err := os.Open(name)
		if err != nil {
			opened <- result{err: err}
			return
		}
		defer func() { _ = f.Close() }()
		fi, err := f.Stat()
		if err != nil {
			opened <- result{err: err}
			return
		}
		opened <- result{size: fi.Size()}
		_, err = io.Copy(w, f)
		_ = w.CloseWithError(err)
	}()
	select {
	case o := <-opened:
		return r, o.size, o.err
	case <-ctx.Done():
		return nil, 0, fmt.Errorf("%s: %w", name, context.Cause(ctx))
	}
}

// countingBody counts what is read of a download.
type countingBody struct {
	io.ReadCloser
	n atomic.Int64
}

func (b *countingBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	b.n.Add(int64(n))
	return n, err
}

func unzip(archive, dir string) error {
	z, err := zip.OpenReader(archive)
	if err != nil {
		return err
	}
	defer func() { _ = z.Close() }()
	var next atomic.Int64
	var wg sync.WaitGroup
	errs := make([]error, runtime.GOMAXPROCS(0))
	for i := range errs {
		wg.Go(func() {
			for n := next.Add(1) - 1; n < int64(len(z.File)) && errs[i] == nil; n = next.Add(1) - 1 {
				errs[i] = unzipFile(z.File[n], dir)
			}
		})
	}
	wg.Wait()
	return errors.Join(errs...)
}

func unzipFile(f *zip.File, dir string) error {
	name, err := filepath.Localize(f.Name)
	if err != nil {
		return err
	}
	name = filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		return err
	}
	r, err := f.Open()
	if err != nil {
		return err
	}
	defer func() { _ = r.Close() }()
	w, err := os.Create(name)
	if err != nil {
		return err
	}
	_, err = io.Copy(w, r)
	return errors.Join(err, w.Close())
}

// PrebuiltFlags are the flags that release/build.sh compiles the archive with. The
// go command finds a package there only with the same ones. -trimpath makes it look
// past the directories of the module cache, of golyze's source and of Go.
var PrebuiltFlags = []string{"-trimpath", "-gcflags=all=-dwarf=false"}

type listedPackage struct {
	ImportPath        string
	Standard          bool
	GoFiles, CgoFiles []string
	Module            *struct {
		Path    string
		Dir     string
		Replace *struct{ Path string }
	}
}

// flags returns what go build in dir needs for the rules in the packages mods, and
// its environment. golyze is golyze's go.mod.
func (p *prebuilt) flags(dir string, mods []string, golyze *modfile.File, env []string) (flags, flagEnv []string, err error) {
	list, cgo, err := listWithCgo(dir, mods, env)
	if err != nil {
		return nil, nil, err
	}
	env = slices.Clip(env)
	// -v prints what is compiled.
	flags = append(slices.Clone(PrebuiltFlags), "-v")
	shared := sharedModules(golyze)
	dirs := map[string]string{} // of the modules that are not shared
	for _, l := range list {
		if l.Module != nil && (!shared[l.Module.Path] || l.Module.Replace != nil) {
			dirs[l.Module.Path] = l.Module.Dir
		}
	}
	// Where the copies are that are compiled: this -trimpath takes the place of the go
	// command's own, which has the originals for them.
	copies := filepath.Join(dir, snapshotDir)
	if !trimmable(copies) {
		return nil, nil, fmt.Errorf("the compiler cannot be given the directory %q", copies)
	}
	// The last pattern that matches a package counts, and one module can be below another.
	for _, mod := range slices.Sorted(maps.Keys(dirs)) {
		// A rule can look for its files where runtime.Caller says that its source is, so
		// -trimpath must not apply. Empty, it would do for the compiler, but the go
		// command would then take a package that it compiled in another checkout.
		at := dirs[mod]
		if at == "" || !trimmable(at) {
			return nil, nil, fmt.Errorf("the compiler cannot be given the directory %q", at)
		}
		// One pattern for the module: one for each of 100 packages takes the go
		// command 1.5 seconds.
		flags = append(flags, "-gcflags="+mod+`/...=-dwarf=false "-trimpath=`+copies+at+"=>"+at+";"+at+"=>"+at+`"`)
	}
	// -trimpath leaves runtime.GOROOT empty, which go/build and the importers of the
	// standard library go by.
	ldflags := "-ldflags=-s -w"
	if !strings.ContainsAny(p.goroot, `"'`) {
		ldflags += ` "-X=runtime.defaultGOROOT=` + p.goroot + `"`
	}
	flags = append(flags, ldflags)
	flagEnv = append(env, "GOCACHE="+p.objects, "GOCACHEPROG=")
	if !cgo {
		// The archive has the standard library without cgo. With it, the go command
		// compiles net and what imports it. The rules must not notice.
		flagEnv = append(flagEnv, "CGO_ENABLED=0")
	}
	return flags, flagEnv, nil
}

// trimmable reports whether dir can be in the compiler's -trimpath.
func trimmable(dir string) bool {
	return !strings.ContainsAny(dir, `"';`) && !strings.Contains(dir, "=>")
}

// listWithCgo lists the packages outside the standard library that pkgs need, and
// reports whether they need cgo: without it, the go command selects other files.
func listWithCgo(dir string, pkgs, env []string) (list []listedPackage, cgo bool, err error) {
	var wg sync.WaitGroup
	var lists [2][]listedPackage
	var errs [2]error
	env = slices.Clip(env)
	for i, env := range [][]string{env, append(env, "CGO_ENABLED=0")} {
		wg.Go(func() { lists[i], errs[i] = listPackages(dir, pkgs, env) })
	}
	wg.Wait()
	return lists[0], !sameFiles(lists[0], lists[1]), errors.Join(errs[:]...)
}

// listPackages lists the packages that pkgs need, without those of the standard library
// except plugin, which does nothing without cgo.
func listPackages(dir string, pkgs, env []string) ([]listedPackage, error) {
	out, err := gocmd.In{Dir: dir, Env: env}.Output(context.Background(), append([]string{"list", "-e", "-deps", "-json=ImportPath,Standard,GoFiles,CgoFiles,Module"}, pkgs...)...)
	if err != nil {
		return nil, err
	}
	var list []listedPackage
	for dec := json.NewDecoder(bytes.NewReader(out)); dec.More(); {
		var l listedPackage
		if err := dec.Decode(&l); err != nil {
			return nil, err
		}
		if !l.Standard || l.ImportPath == "plugin" {
			list = append(list, l)
		}
	}
	return list, nil
}

func sameFiles(a, b []listedPackage) bool {
	files := func(list []listedPackage) map[string][]string {
		m := map[string][]string{}
		for _, l := range list {
			m[l.ImportPath] = slices.Concat(l.GoFiles, []string{"cgo:"}, l.CgoFiles)
		}
		return m
	}
	x, y := files(a), files(b)
	if len(x) != len(y) {
		return false
	}
	for path, f := range x {
		if g, ok := y[path]; !ok || !slices.Equal(f, g) {
			return false
		}
	}
	return true
}

// sharedModules are the modules with packages in the archive of a release. golyze is
// golyze's go.mod.
func sharedModules(golyze *modfile.File) map[string]bool {
	shared := map[string]bool{golyze.Module.Mod.Path: true}
	for _, r := range golyze.Require {
		shared[r.Mod.Path] = true
	}
	return shared
}

// spared returns how many packages less the go command compiles for the main package
// in dir with those of the release than in a full build with flags, which finds in
// the user's build cache what it compiled before. It is negative when that has more
// of what the rules need than the release.
func (p *prebuilt) spared(dir string, golyze *modfile.File, env, flags []string) (n int, err error) {
	if !p.current {
		// The full build would run another Go. One that is not on this machine yet has
		// compiled nothing here, and this must not download it.
		env = append(slices.Clip(env), "GOPROXY=off")
	}
	// With -json=Stale and the like, the go command leaves out embedded files, and takes
	// the packages that have some for stale.
	const format = "{{.Stale}} {{.Standard}} {{with .Module}}{{.Path}} {{with .Replace}}replaced{{end}}{{end}}"
	args := slices.Concat([]string{"list", "-e", "-deps", "-f", format}, flags, []string{"."})
	listed, err := gocmd.In{Dir: dir, Env: env}.RunClean(args...) // it makes the directory of a build
	if err != nil {
		return 0, err
	}
	shared := sharedModules(golyze)
	own := map[string]bool{} // golyze's go.mod has them in a directory
	for _, r := range golyze.Replace {
		own[r.Old.Path] = true
	}
	for line := range strings.Lines(string(listed.Stdout)) {
		f := strings.Fields(line)
		stale := f[0] == "true"
		inRelease := f[1] == "true" || len(f) > 2 && shared[f[2]] && (len(f) == 3 || own[f[2]])
		switch {
		case inRelease && stale:
			n++
		case !inRelease && !stale:
			n--
		}
	}
	return n, nil
}

// worth returns why BuildAuto takes a full build, although the packages of the
// release fit: it is no slower, or they could not be had lately. flags are those of
// the full build.
func (p *prebuilt) worth(o Options, dir string, golyze *modfile.File, env, flags []string) error {
	if fi, err := os.Stat(objectsEntry(o) + failedSuffix); err == nil {
		if since := time.Since(fi.ModTime()); since >= 0 && since < failedFor {
			return fmt.Errorf("the compiled packages of this release could not be had %s ago", since.Round(time.Second))
		}
	}
	n, err := p.spared(dir, golyze, env, flags)
	if err != nil {
		if !p.current {
			return nil // nothing is there
		}
		return err
	}
	least := worthwhile
	if cache.UseDir(objectsEntry(o), objectsDir) {
		least = 1
	}
	if n < least {
		return errors.New("the build cache of the go command has most packages already")
	}
	return nil
}

// rulesFault reports whether a build from the packages of a release failed at a
// package of the rules, given in own by import path of their modules, and at no
// other: a full build would say the same.
func rulesFault(said string, own []string) bool {
	found := false
	for line := range strings.Lines(said) {
		pkg, ok := strings.CutPrefix(strings.TrimSpace(line), "# ")
		if !ok {
			continue
		}
		if !slices.ContainsFunc(own, func(m string) bool { return inModule(pkg, m) }) {
			return false
		}
		found = true
	}
	return found
}

// withoutPackages leaves out of what go build -v said the packages that it compiled.
func withoutPackages(said string) (rest string, compiled []string) {
	var b strings.Builder
	compiled = []string{} // not nil, also when the build cache had them all
	for line := range strings.Lines(said) {
		// Others have a space: they say what is downloaded, or what is wrong.
		if path := strings.TrimSpace(line); path != "" && !strings.Contains(path, " ") {
			compiled = append(compiled, path)
			continue
		}
		b.WriteString(line)
	}
	return b.String(), compiled
}
