package worker

import (
	"strings"
	"testing"

	"golang.org/x/mod/modfile"
)

func TestOwnCopy(t *testing.T) {
	parse := func(text string) *modfile.File {
		t.Helper()
		f, err := modfile.Parse("go.mod", []byte(text), nil)
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	golyze := parse("module golyze\n\nrequire (\n\texample.com/up v1.2.0\n\texample.com/other v1.0.0\n)\n\nreplace example.com/up => ./third_party/up\n\nreplace example.com/other => example.com/fork v1.0.0\n")
	const (
		missing = "rules.go:5:2: cannot find module providing package example.com/up/left/out: import lookup disabled by -mod=readonly\n"
		typo    = "rules.go:3:1: undefined: foo\n"
	)
	for _, tc := range []struct {
		name, requires, said string
		want                 bool
	}{
		{"a package that the copy leaves out", "example.com/up v1.2.0", missing, true},
		{"a later version", "example.com/up v1.3.0", typo, true},
		{"the same version", "example.com/up v1.2.0", typo, false},
		{"an earlier version", "example.com/up v1.1.0", typo, false},
		{"another module", "example.com/upper v1.3.0", strings.ReplaceAll(missing, "/up/", "/upper/"), false},
		{"a later version of a fork", "example.com/other v1.3.0", strings.ReplaceAll(missing, "/up/", "/other/"), false},
	} {
		rules := []*modfile.File{parse("module rules\n\nrequire " + tc.requires + "\n"), golyze}
		got := ownCopy(golyze, rules, tc.said)
		if want := "golyze builds Go rules with its own copy of example.com/up v1.2.0"; strings.Contains(got, want) != tc.want || !tc.want && got != "" {
			t.Errorf("%s: %q", tc.name, got)
		}
	}
}
