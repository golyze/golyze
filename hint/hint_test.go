package hint

import (
	"reflect"
	"testing"

	"golang.org/x/tools/go/analysis"
)

func TestAttach(t *testing.T) {
	fix := analysis.SuggestedFix{Message: "call clock.Now", TextEdits: []analysis.TextEdit{{Pos: 1, End: 2}}}
	shared := append(make([]analysis.SuggestedFix, 0, 2), fix)
	d := analysis.Diagnostic{Pos: 1, Category: "c", Message: "do not call time.Now", SuggestedFixes: shared}

	want := d
	// Written out rather than built from prefix: golyze reads this form from
	// versions of the package that are already in use.
	want.SuggestedFixes = []analysis.SuggestedFix{fix, {Message: "hint: use clock.Now"}}
	got := Attach(d, "use clock.Now")
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
	if again := Attach(Attach(d, "another"), "use clock.Now"); !reflect.DeepEqual(again, want) {
		t.Errorf("attached twice: got %+v, want %+v", again, want)
	}
	if left := shared[:2][1]; left.Message != "" {
		t.Errorf("wrote %q into the caller's fixes", left.Message)
	}
}
