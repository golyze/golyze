package migrate_test

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/engine"
	"github.com/golyze/golyze/internal/linters"
	"github.com/golyze/golyze/internal/migrate"
	"github.com/golyze/golyze/internal/upstream"
)

// notConverted are the settings of golangci-lint that `golyze migrate` leaves
// out on purpose, with the reason, beside those of migrate.LeftOut.
var notConverted = map[string]string{
	"nolintlint.allow-no-explanation": "The report says it: golyze/suppression-reason asks for a reason whatever rule a comment names.",
	"nolintlint.require-specific":     "A //golyze:ignore comment always names rules.",
}

// literalZeros are the numeric settings with a default other than 0 for which
// golangci-lint takes 0 as written.
var literalZeros = []string{
	"dogsled.max-blank-identifiers",
	"dupl.threshold",
	"gocognit.min-complexity",
	"goconst.max",
	"goconst.min",
	"goconst.min-len",
	"goconst.min-occurrences",
	"gocyclo.min-complexity",
	"gosec.concurrency",
	"interfacebloat.max",
	"lll.line-length",
	"lll.tab-width",
	"maintidx.under",
	"nakedret.max-func-lines",
	"nestif.min-complexity",
	"wsl_v5.branch-max-lines",
	"wsl_v5.cuddle-max-statements",
}

// settingContexts are the other settings of a linter without which a setting, or
// every setting below a name, changes nothing.
var settingContexts = map[string]string{
	"decorder":                            "{disable-dec-num-check: false, disable-dec-order-check: false}",
	"depguard.rules.*.deny":               "{rules: {main: {deny: [{pkg: io, desc: no}]}}}",
	"godoclint.options":                   "{default: all}",
	"iface.settings":                      "{enable: [unused]}",
	"importas.alias":                      "{alias: [{pkg: io, alias: stdio}]}",
	"misspell.extra-words":                "{extra-words: [{typo: abd, correction: abc}]}",
	"revive.directives":                   "{directives: [{name: specify-disable-rule}]}",
	"revive.enable-default-rules":         "{rules: [{name: bare-return}]}",
	"revive.rules":                        "{rules: [{name: bare-return}]}",
	"spancheck.ignore-check-signatures":   "{checks: [set-status]}",
	"staticcheck.initialisms":             "{checks: [all]}",
	"testifylint.suite-extra-assert-call": "{enable-all: true}",
}

// settingValues are the values for settings that do not take the one made from
// their type.
var settingValues = map[string]string{
	"gocritic.enabled-checks":            "[unnamedResult]",
	"gocritic.settings":                  "{captLocal: {paramsOnly: false}}",
	"godoclint.enable":                   "[max-len]",
	"goheader.values":                    "{const: {company: x}}",
	"gomodguard_v2.allowed[].match-type": "regex",
	"gomodguard_v2.allowed[].version":    "'>= 1.0.0'",
	"gomodguard_v2.blocked[].match-type": "regex",
	"gomodguard_v2.blocked[].version":    "'>= 1.0.0'",
	"gosec.config":                       "{global: {audit: true}}",
	"govet.enable":                       "[shadow]",
	"govet.settings":                     "{printf: {funcs: [x]}}",
	"iface.enable":                       "[unused]",
	"iface.settings":                     "{unused: {exclude: [x]}}",
	"importas.alias[].pkg":               "os",
	"revive.rules[].arguments":           "[x]",
	"spancheck.checks":                   "[set-status]",
	"tagliatelle.case.extended-rules.*.initialism-overrides":             "{ID: true}",
	"tagliatelle.case.overrides[].extended-rules.*.initialism-overrides": "{ID: true}",
	"tagliatelle.case.overrides[].rules":                                 "{json: snake}",
	"tagliatelle.case.rules":                                             "{json: snake}",
	"testifylint.enable":                                                 "[suite-thelper]",
	// golyze refuses an entry without a type, on which golangci-lint panics.
	"varnamelen.ignore-decls": "[x int]",
}

// TestEverySettingIsConverted sets each setting that the pinned golangci-lint
// reads to another value than its default, and wants another golyze.yaml from it
// than from the configuration without it.
func TestEverySettingIsConverted(t *testing.T) {
	const root = "../.."
	records, err := upstream.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	sources, err := upstream.Fetch(records.GolangciLint)
	if err != nil {
		t.Fatalf("golangci-lint's code could not be read: %v", err)
	}
	golangci, err := upstream.ReadGolangci(sources[records.GolangciLint])
	if err != nil {
		t.Fatal(err)
	}
	for _, table := range []map[string]string{notConverted, migrate.LeftOut, migrate.KeptEmpty, settingContexts, settingValues} {
		for name := range table {
			if !slices.ContainsFunc(slices.Collect(maps.Keys(golangci.Settings)), func(s string) bool { return s == name || below(s, name) }) {
				t.Errorf("%s: golangci-lint has no such setting any more: remove it here", name)
			}
		}
	}
	for _, name := range literalZeros {
		if _, ok := golangci.Settings[name]; !ok {
			t.Errorf("%s: golangci-lint has no such setting any more: remove it here", name)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(golangci.Settings)) {
		linter, path, _ := strings.Cut(name, ".")
		if linter != "nolintlint" && linters.Get(linter) == nil {
			continue // the report says so of the linter
		}
		steps := strings.Split(strings.ReplaceAll(path, "[]", ".[]"), ".")
		if s := golangci.Settings[name].Type; len(steps) == 1 && (s == "list" || s == "[]string") {
			with := parseSetting(t, contextOf(name))
			absent, _, _ := convertSettings(t, linter, withSetting(with, steps, nil))
			empty, _, _ := convertSettings(t, linter, withSetting(with, steps, []any{}))
			switch _, kept := migrate.KeptEmpty[name]; {
			case empty != absent && !kept:
				t.Errorf("%s: an empty list converts otherwise than no setting:\n%s", name, empty)
			case empty == absent && kept:
				t.Errorf("%s: an empty list converts as no setting: remove it from keptEmpty", name)
			}
		}
		if s := golangci.Settings[name]; s.Default != "" && slices.Contains([]string{"int", "uint", "float64"}, s.Type) && !slices.Contains(literalZeros, name) {
			with := parseSetting(t, contextOf(name))
			absent, _, _ := convertSettings(t, linter, withSetting(with, steps, nil))
			if zero, _, _ := convertSettings(t, linter, withSetting(with, steps, 0)); zero != absent {
				t.Errorf("%s: 0 converts otherwise than no setting: leave it out if golangci-lint takes it for the default, or add it to literalZeros:\n%s", name, zero)
			}
		}
		if s := golangci.Settings[name].Type; s == "list" || s == "map" {
			continue // what is in it has names of its own
		}
		with := parseSetting(t, contextOf(name))
		base, _, _ := convertSettings(t, linter, with)
		set, dropped := base, []string(nil)
		for _, value := range valuesOf(name, golangci.Settings[name]) {
			if set, _, dropped = convertSettings(t, linter, withSetting(with, steps, parseSetting(t, value))); set != base {
				break
			}
		}
		_, listed := notConverted[name]
		if reason, ok := leftOutFor(name); ok {
			listed = true
			if len(dropped) != 1 || !strings.HasSuffix(dropped[0], reason) {
				t.Errorf("%s: got the report %q, want the reason that it is left out", name, dropped)
			}
		}
		switch {
		case base == set && !listed:
			t.Errorf("%s is dropped: convert it in internal/linters, or say in notConverted why not. If it changes nothing by itself, add what it needs to settingContexts\n%s", name, strings.Join(dropped, "\n"))
		case base != set && listed:
			t.Errorf("%s is converted: remove it from notConverted", name)
		case base != set && len(dropped) > 0:
			t.Errorf("%s: a part of it is dropped: %q", name, dropped)
		}
		if !strings.ContainsAny(name, "[*") {
			_, defaults, _ := convertSettings(t, linter, map[string]any{})
			if _, got, report := convertSettings(t, linter, withSetting(nil, steps, nil)); got != defaults || len(report) > 0 {
				t.Errorf("%s without a value: got the rules %s and the report %q, want the default rules %s", name, got, report, defaults)
			}
		}
	}
}

func below(setting, name string) bool {
	rest, ok := strings.CutPrefix(setting, name)
	return ok && strings.ContainsAny(rest[:1], ".[")
}

// leftOutFor returns the reason of migrate.LeftOut for the setting, or for one
// that it is below.
func leftOutFor(name string) (string, bool) {
	for left, reason := range migrate.LeftOut {
		if left == name || below(name, left) {
			return reason, true
		}
	}
	return "", false
}

func contextOf(name string) string {
	for n := name; n != ""; {
		if c, ok := settingContexts[n]; ok {
			return c
		}
		i := strings.LastIndexAny(n, ".[")
		n = n[:max(i, 0)]
	}
	return "{}"
}

// valuesOf returns values of which one is not the default, as YAML.
func valuesOf(name string, s upstream.GolangciSetting) []string {
	if v, ok := settingValues[name]; ok {
		return []string{v}
	}
	text := "x"
	for _, v := range s.Values {
		if v != "" && !strings.Contains(s.Default, strconv.Quote(v)) {
			text = v
			break
		}
	}
	switch s.Type {
	case "bool":
		return []string{"true", "false"} // the default of a pointer is not in the code
	case "int", "uint", "float64":
		return []string{"7"}
	case "string":
		return []string{strconv.Quote(text)}
	case "[]string":
		return []string{"[" + strconv.Quote(text) + "]"}
	}
	return nil // it needs an entry in settingValues
}

func parseSetting(t *testing.T, text string) any {
	t.Helper()
	var v any
	if err := yaml.Unmarshal([]byte(text), &v); err != nil {
		t.Fatalf("%s: %v", text, err)
	}
	return v
}

// withSetting returns v with value at path, whose steps are keys, * for the key
// that a map has, and [] for the entry of a list.
func withSetting(v any, path []string, value any) any {
	if len(path) == 0 {
		return value
	}
	if path[0] == "[]" {
		entry := any(nil)
		if list, _ := v.([]any); len(list) > 0 {
			entry = list[0]
		}
		return []any{withSetting(entry, path[1:], value)}
	}
	m, _ := v.(map[string]any)
	out := maps.Clone(m)
	if out == nil {
		out = map[string]any{}
	}
	key := path[0]
	if key == "*" {
		key = "x"
		for k := range m {
			key = k
		}
	}
	out[key] = withSetting(out[key], path[1:], value)
	return out
}

// convertSettings returns golyze.yaml for the settings of a linter, the rules that
// are on with it, and what the report says of the settings.
func convertSettings(t *testing.T, linter string, settings any) (text, on string, report []string) {
	t.Helper()
	src, err := yaml.Marshal(map[string]any{"version": "2", "linters": map[string]any{
		"default": "none", "enable": []string{linter}, "settings": map[string]any{linter: settings},
	}})
	if err != nil {
		t.Fatal(err)
	}
	g, err := migrate.Parse(src)
	if err != nil {
		t.Fatalf("%v\n%s", err, src)
	}
	res, err := migrate.Convert(g, migrate.Options{})
	if err != nil {
		t.Errorf("%v\n%s", err, src)
		return "", "", nil
	}
	path := filepath.Join(t.TempDir(), "golyze.yaml")
	if err := os.WriteFile(path, res.YAML, 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path, engine.Presets)
	var checks []*linters.Check
	if err == nil {
		checks, err = engine.Checks(cfg)
	}
	if err != nil {
		t.Errorf("golyze rejects the result: %v\n%s\n%s", err, src, res.YAML)
	}
	var ids []string
	for _, c := range checks {
		ids = append(ids, c.ID())
	}
	slices.Sort(ids)
	return string(res.YAML), strings.Join(ids, " "), notes(res, false)
}
