// Package rename gives rules other IDs where a repository names them: in
// .golyze.yaml, in //golyze:ignore comments and in the source of a Go rule, and a
// lower level in .golyze.yaml. It changes the bytes of an ID or a level and nothing
// else.
package rename

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"unicode/utf8"

	"gopkg.in/yaml.v3"

	"github.com/golyze/golyze/internal/yamldoc"
)

// IDs has the new ID of each rule by the old one.
type IDs map[string]string

// edit replaces the bytes from at, which are old.
type edit struct {
	at       int
	old, new string
}

func apply(data []byte, edits []edit) []byte {
	slices.SortFunc(edits, func(a, b edit) int { return a.at - b.at })
	var out []byte
	done := 0
	for _, e := range edits {
		out = append(append(out, data[done:e.at]...), e.new...)
		done = e.at + len(e.old)
	}
	return append(out, data[done:]...)
}

// Config renames the rules that the text of a .golyze.yaml has under `rules` and
// in `overrides`. Without any of them it returns the text as it is.
//
// The nodes of the YAML library tell where a key is, and are not written back:
// that would lose blank lines and the layout.
func Config(data []byte, ids IDs) ([]byte, error) {
	doc, err := read(data)
	if err != nil {
		return nil, err
	}
	renamed := map[*yaml.Node]string{}
	for _, rules := range ruleMappings(doc) {
		from := map[string]string{}
		for _, key := range keysOf(rules) {
			id, ok := name(key)
			to := ids[id]
			if !ok || to == "" {
				continue
			}
			if other, ok := from[to]; ok {
				return nil, fmt.Errorf("line %d: %s and %s would both be %s", key.Line, other, id, to)
			}
			from[to] = id
			if key.Kind == yaml.AliasNode {
				return nil, fmt.Errorf("line %d names %s by an alias: write the ID there", key.Line, id)
			}
			for _, other := range keysOf(rules) {
				if has, _ := name(other); has == to {
					return nil, fmt.Errorf("line %d has %s already", other.Line, to)
				}
			}
			renamed[key] = to
		}
	}
	if len(renamed) == 0 {
		return data, nil
	}
	var edits []edit
	keys := slices.SortedFunc(maps.Keys(renamed), func(a, b *yaml.Node) int {
		return cmp.Or(cmp.Compare(a.Line, b.Line), cmp.Compare(a.Column, b.Column))
	})
	for _, key := range keys {
		to := renamed[key]
		at, old, ok := written(data, key)
		if !ok {
			return nil, fmt.Errorf("line %d writes %s in a way that golyze cannot edit: write it plainly", key.Line, key.Value)
		}
		edits = append(edits, edit{at, old, strings.Replace(old, key.Value, to, 1)})
	}
	out := apply(data, edits)
	now, err := read(out)
	if err != nil || !same(doc, now, renamed, map[*yaml.Node]bool{}) {
		return nil, errors.New("golyze cannot rename the rule without changing something else")
	}
	return out, nil
}

// read returns the document that golyze reads, the first.
func read(data []byte) (*yaml.Node, error) {
	doc, err := yamldoc.NewDecoder(data).Tree()
	if errors.Is(err, io.EOF) {
		return &yaml.Node{}, nil
	}
	return doc, err
}

func target(n *yaml.Node) *yaml.Node {
	for n != nil && n.Kind == yaml.AliasNode {
		n = n.Alias
	}
	return n
}

// name returns the string that a key stands for.
func name(key *yaml.Node) (string, bool) {
	var s string
	err := target(key).Decode(&s)
	return s, err == nil
}

func keysOf(mapping *yaml.Node) []*yaml.Node {
	var out []*yaml.Node
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		out = append(out, mapping.Content[i])
	}
	return out
}

// ruleMappings returns the mappings that have rules, those that a merge key takes
// in included.
func ruleMappings(doc *yaml.Node) []*yaml.Node {
	if len(doc.Content) == 0 {
		return nil
	}
	var out []*yaml.Node
	add := func(n *yaml.Node) {
		for _, m := range withMerged(n) {
			if !slices.Contains(out, m) {
				out = append(out, m)
			}
		}
	}
	for _, top := range withMerged(doc.Content[0]) {
		for i := 0; i+1 < len(top.Content); i += 2 {
			value := target(top.Content[i+1])
			switch key, _ := name(top.Content[i]); key {
			case "rules":
				add(value)
			case "overrides":
				if value.Kind != yaml.SequenceNode {
					continue
				}
				for _, o := range value.Content {
					for _, m := range withMerged(o) {
						for j := 0; j+1 < len(m.Content); j += 2 {
							if key, _ := name(m.Content[j]); key == "rules" {
								add(m.Content[j+1])
							}
						}
					}
				}
			}
		}
	}
	return out
}

// withMerged returns a mapping and those that it merges.
func withMerged(n *yaml.Node) []*yaml.Node {
	var out []*yaml.Node
	var add func(n *yaml.Node)
	add = func(n *yaml.Node) {
		if n = target(n); n == nil || n.Kind != yaml.MappingNode || slices.Contains(out, n) {
			return
		}
		out = append(out, n)
		for i := 0; i+1 < len(n.Content); i += 2 {
			if n.Content[i].ShortTag() != "!!merge" {
				continue
			}
			if v := target(n.Content[i+1]); v.Kind == yaml.SequenceNode {
				for _, m := range v.Content {
					add(m)
				}
			} else {
				add(v)
			}
		}
	}
	add(n)
	return out
}

// written finds the text of a scalar: its value, plain or in quotes.
func written(data []byte, n *yaml.Node) (at int, text string, ok bool) {
	at = offset(data, n.Line, n.Column)
	for _, text := range []string{n.Value, "'" + n.Value + "'", `"` + n.Value + `"`} {
		if at >= 0 && bytes.HasPrefix(data[at:], []byte(text)) {
			return at, text, true
		}
	}
	return 0, "", false
}

// offset returns the byte that a line and a column of a node stand for. The library
// counts characters, but no byte order mark, and has more line breaks than \n.
func offset(data []byte, line, column int) int {
	at := 0
	if bytes.HasPrefix(data, []byte("\ufeff")) {
		at = len("\ufeff")
	}
	for l, c := 1, 1; at < len(data); {
		if l == line && c == column {
			return at
		}
		r, size := utf8.DecodeRune(data[at:])
		at += size
		switch {
		case r == '\r' && at < len(data) && data[at] == '\n':
			at++
			l, c = l+1, 1
		case strings.ContainsRune("\n\r\u0085\u2028\u2029", r):
			l, c = l+1, 1
		default:
			c++
		}
	}
	return -1
}

// same reports whether two trees differ only in the names that were changed.
func same(was, now *yaml.Node, renamed map[*yaml.Node]string, seen map[*yaml.Node]bool) bool {
	if was == nil || now == nil {
		return was == now
	}
	if seen[was] {
		return true
	}
	seen[was] = true
	value := was.Value
	if to, ok := renamed[was]; ok {
		value = to
	}
	if was.Kind != now.Kind || was.Tag != now.Tag || was.Style != now.Style || was.Anchor != now.Anchor || value != now.Value || was.Line != now.Line ||
		was.HeadComment != now.HeadComment || was.LineComment != now.LineComment || was.FootComment != now.FootComment || len(was.Content) != len(now.Content) {
		return false
	}
	for i := range was.Content {
		if !same(was.Content[i], now.Content[i], renamed, seen) {
			return false
		}
	}
	return same(was.Alias, now.Alias, renamed, seen)
}

// InConfig lists the rules that the text of a .golyze.yaml has under `rules` and in
// `overrides`.
func InConfig(data []byte) ([]Named, error) {
	doc, err := read(data)
	if err != nil {
		return nil, err
	}
	var out []Named
	for _, rules := range ruleMappings(doc) {
		for _, key := range keysOf(rules) {
			if id, ok := name(key); ok && key.ShortTag() != "!!merge" {
				out = append(out, Named{ID: id, Line: key.Line})
			}
		}
	}
	return out, nil
}
