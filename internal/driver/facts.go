package driver

import (
	"bytes"
	"encoding/gob"
	"fmt"
	"reflect"
	"sort"
	"sync"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/types/objectpath"
)

// gobFact is one serialized fact. Facts on objects other packages cannot
// name (objectpath has no path for them) are dropped, as go vet drops them:
// no importer can ask for them.
type gobFact struct {
	Analyzer string
	Object   objectpath.Path // empty for a package fact
	Fact     analysis.Fact
}

var registered sync.Map

// registerFacts registers the fact types of analyzers with gob, as
// unitchecker does.
func registerFacts(analyzers []*analysis.Analyzer) {
	for _, a := range analyzers {
		for _, f := range a.FactTypes {
			if _, dup := registered.LoadOrStore(reflect.TypeOf(f), true); !dup {
				gob.Register(f)
			}
		}
	}
}

// encodeFacts serializes the facts a package's analyzers exported.
func encodeFacts(n *node) ([]byte, error) {
	var out []gobFact
	var enc objectpath.Encoder
	for a, facts := range n.objFacts {
		for k, f := range facts {
			path, err := enc.For(k.obj)
			if err != nil {
				continue
			}
			out = append(out, gobFact{a.Name, path, f})
		}
	}
	for a, facts := range n.pkgFacts {
		for _, f := range facts {
			out = append(out, gobFact{a.Name, "", f})
		}
	}
	if len(out) == 0 {
		return nil, nil
	}
	// Map order would make the bytes differ between runs; sorted output
	// keeps generated files reproducible.
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Analyzer != b.Analyzer {
			return a.Analyzer < b.Analyzer
		}
		if a.Object != b.Object {
			return a.Object < b.Object
		}
		return reflect.TypeOf(a.Fact).String() < reflect.TypeOf(b.Fact).String()
	})
	var buf bytes.Buffer
	if err := gob.NewEncoder(&buf).Encode(out); err != nil {
		return nil, fmt.Errorf("encoding facts of %s: %w", n.unit.Pkg.ID, err)
	}
	return buf.Bytes(), nil
}

// decodeFacts fills a package's fact maps from encodeFacts output, for the
// analyzers in byName.
func decodeFacts(n *node, data []byte, byName map[string]*analysis.Analyzer) error {
	if len(data) == 0 {
		return nil
	}
	var in []gobFact
	if err := gob.NewDecoder(bytes.NewReader(data)).Decode(&in); err != nil {
		return fmt.Errorf("decoding facts of %s: %w", n.unit.Pkg.ID, err)
	}
	for _, gf := range in {
		a := byName[gf.Analyzer]
		if a == nil || n.objFacts[a] == nil {
			continue
		}
		if gf.Object == "" {
			n.pkgFacts[a][reflect.TypeOf(gf.Fact)] = gf.Fact
			continue
		}
		obj, err := objectpath.Object(n.unit.Types, gf.Object)
		if err != nil {
			// The bundle came from different sources than were checked:
			// refuse it rather than run with partial facts.
			return fmt.Errorf("facts of %s: %s: %w", n.unit.Pkg.ID, gf.Object, err)
		}
		n.objFacts[a][objKey{obj, reflect.TypeOf(gf.Fact)}] = gf.Fact
	}
	return nil
}
