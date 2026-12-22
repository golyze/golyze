package engine

import (
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/suppress"
)

// foreignFindings are the findings in testdata/foreign, which has a directory
// for each reader of suppression comments. Under "" are those that no comment
// hides, and under a reader those that its comments hide.
var foreignFindings = map[string][]string{
	"": {
		"contextcheck/b.go:7:6",
		"exhaustive/a.go:32:2",
		"exhaustive/b.go:14:2", // enforced by a comment
		"exhaustruct/a.go:10:23",
		"ginkgolinter/a.go:8:2",
		"gocognit/a.go:11:1",
		"godoclint/a.go:13:1",
		"gosec/a.go:18:11",
		"makezero/a.go:6:6",
		"nilerr/a.go:9:3",
		"nolint/a.go:8:11",
		"revive/a.go:8:6",
		"unused/a.go:8:6",
		"unused/a.go:11:6", // //lint:ignore for staticcheck, which golyze never honored
	},
	suppress.Nolint: {"nolint/a.go:6:11", "nolint/a.go:7:11", "nolint/a.go:13:11"},
	// The comment stands in another file than the finding.
	"contextcheck":   {"contextcheck/b.go:6:7"},
	"exhaustive":     {"exhaustive/a.go:11:13", "exhaustive/a.go:16:11", "exhaustive/a.go:23:2", "exhaustive/a.go:28:2"},
	"exhaustruct":    {"exhaustruct/a.go:6:9", "exhaustruct/a.go:9:7"},
	"exhaustruct_v5": {"exhaustruct_v5/a.go:11:9", "exhaustruct_v5/a.go:16:7", "exhaustruct_v5/a.go:17:7", "exhaustruct_v5/a.go:18:7", "exhaustruct_v5/a.go:19:18"},
	"ginkgolinter":   {"ginkgolinter/a.go:7:2", "ginkgolinter/file.go:7:2"},
	"gocognit":       {"gocognit/a.go:4:1"},
	"gocyclo":        {"gocyclo/a.go:4:1", "gocyclo/a.go:13:9"},
	"godoclint":      {"godoclint/a.go:3:1", "godoclint/a.go:8:1", "godoclint/file.go:5:1"},
	"gosec":          {"gosec/a.go:6:12", "gosec/a.go:10:11", "gosec/a.go:14:29", "gosec/a.go:27:9"},
	"iface":          {"iface/a.go:3:6", "iface/a.go:6:6", "iface/a.go:10:2", "iface/a.go:15:2", "iface/a.go:16:2", "iface/a.go:22:3"},
	"makezero":       {"makezero/a.go:5:6"},
	"nilerr":         {"nilerr/a.go:6:3"},
	"revive":         {"revive/a.go:4:6", "revive/a.go:10:6", "revive/a.go:13:6", "revive/a.go:15:1", "revive/a.go:16:16"},
	"unused":         {"unused/a.go:4:6", "unused/a.go:6:6", "unused/file.go:5:6"},
}

// TestDisregardBesideAnother: exhaustruct_v5 keeps the first of two directives
// for a line, so a disregarded one must not displace the other.
func TestDisregardBesideAnother(t *testing.T) {
	dir := t.TempDir()
	writeTree(t, dir, map[string]string{
		"go.mod":      "module example.com/m\n\ngo 1.27\n",
		"golyze.yaml": "rules:\n  exhaustruct_v5/missing-struct-fields: { level: error, options: { explicit-mode: true } }\n",
		"a.go":        "package m\n\ntype T struct{ A, B int }\n\n//exhaustruct:ignore\nvar x = T{A: 1} //exhaustruct:enforce\n",
	})
	cfg, err := config.Load(filepath.Join(dir, "golyze.yaml"), Presets)
	if err != nil {
		t.Fatal(err)
	}
	res, err := Run(Options{Dir: dir, Patterns: []string{"./..."}, Config: cfg, Disregard: []string{"exhaustruct_v5"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Issues) != 1 || res.Issues[0].Text != "m.T is missing field B" {
		t.Errorf("got %+v", res.Issues)
	}
}

// TestDisregard makes each reader disregard its comments in turn, with one
// cache for all runs.
func TestDisregard(t *testing.T) {
	// godoclint checks only files below the working directory.
	dir, err := filepath.Abs("testdata/foreign")
	if err != nil {
		t.Fatal(err)
	}
	cacheDir := t.TempDir()
	check := func(disregard ...string) {
		t.Helper()
		cfg, err := config.Load(filepath.Join(dir, "golyze.yaml"), Presets)
		if err != nil {
			t.Fatal(err)
		}
		res, err := Run(Options{Dir: dir, Patterns: []string{"./..."}, Config: cfg, CacheDir: cacheDir, Disregard: disregard})
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Errors) > 0 {
			t.Fatal(res.Errors)
		}
		got := map[string]string{}
		for _, is := range res.Issues {
			rel, _ := filepath.Rel(dir, is.Pos.Filename)
			got[fmt.Sprintf("%s:%d:%d", filepath.ToSlash(rel), is.Pos.Line, is.Pos.Column)] = is.Text
		}
		want := slices.Clone(foreignFindings[""])
		for _, reader := range disregard {
			want = append(want, foreignFindings[reader]...)
		}
		for _, at := range want {
			if _, ok := got[at]; !ok {
				t.Errorf("disregarding %q: no finding at %s", disregard, at)
			}
			delete(got, at)
		}
		for _, at := range slices.Sorted(maps.Keys(got)) {
			t.Errorf("disregarding %q: unexpected finding at %s: %s", disregard, at, got[at])
		}
	}
	check()
	for _, reader := range suppress.Readers() {
		if len(foreignFindings[reader]) == 0 {
			t.Errorf("testdata/foreign has nothing that the comments of %s hide", reader)
		}
		check(reader)
	}
	check(suppress.Readers()...)
	check()

	_, err = Run(Options{Dir: dir, Config: &config.Config{}, Disregard: []string{"errcheck"}})
	if err == nil || !strings.Contains(err.Error(), `"errcheck"`) {
		t.Errorf("a linter without comments of its own: got error %v", err)
	}
}
