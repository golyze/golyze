package linters

import (
	"fmt"
	"math"
)

// Option values arrive from YAML: integers as int, other numbers as
// float64, lists as []any, maps as map[string]any.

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

func mapOpt(v any) (map[string]any, error) {
	m, ok := v.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("want a map")
	}
	return m, nil
}

// setOptions assigns each option of one check to the variable dst holds
// for its key (*bool, *int, *float64, *string, *[]string or *map[string]any),
// and fails on unknown keys and wrong types.
func setOptions(id string, opts map[string]any, dst map[string]any) error {
	for k, v := range opts {
		p, ok := dst[k]
		if !ok {
			return unknownOption(k, "%s: unknown option %q", id, k)
		}
		var err error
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
			panic(fmt.Sprintf("setOptions: unsupported %T", p))
		}
		if err != nil {
			return fmt.Errorf("%s: option %q: %w", id, k, err)
		}
	}
	return nil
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
