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
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/mod/modfile"

	"github.com/golyze/golyze/internal/cache"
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
	// fetchWait limits each download. The full build takes less.
	fetchWait = 2 * time.Minute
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

// PrebuiltWanted reads buildEnv.
func PrebuiltWanted() (bool, error) {
	switch v := os.Getenv(buildEnv); v {
	case "", "full":
		return false, nil
	case "prebuilt":
		return true, nil
	default:
		return false, fmt.Errorf("%s is %q: set it to full or prebuilt", buildEnv, v)
	}
}

// prebuilt is what a build from the packages of a release uses.
type prebuilt struct {
	toolchain string
	goroot    string   // of the user's Go
	objects   string   // the build cache of the go command
	held      *os.File // keeps objects
}

func (p *prebuilt) close() { _ = p.held.Close() }

// env is env with the Go of the release.
func (p *prebuilt) env(env []string) []string {
	return append(slices.Clip(env), "GOTOOLCHAIN="+p.toolchain)
}

// findPrebuilt downloads what is missing of the archive and of the Go that o.Release
// names. need is the go line of the build. An error says why it has to be a full
// build.
func findPrebuilt(o Options, need string, env []string) (*prebuilt, error) {
	if o.Release.Sum == "" || o.Published.Version == "" {
		return nil, errors.New("this golyze is not from the archive of a release, which alone has compiled packages")
	}
	ctx, cancel := context.WithTimeout(context.Background(), fetchWait)
	defer cancel()
	// Outside any workspace, and where no go.mod asks for another Go.
	env = append(slices.Clip(env), "GOWORK=off")
	goEnv := func(env []string, names ...string) ([]string, error) {
		cmd := exec.CommandContext(ctx, "go", append([]string{"env"}, names...)...)
		cmd.Dir, cmd.Env = string(filepath.Separator), env
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		if err != nil {
			return nil, fmt.Errorf("%w: %s", err, strings.TrimSpace(stderr.String()))
		}
		values := strings.Split(strings.TrimSuffix(strings.ReplaceAll(string(out), "\r", ""), "\n"), "\n")
		if len(values) != len(names) {
			return nil, fmt.Errorf("go env printed %q", out)
		}
		return values, nil
	}
	user, err := goEnv(env, "GOVERSION", "GOROOT")
	if err != nil {
		return nil, err
	}
	p := &prebuilt{toolchain: o.Release.Go, goroot: user[1]}
	// golyze built with a Go cannot check the standard library of a later one.
	if version.Compare(version.Lang(user[0]), version.Lang(p.toolchain)) > 0 {
		return nil, fmt.Errorf("the packages of this release are for %s, and you have %s", p.toolchain, user[0])
	}
	if version.Compare("go"+need, p.toolchain) > 0 {
		return nil, fmt.Errorf("the packages of this release are for %s, and the rules need go %s", p.toolchain, need)
	}
	var wg sync.WaitGroup
	var goErr, objectsErr error
	wg.Go(func() {
		// The go command downloads and verifies it like a module.
		got, err := goEnv(p.env(env), "GOVERSION")
		if err == nil && got[0] != p.toolchain {
			err = fmt.Errorf("the go command ran %s", got[0])
		}
		if err != nil {
			goErr = fmt.Errorf("%s, which built this release, cannot be used: %w", p.toolchain, err)
		}
	})
	wg.Go(func() { p.objects, p.held, objectsErr = fetchObjects(ctx, o) })
	wg.Wait()
	if err := errors.Join(goErr, objectsErr); err != nil {
		p.close()
		return nil, err
	}
	return p, nil
}

// ArchiveName is what release/build.sh calls the archive of a platform. It does
// not end like an archive, among which installers look for golyze itself.
func ArchiveName(goos, goarch string) string { return "golyze_" + goos + "_" + goarch + ".gocache" }

// fetchObjects returns the unpacked archive of o.Release, which stays in the cache
// until held is closed.
func fetchObjects(ctx context.Context, o Options) (dir string, held *os.File, err error) {
	sum := o.Release.Sum
	if len(sum) != sha256.Size*2 {
		return "", nil, fmt.Errorf("%q is no checksum", sum)
	}
	root := cache.Objects.In(o.CacheDir)
	entry := filepath.Join(root, sum[:32])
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
	if err := fetch(ctx, from, archive, sum); err != nil {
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
func fetch(ctx context.Context, from, to, sum string) error {
	u, err := url.Parse(from)
	if err != nil {
		return err
	}
	var body io.ReadCloser
	if u.Scheme == "file" {
		if body, err = os.Open(filepath.FromSlash(u.Path)); err != nil {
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
			DialContext:           (&net.Dialer{Timeout: 10 * time.Second}).DialContext,
			TLSHandshakeTimeout:   10 * time.Second,
			ResponseHeaderTimeout: 20 * time.Second,
		}
		defer transport.CloseIdleConnections()
		res, err := (&http.Client{Transport: transport}).Do(req)
		if err != nil {
			return err
		}
		body = res.Body
		if res.StatusCode != http.StatusOK {
			_ = body.Close()
			return fmt.Errorf("%s: %s", u.Redacted(), res.Status)
		}
	}
	defer func() { _ = body.Close() }()
	f, err := os.Create(to)
	if err != nil {
		return err
	}
	h := sha256.New()
	_, err = io.Copy(io.MultiWriter(f, h), body)
	if err := errors.Join(err, f.Close()); err != nil {
		return fmt.Errorf("%s: %w", u.Redacted(), err)
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != sum {
		return fmt.Errorf("%s has the checksum %s, not %s", u.Redacted(), got, sum)
	}
	return nil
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
		Replace *struct{ Path string }
	}
}

// flags returns what go build in dir needs for the rules in the packages mods, and
// its environment. golyze is golyze's go.mod.
func (p *prebuilt) flags(dir string, mods []string, golyze *modfile.File, env []string) (flags, flagEnv []string, err error) {
	var wg sync.WaitGroup
	var lists [2][]listedPackage
	var errs [2]error
	env = slices.Clip(env)
	for i, env := range [][]string{env, append(env, "CGO_ENABLED=0")} {
		wg.Go(func() { lists[i], errs[i] = listPackages(dir, mods, env) })
	}
	wg.Wait()
	if err := errors.Join(errs[:]...); err != nil {
		return nil, nil, err
	}
	// -v prints what is compiled.
	flags = append(slices.Clone(PrebuiltFlags), "-v")
	shared := map[string]bool{golyze.Module.Mod.Path: true}
	for _, r := range golyze.Require {
		shared[r.Mod.Path] = true
	}
	done := map[string]bool{}
	for _, l := range lists[0] {
		if l.Module == nil || done[l.Module.Path] || shared[l.Module.Path] && l.Module.Replace == nil {
			continue
		}
		done[l.Module.Path] = true
		// A rule can look for its files where runtime.Caller says that its source is.
		// One pattern for the module: one for each of 100 packages takes the go
		// command 1.5 seconds.
		flags = append(flags, "-gcflags="+l.Module.Path+"/...=-dwarf=false -trimpath=")
	}
	// -trimpath leaves runtime.GOROOT empty, which go/build and the importers of the
	// standard library go by.
	ldflags := "-ldflags=-s -w"
	if !strings.ContainsAny(p.goroot, `"'`) {
		ldflags += ` "-X=runtime.defaultGOROOT=` + p.goroot + `"`
	}
	flags = append(flags, ldflags)
	flagEnv = append(env, "GOCACHE="+p.objects, "GOCACHEPROG=")
	if sameFiles(lists[0], lists[1]) {
		// The archive has the standard library without cgo. With it, the go command
		// compiles net and what imports it. The rules must not notice.
		flagEnv = append(flagEnv, "CGO_ENABLED=0")
	}
	return flags, flagEnv, nil
}

// listPackages lists the packages outside the standard library that pkgs need.
func listPackages(dir string, pkgs, env []string) ([]listedPackage, error) {
	cmd := exec.Command("go", append([]string{"list", "-e", "-deps", "-json=ImportPath,Standard,GoFiles,CgoFiles,Module"}, pkgs...)...)
	cmd.Dir, cmd.Env = dir, env
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("go list: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	var list []listedPackage
	for dec := json.NewDecoder(bytes.NewReader(out)); dec.More(); {
		var l listedPackage
		if err := dec.Decode(&l); err != nil {
			return nil, err
		}
		if !l.Standard {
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
