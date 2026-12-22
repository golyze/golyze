package engine

import (
	"bytes"
	"encoding/gob"
	"os"
	"time"

	"golang.org/x/tools/go/analysis"

	"github.com/wadackel/golyze/internal/driver"
	"github.com/wadackel/golyze/internal/linters"
	"github.com/wadackel/golyze/internal/stdfacts"
)

// Throwaway prototype: the worker without the built-in linters cannot decode
// their facts, so the full golyze leaves it those of ctrlflow alone.

func slimWorker() bool { return os.Getenv("GOLYZE_EXP_OUT") != "" }

func slimFactsPath(o Options, key string) string { return o.CacheDir + "-ctrlflow-" + key }

func writeSlimFacts(o Options, key string, b *stdfacts.Bundle) {
	p := slimFactsPath(o, key)
	if _, err := os.Stat(p); err == nil || o.CacheDir == "" {
		return
	}
	var all []*analysis.Analyzer
	for _, l := range linters.All() {
		for _, c := range l.Checks {
			if c.Analyzer != nil {
				all = append(all, c.Analyzer)
			}
		}
	}
	driver.RegisterFacts(all)
	m := map[string][]byte{}
	for path, data := range b.Packages {
		if f := driver.OnlyFacts(data, "ctrlflow"); f != nil {
			m[path] = f
		}
	}
	var buf bytes.Buffer
	if gob.NewEncoder(&buf).Encode(m) == nil && os.WriteFile(p+".tmp", buf.Bytes(), 0o644) == nil {
		_ = os.Rename(p+".tmp", p)
	}
}

func readSlimFacts(o Options, key string, analyzers []*analysis.Analyzer) map[string][]byte {
	needs := false
	var walk func(a *analysis.Analyzer)
	walk = func(a *analysis.Analyzer) {
		needs = needs || a.Name == "ctrlflow"
		for _, r := range a.Requires {
			walk(r)
		}
	}
	for _, a := range analyzers {
		walk(a)
	}
	if !needs {
		return nil
	}
	for range 500 {
		if b, err := os.ReadFile(slimFactsPath(o, key)); err == nil {
			var m map[string][]byte
			if gob.NewDecoder(bytes.NewReader(b)).Decode(&m) == nil {
				return m
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	panic("prototype: no ctrlflow facts for the small worker")
}
