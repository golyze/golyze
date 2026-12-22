package driver

import (
	"bytes"
	"crypto/sha256"
	"encoding/gob"
	"encoding/json"
	"fmt"
	"io"
	"reflect"
	"slices"
	"sort"
	"strings"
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

// RegisterFacts registers the fact types of analyzers and what they
// require, for facts bundles written by a run of other analyzers.
func RegisterFacts(analyzers []*analysis.Analyzer) {
	registerFacts(factAnalyzers(closure(analyzers)))
}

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

// fixFactTypeIDs makes gob number the fact types of analyzers now, in a
// fixed order. gob numbers a type when a process first encodes it and
// writes the number into the stream, so facts encoded as packages finish,
// in an order that changes between runs, would otherwise change bytes.
func fixFactTypeIDs(analyzers []*analysis.Analyzer) {
	sorted := slices.SortedStableFunc(slices.Values(analyzers), func(a, b *analysis.Analyzer) int { return strings.Compare(a.Name, b.Name) })
	for _, a := range sorted {
		for _, f := range a.FactTypes {
			t := reflect.TypeOf(f)
			v := reflect.Zero(t)
			if t.Kind() == reflect.Pointer {
				v = reflect.New(t.Elem())
			}
			fact, _ := v.Interface().(analysis.Fact)
			_ = gob.NewEncoder(io.Discard).Encode([]gobFact{{a.Name, "", fact}})
		}
	}
}

// encodeFacts serializes the facts a package's analyzers exported, and
// digests them. The bytes are not stable across processes (gob numbers
// types in the order a process first meets them), so the digest hashes a
// JSON rendering of each fact instead; two runs that compute the same facts
// agree on it.
func encodeFacts(n *node) ([]byte, [32]byte, error) {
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
		return nil, [32]byte{}, nil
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
		return nil, [32]byte{}, fmt.Errorf("encoding facts of %s: %w", n.unit.Pkg.ID, err)
	}
	h := sha256.New()
	for _, gf := range out {
		fmt.Fprintf(h, "%s\x00%s\x00%T\x00", gf.Analyzer, gf.Object, gf.Fact)
		if b, err := json.Marshal(gf.Fact); err == nil {
			h.Write(b)
		} else {
			fmt.Fprintf(h, "%#v", gf.Fact)
		}
		h.Write([]byte{0})
	}
	var sum [32]byte
	h.Sum(sum[:0])
	return buf.Bytes(), sum, nil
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
		if err != nil && n.fromExport {
			// Export data holds only what importers can reach, so a fact
			// about anything else has no reader.
			continue
		}
		if err != nil {
			// The bundle came from different sources than were checked:
			// refuse it rather than run with partial facts.
			return fmt.Errorf("facts of %s: %s: %w", n.unit.Pkg.ID, gf.Object, err)
		}
		n.objFacts[a][objKey{obj, reflect.TypeOf(gf.Fact)}] = gf.Fact
	}
	return nil
}

// OnlyFacts keeps the facts of one analyzer. Prototype.
func OnlyFacts(data []byte, analyzer string) []byte {
	var in []gobFact
	if len(data) == 0 || gob.NewDecoder(bytes.NewReader(data)).Decode(&in) != nil {
		return nil
	}
	in = slices.DeleteFunc(in, func(f gobFact) bool { return f.Analyzer != analyzer })
	if len(in) == 0 {
		return nil
	}
	var buf bytes.Buffer
	if gob.NewEncoder(&buf).Encode(in) != nil {
		return nil
	}
	return buf.Bytes()
}
