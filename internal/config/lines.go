package config

import (
	"bytes"
	"cmp"
	"errors"
	"io"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// lines is where the entries of one configuration file are written. The
// strict decoding into file does not keep positions, and a rule's value
// cannot see the line of its key.
type lines struct {
	extends   []int
	rules     map[string]int
	overrides []overrideLines
	ignores   []int
	builds    []buildLines // in the order of the file
}

type buildLines struct {
	name string
	line int
	tags []int
}

type overrideLines struct {
	files []int
	rules map[string]int
}

func readLines(data []byte) (lines, error) {
	var doc yaml.Node
	if err := yaml.NewDecoder(bytes.NewReader(data)).Decode(&doc); err != nil && !errors.Is(err, io.EOF) {
		return lines{}, err
	}
	var out lines
	if len(doc.Content) == 0 {
		return out, nil
	}
	top := mapping(doc.Content[0])
	for _, e := range elements(top["extends"].value) {
		out.extends = append(out.extends, e.Line)
	}
	out.rules = keyLines(top["rules"].value)
	for _, o := range elements(top["overrides"].value) {
		keys := mapping(o)
		at := overrideLines{rules: keyLines(keys["rules"].value)}
		for _, g := range elements(keys["files"].value) {
			at.files = append(at.files, g.Line)
		}
		out.overrides = append(out.overrides, at)
	}
	for _, g := range elements(top["ignores"].value) {
		out.ignores = append(out.ignores, g.Line)
	}
	for name, b := range mapping(top["builds"].value) {
		at := buildLines{name: name, line: b.key.Line}
		for _, t := range elements(mapping(b.value)["tags"].value) {
			at.tags = append(at.tags, t.Line)
		}
		out.builds = append(out.builds, at)
	}
	slices.SortFunc(out.builds, func(a, b buildLines) int {
		return cmp.Or(cmp.Compare(a.line, b.line), strings.Compare(a.name, b.name))
	})
	return out, nil
}

type entry struct{ key, value *yaml.Node }

// mapping returns the entries of a mapping by key, those merged in with "<<"
// included, whose lines are where they are written.
func mapping(n *yaml.Node) map[string]entry {
	n = resolve(n)
	out := map[string]entry{}
	if n == nil || n.Kind != yaml.MappingNode {
		return out
	}
	var merged []*yaml.Node
	for i := 0; i+1 < len(n.Content); i += 2 {
		k, v := n.Content[i], n.Content[i+1]
		if k.ShortTag() == "!!merge" {
			if m := resolve(v); m.Kind == yaml.SequenceNode {
				merged = append(merged, m.Content...)
			} else {
				merged = append(merged, m)
			}
			continue
		}
		// Decoded: an alias's own value is the anchor's name, and a
		// !!binary key's is not the string it stands for.
		var name string
		if err := resolve(k).Decode(&name); err != nil {
			continue
		}
		out[name] = entry{k, v}
	}
	// A key of the mapping itself wins, then that of the earlier merge.
	for _, m := range merged {
		for k, e := range mapping(m) {
			if _, ok := out[k]; !ok {
				out[k] = e
			}
		}
	}
	return out
}

func keyLines(n *yaml.Node) map[string]int {
	out := map[string]int{}
	for k, e := range mapping(n) {
		out[k] = e.key.Line
	}
	return out
}

// elements returns the items of a sequence that decoding keeps: it drops
// the null ones.
func elements(n *yaml.Node) []*yaml.Node {
	if n = resolve(n); n == nil || n.Kind != yaml.SequenceNode {
		return nil
	}
	var out []*yaml.Node
	for _, c := range n.Content {
		if resolve(c).ShortTag() != "!!null" {
			out = append(out, c)
		}
	}
	return out
}

func resolve(n *yaml.Node) *yaml.Node {
	for n != nil && n.Kind == yaml.AliasNode {
		n = n.Alias
	}
	return n
}
