package baseline

import (
	"bytes"
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/golyze/golyze/internal/config"
)

// Renames has the new ID of each rule that a change renamed, by the old one.
//
// A key can name one configuration, as ScopedID writes it, since those of a module
// can have several rules with the old ID. One whose rule is another keeps the ID.
type Renames map[string]string

// ScopedID is the key of the rule that a configuration, by its path from the
// module's root, has under an ID.
func ScopedID(file, id string) string { return file + ":" + id }

// scope takes a key of Renames apart. Without a configuration, file is "".
func scope(key string) (file, id string) {
	if file, id, ok := strings.Cut(key, ":"); ok {
		return file, id
	}
	return "", key
}

// With returns both, or only the renames themselves when more contradicts them or
// leads back to an ID.
func (rs Renames) With(more Renames) Renames {
	out := maps.Clone(rs)
	for key, to := range more {
		if had, ok := out[key]; ok && had != to {
			return rs
		}
		out[key] = to
	}
	next := map[string][]string{}
	for key, to := range out {
		if _, id := scope(key); id != to {
			next[id] = append(next[id], to)
		}
	}
	for from := range next {
		seen, todo := map[string]bool{}, slices.Clone(next[from])
		for len(todo) > 0 {
			id := todo[0]
			todo = todo[1:]
			if id == from {
				return rs
			}
			if !seen[id] {
				seen[id] = true
				todo = append(todo, next[id]...)
			}
		}
	}
	return out
}

// follow renames an ID as often as next has another one. With made sure that this
// ends.
func follow(id string, next func(id string) (string, bool)) string {
	for {
		to, ok := next(id)
		if !ok || to == id {
			return id
		}
		id = to
	}
}

// first returns what the first of these configurations that has a key for an ID
// renames it to, or else what every one does.
func (rs Renames) first(files []string, id string) (string, bool) {
	for _, file := range files {
		if to := rs[ScopedID(file, id)]; to != "" {
			return to, true
		}
	}
	to, ok := rs[id]
	return to, ok
}

// In returns the ID that a rule of a configuration has now.
func (rs Renames) In(file, id string) string {
	return follow(id, func(id string) (string, bool) { return rs.first([]string{file}, id) })
}

// IDsOf returns the new ID of each renamed rule of a configuration, by the old one.
func (rs Renames) IDsOf(file string) map[string]string {
	out := map[string]string{}
	for key := range rs {
		if _, id := scope(key); rs.In(file, id) != id {
			out[id] = rs.In(file, id)
		}
	}
	return out
}

// For returns the ID that a rule has now in a package directory, where the
// nearest golyze.yaml decides.
func (rs Renames) For(dir, id string) string {
	if len(rs) == 0 {
		return id
	}
	files := rs.above(dir)
	return follow(id, func(id string) (string, bool) { return rs.first(files, id) })
}

// above returns the golyze.yaml files that can apply to a package directory, the
// nearest first.
func (rs Renames) above(dir string) []string {
	files := []string{}
	for at := dir; at != "."; at = path.Dir(at) {
		files = append(files, path.Join(at, config.FileName))
	}
	above := 0
	for key := range rs {
		file, _ := scope(key)
		above = max(above, strings.Count(file, "../"))
	}
	for n := range above + 1 {
		files = append(files, strings.Repeat("../", n)+config.FileName)
	}
	return files
}

// Rename reads the record with the new IDs.
func (r *Record) Rename(rs Renames) {
	if len(rs) == 0 {
		return
	}
	was := r.Violations
	r.Violations = Counts{}
	for e, n := range was {
		e.Rule = rs.For(e.Dir, e.Rule)
		r.Violations[e] += n
	}
}

// RenameIn returns a file of a record with another ID in the entries that to gives
// one for. All else in it stays as it is.
func RenameIn(data []byte, to func(Entry) string) ([]byte, error) {
	var doc struct {
		Violations yaml.Node `yaml:"violations"`
	}
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, printable(err)
	}
	lines := bytes.SplitAfter(data, []byte("\n"))
	keys := doc.Violations.Content
	// From the end, so that a new ID moves none that is still to come.
	for i := len(keys) - len(keys)%2 - 2; i >= 0; i -= 2 {
		key := keys[i]
		e, err := ParseEntry(key.Value)
		if err != nil {
			return nil, err
		}
		now := to(e)
		if now == e.Rule {
			continue
		}
		line, from := lines[key.Line-1], key.Column-1
		at := bytes.Index(line[min(from, len(line)):], []byte(":"+e.Rule))
		if at < 0 {
			return nil, fmt.Errorf("line %d: golyze cannot change %q here", key.Line, e)
		}
		at += from + 1
		lines[key.Line-1] = slices.Concat(line[:at], []byte(now), line[at+len(e.Rule):])
	}
	return bytes.Join(lines, nil), nil
}
