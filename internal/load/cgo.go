package load

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/golyze/golyze/internal/cache"
	"github.com/golyze/golyze/internal/pathname"
	"github.com/golyze/golyze/internal/tempdir"
)

type cgoInfo struct {
	files     []string // absolute paths of the files that import "C"
	cflags    []string // from #cgo CFLAGS
	cppflags  []string // from #cgo CPPFLAGS
	pkgConfig []string // from #cgo pkg-config
}

// chooseCgo sets RunsCgo. A package of the standard library that is only
// imported has `import "C"` faked, which needs no C compiler: its API exposes
// no C types. The fake leaves expressions in function bodies without a type, on
// which rules crash, so a package to lint cannot have it. Nor can one of cmd,
// where the API of the packages that test cgo has C types.
func chooseCgo(g *Graph, o Options) {
	linted := map[string]bool{}
	for _, p := range g.Packages {
		if p.Target && !o.Dependencies || strings.HasPrefix(p.PkgPath, "cmd/") {
			linted[p.PkgPath] = true
		}
	}
	for _, p := range g.Packages {
		p.RunsCgo = p.Cgo && (!p.Standard || linted[p.PkgPath])
	}
}

// compileCgo replaces the files of packages that use cgo with the files
// cgo generates, so they type-check exactly: a faked `import "C"` gives C
// constants no value, and code that uses them in a dependency's API breaks
// (map keys built from them collide). Those without RunsCgo keep their files.
//
// The generated files are kept under Options.CgoDir by the hash of their
// inputs, with the headers that the C compiler read, and used while those are
// unchanged. Without CgoDir they are in a directory that StopCgo removes.
// For packages not there, two ways produce them and the first to
// finish wins: `go list -compiled` is quick when the Go build cache holds
// the package's cgo step, but otherwise compiles and links all of its C
// code (8 seconds for mattn/go-sqlite3); the cgo tool alone writes only the
// Go side, though it still runs the C compiler over the headers (4 seconds
// for go-gl's OpenGL bindings). Whichever wins is stored, so the next run
// does neither.
//
// A package for which the C compiler or the cgo tool fails keeps its files and
// gets CgoErrors, as does one with a flag that the go command refuses or for which
// pkg-config fails.
func compileCgo(ctx context.Context, g *Graph, o Options, spec *speculation) error {
	defer spec.stop()
	var pkgs []*Package
	seen := map[string]bool{}
	for _, p := range g.Packages {
		if p.RunsCgo && !seen[p.PkgPath] {
			seen[p.PkgPath] = true
			pkgs = append(pkgs, p)
		}
	}
	if len(pkgs) == 0 {
		return nil
	}
	o.cgoStart = time.Now()
	if spec != nil {
		o.cgoStart = spec.start
	}
	o, err := editedCgo(o, pkgs)
	if err != nil {
		return err
	}
	root := o.CgoDir
	if root == "" {
		if root, g.removeCgo, err = tempdir.MakeIn(o.TempDir, "golyze-cgo-"); err != nil {
			return err
		}
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	done := map[string][]string{}
	stored := map[string][]Header{}
	problems, rejected := map[string]string{}, map[string]string{}
	var missing []*cgoJob
	var unsure []*Package
	pkgs = slices.DeleteFunc(pkgs, func(p *Package) bool {
		// The go command and the cgo tool start in the directory, so a
		// package whose files are all new cannot be compiled, and must not
		// fail the run.
		_, err := os.Stat(p.Dir)
		if errors.Is(err, fs.ErrNotExist) {
			problems[p.PkgPath] = "cgo: cannot run before a file of the package is saved"
			return true
		}
		return false
	})
	jobs, err := cgoJobs(ctx, g, o, root, pkgs)
	if err != nil {
		return err
	}
	for _, j := range jobs {
		switch {
		case j.rejected != "":
			rejected[j.p.PkgPath] = j.rejected
		case j.unsure:
			unsure = append(unsure, j.p)
		case cache.UseDir(j.dir, "done"):
			headers, whole := storedHeaders(j.dir)
			if whole && SameHeaders(headers) {
				done[j.p.PkgPath], stored[j.p.PkgPath] = j.files, headers
				break
			}
			// The headers have changed, which go's cache does not notice.
			if scan := j.scan; whole && scan != nil {
				j.scan = sync.OnceValue(func() headerScan {
					s := scan()
					s.goMayBeOlder = true
					return s
				})
			}
			fallthrough
		default:
			missing = append(missing, j)
		}
	}
	if len(unsure) > 0 {
		l, err := listCompiled(ctx, o, pkgPaths(unsure), false, func() {})
		if err == nil {
			err = l.relist(ctx, o, unsure)
		}
		if err != nil {
			return err
		}
		maps.Copy(done, l.files)
		maps.Copy(problems, l.problems)
		maps.Copy(rejected, l.rejected)
	}
	if len(missing) > 0 {
		if o.CgoDir != "" {
			// Only here: made again later, a temporary one would outlive the signal
			// that removed it. Without the directory, the files that go gives do.
			_ = os.MkdirAll(root, 0o755)
		}
		c, err := raceCgo(ctx, g, o, root, missing, spec)
		if err != nil {
			return err
		}
		maps.Copy(done, c.files)
		maps.Copy(problems, c.problems)
		maps.Copy(rejected, c.rejected)
	}
	apply(g, done)
	setHeaders(g, root, jobs, done, stored)
	for _, p := range g.Packages {
		if !p.RunsCgo || p.built.Compiled {
			continue
		}
		if text := rejected[p.PkgPath]; text != "" && problems[p.PkgPath] == "" {
			p.built.CgoErrors = []CgoError{{Msg: rejection(p, text)}}
		} else {
			p.built.CgoErrors = cgoErrors(p, o.Dir, problems[p.PkgPath])
		}
	}
	return nil
}

// setHeaders records on the packages that have files of cgo's the headers that
// those files are of.
func setHeaders(g *Graph, root string, jobs []*cgoJob, done map[string][]string, stored map[string][]Header) {
	scans := map[string]headerScan{}
	for _, j := range jobs {
		files := done[j.p.PkgPath]
		if len(files) == 0 {
			continue // cgo failed, and the package has no results to keep
		}
		if headers, ok := stored[j.p.PkgPath]; ok {
			scans[j.p.PkgPath] = headerScan{headers: headers, ok: true}
			continue
		}
		var s headerScan
		if j.scan != nil {
			s = j.scan()
		}
		// go's cache can hold files from before a header changed.
		if s.goMayBeOlder && !pathname.Within(root, files[0]) {
			s.ok = false
		}
		scans[j.p.PkgPath] = s
	}
	for _, p := range g.Packages {
		if s, ok := scans[p.PkgPath]; ok && p.RunsCgo {
			p.built.Headers, p.built.HeadersUnknown = s.headers, !s.ok
		}
	}
}

// editedCgo adds the Options.Edited files of the packages that use cgo to the
// overlay: cgo compiles from it, and the go command must see that a file no
// longer imports "C".
func editedCgo(o Options, pkgs []*Package) (Options, error) {
	overlay := maps.Clone(o.overlay)
	dirs := map[string]bool{}
	for _, p := range pkgs {
		dirs[p.Dir] = true
	}
	for name, at := range o.Edited {
		if !dirs[filepath.Dir(name)] {
			continue
		}
		b, err := os.ReadFile(at)
		if err != nil {
			return o, err
		}
		if overlay == nil {
			overlay = map[string][]byte{}
		}
		overlay[name] = b
	}
	o.overlay = overlay
	return o, nil
}

// compiled is what cgo made of some packages, by package path: the Go files
// to check, or what it says is wrong. A package can have both, when only the
// C code that the Go files do not need is at fault.
type compiled struct {
	files    map[string][]string
	problems map[string]string
	// rejected is what the go command says when it ran neither the cgo tool nor
	// the C compiler: it refuses a flag, or pkg-config fails. See rejection.
	rejected map[string]string
}

func newCompiled() *compiled {
	return &compiled{files: map[string][]string{}, problems: map[string]string{}, rejected: map[string]string{}}
}

// inOrder returns the options for a run in which the cgo tool takes the files of a
// package one by one. Without, it takes GOMAXPROCS of them at once and ends at
// the first that fails, so which one it names is up to chance. One by one takes
// longer, so only packages that failed get such a run, for the reason.
func inOrder(o Options) Options {
	o.Env = append(slices.Clone(envOrCurrent(o.Env)), "GOMAXPROCS=1")
	return o
}

// severalFiles reports whether the order of its files matters for p.
func severalFiles(p *Package) bool { return len(p.cgo.files) > 1 }

// relist asks the go command again for the problems of the packages that depend
// on the order of files.
func (c *compiled) relist(ctx context.Context, o Options, pkgs []*Package) error {
	again := slices.DeleteFunc(slices.Clone(pkgs), func(p *Package) bool {
		return !severalFiles(p) || len(c.files[p.PkgPath]) > 0 || c.problems[p.PkgPath] == ""
	})
	if len(again) == 0 {
		return nil
	}
	l, err := listCompiled(ctx, inOrder(o), pkgPaths(again), false, func() {})
	if err == nil {
		c.add(l)
	}
	return err
}

// raceCgo produces the files of the jobs with the cgo tool and with the go
// command (see compileCgo).
func raceCgo(ctx context.Context, g *Graph, o Options, root string, jobs []*cgoJob, spec *speculation) (*compiled, error) {
	// The C compiler reads headers on disk; the go command takes an overlay.
	overlaid := slices.ContainsFunc(jobs, func(j *cgoJob) bool {
		return slices.ContainsFunc(j.p.OtherFiles, func(f string) bool { return o.overlay[f] != nil })
	})
	// The cgo tool's C compilers slowed go list down threefold on fyne
	// when go list only had to read the build cache, so the tool runs one
	// package at a time until go list starts building.
	lim := newLimiter(1)
	// While an early listing that reaches every package may still finish
	// from the build cache, the cgo tool only burns cores on C compilers
	// whose output is thrown away (go-sqlite3's dev-cold, +15% CPU once the
	// listing before it got faster); it starts once that listing builds.
	reach := spec.reach(g)
	wait := spec != nil && !slices.ContainsFunc(jobs, func(j *cgoJob) bool { return !reach[j.p] })
	// Waited for on every way out, after it is cancelled: a command that is left
	// when golyze ends keeps its temporary files.
	var racing sync.WaitGroup
	defer racing.Wait()
	// Every way out needs the headers, so they are read while the listing runs.
	for _, j := range jobs {
		if j.scan != nil {
			racing.Go(func() { j.scan() })
		}
	}
	// Closed when the listing has ended and its files are not enough.
	needTool := make(chan struct{})
	type result struct {
		*compiled
		err error
	}
	tool, list := make(chan result, 1), make(chan result, 1)
	toolCtx, stopTool := context.WithCancel(ctx)
	defer stopTool()
	racing.Go(func() {
		if overlaid {
			tool <- result{newCompiled(), errors.New("cgo: the C compiler takes no overlay")}
			return
		}
		if wait {
			select {
			case <-spec.building:
			case <-needTool:
			case <-toolCtx.Done():
			}
		}
		c, err := cgoTool(toolCtx, g, o, root, jobs, lim)
		tool <- result{c, err}
	})
	listCtx, stopList := context.WithCancel(ctx)
	defer stopList()
	racing.Go(func() {
		c, err := listMissing(listCtx, o, g, packagesOf(jobs), spec, func() { lim.set(len(jobs)) })
		list <- result{c, err}
	})

	var byTool, byList result
	ordered := false // the reasons in byList do not depend on chance
	select {
	case byList = <-list:
		if byList.err == nil && len(without(jobs, byList.files)) == 0 {
			if !anyNeedsTool(jobs) {
				return &compiled{files: store(root, jobs, byList.files)}, nil
			}
			lim.set(len(jobs)) // nothing runs beside the tool anymore
		}
		close(needTool)
		byTool = <-tool
	case byTool = <-tool:
		switch left := without(jobs, byTool.files); {
		case len(left) == 0:
			return byTool.compiled, nil
		case len(left) < len(jobs) || byTool.err == nil && slices.ContainsFunc(packagesOf(left), severalFiles):
			// The listing also compiles the C code of the packages that the
			// tool is done with, which takes minutes for some, and its reasons
			// depend on the order of files.
			stopList()
			<-list
			byList.compiled, byList.err = listCompiled(ctx, inOrder(o), pkgPaths(packagesOf(left)), false, func() {})
			ordered = true
		default:
			byList = <-list
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// The go command decides what is wrong, since golyze's own way to run the
	// tool can be the reason that it fails. The files do not depend on who
	// finished first: the go command also fails for C code that does not
	// compile or link, where the tool succeeds.
	left := without(jobs, byTool.files)
	if byList.err == nil && !ordered {
		byList.err = byList.relist(ctx, o, packagesOf(left))
	}
	if byList.err != nil && (byTool.err != nil || len(without(left, byTool.problems)) > 0) {
		return nil, errors.Join(byTool.err, byList.err)
	}
	out := newCompiled()
	out.add(byTool.compiled)
	if byList.err == nil {
		maps.Copy(out.problems, byList.problems)
		// Not the whole listing, which also has the packages that the tool is
		// done with, maybe from before a header changed.
		kept := store(root, left, byList.files)
		for _, j := range left {
			if files, ok := kept[j.p.PkgPath]; ok {
				out.files[j.p.PkgPath] = files
			}
		}
		// The tool does not get the flags for the linker, and its reason to fail
		// is the one that matters to the Go files.
		for _, j := range without(without(left, out.files), out.problems) {
			if text := byList.rejected[j.p.PkgPath]; text != "" {
				out.rejected[j.p.PkgPath] = text
			}
		}
	}
	// Those that only the tool gave a reason for.
	again := slices.DeleteFunc(without(left, out.files), func(j *cgoJob) bool {
		return !severalFiles(j.p) || byTool.problems[j.p.PkgPath] == "" || byList.err == nil && byList.problems[j.p.PkgPath] != ""
	})
	if len(again) > 0 {
		c, err := cgoTool(ctx, g, inOrder(o), root, again, newLimiter(len(again)))
		if err != nil {
			return nil, err
		}
		out.add(c)
	}
	return out, nil
}

// anyNeedsTool reports whether what go has cached of a package can be older
// than its headers (see headerScan).
func anyNeedsTool(jobs []*cgoJob) bool {
	return slices.ContainsFunc(jobs, func(j *cgoJob) bool { return j.scan != nil && !j.scan().storesGoList() })
}

// without returns the jobs of the packages that m has nothing for.
func without[T any](jobs []*cgoJob, m map[string]T) []*cgoJob {
	return slices.DeleteFunc(slices.Clone(jobs), func(j *cgoJob) bool { _, ok := m[j.p.PkgPath]; return ok })
}

func packagesOf(jobs []*cgoJob) []*Package {
	out := make([]*Package, len(jobs))
	for i, j := range jobs {
		out[i] = j.p
	}
	return out
}

// isCgoImport tells _cgo_import.go, which has no generated-code header and
// holds only dynamic import directives, from the files cgo writes for Go.
func isCgoImport(path string) bool {
	b, err := os.ReadFile(path)
	return err == nil && !bytes.HasPrefix(b, []byte("// Code generated by cmd/cgo")) && bytes.Contains(b, []byte("//go:cgo_import_dynamic"))
}

// store copies the files go list reports into the cgo cache, and returns
// the cached paths in their place. A package whose files do not line up
// with its cgo files keeps go list's paths and is not stored, nor is one of
// which go's cache can be older than a header, or whose files changed meanwhile.
func store(root string, jobs []*cgoJob, listed map[string][]string) map[string][]string {
	out := maps.Clone(listed)
	for _, j := range jobs {
		src := listed[j.p.PkgPath]
		// The go command lists _cgo_import.go last for packages that
		// import dynamic symbols; the cgo tool run alone does not write it.
		if len(src) == len(j.files)+1 && isCgoImport(src[len(src)-1]) {
			src = src[:len(j.files)]
		}
		if len(src) != len(j.files) {
			continue
		}
		if j.scan != nil && !j.scan().storesGoList() || j.changed() {
			continue
		}
		tmp, err := cache.MkdirTemp(root)
		if err != nil {
			continue
		}
		ok := true
		for k, f := range src {
			b, err := os.ReadFile(f)
			if err == nil {
				err = os.WriteFile(filepath.Join(tmp, filepath.Base(j.files[k])), b, 0o644)
			}
			if err != nil {
				ok = false
				break
			}
		}
		ok = ok && (j.scan == nil || writeHeaders(tmp, j.scan().headers) == nil)
		if ok && os.WriteFile(filepath.Join(tmp, "done"), nil, 0o644) == nil && keepOutput(tmp, j.dir) == nil {
			out[j.p.PkgPath] = j.files
			continue
		}
		_ = os.RemoveAll(tmp)
	}
	return out
}

// apply puts the compiled files of each package path in place of the Go
// files of every variant of the package.
func apply(g *Graph, files map[string][]string) {
	for _, p := range g.Packages {
		compiled, ok := files[p.PkgPath]
		if !ok || !p.RunsCgo {
			continue
		}
		var gofiles []string
		for _, f := range p.Sources {
			if !slices.Contains(p.cgo.files, f) {
				gofiles = append(gofiles, f)
			}
		}
		p.built = Built{GoFiles: append(gofiles, compiled...), Compiled: true}
		addCgoImports(g, p)
	}
}

// addCgoImports adds the packages the files cgo writes import, which the
// package's own Imports do not list.
func addCgoImports(g *Graph, p *Package) {
	for _, implicit := range cgoDeps(p.PkgPath) {
		if dep := g.ByID[implicit]; dep != nil && implicit != "unsafe" && !slices.Contains(p.Imports, dep) {
			p.Imports = append(p.Imports, dep)
		}
	}
}

// listMissing lists the compiled files of the packages: those the
// speculation covers from its listing, the others, and any it did not
// produce, from a listing of their own.
func listMissing(ctx context.Context, o Options, g *Graph, pkgs []*Package, spec *speculation, building func()) (*compiled, error) {
	var covered, rest []*Package
	reach := spec.reach(g)
	for _, p := range pkgs {
		if reach[p] {
			covered = append(covered, p)
		} else {
			rest = append(rest, p)
		}
	}
	var others *compiled
	var restErr error
	var wg sync.WaitGroup
	if len(rest) > 0 {
		wg.Go(func() { others, restErr = listCompiled(ctx, o, pkgPaths(rest), false, building) })
	}
	out := newCompiled()
	var err error
	if len(covered) > 0 {
		go func() {
			select {
			case <-spec.building:
				building()
			case <-spec.done:
			case <-ctx.Done():
			}
		}()
		select {
		case <-spec.done:
			var again []*Package
			for _, p := range covered {
				if f, ok := spec.files[p.PkgPath]; ok && spec.err == nil {
					out.files[p.PkgPath] = f
				} else {
					again = append(again, p)
				}
			}
			if len(again) > 0 {
				var c *compiled
				if c, err = listCompiled(ctx, o, pkgPaths(again), false, building); err == nil {
					out.add(c)
				}
			}
		case <-ctx.Done():
			err = ctx.Err()
		}
	}
	wg.Wait()
	if err := errors.Join(err, restErr); err != nil {
		return nil, err
	}
	if others != nil {
		out.add(others)
	}
	return out, nil
}

func (c *compiled) add(more *compiled) {
	maps.Copy(c.files, more.files)
	maps.Copy(c.problems, more.problems)
	maps.Copy(c.rejected, more.rejected)
}

func pkgPaths(pkgs []*Package) []string {
	out := make([]string, len(pkgs))
	for i, p := range pkgs {
		out[i] = p.PkgPath
	}
	return out
}

// listCompiled asks go list for the compiled files, and returns the files
// that come from cgo (go list lists the plain Go files first), and the errors
// of packages that have one.
func listCompiled(ctx context.Context, o Options, patterns []string, deps bool, building func()) (*compiled, error) {
	// -x prints each command go list runs: none when the build cache
	// holds every package's cgo output.
	args := []string{"list", "-e", "-x", "-compiled", "-json=ImportPath,Dir,GoFiles,CompiledGoFiles,Error,DepsErrors"}
	if len(o.Tags) > 0 {
		args = append(args, "-tags", strings.Join(o.Tags, ","))
	}
	if deps {
		args = append(args, "-deps")
	}
	if len(o.overlay) > 0 {
		dir, remove, err := tempdir.MakeIn(o.TempDir, "golyze-overlay-")
		if err != nil {
			return nil, err
		}
		defer remove()
		file, err := writeOverlay(dir, o.overlay)
		if err != nil {
			return nil, err
		}
		args = append(args, "-overlay", file)
	}
	args = append(args, "--")
	args = append(args, patterns...)
	//golyze:ignore local/gocommand cancelled, it goes with the C compiler that it started
	cmd := exec.CommandContext(ctx, "go", args...)
	cmd.Dir = o.Dir
	cmd.Env = o.Env
	var stdout bytes.Buffer
	stderr := &commandLog{onCommand: building}
	cmd.Stdout, cmd.Stderr = &stdout, stderr
	if err := runGroup(cmd); err != nil {
		return nil, fmt.Errorf("go list -compiled: %v: %s", err, strings.TrimSpace(stderr.messages.String()))
	}
	out := newCompiled()
	dec := json.NewDecoder(&stdout)
	for {
		var l struct {
			ImportPath      string
			Dir             string
			GoFiles         []string
			CompiledGoFiles []string
			Error           *struct{ Err string }
			DepsErrors      []struct{ Err string }
		}
		if err := dec.Decode(&l); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return nil, fmt.Errorf("go list -compiled output: %w", err)
		}
		switch {
		case l.Error != nil && fromCgo(l.Error.Err):
			out.problems[l.ImportPath] = l.Error.Err
		case l.Error != nil:
			out.rejected[l.ImportPath] = l.Error.Err
		}
		// Without a C compiler, only runtime/cgo has an error of its own. Those
		// of other packages do not say what is wrong with this one.
		for _, e := range l.DepsErrors {
			if l.Error == nil && strings.HasPrefix(e.Err, "# runtime/cgo\n") {
				out.problems[l.ImportPath] = e.Err
			}
		}
		if len(l.CompiledGoFiles) <= len(l.GoFiles) {
			continue
		}
		for _, f := range l.CompiledGoFiles[len(l.GoFiles):] {
			if !filepath.IsAbs(f) {
				f = filepath.Join(l.Dir, f)
			}
			out.files[l.ImportPath] = append(out.files[l.ImportPath], f)
		}
	}
	return out, nil
}

// writeOverlay writes files, by the path they stand in for, to dir, and
// returns the file that the go command's -overlay takes.
func writeOverlay(dir string, files map[string][]byte) (string, error) {
	var err error
	replace := map[string]string{}
	for path, content := range files {
		replace[path] = filepath.Join(dir, fmt.Sprintf("%d.go", len(replace)))
		err = errors.Join(err, os.WriteFile(replace[path], content, 0o600))
	}
	b, jsonErr := json.Marshal(map[string]any{"Replace": replace})
	file := filepath.Join(dir, "overlay.json")
	return file, errors.Join(err, jsonErr, os.WriteFile(file, b, 0o600))
}

// cgoJob is the cgo step of one package: where its output is cached and
// how to produce it.
type cgoJob struct {
	p     *Package
	dir   string   // cache directory, by the hash of the inputs
	files []string // _cgo_gotypes.go and the .cgo1.go files, in go list order
	args  []string // cgo tool arguments; the output directory goes in args[1] and args[6]
	// unsure is set, and only p with it, when the go command may refuse the
	// package's flags. The cgo tool passes any flag on to the C compiler, so
	// it must not run on the package.
	unsure bool
	// rejected is why pkg-config gave no flags for p, and only p is set with it.
	rejected string
	// scan returns the headers that p reads. It runs the C compiler, so it is
	// nil when unsure is set.
	scan func() headerScan
	// changed reports whether an input may have been changed since the cgo step
	// began: cgo can have read other text then than the one that dir is for.
	changed func() bool
}

// keepOutput renames the output in tmp to dir, in place of one of headers that
// have changed since, or of one that is damaged.
func keepOutput(tmp, dir string) error {
	if os.Rename(tmp, dir) == nil {
		return nil
	}
	// Another run finished the same package first.
	if headers, whole := storedHeaders(dir); whole && SameHeaders(headers) {
		return nil
	}
	return cache.Replace(tmp, dir)
}

func cgoJobs(ctx context.Context, g *Graph, o Options, root string, pkgs []*Package) ([]*cgoJob, error) {
	jobs := make([]*cgoJob, len(pkgs))
	errs := make([]error, len(pkgs))
	var wg sync.WaitGroup
	for i, p := range pkgs {
		wg.Go(func() { jobs[i], errs[i] = newCgoJob(ctx, g, o, root, p) })
	}
	wg.Wait()
	return jobs, errors.Join(errs...)
}

// cgoOutput is in the keys of the cgo cache. Raise it when the same inputs give
// other files: a new build of golyze would go on reading the old ones.
const cgoOutput = 3

func newCgoJob(ctx context.Context, g *Graph, o Options, root string, p *Package) (*cgoJob, error) {
	flags := strings.Fields(g.GoEnv["CGO_CPPFLAGS"])
	flags = append(flags, strings.Fields(g.GoEnv["CGO_CFLAGS"])...)
	flags = append(flags, p.cgo.cppflags...)
	flags = append(flags, p.cgo.cflags...)
	if g.GoEnv["CGO_CPPFLAGS_DISALLOW"] != "" || g.GoEnv["CGO_CFLAGS_DISALLOW"] != "" ||
		!allowsCgoFlags(p.cgo.cppflags) || !allowsCgoFlags(p.cgo.cflags) || !allowsPkgConfig(p.cgo.pkgConfig) {
		return &cgoJob{p: p, unsure: true}, nil
	}
	if len(p.cgo.pkgConfig) > 0 {
		c, err := g.PkgConfig(p)
		if failed := (*pkgConfigError)(nil); errors.As(err, &failed) {
			return &cgoJob{p: p, rejected: failed.Error()}, nil
		} else if err != nil {
			return nil, fmt.Errorf("cgo %s: %w", p.PkgPath, err)
		}
		more, ok := pkgConfigFlags(c.Answer)
		if !ok {
			return &cgoJob{p: p, unsure: true}, nil
		}
		flags = append(flags, more...)
	}
	// The key covers what the generated Go files depend on: the cgo files,
	// the package's C headers and sources, the flags and the compiler. The
	// headers that are read from elsewhere are stored with the output.
	inputs := append(slices.Clone(p.cgo.files), p.OtherFiles...)
	key := func() (string, error) {
		h := sha256.New()
		fmt.Fprintf(h, "%d\x00%s\x00%s\x00%s\x00%s\x00%q\x00%q\x00", cgoOutput, g.Toolchain, p.PkgPath, p.Dir, g.GoEnv["CC"], flags, CompilerEnv(o.Env))
		for _, f := range inputs {
			b, overlaid := o.overlay[f]
			if !overlaid {
				var err error
				if b, err = os.ReadFile(f); err != nil {
					return "", fmt.Errorf("cgo %s: %w", p.PkgPath, err)
				}
			}
			fmt.Fprintf(h, "%s\x00%d\x00", f, len(b))
			h.Write(b)
		}
		return hex.EncodeToString(h.Sum(nil))[:32], nil
	}
	name, err := key()
	if err != nil {
		return nil, err
	}
	j := &cgoJob{p: p, dir: filepath.Join(root, name)}
	j.changed = func() bool {
		// The early listing has read them before the key, so the key alone
		// does not tell.
		if slices.ContainsFunc(inputs, func(f string) bool {
			fi, err := os.Stat(f)
			return o.overlay[f] == nil && (err != nil || !fi.ModTime().Before(o.cgoStart) && !fi.ModTime().After(time.Now()))
		}) {
			return true
		}
		now, err := key()
		return err != nil || now != name
	}
	j.files = []string{filepath.Join(j.dir, "_cgo_gotypes.go")}
	j.args = append([]string{"-objdir", "", "-importpath", p.PkgPath, "--", "-I", ""}, flags...)
	since := time.Now()
	j.scan = sync.OnceValue(func() headerScan { return scanHeaders(ctx, g, o, p, flags, since) })
	for _, f := range p.cgo.files {
		base := filepath.Base(f)
		j.files = append(j.files, filepath.Join(j.dir, strings.TrimSuffix(base, ".go")+".cgo1.go"))
		j.args = append(j.args, "./"+base)
	}
	return j, nil
}

// cgoTool runs the cgo tool on each package as the go command does, in the
// package directory with the same flags. The error is one that is not about a
// package.
func cgoTool(ctx context.Context, g *Graph, o Options, root string, jobs []*cgoJob, lim *limiter) (*compiled, error) {
	out := newCompiled()
	tooldir := g.GoEnv["GOTOOLDIR"]
	if tooldir == "" {
		return out, errors.New("cgo: GOTOOLDIR unknown")
	}
	var mu sync.Mutex
	var errs []error
	var wg sync.WaitGroup
	for _, j := range jobs {
		wg.Go(func() {
			if !lim.acquire(ctx) {
				mu.Lock()
				errs = append(errs, ctx.Err())
				mu.Unlock()
				return
			}
			problem, err := runCgo(ctx, g, o, tooldir, root, j)
			lim.release()
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err != nil:
				errs = append(errs, fmt.Errorf("cgo %s: %w", j.p.PkgPath, err))
			case problem != "":
				out.problems[j.p.PkgPath] = problem
			default:
				out.files[j.p.PkgPath] = j.files
			}
		})
	}
	wg.Wait()
	return out, errors.Join(errs...)
}

// probeDecl declares the variable cgo's not-type probe names. cgo writes
// `name *__cgo_undefined__2;` for each C name and reads any error on that
// line as "not a type". Undeclared, the variable made gcc search every
// identifier for a spelling suggestion once per function or variable:
// 46 of the 48 seconds of the probe of go-gl/gl's 2853 functions. Declared
// with an incomplete type, the product is still an error, found at once.
const probeDecl = "extern struct golyze_cgo_probe __cgo_undefined__2;\n"

// runCgo runs the cgo tool on one package and keeps its output. problem is
// what the tool says when it fails.
func runCgo(ctx context.Context, g *Graph, o Options, tooldir, root string, j *cgoJob) (problem string, err error) {
	tmp, err := cache.MkdirTemp(root)
	if err != nil {
		return "", err
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	args := slices.Clone(j.args)
	args[1], args[6] = tmp+string(filepath.Separator), tmp+string(filepath.Separator)
	probe := filepath.Join(tmp, "golyze-probe.h")
	if err := os.WriteFile(probe, []byte(probeDecl), 0o644); err != nil {
		return "", err
	}
	args = slices.Insert(args, 7, "-include", probe)
	imports := cgoDeps(j.p.PkgPath)
	args = slices.Insert(args, slices.Index(args, "--"),
		fmt.Sprintf("-import_runtime_cgo=%t", slices.Contains(imports, "runtime/cgo")),
		fmt.Sprintf("-import_syscall=%t", slices.Contains(imports, "syscall")))
	overlaid := filepath.Join(tmp, "overlay")
	if args, err = overlayCgo(args, o.overlay, j, overlaid); err != nil {
		return "", err
	}
	cmd := exec.CommandContext(ctx, filepath.Join(tooldir, "cgo"), args...)
	cmd.Dir = j.p.Dir
	// The tool names the files in its output below its working directory. The PWD
	// of golyze is another one, so the tool would ask the system, which resolves
	// symbolic links, and the package would have files in two directories.
	cmd.Env = append(slices.Clone(envOrCurrent(o.Env)), "CC="+g.GoEnv["CC"], "TERM=dumb", "PWD="+j.p.Dir)
	// The cgo tool runs the C compiler; cancelling only the tool leaves
	// the compilers running through the rest of the run.
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := runGroup(cmd); err != nil {
		var exit *exec.ExitError
		if text := strings.TrimSpace(stderr.String()); errors.As(err, &exit) && ctx.Err() == nil && text != "" {
			return text, nil
		}
		return "", fmt.Errorf("%w: %s", err, strings.TrimSpace(stderr.String()))
	}
	_ = os.RemoveAll(overlaid)
	_ = os.Remove(probe)
	// Without the file of the headers, a later run runs the tool again.
	if j.scan != nil && j.scan().ok && !j.changed() {
		if err := writeHeaders(tmp, j.scan().headers); err != nil {
			return "", err
		}
	}
	if err := os.WriteFile(filepath.Join(tmp, "done"), nil, 0o644); err != nil {
		return "", err
	}
	return "", keepOutput(tmp, j.dir)
}

// overlayCgo makes the tool read the files of the overlay from copies in dir, and
// name the files that they stand in for, as the go command does.
func overlayCgo(args []string, overlay map[string][]byte, j *cgoJob, dir string) ([]string, error) {
	var trim []string
	files := args[len(args)-len(j.p.cgo.files):]
	for i, f := range j.p.cgo.files {
		src, ok := overlay[f]
		if !ok {
			continue
		}
		files[i] = filepath.Join(dir, filepath.Base(f))
		if err := errors.Join(tempdir.MkdirIn(filepath.Dir(dir), dir), os.WriteFile(files[i], src, 0o644)); err != nil {
			return nil, err
		}
		trim = append(trim, files[i]+"=>"+f)
	}
	if len(trim) > 0 {
		args = slices.Insert(args, slices.Index(args, "--"), "-trimpath", strings.Join(trim, ";"))
	}
	return args, nil
}

func envOrCurrent(env []string) []string {
	if env == nil {
		return os.Environ()
	}
	return env
}

// commandLog reads go -x output: it calls onCommand once, at the first
// command line, and keeps the other lines for an error message.
type commandLog struct {
	onCommand func()
	called    bool
	partial   []byte
	messages  bytes.Buffer
}

func (l *commandLog) Write(b []byte) (int, error) {
	l.partial = append(l.partial, b...)
	for {
		i := bytes.IndexByte(l.partial, '\n')
		if i < 0 {
			break
		}
		line := l.partial[:i]
		l.partial = l.partial[i+1:]
		switch {
		case bytes.HasPrefix(line, []byte("WORK=")):
		case isCommandLine(line):
			if !l.called {
				l.called = true
				l.onCommand()
			}
		default:
			l.messages.Write(line)
			l.messages.WriteByte('\n')
		}
	}
	return len(b), nil
}

// isCommandLine tells a command -x printed from a message: commands are
// unindented and start with a lowercase word, or are comments naming the
// package being built.
func isCommandLine(line []byte) bool {
	if len(line) == 0 {
		return false
	}
	if line[0] == '#' {
		return true
	}
	if line[0] < 'a' || line[0] > 'z' {
		return false
	}
	word, _, _ := bytes.Cut(line, []byte(" "))
	return !bytes.HasSuffix(word, []byte(":"))
}

// limiter is a semaphore whose limit can be raised.
type limiter struct {
	mu    sync.Mutex
	cond  *sync.Cond
	limit int
	used  int
}

func newLimiter(n int) *limiter {
	l := &limiter{limit: n}
	l.cond = sync.NewCond(&l.mu)
	return l
}

// acquire waits for a slot; it returns false once ctx is done.
func (l *limiter) acquire(ctx context.Context) bool {
	stop := context.AfterFunc(ctx, func() {
		l.mu.Lock()
		l.cond.Broadcast()
		l.mu.Unlock()
	})
	defer stop()
	l.mu.Lock()
	defer l.mu.Unlock()
	for l.used >= l.limit {
		if ctx.Err() != nil {
			return false
		}
		l.cond.Wait()
	}
	if ctx.Err() != nil {
		return false
	}
	l.used++
	return true
}

func (l *limiter) release() {
	l.mu.Lock()
	l.used--
	l.cond.Broadcast()
	l.mu.Unlock()
}

func (l *limiter) set(n int) {
	l.mu.Lock()
	l.limit = max(l.limit, n)
	l.cond.Broadcast()
	l.mu.Unlock()
}
