package engine

import (
	"strings"
	"testing"

	"github.com/golyze/golyze/internal/cachetest"
	"github.com/golyze/golyze/internal/load"
)

// TestSlowWarningOfTypeCheck pins the line for a type check, which docs/cli-run.md
// shows.
func TestSlowWarningOfTypeCheck(t *testing.T) {
	var w strings.Builder
	slowWarning(&w, nil)(nil, &load.Package{ID: "example.com/shop/token"})
	const want = "golyze: the type check has been running on example.com/shop/token for 10s\n"
	if w.String() != want {
		t.Errorf("warned %q, want %q", w.String(), want)
	}
	if left := cachetest.Untimed(w.String()); left != "" {
		t.Errorf("cachetest.Untimed leaves %q", left)
	}
}
