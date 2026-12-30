package driver

import (
	"maps"
	"reflect"
	"testing"

	"golang.org/x/tools/go/analysis"
	"honnef.co/go/tools/analysis/facts/purity"
)

func TestAnswersEncode(t *testing.T) {
	registerFacts([]*analysis.Analyzer{purity.Lazy})
	pure := &purity.IsPure{}
	for _, all := range []map[string]analysis.Fact{
		{"a 1": nil},
		{"a 1": pure},
		{"a 1": nil, "b 2": pure, "c 3": nil, "d 4": pure},
	} {
		var got answers
		got.decode((&answers{found: all}).encode())
		delete(got.kept, "") // no question is empty
		if !maps.EqualFunc(got.kept, all, func(a, b analysis.Fact) bool { return reflect.DeepEqual(a, b) }) {
			t.Errorf("got %v, want %v", got.kept, all)
		}
		// What an earlier run found stays.
		again := answers{kept: got.kept, found: map[string]analysis.Fact{"new 5": nil}}
		var both answers
		both.decode(again.encode())
		if _, ok := both.kept["new 5"]; !ok || len(both.kept) < len(all)+1 {
			t.Errorf("got %v after another run", both.kept)
		}
	}
	for _, damaged := range []string{"", "x", "a\n\nb\n\nnot gob"} {
		var got answers
		if got.decode([]byte(damaged)); got.kept != nil {
			t.Errorf("%q: got %v", damaged, got.kept)
		}
	}
}
