package main

import (
	"runtime"
	"testing"

	"golang.org/x/tools/go/analysis"

	"github.com/wadackel/golyze/internal/driver"
	golyzelinters "github.com/wadackel/golyze/internal/linters"
	"github.com/wadackel/golyze/internal/stdfacts"
)

// TestStdFactsCoverCorpusGo checks the embedded bundle serves the Go release
// the corpus pins: without it every measured run computes the standard
// library's facts and cold runs slow down by a second or more.
func TestStdFactsCoverCorpusGo(t *testing.T) {
	if runtime.GOOS != "darwin" || runtime.GOARCH != "arm64" {
		t.Skip("bundles exist for darwin/arm64 only")
	}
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
	for _, cgo := range []string{"0", "1"} {
		key := "go" + c.Go + "-darwin-arm64-cgo" + cgo
		b, err := stdfacts.Load(key, facts)
		if err != nil {
			t.Fatal(err)
		}
		if b == nil {
			t.Errorf("no current standard library bundle %s (have %v): run `just stdfacts`", key, stdfacts.Keys())
		}
		if ty, err := stdfacts.LoadTypes(key); err != nil || ty == nil {
			t.Errorf("no standard library types %s (%v): run `just stdfacts`", key, err)
		}
	}
}
