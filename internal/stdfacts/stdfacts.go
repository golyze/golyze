// Package stdfacts ships the facts of the standard library inside the golyze
// binary.
//
// Facts analyzers must run on every package a linted package imports, and
// for small modules the standard library is most of that work: on
// spf13/cobra it was 80% of the CPU time of a cold run. The standard
// library is the same for every module built with one toolchain, so golyze
// computes its facts when golyze is built, for each toolchain and target it
// supports, and a run whose build matches one of them type-checks the
// standard library without function bodies and reads the facts from here.
// Any other build computes them as before.
package stdfacts

import (
	"bytes"
	"compress/gzip"
	"embed"
	"encoding/binary"
	"encoding/gob"
	"flag"
	"fmt"
	"io"
	"maps"
	"path"
	"slices"
	"sort"
	"strings"
	"sync"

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
	// Types is the export data of each package, by import path; only
	// written, see LoadTypes.
	Types map[string][]byte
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

// Load returns the bundle for key, or nil when golyze has none or it was
// computed with other flags for one of analyzers. An analyzer that the bundle
// lacks, such as a published one that is not built in, does not rule it out:
// Flags of the bundle says whose facts it has.
func Load(key string, analyzers []*analysis.Analyzer) (*Bundle, error) {
	if key == "" {
		return nil, nil
	}
	f, err := data.Open(path.Join("data", key+".gob.gz"))
	if err != nil {
		return nil, nil
	}
	defer func() { _ = f.Close() }()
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
		if got, ok := b.Flags[name]; ok && got != flags {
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

// Keys lists the bundles golyze carries.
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

// Types is the export data of every standard library package for one
// build, so a run reads their types instead of parsing and checking them
// (40 to 110ms on the critical path of every cold run). Each package is
// compressed alone and decompressed when asked for: an edit run needs a
// few of them and should not pay for the rest.
type Types struct {
	packages map[string][]byte // gzip of gcexportdata, by import path
}

// typesWire is the encoded form of Types, sorted to keep files
// reproducible.
type typesWire struct {
	Key      string
	Packages []struct {
		Path string
		Data []byte
	}
}

// LoadTypes returns the export data for key, or nil when golyze has none.
func LoadTypes(key string) (*Types, error) {
	if key == "" {
		return nil, nil
	}
	f, err := data.Open(path.Join("data", key+".types.gob"))
	if err != nil {
		return nil, nil
	}
	defer func() { _ = f.Close() }()
	var w typesWire
	if err := gob.NewDecoder(f).Decode(&w); err != nil {
		return nil, fmt.Errorf("standard library types %s: %w", key, err)
	}
	t := &Types{packages: make(map[string][]byte, len(w.Packages))}
	for _, p := range w.Packages {
		t.packages[p.Path] = p.Data
	}
	return t, nil
}

// Package returns a function that decompresses the export data of the package with the
// import path, or nil when the bundle does not have it.
func (t *Types) Package(importPath string) func() ([]byte, error) {
	z, ok := t.packages[importPath]
	if !ok {
		return nil
	}
	return func() ([]byte, error) { return decompress(z) }
}

// decompressors are used again: a new one allocates 40KB, more than most packages take.
var decompressors = sync.Pool{New: func() any { return new(gzip.Reader) }}

func decompress(z []byte) ([]byte, error) {
	zr := decompressors.Get().(*gzip.Reader)
	defer decompressors.Put(zr)
	if err := zr.Reset(bytes.NewReader(z)); err != nil {
		return nil, err
	}
	var out bytes.Buffer
	if len(z) > 4 { // gzip ends with the size
		out.Grow(int(binary.LittleEndian.Uint32(z[len(z)-4:])) + bytes.MinRead)
	}
	_, err := out.ReadFrom(zr)
	return out.Bytes(), err
}

// WriteTypes encodes export data, by import path, in the form LoadTypes
// reads.
func WriteTypes(w io.Writer, key string, packages map[string][]byte) error {
	out := typesWire{Key: key}
	for _, k := range slices.Sorted(maps.Keys(packages)) {
		var z bytes.Buffer
		zw, _ := gzip.NewWriterLevel(&z, gzip.BestCompression)
		if _, err := zw.Write(packages[k]); err != nil {
			return err
		}
		if err := zw.Close(); err != nil {
			return err
		}
		out.Packages = append(out.Packages, struct {
			Path string
			Data []byte
		}{k, z.Bytes()})
	}
	return gob.NewEncoder(w).Encode(out)
}
