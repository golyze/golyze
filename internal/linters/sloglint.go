package linters

import (
	"fmt"

	"go-simpler.org/sloglint"
)

func init() { register(sloglintLinter()) }

func sloglintLinter() *Linter {
	opts := &sloglint.Options{NoMixedArguments: true}
	l := &Linter{Name: "sloglint", Checks: []*Check{{Name: "slog-style", Analyzer: sloglint.New(opts), Default: true}}}
	l.Configure = func(all map[string]map[string]any) error {
		rest := map[string]map[string]any{}
		var customFuncs []any
		for name, o := range all {
			rest[name] = map[string]any{}
			for k, v := range o {
				if k != "custom-funcs" {
					rest[name][k] = v
					continue
				}
				list, ok := v.([]any)
				if !ok {
					return fmt.Errorf("sloglint/%s: option %q: want a list", name, k)
				}
				customFuncs = list
			}
		}
		err := checkOptions("sloglint", map[string]map[string]any{"slog-style": {
			"no-global":         &opts.NoGlobalLogger,
			"context":           &opts.ContextOnly,
			"static-msg":        &opts.StaticMessage,
			"msg-style":         &opts.MessageStyle,
			"no-mixed-args":     &opts.NoMixedArguments,
			"kv-only":           &opts.KeyValuePairsOnly,
			"attr-only":         &opts.AttributesOnly,
			"args-on-sep-lines": &opts.ArgumentsOnSeparateLines,
			"no-raw-keys":       &opts.ConstantKeys,
			"allowed-keys":      &opts.AllowedKeys,
			"forbidden-keys":    &opts.ForbiddenKeys,
			"key-naming-case":   &opts.KeyNamingCase,
		}})(rest)
		if err != nil {
			return err
		}
		for i, e := range customFuncs {
			m, ok := e.(map[string]any)
			if !ok {
				return fmt.Errorf("sloglint/slog-style: option \"custom-funcs\": entry %d: want a map", i)
			}
			fn := sloglint.Func{}
			dst := map[string]any{"name": &fn.FullName, "msg-pos": &fn.MessagePos, "args-pos": &fn.ArgumentsPos}
			if err := setOptions(fmt.Sprintf("sloglint/slog-style: custom-funcs[%d]", i), m, dst); err != nil {
				return err
			}
			opts.CustomFuncs = append(opts.CustomFuncs, fn)
		}
		return nil
	}
	return l
}
