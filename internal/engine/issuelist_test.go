package engine

import (
	"bytes"
	"encoding/gob"
	"reflect"
	"testing"

	"github.com/golyze/golyze/internal/baseline"
	"github.com/golyze/golyze/internal/report"
)

// fillExported gives every exported field below v a value other than zero, each
// another one, and every slice two elements.
func fillExported(t *testing.T, v reflect.Value) {
	t.Helper()
	n := 0
	var fill func(v reflect.Value)
	fill = func(v reflect.Value) {
		n++
		switch v.Kind() {
		case reflect.String:
			v.SetString(string(rune('a' + n)))
		case reflect.Int, reflect.Int64:
			v.SetInt(int64(n))
		case reflect.Uint32, reflect.Uint64:
			v.SetUint(uint64(n))
		case reflect.Uint8:
			v.SetUint(uint64(n%255 + 1))
		case reflect.Bool:
			v.SetBool(true)
		case reflect.Array, reflect.Slice:
			if v.Kind() == reflect.Slice {
				v.Set(reflect.MakeSlice(v.Type(), 2, 2))
			}
			for i := range v.Len() {
				fill(v.Index(i))
			}
		case reflect.Pointer:
			v.Set(reflect.New(v.Type().Elem()))
			fill(v.Elem())
		case reflect.Map:
			v.Set(reflect.MakeMap(v.Type()))
			for range 2 {
				key, value := reflect.New(v.Type().Key()).Elem(), reflect.New(v.Type().Elem()).Elem()
				fill(key)
				fill(value)
				v.SetMapIndex(key, value)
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
	fill(v)
}

// TestIssueListKeepsEveryField fails for a field of an issue that the list of a
// manifest does not have.
func TestIssueListKeepsEveryField(t *testing.T) {
	var is report.Issue
	fillExported(t, reflect.ValueOf(&is).Elem())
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

// TestKeptHasOnlyExportedFields: gob leaves out the others, so that a run with
// no change would be without them.
func TestKeptHasOnlyExportedFields(t *testing.T) {
	for _, f := range reflect.VisibleFields(reflect.TypeFor[Kept]()) {
		if !f.IsExported() {
			t.Errorf("Kept.%s is not exported", f.Name)
		}
	}
}

// TestManifestKeepsOfBaseline also checks that a run without them does not pay
// for reading their types.
func TestManifestKeepsOfBaseline(t *testing.T) {
	want := OfBaseline{
		Renamed: []Renamed{{Renamed: baseline.Renamed{Module: "/shop", Old: baseline.Entry{Dir: "cart", Decl: "Old"}, New: baseline.Entry{Dir: "cart", Decl: "New"}}, Issue: 2}},
		Fewer:   map[string]baseline.Fewer{"/shop": {"a": 3}},
	}
	for _, o := range []OfBaseline{want, {}} {
		var buf bytes.Buffer
		if err := gob.NewEncoder(&buf).Encode(manifest{OfBaseline: o}); err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(buf.Bytes(), []byte("Fewer")) != (o.Fewer != nil) {
			t.Errorf("the types are in the manifest of %+v, or missing", o)
		}
		var got manifest
		if err := gob.NewDecoder(&buf).Decode(&got); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got.OfBaseline, o) {
			t.Errorf("read %+v, want %+v", got.OfBaseline, o)
		}
	}
}
