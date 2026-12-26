package engine

import (
	"bufio"
	"compress/gzip"
	"crypto/sha256"
	"encoding/gob"
	"errors"
	"flag"
	"fmt"
	"go/token"
	"io/fs"
	"os"

	"strings"
	"sync"

	"golang.org/x/tools/go/analysis"

	"github.com/golyze/golyze/internal/driver"
	"github.com/golyze/golyze/internal/load"
)

// DepFactsEnv names a file with the facts of Go rules about the packages of other
// modules and the standard library. A run reads the facts of the packages that the
// file has under their present key, and computes those of all others. With
// DepFactsEnv+"_WRITE" set, it writes the file from what it computed.
//
// EXPERIMENT. The file would be in the repository, as go.sum is: it changes with
// go.mod, the Go rules with facts and the toolchain, and its facts are exact.
const DepFactsEnv = "GOLYZE_EXPERIMENT_DEPFACTS"

type depKey [12]byte

type depFacts struct {
	name   string
	writes bool
	keys   map[*load.Package]depKey // of those that can be in the file
	have   map[depKey][]byte
	mu     sync.Mutex
	found  map[depKey][]byte
}

// openDepFacts returns nil without DepFactsEnv.
func openDepFacts(g *load.Graph, _ *token.FileSet, _ Options, analyzers []*analysis.Analyzer) *depFacts {
	name := os.Getenv(DepFactsEnv)
	if name == "" {
		return nil
	}
	d := &depFacts{name: name, writes: os.Getenv(DepFactsEnv+"_WRITE") != "", keys: map[*load.Package]depKey{}, found: map[depKey][]byte{}}
	// What decides the facts of all packages: the rules with facts, and the build.
	// The rules are named by the binary that has them.
	var base strings.Builder
	fmt.Fprintf(&base, "%s\x00", g.Toolchain)
	for _, k := range []string{"GOOS", "GOARCH", "GOFLAGS", "CGO_ENABLED", "GOEXPERIMENT"} {
		fmt.Fprintf(&base, "%s=%s\x00", k, g.GoEnv[k])
	}
	for _, a := range driver.FactAnalyzers(analyzers) {
		fmt.Fprintf(&base, "%s\x00", a.Name)
		a.Flags.VisitAll(func(f *flag.Flag) { fmt.Fprintf(&base, "%s=%s\x00", f.Name, f.Value) })
	}
	var keyOf func(p *load.Package) (depKey, bool)
	keyOf = func(p *load.Package) (depKey, bool) {
		if k, ok := d.keys[p]; ok {
			return k, k != depKey{}
		}
		d.keys[p] = depKey{}
		// Only what cannot change under its version: not the main modules, a
		// module from a directory, or a package that a test recompiles.
		if p.ForTest != "" || p.RunsCgo || !p.Standard && (p.Module == nil || p.Module.Main || p.Module.Version == "") {
			return depKey{}, false
		}
		h := sha256.New()
		fmt.Fprintf(h, "%s%s\x00", base.String(), p.ID)
		if !p.Standard {
			fmt.Fprintf(h, "%s@%s\x00", p.Module.Path, p.Module.Version)
		}
		for _, q := range p.Imports {
			k, ok := keyOf(q)
			if !ok {
				return depKey{}, false
			}
			h.Write(k[:])
		}
		k := depKey(h.Sum(nil)[:12])
		d.keys[p] = k
		return k, true
	}
	for _, p := range g.Packages {
		keyOf(p)
	}
	if d.writes {
		return d
	}
	if f, err := os.Open(name); err == nil {
		defer func() { _ = f.Close() }()
		if z, err := gzip.NewReader(bufio.NewReader(f)); err == nil {
			_ = gob.NewDecoder(z).Decode(&d.have)
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return d
}

func (d *depFacts) facts(p *load.Package) ([]byte, bool) {
	if d == nil {
		return nil, false
	}
	k := d.keys[p]
	if k == (depKey{}) {
		return nil, false
	}
	b, ok := d.have[k]
	return b, ok
}

func (d *depFacts) add(f driver.Finished) {
	if d == nil || !d.writes || f.Skipped || f.Unit.Types == nil {
		return
	}
	if k := d.keys[f.Unit.Pkg]; k != (depKey{}) {
		d.mu.Lock()
		d.found[k] = f.Facts
		d.mu.Unlock()
	}
}

func (d *depFacts) write() error {
	if d == nil || !d.writes {
		return nil
	}
	f, err := os.Create(d.name)
	if err != nil {
		return err
	}
	z, _ := gzip.NewWriterLevel(f, gzip.BestCompression)
	if err := gob.NewEncoder(z).Encode(d.found); err != nil {
		return err
	}
	return errors.Join(z.Close(), f.Close())
}
