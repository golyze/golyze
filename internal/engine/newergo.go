package engine

import (
	"cmp"
	"fmt"
	"go/token"
	"go/version"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"github.com/golyze/golyze/internal/check"
	"github.com/golyze/golyze/internal/load"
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
// as what else helps.
func newerGo(cannot, needs, otherwise string) error {
	// A golyze with the Go rules of a repository is built by the installed go,
	// whatever built golyze itself, and stays in the cache when go changes.
	if IsWorker {
		binary, err := os.Executable()
		if err == nil {
			return fmt.Errorf("golyze was built with the Go rules of this repository by %s and cannot %s: install %s or newer, with which golyze builds the rules, and delete %s, which holds the earlier build%s", builtWith, cannot, goLang(needs), filepath.Dir(binary), otherwise)
		}
	}
	return fmt.Errorf("golyze was built with %s and cannot %s: install a golyze built with %s or newer, or build golyze with that Go%s", builtWith, cannot, goLang(needs), otherwise)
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
	v := "go" + found.GoVersion
	return newerGo(fmt.Sprintf("check module %s, which needs %s", found.Path, v), v, "")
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
		why = fileNeedsNewer(u, fset)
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
// that does not parse or type-check. go/types also says of each such package
// that it needs that Go, which alone hides nothing: most of the standard
// library of one release is read by the packages of the one before.
func unreadableStandard(u *check.Unit, toolchain string, fset *token.FileSet) error {
	if !newerThanGolyze(toolchain) {
		return nil
	}
	first := firstFailure(u, fset)
	if first == "" {
		return nil
	}
	return newerGo(fmt.Sprintf("read package %s of the standard library of %s (%s)", u.Pkg.PkgPath, toolchain, first), toolchain,
		fmt.Sprintf(". To run it with the Go it has, set GOTOOLCHAIN=%s", strings.Fields(builtWith)[0]))
}

// firstFailure is what u could not be read for, apart from that go/types says
// that it needs a newer Go.
func firstFailure(u *check.Unit, fset *token.FileSet) string {
	if len(u.ParseErrors) > 0 {
		return u.ParseErrors[0].Error()
	}
	for _, e := range u.TypeErrors {
		if !strings.Contains(e.Msg, "requires newer Go version") {
			return fmt.Sprintf("%s: %s", fset.PositionFor(e.Pos, false), e.Msg)
		}
	}
	return ""
}

// fileNeedsNewer fails for a file whose build constraint asks for a newer Go
// than golyze, which go builds with a newer toolchain although the go line of
// the module is older. Such a file of a dependency matters only when golyze
// cannot read it: the libraries gate files on each release as it comes.
func fileNeedsNewer(u *check.Unit, fset *token.FileSet) error {
	if !u.Pkg.Target && firstFailure(u, fset) == "" {
		return nil
	}
	for _, f := range u.Files {
		if newerThanGolyze(f.GoVersion) {
			name := fset.PositionFor(f.Package, false).Filename
			return newerGo(fmt.Sprintf("check %s, whose build constraint needs %s", name, f.GoVersion), f.GoVersion, "")
		}
	}
	return nil
}
