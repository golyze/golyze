package yamldoc

import (
	"fmt"
	"strings"
	"testing"
)

func TestSecond(t *testing.T) {
	for _, c := range []struct {
		name, text string
		line       int
		fails      bool
	}{
		{name: "one", text: "a: 1\n"},
		{name: "leading marker", text: "# head\n---\na: 1\n"},
		{name: "trailing marker", text: "a: 1\n---\n"},
		{name: "end marker", text: "a: 1\n...\n"},
		{name: "comments only", text: "a: 1\n---\n# b: 2\n"},
		{name: "several empty", text: "a: 1\n---\n---\n"},
		{name: "second", text: "a: 1\n---\nb: 2\n", line: 3},
		{name: "after an empty one", text: "a: 1\n---\n---\nb: 2\n", line: 4},
		{name: "empty first", text: "---\n---\nb: 2\n", line: 3},
		{name: "after the end marker", text: "a: 1\n...\nb: 2\n", fails: true},
		{name: "scalar", text: "a: 1\n--- b\n", line: 2},
		{name: "a mapping as a key", text: "a: 1\n---\n{}: 1\n", line: 3},
		{name: "syntax", text: "a: 1\n---\nb: [\n", fails: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			d := NewDecoder([]byte(c.text))
			if _, err := d.Tree(); err != nil {
				t.Fatal(err)
			}
			line, err := d.Second()
			if line != c.line || (err != nil) != c.fails {
				t.Errorf("Second(%q) = %d, %v", c.text, line, err)
			}
		})
	}
}

// The error of each mistake names the line that has the word BAD.
func TestLineOfAMistake(t *testing.T) {
	for _, c := range []struct{ text, want string }{
		{"a: 1\nc:\n  d: 1\n BAD: x\ne: 1\n", "did not find expected key"},
		{"x: 1\na:\n  b: 1\n  c: 2\n  - BAD\n", "did not find expected key"},
		{"- a\nBAD: 1\n", "did not find expected '-' indicator"},
		{"x: {a: 1,\n  b: 2}\ny: \"a\n  b\"\na: 1\nb: 1\n} # BAD\nc: 1\n", "did not find expected key"},
		{"l:\n  - a\n  - b\n  BAD: 1\nm: 1\n", "did not find expected '-' indicator"},
		{"x: [a,\n  b]\na: 1\nb: {BAD: 1\nc: 2\nd: 3\n", "did not find expected ',' or '}'"},
		{"a: 1\nb: [BAD\nc: 2\n", "did not find expected ',' or ']'"},
		{"b: [a\nBAD: 2\nd: 1\n", "did not find expected ',' or ']'"},
		{"b: [a,\nBAD\n\n\n", "did not find expected ',' or ']'"},
		{"b: [BAD", "did not find expected ',' or ']'"},
		{"a: 1\nb: ] # BAD\nc: 1\n", "did not find expected node content"},
		{"a: 1\nb: !x!y BAD\n", "found undefined tag handle"},
		{"a: 1\n...\nBAD\n", "did not find expected <document start>"},
		{"a:\n  b: 1\n\tBAD: 2\nc: 1\n", "found a tab character that violates indentation"},
		{"a:\n\tBAD: 1\n", "found character that cannot start any token"},
		{"a: 1\nb: 2\n   BAD: 3\nd: 4\n", "mapping values are not allowed in this context"},
		{"b: c: BAD\nd: 1\n", "mapping values are not allowed in this context"},
		{"a: 1\nBAD\nb: 1\n", "could not find expected ':'"},
		{"a: 1\nb: \"BAD\nc: 2\nd: 3\n", "found unexpected end of stream"},
		{"a: 1\nb: \"\\q BAD\"\nc: 1\n", "found unknown escape character"},
		{"a: 1\nb: *BAD\nc: 1\n", "unknown anchor 'BAD' referenced"},
		{"- *BAD\n- 'x\n  y\n  z'\n- c\n", "unknown anchor 'BAD' referenced"},
		{strings.Repeat("a: 1\n", 400) + "b: *BAD\nc: 1\n", "unknown anchor 'BAD' referenced"},
		{"a: 1\nb: \x01BAD\nc: 1\n", "control characters are not allowed"},
		{"a: 1\r\nc:\r\n  d: 1\r\n BAD: x\r\n", "did not find expected key"},
		{"a: 1\n---\nb:\n  c: 1\n BAD: x\n", "did not find expected key"},
	} {
		t.Run(c.text, func(t *testing.T) {
			d := NewDecoder([]byte(c.text))
			_, err := d.Tree()
			if err == nil {
				_, err = d.Tree()
			}
			at := 1 + strings.Count(c.text[:strings.Index(c.text, "BAD")], "\n")
			if want := fmt.Sprintf("yaml: line %d: %s", at, c.want); err == nil || err.Error() != want {
				t.Errorf("%v, want %s", err, want)
			}
		})
	}
}

// Each would make the library panic, or print a Go value, when decoded into a map.
func TestMappingAsAKey(t *testing.T) {
	for _, text := range []string{
		"a: &a {x: 1}\nb:\n  <<: *a\n  {}: 1\n",
		"a: &a {x: 1}\nb:\n  {<<: *a,\n  [BAD]: 1}\n",
		"a: &a {x: 1}\nb:\n  <<: *a\n  *a : 1\n",
		"a: 1\nb: 1\nc: {<<: [{\n  {}: 1}]}\n",
		"a: 1\nb: 1\nc:\n  {}: 1\n",
	} {
		const want = "line 4: a mapping or a list cannot be a key"
		for _, v := range []any{&map[string]any{}, &map[string]map[string]int{}, &struct{ B map[any]any }{}} {
			if err := Unmarshal([]byte(text), v); err == nil || err.Error() != want {
				t.Errorf("%q as %T: %v", text, v, err)
			}
			if err := NewDecoder([]byte(text)).Decode(v); err == nil || err.Error() != want {
				t.Errorf("%q as %T: %v", text, v, err)
			}
		}
	}
}
