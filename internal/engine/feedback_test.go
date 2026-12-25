package engine

import (
	"testing"

	"github.com/golyze/golyze/internal/baseline"
)

func TestMeasureCountsFindings(t *testing.T) {
	judgment := func(path, code string, useful, sampled bool) baseline.Judgment {
		return baseline.Judgment{Path: path, Entry: ".:F:local/x", Code: code, Useful: useful, Sampled: sampled}
	}
	current := [][]baseline.Judgment{
		// Two judgments that disagree, and one of the finding that lost its place.
		{judgment("1", "a()", true, true), judgment("2", "a()", false, true)},
		// A report on its own of a finding that is also judged from the sample.
		{judgment("3", "b()", false, false), judgment("4", "b()", true, true)},
	}
	gone := []baseline.Judgment{
		judgment("5", "a()", true, true),
		judgment("6", "c()", true, true),
		judgment("7", "c()", true, true),
		judgment("8", "d()", false, false),
	}
	want := Usefulness{Judged: 3, NotUseful: 1, Others: 1, All: true}
	if got := Measure(current, gone); got != want {
		t.Errorf("Measure = %+v, want %+v", got, want)
	}
	if got := Measure(append(current, nil), gone); got.All {
		t.Errorf("with a finding without a judgment: %+v", got)
	}
	if got := Measure(nil, gone); got.All {
		t.Errorf("without findings: %+v", got)
	}
}
