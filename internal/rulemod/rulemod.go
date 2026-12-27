// Package rulemod changes a module of Go rules: the one in .golyze/rules, whose
// package has the analyzers in a variable named Analyzers.
//
// It reads the source of analyzers and never runs it. Every change is worked
// out beside the module first, so that one that fails leaves no trace.
package rulemod

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"go/version"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/mod/modfile"
	"golang.org/x/tools/go/packages"

	"github.com/golyze/golyze/internal/load"
)

// RulesFile is where Analyzers goes in a module that has none.
const RulesFile = "rules.go"

// Files are contents of files in a rule module, by their slash-separated names
// in it.
type Files map[string][]byte

// Change is what to write into a rule module.
type Change struct {
	Files Files
	// before has those of Files that existed when the change was worked out.
	before Files
	// Moved are the modules that an Add leaves at another version.
	Moved []Moved
}

// draft is a rule module with changes that are not in its directory yet.
type draft struct {
	dir     string // where the go command runs
	tmp     string
	exists  bool
	before  Files // go.mod and go.sum
	files   Files
	overlay map[string]string // file in dir → its content in tmp, with exists
}

// open starts a change of the module in dir. When it has no go.mod, the new
// module gets the path, and requires the version of golang.org/x/tools.
func open(dir, path, tools string) (*draft, error) {
	tmp, err := os.MkdirTemp("", "golyze-rules-")
	if err != nil {
		return nil, err
	}
	// The go command compares its directory with paths that have no links.
	if tmp, err = filepath.EvalSymlinks(tmp); err != nil {
		return nil, err
	}
	d := &draft{dir: dir, tmp: tmp, files: Files{}, overlay: map[string]string{}}
	mod, err := os.ReadFile(filepath.Join(dir, "go.mod"))
	if errors.Is(err, os.ErrNotExist) {
		if hasGoFiles(dir) {
			return nil, errors.Join(fmt.Errorf("%s has Go files but no go.mod: run `go mod init %s` there", dir, path), d.close())
		}
		d.dir = filepath.Join(tmp, "rules")
		if err := os.Mkdir(d.dir, 0o755); err != nil {
			return nil, errors.Join(err, d.close())
		}
		if err := d.init(path); err != nil {
			return nil, errors.Join(err, d.close())
		}
		if tools != "" {
			if _, err := d.goCommand("mod", "edit", "-require=golang.org/x/tools@"+tools); err != nil {
				return nil, errors.Join(err, d.close())
			}
		}
		return d, nil
	}
	if err != nil {
		return nil, errors.Join(err, d.close())
	}
	d.exists = true
	d.before = Files{"go.mod": mod}
	// The go command looks files up in an overlay by the paths without links.
	if d.dir, err = filepath.EvalSymlinks(dir); err != nil {
		return nil, errors.Join(err, d.close())
	}
	sum, err := os.ReadFile(filepath.Join(dir, "go.sum"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, errors.Join(err, d.close())
	}
	if err == nil {
		d.before["go.sum"] = sum
	}
	err = errors.Join(os.WriteFile(filepath.Join(tmp, "go.mod"), mod, 0o644), os.WriteFile(filepath.Join(tmp, "go.sum"), sum, 0o644))
	if err != nil {
		return nil, errors.Join(err, d.close())
	}
	return d, nil
}

// golyzeGo is the Go of this binary. Tests set it to an earlier one.
var golyzeGo = strings.Fields(runtime.Version())[0]

// init writes the go.mod of a new module. Its go line has no patch release, which
// would make everyone with an older one download it, and is none that golyze is too
// old to read.
func (d *draft) init(path string) error {
	out, err := d.goCommand("env", "GOVERSION")
	if err != nil {
		return err
	}
	if _, err := d.goCommand("mod", "init", path); err != nil {
		return err
	}
	lang := version.Lang(strings.TrimSpace(string(out)))
	if lang == "" { // a development version of Go
		return nil
	}
	if own := version.Lang(golyzeGo); own != "" && version.Compare(own, lang) < 0 {
		lang = own
	}
	_, err = d.goCommand("mod", "edit", "-go="+strings.TrimPrefix(lang, "go"))
	return err
}

func (d *draft) close() error { return os.RemoveAll(d.tmp) }

// save returns what restore brings back.
func (d *draft) save() (Files, error) {
	out := maps.Clone(d.files)
	for _, name := range []string{"go.mod", "go.sum"} {
		b, err := os.ReadFile(d.beside(name))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		out[name] = b
	}
	return out, nil
}

// restore undoes what was done since save, except for what the go command
// downloaded.
func (d *draft) restore(was Files) error {
	for name := range d.files {
		if _, ok := was[name]; ok {
			continue
		}
		path := filepath.Join(d.dir, filepath.FromSlash(name))
		delete(d.overlay, path)
		if !d.exists {
			if err := os.Remove(path); err != nil {
				return err
			}
		}
	}
	d.files = Files{}
	for name, b := range was {
		var err error
		if name == "go.mod" || name == "go.sum" {
			err = os.WriteFile(d.beside(name), b, 0o644)
		} else {
			err = d.put(name, b)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// beside returns the path of a file next to go.mod.
func (d *draft) beside(name string) string { return filepath.Join(filepath.Dir(d.modFile()), name) }

// put gives a file of the module a content.
func (d *draft) put(name string, content []byte) error {
	d.files[name] = content
	path := filepath.Join(d.dir, filepath.FromSlash(name))
	if !d.exists {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		return os.WriteFile(path, content, 0o644)
	}
	to := filepath.Join(d.tmp, fmt.Sprintf("file%d", len(d.overlay)))
	d.overlay[path] = to
	return os.WriteFile(to, content, 0o644)
}

// tidy completes go.mod and go.sum, and returns the change with them.
func (d *draft) tidy() (*Change, error) {
	args := []string{"mod", "tidy"}
	if d.exists {
		overlay, err := json.Marshal(map[string]any{"Replace": d.overlay})
		if err != nil {
			return nil, err
		}
		path := filepath.Join(d.tmp, "overlay.json")
		if err := os.WriteFile(path, overlay, 0o644); err != nil {
			return nil, err
		}
		args = append(args, "-modfile="+d.modFile(), "-overlay="+path)
	}
	if _, err := d.goCommand(args...); err != nil {
		return nil, err
	}
	out := &Change{Files: maps.Clone(d.files), before: maps.Clone(d.before)}
	for _, name := range []string{"go.mod", "go.sum"} {
		b, err := os.ReadFile(d.beside(name))
		if err != nil {
			return nil, err
		}
		out.Files[name] = b
	}
	return out, nil
}

func (d *draft) modFile() string {
	if d.exists {
		return filepath.Join(d.tmp, "go.mod")
	}
	return filepath.Join(d.dir, "go.mod")
}

// get requires the module of a package, as go get does.
func (d *draft) get(query string) error {
	_, err := d.goCommand("get", "-modfile="+d.modFile(), "--", query)
	return err
}

// module returns the required module with the path, or nil.
func (d *draft) module(path string) *packages.Module {
	out, err := d.goCommand("list", "-m", "-mod=readonly", "-modfile="+d.modFile(), "-f", "{{.Dir}}", "--", path)
	if err != nil {
		return nil
	}
	return &packages.Module{Path: path, Dir: strings.TrimSpace(string(out))}
}

func (d *draft) goCommand(args ...string) ([]byte, error) {
	cmd := exec.Command("go", args...)
	cmd.Dir = d.dir
	cmd.Env = goEnv()
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		// Its flags name temporary files.
		shown := slices.DeleteFunc(slices.Clone(args), func(a string) bool { return strings.HasPrefix(a, "-") })
		return nil, fmt.Errorf("go %s: %w\n%s", strings.Join(shown, " "), err, strings.TrimSpace(stderr.String()))
	}
	return stdout.Bytes(), nil
}

// goEnv leaves out a workspace of the repository, which does not list the rule
// module, so that the go command would refuse to work in it. It also leaves out
// the flags of GOFLAGS that make the go command write other files than those of
// the draft.
func goEnv() []string {
	out, err := exec.Command("go", "env", "GOFLAGS").Output()
	if err != nil {
		out = nil
	}
	var flags []string
	for _, f := range load.SplitGoFlags(string(out)) {
		name, _, _ := strings.Cut(f, "=")
		switch strings.TrimLeft(name, "-") {
		case "mod", "modfile", "overlay":
			continue
		}
		if strings.ContainsAny(f, " \t") {
			quote := "'"
			if strings.Contains(f, quote) {
				quote = "\""
			}
			f = quote + f + quote
		}
		flags = append(flags, f)
	}
	// For an empty value, go would read the one that go env -w stored.
	return append(os.Environ(), "GOWORK=off", "GOFLAGS= "+strings.Join(flags, " "))
}

// load reads packages of the module with their syntax and types. The mode is that
// of -mod.
func (d *draft) load(mode string, patterns ...string) (loaded, error) {
	overlay := map[string][]byte{}
	if d.exists {
		for name, content := range d.files {
			overlay[filepath.Join(d.dir, filepath.FromSlash(name))] = content
		}
	}
	return loadPackages(d.dir, []string{"-mod=" + mode, "-modfile=" + d.modFile()}, overlay, patterns)
}

// loaded are packages by import path.
type loaded map[string]*packages.Package

func loadPackages(dir string, flags []string, overlay map[string][]byte, patterns []string) (loaded, error) {
	pkgs, err := packages.Load(&packages.Config{
		Mode:       packages.LoadSyntax | packages.NeedModule,
		Dir:        dir,
		Env:        goEnv(),
		BuildFlags: flags,
		Overlay:    overlay,
	}, patterns...)
	if err != nil {
		return nil, err
	}
	out := loaded{}
	for _, p := range pkgs {
		out[p.PkgPath] = p
	}
	return out, nil
}

// brokenError is why a package does not build.
func brokenError(p *packages.Package) error {
	const limit = 5
	var errs []error
	for _, e := range p.Errors {
		if len(errs) == limit {
			errs = append(errs, fmt.Errorf("and %d more", len(p.Errors)-limit))
			break
		}
		errs = append(errs, e)
	}
	return errors.Join(errs...)
}

// modulePath returns the path in the go.mod of dir, or "".
func modulePath(dir string) string {
	b, err := os.ReadFile(filepath.Join(dir, "go.mod"))
	if err != nil {
		return ""
	}
	return modfile.ModulePath(b)
}

// NewPath is the path for a new rule module below home, which is in the module
// at top, or in none when top is empty. A run with the rule modules of several
// directories needs their paths to differ.
func NewPath(top, home string) string {
	if top == "" {
		return "golyze.local/rules"
	}
	base := modulePath(top)
	if base == "" {
		base = "golyze.local"
	}
	dir := top
	if rel, err := filepath.Rel(top, home); err == nil && rel != "." && filepath.IsLocal(rel) {
		parts := strings.Split(filepath.ToSlash(rel), "/")
		// An import path has no element that starts with a dot.
		for i, p := range parts {
			parts[i] = strings.TrimLeft(p, ".")
		}
		parts = slices.DeleteFunc(parts, func(p string) bool { return p == "" })
		base += "/" + strings.Join(parts, "/")
		dir = filepath.Join(top, filepath.Join(parts...))
	}
	// With a package of the repository at the path, go test with a go.vet file
	// finds that package instead of the rules. The other names do not end in
	// /rules, as the first choice of every directory does, so none of them is
	// the path of another directory's rules.
	last := "rules"
	for i := 1; hasGoFiles(filepath.Join(dir, last)); i++ {
		last = "golyzerules"
		if i > 1 {
			last += strconv.Itoa(i)
		}
	}
	return base + "/" + last
}

// hasGoFiles reports whether dir has a package, or what go takes for one when
// two modules have the path.
func hasGoFiles(dir string) bool {
	files, _ := fs.Glob(os.DirFS(dir), "*.go")
	return len(files) > 0
}
