// Package premise reads what a rule declares that it depends on, its premise,
// and tells whether it holds in a module.
package premise

import (
	"errors"
	"fmt"
	"go/version"
	"slices"
	"strings"

	"github.com/golyze/golyze/internal/lazyregexp"
	"golang.org/x/mod/modfile"
	"golang.org/x/mod/module"
	"golang.org/x/mod/semver"
	"gopkg.in/yaml.v3"
)

// Premise is what a rule depends on. All of it has to hold.
type Premise struct {
	// goLine is the range of the `go` line, or nil for any.
	goLine   *versionRange
	requires []requirement // sorted by path
}

type requirement struct {
	path string
	// versions is nil for any version.
	versions *versionRange
}

type versionRange struct {
	text   string
	bounds []bound
}

type bound struct{ op, version string }

// withoutGoLine is the version that the go command reads a go.mod without a
// `go` line as.
const withoutGoLine = "1.16"

// Spaces separate the bounds: without the last group, "<v2<v3" would read as
// two.
var oneBound = lazyregexp.New(`^\s*(<=|>=|<|>|=)\s*([^\s<>=]+)(\s|$)`)

// Error is a mistake in a premise, at its line of the file it is written in.
type Error struct {
	Line int
	msg  string
}

func (e *Error) Error() string { return e.msg }

func errorAt(n *yaml.Node, format string, args ...any) error {
	return &Error{n.Line, "premise: " + fmt.Sprintf(format, args...)}
}

func parseRange(s string, valid func(string) bool) (*versionRange, error) {
	out := &versionRange{text: strings.TrimSpace(s)}
	for rest := s; strings.TrimSpace(rest) != ""; {
		m := oneBound.Get().FindStringSubmatch(rest)
		if m == nil || !valid(m[2]) {
			return nil, fmt.Errorf("cannot read %q as a version range", s)
		}
		out.bounds = append(out.bounds, bound{m[1], m[2]})
		rest = rest[len(m[0]):]
	}
	if len(out.bounds) == 0 {
		return nil, fmt.Errorf("cannot read %q as a version range", s)
	}
	return out, nil
}

// holds reports whether every bound does, given how the version compares with
// the one of a bound.
func (r *versionRange) holds(compare func(bound string) int) bool {
	return !slices.ContainsFunc(r.bounds, func(b bound) bool {
		c := compare(b.version)
		switch b.op {
		case "<":
			return c >= 0
		case "<=":
			return c > 0
		case ">":
			return c <= 0
		case ">=":
			return c < 0
		}
		return c != 0
	})
}

func validGo(v string) bool { return version.IsValid("go" + v) }

// validModule asks for the "v" that go.mod writes.
func validModule(v string) bool { return semver.IsValid(v) }

// compareGo compares a `go` line with a bound as precisely as the bound is
// written: "<=1.21" holds for 1.21.5.
func compareGo(have, bound string) int {
	a, b := "go"+have, "go"+bound
	if version.Lang(b) == b {
		a = version.Lang(a)
	}
	return version.Compare(a, b)
}

// part is one key of a premise. The table of them is what Parse reads and what
// Schema describes, so that neither can miss a key of the other.
type part struct {
	key    string
	schema map[string]any
	parse  func(p *Premise, e entry) error
}

// rangeSchema is what parseRange reads, but for the versions themselves.
const rangeSchema = `^(\s*(<=|>=|<|>|=)\s*[^\s<>=]+(\s|$))+\s*$`

var parts = []part{
	{"go", map[string]any{
		"type": "string", "pattern": rangeSchema,
		"description": "A range that the go line of go.mod is in, such as \"<1.22\".",
	}, parseGo},
	{"require", map[string]any{
		"type": "object", "minProperties": 1,
		"description": "Modules that go.mod requires, each with a range of versions or \"\" for any.",
		"additionalProperties": map[string]any{"anyOf": []any{
			map[string]any{"type": "null"},
			map[string]any{"const": ""},
			map[string]any{"type": "string", "pattern": rangeSchema},
		}},
	}, parseRequire},
}

func keyNames() string {
	var names []string
	for _, p := range parts {
		names = append(names, p.key)
	}
	return strings.Join(names, " or ")
}

// Schema is the JSON Schema of each key of a premise.
func Schema() map[string]any {
	out := map[string]any{}
	for _, p := range parts {
		out[p.key] = p.schema
	}
	return out
}

func parseGo(p *Premise, e entry) error {
	s, err := text(e.value)
	if err == nil {
		p.goLine, err = parseRange(s, validGo)
	}
	if err != nil {
		return errorAt(e.value, "go: %v", err)
	}
	return nil
}

func parseRequire(p *Premise, e entry) error {
	modules, err := entries(e.value)
	if err == nil && len(modules) == 0 {
		err = errors.New("names no module")
	}
	if err != nil {
		return errorAt(e.value, "require: %v", err)
	}
	for _, m := range modules {
		r := requirement{path: m.key}
		// Not CheckPath, which also rejects a path without a dot, that
		// go.mod can require with a replace.
		if err := module.CheckImportPath(m.key); err != nil {
			return errorAt(m.at, "require: %q is not a module path", m.key)
		}
		s, err := text(m.value)
		if err == nil && s != "" {
			r.versions, err = parseRange(s, validModule)
		}
		if err != nil {
			return errorAt(m.value, "require: %s: %v", m.key, err)
		}
		p.requires = append(p.requires, r)
	}
	return nil
}

// Parse reads the value of a `premise` key. It returns nil for no key, and
// an *Error for a mistake.
func Parse(n *yaml.Node) (*Premise, error) {
	if n.IsZero() {
		return nil, nil
	}
	keys, err := entries(n)
	if err != nil {
		return nil, errorAt(n, "%v", err)
	}
	if len(keys) == 0 {
		return nil, errorAt(n, "needs go or require")
	}
	p := &Premise{}
	for _, e := range keys {
		i := slices.IndexFunc(parts, func(part part) bool { return part.key == e.key })
		if i < 0 {
			return nil, errorAt(e.at, "unknown key %q (want %s)", e.key, keyNames())
		}
		if err := parts[i].parse(p, e); err != nil {
			return nil, err
		}
	}
	slices.SortFunc(p.requires, func(a, b requirement) int { return strings.Compare(a.path, b.path) })
	return p, nil
}

type entry struct {
	key       string
	at, value *yaml.Node
}

func resolve(n *yaml.Node) *yaml.Node {
	for n.Kind == yaml.AliasNode {
		n = n.Alias
	}
	return n
}

// entries returns those of a mapping and of the mappings that "<<" merges into it.
func entries(n *yaml.Node) ([]entry, error) {
	var out []entry
	merged := map[*yaml.Node]bool{}
	var add func(n *yaml.Node) error
	add = func(n *yaml.Node) error {
		n = resolve(n)
		if n.Kind != yaml.MappingNode {
			return errors.New("want a mapping")
		}
		// Each once: an alias can merge a mapping into itself, and a few lines of
		// aliases can merge one billions of times.
		if merged[n] {
			return nil
		}
		merged[n] = true
		var more []*yaml.Node
		seen := map[string]bool{}
		for i := 0; i+1 < len(n.Content); i += 2 {
			at, value := n.Content[i], n.Content[i+1]
			k := resolve(at).Value
			if seen[k] {
				return fmt.Errorf("%q is written twice", k)
			}
			seen[k] = true
			if at.ShortTag() == "!!merge" {
				if more = []*yaml.Node{value}; resolve(value).Kind == yaml.SequenceNode {
					more = resolve(value).Content
				}
				continue
			}
			// The mapping itself wins over what it merges, and that over the next.
			if !slices.ContainsFunc(out, func(e entry) bool { return e.key == k }) {
				out = append(out, entry{k, at, value})
			}
		}
		for _, m := range more {
			if err := add(m); err != nil {
				return fmt.Errorf("<<: %w", err)
			}
		}
		return nil
	}
	if err := add(n); err != nil {
		return nil, err
	}
	return out, nil
}

// text is a scalar as written; "" for no value.
func text(n *yaml.Node) (string, error) {
	n = resolve(n)
	switch {
	case n.Kind != yaml.ScalarNode:
		return "", errors.New("want a version range")
	case n.ShortTag() == "!!null":
		return "", nil
	}
	return n.Value, nil
}

// String writes the premise on one line.
func (p *Premise) String() string {
	var out []string
	if p.goLine != nil {
		out = append(out, "go "+p.goLine.text)
	}
	for _, r := range p.requires {
		out = append(out, r.String())
	}
	return strings.Join(out, ", ")
}

func (r requirement) String() string {
	if r.versions == nil {
		return r.path
	}
	return r.path + " " + r.versions.text
}

// Failure is the first part of a premise that does not hold in a module.
type Failure struct {
	Premise string // the part, as in "go <1.22"
	// Found is what go.mod has instead: a version, or "" when it does not
	// require the module or has no `go` line.
	Found string
	// Module is the required module of the part, or "" for the `go` line.
	Module string
}

// HoldsFor reports whether a version meets a part of a premise, which is about the
// module with that path, or about the `go` line for "", as Failure has them.
func HoldsFor(part, module, version string) bool {
	valid, compare := validModule, semver.Compare
	if module == "" {
		module, valid, compare = "go", validGo, compareGo
	}
	text, ok := strings.CutPrefix(part, module+" ")
	if !ok {
		return part == module // any version
	}
	r, err := parseRange(text, valid)
	return err == nil && r.holds(func(b string) int { return compare(version, b) })
}

// Check returns what of the premise does not hold in the module of f, or nil.
func (p *Premise) Check(f *modfile.File) *Failure {
	if p.goLine != nil {
		line, have := "", withoutGoLine
		if f.Go != nil {
			line, have = f.Go.Version, f.Go.Version
		}
		if !p.goLine.holds(func(b string) int { return compareGo(have, b) }) {
			return &Failure{Premise: "go " + p.goLine.text, Found: line}
		}
	}
	for _, r := range p.requires {
		have := ""
		for _, m := range f.Require {
			if m.Mod.Path == r.path {
				have = m.Mod.Version
			}
		}
		if have == "" || r.versions != nil && !r.versions.holds(func(b string) int { return semver.Compare(have, b) }) {
			return &Failure{Premise: r.String(), Found: have, Module: r.path}
		}
	}
	return nil
}
