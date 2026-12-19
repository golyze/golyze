// Package stdfacts ships the facts of the standard library inside the golt
// binary.
//
// Facts analyzers must run on every package a linted package imports, and
// for small modules the standard library is most of that work: on
// spf13/cobra it was 80% of the CPU time of a cold run. The standard
// library is the same for every module built with one toolchain, so golt
// computes its facts when golt is built, for each toolchain and target it
// supports, and a run whose build matches one of them type-checks the
// standard library without function bodies and reads the facts from here.
// Any other build computes them as before.
package stdfacts

import (
	"compress/gzip"
	"embed"
	"encoding/gob"
	"flag"
	"fmt"
	"io"
	"maps"
	"path"
	"slices"
	"sort"
	"strings"

	"golang.org/x/tools/go/analysis"
)

//go:embed data
var data embed.FS

// Bundle is the facts of every standard library package for one build.
type Bundle struct {
	Key string
	// Flags records the flag values of each facts analyzer, which can
	// change the facts it computes.
	Flags    map[string]string
	Packages map[string][]byte // by import path
}

// Key names a build, or is empty for a build no bundle can describe:
// build tags and GOEXPERIMENT select other files in the standard library.
func Key(toolchain string, goEnv map[string]string, tags []string) string {
	if toolchain == "" || len(tags) > 0 || goEnv["GOEXPERIMENT"] != "" || strings.Contains(goEnv["GOFLAGS"], "-tags") {
		return ""
	}
	goos, goarch, cgo := goEnv["GOOS"], goEnv["GOARCH"], goEnv["CGO_ENABLED"]
	if goos == "" || goarch == "" || cgo == "" {
		return ""
	}
	return fmt.Sprintf("%s-%s-%s-cgo%s", toolchain, goos, goarch, cgo)
}

// Flags describes the flag values of analyzers, by analyzer name.
func Flags(analyzers []*analysis.Analyzer) map[string]string {
	out := map[string]string{}
	for _, a := range analyzers {
		var kv []string
		a.Flags.VisitAll(func(f *flag.Flag) { kv = append(kv, f.Name+"="+f.Value.String()) })
		sort.Strings(kv)
		out[a.Name] = strings.Join(kv, " ")
	}
	return out
}

// Load returns the bundle for key, or nil when golt has none or it was
// computed with other flags for one of analyzers.
func Load(key string, analyzers []*analysis.Analyzer) (*Bundle, error) {
	if key == "" {
		return nil, nil
	}
	f, err := data.Open(path.Join("data", key+".gob.gz"))
	if err != nil {
		return nil, nil
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		return nil, err
	}
	var w wire
	if err := gob.NewDecoder(zr).Decode(&w); err != nil {
		return nil, fmt.Errorf("standard library facts %s: %w", key, err)
	}
	b := Bundle{Key: w.Key, Flags: map[string]string{}, Packages: make(map[string][]byte, len(w.Packages))}
	for _, kv := range w.Flags {
		b.Flags[kv[0]] = kv[1]
	}
	for _, p := range w.Packages {
		b.Packages[p.Path] = p.Facts
	}
	for name, flags := range Flags(analyzers) {
		if got, ok := b.Flags[name]; !ok || got != flags {
			return nil, nil
		}
	}
	return &b, nil
}

// wire is the encoded form of a Bundle: gob writes maps in iteration
// order, and sorted slices keep the files reproducible.
type wire struct {
	Key      string
	Flags    [][2]string
	Packages []struct {
		Path  string
		Facts []byte
	}
}

// Write encodes a bundle in the form Load reads.
func Write(w io.Writer, b *Bundle) error {
	out := wire{Key: b.Key}
	for _, k := range slices.Sorted(maps.Keys(b.Flags)) {
		out.Flags = append(out.Flags, [2]string{k, b.Flags[k]})
	}
	for _, k := range slices.Sorted(maps.Keys(b.Packages)) {
		out.Packages = append(out.Packages, struct {
			Path  string
			Facts []byte
		}{k, b.Packages[k]})
	}
	zw, _ := gzip.NewWriterLevel(w, gzip.BestCompression)
	if err := gob.NewEncoder(zw).Encode(out); err != nil {
		return err
	}
	return zw.Close()
}

// Keys lists the bundles golt carries.
func Keys() []string {
	entries, _ := data.ReadDir("data")
	var out []string
	for _, e := range entries {
		if k, ok := strings.CutSuffix(e.Name(), ".gob.gz"); ok {
			out = append(out, k)
		}
	}
	slices.Sort(out)
	return out
}
