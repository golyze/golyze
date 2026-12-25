package linters

import (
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
