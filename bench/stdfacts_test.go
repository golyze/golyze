package main

import (
	"slices"
	"testing"

	"golang.org/x/tools/go/analysis"

	"github.com/golyze/golyze/internal/driver"
	golyzelinters "github.com/golyze/golyze/internal/linters"
	"github.com/golyze/golyze/internal/stdfacts"
)

// TestStdFactsCoverCorpusGo checks that the embedded bundles serve every
// analyzer, and the Go release the corpus pins: a run without one computes the
// standard library's facts, which can more than double the time of a cold run.
func TestStdFactsCoverCorpusGo(t *testing.T) {
	c, err := loadCorpus("corpus.json")
	if err != nil {
		t.Fatal(err)
	}
	var all []*analysis.Analyzer
	for _, l := range golyzelinters.All() {
		for _, chk := range l.Checks {
			all = append(all, chk.Analyzer)
		}
	}
	driver.RegisterFacts(all)
	facts := driver.FactAnalyzers(all)
	// All of them on every platform: CI runs the tests on Linux only.
	keys := stdfacts.Keys()
	for _, target := range []string{"darwin-arm64", "linux-amd64"} {
		for _, cgo := range []string{"0", "1"} {
			if key := "go" + c.Go + "-" + target + "-cgo" + cgo; !slices.Contains(keys, key) {
				keys = append(keys, key)
			}
		}
	}
	const update = "run the workflow stdfacts.yaml on your branch and commit the files of its artifacts"
	for _, key := range keys {
		b, err := stdfacts.Load(key, facts)
		if err != nil {
			t.Fatal(err)
		}
		if b == nil {
			t.Errorf("the standard library bundle %s is missing, or lacks an analyzer or its options: %s", key, update)
		}
		if ty, err := stdfacts.LoadTypes(key); err != nil || ty == nil {
			t.Errorf("no standard library types %s (%v): %s", key, err, update)
		}
	}
}
