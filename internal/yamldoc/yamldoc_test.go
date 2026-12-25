package yamldoc

import (
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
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
		{name: "syntax", text: "a: 1\n---\nb: [\n", fails: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			dec := yaml.NewDecoder(strings.NewReader(c.text))
			var first yaml.Node
			if err := dec.Decode(&first); err != nil {
				t.Fatal(err)
			}
			line, err := Second(dec)
			if line != c.line || (err != nil) != c.fails {
				t.Errorf("Second(%q) = %d, %v", c.text, line, err)
			}
		})
	}
}
