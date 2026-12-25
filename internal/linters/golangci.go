package linters

import (
	"fmt"
	"maps"
	"slices"
	"strings"
)

// golangciMigrations translate a linter's golangci-lint settings into the checks
// they turn on, for linters whose settings select checks. A migration takes the
// settings that it converts out of s; FromGolangci gives the others to the checks
// that have an option of the name. A linter can also set Linter.Migrate itself.
var golangciMigrations = map[string]func(l *Linter, s map[string]any) (map[string]map[string]any, error){
	"modernize":   migrateModernize,
	"testifylint": migrateTestifylint,
	"mnd":         migrateMnd,
	"errorlint":   switches(sameNames("errorf", "asserts", "comparison")),
	"thelper":     migrateThelper,
	"spancheck":   migrateSpancheck,
	"loggercheck": switches(sameNames(loggercheckLibs...)),
	"decorder":    migrateDecorder,
	"gosec":       migrateGosec,
	"gocritic":    migrateGocritic,
	"revive":      migrateRevive,
	"godoclint":   migrateGodoclint,
	"iface":       migrateIface,
	"exhaustive":  migrateExhaustive,
	"goconst":     migrateGoconst,
	"varnamelen":  migrateVarnamelen,

	"embeddedstructfieldcheck": switches(sameNames("forbid-mutex", "empty-line")),
	"funcorder":                switches(sameNames("constructor", "struct-method", "function")),
	"unqueryvet":               migrateUnqueryvet,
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

// UnknownSetting is a setting that no check has.
type UnknownSetting struct {
	Key string
	// Fails: golangci-lint stops with an error at it. It ignores the others.
	Fails bool
}

// fails marks a setting left in s as one that golangci-lint stops at.
type fails struct{}

// unread marks a setting left in s as one that golangci-lint does not read. It keeps
// the setting from the checks that have an option of its name.
type unread struct{}

// golangciReads are the keys that golangci-lint reads in the settings of the
// linters that call ignore, and in revive's rules. testifylint also has
// testifylintOptions.
var golangciReads = []string{
	"arguments", "confidence", "directives", "disable", "disable-all", "disabled",
	"disabled-checks", "disabled-tags", "enable", "enable-all", "enable-all-rules",
	"enable-default-rules", "enabled-checks", "enabled-tags", "error-code", "exclude",
	"max-open-files", "name", "rules", "settings", "severity", "warning-code",
}

// ignore leaves prefix+key in s as a setting that golangci-lint ignores. It reads
// a key in any case, so one that differs from a key of golangciReads only in that
// is not ignored, and stops the migration.
func ignore(l *Linter, s map[string]any, prefix, key string) error {
	lower := strings.ToLower(key)
	_, option := testifylintOptions[lower]
	if key != lower && (option || slices.Contains(golangciReads, lower)) {
		return fmt.Errorf("%s: unknown setting %q: golangci-lint reads a key in any case, so write it in lower case", l.Name, prefix+key)
	}
	s[prefix+key] = unread{}
	return nil
}

// ignoreRest is for a linter whose migration has taken from s all that
// golangci-lint reads.
func ignoreRest(l *Linter, s map[string]any) error {
	for _, key := range slices.Sorted(maps.Keys(s)) {
		if err := ignore(l, s, "", key); err != nil {
			return err
		}
	}
	return nil
}

// FromGolangci returns the checks golangci-lint's settings for the linter
// enable, each with its options, and the settings that no check has.
func (l *Linter) FromGolangci(settings map[string]any) (checks map[string]map[string]any, unknown []UnknownSetting, err error) {
	if l.Migrate != nil {
		checks, err = l.Migrate(settings)
		return checks, nil, err
	}
	migrate := golangciMigrations[l.Name]
	if migrate == nil {
		migrate = switches(nil)
	}
	s := maps.Clone(settings)
	if checks, err = migrate(l, s); err != nil {
		return nil, nil, err
	}
	for _, key := range slices.Sorted(maps.Keys(s)) {
		if s[key] == (unread{}) {
			unknown = append(unknown, UnknownSetting{Key: key})
			continue
		}
		known := false
		for _, c := range l.Checks {
			if _, ok := c.Option(key); !ok {
				continue
			}
			known = true
			if o, on := checks[c.Name]; on {
				o[key] = s[key]
			}
		}
		if !known {
			unknown = append(unknown, UnknownSetting{Key: key, Fails: s[key] == fails{}})
		}
	}
	return checks, unknown, nil
}

// switches migrates settings that each turn a check on or off, by the name of the
// setting. A check whose setting is absent keeps its default.
func switches(checks map[string]string) func(*Linter, map[string]any) (map[string]map[string]any, error) {
	return func(l *Linter, s map[string]any) (map[string]map[string]any, error) {
		var sel selection
		for _, key := range slices.Sorted(maps.Keys(checks)) {
			name := checks[key]
			on := findCheck(l, name).Default
			if err := take(s, key, boolOpt, &on); err != nil {
				return nil, fmt.Errorf("%s: %w", l.Name, err)
			}
			if on {
				sel.enable = append(sel.enable, name)
			} else {
				sel.disable = append(sel.disable, name)
			}
		}
		return sel.pick(l), nil
	}
}

func migrateUnqueryvet(l *Linter, s map[string]any) (map[string]map[string]any, error) {
	delete(s, "custom-rules") // the report of the migration says why
	return switches(map[string]string{"check-n1": "n1-queries", "check-sql-injection": "sql-injection", "check-tx-leaks": "tx-leaks"})(l, s)
}

// sameNames is for the settings of switches that are named like their checks.
func sameNames(checks ...string) map[string]string {
	out := map[string]string{}
	for _, name := range checks {
		out[name] = name
	}
	return out
}

func migrateModernize(l *Linter, s map[string]any) (map[string]map[string]any, error) {
	var sel selection
	if err := take(s, "disable", stringList, &sel.disable); err != nil {
		return nil, err
	}
	if err := ignoreRest(l, s); err != nil {
		return nil, err
	}
	return sel.pick(l), nil
}

func migrateTestifylint(l *Linter, s map[string]any) (map[string]map[string]any, error) {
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
		if _, ok := testifylintOptions[name]; !ok {
			continue
		}
		opts, err := mapOpt(v)
		if err != nil {
			return nil, fmt.Errorf("testifylint: %s: %w", name, err)
		}
		if o, ok := out[name]; ok {
			maps.Copy(o, opts)
		}
		delete(s, name)
	}
	if err := ignoreRest(l, s); err != nil {
		return nil, err
	}
	return out, nil
}

func migrateMnd(l *Linter, s map[string]any) (map[string]map[string]any, error) {
	var checks []string
	if err := take(s, "checks", stringList, &checks); err != nil {
		return nil, fmt.Errorf("mnd: %w", err)
	}
	sel := selection{}
	if checks != nil {
		sel = selection{none: true, enable: checks}
	}
	return sel.pick(l), nil
}

func migrateThelper(l *Linter, s map[string]any) (map[string]map[string]any, error) {
	out := selection{}.pick(l)
	for key, prefix := range map[string]string{"test": "t", "fuzz": "f", "benchmark": "b", "tb": "tb"} {
		var m map[string]any
		if err := take(s, key, mapOpt, &m); err != nil {
			return nil, fmt.Errorf("thelper: %w", err)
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
	var checks []string
	if err := take(s, "checks", stringList, &checks); err != nil {
		return nil, fmt.Errorf("spancheck: %w", err)
	}
	sel := selection{}
	if checks != nil {
		sel = selection{none: true, enable: append(checks, "unassigned-span")}
	}
	return sel.pick(l), nil
}

func migrateDecorder(l *Linter, s map[string]any) (map[string]map[string]any, error) {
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
	return sel.pick(l), nil
}

func migrateGosec(l *Linter, s map[string]any) (map[string]map[string]any, error) {
	var sel selection
	if err := take(s, "includes", stringList, &sel.enable); err != nil {
		return nil, fmt.Errorf("gosec: %w", err)
	}
	if err := take(s, "excludes", stringList, &sel.disable); err != nil {
		return nil, fmt.Errorf("gosec: %w", err)
	}
	// golangci-lint runs only the included rules when includes is set.
	sel.none = len(sel.enable) > 0
	return sel.pick(l), nil
}

// migrateExhaustive takes the deprecated names that golangci-lint still reads.
func migrateExhaustive(l *Linter, s map[string]any) (map[string]map[string]any, error) {
	var checks []string
	var perMap, perSwitch bool
	for _, err := range []error{
		take(s, "explicit-exhaustive-map", boolOpt, &perMap),
		take(s, "explicit-exhaustive-switch", boolOpt, &perSwitch),
		addToList(s, "ignore-enum-members", "ignore-constants"),
		addToList(s, "ignore-enum-types", "ignore-types"),
		take(s, "check", stringList, &checks),
	} {
		if err != nil {
			return nil, fmt.Errorf("exhaustive: %w", err)
		}
	}
	if perMap || perSwitch {
		s["explicit-exhaustive"] = true
	}
	if len(checks) > 0 {
		checks = slices.Clone(checks)
		for i, c := range checks {
			if c == "map" {
				checks[i] = "mapliteral"
			}
		}
		s["check"] = checks
	}
	return selection{}.pick(l), nil
}

// migrateGoconst takes the deprecated name that golangci-lint still reads.
func migrateGoconst(l *Linter, s map[string]any) (map[string]map[string]any, error) {
	if err := addToList(s, "ignore-strings", "ignore-string-values"); err != nil {
		return nil, fmt.Errorf("goconst: %w", err)
	}
	return selection{}.pick(l), nil
}

// migrateVarnamelen leaves out the limits that golangci-lint does not pass on:
// without a positive one, it keeps the analyzer's default.
func migrateVarnamelen(l *Linter, s map[string]any) (map[string]map[string]any, error) {
	for _, key := range []string{"max-distance", "min-name-length"} {
		if n, err := intOpt(s[key]); err == nil && n <= 0 {
			delete(s, key)
		}
	}
	return selection{}.pick(l), nil
}

// addToList moves the text of the setting from to the end of the list to.
func addToList(s map[string]any, from, to string) error {
	var text string
	if err := take(s, from, stringOpt, &text); err != nil || text == "" {
		return err
	}
	var list []string
	if err := take(s, to, stringList, &list); err != nil {
		return err
	}
	s[to] = slices.Concat(list, []string{text})
	return nil
}

func migrateGodoclint(l *Linter, s map[string]any) (map[string]map[string]any, error) {
	set := "basic"
	var sel selection
	var options map[string]any
	for _, err := range []error{
		take(s, "default", stringOpt, &set),
		take(s, "enable", stringList, &sel.enable),
		take(s, "disable", stringList, &sel.disable),
		take(s, "options", mapOpt, &options),
	} {
		if err != nil {
			return nil, fmt.Errorf("godoclint: %w", err)
		}
	}
	switch set {
	case "basic":
	case "all":
		sel.all = true
	case "none":
		sel.none = true
	default:
		return nil, fmt.Errorf("godoclint: default: %q is not a set of rules", set)
	}
	for _, name := range slices.Concat(sel.enable, sel.disable) {
		if findCheck(l, name) == nil {
			return nil, fmt.Errorf("godoclint: unknown rule %q", name)
		}
	}
	out := sel.pick(l)
	return out, optionsByCheck(l, s, "options", options, out)
}

func migrateIface(l *Linter, s map[string]any) (map[string]map[string]any, error) {
	var sel selection
	var options map[string]any
	for _, err := range []error{
		take(s, "enable", stringList, &sel.enable),
		take(s, "settings", mapOpt, &options),
	} {
		if err != nil {
			return nil, fmt.Errorf("iface: %w", err)
		}
	}
	sel.none = len(sel.enable) > 0
	for _, name := range sel.enable {
		if findCheck(l, name) == nil {
			s["enable: "+name] = true // golangci-lint skips it
		}
	}
	out := sel.pick(l)
	err := optionsByCheck(l, s, "settings", options, out)
	for key := range s {
		if strings.HasPrefix(key, "settings.") {
			s[key] = fails{}
		}
	}
	return out, err
}

// optionsByCheck gives the checks in out their options from the setting key, which
// has them by check, and puts what no check has back into s.
func optionsByCheck(l *Linter, s map[string]any, key string, options map[string]any, out map[string]map[string]any) error {
	for name, v := range options {
		c := findCheck(l, name)
		if c == nil {
			s[key+"."+name] = v
			continue
		}
		opts, err := mapOpt(v)
		if err != nil {
			return fmt.Errorf("%s: %s: %s: %w", l.Name, key, name, err)
		}
		for k, v := range opts {
			if _, ok := c.Option(k); !ok {
				s[key+"."+name+"."+k] = v
			} else if o, on := out[name]; on {
				o[k] = v
			}
		}
	}
	return nil
}
