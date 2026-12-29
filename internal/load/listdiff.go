package load

import (
	"bytes"
	"fmt"
	"os/exec"
	"reflect"
	"runtime"
	"slices"
	"sort"
	"strings"
	"syscall"
	"time"
)

// ListingDiff is how golyze's own listing differs from `go list`'s for one
// set of options.
type ListingDiff struct {
	// Fallback, when not empty, is why the own lister declined: the run
	// would use `go list`.
	Fallback string
	Packages int // in go list's output
	// Missing and Extra are packages only go list, or only the own lister,
	// reported. Fields lists one line per differing field of a package
	// both reported.
	Missing, Extra, Fields []string
	// Order lists packages the own lister put before one of their imports.
	Order []string
}

// Same reports whether the listings match.
func (d *ListingDiff) Same() bool {
	return d.Fallback == "" && len(d.Missing)+len(d.Extra)+len(d.Fields)+len(d.Order) == 0
}

// CompareListings lists o with `go list` and with the own lister, and
// returns how they differ.
func CompareListings(o Options) (*ListingDiff, error) {
	env, _ := readGoEnv(o)
	listOptions := o
	var err error
	if listOptions.Patterns, err = expandSkipped(o); err != nil {
		return nil, err
	}
	cmd := exec.Command("go", goListArgs(listOptions)...)
	cmd.Dir = o.Dir
	cmd.Env = o.Env
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("go list: %v: %s", err, strings.TrimSpace(stderr.String()))
	}
	want, err := decodeListing(&stdout)
	if err != nil {
		return nil, err
	}
	d := &ListingDiff{Packages: len(want)}
	got, err := listOwn(o, env)
	if err != nil {
		if u, ok := err.(*unsupported); ok {
			d.Fallback = u.reason
			return d, nil
		}
		return nil, err
	}
	byPath := map[string]*listed{}
	for _, l := range got {
		byPath[l.ImportPath] = l
	}
	seen := map[string]bool{}
	for _, w := range want {
		seen[w.ImportPath] = true
		g := byPath[w.ImportPath]
		if g == nil {
			d.Missing = append(d.Missing, w.ImportPath)
			continue
		}
		d.Fields = append(d.Fields, fieldDiffs(w, g)...)
	}
	for _, g := range got {
		if !seen[g.ImportPath] {
			d.Extra = append(d.Extra, g.ImportPath)
		}
	}
	pos := map[string]int{}
	for i, g := range got {
		pos[g.ImportPath] = i
	}
	for i, g := range got {
		for _, imp := range g.Imports {
			if id := resolvedID(g, imp); id != "" {
				if j, ok := pos[id]; ok && j > i {
					d.Order = append(d.Order, g.ImportPath+" before "+id)
				}
			}
		}
	}
	sort.Strings(d.Missing)
	sort.Strings(d.Extra)
	return d, nil
}

func resolvedID(l *listed, imp string) string {
	if id, ok := l.ImportMap[imp]; ok {
		return id
	}
	return imp
}

// ordered are the lists whose order golyze keeps: files are parsed, and
// imports become dependencies, in this order.
var ordered = map[string]bool{"GoFiles": true, "CgoFiles": true, "Imports": true}

// fieldDiffs compares every field of two listings of one package. Lists
// compare as sets where go list's order carries no meaning.
func fieldDiffs(want, got *listed) []string {
	var out []string
	want, got = comparable(want), comparable(got)
	wv, gv := reflect.ValueOf(*want), reflect.ValueOf(*got)
	t := wv.Type()
	for i := range t.NumField() {
		name := t.Field(i).Name
		a, b := wv.Field(i).Interface(), gv.Field(i).Interface()
		if !ordered[name] {
			a, b = normalize(a), normalize(b)
		} else {
			a, b = orderedList(want, name), orderedList(got, name)
		}
		if !reflect.DeepEqual(a, b) {
			out = append(out, fmt.Sprintf("%s %s: go list %v, own %v", want.ImportPath, name, a, b))
		}
	}
	return out
}

func normalize(v any) any {
	switch x := v.(type) {
	case []string:
		if len(x) == 0 {
			return []string(nil)
		}
		x = slices.Clone(x)
		sort.Strings(x)
		return x
	case map[string]string:
		if len(x) == 0 {
			return map[string]string(nil)
		}
	case *struct{ Err string }:
		if x == nil {
			return ""
		}
		return x.Err
	case []*struct{ Err string }:
		var errs []string
		for _, e := range x {
			errs = append(errs, e.Err)
		}
		sort.Strings(errs)
		return errs
	case *Module:
		if x == nil {
			return Module{}
		}
		return *x
	}
	return v
}

func orderedList(l *listed, field string) []string {
	v := reflect.ValueOf(*l).FieldByName(field).Interface().([]string)
	if len(v) == 0 {
		return nil
	}
	return v
}

// comparable drops the parts of a listing golyze never reads, so that
// they do not count as differences:
//   - the generated main file of a test binary, which go list writes to
//     GOCACHE: golyze skips test mains (Package.IsTestMain);
//   - test files build constraints exclude from a package listed only as
//     a dependency: go reads them, the own lister does not, and golyze
//     neither checks a dependency's tests nor lets these files change
//     anything but the hash that notices edits to the package.
func comparable(l *listed) *listed {
	c := *l
	if c.Name == "main" && c.ForTest == "" && strings.HasSuffix(c.ImportPath, ".test") {
		c.GoFiles = nil
	}
	if c.DepOnly {
		c.IgnoredGoFiles = slices.DeleteFunc(slices.Clone(c.IgnoredGoFiles), func(f string) bool { return strings.HasSuffix(f, "_test.go") })
		c.TestEmbedPatterns, c.XTestEmbedPatterns = nil, nil
	}
	return &c
}

// ListerCost is the CPU and wall time of one listing.
type ListerCost struct {
	CPU, Wall time.Duration
	Fallback  string
}

// MeasureListers lists o once with `go list` and once with the own lister,
// counting each one's CPU: go list's process, and for the own lister this
// process's and the children it starts. The go env both need is read
// first and not counted.
func MeasureListers(o Options) (golist, own ListerCost, err error) {
	env, _ := readGoEnv(o)
	start := time.Now()
	cmd := exec.Command("go", goListArgs(o)...)
	cmd.Dir = o.Dir
	cmd.Env = o.Env
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return golist, own, fmt.Errorf("go list: %v: %s", err, strings.TrimSpace(stderr.String()))
	}
	if _, err := decodeListing(&stdout); err != nil {
		return golist, own, err
	}
	golist = ListerCost{CPU: cmd.ProcessState.UserTime() + cmd.ProcessState.SystemTime(), Wall: time.Since(start)}

	runtime.GC()
	self0, child0 := rusage(syscall.RUSAGE_SELF), rusage(syscall.RUSAGE_CHILDREN)
	start = time.Now()
	_, err = listOwn(o, env)
	own.Wall = time.Since(start)
	own.CPU = rusage(syscall.RUSAGE_SELF) - self0 + rusage(syscall.RUSAGE_CHILDREN) - child0
	if u, ok := err.(*unsupported); ok {
		own.Fallback = u.reason
		err = nil
	}
	return golist, own, err
}

func rusage(who int) time.Duration {
	var ru syscall.Rusage
	_ = syscall.Getrusage(who, &ru)
	return time.Duration(ru.Utime.Nano() + ru.Stime.Nano())
}
