// Package pattern runs pattern rules: rules written as a Go snippet with
// metavariables, narrowed by type and object conditions, loaded from YAML
// files in .golyze/rules without a build.
//
//	message: "Do not call {f}."
//	hint: Use clock.Now so tests can control time.
//	pattern: $f($*_)
//	where:
//	  f: { object: { in: $options.functions } }
//
// A metavariable $x matches one node and $*x any number of list elements
// (arguments, statements); $_ matches without binding. A metavariable used
// twice must match the same source text both times.
package pattern

import (
	"bytes"
	"errors"
	"fmt"
	"go/ast"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"syscall"

	"gopkg.in/yaml.v3"

	"github.com/golyze/golyze/internal/premise"
	"github.com/golyze/golyze/internal/yamldoc"
)

// Rule is one loaded pattern rule.
type Rule struct {
	Name string // the ID is local/<Name>
	File string
	// Content is what File held when the rule was read.
	Content []byte
	Message string
	Hint    string
	Options map[string]Option
	Where   map[string]Cond
	Written Written
	pattern *compiled
	// fix is what replaces a match, or nil. FixSafe: --fix applies it, unless
	// golyze.yaml says otherwise.
	fix     *template
	FixSafe bool
	inside  []*compiled
	outside []*compiled
	has     []*compiled
	notHas  []*compiled
	// Premise is what the rule depends on, or nil.
	Premise *premise.Premise
	// Style: the rule is about style, so golyze rule demote can lower it.
	Style bool
	// Examples must match, and be fixed as they say (Invalid), or not match
	// (Valid).
	Invalid []Example
	Valid   []string
	// Outside finds the types of TypeNames that a linted package does not
	// reach through its imports. Nil finds none.
	Outside Outside
}

// Written holds the pattern and the conditions of a rule as its file has
// them, for golyze explain.
type Written struct {
	Pattern, Fix                   string
	Inside, NotInside, Has, NotHas []string
	Where                          map[string]any
}

// Option declares one rule option.
type Option struct {
	Type    string // string, int, bool, []string
	Default any
	regexp  bool // a text condition refers to it
}

// Convert checks a value as YAML decodes it against the option's type, and
// against what the conditions that refer to the option take.
func (o Option) Convert(v any) (any, error) {
	cv, err := convert(o.Type, v)
	if err == nil && o.regexp {
		_, err = regexp.Compile(cv.(string))
	}
	return cv, err
}

// optionPrefix starts a value of a condition that is the name of an option.
const optionPrefix = "$options."

// Cond is a condition on what a metavariable matched.
type Cond struct {
	Type        string    // the type, printed with package paths or names, or $options.<name>
	Implements  *typeExpr // an interface the type implements, or nil
	Assignable  *typeExpr // a type the value is assignable to, or nil
	Object      *ObjCond  // the object the identifier or selector refers to
	Text        string    // a regular expression on the source text, or $options.<name>
	Not         *Cond
	textPattern *regexp.Regexp // nil when Text is an option
}

// ObjCond matches the object an identifier refers to.
type ObjCond struct {
	In any // a list of qualified names (time.Now, (net/http.Client).Do), or $options.<name>
}

type file struct {
	Message   string   `yaml:"message"`
	Hint      string   `yaml:"hint"`
	Pattern   string   `yaml:"pattern"`
	Fix       *string  `yaml:"fix"`
	FixSafety string   `yaml:"fix-safety"`
	Inside    []string `yaml:"inside"`
	NotInside []string `yaml:"not-inside"`
	Has       []string `yaml:"has"`
	NotHas    []string `yaml:"not-has"`
	// Not yaml.Node: Node.Decode would accept an unknown key of a condition.
	Where   map[string]condFile `yaml:"where"`
	Options map[string]struct {
		Type    string `yaml:"type"`
		Default any    `yaml:"default"`
	} `yaml:"options"`
	Examples struct {
		Invalid []Example `yaml:"invalid"`
		Valid   []string  `yaml:"valid"`
	} `yaml:"examples"`
	Premise yaml.Node `yaml:"premise"`
	Style   bool      `yaml:"style"`
}

type condFile struct {
	Type       string    `yaml:"type"`
	Implements string    `yaml:"implements"`
	Assignable string    `yaml:"assignable-to"`
	Object     *ObjCond  `yaml:"object"`
	Text       string    `yaml:"text"`
	Not        *condFile `yaml:"not"`
}

// Load reads every rule in dirs, nearest directory first. Two rules with
// one name are an error, so a module cannot silently replace a shared rule.
func Load(dirs []string) ([]*Rule, error) {
	var out []*Rule
	seen := map[string]string{}
	for _, dir := range dirs {
		files, err := ruleFiles(dir)
		if err != nil {
			return nil, err
		}
		for _, name := range files {
			r, err := LoadFile(name)
			if err != nil {
				return nil, err
			}
			if prev, ok := seen[r.Name]; ok {
				return nil, fmt.Errorf("rule local/%s is defined twice: %s and %s", r.Name, prev, name)
			}
			seen[r.Name] = name
			out = append(out, r)
		}
		// After the files, so that the error names one where there is one.
		if err := searchable(dir); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// searchable returns why the files in dir cannot be opened. A directory that
// can be listed but not searched hides the go.mod of Go rules, which then look
// like no rules at all.
func searchable(dir string) error {
	if _, err := os.Stat(dir + string(filepath.Separator) + "."); err != nil && !absent(err) {
		return &fs.PathError{Op: "open", Path: dir, Err: errors.Unwrap(err)}
	}
	return nil
}

// List is Files for a caller that does not load the rules: it says why a
// directory cannot be read, which would otherwise look like one without rules.
func List(dirs []string) ([]string, error) {
	var out []string
	for _, dir := range dirs {
		files, err := ruleFiles(dir)
		if err == nil {
			err = searchable(dir)
		}
		if err != nil {
			return nil, err
		}
		out = append(out, files...)
	}
	sort.Strings(out)
	return out, nil
}

// absent reports whether err says that there is no rule directory.
func absent(err error) bool {
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR)
}

// Files lists the rule files in dirs, for cache keys.
func Files(dirs []string) []string {
	var out []string
	for _, dir := range dirs {
		// Load reports a directory that cannot be read.
		files, _ := ruleFiles(dir)
		out = append(out, files...)
	}
	sort.Strings(out)
	return out
}

// ruleFiles lists the rule files in dir, sorted by name. Not with filepath.Glob, which reads a [ in the path of dir as
// a pattern and then finds nothing.
func ruleFiles(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil && !absent(err) {
		return nil, err
	}
	var out []string
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".yaml") {
			out = append(out, filepath.Join(dir, e.Name()))
		}
	}
	return out, nil
}

// LoadFile reads one rule.
func LoadFile(path string) (*Rule, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var f file
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&f); err != nil {
		return nil, fmt.Errorf("%s: %v", path, err)
	}
	if line, err := yamldoc.Second(dec); err != nil {
		return nil, fmt.Errorf("%s: %v", path, err)
	} else if line != 0 {
		return nil, fmt.Errorf("%s:%d: a second YAML document: a rule file holds one rule", path, line)
	}
	// The conditions as written, without the fields of condFile they leave out.
	var written struct {
		Where map[string]any `yaml:"where"`
	}
	if err := yaml.Unmarshal(data, &written); err != nil {
		return nil, fmt.Errorf("%s: %v", path, err)
	}
	r := &Rule{
		Name:    strings.TrimSuffix(filepath.Base(path), ".yaml"),
		File:    path,
		Content: data,
		Message: f.Message,
		Hint:    f.Hint,
		Style:   f.Style,
		Options: map[string]Option{},
		Where:   map[string]Cond{},
		Invalid: f.Examples.Invalid,
		Valid:   f.Examples.Valid,
		Written: Written{Pattern: f.Pattern, Inside: f.Inside, NotInside: f.NotInside, Has: f.Has, NotHas: f.NotHas, Where: map[string]any{}},
	}
	errf := func(format string, args ...any) error {
		return fmt.Errorf("%s: %s", path, fmt.Sprintf(format, args...))
	}
	if r.Message == "" || r.Hint == "" {
		return nil, errf("message and hint are required")
	}
	if f.Pattern == "" {
		return nil, errf("pattern is required")
	}
	if r.pattern, err = compile(f.Pattern); err != nil {
		return nil, errf("pattern: %v", err)
	}
	if err := r.loadFix(&f); err != nil {
		return nil, errf("%v", err)
	}
	for _, k := range []struct {
		key      string
		patterns []string
		into     *[]*compiled
	}{
		{"inside", f.Inside, &r.inside},
		{"not-inside", f.NotInside, &r.outside},
		{"has", f.Has, &r.has},
		{"not-has", f.NotHas, &r.notHas},
	} {
		for _, p := range k.patterns {
			c, err := compile(p)
			if err != nil {
				return nil, errf("%s: %v", k.key, err)
			}
			*k.into = append(*k.into, c)
		}
	}
	var wrong *premise.Error
	if r.Premise, err = premise.Parse(&f.Premise); errors.As(err, &wrong) {
		return nil, fmt.Errorf("%s:%d: %v", path, wrong.Line, err)
	}
	for name, o := range f.Options {
		switch o.Type {
		case "string", "int", "bool", "[]string":
		default:
			return nil, errf("option %s: type %q is not one of string, int, bool, []string", name, o.Type)
		}
		def, err := convert(o.Type, o.Default)
		if err != nil {
			return nil, errf("option %s: default: %v", name, err)
		}
		r.Options[name] = Option{Type: o.Type, Default: def}
	}
	for mv, cf := range f.Where {
		if !slices.Contains(r.pattern.vars, mv) {
			if !uses(r.has, mv) {
				return nil, errf("where: $%s does not occur in pattern or has", mv)
			}
			// Skipping the condition in not-has would hide findings silently.
			if uses(r.notHas, mv) {
				return nil, errf("where: $%s of has also occurs in not-has, which takes no conditions; rename one", mv)
			}
		}
		c, err := r.cond(cf)
		if err != nil {
			return nil, errf("where.%s: %v", mv, err)
		}
		r.Where[mv] = c
		r.Written.Where[mv] = written.Where[mv]
	}
	for _, ref := range regexp.MustCompile(`\{([A-Za-z_][A-Za-z0-9_]*)\}`).FindAllStringSubmatch(r.Message, -1) {
		if !slices.Contains(r.pattern.vars, ref[1]) {
			return nil, errf("message: {%s} is not a metavariable of the pattern", ref[1])
		}
	}
	return r, nil
}

func uses(patterns []*compiled, mv string) bool {
	return slices.ContainsFunc(patterns, func(c *compiled) bool { return slices.Contains(c.vars, mv) })
}

// optionIn returns the name of the string option that a value of a condition
// refers to, or "". Inside a longer value the reference would be plain text
// that matches nothing.
func (r *Rule) optionIn(key, value string) (string, error) {
	// In a regular expression, \$options. stands for that text.
	if !strings.Contains(strings.ReplaceAll(value, `\$`, ""), optionPrefix) {
		return "", nil
	}
	name, ok := strings.CutPrefix(value, optionPrefix)
	if !ok {
		return "", fmt.Errorf("%s: %q has more than $options.<name>; put the whole value in the option", key, value)
	}
	if o, ok := r.Options[name]; !ok || o.Type != "string" {
		return "", fmt.Errorf("%s: %s is not a string option", key, value)
	}
	return name, nil
}

func (r *Rule) cond(cf condFile) (Cond, error) {
	c := Cond{Type: cf.Type, Object: cf.Object, Text: cf.Text}
	for _, k := range []struct{ key, value string }{{"implements", cf.Implements}, {"assignable-to", cf.Assignable}} {
		if strings.Contains(k.value, optionPrefix) {
			return c, fmt.Errorf("%s: %q: it takes no option; type, text and object.in do", k.key, k.value)
		}
	}
	if _, err := r.optionIn("type", cf.Type); err != nil {
		return c, err
	}
	textOption, err := r.optionIn("text", cf.Text)
	if err != nil {
		return c, err
	}
	if cf.Implements != "" {
		if c.Implements = parseType(cf.Implements); c.Implements == nil || !c.Implements.canBeInterface() {
			return c, fmt.Errorf("implements: %q is not an interface; write one as in error, io.Reader or net/http.Handler", cf.Implements)
		}
	}
	if cf.Assignable != "" {
		if c.Assignable = parseType(cf.Assignable); c.Assignable == nil {
			return c, fmt.Errorf("assignable-to: golyze cannot read %q as a type; write one as in error, *net/http.Request or []byte", cf.Assignable)
		}
	}
	if textOption != "" {
		o := r.Options[textOption]
		o.regexp = true
		if _, err := o.Convert(o.Default); err != nil {
			return c, fmt.Errorf("text: default of option %s: %v", textOption, err)
		}
		r.Options[textOption] = o
	} else if cf.Text != "" {
		if c.textPattern, err = regexp.Compile(cf.Text); err != nil {
			return c, err
		}
	}
	if cf.Object != nil {
		switch in := cf.Object.In.(type) {
		case string:
			name, ok := strings.CutPrefix(in, optionPrefix)
			if !ok {
				return c, fmt.Errorf("object.in: %q is neither a list nor $options.<name>", in)
			}
			if o, ok := r.Options[name]; !ok || o.Type != "[]string" {
				return c, fmt.Errorf("object.in: %s is not a []string option", in)
			}
		case []any:
		default:
			return c, fmt.Errorf("object.in: want a list or $options.<name>")
		}
	}
	if cf.Not != nil {
		n, err := r.cond(*cf.Not)
		if err != nil {
			return c, err
		}
		c.Not = &n
	}
	return c, nil
}

// Resolve applies options from golyze.yaml over the rule's defaults.
func (r *Rule) Resolve(opts map[string]any) (map[string]any, error) {
	out := map[string]any{}
	for name, o := range r.Options {
		out[name] = o.Default
	}
	for name, v := range opts {
		o, ok := r.Options[name]
		if !ok {
			return nil, fmt.Errorf("local/%s: unknown option %q", r.Name, name)
		}
		cv, err := o.Convert(v)
		if err != nil {
			return nil, fmt.Errorf("local/%s: option %s: %v", r.Name, name, err)
		}
		out[name] = cv
	}
	return out, nil
}

func convert(typ string, v any) (any, error) {
	switch typ {
	case "string":
		if v == nil {
			return "", nil
		}
		s, ok := v.(string)
		if !ok {
			return nil, fmt.Errorf("want a string, got %v", v)
		}
		return s, nil
	case "int":
		if v == nil {
			return 0, nil
		}
		n, ok := v.(int)
		if !ok {
			return nil, fmt.Errorf("want an integer, got %v", v)
		}
		return n, nil
	case "bool":
		if v == nil {
			return false, nil
		}
		b, ok := v.(bool)
		if !ok {
			return nil, fmt.Errorf("want true or false, got %v", v)
		}
		return b, nil
	case "[]string":
		if v == nil {
			return []string(nil), nil
		}
		if ss, ok := v.([]string); ok {
			return ss, nil
		}
		list, ok := v.([]any)
		if !ok {
			return nil, fmt.Errorf("want a list of strings, got %v", v)
		}
		out := make([]string, len(list))
		for i, e := range list {
			s, ok := e.(string)
			if !ok {
				return nil, fmt.Errorf("want a list of strings, got %v", e)
			}
			out[i] = s
		}
		return out, nil
	}
	return nil, fmt.Errorf("unknown type %q", typ)
}

// RootType is the node type the pattern's root has, for subscribing.
func (r *Rule) RootType() ast.Node { return r.pattern.root }
