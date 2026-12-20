package buildir

import (
	"fmt"
	"go/types"
	"maps"
	"reflect"
	"slices"
	"testing"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/analysistest"
	"honnef.co/go/tools/analysis/facts/nilness"
	"honnef.co/go/tools/analysis/facts/purity"
	"honnef.co/go/tools/go/ir"
)

// TestGeneratedFacts checks that the functions of a generated file get
// the same nilness and purity facts with and without their bodies left
// out, and which bodies are left out.
func TestGeneratedFacts(t *testing.T) {
	for _, a := range []*analysis.Analyzer{nilness.Analysis, purity.Analyzer} {
		t.Run(a.Name, func(t *testing.T) {
			skipped := facts(t, a, true)
			built := facts(t, a, false)
			if len(built) == 0 {
				t.Fatal("no facts: the test data no longer exercises the analyzer")
			}
			for _, k := range slices.Sorted(maps.Keys(built)) {
				if skipped[k] != built[k] {
					t.Errorf("%s: %q with bodies left out, %q with all bodies", k, skipped[k], built[k])
				}
			}
			for _, k := range slices.Sorted(maps.Keys(skipped)) {
				if _, ok := built[k]; !ok {
					t.Errorf("%s: %q only with bodies left out", k, skipped[k])
				}
			}
		})
	}
	skipBodies = true
	for _, r := range analysistest.Run(ignore{}, analysistest.TestData(), Analyzer, "gen") {
		if r.Err != nil {
			t.Fatal(r.Err)
		}
		blocks := map[string]bool{}
		for _, fn := range reflect.ValueOf(r.Result).Elem().FieldByName("SrcFuncs").Interface().([]*ir.Function) {
			blocks[fn.Name()] = fn.Blocks != nil
		}
		for name, want := range map[string]bool{"Join": false, "Get": false, "NoResult": false, "Ptr": true, "Sum": true, "Generic": true, "use": true} {
			if blocks[name] != want {
				t.Errorf("%s has a body: %v, want %v", name, blocks[name], want)
			}
		}
	}
}

func facts(t *testing.T, a *analysis.Analyzer, skip bool) map[string]string {
	t.Helper()
	old := skipBodies
	skipBodies = skip
	defer func() { skipBodies = old }()
	out := map[string]string{}
	for _, r := range analysistest.Run(ignore{}, analysistest.TestData(), a, "gen") {
		for obj, fs := range r.Facts {
			if r.Err != nil {
				t.Fatal(r.Err)
			}
			if obj == nil {
				continue
			}
			name := obj.Name()
			if f, ok := obj.(*types.Func); ok {
				name = f.FullName()
			}
			out[name] = fmt.Sprint(fs)
		}
	}
	return out
}

// ignore drops analysistest's complaints about facts the test data does
// not annotate: the test compares the facts of two runs instead.
type ignore struct{}

func (ignore) Errorf(string, ...any) {}
