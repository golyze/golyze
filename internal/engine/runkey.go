package engine

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/golyze/golyze/internal/cache"
	"github.com/golyze/golyze/internal/load"
	"github.com/golyze/golyze/internal/pathname"
)

// BinaryID identifies the running golyze build, since rules change with it.
func BinaryID() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	return binaryIDOf(exe) + NotInBinary
}

// NotInBinary stands for the rules of a golyze whose executable does not hold
// them: the stand-in of the tests for a build with Go rules, which is one file
// for every set of rules. The ID of the executable alone would be one for all.
var NotInBinary string

// binaryIDOf is the ID that the Go linker wrote into the executable, which
// follows from its content: a golyze that a CI job installs again is the same
// build, although its file is new. Without one, it is the path, the size and
// the modification time. Links are resolved because an upgrade with Nix, which
// builds without the ID, changes nothing else: every file in its store has the
// same modification time, and two builds can have the same size. macOS reports
// the link as the path of the executable.
func binaryIDOf(exe string) string {
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	// Only an ID in the form of the go command, which ends in a hash of the
	// content: one that a build sets with the linker's -buildid says nothing
	// about the build, and two builds with the same one would share a cache.
	if id := goBuildID(exe); strings.Count(id, "/") == 3 && !slices.Contains(strings.Split(id, "/"), "") {
		return "go build ID " + id
	}
	fi, err := os.Stat(exe)
	if err != nil {
		return exe
	}
	return fmt.Sprintf("%s %d %d", exe, fi.Size(), fi.ModTime().UnixNano())
}

// goBuildID returns the build ID of a Go executable, or "" when the start of
// the file has none. The linker writes it into an ELF note, and at the start
// of the text of other formats; the go command finds both in the first 32 KiB
// in most executables, and that is as far as this looks.
func goBuildID(exe string) string {
	f, err := os.Open(exe)
	if err != nil {
		return ""
	}
	defer func() { _ = f.Close() }()
	buf := make([]byte, 32<<10)
	n, _ := io.ReadFull(f, buf)
	buf = buf[:n]
	// An ELF note: the sizes of the name and of the ID, the type 4, and the name.
	const elfName = "\x04\x00\x00\x00Go\x00\x00"
	if i := bytes.Index(buf, []byte(elfName)); i >= 8 && bytes.HasPrefix(buf, []byte("\x7fELF")) {
		size := int(binary.LittleEndian.Uint32(buf[i-4:]))
		if id := buf[i+len(elfName):]; binary.LittleEndian.Uint32(buf[i-8:]) == 4 && size > 0 && size <= len(id) {
			return string(id[:size])
		}
		return ""
	}
	const prefix, suffix = "\xff Go build ID: \"", "\"\n \xff"
	if i := bytes.Index(buf, []byte(prefix)); i >= 0 {
		id := buf[i+len(prefix):]
		if j := bytes.Index(id, []byte(suffix)); j > 0 {
			return string(id[:j])
		}
	}
	return ""
}

// relevantEnv lists the environment that can change what go list reports
// or how golyze runs.
func relevantEnv() []string {
	var out []string
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		if name == "GOTMPDIR" {
			continue // golyze lsp has another one for each check
		}
		if name == "PATH" || strings.HasPrefix(name, "GO") || strings.HasPrefix(name, "CGO_") || slices.Contains(load.GoEnvNames, name) {
			out = append(out, kv)
		}
	}
	slices.Sort(out)
	return append(out, load.CompilerEnv(nil)...)
}

func runKey(o Options, t *targets) cache.Key {
	h := cache.NewHasher("run").String(BinaryID())
	dir, _ := filepath.Abs(o.Dir)
	// The .golyze.yaml above a link is that of what the link leads to.
	h.String(dir).String(pathname.Real(dir)).Int(int64(len(o.Patterns)))
	for _, p := range o.Patterns {
		h.String(p)
	}
	// An argument that is a file at one run and not at the next, or a file
	// that becomes generated, changes what is reported.
	h.Int(int64(len(t.files)))
	for _, f := range t.files {
		h.String(f.path)
	}
	h.Int(int64(len(t.whole)))
	for _, p := range t.whole {
		h.String(p)
	}
	// Of the same patterns, one run can fail on a directory that another, which
	// names a file of it, passes.
	h.Int(int64(len(o.Named)))
	for _, a := range o.Named {
		h.String(a)
	}
	h.Int(boolInt(o.Within != nil || o.KeepAtImports))
	h.Int(boolInt(o.Compare)).Int(boolInt(o.Baseline)).Int(boolInt(o.Fewer)).Int(boolInt(o.Absent != nil)).Int(boolInt(o.Part)).Int(boolInt(o.Sole)).Int(boolInt(o.Held)).Int(boolInt(o.OldGo)).Int(boolInt(o.Workspace))
	h.String(o.Files).Int(int64(len(o.RaiseGo)))
	for _, module := range slices.Sorted(maps.Keys(o.RaiseGo)) {
		h.String(module).String(o.RaiseGo[module])
	}
	h.String(o.lookup().Key())
	h.Int(int64(len(o.Rules)))
	for _, id := range o.Rules {
		h.String(id)
	}
	if o.Rules != nil && o.Within != nil {
		// The arguments as given: a file that is never linted narrows the
		// report to nothing, and leaves no pattern or file behind.
		h.Int(int64(len(o.Within.o.Patterns)))
		for _, p := range o.Within.o.Patterns {
			h.String(p)
		}
		h.Int(int64(len(o.Within.t.files)))
		for _, f := range o.Within.t.files {
			h.String(f.path)
		}
	}
	for _, kv := range relevantEnv() {
		h.String(kv)
	}
	// By what they hold, so that another home directory with the same settings
	// shares the result.
	goEnv, gopath := load.UserSettings(o.Dir)
	h.String(goEnv).String(gopath)
	return h.Sum()
}

func buildKey(g *load.Graph, tags []string, at checkout) cache.Key {
	h := cache.NewHasher("build").String(g.Toolchain)
	for _, k := range slices.Sorted(maps.Keys(g.GoEnv)) {
		v := at.name(g.GoEnv[k])
		// The run on the code before a change sets these, and no finding depends on them.
		switch {
		case k == "GOWORK" && v == "off":
			v = ""
		case k == "GOFLAGS":
			v = strings.TrimSpace(strings.TrimSuffix(v, "-buildvcs=false"))
		}
		h.String(k).String(v)
	}
	for _, t := range tags {
		h.String(t)
	}
	return h.Sum()
}

// goBuild is a hash of the tags and of what the go command says that it builds
// for, however that was set. Unlike buildKey, it leaves out where things are: GOMOD
// depends on the directory of the run.
func goBuild(g *load.Graph, tags []string) string {
	h := cache.NewHasher("go build")
	for _, k := range []string{"GOVERSION", "GOOS", "GOARCH", "CGO_ENABLED", "GOEXPERIMENT", "GOFLAGS", "GOWORK"} {
		h.String(g.GoEnv[k])
	}
	return fmt.Sprintf("%x", h.String(strings.Join(tags, ",")).Sum())
}

func boolInt(b bool) int64 {
	if b {
		return 1
	}
	return 0
}
