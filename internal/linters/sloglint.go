package linters

import (
	"fmt"

	"go-simpler.org/sloglint"
)

func init() { register(sloglintLinter()) }

func sloglintLinter() *Linter {
	opts := &sloglint.Options{NoMixedArguments: true}
	l := &Linter{Name: "sloglint", Checks: []*Check{{Name: "slog-style", Analyzer: withModule(sloglint.New(opts)), Default: true}}}
	l.Declare = sameOptions(l, func() []Option {
		return []Option{
			option("no-global", &opts.NoGlobalLogger),
			option("context", &opts.ContextOnly),
			option("static-msg", &opts.StaticMessage),
			option("msg-style", &opts.MessageStyle),
			option("no-mixed-args", &opts.NoMixedArguments),
			option("kv-only", &opts.KeyValuePairsOnly),
			option("attr-only", &opts.AttributesOnly),
			option("args-on-sep-lines", &opts.ArgumentsOnSeparateLines),
			option("no-raw-keys", &opts.ConstantKeys),
			option("allowed-keys", &opts.AllowedKeys),
			option("forbidden-keys", &opts.ForbiddenKeys),
			option("key-naming-case", &opts.KeyNamingCase),
			parsedOption("custom-funcs", ListType, []any{}, &opts.CustomFuncs, sloglintFuncs),
		}
	})
	return l
}

// sloglintFuncs reads the `custom-funcs` option: a list of name, msg-pos and
// args-pos entries.
func sloglintFuncs(v any) ([]sloglint.Func, error) {
	list, err := listOpt(v)
	if err != nil {
		return nil, err
	}
	var out []sloglint.Func
	for i, e := range list {
		m, err := mapOpt(e)
		if err != nil {
			return nil, fmt.Errorf("entry %d: %w", i, err)
		}
		var fn sloglint.Func
		dst := map[string]any{"name": &fn.FullName, "msg-pos": &fn.MessagePos, "args-pos": &fn.ArgumentsPos}
		if err := setOptions(fmt.Sprintf("entry %d", i), m, dst); err != nil {
			return nil, err
		}
		out = append(out, fn)
	}
	return out, nil
}
