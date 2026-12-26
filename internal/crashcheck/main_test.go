package main

import (
	"slices"
	"strings"
	"testing"
)

// failsOn is a linter that fails on a group with one of the files of errors,
// and on one with both files of together.
func failsOn(errors map[string]string, together ...string) linter {
	return func(sources []source, _ int) (result, error) {
		found := 0
		for _, s := range sources {
			if e, ok := errors[s.name]; ok {
				return result{failed: e}, nil
			}
			if slices.Contains(together, s.name) {
				found++
			}
		}
		if len(together) > 0 && found == len(together) {
			return result{failed: "boom"}, nil
		}
		return result{}, nil
	}
}

func named(names ...string) []source {
	out := make([]source, len(names))
	for i, n := range names {
		out[i] = source{name: n}
	}
	return out
}

func TestFindFailures(t *testing.T) {
	all := []string{"a", "b", "c", "d", "e"}
	for _, test := range []struct {
		name     string
		lint     linter
		known    []failure
		clean    []string
		problems []string // the start of each
	}{
		{name: "none", lint: failsOn(nil), clean: all},
		{
			name:     "two packages",
			lint:     failsOn(map[string]string{"b": "panic: x", "e": "panic: y"}),
			clean:    []string{"a", "c", "d"},
			problems: []string{"b:\npanic: x", "e:\npanic: y"},
		},
		{
			name:     "only together",
			lint:     failsOn(nil, "a", "e"),
			problems: []string{"only together:\na\nb\nc\nd\ne\nboom"},
		},
		{
			name:  "known",
			lint:  failsOn(map[string]string{"b": "panic: x"}),
			known: []failure{{File: "b", Error: "x"}},
			clean: []string{"a", "c", "d", "e"},
		},
		{
			name:     "known that no longer fails",
			lint:     failsOn(nil),
			known:    []failure{{File: "b", Error: "x"}},
			clean:    all,
			problems: []string{"b no longer fails"},
		},
		{
			name:     "known that fails in another way",
			lint:     failsOn(map[string]string{"b": "panic: y"}),
			known:    []failure{{File: "b", Error: "x"}},
			clean:    []string{"a", "c", "d", "e"},
			problems: []string{"b fails in another way"},
		},
		{
			name:     "known that is not there",
			lint:     failsOn(nil),
			known:    []failure{{File: "z", Error: "x"}},
			clean:    all,
			problems: []string{knownFile + " has z"},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			clean, problems, err := findFailures(test.lint, named(all...), test.known)
			if err != nil {
				t.Fatal(err)
			}
			var names []string
			for _, s := range clean {
				names = append(names, s.name)
			}
			if !slices.Equal(names, test.clean) {
				t.Errorf("clean = %q, want %q", names, test.clean)
			}
			if !slices.EqualFunc(problems, test.problems, strings.HasPrefix) {
				t.Errorf("problems = %q, want %q", problems, test.problems)
			}
		})
	}
}

func TestCompare(t *testing.T) {
	got, err := compare(func(_ []source, threads int) (result, error) {
		if threads == 1 {
			return result{findings: []string{"a", "b", "b"}}, nil
		}
		return result{findings: []string{"b", "a", "c"}}, nil
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"only with -j 1: b", "only with -j 8: c"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestRead(t *testing.T) {
	names := map[string]string{"p0": "m/testdata/a.go"}
	for _, test := range []struct {
		code           int
		stdout, stderr string
		failed         string // empty for a run that passes
	}{
		{code: 1, stdout: `{"Issues":[{"Rule":"r","Text":"t","Pos":{"Filename":"/w/p0/x.go","Line":1,"Column":2}}]}`},
		{code: 2, stdout: `{}`, failed: "golyze ended with exit code 2"},
		{code: -1, stdout: `{}`, failed: "golyze ended with exit code -1"},
		{code: 1, stdout: `{}`, stderr: "panic: x", failed: "golyze printed a panic"},
		{code: 0, stdout: `{`, failed: "golyze printed JSON that cannot be read"},
	} {
		got := read(test.code, []byte(test.stdout), test.stderr, names)
		if test.failed == "" {
			if want := []string{"m/testdata/a.go:1:2: r: t"}; got.failed != "" || !slices.Equal(got.findings, want) {
				t.Errorf("read(%q) = %+v, want %q", test.stdout, got, want)
			}
		} else if !strings.HasPrefix(got.failed, test.failed) {
			t.Errorf("read(%d, %q, %q) failed with %q, want %q", test.code, test.stdout, test.stderr, got.failed, test.failed)
		}
	}
}
