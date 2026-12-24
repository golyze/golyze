package rename

import (
	"bytes"
	"fmt"
	"go/format"
	"reflect"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/golyze/golyze/internal/gone"
	"github.com/golyze/golyze/internal/suppress"
)

// Change is a name in a file that golyze does not have any more, and what became of
// it there.
type Change struct {
	Line int
	Old  string
	gone.Fate
	// Rule is the one whose option Old is, by the ID that it has now, or "".
	Rule string
	// Taken: the file had the new name already, so the old one went. Differs: it had
	// another value there, which stays.
	Taken, Differs bool
	// Comment is the text of a comment that went, since it names no other rule.
	Comment string
}

// Rules tells what became of a rule.
type Rules func(id string) (gone.Fate, bool)

// UpgradeComments gives the rules that the comments of a Go file name their new IDs,
// and takes out those that were removed. It leaves a comment with a mistake alone.
func UpgradeComments(src []byte, rules Rules) ([]byte, []Change) {
	edits, out := commentEdits(src, rules)
	if len(edits) == 0 {
		return src, nil
	}
	now := apply(src, edits)
	// A comment that goes can leave a gap which gofmt closes.
	cut := slices.ContainsFunc(edits, func(e edit) bool { return e.new == "" })
	if was, err := format.Source(src); cut && err == nil && bytes.Equal(was, src) {
		if formatted, err := format.Source(now); err == nil {
			now = formatted
		}
	}
	return now, out
}

// UpgradeLines is UpgradeComments but for the comments that would go, so that every
// line stays where it is.
func UpgradeLines(src []byte, rules Rules) []byte {
	edits, _ := commentEdits(src, rules)
	return apply(src, slices.DeleteFunc(edits, func(e edit) bool { return e.new == "" }))
}

func commentEdits(src []byte, rules Rules) ([]edit, []Change) {
	var edits []edit
	var out []Change
	for _, c := range commentsIn(src) {
		var left []string
		var found []Change
		for _, r := range c.Rules {
			f, ok := rules(r.ID)
			if !ok {
				left = append(left, r.ID)
				continue
			}
			ch := Change{Line: c.Pos.Line, Old: r.ID, Fate: f}
			ch.Taken = slices.Contains(left, f.Now) || slices.ContainsFunc(c.Rules, func(o suppress.Rule) bool { return o.ID == f.Now })
			if f.Now != "" && !ch.Taken {
				left = append(left, f.Now)
			}
			found = append(found, ch)
		}
		if len(found) == 0 || len(c.Problems) > 0 {
			continue
		}
		if len(left) == 0 {
			found[len(found)-1].Comment = c.text
		}
		start, end, text := c.Keep(src, left)
		edits = append(edits, edit{start, string(src[start:end]), text})
		out = append(out, found...)
	}
	return edits, out
}

// UpgradeConfig does the same for the text of a golyze.yaml: its rules, their options
// and the presets under `extends`.
func UpgradeConfig(data []byte, rules Rules) ([]byte, []Change, error) {
	if !gone.Pattern().Match(data) {
		return data, nil, nil // whatever is wrong with it
	}
	var out []Change
	for {
		doc, err := read(data)
		if err != nil {
			return nil, nil, err
		}
		olds, err := oldNames(doc, rules)
		if err != nil {
			return nil, nil, err
		}
		if len(olds) == 0 {
			slices.Reverse(out)
			return data, out, nil
		}
		// From the end, so that the lines of the others stay as they were.
		last := slices.MaxFunc(olds, func(a, b oldName) int {
			return slices.Compare([]int{a.node.Line, a.node.Column}, []int{b.node.Line, b.node.Column})
		})
		if data, err = last.edit(data, doc); err != nil {
			return nil, nil, fmt.Errorf("line %d: %w", last.Line, err)
		}
		out = append(out, last.Change)
	}
}

// oldName is a name in a golyze.yaml: a key of a mapping, or an item of a sequence.
type oldName struct {
	Change
	node, in *yaml.Node
}

func oldNames(doc *yaml.Node, rules Rules) ([]oldName, error) {
	var out []oldName
	keys := func(in *yaml.Node, rule string, fate Rules) error {
		names := keysOf(in)
		for i, key := range names {
			id, ok := name(key)
			f, was := fate(id)
			if !ok || !was || key.ShortTag() == "!!merge" {
				continue
			}
			if key.Kind == yaml.AliasNode {
				return fmt.Errorf("line %d names %s by an alias: write the name there", key.Line, id)
			}
			old := oldName{Change{Line: key.Line, Old: id, Fate: f, Rule: rule}, key, in}
			// Of two that have one new name, the first gets it.
			for j, other := range names {
				o, _ := name(other)
				if to, _ := fate(o); f.Now != "" && !old.Taken && (o == f.Now || j < i && to.Now == f.Now) {
					old.Taken = true
					old.Differs = !reflect.DeepEqual(valueOf(in.Content[2*i+1]), valueOf(in.Content[2*j+1]))
				}
			}
			out = append(out, old)
		}
		return nil
	}
	for _, in := range ruleMappings(doc) {
		if err := keys(in, "", rules); err != nil {
			return nil, err
		}
		for i, key := range keysOf(in) {
			id, _ := name(key)
			if f, ok := rules(id); ok {
				id = f.Now
			}
			for _, options := range valuesOf(in.Content[2*i+1], "options") {
				for _, m := range withMerged(options) {
					if err := keys(m, id, func(option string) (gone.Fate, bool) { return gone.Option(id, option) }); err != nil {
						return nil, err
					}
				}
			}
		}
	}
	if len(doc.Content) == 0 {
		return out, nil
	}
	for _, extends := range valuesOf(doc.Content[0], "extends") {
		if in := target(extends); in.Kind == yaml.SequenceNode {
			for i, item := range in.Content {
				preset, _ := name(item)
				f, ok := gone.Preset(preset)
				if !ok {
					continue
				}
				// The last one decides, so an earlier one adds nothing.
				taken := f.Now != "" && slices.ContainsFunc(in.Content[i+1:], func(later *yaml.Node) bool {
					other, _ := name(later)
					to, _ := gone.Preset(other)
					return other == f.Now || to.Now == f.Now
				})
				out = append(out, oldName{Change{Line: item.Line, Old: preset, Fate: f, Taken: taken}, item, in})
			}
		}
	}
	return out, nil
}

// valuesOf returns what a mapping, and those that it merges, have under a key.
func valuesOf(n *yaml.Node, key string) []*yaml.Node {
	var out []*yaml.Node
	for _, m := range withMerged(n) {
		for i, k := range keysOf(m) {
			if s, _ := name(k); s == key {
				out = append(out, m.Content[2*i+1])
			}
		}
	}
	return out
}

// valueOf reads the value of a rule, of which a level can stand for the whole.
func valueOf(n *yaml.Node) any {
	var v any
	if err := n.Decode(&v); err != nil {
		return err.Error()
	}
	if m, ok := v.(map[string]any); ok && len(m) == 1 && m["level"] != nil {
		return m["level"]
	}
	return v
}

// edit renames or removes the name in the text that doc was read from.
func (o oldName) edit(data []byte, doc *yaml.Node) ([]byte, error) {
	if o.Now != "" && !o.Taken {
		at, old, ok := written(data, o.node)
		if ok {
			out := apply(data, []edit{{at, old, strings.Replace(old, o.node.Value, o.Now, 1)}})
			if now, err := read(out); err == nil && same(doc, now, map[*yaml.Node]string{o.node: o.Now}, map[*yaml.Node]bool{}) {
				return out, nil
			}
		}
		return nil, fmt.Errorf("golyze cannot rename %s without changing something else: write %s there", o.Old, o.Now)
	}
	for _, e := range cuts(data, o.in, o.node) {
		out := apply(data, []edit{e})
		if now, err := read(out); err == nil && sameWithout(doc, now, o.node, map[*yaml.Node]bool{}) {
			return out, nil
		}
	}
	return nil, fmt.Errorf("golyze cannot remove %s without changing something else: remove it there", o.Old)
}

// cuts returns the edits that may take a key with its value out of a mapping, or an
// item out of a sequence. sameWithout tells which one does: they go by the text, which
// the YAML library does not give.
func cuts(data []byte, in, node *yaml.Node) []edit {
	at := offset(data, node.Line, node.Column)
	if at < 0 {
		return nil
	}
	replace := func(start, end int, text string) edit { return edit{start, string(data[start:end]), text} }
	if in.Style&yaml.FlowStyle != 0 {
		start, end := cutFlow(data, at)
		return []edit{replace(start, end, "")}
	}
	item, empty, only := in.Kind == yaml.SequenceNode, "{}", len(in.Content) == 2
	if item {
		empty, only = "[]", len(in.Content) == 1
	}
	line := bytes.LastIndexByte(data[:at], '\n') + 1
	indent := indentOf(data[line:])
	before := string(data[line+indent : at])
	if before != "" && (!item || strings.TrimRight(before, " ") != "-") {
		return nil
	}
	end := lineEnd(data, at)
	for next := end; next < len(data); {
		from, text := next, strings.TrimSpace(string(data[next:lineEnd(data, next)]))
		next = lineEnd(data, next)
		// A list can stand below its key without an indent.
		inside := indentOf(data[from:]) > indent || !item && indentOf(data[from:]) == indent && (text == "-" || strings.HasPrefix(text, "- "))
		if text != "" && !inside {
			break
		}
		// A comment behind the last line of the value stays.
		if text != "" && text[0] != '#' {
			end = next
		}
	}
	if !only {
		return []edit{replace(line, end, "")}
	}
	// `rules:` alone would be null. A comment can be between it and the first key.
	newline := string(data[len(bytes.TrimRight(data[:end], "\r\n")):end])
	above := len(bytes.TrimRight(data[:line], " \r\n"))
	return []edit{
		replace(above, end, " "+empty+newline),
		replace(line, end, strings.Repeat(" ", indent)+empty+newline),
		replace(line, end, strings.Repeat(" ", indent+2)+empty+newline),
	}
}

func lineEnd(data []byte, at int) int {
	if i := bytes.IndexByte(data[at:], '\n'); i >= 0 {
		return at + i + 1
	}
	return len(data)
}

func indentOf(data []byte) int { return len(data) - len(bytes.TrimLeft(data, " ")) }

// cutFlow is the place of an entry between brackets, with one of the commas next to
// it.
func cutFlow(data []byte, at int) (start, end int) {
	depth, quote := 0, byte(0)
	start, end = at, at
scan:
	for ; end < len(data); end++ {
		c := data[end]
		opens := end > 0 && bytes.IndexByte([]byte(" \t\r\n[{,:"), data[end-1]) >= 0
		switch {
		case quote != 0:
			if c == '\\' && quote == '"' {
				end++
			} else if c == quote {
				quote = 0
			}
		case opens && (c == '"' || c == '\''):
			quote = c
		case opens && c == '#':
			end = lineEnd(data, end) - 1
		case c == '[' || c == '{':
			depth++
		case depth == 0 && (c == ',' || c == ']' || c == '}'):
			break scan
		case c == ']' || c == '}':
			depth--
		}
	}
	end = min(end, len(data))
	if end == len(data) || data[end] != ',' {
		end = at + len(bytes.TrimRight(data[at:end], " \t\r\n"))
		if before := bytes.TrimRight(data[:at], " \t\r\n"); bytes.HasSuffix(before, []byte(",")) {
			start = len(before) - 1
		}
		return start, end
	}
	end++
	for end < len(data) && data[end] == ' ' {
		end++
	}
	// Alone on its line, it takes the line with it.
	line := bytes.LastIndexByte(data[:at], '\n') + 1
	if rest := bytes.TrimLeft(data[end:], "\r"); line+indentOf(data[line:]) == at && len(rest) > 0 && (rest[0] == '\n' || rest[0] == '#') {
		return line, lineEnd(data, end)
	}
	return start, end
}

// sameWithout reports whether two trees have the same content but for an entry of the
// first, whatever happened to the comments and the layout.
func sameWithout(was, now, entry *yaml.Node, seen map[*yaml.Node]bool) bool {
	if was == nil || now == nil {
		return was == now
	}
	if seen[was] {
		return true
	}
	seen[was] = true
	content := slices.Clone(was.Content)
	if i := slices.Index(content, entry); i >= 0 {
		content = slices.Delete(content, i, i+1+boolInt(was.Kind == yaml.MappingNode))
	}
	if was.Kind != now.Kind || was.ShortTag() != now.ShortTag() || was.Anchor != now.Anchor || was.Value != now.Value || len(content) != len(now.Content) {
		return false
	}
	for i := range content {
		if !sameWithout(content[i], now.Content[i], entry, seen) {
			return false
		}
	}
	return sameWithout(was.Alias, now.Alias, entry, seen)
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
