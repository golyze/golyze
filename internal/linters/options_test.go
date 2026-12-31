package linters

import (
	"flag"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	"golang.org/x/tools/go/analysis"
)

// configure sets options for one test; the next one starts from the defaults.
func configure(t *testing.T, l *Linter, opts map[string]map[string]any) error {
	t.Helper()
	t.Cleanup(func() {
		if err := l.Configure(nil); err != nil {
			t.Errorf("%s: reset: %v", l.Name, err)
		}
	})
	return l.Configure(opts)
}

// TestOptionDeclarations checks what listing the options relies on: each has
// a name, a type and a default of that type.
func TestOptionDeclarations(t *testing.T) {
	want := map[OptionType]reflect.Type{
		BoolType: reflect.TypeFor[bool](), IntType: reflect.TypeFor[int](), FloatType: reflect.TypeFor[float64](),
		StringType: reflect.TypeFor[string](), StringsType: reflect.TypeFor[[]string](),
		ListType: reflect.TypeFor[[]any](), MapType: reflect.TypeFor[map[string]any](),
	}
	for _, l := range All() {
		for name := range l.options() {
			if findCheck(l, name) == nil {
				t.Errorf("%s: options declared for %q, which is no check", l.Name, name)
			}
		}
		for _, c := range l.Checks {
			seen := map[string]bool{}
			for _, o := range c.Options() {
				id := c.ID() + " " + o.Name
				if o.Name == "" || seen[o.Name] {
					t.Errorf("%s: no name, or declared twice", id)
				}
				seen[o.Name] = true
				if typ := want[o.Type]; typ == nil || reflect.TypeOf(o.Default) != typ {
					t.Errorf("%s: type %q with the default %#v", id, o.Type, o.Default)
				}
				if o.Set == nil || o.Reset == nil {
					t.Errorf("%s: Set or Reset is missing", id)
				}
			}
		}
	}
}

// TestOptionsAndFacts lists the checks with options whose own analyzers export
// facts, with the options that decide them. An override can give files other
// options, but the facts are computed once: mark an option that changes them
// with uniform, and add the check here.
func TestOptionsAndFacts(t *testing.T) {
	want := map[string][]string{
		"govet/findcall":     nil, // nothing reads them
		"govet/inline":       nil, // what can be inlined, not how
		"govet/printf":       {"funcs"},
		"staticcheck/SA1019": nil, // what is deprecated, not what to report
	}
	got := map[string][]string{}
	for _, l := range All() {
		// The analyzers other linters require too read no options.
		others := map[*analysis.Analyzer]bool{}
		for _, other := range All() {
			if other != l {
				for _, c := range other.Checks {
					addRequired(others, c.Analyzer)
				}
			}
		}
		for _, c := range l.Checks {
			analyzers := map[*analysis.Analyzer]bool{c.Analyzer: true}
			addRequired(analyzers, c.Analyzer)
			var uniform []string
			for _, o := range c.Options() {
				if o.Uniform {
					uniform = append(uniform, o.Name)
				}
			}
			for a := range analyzers {
				if len(c.Options()) > 0 && len(a.FactTypes) > 0 && !others[a] || len(uniform) > 0 {
					got[c.ID()] = uniform
				}
			}
			slices.Sort(got[c.ID()])
		}
	}
	if !maps.EqualFunc(got, want, slices.Equal) {
		t.Errorf("got %q, want %q", got, want)
	}
}

// optionSamples are values for the options that do not take an arbitrary one
// of their type.
var optionSamples = map[string]any{
	"golyze/foreign-suppression allow": []any{"nolint"},
}

// flagState describes what the flags of l's analyzers hold, beyond the text
// they print: some add to a list or a map.
func flagState(l *Linter) string {
	var sb strings.Builder
	seen := map[*analysis.Analyzer]bool{}
	var add func(a *analysis.Analyzer)
	add = func(a *analysis.Analyzer) {
		if seen[a] {
			return
		}
		seen[a] = true
		a.Flags.VisitAll(func(f *flag.Flag) {
			fmt.Fprintf(&sb, "%s.%s = %s %+v\n", a.Name, f.Name, f.Value, reflect.Indirect(reflect.ValueOf(f.Value)))
		})
		for _, r := range a.Requires {
			add(r)
		}
	}
	for _, c := range l.Checks {
		add(c.Analyzer)
	}
	return sb.String()
}

// TestOptionsReset sets every option to a value that is not its default and
// checks that the flags are as before once it is left out again. The engine's
// TestOptionsStayInTheirRun checks the findings.
func TestOptionsReset(t *testing.T) {
	for _, l := range All() {
		initial := flagState(l)
		for _, c := range l.Checks {
			for _, o := range c.Options() {
				id := c.ID() + " " + o.Name
				v, ok := optionSamples[id]
				if !ok {
					switch d := o.Default.(type) {
					case bool:
						v = !d
					case int:
						v = d + 1
					case float64:
						v = d + 1
					case string:
						v = "high"
					case []string:
						v = []any{"x"}
					case []any:
						v = []any{"x"}
					case map[string]any:
						v = map[string]any{}
					}
				}
				if err := l.Configure(map[string]map[string]any{c.Name: {o.Name: v}}); err != nil {
					t.Errorf("%s: %v", id, err)
				}
				if err := l.Configure(nil); err != nil {
					t.Fatalf("%s: %v", id, err)
				}
				if got := flagState(l); got != initial {
					t.Fatalf("%s: after a reset\n%s\nwant\n%s", id, got, initial)
				}
			}
		}
	}
}

// TestStringOptionShapes: a flag takes the text of any value, so an option of
// a string or a list has to refuse the shapes whose text names nothing.
func TestStringOptionShapes(t *testing.T) {
	for _, l := range All() {
		for _, c := range l.Checks {
			for _, o := range c.Options() {
				if o.Type != StringType && o.Type != StringsType {
					continue
				}
				id := c.ID() + " " + o.Name
				bad := []any{
					map[string]any{"x": true}, map[any]any{1: true}, nil,
					[]any{[]any{"x"}}, []any{map[string]any{"x": true}}, []any{nil},
				}
				if o.Type == StringsType {
					bad = append(bad, 5, true)
				}
				for _, v := range bad {
					o.Reset()
					if err := o.Set(v); err == nil {
						t.Errorf("%s: accepts %#v", id, v)
					}
				}
				o.Reset()
			}
		}
	}
}

// TestChanged: a default is not a change, whether an option is set to it or not.
func TestChanged(t *testing.T) {
	l := Get("govet")
	if got := l.Changed(map[string]map[string]any{"shadow": {"strict": false}}, "shadow"); len(got) != 0 {
		t.Errorf("a default is listed: %+v", got)
	}
	got := l.Changed(map[string]map[string]any{"shadow": {"strict": true, "ignore-names": []any{}}}, "shadow")
	if len(got) != 1 || got[0].Name != "strict" || got[0].From != "shadow" || got[0].Key != "strict" {
		t.Errorf("%+v", got)
	}
}

// TestChangedShared: checks that share an option run with what another check's
// entry sets, the last by name winning.
func TestChangedShared(t *testing.T) {
	var shared, own bool
	l := &Linter{Name: "t", Declare: func() map[string][]Option {
		o := option("shared", &shared)
		return map[string][]Option{"a": {o, option("own", &own)}, "b": {o}, "c": {o}}
	}}
	opts := map[string]map[string]any{"a": {"shared": true, "own": true}, "b": {"shared": false}}
	// The later entry put the shared option back to its default.
	if got := l.Changed(opts, "a"); len(got) != 1 || got[0].Name != "own" {
		t.Errorf("a: %+v", got)
	}
	if got := l.Changed(opts, "c"); len(got) != 0 {
		t.Errorf("c: %+v", got)
	}
	if got := l.Changed(map[string]map[string]any{"a": {"shared": false}, "b": {"shared": true}}, "c"); len(got) != 1 || got[0].From != "b" {
		t.Errorf("c, set by b: %+v", got)
	}
}

func TestConfigureRejectsWhatIsUnknown(t *testing.T) {
	for _, l := range All() {
		if err := configure(t, l, map[string]map[string]any{l.Checks[0].Name: {"no-such-option": true}}); err == nil {
			t.Errorf("%s: unknown option accepted", l.Name)
		}
		if err := configure(t, l, map[string]map[string]any{"no-such-check": {}}); err == nil {
			t.Errorf("%s: unknown check accepted", l.Name)
		}
	}
}

// The flag package says only "parse error" for a value that is no boolean.
func TestBoolOptionError(t *testing.T) {
	for _, l := range All() {
		for _, c := range l.Checks {
			for _, o := range c.Options() {
				if o.Type != BoolType {
					continue
				}
				err := configure(t, l, map[string]map[string]any{c.Name: {o.Name: "yes"}})
				if want := c.ID() + `: option "` + o.Name + `": want true or false`; err == nil || err.Error() != want {
					t.Errorf("got %v, want %s", err, want)
				}
			}
		}
	}
}
