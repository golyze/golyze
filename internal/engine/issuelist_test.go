package engine

import (
	"reflect"
	"testing"

	"github.com/golyze/golyze/internal/report"
)

// TestIssueListKeepsEveryField fails for a field of an issue that the list of a
// manifest does not have.
func TestIssueListKeepsEveryField(t *testing.T) {
	n := 0
	var fill func(v reflect.Value)
	fill = func(v reflect.Value) {
		n++
		switch v.Kind() {
		case reflect.String:
			v.SetString(string(rune('a' + n)))
		case reflect.Int:
			v.SetInt(int64(n))
		case reflect.Bool:
			v.SetBool(true)
		case reflect.Array:
			for i := range v.Len() {
				fill(v.Index(i))
			}
		case reflect.Struct:
			for i := range v.NumField() {
				if v.Type().Field(i).IsExported() {
					fill(v.Field(i))
				}
			}
		default:
			t.Fatalf("a field is a %s", v.Kind())
		}
	}
	var is report.Issue
	fill(reflect.ValueOf(&is).Elem())
	want := issueList{is, {}, is}
	data, err := want.GobEncode()
	if err != nil {
		t.Fatal(err)
	}
	var got issueList
	if err := got.GobDecode(data); err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, %v\nwant %+v", got, err, want)
	}
	for i := range data {
		if err := new(issueList).GobDecode(data[:i]); err == nil {
			t.Errorf("no error for the first %d bytes of %d", i, len(data))
		}
	}
}
