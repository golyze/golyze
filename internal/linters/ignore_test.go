package linters

import (
	"strings"
	"testing"
)

func TestNamesSymbol(t *testing.T) {
	for _, tc := range []struct {
		entry, name string
		want        bool
	}{
		{"example.com/p.F", "example.com/p.F", true},
		{"example.com/p.F", "example.com/p.F2", false},
		{"example.com/p.T", "(example.com/p.T).M", false},
		{"(*example.com/p.T).M", "(*example.com/p.T).M", true},
		{"example.com/p", "example.com/p", true},
		{"example.com/p", "example.com/p.F", true},
		{"example.com/p", "(*example.com/p.T).M", true},
		{"example.com/p", "(*example.com/p.t).M", true},
		{"example.com/p", "(example.com/p.T[int]).F", true},
		{"example.com/p", "(example.com/p.T[example.com/q.U]).F", true},
		{"example.com/p", "example.com/p/q", false},
		{"example.com/p", "example.com/p/q.F", false},
		{"example.com/p", "example.com/p2.F", false},
		{"gopkg.in/yaml", "gopkg.in/yaml.v3", false},
		{"gopkg.in/yaml", "gopkg.in/yaml.v3.Node", false},
		{"gopkg.in/yaml", "(*gopkg.in/yaml.v3.Node).Decode", false},
		{"gopkg.in/yaml.v3", "(*gopkg.in/yaml.v3.Node).Decode", true},
	} {
		if got := NamesSymbol(tc.entry, tc.name); got != tc.want {
			t.Errorf("NamesSymbol(%q, %q) = %v", tc.entry, tc.name, got)
		}
	}
}

// TestStdPackages: an entry for a package covers its symbols, so the migration
// of a text about a deprecated package of the standard library would hide more
// than the text if the package had deprecated symbols as well.
func TestStdPackages(t *testing.T) {
	std := StdDeprecations()
	for pkg := range std {
		if strings.Contains(pkg[strings.LastIndex(pkg, "/")+1:], ".") {
			continue
		}
		for name := range std {
			if name != pkg && NamesSymbol(pkg, name) {
				t.Errorf("%s and %s are both deprecated: migrate has to tell a text about the first from one about both", pkg, name)
			}
		}
	}
}

func TestParseConversions(t *testing.T) {
	got, err := parseConversions([]any{"int->uint8", "rune -> int16"})
	if err != nil {
		t.Fatal(err)
	}
	configured := ignoredConversions
	t.Cleanup(func() { ignoredConversions = configured })
	ignoredConversions = got
	for what, want := range map[string]bool{
		"int -> uint8": true, "int -> byte": true, "int32 -> int16": true, "int -> uint16": false, "uint8 -> int": false,
	} {
		if ignoresConversion(conversionMessage+what) != want {
			t.Errorf("%s: want %v", what, want)
		}
	}
	for _, bad := range []string{"int", "int -> string", "int - > uint8", ""} {
		if _, err := parseConversions([]any{bad}); err == nil {
			t.Errorf("%q: no error", bad)
		}
	}
}
