package engine

import (
	"reflect"
	"testing"

	"github.com/golyze/golyze/internal/config"
)

// notInRunKey are the fields of Options without which two runs still have the same key,
// with what keeps one from getting the result of the other.
var notInRunKey = map[string]string{
	"Golyzes":         "the manifest names those of its run",
	"Procs":           "no result depends on it",
	"Log":             "no result depends on it",
	"Warn":            "no result depends on it",
	"Timing":          "a run without a change ran no rule",
	"Progress":        "a run without a change ran no rule",
	"Labels":          "no result depends on it",
	"CacheDir":        "the manifest is in it",
	"Fresh":           "such a run neither reads nor writes a manifest",
	"readAll":         "such a run reads no manifest",
	"Fixes":           "the manifest names the fixes, which the run then reads",
	"Edited":          "such a run neither reads nor writes a manifest",
	"LeaveOutUnbuilt": "it is about Edited",
	"SkipUnread":      "the manifest says whether the run passed over a file",
	"TempDir":         "no result depends on it",
	"Listed":          "such a run reads no result from a manifest",
	"read":            "the run sets it",
	"Config":          "Configs has it",
	"CopyBelow":       "it says which entries of the package cache the run shares",
	"checkout":        "as CopyBelow",
}

// A field that decides what a run reports and is not in its key gives a later run the
// result of another one.
func TestRunKeyHasEveryOption(t *testing.T) {
	dir := t.TempDir()
	base := func() Options {
		return Options{Dir: dir, Patterns: []string{"./..."}, Configs: config.Nearest(Presets)}
	}
	resolved := &targets{}
	key := runKey(base(), resolved)
	if key != runKey(base(), resolved) {
		t.Fatal("two runs with the same options have different keys")
	}
	// The key has Rules and Within also for what they are together.
	others := map[string]any{
		"Dir":     t.TempDir(),
		"Configs": config.Every(&config.Config{Path: "/other.yaml"}),
		"Absent":  noneAbsent{},
		"Within":  &Targets{t: resolved},
	}
	options := reflect.TypeFor[Options]()
	for f := range options.Fields() {
		if _, ok := notInRunKey[f.Name]; ok {
			continue
		}
		o := base()
		field := reflect.ValueOf(&o).Elem().FieldByIndex(f.Index)
		if !field.CanSet() {
			t.Errorf("Options.%s: add it to notInRunKey, or to runKey and a value of it here", f.Name)
			continue
		}
		if v, ok := others[f.Name]; ok {
			field.Set(reflect.ValueOf(v))
		} else if !setOther(field) {
			t.Errorf("Options.%s: this test needs another value of it", f.Name)
			continue
		}
		if runKey(o, resolved) == key {
			t.Errorf("runs with another Options.%s get the result of each other: add it to runKey, or to notInRunKey with the reason", f.Name)
		}
	}
	for name := range notInRunKey {
		if _, ok := options.FieldByName(name); !ok {
			t.Errorf("notInRunKey has %s, which Options does not", name)
		}
	}
}

type noneAbsent struct{ AbsentFiles }

// setOther sets a field to a value that is not its zero value.
func setOther(field reflect.Value) bool {
	switch field.Kind() {
	case reflect.Bool:
		field.SetBool(true)
	case reflect.String:
		field.SetString("other")
	case reflect.Slice:
		field.Set(reflect.Append(field, reflect.New(field.Type().Elem()).Elem()))
	case reflect.Map:
		field.Set(reflect.MakeMap(field.Type()))
		field.SetMapIndex(reflect.New(field.Type().Key()).Elem(), reflect.New(field.Type().Elem()).Elem())
	default:
		return false
	}
	return true
}
