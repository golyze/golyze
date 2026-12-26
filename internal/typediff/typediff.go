// Package typediff checks golyze's type checking against the compiler. golyze
// type-checks every package from source, with its own handling of cgo,
// build tags and test variants; the compiler's export data is the
// reference. Every package is checked with function bodies, and its
// exported API is compared with the API in the export data.
package typediff

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"go/token"
	"go/types"
	"io"
	"os"
	"os/exec"
	"sort"
	"strings"

	"golang.org/x/tools/go/gcexportdata"

	"github.com/golyze/golyze/internal/check"
	"github.com/golyze/golyze/internal/load"
)

// Result of one comparison.
type Result struct {
	Packages   int      // packages type-checked from source
	Compared   int      // packages whose API was compared with export data
	Objects    int      // exported objects compared
	TypeErrors []string // errors golyze's checker reported: "<package>: <error>"
	APIDiffs   []string // "<package>: <object>: golyze <a>, compiler <b>"
}

// Options for Run.
type Options struct {
	Dir      string
	Patterns []string
	Env      []string
	CgoDir   string
}

// Run type-checks the packages matching the patterns and all their
// dependencies, tests included.
func Run(o Options) (*Result, error) {
	g, err := load.Load(load.Options{Dir: o.Dir, Patterns: o.Patterns, Tests: true, Env: o.Env, CgoDir: o.CgoDir})
	if err != nil {
		return nil, err
	}
	defer g.StopCgo()
	fset := token.NewFileSet()
	units := check.Check(g, check.Options{
		Fset:  fset,
		Sizes: types.SizesFor("gc", goarch(g)),
		Mode:  func(*load.Package) check.Mode { return check.ModeFull },
	})
	exports, err := listExports(o)
	if err != nil {
		return nil, err
	}
	res := &Result{}
	ids := make([]*load.Package, 0, len(units))
	for p := range units {
		ids = append(ids, p)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i].ID < ids[j].ID })
	for _, p := range ids {
		u := units[p]
		res.Packages++
		for _, e := range u.ParseErrors {
			res.TypeErrors = append(res.TypeErrors, fmt.Sprintf("%s: %v", p.ID, e))
		}
		for _, e := range u.TypeErrors {
			res.TypeErrors = append(res.TypeErrors, fmt.Sprintf("%s: %v", p.ID, e))
		}
		file := exports[p.ID]
		if file == "" || u.Types == nil || p.PkgPath == "unsafe" {
			continue
		}
		ref, err := readExport(file, p.PkgPath)
		if err != nil {
			res.APIDiffs = append(res.APIDiffs, fmt.Sprintf("%s: reading export data: %v", p.ID, err))
			continue
		}
		res.Compared++
		res.Objects += compare(p.ID, u.Types, ref, &res.APIDiffs)
	}
	return res, nil
}

func goarch(g *load.Graph) string {
	if a := g.GoEnv["GOARCH"]; a != "" {
		return a
	}
	return "amd64"
}

// listExports asks go list for the export data of every package. It
// compiles what the build cache lacks.
func listExports(o Options) (map[string]string, error) {
	args := append([]string{"list", "-e", "-export", "-deps", "-test", "-json=ImportPath,Export", "--"}, o.Patterns...)
	cmd := exec.Command("go", args...)
	cmd.Dir = o.Dir
	cmd.Env = o.Env
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("go list -export: %v: %s", err, strings.TrimSpace(stderr.String()))
	}
	out := map[string]string{}
	dec := json.NewDecoder(&stdout)
	for {
		var p struct{ ImportPath, Export string }
		if err := dec.Decode(&p); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return nil, err
		}
		out[p.ImportPath] = p.Export
	}
	return out, nil
}

func readExport(file, path string) (*types.Package, error) {
	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	//golyze:ignore staticcheck/SA1019 Read cannot read compiler export data of Go 1.27 and earlier
	r, err := gcexportdata.NewReader(bufio.NewReader(f))
	if err != nil {
		return nil, err
	}
	return gcexportdata.Read(r, token.NewFileSet(), map[string]*types.Package{}, path)
}

// compare reports exported objects whose declarations differ, and the
// method sets of exported named types.
func compare(id string, got, want *types.Package, diffs *[]string) int {
	qual := func(p *types.Package) string { return p.Path() }
	str := func(o types.Object) string { return normalize(types.ObjectString(o, qual)) }
	n := 0
	names := map[string]bool{}
	for _, s := range []*types.Scope{got.Scope(), want.Scope()} {
		for _, name := range s.Names() {
			if token.IsExported(name) {
				names[name] = true
			}
		}
	}
	sorted := make([]string, 0, len(names))
	for name := range names {
		sorted = append(sorted, name)
	}
	sort.Strings(sorted)
	for _, name := range sorted {
		n++
		g, w := got.Scope().Lookup(name), want.Scope().Lookup(name)
		switch {
		case g == nil:
			*diffs = append(*diffs, fmt.Sprintf("%s: %s: missing in golyze, compiler %s", id, name, str(w)))
			continue
		case w == nil:
			*diffs = append(*diffs, fmt.Sprintf("%s: %s: golyze %s, missing in compiler", id, name, str(g)))
			continue
		}
		if a, b := str(g), str(w); a != b {
			*diffs = append(*diffs, fmt.Sprintf("%s: %s: golyze %s, compiler %s", id, name, a, b))
			continue
		}
		if _, ok := g.(*types.TypeName); ok {
			for _, ptr := range []bool{false, true} {
				gt, wt := g.Type(), w.Type()
				if ptr {
					gt, wt = types.NewPointer(gt), types.NewPointer(wt)
				}
				a, b := methods(gt, qual), methods(wt, qual)
				if a != b {
					*diffs = append(*diffs, fmt.Sprintf("%s: %s: method set (pointer %v): golyze %s, compiler %s", id, name, ptr, a, b))
				}
			}
		}
	}
	return n
}

func methods(t types.Type, qual types.Qualifier) string {
	ms := types.NewMethodSet(t)
	var out []string
	for m := range ms.Methods() {
		// The receiver names the interface that declares a method, which
		// export data records as the embedding type itself.
		if f := m.Obj(); f.Exported() {
			out = append(out, f.Name()+normalize(types.TypeString(f.Type(), qual)))
		}
	}
	return strings.Join(out, "; ")
}

// normalize spells the empty interface as the compiler's export data does.
func normalize(s string) string { return strings.ReplaceAll(s, "interface{}", "any") }
