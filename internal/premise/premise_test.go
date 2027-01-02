package premise

import (
	"strings"
	"testing"

	"golang.org/x/mod/modfile"
	"gopkg.in/yaml.v3"
)

func parse(t *testing.T, src string) (*Premise, error) {
	t.Helper()
	var f struct {
		Premise yaml.Node `yaml:"premise"`
	}
	if err := yaml.Unmarshal([]byte("premise: "+src), &f); err != nil {
		t.Fatal(err)
	}
	return Parse(&f.Premise)
}

func TestCheck(t *testing.T) {
	const mod = "module m\n\ngo 1.21.5\n\nrequire (\n\texample.com/a v1.4.0\n\texample.com/b v0.0.0-20240101000000-abcdefabcdef // indirect\n)\n"
	for _, c := range []struct {
		premise, gomod string
		want           *Failure
	}{
		{`{go: "<1.22"}`, mod, nil},
		{`{go: "<=1.21"}`, mod, nil},
		{`{go: "=1.21"}`, mod, nil},
		{`{go: ">1.21"}`, mod, &Failure{Premise: "go >1.21", Found: "1.21.5"}},
		{`{go: "<1.21.5"}`, mod, &Failure{Premise: "go <1.21.5", Found: "1.21.5"}},
		{`{go: ">= 1.20 <1.22"}`, mod, nil},
		{`{go: "<1.22"}`, "module m\ngo 1.22rc1\n", &Failure{Premise: "go <1.22", Found: "1.22rc1"}},
		{`{go: "<1.22"}`, "module m\n", nil},
		{`{go: ">=1.22"}`, "module m\n", &Failure{Premise: "go >=1.22"}},
		{`{require: {example.com/a: }}`, mod, nil},
		{`{require: {example.com/a: ">=v1.0.0 <v2.0.0", example.com/b: ""}}`, mod, nil},
		{`{require: {example.com/a: "<v1.4.0"}}`, mod, &Failure{Premise: "example.com/a <v1.4.0", Found: "v1.4.0", Module: "example.com/a"}},
		{`{require: {example.com/c: }}`, mod, &Failure{Premise: "example.com/c", Module: "example.com/c"}},
		// A pseudo-version is in semantic version order, below v0.0.0.
		{`{require: {example.com/b: ">v0.0.0-20230101000000-000000000000 <v0.0.0"}}`, mod, nil},
		{`{require: {example.com/b: "<v0.0.0-20240101000000-000000000000"}}`, mod, &Failure{Premise: "example.com/b <v0.0.0-20240101000000-000000000000", Found: "v0.0.0-20240101000000-abcdefabcdef", Module: "example.com/b"}},
		// A mapping wins over what it merges, and that over the next.
		{`{<<: {go: "<1.22"}}`, mod, nil},
		{`{<<: {go: ">1.21"}}`, mod, &Failure{Premise: "go >1.21", Found: "1.21.5"}},
		{`{<<: {go: ">1.21"}, go: "<1.22"}`, mod, nil},
		{`{<<: [{go: ">1.21"}, {go: "<1.22", require: {example.com/c: }}]}`, mod, &Failure{Premise: "go >1.21", Found: "1.21.5"}},
		{`{require: {<<: {<<: {example.com/a: "<v1.4.0"}}, example.com/b: }}`, mod, &Failure{Premise: "example.com/a <v1.4.0", Found: "v1.4.0", Module: "example.com/a"}},
		{`&p {<<: [*p, *p], go: ">1.21"}`, mod, &Failure{Premise: "go >1.21", Found: "1.21.5"}},
		{`{go: "<1.22", require: {example.com/c: }}`, mod, &Failure{Premise: "example.com/c", Module: "example.com/c"}},
	} {
		p, err := parse(t, c.premise)
		if err != nil {
			t.Fatalf("%s: %v", c.premise, err)
		}
		f, err := modfile.Parse("go.mod", []byte(c.gomod), nil)
		if err != nil {
			t.Fatal(err)
		}
		got := p.Check(f)
		if (got == nil) != (c.want == nil) || got != nil && *got != *c.want {
			t.Errorf("%s: got %+v, want %+v", c.premise, got, c.want)
		}
	}
}

func TestParseMistakes(t *testing.T) {
	for src, want := range map[string]string{
		``:                                    "want a mapping",
		`{}`:                                  "needs go or require",
		`{gox: "<1.22"}`:                      `unknown key "gox"`,
		`{go: "1.22"}`:                        "cannot read",
		`{go: ""}`:                            "cannot read",
		`{go: "<one"}`:                        "cannot read",
		`{go: "<v1.22"}`:                      "cannot read",
		`{go: ["<1.22"]}`:                     "want a version range",
		`{go: "<1.22", go: "<1.23"}`:          "written twice",
		`{<<: {gox: "<1.22"}}`:                `unknown key "gox"`,
		`{<<: 1}`:                             "<<: want a mapping",
		`{"<<": {go: "<1.22"}}`:               `unknown key "<<"`,
		`{require: {}}`:                       "names no module",
		`{require: [example.com/a]}`:          "want a mapping",
		`{require: {example.com/a: "<1.0"}}`:  "cannot read",
		`{require: {example.com/a: ">=v1,"}}`: "cannot read",
		`{require: {example.com/a: "<v2.0.0<v3"}}`: "cannot read",
		`{require: {"not a path": }}`:              "not a module path",
	} {
		if _, err := parse(t, src); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("premise %s: got %v, want %q", src, err, want)
		}
	}
}
