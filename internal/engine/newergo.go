package engine

import (
	"cmp"
	"errors"
	"fmt"
	"go/token"
	"go/version"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"

	"github.com/golyze/golyze/internal/check"
	"github.com/golyze/golyze/internal/load"
	"github.com/golyze/golyze/internal/pathname"
)

// golyze parses and type-checks with the Go packages it was built with, which
// cannot read what a later Go added. What they say about such code is no
// finding of the code, and a run that went on would not have checked it, so it
// fails instead.

// builtWith is the Go of this binary. Tests set it to an earlier one.
var builtWith = runtime.Version()

// goLang is the language version of v, such as go1.27 of go1.27.5, or "" when
// v names no release, as a development version of Go does.
func goLang(v string) string {
	v, _, _ = strings.Cut(v, " ") // runtime.Version appends the experiments
	return version.Lang(v)
}

// newerThanGolyze reports whether v is of a later Go release than golyze was
// built with.
func newerThanGolyze(v string) bool {
	own := goLang(builtWith)
	return own != "" && version.Compare(goLang(v), own) > 0
}

// newerGo says what golyze cannot do and how to get it done, with otherwise
// as what else helps. toolchain is the Go of the run.
func newerGo(cannot, needs, toolchain, otherwise string) error {
	// The rules are built outside the module, whose go and toolchain lines do not
	// count there, and the earlier build stays in the cache when another Go takes the
	// place of the one in its directory. Only the go line of the rules has them built
	// again, with that Go.
	if IsWorker && len(GoRuleModules) > 0 {
		return fmt.Errorf("golyze was built with the Go rules of this repository by %s and cannot %s: set the go line of %s to %s, and golyze builds the rules with that Go%s", builtWith, cannot, filepath.Join(GoRuleModules[0], "go.mod"), lineFor(needs, toolchain), otherwise)
	}
	return fmt.Errorf("golyze was built with %s and cannot %s: install a golyze built with %s or newer, or build golyze with that Go%s", builtWith, cannot, goLang(needs), otherwise)
}

// lineFor is the go line that has go build with toolchain, which exists, unlike a
// go1.28 that a build constraint names. It is needs when that is later.
func lineFor(needs, toolchain string) string {
	toolchain, _, _ = strings.Cut(toolchain, " ")
	toolchain, _, _ = strings.Cut(toolchain, "-") // what a vendor of Go appends
	if version.Compare(needs, toolchain) > 0 {
		toolchain = needs
	}
	return strings.TrimPrefix(toolchain, "go")
}

// moduleNeedsNewer fails for a module whose go line is newer than golyze.
func moduleNeedsNewer(g *load.Graph) error {
	var found *load.Module
	for _, p := range g.Packages {
		m := p.Module
		// Without a go line, p.GoVersion is that of the toolchain, which the
		// module does not ask for.
		if p.Standard || m == nil || m.GoVersion == "" || !newerThanGolyze(p.GoVersion()) {
			continue
		}
		// The newest release is the one that an update has to reach.
		if found == nil || cmp.Or(version.Compare("go"+m.GoVersion, "go"+found.GoVersion), strings.Compare(found.Path, m.Path)) > 0 {
			found = m
		}
	}
	if found == nil {
		return nil
	}
	return moduleNewerThanGolyze(found.Path, found.GoVersion, g.Toolchain, "")
}

// unlistedNeedsNewer adds to err, of a listing that failed, that a module of the
// targets needs a newer Go than golyze. Such a module often fails the go command
// first, when it cannot get that Go, and its message alone has the user install a Go
// with which golyze fails next. That message does not tell which module needs the
// Go: it can name a go.work, whose modules golyze may well read.
func unlistedNeedsNewer(o load.Options, err error) error {
	if _, ok := errors.AsType[*load.ListError](err); !ok {
		return err
	}
	local := o
	if local.Env == nil {
		local.Env = os.Environ()
	}
	// With another Go to get, go env fails as go list did.
	local.Env = append(slices.Clip(local.Env), "GOTOOLCHAIN=local")
	patterns := o.Patterns
	if len(patterns) == 0 {
		patterns = []string{"./..."}
	}
	mains := slices.DeleteFunc(load.ReadModuleInputs(o, load.ReadGoEnv(local)).Modules, func(m load.LocalModule) bool { return !m.Main })
	var found *load.LocalModule
	for i, m := range mains {
		if !newerThanGolyze("go"+m.GoVersion) || len(mains) > 1 && !slices.ContainsFunc(patterns, func(p string) bool { return reaches(o.Dir, p, m.Dir) }) {
			continue
		}
		if found == nil || version.Compare("go"+m.GoVersion, "go"+found.GoVersion) > 0 {
			found = &mains[i]
		}
	}
	if found == nil {
		return err
	}
	return moduleNewerThanGolyze(found.Path, found.GoVersion, "", fmt.Sprintf(". The go command failed too:\n%v", err))
}

// reaches reports whether a pattern of a run in dir is for packages of the workspace
// module in root. It does not know for import paths.
func reaches(dir, pattern, root string) bool {
	if pattern == workspaceTarget || !isDirPattern(pattern) {
		return pattern == workspaceTarget
	}
	start := pathname.In(dir, startOf(pattern))
	return pathname.Same(load.ModuleRoot(start), root) || severalPackages(pattern) && pathname.Within(pathname.Real(start), pathname.Real(root))
}

// moduleNewerThanGolyze is the error for a module with that go line.
func moduleNewerThanGolyze(path, goLine, toolchain, otherwise string) error {
	v := "go" + goLine
	return newerGo(fmt.Sprintf("check module %s, which needs %s", path, v), v, toolchain, otherwise)
}

// unreadable collects what the checks of a run could not read. One package
// speaks for all, the same every time: one that does not parse before one that
// only misses what such a package declares, then the first by import path.
type unreadable struct {
	mu   sync.Mutex
	rank int // 0 for a package that does not parse
	at   string
	why  error
}

func (r *unreadable) add(u *check.Unit, toolchain string, fset *token.FileSet) {
	var why error
	if u.Pkg.Standard {
		why = unreadableStandard(u, toolchain, fset)
	} else {
		why = fileNeedsNewer(u, toolchain, fset)
	}
	if why == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	rank := 1
	if len(u.ParseErrors) > 0 {
		rank = 0
	}
	if r.why == nil || cmp.Or(cmp.Compare(rank, r.rank), strings.Compare(u.Pkg.ID, r.at)) < 0 {
		r.rank, r.at, r.why = rank, u.Pkg.ID, why
	}
}

func (r *unreadable) err() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.why
}

// unreadableStandard fails for a package of the standard library of a newer Go
// that does not parse or type-check. Most of the
// standard library of one release is read by the packages of the one before.
func unreadableStandard(u *check.Unit, toolchain string, fset *token.FileSet) error {
	if !newerThanGolyze(toolchain) {
		return nil
	}
	first := firstFailure(u, fset)
	if first == "" {
		return nil
	}
	return newerGo(fmt.Sprintf("read package %s of the standard library of %s (%s)", u.Pkg.PkgPath, toolchain, first), toolchain, toolchain,
		fmt.Sprintf(". To run it with the Go it has, set GOTOOLCHAIN=%s", strings.Fields(builtWith)[0]))
}

// firstFailure is what u could not be read for, apart from that go/types says
// that it needs a newer Go.
func firstFailure(u *check.Unit, fset *token.FileSet) string {
	if len(u.ParseErrors) > 0 {
		return u.ParseErrors[0].Error()
	}
	for _, e := range u.TypeErrors {
		if !check.ForNewerGo(e) {
			return fmt.Sprintf("%s: %s", fset.PositionFor(e.Pos, false), e.Msg)
		}
	}
	return ""
}

// fileNeedsNewer fails for a file whose build constraint asks for a newer Go
// than golyze, which go builds with a newer toolchain although the go line of
// the module is older. Such a file of a dependency matters only when golyze
// cannot read it: the libraries gate files on each release as it comes.
func fileNeedsNewer(u *check.Unit, toolchain string, fset *token.FileSet) error {
	if !u.Pkg.Target && firstFailure(u, fset) == "" {
		return nil
	}
	for _, f := range u.Files {
		if newerThanGolyze(f.GoVersion) {
			name := fset.PositionFor(f.Package, false).Filename
			return newerGo(fmt.Sprintf("check %s, whose build constraint needs %s", name, f.GoVersion), f.GoVersion, toolchain, "")
		}
	}
	return nil
}
