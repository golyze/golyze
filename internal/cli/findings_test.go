package cli

import (
	"io"
	"reflect"
	"testing"

	"github.com/golyze/golyze/internal/engine"
)

// notForPart has the options that golyze does not tell the one that lints a part of the
// run, by why the part does as it should without.
var notForPart = map[string]string{
	"Dir":           "it runs there",
	"Patterns":      "they are its arguments",
	"Config":        "one configuration for every file has all of the run in one golyze",
	"Configs":       "as Config; it finds the others itself",
	"Golyzes":       "it starts none",
	"Part":          "it is one",
	"Warn":          "it writes warnings with the findings",
	"Progress":      "the run says how far it is",
	"Labels":        "the CPU profile is that of the run's own process",
	"Compare":       "a part returns every finding",
	"Baseline":      "the run applies it to the findings of all parts",
	"Fewer":         "it asks for Fresh",
	"Absent":        "as Baseline",
	"Fixes":         "a part always has them, since it takes no result of a whole run",
	"SkipUnread":    "always set: the run has looked",
	"Rules":         "only with Sole: the run narrows the findings of all parts",
	"Sole":          "tested with Rules",
	"RaiseGo":       "in treeInput, which goes to each part as it is",
	"OldGo":         "as RaiseGo",
	"Files":         "as RaiseGo",
	"Within":        "the run narrows",
	"Named":         "the run has looked at its arguments",
	"Workspace":     "the run says what it does not lint",
	"KeepAtImports": "a part returns every finding",
	"CopyBelow":     "as RaiseGo",
}

// An option that a part of the run does not get makes its findings differ from those that
// one golyze would have.
func TestPartGetsEveryOption(t *testing.T) {
	options := reflect.TypeFor[engine.Options]()
	for f := range options.Fields() {
		if !f.IsExported() || notForPart[f.Name] != "" {
			continue
		}
		var o engine.Options
		set := reflect.ValueOf(&o).Elem().FieldByIndex(f.Index)
		switch {
		case f.Name == "Log":
			o.Log = io.Discard
			if !inputOfPart(o, nil).Verbose {
				t.Error("a part does not log")
			}
			continue
		case set.Kind() == reflect.Bool:
			set.SetBool(true)
		case set.Kind() == reflect.Int:
			set.SetInt(3)
		case set.Kind() == reflect.String:
			set.SetString("x")
		case set.Kind() == reflect.Map:
			set.Set(reflect.ValueOf(map[string][]byte{"a.go": nil}))
		default:
			t.Fatalf("%s: a kind that the test does not know", f.Name)
		}
		got := reflect.ValueOf(inputOfPart(o, nil).options()).FieldByIndex(f.Index)
		if !reflect.DeepEqual(got.Interface(), set.Interface()) {
			t.Errorf("a part has %s %v, and its run %v: pass it on in inputOfPart, or say in notForPart why not", f.Name, got, set)
		}
	}
	for name := range notForPart {
		if _, ok := options.FieldByName(name); !ok {
			t.Errorf("notForPart has %s, which is no option", name)
		}
	}
	o := inputOfPart(engine.Options{Rules: []string{"a/b"}, Sole: true, Held: true}, nil).options()
	if !o.Sole || !o.Held || !reflect.DeepEqual(o.Rules, []string{"a/b"}) {
		t.Errorf("the only rule of a run is lost: %+v", o)
	}
	if o := inputOfPart(engine.Options{Rules: []string{"a/b"}}, nil).options(); o.Rules != nil || o.Sole {
		t.Errorf("a part narrows the rules: %+v", o)
	}
}
