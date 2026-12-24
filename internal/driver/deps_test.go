package driver

import (
	"testing"

	"github.com/nishanths/exhaustive/passes/enumerated"
	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/passes/inline"
	"golang.org/x/tools/go/analysis/passes/modernize"
	"honnef.co/go/tools/analysis/facts/deprecated"
)

// TestFactless checks which dependencies are checked without their
// ModeDecl analyzers: only those whose source holds no marker of any of
// them, and none when an analyzer has no marker.
func TestFactless(t *testing.T) {
	known := planDeps(newExactCopies(nil), []*analysis.Analyzer{deprecated.Analyzer, inline.Analyzer})
	for _, c := range []struct {
		src  string
		want bool
	}{
		{"package p\n\nfunc F() {}\n", true},
		{"package p\n\n// F is old.\n//\n// Deprecated: use G.\nfunc F() {}\n", false},
		{"package p\n\n//go:fix inline\nfunc F() { G() }\n", false},
		{"package p\n\nfunc F(x int) *int { return &x }\n", true},
	} {
		if got := known.factless([][]byte{[]byte("package p\n"), []byte(c.src)}); got != c.want {
			t.Errorf("factless(%q) = %v, want %v", c.src, got, c.want)
		}
	}
	withNewexpr := planDeps(newExactCopies(nil), []*analysis.Analyzer{deprecated.Analyzer, modernize.NewExprAnalyzer})
	if withNewexpr.factless([][]byte{[]byte("package p\n\nfunc F(x int) *int { return &x }\n")}) {
		t.Error("a new-like function did not keep its package's newexpr facts")
	}
	unknown := planDeps(newExactCopies(nil), []*analysis.Analyzer{deprecated.Analyzer, enumerated.Analyzer})
	if unknown.factless([][]byte{[]byte("package p\n")}) {
		t.Error("a package was checked without enumerated, which has no marker")
	}
}
