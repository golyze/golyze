package main

import (
	"slices"
	"strings"
	"testing"
)

// failsOn is a linter that fails on a group with one of the files of errors,
// and on one with both files of together.
func failsOn(errors map[string]string, together ...string) linter {
	return func(sources []source) (string, error) {
		found := 0
		for _, s := range sources {
			if e, ok := errors[s.name]; ok {
				return e, nil
			}
			if slices.Contains(together, s.name) {
				found++
			}
		}
		if len(together) > 0 && found == len(together) {
			return "boom", nil
		}
		return "", nil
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
		problems []string // the start of each
	}{
		{name: "none", lint: failsOn(nil)},
		{
			name:     "two packages",
			lint:     failsOn(map[string]string{"b": "panic: x", "e": "panic: y"}),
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
		},
		{
			name:     "known that no longer fails",
			lint:     failsOn(nil),
			known:    []failure{{File: "b", Error: "x"}},
			problems: []string{"b no longer fails"},
		},
		{
			name:     "known that fails in another way",
			lint:     failsOn(map[string]string{"b": "panic: y"}),
			known:    []failure{{File: "b", Error: "x"}},
			problems: []string{"b fails in another way"},
		},
		{
			name:     "known that is not there",
			lint:     failsOn(nil),
			known:    []failure{{File: "z", Error: "x"}},
			problems: []string{knownFile + " has z"},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			problems, err := findFailures(test.lint, named(all...), test.known)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.EqualFunc(problems, test.problems, strings.HasPrefix) {
				t.Errorf("problems = %q, want %q", problems, test.problems)
			}
		})
	}
}

func TestRead(t *testing.T) {
	for _, test := range []struct {
		code           int
		stdout, stderr string
		failed         string // empty for a run that passes
	}{
		{code: 1, stdout: `{"Issues":[]}`},
		{code: 2, stdout: `{}`, failed: "golyze ended with exit code 2"},
		{code: -1, stdout: `{}`, failed: "golyze ended with exit code -1"},
		{code: 1, stdout: `{}`, stderr: "panic: x", failed: "golyze printed a panic"},
		{code: 0, stdout: `{`, failed: "golyze printed JSON that cannot be read"},
	} {
		got := read(test.code, []byte(test.stdout), test.stderr)
		if test.failed == "" && got != "" || !strings.HasPrefix(got, test.failed) {
			t.Errorf("read(%d, %q, %q) = %q, want %q", test.code, test.stdout, test.stderr, got, test.failed)
		}
	}
}
