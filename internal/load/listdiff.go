package load

import (
	"bytes"
	"context"
	"fmt"
	"reflect"
	"runtime"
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
	env := ReadGoEnv(o)
	listOptions := o
	var err error
	if listOptions.Patterns, err = expandSkipped(o); err != nil {
		return nil, err
	}
	out, err := o.goCommand().Output(context.Background(), goListArgs(listOptions)...)
	if err != nil {
		return nil, err
	}
	want, err := decodeListing(bytes.NewReader(out))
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

// fieldDiffs compares every field of two listings of one package, lists with
// their order: files are parsed, and imports become dependencies, in it, and the
// hash of a package is of its lists. A run by one lister must find what a run by
// the other one stored.
func fieldDiffs(want, got *listed) []string {
	var out []string
	want, got = comparable(want), comparable(got)
	wv, gv := reflect.ValueOf(*want), reflect.ValueOf(*got)
	t := wv.Type()
	for i := range t.NumField() {
		name := t.Field(i).Name
		a, b := normalize(wv.Field(i).Interface()), normalize(gv.Field(i).Interface())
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

// comparable drops the part of a listing that golyze never reads, so that
// it does not count as a difference: the generated main file of a test binary,
// which go list writes to GOCACHE. golyze skips test mains (Package.IsTestMain).
func comparable(l *listed) *listed {
	c := *l
	if c.Name == "main" && c.ForTest == "" && strings.HasSuffix(c.ImportPath, ".test") {
		c.GoFiles = nil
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
	env := ReadGoEnv(o)
	start := time.Now()
	r, err := o.goCommand().Run(context.Background(), goListArgs(o)...)
	if err != nil {
		return golist, own, err
	}
	if _, err := decodeListing(bytes.NewReader(r.Stdout)); err != nil {
		return golist, own, err
	}
	golist = ListerCost{CPU: r.CPU, Wall: time.Since(start)}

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
