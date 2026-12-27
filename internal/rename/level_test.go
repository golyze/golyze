package rename

import (
	"fmt"
	"testing"
)

func TestLower(t *testing.T) {
	for _, tc := range []struct {
		name, in string
		line     int
		want     string // "" for an error
	}{
		{"a level", "rules:\n  a/b: error # x\n\n  a/c: error\n", 2, "rules:\n  a/b: warning # x\n\n  a/c: error\n"},
		{"in quotes", "rules:\r\n  \"a/b\": \"error\"\r\n", 2, "rules:\r\n  \"a/b\": \"warning\"\r\n"},
		{"a mapping", "rules:\n  a/b:\n    options: {error: error}\n    level: error\n", 2, "rules:\n  a/b:\n    options: {error: error}\n    level: warning\n"},
		{"flow style", "rules: {a/c: error, a/b: {level: error}}\n", 1, "rules: {a/c: error, a/b: {level: warning}}\n"},
		{"an override", "rules:\n  a/b: error\noverrides:\n  - files: [é]\n    rules: {a/b: error}\n", 5, "rules:\n  a/b: error\noverrides:\n  - files: [é]\n    rules: {a/b: warning}\n"},
		{"merged into one place", "overrides:\n  - rules: &r\n      a/b: error\n  - rules: *r\n", 3, "overrides:\n  - rules: &r\n      a/b: warning\n  - rules: *r\n"},
		{"another line", "rules:\n  a/b: error\n", 1, ""},
		{"another level", "rules:\n  a/b: warning\n", 2, ""},
		{"an anchor", "rules:\n  a/b: &l error\n  a/c: *l\n", 2, ""},
		{"options that another rule has too", "rules:\n  a/b: &v\n    level: error\n  a/c: *v\n", 2, ""},
		{"an alias in a mapping", "rules:\n  a/c: &l error\n  a/b: {level: *l}\n", 3, ""},
		{"an anchor in a mapping", "rules:\n  a/b: {level: &l error}\n  a/c: {level: *l}\n", 2, ""},
		{"a mapping that an override merges", "rules:\n  a/b: &v {level: error}\noverrides:\n  - files: [x]\n    rules:\n      a/b: {<<: *v, options: {max: 1}}\n", 2, ""},
		{"a merged level", "rules:\n  a/c: &v {level: error}\n  a/b: {<<: *v}\n", 3, ""},
		{"options from an alias", "rules:\n  a/c: {level: error, options: &o {max: 1}}\n  a/b: {level: error, options: *o}\n", 3, "rules:\n  a/c: {level: error, options: &o {max: 1}}\n  a/b: {level: warning, options: *o}\n"},
		{"a tag", "rules:\n  a/b: !!str error\n", 2, ""},
	} {
		got, err := Lower([]byte(tc.in), "a/b", tc.line)
		if string(got) != tc.want || (err != nil) != (tc.want == "") {
			t.Errorf("%s: %q, %v", tc.name, got, err)
		}
	}
}

func TestLowered(t *testing.T) {
	before := []byte("rules:\n  a/b: error\noverrides:\n  - rules:\n      a/b: error\n  - rules:\n      a/b: warning\n")
	after := before
	for _, line := range []int{2, 5} {
		var err error
		if after, err = Lower(after, "a/b", line); err != nil {
			t.Fatalf("%v\n%s", err, after)
		}
	}
	lines, err := Lowered(before, after, "a/b")
	if got := fmt.Sprint(lines, err); got != "[2 5] <nil>" {
		t.Errorf("%s\n%s", got, after)
	}
}
