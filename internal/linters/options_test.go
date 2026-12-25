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
		"exhaustive/non-exhaustive":             {"disregard-constants-bitwise", "only-iota-constants", "package-scope-only"},
		"exhaustruct_v5/missing-struct-fields":  nil, // the directives as written, whatever the options
		"gochecksumtype/non-exhaustive-sumtype": nil, // the definitions, whatever the options
		"govet/findcall":                        nil, // nothing reads them
		"govet/inline":                          nil, // what can be inlined, not how
		"govet/printf":                          {"funcs"},
		"staticcheck/SA1019":                    nil, // what is deprecated, not what to report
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
	"decorder/dec-order dec-order":                 []any{"var"},
	"depguard/import-not-allowed rules":            map[string]any{"main": map[string]any{"deny": []any{map[string]any{"pkg": "os"}}}},
	"errorlint/asserts allowed-errors":             []any{map[string]any{"err": "io.EOF", "fun": "os.Open"}},
	"errorlint/asserts allowed-errors-wildcard":    []any{map[string]any{"err": "io.EOF", "fun": "os.Open"}},
	"errorlint/comparison allowed-errors":          []any{map[string]any{"err": "io.EOF", "fun": "os.Open"}},
	"errorlint/comparison allowed-errors-wildcard": []any{map[string]any{"err": "io.EOF", "fun": "os.Open"}},
	"exhaustive/non-exhaustive check":              []any{"mapliteral"},
	"forbidigo/forbidden-identifier forbid":        []any{"^x$"},
	"goheader/header-mismatch values":              map[string]any{"const": map[string]any{"a": "b"}},
	"gomodguard/blocked-import allowed":            map[string]any{"modules": []any{"a/b"}},
	"gomodguard/blocked-import blocked":            map[string]any{"local-replace-directives": true},
	"gomodguard_v2/blocked-import allowed":         []any{map[string]any{"module": "a/b"}},
	"gomodguard_v2/blocked-import blocked":         []any{map[string]any{"module": "a/b"}},
	"gosec/G115 ignore-conversions":                []any{"int -> uint8"},
	"golyze/foreign-suppression allow":             []any{"nosec"},
	"gosmopolitan/non-cosmopolitan escape-hatches": []any{"a/b.C"},
	"importas/import-alias alias":                  []any{map[string]any{"pkg": "a/b", "alias": "c"}},
	"misspell/misspelling extra-words":             []any{map[string]any{"typo": "abc", "correction": "xyz"}},
	"musttag/missing-tag functions":                []any{map[string]any{"name": "a/b.C", "tag": "json", "arg-pos": 0}},
	"nilnil/nil-nil-return checked-types":          []any{"ptr"},
	"predeclared/shadows-predeclared mode":         []any{"declare"},
	"sloglint/slog-style custom-funcs":             []any{map[string]any{"name": "a/b.C", "msg-pos": 0, "args-pos": 1}},
	"spancheck/end extra-start-span-signatures":    []any{"a/b.C:opentelemetry"},
	"tagliatelle/tag-case case":                    map[string]any{"rules": map[string]any{"json": "snake"}},
	"testifylint/suite-extra-assert-call mode":     "require",
	"unqueryvet/select-star sql-builders":          map[string]any{"gorm": false},
	"varnamelen/short-variable-name ignore-decls":  []any{"c context.Context"},
	"wsl_v5/whitespace default":                    "none",
	"wsl_v5/whitespace enable":                     []any{"if"},
	"wsl_v5/whitespace disable":                    []any{"if"},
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

// TestDupwordKeywords checks that keywords, golangci-lint's name, wins over
// keyword, though both set a flag that adds to what it holds.
func TestDupwordKeywords(t *testing.T) {
	l := Get("dupword")
	opts := map[string]any{"keyword": []any{"the"}, "keywords": []any{"and"}}
	if err := configure(t, l, map[string]map[string]any{"duplicate-word": opts}); err != nil {
		t.Fatal(err)
	}
	if got := l.Checks[0].Analyzer.Flags.Lookup("keyword").Value.String(); got != "and" {
		t.Errorf("got keyword %q, want %q", got, "and")
	}
}

// TestChanged: the checks of a linter whose options are shared run with what
// another check's entry sets, the last by name winning. A default is not a
// change.
func TestChanged(t *testing.T) {
	if got := Get("gocyclo").Changed(map[string]map[string]any{"high-complexity": {"min-complexity": 30}}, "high-complexity"); len(got) != 0 {
		t.Errorf("a default is listed: %+v", got)
	}
	opts := map[string]map[string]any{"argument": {"ignored-numbers": []any{"1"}}, "return": {"ignored-numbers": []any{"2"}}}
	got := Get("mnd").Changed(opts, "case")
	if len(got) != 1 || got[0].From != "return" {
		t.Errorf("shared option: %+v", got)
	}
}

// TestChangedPartlyShared: linters that declare their own options can still
// keep one of them in the same place for several checks.
func TestChangedPartlyShared(t *testing.T) {
	opts := map[string]map[string]any{
		"dec-num":   {"ignore-underscore-vars": true, "disable-type-dec-num-check": true},
		"dec-order": {"ignore-underscore-vars": false},
	}
	l := Get("decorder")
	// The later entry put the shared option back to its default.
	if got := l.Changed(opts, "dec-num"); len(got) != 1 || got[0].Name != "disable-type-dec-num-check" {
		t.Errorf("dec-num: %+v", got)
	}
	if got := l.Changed(opts, "dec-order"); len(got) != 0 {
		t.Errorf("dec-order: %+v", got)
	}
	got := Get("loggercheck").Changed(map[string]map[string]any{"slog": {"require-string-key": true}}, "zap")
	if len(got) != 1 || got[0].From != "slog" {
		t.Errorf("loggercheck: %+v", got)
	}
}

// TestChangedKey: the key that set a value is told, for a checker whose
// option names ignore case.
func TestChangedKey(t *testing.T) {
	got := Get("gocritic").Changed(map[string]map[string]any{"hugeParam": {"SizeThreshold": 1, "sizethreshold": 2}}, "hugeParam")
	if len(got) != 1 || got[0].Name != "sizeThreshold" || got[0].Key != "sizethreshold" {
		t.Errorf("%+v", got)
	}
}

// Each refused value made its linter panic, and the accepted ones are the
// nearest that do not.
func TestOptionValuesThatWouldPanic(t *testing.T) {
	gosecSection := func(id string, v any) any { return map[string]any{id: v} }
	for name, tc := range map[string]struct {
		id, option string
		value      any
		want       string // "" for a value that is accepted
	}{
		"dupl threshold 0":       {"dupl/duplicate-code", "threshold", 0, `dupl/duplicate-code: option "threshold": must be at least 1`},
		"dupl threshold -1":      {"dupl/duplicate-code", "threshold", -1, `dupl/duplicate-code: option "threshold": must be at least 1`},
		"dupl threshold 1":       {"dupl/duplicate-code", "threshold", 1, ""},
		"dupl wrong type":        {"dupl/duplicate-code", "threshold", "x", `dupl/duplicate-code: option "threshold": want an integer`},
		"lll tab-width -1":       {"lll/long-line", "tab-width", -1, `lll/long-line: option "tab-width": must be at least 0`},
		"lll tab-width 0":        {"lll/long-line", "tab-width", 0, ""},
		"goconst occurrences -1": {"goconst/repeated-string", "min-occurrences", -1, `goconst/repeated-string: option "min-occurrences": must be at least 0`},
		"goconst occurrences 0":  {"goconst/repeated-string", "min-occurrences", 0, ""},
		"mnd functions":          {"mnd/return", "ignored-functions", []any{"("}, "mnd/return: option \"ignored-functions\": error parsing regexp: missing closing ): `(`"},
		"mnd files":              {"mnd/return", "ignored-files", []any{"a", "("}, "mnd/return: option \"ignored-files\": error parsing regexp: missing closing ): `(`"},
		// go-mnd splits at commas, so both halves compile on their own.
		"mnd comma":               {"mnd/return", "ignored-files", []any{"a{1,2}"}, ""},
		"gosec G101 pattern":      {"gosec/G101", "config", gosecSection("G101", map[string]any{"pattern": "("}), "gosec/G101: option \"config\": G101: pattern: error parsing regexp: missing closing ): `(`"},
		"gosec G101 not a map":    {"gosec/G101", "config", gosecSection("g101", 1), `gosec/G101: option "config": G101: want a map`},
		"gosec G111 empty":        {"gosec/G101", "config", gosecSection("G111", nil), `gosec/G101: option "config": G111: want a map`},
		"gosec G117 pattern":      {"gosec/G101", "config", gosecSection("G117", map[string]any{"pattern": "("}), "gosec/G101: option \"config\": G117: pattern: error parsing regexp: missing closing ): `(`"},
		"gosec G117 not a map":    {"gosec/G101", "config", gosecSection("G117", 1), ""},
		"gosec G101 truncate":     {"gosec/G101", "config", gosecSection("G101", map[string]any{"truncate": "-1"}), `gosec/G101: option "config": G101: truncate: must not be negative`},
		"varnamelen no type":      {"varnamelen/short-variable-name", "ignore-decls", []any{"x int", "y"}, `varnamelen/short-variable-name: option "ignore-decls": "y": want a name and its type, or const and a name`},
		"varnamelen declarations": {"varnamelen/short-variable-name", "ignore-decls", []any{"x int", "const C"}, ""},
		"varnamelen no decls":     {"varnamelen/short-variable-name", "ignore-decls", []any{}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			linter, check, _ := strings.Cut(tc.id, "/")
			l := All()[slices.IndexFunc(All(), func(l *Linter) bool { return l.Name == linter })]
			err := configure(t, l, map[string]map[string]any{check: {tc.option: tc.value}})
			switch {
			case tc.want == "" && err != nil:
				t.Error(err)
			case tc.want != "" && (err == nil || err.Error() != tc.want):
				t.Errorf("got %v, want %s", err, tc.want)
			}
		})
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
				// A predeclared identifier can be written as true, which YAML
				// reads as a boolean.
				if o.Type == StringsType && id != "predeclared/shadows-predeclared ignore" {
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
