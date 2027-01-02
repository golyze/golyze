package config

import (
	"fmt"
	"reflect"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/golyze/golyze/internal/escape"
	"github.com/golyze/golyze/internal/lazyregexp"
)

// explain words err, which decoding a configuration file failed with, without
// the Go types that the decoder names. It returns err itself for a mistake it
// does not find, such as a syntax error.
//
// It runs only after the decoder failed, so it cannot reject a file that the
// decoder accepts.
func explain(path string, data []byte, err error) error {
	var doc yaml.Node
	if yaml.Unmarshal(data, &doc) == nil && len(doc.Content) > 0 {
		w := walk{path: path, seen: map[visit]bool{}}
		if found := w.check(doc.Content[0], reflect.TypeFor[file](), ""); found != nil {
			return found
		}
	}
	return fmt.Errorf("%s: %v%s", path, err, unquoted(data, err))
}

var (
	// What YAML says about a * that no name of an anchor follows, and about a ! that
	// swallows the rest of a list in brackets.
	globError = lazyregexp.New(`line (\d+): did not find expected (?:alphabetic|',' or '\]')`)
	// A * or ! that starts an entry or a value.
	globStart = lazyregexp.New(`(?:^|[\s\[,])([*!][^\s,\[\]"']+)`)
)

// unquoted returns what to add to a syntax error that a glob without quotes caused.
func unquoted(data []byte, err error) string {
	m := globError.Get().FindStringSubmatch(err.Error())
	if m == nil {
		return ""
	}
	n, _ := strconv.Atoi(m[1])
	lines := strings.Split(string(data), "\n")
	if n < 1 || n > len(lines) {
		return ""
	}
	glob := globStart.Get().FindStringSubmatch(lines[n-1])
	if glob == nil {
		return ""
	}
	return fmt.Sprintf(`: put quotes around a glob that starts with * or !, as in "%s"`, escape.Text(glob[1]))
}

type visit struct {
	node *yaml.Node
	as   reflect.Type
}

type walk struct {
	path string
	// Each node is checked once as each type: an alias can contain itself,
	// and a few lines of aliases can stand for billions of values.
	seen map[visit]bool
}

// at is an error about n, which where leads to, as in "builds: linux: ".
func (w *walk) at(n *yaml.Node, where, format string, args ...any) error {
	return fmt.Errorf("%s:%d: %s"+format, append([]any{w.path, n.Line, where}, args...)...)
}

// check returns the first mistake in n, which is decoded into a t.
func (w *walk) check(n *yaml.Node, t reflect.Type, where string) error {
	v := resolve(n)
	if w.seen[visit{v, t}] || v.ShortTag() == "!!null" {
		return nil
	}
	w.seen[visit{v, t}] = true
	switch {
	case t == reflect.TypeFor[yaml.Node]():
		return nil
	case t == reflect.TypeFor[ruleValue]():
		switch v.Kind {
		case yaml.ScalarNode:
			return nil
		case yaml.MappingNode:
			return w.object(v, t, where)
		}
		return w.at(n, where, "want a level or a mapping")
	case t.Kind() == reflect.Interface:
		return w.value(v, where)
	case t.Kind() == reflect.Struct && v.Kind == yaml.MappingNode:
		return w.object(v, t, where)
	case t.Kind() == reflect.Map && v.Kind == yaml.MappingNode:
		return w.entries(v, t, where, func(key, value *yaml.Node) error {
			name := resolve(key).Value
			return w.check(value, t.Elem(), where+name+": ")
		})
	case t.Kind() == reflect.Slice && v.Kind == yaml.SequenceNode:
		for i, e := range v.Content {
			at := where
			if t.Elem().Kind() == reflect.Struct {
				at = fmt.Sprintf("%s[%d]: ", strings.TrimSuffix(where, ": "), i)
			}
			if err := w.check(e, t.Elem(), at); err != nil {
				return err
			}
		}
		return nil
	case t.Kind() == reflect.Pointer:
		return w.check(n, t.Elem(), where)
	case t.Kind() == reflect.String && v.Decode(new(string)) == nil, t.Kind() == reflect.Bool && v.Decode(new(bool)) == nil:
		return nil
	}
	// A name that is left out, as in builds: {tags: [e2e]}, reads as the name tags.
	if builds, _ := reflect.TypeFor[file]().FieldByName("Builds"); t == builds.Type || t == builds.Type.Elem() {
		return w.at(n, where, "want %s, as in builds: {default: {tags: [integration]}}", kindName(t))
	}
	return w.at(n, where, "want %s", kindName(t))
}

// entries calls entry for the keys of a mapping that is decoded into a t,
// whose keys have to be strings, and checks the mappings merged in with "<<".
func (w *walk) entries(n *yaml.Node, t reflect.Type, where string, entry func(key, value *yaml.Node) error) error {
	// Keys are the same key when the decoder says so. Its message about one
	// does not say which rule or option the key is in.
	type key struct {
		kind  yaml.Kind
		value string
	}
	written := map[key]bool{}
	for i := 0; i+1 < len(n.Content); i += 2 {
		k, v := n.Content[i], n.Content[i+1]
		if k.Kind == yaml.ScalarNode || k.Kind == yaml.AliasNode {
			if written[key{k.Kind, k.Value}] {
				return w.at(k, where, "key %q is written twice", resolve(k).Value)
			}
			written[key{k.Kind, k.Value}] = true
		}
		if k.ShortTag() == "!!merge" {
			merged := []*yaml.Node{v}
			if m := resolve(v); m.Kind == yaml.SequenceNode {
				merged = m.Content
			}
			for _, m := range merged {
				if err := w.check(m, t, where); err != nil {
					return err
				}
			}
			continue
		}
		// The decoder drops an entry whose key is null, except in an `any`.
		if t.Kind() != reflect.Interface && resolve(k).ShortTag() == "!!null" {
			continue
		}
		if resolve(k).Kind != yaml.ScalarNode {
			return w.at(k, where, "want a string as the key")
		}
		if err := entry(k, v); err != nil {
			return err
		}
	}
	return nil
}

// object checks a mapping against the keys of a struct.
func (w *walk) object(n *yaml.Node, t reflect.Type, where string) error {
	var names []string
	types := map[string]reflect.Type{}
	for f := range t.Fields() {
		name := f.Tag.Get("yaml")
		names = append(names, name)
		types[name] = f.Type
	}
	written := map[string]bool{}
	return w.entries(n, t, where, func(key, value *yaml.Node) error {
		name := resolve(key).Value
		// The decoder names the Go type when one of two is an alias.
		if written[name] {
			return w.at(key, where, "key %q is written twice", name)
		}
		written[name] = true
		if types[name] == nil {
			if t == reflect.TypeFor[ruleValue]() {
				return w.at(key, where, "unknown key %q (want %s; the options of a rule go under options)", name, oneOf(names))
			}
			return w.at(key, where, "unknown key %q (want %s)", name, oneOf(names))
		}
		return w.check(value, types[name], where+name+": ")
	})
}

// value checks what is decoded into an `any`, where the decoder prints a
// mapping or a list used as a key as a Go value.
func (w *walk) value(n *yaml.Node, where string) error {
	t := reflect.TypeFor[any]()
	switch n.Kind {
	case yaml.MappingNode:
		return w.entries(n, t, where, func(_, value *yaml.Node) error { return w.check(value, t, where) })
	case yaml.SequenceNode:
		for _, e := range n.Content {
			if err := w.check(e, t, where); err != nil {
				return err
			}
		}
	}
	return nil
}

// kindName is what a value that is decoded into a t looks like in YAML.
func kindName(t reflect.Type) string {
	switch t.Kind() {
	case reflect.Slice:
		return "a list of " + strings.TrimPrefix(kindName(t.Elem()), "a ") + "s"
	case reflect.Struct, reflect.Map:
		return "a mapping"
	case reflect.Bool:
		return "true or false"
	}
	return "a string"
}

func oneOf(names []string) string {
	if len(names) == 1 {
		return names[0]
	}
	return strings.Join(names[:len(names)-1], ", ") + " or " + names[len(names)-1]
}
