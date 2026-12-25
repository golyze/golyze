package migrate_test

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/engine"
	"github.com/golyze/golyze/internal/linters"
	"github.com/golyze/golyze/internal/migrate"
)

// selected converts a configuration, and lists the rules of a linter that are on
// for a file, with their options.
func selected(t *testing.T, src, linter, file string) (rules, report []string) {
	t.Helper()
	g, err := migrate.Parse([]byte("version: \"2\"\n" + src))
	if err != nil {
		t.Fatal(err)
	}
	res, err := migrate.Convert(g, migrate.Options{})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "golyze.yaml")
	if err := os.WriteFile(path, res.YAML, 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path, engine.Presets)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := engine.Checks(cfg); err != nil {
		t.Fatalf("golyze rejects the result: %v\n%s", err, res.YAML)
	}
	for _, c := range linters.Get(linter).Checks {
		rule, _ := cfg.RuleFor(c.ID(), filepath.Join(dir, file))
		if rule.Level == config.Off {
			continue
		}
		text := c.Name
		if len(rule.Options) > 0 {
			text += strings.TrimPrefix(fmt.Sprint(rule.Options), "map")
		}
		rules = append(rules, text)
	}
	slices.Sort(rules)
	return rules, notes(res, false)
}

// TestConvertSelectsRules checks which rules golangci-lint's settings turn on: a
// setting that is absent keeps golangci-lint's default.
func TestConvertSelectsRules(t *testing.T) {
	const godoclintBasic = "deprecated pkg-doc single-pkg-doc start-with-name"
	for _, c := range []struct{ linter, settings, want string }{
		{"embeddedstructfieldcheck", "{}", "empty-line misplaced-embedded-field"},
		{"embeddedstructfieldcheck", "{forbid-mutex: true}", "empty-line forbid-mutex misplaced-embedded-field"},
		{"embeddedstructfieldcheck", "{empty-line: false}", "misplaced-embedded-field"},
		{"embeddedstructfieldcheck", "{empty-line: , forbid-mutex: false}", "empty-line misplaced-embedded-field"},
		{"funcorder", "{}", "constructor struct-method"},
		{"funcorder", "{function: true}", "constructor function struct-method"},
		{"funcorder", "{constructor: false, alphabetical: true}", "struct-method[alphabetical:true]"},
		{"funcorder", "{constructor: false, struct-method: false, function: true, alphabetical: true}", "function"},
		{"funcorder", "{constructor: false, struct-method: false}", ""},
		{"unqueryvet", "{}", "select-star"},
		{"unqueryvet", "{check-n1: true, check-subqueries: false}", "n1-queries select-star[check-subqueries:false]"},
		{"unqueryvet", "{check-sql-injection: true, check-tx-leaks: true}", "select-star sql-injection tx-leaks"},
		{"godoclint", "{}", godoclintBasic},
		{"godoclint", "{default: basic, enable: [max-len]}", "deprecated max-len pkg-doc single-pkg-doc start-with-name"},
		{"godoclint", "{disable: [deprecated, pkg-doc]}", "single-pkg-doc start-with-name"},
		{"godoclint", "{default: none, enable: [max-len], options: {max-len: {length: 100}}}", "max-len[length:100]"},
		{"godoclint", "{options: {max-len: {length: 100}, start-with-name: {include-unexported: true}}}",
			"deprecated pkg-doc single-pkg-doc start-with-name[include-unexported:true]"},
		{"godoclint", "{default: all, disable: [max-len, require-stdlib-doclink], options: {require-doc: {ignore-exported: , ignore-unexported: false}}}",
			"deprecated no-unused-link pkg-doc require-doc[ignore-unexported:false] require-pkg-doc single-pkg-doc start-with-name"},
		{"iface", "{}", "identical"},
		{"iface", "{enable: []}", "identical"},
		{"iface", "{enable: [unused, unusedmethod], settings: {unused: {exclude: [a, b]}}}", "unused[exclude:[a b]] unusedmethod"},
		{"ineffassign", "{}", "ineffectual-assignment"},
		{"ineffassign", "{check-escaping-errors: }", "ineffectual-assignment"},
		{"ineffassign", "{check-escaping-errors: true}", "ineffectual-assignment[check-escaping-errors:true]"},
		{"exhaustive", "{check: [switch, map], explicit-exhaustive-map: true, ignore-enum-types: a, ignore-types: [b]}",
			"non-exhaustive[check:[switch mapliteral] explicit-exhaustive:true ignore-types:[b a]]"},
		{"errcheck", "{check-blank: , exclude-functions: [a]}", "unchecked-error[exclude-functions:[a]]"},
		{"forbidigo", "{forbid: [{pattern: a, msg: }]}", "forbidden-identifier[forbid:[map[pattern:a]]]"},
		{"gomodguard", "{allowed: {modules: , domains: [a]}, blocked: {modules: [{b: }]}}", "blocked-import[allowed:map[domains:[a]] blocked:map[modules:[map[b:map[]]]]]"},
		{"revive", "{rules: [{name: redundant-var-decl, arguments: [{onlyTypes: }]}]}", "redundant-var-decl[arguments:[map[]]]"},
		{"thelper", "{test: {begin: , first: false}, fuzz: , tb: {begin: false, first: false, name: false}, benchmark: {begin: false, first: false, name: false}}",
			"f_begin f_first f_name t_begin t_name"},
		{"testifylint", "{disable-all: true, enable: [expected-actual], expected-actual: {pattern: }}", "expected-actual"},
		{"goconst", "{ignore-strings: a, ignore-string-values: [b]}", "repeated-string[ignore-string-values:[b a]]"},
	} {
		t.Run(c.linter+" "+c.settings, func(t *testing.T) {
			src := "linters: {default: none, enable: [" + c.linter + "], settings: {" + c.linter + ": " + c.settings + "}}"
			rules, report := selected(t, src, c.linter, "a.go")
			if got := strings.Join(rules, " "); got != c.want {
				t.Errorf("got  %s\nwant %s", got, c.want)
			}
			if len(report) > 0 {
				t.Errorf("the report names a setting: %q", report)
			}
		})
	}
}

// TestConvertSelectsWithExclusions checks that rules which a setting turns on or
// off come out the same whatever turned their linter on, and that an exclusion
// covers them.
func TestConvertSelectsWithExclusions(t *testing.T) {
	const settings = `
  settings:
    funcorder: {constructor: false, function: true}
    iface: {enable: [unused]}
`
	for _, c := range []struct{ name, linters, linter, file, want string }{
		{"default all", "default: all", "funcorder", "a.go", "function struct-method"},
		{"disabled", "default: all\n  disable: [funcorder]", "funcorder", "a.go", ""},
		{"path", "enable: [funcorder, iface]\n  exclusions: {rules: [{path: '_test\\.go$', linters: [funcorder]}]}", "funcorder", "a_test.go", ""},
		{"another path", "enable: [funcorder, iface]\n  exclusions: {rules: [{path: '_test\\.go$', linters: [funcorder]}]}", "funcorder", "a.go", "function struct-method"},
		{"another linter", "enable: [funcorder, iface]\n  exclusions: {rules: [{path: '_test\\.go$', linters: [funcorder]}]}", "iface", "a_test.go", "unused"},
		{"exclusion presets", "default: all\n  exclusions: {presets: [comments, std-error-handling]}", "iface", "a.go", "unused"},
	} {
		t.Run(c.name, func(t *testing.T) {
			rules, _ := selected(t, "linters:\n  "+c.linters+settings, c.linter, c.file)
			if got := strings.Join(rules, " "); got != c.want {
				t.Errorf("got  %s\nwant %s", got, c.want)
			}
		})
	}
}

// TestConvertReportsUnknownKeys checks that a key which golangci-lint does not
// know is reported also where no rule with options is left to give it to.
func TestConvertReportsUnknownKeys(t *testing.T) {
	const ignored = "golangci-lint ignores keys it does not know"
	const fails = "golangci-lint stops with an error at it"
	for _, c := range []struct{ linter, settings, want, golangci string }{
		{"funcorder", "{constructor: false, struct-method: false, nope: 1}", `"nope"`, ignored},
		{"godoclint", "{options: {max-len: {nope: 1}}}", `"options.max-len.nope"`, ignored},
		{"godoclint", "{options: {nope: {length: 1}}}", `"options.nope"`, ignored},
		{"iface", "{enable: [nope]}", `"enable: nope"`, ignored},
		{"iface", "{settings: {identical: {nope: 1}}}", `"settings.identical.nope"`, fails},
		{"iface", "{settings: {nope: {nerd: true}}}", `"settings.nope"`, fails},
		{"exhaustive", "{check: [map], nope: 1}", `"nope"`, ignored},
		{"modernize", "{nope: true}", `"nope"`, ignored},
		{"gocritic", "{nope: true}", `"nope"`, ignored},
		// A check of gocritic has an option of this name, which must not get it.
		{"gocritic", "{enabled-checks: [hugeParam], sizeThreshold: x}", `"sizeThreshold"`, ignored},
		{"revive", "{nope: true}", `"nope"`, ignored},
		{"revive", "{rules: [{name: exported, nope: 1}]}", `"rules.exported.nope"`, ignored},
		{"revive", "{rules: [{name: exported, disabled: true, nope: 1}]}", `"rules.exported.nope"`, ignored},
		{"revive", "{directives: [{name: specify-disable-reason, nope: 1}]}", `"directives.specify-disable-reason.nope"`, ignored},
		{"testifylint", "{nope: true}", `"nope"`, ignored},
		{"testifylint", "{len: {nope: 1}}", `"len"`, ignored},
		// Likewise for testifylint's expected-actual.
		{"testifylint", "{enable-all: true, pattern: 1}", `"pattern"`, ignored},
	} {
		src := "linters: {default: none, enable: [" + c.linter + "], settings: {" + c.linter + ": " + c.settings + "}}"
		_, report := selected(t, src, c.linter, "a.go")
		if len(report) != 1 || !strings.Contains(report[0], "linters.settings."+c.linter+": "+c.want+" is not a setting") || !strings.Contains(report[0], c.golangci) {
			t.Errorf("%s %s: got the report %q, want %s", c.linter, c.settings, report, c.want)
		}
	}
}

// TestConvertStopsAtCapitalKeys checks that a key which golangci-lint may read,
// since it reads keys in any case, is not dropped as one that it ignores.
func TestConvertStopsAtCapitalKeys(t *testing.T) {
	for _, c := range []struct{ linter, settings, key string }{
		{"modernize", "{Disable: [any]}", "Disable"},
		{"gocritic", "{Enable-All: true}", "Enable-All"},
		{"revive", "{Severity: error}", "Severity"},
		{"revive", "{rules: [{name: line-length-limit, Arguments: [10]}]}", "rules.line-length-limit.Arguments"},
		{"testifylint", "{Enable-All: true}", "Enable-All"},
	} {
		src := "version: \"2\"\nlinters: {default: none, enable: [" + c.linter + "], settings: {" + c.linter + ": " + c.settings + "}}"
		g, err := migrate.Parse([]byte(src))
		if err != nil {
			t.Fatal(err)
		}
		_, err = migrate.Convert(g, migrate.Options{})
		if err == nil || !strings.Contains(err.Error(), strconv.Quote(c.key)) {
			t.Errorf("%s %s: got the error %v, want one about %q", c.linter, c.settings, err, c.key)
		}
	}
}
