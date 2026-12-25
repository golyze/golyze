// Package detects tells whether what a repository's own rule detects changed: it
// makes a hash of everything that decides it. The baseline has the hashes that a
// person accepted.
package detects

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"

	"gopkg.in/yaml.v3"

	"github.com/golyze/golyze/internal/premise"
)

// digits is the length of a hash. With 8, as few as a reader needs to tell two
// apart, a rule with a wanted hash is found within minutes.
const digits = 16

// Valid reports whether s has the form of a hash.
func Valid(s string) bool {
	b, err := hex.DecodeString(s)
	return err == nil && len(s) == digits && hex.EncodeToString(b) == s
}

// told are the keys of a pattern rule that only say something about it. Every
// other key counts, also one that this package has never heard of.
var told = []string{"message", "hint", "examples", "style"}

// Pattern returns the hash of a pattern rule, given what its file holds. The
// layout and the comments of the file do not count.
func Pattern(data []byte) string {
	var doc yaml.Node
	if err := yaml.NewDecoder(bytes.NewReader(data)).Decode(&doc); err != nil {
		return sum("unreadable pattern rule", string(data))
	}
	root := &doc
	if len(doc.Content) == 1 {
		root = doc.Content[0]
	}
	if root.Kind != yaml.MappingNode {
		return sum("unreadable pattern rule", string(data))
	}
	counts := *root
	counts.Content = nil
	for i := 0; i+1 < len(root.Content); i += 2 {
		if key := root.Content[i]; key.Kind != yaml.ScalarNode || key.ShortTag() != "!!str" || !slices.Contains(told, key.Value) {
			counts.Content = append(counts.Content, key, root.Content[i+1])
		}
	}
	return sum("pattern rule", nodes{}.of(&counts))
}

// Premise returns the hash of a premise that a configuration gives a rule.
func Premise(p *premise.Premise) string { return sum("premise", p.String()) }

// Style returns what stands for the mark of a style rule, which is the same for all.
func Style() string { return sum("style") }

// MarkedStyle reports whether the file of a pattern rule marks it as one about style.
func MarkedStyle(data []byte) bool {
	var f struct {
		Style bool `yaml:"style"`
	}
	// golyze reports a file that it cannot read, whatever this returns.
	_ = yaml.Unmarshal(data, &f)
	return f.Style
}

func sum(parts ...string) string {
	return hex.EncodeToString([]byte(sumOf(parts...)))[:digits]
}

func sumOf(parts ...string) string {
	h := sha256.New()
	for _, p := range parts {
		fmt.Fprintf(h, "%d\x00%s", len(p), p)
	}
	return string(h.Sum(nil))
}

// nodes has the sum of each node by its content, so that a value that many
// aliases stand for is read once.
type nodes map[*yaml.Node]string

func (s nodes) of(n *yaml.Node) string {
	if known, ok := s[n]; ok {
		return known
	}
	s[n] = "itself" // for an alias in what it stands for
	var parts []string
	switch n.Kind {
	case yaml.AliasNode:
		s[n] = s.of(n.Alias)
		return s[n]
	case yaml.MappingNode:
		var entries []string
		for i := 0; i+1 < len(n.Content); i += 2 {
			entries = append(entries, sumOf(s.of(n.Content[i]), s.of(n.Content[i+1])))
		}
		slices.Sort(entries)
		parts = append(entries, "mapping")
	case yaml.ScalarNode:
		parts = []string{n.Value, n.ShortTag(), "scalar"}
	default:
		for _, c := range n.Content {
			parts = append(parts, s.of(c))
		}
		parts = append(parts, "sequence")
	}
	s[n] = sumOf(parts...)
	return s[n]
}
