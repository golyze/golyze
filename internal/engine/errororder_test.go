package engine

import (
	"errors"
	"slices"
	"testing"

	"golang.org/x/tools/go/analysis"

	"github.com/golyze/golyze/internal/config"
)

func TestErrorOrder(t *testing.T) {
	fails := func(name string) *analysis.Analyzer {
		return &analysis.Analyzer{Name: name, Doc: name, Run: func(*analysis.Pass) (any, error) { return nil, errors.New("failed") }}
	}
	GoRules, IsWorker = []*analysis.Analyzer{fails("second"), fails("first")}, true
	t.Cleanup(func() { GoRules, IsWorker = nil, false })
	files := map[string]string{".golyze.yaml": "rules:\n  local/first: error\n  local/second: error\n"}
	// p10 comes after p1, though "p10: " sorts before "p1: ".
	dirs := []string{"p1", "p1/sub", "p10", "p2", "p3", "p4", "p5", "p6"}
	var want []string
	for _, dir := range dirs {
		files[dir+"/p.go"] = "package p\n"
		for _, rule := range []string{"first", "second"} {
			want = append(want, "example.com/m/"+dir+": "+rule+": failed")
		}
	}
	n := newNestedTree(t, files)
	// The second run prints what the first one kept.
	for range 2 {
		res, err := Run(Options{Dir: n.dir, Patterns: []string{"./..."}, Configs: config.Nearest(Presets), CacheDir: n.cache})
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, e := range res.Errors {
			got = append(got, e.Error())
		}
		if !slices.Equal(got, want) {
			t.Errorf("got  %q\nwant %q", got, want)
		}
	}
}
