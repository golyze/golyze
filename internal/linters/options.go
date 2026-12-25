package linters

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"maps"
	"math"
	"reflect"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/golyze/golyze/internal/gone"
)

// OptionType is the type of an option's value in golyze.yaml. The names are
// the ones pattern rules declare their options with, and those of the types
// only built-in rules have.
type OptionType string

const (
	BoolType    OptionType = "bool"
	IntType     OptionType = "int"
	FloatType   OptionType = "float"
	StringType  OptionType = "string"
	StringsType OptionType = "[]string"
	ListType    OptionType = "list" // elements other than strings
	MapType     OptionType = "map"
)

// Option declares one option of a check.
type Option struct {
	Name string
	Type OptionType
	// Default is the value without the option: a bool, int, float64, string,
	// []string, []any or map[string]any, as Type says.
	Default any
	// Path: the value is the path of a file. A relative one is resolved against
	// the directory of the golyze.yaml that sets it, before Configure sees it,
	// and one outside the repository is an error. An option that makes a linter
	// read files is a Path or has Globs.
	Path bool
	// Globs: the same for comma-separated globs of files.
	Globs bool
	// Resolve does the same for a value that holds paths in another form.
	Resolve func(v any, dir string) any
	// Uniform: the option must have the same value in every file, because
	// the facts that other packages read depend on it, or because nobody can
	// tell what the analyzer keeps of it.
	Uniform bool
	// Set takes a value as YAML decodes it.
	Set func(v any) error
	// Reset returns to the default.
	Reset func()
	// accepts is Schema's answer when Set takes more than Type says.
	accepts map[string]any
	// anyCase: the name matches without regard to case.
	anyCase bool
	// store tells where the value is kept: copies of one Option, in several
	// checks, share it.
	store *byte
}

// Options are the options the check takes.
func (c *Check) Options() []Option { return c.Linter.options()[c.Name] }

// Option finds an option of the check by its name in golyze.yaml.
func (c *Check) Option(name string) (Option, bool) { return findOption(c.Options(), name) }

func findOption(opts []Option, name string) (Option, bool) {
	i := slices.IndexFunc(opts, func(o Option) bool {
		return o.Name == name || o.anyCase && strings.EqualFold(o.Name, name)
	})
	if i < 0 {
		return Option{}, false
	}
	return opts[i], true
}

// Paths lists the paths in a value of the option, nil for an option that holds
// none.
func (o Option) Paths(value string) []string {
	switch {
	case o.Path:
		return []string{value}
	case o.Globs:
		paths := strings.Split(value, ",")
		for i, p := range paths {
			paths[i] = strings.TrimSpace(p) // as go-critic does
		}
		return paths
	}
	return nil
}

// options runs Declare on first use, before anything can change an option,
// so a run that sets none does not pay for the declarations.
func (l *Linter) options() map[string][]Option {
	l.declare.Do(func() {
		if l.Declare != nil {
			l.declared = l.Declare()
		}
	})
	return l.declared
}

// Configure prepares the linter for a run with these options, by check name.
// An option they leave out has its default whatever an earlier call set, and
// nothing an earlier run left behind stays. After an error the linter needs
// another call before it runs. It must not be called during a run.
func (l *Linter) Configure(opts map[string]map[string]any) error {
	if l.Forget != nil {
		l.Forget()
	}
	if len(opts) == 0 && !l.configured {
		return nil
	}
	l.configured = true
	declared := l.options()
	for _, options := range declared {
		for _, o := range options {
			o.Reset()
		}
	}
	// Unknown options come before wrong values, because the migration drops
	// them; and all in order, so that of several checks that share a setting
	// the same one wins every time.
	var set []func() error
	for _, name := range slices.Sorted(maps.Keys(opts)) {
		id := l.Name + "/" + name
		if findCheck(l, name) == nil {
			return fmt.Errorf("%s: unknown check", id)
		}
		for _, k := range slices.Sorted(maps.Keys(opts[name])) {
			o, ok := findOption(declared[name], k)
			if f, was := gone.Option(id, k); !ok && was {
				return unknownOption(k, "%s: unknown option %q: %s", id, k, f)
			}
			if !ok {
				return unknownOption(k, "%s: unknown option %q (%s)", id, k, optionNames(declared[name]))
			}
			set = append(set, func() error {
				if err := o.Set(opts[name][k]); err != nil {
					return fmt.Errorf("%s: option %q: %w", id, k, err)
				}
				return nil
			})
		}
	}
	for _, f := range set {
		if err := f(); err != nil {
			return err
		}
	}
	if l.Apply != nil {
		if err := l.Apply(); err != nil {
			return fmt.Errorf("%s: %w", l.Name, err)
		}
	}
	return nil
}

// Changed is an option that a check runs with at another value than its
// default.
type Changed struct {
	Name  string
	Value any
	// From is the check whose entry set the value, under Key.
	From, Key string
}

// Changed lists, by name, what the check runs with after Configure(opts),
// which must have succeeded: an entry of another check can set an option
// they share, and of several the last by check name wins.
func (l *Linter) Changed(opts map[string]map[string]any, check string) []Changed {
	declared := l.options()[check]
	set := map[string]Changed{}
	for _, name := range slices.Sorted(maps.Keys(opts)) {
		for _, k := range slices.Sorted(maps.Keys(opts[name])) {
			from, ok := findOption(l.options()[name], k)
			if !ok {
				continue
			}
			i := slices.IndexFunc(declared, func(o Option) bool {
				return name == check && o.Name == from.Name || o.store != nil && o.store == from.store
			})
			if i >= 0 {
				set[declared[i].Name] = Changed{Name: declared[i].Name, Value: opts[name][k], From: name, Key: k}
			}
		}
	}
	var out []Changed
	for _, name := range slices.Sorted(maps.Keys(set)) {
		if o, _ := findOption(declared, name); !sameValue(o.Default, set[name].Value) {
			out = append(out, set[name])
		}
	}
	return out
}

// Signature identifies the values the check runs with after Configure(opts).
func (l *Linter) Signature(opts map[string]map[string]any, check string) string {
	values := map[string]any{}
	for _, c := range l.Changed(opts, check) {
		values[c.Name] = c.Value
	}
	b, err := yaml.Marshal(values)
	if err != nil {
		return fmt.Sprintf("%#v", values)
	}
	return string(b)
}

// sameValue compares a default with a value as YAML decodes it: a []string
// with a []any of the same texts, or an int with a float64 of its value.
func sameValue(def, v any) bool {
	a, errA := yaml.Marshal(def)
	b, errB := yaml.Marshal(v)
	return errA == nil && errB == nil && bytes.Equal(a, b)
}

func optionNames(opts []Option) string {
	if len(opts) == 0 {
		return "the rule has no options"
	}
	names := make([]string, len(opts))
	for i, o := range opts {
		names[i] = o.Name
	}
	slices.Sort(names)
	return "have " + strings.Join(names, ", ")
}

// sameOptions declares the same options for every check of l.
func sameOptions(l *Linter, declare func() []Option) func() map[string][]Option {
	return func() map[string][]Option {
		opts, out := declare(), map[string][]Option{}
		for _, c := range l.Checks {
			out[c.Name] = opts
		}
		return out
	}
}

// uniform marks options that must have the same value in every file.
func uniform(opts []Option) []Option {
	for i := range opts {
		opts[i].Uniform = true
	}
	return opts
}

// option declares an option kept in the variable p points to (*bool, *int,
// *float64, *string or *[]string). Its default is what the variable holds.
func option(name string, p any) Option {
	o := Option{Name: name, store: new(byte), Set: func(v any) error { return decodeInto(p, v) }}
	switch p := p.(type) {
	case *bool:
		o.Type, o.Default, o.Reset = BoolType, *p, keep(p)
	case *int:
		o.Type, o.Default, o.Reset = IntType, *p, keep(p)
	case *float64:
		o.Type, o.Default, o.Reset = FloatType, *p, keep(p)
	case *string:
		o.Type, o.Default, o.Reset = StringType, *p, keep(p)
	case *[]string:
		// Copies, because an analyzer may sort or extend the list it is given.
		def := slices.Clone(*p)
		// A nil default is an empty list, not the null that JSON writes it as.
		o.Type, o.Default, o.Reset = StringsType, append([]string{}, def...), func() { *p = slices.Clone(def) }
	default:
		panic(fmt.Sprintf("option %s: unsupported %T", name, p))
	}
	return o
}

// keep returns a function that puts back what p holds now.
func keep[T any](p *T) func() {
	v := *p
	return func() { *p = v }
}

// checkedOption refuses the values that would make the linter panic, so that
// they fail as golyze.yaml is read.
func checkedOption(o Option, check func(v any) error) Option {
	set := o.Set
	o.Set = func(v any) error {
		if err := check(v); err != nil {
			return err
		}
		return set(v)
	}
	return o
}

func atLeast(min int) func(any) error {
	return func(v any) error {
		i, err := intOpt(v)
		if err == nil && i < min {
			return fmt.Errorf("must be at least %d", min)
		}
		return err
	}
}

// parsedOption declares an option that parse turns into what p holds. def is
// what p holds now, written as in golyze.yaml.
func parsedOption[T any](name string, typ OptionType, def any, p *T, parse func(v any) (T, error)) Option {
	return Option{
		Name: name, Type: typ, Default: def, Reset: keep(p), store: new(byte),
		Set: func(v any) error {
			t, err := parse(v)
			if err == nil {
				*p = t
			}
			return err
		},
	}
}

// FlagOption declares an option kept in a flag. It takes every value whose
// text the flag accepts, and a list as its elements joined by commas; a flag
// of no other type than a string takes no map, null or list inside a list.
// The default comes back only if the flag.Value holds its state itself, which
// a flag.Func does not.
func FlagOption(name string, fs *flag.FlagSet, flagName string) Option {
	f := fs.Lookup(flagName)
	if f == nil {
		panic(fmt.Sprintf("option %s: no flag %s", name, flagName))
	}
	o := Option{
		Name: name, Type: StringType, Default: f.Value.String(), Reset: keepFlag(f.Value), store: new(byte),
		Set: func(v any) error { return fs.Set(flagName, flagValue(v)) },
	}
	if g, ok := f.Value.(flag.Getter); ok {
		switch v := g.Get().(type) {
		case bool:
			o.Type, o.Default = BoolType, v
		case int:
			o.Type, o.Default = IntType, v
		case int64:
			o.Type, o.Default = IntType, int(v)
		case uint:
			o.Type, o.Default = IntType, int(v)
		case uint64:
			o.Type, o.Default = IntType, int(v)
		case float64:
			o.Type, o.Default = FloatType, v
		}
	}
	o.accepts = flagAccepts(o.Type)
	if o.Type == StringType {
		// Such a flag takes any text, also Go's for a map, which names nothing.
		return checkedOption(o, scalarsOnly)
	}
	return o
}

// flagOptions declares an option for each flag; flags maps option names to
// flag names.
func flagOptions(fs *flag.FlagSet, flags map[string]string) []Option {
	var out []Option
	for _, name := range slices.Sorted(maps.Keys(flags)) {
		out = append(out, FlagOption(name, fs, flags[name]))
	}
	return out
}

// boolFlagOptions is flagOptions for flags whose options take true and false
// only, not their text.
func boolFlagOptions(fs *flag.FlagSet, flags map[string]string) []Option {
	out := flagOptions(fs, flags)
	for i, o := range out {
		out[i].accepts = nil
		out[i].Set = func(v any) error {
			if _, err := boolOpt(v); err != nil {
				return err
			}
			return o.Set(v)
		}
	}
	return out
}

// listFlagOption is FlagOption for a flag that holds a comma-separated list.
func listFlagOption(name string, fs *flag.FlagSet, flagName string) Option {
	o := FlagOption(name, fs, flagName)
	list := []string{}
	if s := fs.Lookup(flagName).Value.String(); s != "" {
		list = strings.Split(s, ",")
	}
	o.Type, o.Default, o.accepts = StringsType, list, flagAccepts(StringsType)
	return checkedOption(o, stringOrList)
}

var errStringOrList = errors.New("want a string or a list of strings")

// scalarsOnly refuses a map or a null, alone or in a list, and a list in a
// list.
func scalarsOnly(v any) error {
	list, ok := v.([]any)
	if !ok {
		list = []any{v}
	}
	for _, e := range list {
		switch e.(type) {
		case nil, []any, map[string]any, map[any]any:
			return errStringOrList
		}
	}
	return nil
}

// stringOrList refuses a number or a boolean that is not in a list. FlagOption
// checks the rest.
func stringOrList(v any) error {
	switch v.(type) {
	case string, []any, []string:
		return nil
	}
	return errStringOrList
}

// flagValue is the text of an option value for a flag.
func flagValue(v any) string {
	switch v := v.(type) {
	case []any:
		parts := make([]string, len(v))
		for i, e := range v {
			parts[i] = fmt.Sprint(e)
		}
		return strings.Join(parts, ",")
	case []string:
		return strings.Join(v, ",")
	default:
		return fmt.Sprint(v)
	}
}

// keepFlag returns a function that puts back what the flag holds now. Setting
// the flag to its old text is not enough: some flags add to what they hold,
// and some ignore an empty text.
func keepFlag(v flag.Value) func() {
	text := v.String()
	state := reflect.ValueOf(v)
	if state.Kind() == reflect.Pointer && !state.IsNil() {
		state = state.Elem()
	}
	saved := shallowCopy(state)
	return func() {
		switch {
		case state.Kind() == reflect.Map && !state.IsNil() && !saved.IsNil():
			// In place, because the analyzer may hold the map and not the flag.
			state.Clear()
			for it := saved.MapRange(); it.Next(); {
				state.SetMapIndex(it.Key(), it.Value())
			}
		case state.CanSet():
			state.Set(shallowCopy(saved))
		}
		// A flag can also point to a value elsewhere.
		if v.String() != text {
			_ = v.Set(text)
		}
	}
}

func shallowCopy(v reflect.Value) reflect.Value {
	out := reflect.New(v.Type()).Elem()
	switch {
	case v.Kind() == reflect.Slice && !v.IsNil():
		out.Set(reflect.AppendSlice(reflect.MakeSlice(v.Type(), 0, v.Len()), v))
	case v.Kind() == reflect.Map && !v.IsNil():
		out.Set(reflect.MakeMapWithSize(v.Type(), v.Len()))
		for it := v.MapRange(); it.Next(); {
			out.SetMapIndex(it.Key(), it.Value())
		}
	default:
		out.Set(v)
	}
	return out
}

// Option values arrive from YAML: integers as int, other numbers as
// float64, lists as []any, maps as map[string]any.

func boolOpt(v any) (bool, error) {
	b, ok := v.(bool)
	if !ok {
		return false, fmt.Errorf("want a boolean")
	}
	return b, nil
}

func intOpt(v any) (int, error) {
	switch v := v.(type) {
	case int:
		return v, nil
	case float64:
		if v == math.Trunc(v) {
			return int(v), nil
		}
	}
	return 0, fmt.Errorf("want an integer")
}

func uintOpt(v any) (uint, error) {
	i, err := intOpt(v)
	if err != nil {
		return 0, err
	}
	if i < 0 {
		return 0, fmt.Errorf("must not be negative")
	}
	return uint(i), nil
}

func floatOpt(v any) (float64, error) {
	switch v := v.(type) {
	case int:
		return float64(v), nil
	case float64:
		return v, nil
	}
	return 0, fmt.Errorf("want a number")
}

func stringOpt(v any) (string, error) {
	s, ok := v.(string)
	if !ok {
		return "", fmt.Errorf("want a string")
	}
	return s, nil
}

func stringList(v any) ([]string, error) {
	switch v := v.(type) {
	case []string:
		return v, nil
	case []any:
		out := make([]string, len(v))
		for i, e := range v {
			s, ok := e.(string)
			if !ok {
				return nil, fmt.Errorf("want a list of strings")
			}
			out[i] = s
		}
		return out, nil
	}
	return nil, fmt.Errorf("want a list of strings")
}

func listOpt(v any) ([]any, error) {
	l, ok := v.([]any)
	if !ok {
		return nil, fmt.Errorf("want a list")
	}
	return l, nil
}

func mapOpt(v any) (map[string]any, error) {
	m, ok := v.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("want a map")
	}
	return m, nil
}

// setOptions reads a map inside an option's value: each key is assigned to
// the variable dst holds for it, and unknown keys and wrong types fail.
func setOptions(id string, opts map[string]any, dst map[string]any) error {
	for _, k := range slices.Sorted(maps.Keys(opts)) {
		p, ok := dst[k]
		if !ok {
			return unknownOption(k, "%s: unknown option %q", id, k)
		}
		if err := decodeInto(p, opts[k]); err != nil {
			return fmt.Errorf("%s: option %q: %w", id, k, err)
		}
	}
	return nil
}

// decodeInto decodes v into the variable p points to (*bool, *int, *float64,
// *string, *[]string or *map[string]any).
func decodeInto(p, v any) (err error) {
	switch p := p.(type) {
	case *bool:
		*p, err = boolOpt(v)
	case *int:
		*p, err = intOpt(v)
	case *float64:
		*p, err = floatOpt(v)
	case *string:
		*p, err = stringOpt(v)
	case *[]string:
		*p, err = stringList(v)
	case *map[string]any:
		*p, err = mapOpt(v)
	default:
		panic(fmt.Sprintf("decodeInto: unsupported %T", p))
	}
	return err
}

// UnknownOptionError is an option key a linter does not read. golangci-lint
// ignores such keys in its settings, so the migration drops them.
type UnknownOptionError struct {
	Key string
	msg string
}

func (e *UnknownOptionError) Error() string { return e.msg }

func unknownOption(key, format string, args ...any) error {
	return &UnknownOptionError{Key: key, msg: fmt.Sprintf(format, args...)}
}
