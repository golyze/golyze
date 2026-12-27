package rename

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// The levels as .golyze.yaml has them. Package config, which has their type, imports
// this one.
const (
	levelWarning = "warning"
	levelError   = "error"
)

// leveled is an entry for a rule, with the scalar that has its level.
type leveled struct{ key, level *yaml.Node }

// levelsOf returns the entry that a .golyze.yaml has for a rule under `rules`, and for
// each of `overrides` that in it. The key is nil where there is none.
func levelsOf(doc *yaml.Node, id string) (rules leveled, overrides []leveled) {
	if len(doc.Content) == 0 {
		return leveled{}, nil
	}
	top := doc.Content[0]
	in := func(n *yaml.Node) leveled {
		_, rules := entryOf(n, "rules")
		key, value := entryOf(rules, id)
		if v := target(value); v != nil && v.Kind == yaml.MappingNode {
			_, value = entryOf(v, "level")
		}
		return leveled{key, target(value)}
	}
	if _, list := entryOf(top, "overrides"); list != nil {
		for _, o := range target(list).Content {
			overrides = append(overrides, in(o))
		}
	}
	return in(top), overrides
}

// entryOf returns an entry of a mapping. A key of its own wins over a merged one.
func entryOf(n *yaml.Node, key string) (k, v *yaml.Node) {
	for _, m := range withMerged(n) {
		for i := 0; i+1 < len(m.Content); i += 2 {
			if s, ok := name(m.Content[i]); ok && s == key && m.Content[i].ShortTag() != "!!merge" {
				return m.Content[i], m.Content[i+1]
			}
		}
	}
	return nil, nil
}

func (l leveled) is(level string) bool {
	return l.key != nil && l.level != nil && l.level.Value == level
}

var errOther = errors.New("golyze cannot change the level there without changing something else")

// Lower writes `warning` in place of `error` in the entry that the text of a
// .golyze.yaml has for a rule at a line.
func Lower(data []byte, id string, line int) ([]byte, error) {
	doc, err := read(data)
	if err != nil {
		return nil, err
	}
	want, err := contentOf(data)
	if err != nil {
		return nil, err
	}
	var edits []edit
	lower := func(l leveled, in any) error {
		if !l.is(levelError) || l.key.Line != line {
			return nil
		}
		at, old, ok := written(data, l.level)
		if !ok {
			return errors.New("the level is written in a way that golyze cannot edit: write it plainly")
		}
		// An alias or a merge key can bring one text to several entries.
		if !slices.ContainsFunc(edits, func(e edit) bool { return e.at == at }) {
			edits = append(edits, edit{at, old, strings.Replace(old, levelError, levelWarning, 1)})
		}
		rules, _ := member(in, "rules").(map[string]any)
		if rule, ok := rules[id].(map[string]any); ok {
			rule["level"] = levelWarning
		} else if rules != nil {
			rules[id] = levelWarning
		}
		return nil
	}
	rules, overrides := levelsOf(doc, id)
	if err := lower(rules, want); err != nil {
		return nil, err
	}
	list, _ := member(want, "overrides").([]any)
	for i, o := range overrides {
		if i < len(list) {
			if err := lower(o, list[i]); err != nil {
				return nil, err
			}
		}
	}
	if len(edits) == 0 {
		return nil, fmt.Errorf("line %d does not have %s at error", line, id)
	}
	return checked(apply(data, edits), want)
}

// checked returns the text when it says what it is meant to. An edit where an alias
// or a merge key leads to can change more.
func checked(out []byte, want any) ([]byte, error) {
	if now, err := contentOf(out); err != nil || !reflect.DeepEqual(now, want) {
		return nil, errOther
	}
	return out, nil
}

// contentOf returns what a text says, with aliases and merge keys resolved.
func contentOf(data []byte) (any, error) {
	doc, err := read(data)
	if err != nil || doc.Kind == 0 {
		return nil, err
	}
	var out any
	err = doc.Decode(&out)
	return out, err
}

func member(in any, key string) any {
	m, _ := in.(map[string]any)
	return m[key]
}

// Lowered returns the lines of the entries that a .golyze.yaml has for a rule at
// `warning` and had not before the edits of Lower.
func Lowered(before, after []byte, id string) ([]int, error) {
	was, err := read(before)
	if err != nil {
		return nil, err
	}
	now, err := read(after)
	if err != nil {
		return nil, err
	}
	wasRules, wasOverrides := levelsOf(was, id)
	rules, overrides := levelsOf(now, id)
	var out []int
	add := func(was, now leveled) {
		if now.is(levelWarning) && !was.is(levelWarning) && !slices.Contains(out, now.key.Line) {
			out = append(out, now.key.Line)
		}
	}
	add(wasRules, rules)
	for i := range min(len(wasOverrides), len(overrides)) {
		add(wasOverrides[i], overrides[i])
	}
	slices.Sort(out)
	return out, nil
}
