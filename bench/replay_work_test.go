package main

import (
	"reflect"
	"testing"
)

func TestReadWork(t *testing.T) {
	const log = `golyze:      1ms listing: an edit changes imports, names or constraints
golyze:      3ms listed 4 packages, 2 roots (go list 0s cpu)
golyze:      4ms looked up 4 packages
golyze:      4ms miss m/a: no entry
golyze:     17ms wave 1: computed 2 packages (1 linted, 0 skipped), checks done at 8ms
golyze:     17ms miss m/b [m/b.test]: deps changed: api:m/a facts:m/a
golyze:     17ms miss m/c: deps changed: facts:m/a
golyze:     30ms computed again m/b [m/b.test]: api same, facts same, issues same
golyze:     31ms computed again m/c: api same, facts new, issues same
golyze:     32ms computed again m/d: api same, facts same, issues same
golyze:     37ms wave 2: computed 3 packages (1 linted, 0 skipped), checks done at 13ms
golyze:     67ms reported 20 issues after 2 waves
`
	want := replayWork{Computed: 5, Again: 3, Needless: 2, NeedlessWhy: map[string]int{"api+facts": 1, "in a wave": 1},
		Relisted: "an edit changes imports, names or constraints", ListMS: 3, LookupMS: 1, ComputeMS: 33, ReportMS: 30}
	if got := readWork(log); !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
}
