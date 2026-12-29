package engine

import (
	"path/filepath"
	"testing"

	"github.com/golyze/golyze/internal/load"
)

func TestLacking(t *testing.T) {
	modcache := t.TempDir()
	std := &load.Package{ID: "std", Standard: true}
	module := &load.Package{ID: "module", Dir: filepath.Join(modcache, "x@v1.0.0"), Module: &load.Module{}}
	own := &load.Package{ID: "own"}
	d := &decided{outcomes: map[*load.Package]outcome{std: {Standing: incomplete}, module: {Standing: incomplete}, own: {Standing: incomplete}}}
	for _, tc := range []struct {
		on        *load.Package
		here, all bool
	}{{std, false, false}, {module, false, true}, {own, true, true}} {
		near := &load.Package{ID: "near", Imports: []*load.Package{tc.on}}
		far := &load.Package{ID: "far", Imports: []*load.Package{near}}
		d.outcomes[near], d.outcomes[far] = outcome{Standing: analyzed}, outcome{Standing: analyzed}
		if here, all := lacking(d, load.ModCache(modcache))(far), lacking(d, "")(far); here != tc.here || all != tc.all {
			t.Errorf("%s: got %v and %v, want %v and %v", tc.on.ID, here, all, tc.here, tc.all)
		}
	}
}
