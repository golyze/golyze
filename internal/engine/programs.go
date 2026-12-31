package engine

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/golyze/golyze/internal/gocmd"
)

// programs are what the names that go goes by lead to in PATH. An upgrade or a new
// program changes that, and leaves PATH and the files of the modules as they are.
type programs struct {
	// Go is where the go command is, and which build of it.
	Go string
	// Picked is set when that is no Go installation but a program that starts one, as
	// the shims of version managers do, by files that golyze does not know.
	Picked *pickedGo
	// Compilers are those for C, by name, and whether there is one. Without the one
	// that go looks for, it turns cgo off.
	Compilers map[string]bool
}

// pickedGo is what the go command in Dir says of its installation.
type pickedGo struct{ Dir, Root, Version string }

// findGo is called before the listing, so that an upgrade during the run is seen by
// the next one.
func findGo() string {
	path, err := exec.LookPath("go")
	if err != nil {
		return ""
	}
	return resolved(path) + "\x00" + binaryIDOf(path)
}

// listed adds the others, for a listing by go in dir with this go env.
func (p *programs) listed(dir string, env map[string]string) {
	if !startsItself() {
		p.Picked = &pickedGo{dir, env["GOROOT"], env["GOVERSION"]}
	}
	p.Compilers = map[string]bool{}
	// CC is the default one, unless go env -w has set another. go then still looks
	// for the default.
	for _, name := range []string{env["CC"], defaultCompiler()} {
		p.Compilers[name] = found(name)
	}
}

// hold reports whether the names still lead to the same.
func (p programs) hold() bool {
	if p.Go != findGo() {
		return false
	}
	for name, was := range p.Compilers {
		if found(name) != was {
			return false
		}
	}
	return p.Picked == nil || p.Picked.holds()
}

func (p *pickedGo) holds() bool {
	out, err := gocmd.In{Dir: p.Dir}.Output(context.Background(), "env", "GOROOT", "GOVERSION")
	return err == nil && slices.Equal(strings.Fields(string(out)), []string{p.Root, p.Version})
}

// startsItself reports whether the go command in PATH is that of an installation,
// which go tells by the same directory.
func startsItself() bool {
	path, err := exec.LookPath("go")
	if err != nil {
		return false
	}
	for _, exe := range []string{path, resolved(path)} {
		for _, root := range []string{"../..", "../../.."} {
			if fi, err := os.Stat(filepath.Join(exe, root, "pkg", "tool")); err == nil && fi.IsDir() {
				return true
			}
		}
	}
	return false
}

func resolved(path string) string {
	if real, err := filepath.EvalSymlinks(path); err == nil {
		return real
	}
	return path
}

func found(program string) bool {
	_, err := exec.LookPath(program)
	return err == nil
}

// defaultCompiler is that of the Go releases.
func defaultCompiler() string {
	switch runtime.GOOS {
	case "darwin", "freebsd", "openbsd":
		return "clang"
	}
	return "gcc"
}
