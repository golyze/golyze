package main

import (
	"slices"
	"testing"

	"golang.org/x/tools/go/analysis/passes/modernize"

	"github.com/golyze/golyze/internal/linters"
)

// A rule that golyze has and vettool does not would look like a difference
// everywhere it finds something.
func TestVettoolHasGolyzesRules(t *testing.T) {
	var got, want []string
	for _, a := range slices.Concat(vet, modernize.Suite) {
		got = append(got, a.Name)
	}
	for _, name := range []string{"govet", "modernize"} {
		for _, c := range linters.Get(name).Checks {
			want = append(want, c.Name)
		}
	}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("vettool has %q\ngolyze has %q", got, want)
	}
}
