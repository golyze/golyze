package engine

import (
	"bytes"
	"encoding/gob"
	"encoding/json"
	"reflect"
	"testing"
)

// What another golyze found and what the cache keeps lose a field that is not exported or
// that the encoding cannot hold, and no test of the findings has to notice.
func TestEveryFieldCrosses(t *testing.T) {
	for _, c := range []struct {
		name  string
		value any // a pointer
		send  func(from, to any) error
	}{
		{"Part, between two golyzes", new(Part), func(from, to any) error {
			data, err := json.Marshal(from)
			if err != nil {
				return err
			}
			return json.Unmarshal(data, to)
		}},
		{"manifest, in the cache", new(manifest), func(from, to any) error {
			var buf bytes.Buffer
			if err := gob.NewEncoder(&buf).Encode(from); err != nil {
				return err
			}
			return gob.NewDecoder(&buf).Decode(to)
		}},
	} {
		v := reflect.ValueOf(c.value).Elem()
		lost(v.Type(), map[reflect.Type]bool{}, func(in reflect.Type, field string) {
			switch in.String() + "." + field {
			case "engine.manifest.headers", "engine.manifest.dirNames": // each has a key of its own
			case "engine.manifest.samePrograms": // readManifest makes it from Programs
			case "report.Issue.fix": // see encodeFixes
			default:
				t.Errorf("%s: %s.%s is not exported", c.name, in, field)
			}
		})
		fillExported(t, v)
		got := reflect.New(v.Type())
		if err := c.send(c.value, got.Interface()); err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		for f := range v.Type().Fields() {
			if from, to := v.FieldByIndex(f.Index), got.Elem().FieldByIndex(f.Index); f.IsExported() && !reflect.DeepEqual(from.Interface(), to.Interface()) {
				t.Errorf("%s: %s was %+v and is %+v", c.name, f.Name, from, to)
			}
		}
	}
}

// lost calls report for each field below t that is not exported, but for those of the
// types that encode themselves.
func lost(t reflect.Type, done map[reflect.Type]bool, report func(in reflect.Type, field string)) {
	if done[t] || t.Implements(reflect.TypeFor[gob.GobEncoder]()) || reflect.PointerTo(t).Implements(reflect.TypeFor[gob.GobEncoder]()) {
		return
	}
	done[t] = true
	switch t.Kind() {
	case reflect.Map:
		lost(t.Key(), done, report)
		lost(t.Elem(), done, report)
	case reflect.Array, reflect.Pointer, reflect.Slice:
		lost(t.Elem(), done, report)
	case reflect.Struct:
		for f := range t.Fields() {
			if !f.IsExported() && !f.Anonymous {
				report(t, f.Name)
				continue
			}
			lost(f.Type, done, report)
		}
	}
}
