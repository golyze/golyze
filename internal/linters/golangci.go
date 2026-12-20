package linters

import (
	"fmt"
	"maps"
	"slices"
)

// golangciMigrations translate a linter's golangci-lint settings into golyze
// checks and options, for linters whose settings select checks or are not
// golyze option names. A linter can also set Linter.Migrate itself.
var golangciMigrations = map[string]func(l *Linter, s map[string]any) (map[string]map[string]any, error){
	"modernize":   migrateModernize,
	"testifylint": migrateTestifylint,
	"mnd":         migrateMnd,
	"errorlint":   migrateErrorlint,
	"thelper":     migrateThelper,
	"spancheck":   migrateSpancheck,
	"loggercheck": migrateLoggercheck,
	"decorder":    migrateDecorder,
	"gosec":       migrateGosec,
	"gocritic":    migrateGocritic,
	"revive":      migrateRevive,
}

// selection is golangci-lint's usual enable-all/disable-all/enable/disable
// vocabulary for picking a linter's sub-checks.
type selection struct {
	all, none       bool
	enable, disable []string
}

func (s selection) pick(l *Linter) map[string]map[string]any {
	out := map[string]map[string]any{}
	for _, c := range l.Checks {
		on := c.Default
		if s.all {
			on = true
		}
		if s.none {
			on = false
		}
		if slices.Contains(s.enable, c.Name) {
			on = true
		}
		if slices.Contains(s.disable, c.Name) {
			on = false
		}
		if on {
			out[c.Name] = map[string]any{}
		}
	}
	return out
}

// take removes key from s and decodes it with dec.
func take[T any](s map[string]any, key string, dec func(any) (T, error), dst *T) error {
	v, ok := s[key]
	if !ok {
		return nil
	}
	delete(s, key)
	t, err := dec(v)
	if err != nil {
		return fmt.Errorf("%s: %w", key, err)
	}
	*dst = t
	return nil
}

// rest gives the remaining settings to every selected check.
func rest(out map[string]map[string]any, s map[string]any, only ...string) {
	for name, o := range out {
		if len(only) > 0 && !slices.Contains(only, name) {
			continue
		}
		maps.Copy(o, s)
	}
}

func migrateModernize(l *Linter, s map[string]any) (map[string]map[string]any, error) {
	s = maps.Clone(s)
	var sel selection
	if err := take(s, "disable", stringList, &sel.disable); err != nil {
		return nil, err
	}
	if len(s) > 0 {
		return nil, fmt.Errorf("modernize: unknown settings %v", slices.Sorted(maps.Keys(s)))
	}
	return sel.pick(l), nil
}

func migrateTestifylint(l *Linter, s map[string]any) (map[string]map[string]any, error) {
	s = maps.Clone(s)
	var sel selection
	for _, err := range []error{
		take(s, "enable-all", boolOpt, &sel.all),
		take(s, "disable-all", boolOpt, &sel.none),
		take(s, "enable", stringList, &sel.enable),
		take(s, "disable", stringList, &sel.disable),
	} {
		if err != nil {
			return nil, fmt.Errorf("testifylint: %w", err)
		}
	}
	out := sel.pick(l)
	for name, v := range s {
		opts, err := mapOpt(v)
		if err != nil {
			return nil, fmt.Errorf("testifylint: %s: %w", name, err)
		}
		if _, ok := testifylintOptions[name]; !ok {
			return nil, fmt.Errorf("testifylint: unknown setting %q", name)
		}
		if o, ok := out[name]; ok {
			maps.Copy(o, opts)
		}
	}
	return out, nil
}

func migrateMnd(l *Linter, s map[string]any) (map[string]map[string]any, error) {
	s = maps.Clone(s)
	var checks []string
	if err := take(s, "checks", stringList, &checks); err != nil {
		return nil, fmt.Errorf("mnd: %w", err)
	}
	sel := selection{}
	if checks != nil {
		sel = selection{none: true, enable: checks}
	}
	out := sel.pick(l)
	rest(out, s)
	return out, nil
}

func migrateErrorlint(l *Linter, s map[string]any) (map[string]map[string]any, error) {
	s = maps.Clone(s)
	on := map[string]bool{"errorf": true, "asserts": true, "comparison": true}
	for name := range on {
		var b = true
		if err := take(s, name, boolOpt, &b); err != nil {
			return nil, fmt.Errorf("errorlint: %w", err)
		}
		on[name] = b
	}
	out := map[string]map[string]any{}
	for name, b := range on {
		if b {
			out[name] = map[string]any{}
		}
	}
	if v, ok := s["errorf-multi"]; ok {
		delete(s, "errorf-multi")
		if o, ok := out["errorf"]; ok {
			o["errorf-multi"] = v
		}
	}
	rest(out, s, "asserts", "comparison")
	return out, nil
}

func migrateThelper(l *Linter, s map[string]any) (map[string]map[string]any, error) {
	out := selection{}.pick(l)
	for key, prefix := range map[string]string{"test": "t", "fuzz": "f", "benchmark": "b", "tb": "tb"} {
		v, ok := s[key]
		if !ok {
			continue
		}
		m, err := mapOpt(v)
		if err != nil {
			return nil, fmt.Errorf("thelper: %s: %w", key, err)
		}
		for what, b := range m {
			on, err := boolOpt(b)
			if err != nil {
				return nil, fmt.Errorf("thelper: %s.%s: %w", key, what, err)
			}
			if !on {
				delete(out, prefix+"_"+what)
			}
		}
	}
	return out, nil
}

func migrateSpancheck(l *Linter, s map[string]any) (map[string]map[string]any, error) {
	s = maps.Clone(s)
	var checks []string
	if err := take(s, "checks", stringList, &checks); err != nil {
		return nil, fmt.Errorf("spancheck: %w", err)
	}
	sel := selection{}
	if checks != nil {
		sel = selection{none: true, enable: append(checks, "unassigned-span")}
	}
	out := sel.pick(l)
	if v, ok := s["ignore-check-signatures"]; ok {
		delete(s, "ignore-check-signatures")
		for _, name := range []string{"set-status", "record-error"} {
			if o, ok := out[name]; ok {
				o["ignore-check-signatures"] = v
			}
		}
	}
	rest(out, s)
	return out, nil
}

func migrateLoggercheck(l *Linter, s map[string]any) (map[string]map[string]any, error) {
	s = maps.Clone(s)
	var sel selection
	for _, lib := range loggercheckLibs {
		on := true
		if err := take(s, lib, boolOpt, &on); err != nil {
			return nil, fmt.Errorf("loggercheck: %w", err)
		}
		if !on {
			sel.disable = append(sel.disable, lib)
		}
	}
	out := sel.pick(l)
	if v, ok := s["rules"]; ok {
		delete(s, "rules")
		out["custom-rules"]["rules"] = v
	}
	rest(out, s)
	return out, nil
}

func migrateDecorder(l *Linter, s map[string]any) (map[string]map[string]any, error) {
	s = maps.Clone(s)
	var sel selection
	for key, check := range map[string]string{
		"disable-dec-num-check":         "dec-num",
		"disable-dec-order-check":       "dec-order",
		"disable-init-func-first-check": "init-func-first",
	} {
		off := true
		if err := take(s, key, boolOpt, &off); err != nil {
			return nil, fmt.Errorf("decorder: %w", err)
		}
		if !off {
			sel.enable = append(sel.enable, check)
		}
	}
	out := sel.pick(l)
	for k, v := range s {
		for name, o := range out {
			switch {
			case k == "dec-order" && name == "dec-order",
				k == "ignore-underscore-vars" && name != "init-func-first",
				name == "dec-num" && k != "dec-order":
				o[k] = v
			}
		}
	}
	return out, nil
}

func migrateGosec(l *Linter, s map[string]any) (map[string]map[string]any, error) {
	s = maps.Clone(s)
	var sel selection
	if err := take(s, "includes", stringList, &sel.enable); err != nil {
		return nil, fmt.Errorf("gosec: %w", err)
	}
	if err := take(s, "excludes", stringList, &sel.disable); err != nil {
		return nil, fmt.Errorf("gosec: %w", err)
	}
	// golangci-lint runs only the included rules when includes is set.
	sel.none = len(sel.enable) > 0
	out := sel.pick(l)
	rest(out, s)
	return out, nil
}
